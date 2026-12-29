package app

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"unicode/utf8"

	localcommands "github.com/openai/openai-cli/internal/commands"
	"github.com/openai/openai-cli/internal/jsonview"
	clioutput "github.com/openai/openai-cli/internal/output"
	"github.com/openai/openai-cli/internal/output/listview"
	"github.com/openai/openai-go/v4/packages/pagination"
)

// The SDK owns decoding the page and selecting its cursor. Its iterator can
// nevertheless return EOF when the server explicitly promised another page.
// Observe the top-level has_more boolean as the SDK reads the original body.
// For typed list requests, also check that data is an array of objects.
// The bounded name holds even the fully Unicode-escaped spelling of has_more.
type listPageContinuation struct {
	io.ReadCloser
	depth                   int
	quoted, escaped         bool
	matchedField, readField string
	key                     [2 + 6*len("has_more") + 1]byte
	keyLen                  int
	hasMoreField, more      bool
	hasData, inData         bool
	allowMissingData        bool
	invalidPage             error
	checkUTF8               bool
	tail                    [utf8.UTFMax]byte
	pending                 int
	read                    bool
	accepted                func(*listPageContinuation)
}

var errMalformedListPage = &localcommands.LocalError{
	Message: "The API returned an invalid list page. Expected a data array of objects. Output may be incomplete.",
}

// Observe only successful bodies. The request-specific and client middleware
// share a single pass when the body hasn't been wrapped in between.
func observeListPage(request *http.Request, response *http.Response, err error) *listPageContinuation {
	if err != nil || response == nil || response.Body == nil || response.StatusCode < 200 || response.StatusCode >= 300 {
		return nil
	}
	page, ok := response.Body.(*listPageContinuation)
	if !ok {
		page = &listPageContinuation{ReadCloser: response.Body}
		response.Body = page
	}
	if request.Context().Value(keyInventoryScopeKey{}) != nil {
		page.invalidPage = errMalformedKeyInventoryRecord
	}
	return page
}

func (page *listPageContinuation) Read(p []byte) (int, error) {
	n, err := page.ReadCloser.Read(p)
	if n > 0 {
		page.read = true
		if recordErr := page.observe(p[:n]); recordErr != nil && (err == nil || err == io.EOF) {
			return n, recordErr
		}
	}
	if err == io.EOF && page.pending != 0 {
		return n, &clioutput.FiniteJSONListError{}
	}
	if err == io.EOF && page.allowMissingData && !page.read {
		// Preserve the SDK's empty-response error for the activation receipt.
		return n, err
	}
	if err == io.EOF && page.invalidPage != nil && (!page.hasData || page.depth != 0) {
		return n, page.invalidPage
	}
	return n, err
}

func (page *listPageContinuation) Close() error {
	// The SDK closes retry responses without reading them. Only a body it read
	// establishes a page. Keep metadata independently of the response body.
	if page.read && page.accepted != nil {
		page.accepted(page)
		page.accepted = nil
	}
	return page.ReadCloser.Close()
}

// Keep at most one incomplete rune across reads. Validate the rest in place,
// including large quoted fields that the envelope scanner skips.
func (page *listPageContinuation) validUTF8(data []byte) bool {
	for page.pending > 0 && len(data) > 0 {
		page.tail[page.pending] = data[0]
		page.pending++
		data = data[1:]
		prefix := page.tail[:page.pending]
		if utf8.FullRune(prefix) {
			page.pending = 0
			if !utf8.Valid(prefix) {
				return false
			}
		}
	}
	for i := max(0, len(data)-utf8.UTFMax+1); i < len(data); i++ {
		if !utf8.FullRune(data[i:]) {
			page.pending = copy(page.tail[:], data[i:])
			data = data[:i]
			break
		}
	}
	return utf8.Valid(data)
}

func (page *listPageContinuation) observe(data []byte) error {
	if page.checkUTF8 && !page.validUTF8(data) {
		return &clioutput.FiniteJSONListError{}
	}
	for i := 0; i < len(data); i++ {
		if page.quoted {
			// Record strings can be large. Skip their contents without keeping
			// a copy, while respecting escapes and closing quotes across reads.
			if !page.escaped && (page.depth != 1 || page.keyLen == len(page.key)) {
				offset := bytes.IndexAny(data[i:], `"\`)
				if offset < 0 {
					return nil
				}
				i += offset
			}
			c := data[i]
			if page.depth == 1 && page.keyLen < len(page.key) {
				page.key[page.keyLen] = c
				page.keyLen++
			}
			switch {
			case page.escaped:
				page.escaped = false
			case c == '\\':
				page.escaped = true
			case c == '"':
				page.quoted = false
				if page.depth == 1 {
					page.matchedField = page.observedField()
				}
			}
			continue
		}
		c := data[i]
		if c == ' ' || c == '\n' || c == '\t' || c == '\r' {
			continue
		}
		if page.invalidPage != nil && page.depth == 0 && (c != '{' || page.hasData) {
			return page.invalidPage
		}
		if page.invalidPage != nil && page.depth == 1 && c == '}' && !page.hasData {
			if !page.allowMissingData {
				return page.invalidPage
			}
			// Treat an unconfirmed activation receipt as an empty result.
			// Further top-level values are still invalid.
			page.hasData = true
		}
		if page.matchedField != "" && c == ':' {
			page.matchedField, page.readField = "", page.matchedField
			continue
		}
		page.matchedField = ""
		switch page.readField {
		case "has_more":
			if page.invalidPage != nil && (page.hasMoreField || c != 't' && c != 'f') {
				return page.invalidPage
			}
			page.hasMoreField = true
			page.more = c == 't'
		case "data":
			if page.hasData || c != '[' {
				return page.invalidPage
			}
			page.hasData, page.inData = true, true
		case "error":
			// Only JSON null is allowed beside the results.
			if c != 'n' {
				return page.invalidPage
			}
		}
		page.readField = ""
		if page.inData && page.depth == 2 {
			// The SDK can discard the entire data field when a record has the
			// wrong type. Validate the item boundary before it decodes the page.
			switch c {
			case ']':
				page.inData = false
			case '{', ',':
			default:
				return page.invalidPage
			}
		}
		switch c {
		case '{', '[':
			page.depth++
		case '}', ']':
			page.depth--
		case '"':
			page.quoted = true
			page.keyLen = 1
			page.key[0] = '"'
		}
	}
	return nil
}

func (page *listPageContinuation) observedField() string {
	if page.keyLen == len(page.key) {
		return ""
	}
	name := page.key[:page.keyLen]
	var field string
	if bytes.ContainsRune(name, '\\') {
		if json.Unmarshal(name, &field) != nil {
			return ""
		}
	} else {
		field = string(name[1 : len(name)-1])
	}
	switch {
	case field == "has_more":
		return "has_more"
	case page.invalidPage != nil && (field == "data" || field == "error"):
		return field
	}
	return ""
}

type listPageMetadata struct {
	requestKey                   [sha256.Size]byte
	hasMoreField, more, hadItems bool
}

type listCursorHistory struct {
	page               *listPageMetadata
	seen               map[[sha256.Size]byte]bool
	rowIDCursor        bool
	reading            bool
	overlap            bool
	readNumber         uint64
	readKey            [sha256.Size]byte
	requested          bool
	accepted           bool
	unboundMore        bool
	unboundMissingFlag bool
}

type listCursorKey struct{ list *registeredList }

func listSourceOwnershipError() error {
	return &localcommands.LocalError{Message: "Cannot verify which prepared list owns the continuation. Use PrepareListIterator for each SDK pager. Output may be incomplete."}
}

// Generated actions prepare one immediate pager. If several responses arrive
// without a binding, retain only the possible EOF conditions, never their order.
type unboundListPages struct {
	count       int
	single      *listPageMetadata
	more        bool
	missingFlag bool
}

func (pages *unboundListPages) add(page *listPageMetadata) {
	pages.count++
	if pages.count == 1 {
		pages.single = page
	} else {
		pages.single = nil
	}
	pages.more = pages.more || page.more
	pages.missingFlag = pages.missingFlag || !page.hasMoreField
}

func (pages *unboundListPages) claim(history *listCursorHistory) {
	history.page = pages.single
	history.unboundMore = pages.more
	history.unboundMissingFlag = pages.missingFlag
	if pages.count <= 1 {
		*pages = unboundListPages{}
	} else {
		pages.count--
	}
}

// An SDK Next accepts at most one response; retries discard their bodies.
// Additional successful responses can belong to separately prepared pagers.
func (pages *unboundListPages) acceptDuringRead(history *listCursorHistory, page *listPageMetadata) {
	if !history.accepted {
		history.accepted = true
		history.page = page
		return
	}
	if first := history.page; first != nil {
		history.unboundMore = history.unboundMore || first.more
		history.unboundMissingFlag = history.unboundMissingFlag || !first.hasMoreField
	}
	history.unboundMore = history.unboundMore || page.more
	history.unboundMissingFlag = history.unboundMissingFlag || !page.hasMoreField
	history.page = nil
	pages.count++
	pages.single = nil
	pages.more = pages.more || history.unboundMore
	pages.missingFlag = pages.missingFlag || history.unboundMissingFlag
}

// PreparedListIterator carries the displayed pager's ownership through a named
// decorator. Embed this interface when overriding Next, Current, or Err.
type PreparedListIterator[T any] interface {
	jsonview.Iterator[T]
	listPageSource() (*listCursorHistory, bool)
}

// PrepareListIterator binds one SDK pager to its HTTP requests before
// ListAutoPaging fetches the first page. Compound actions use a separate call
// for each pager and the callback's context only for that pager's constructor.
func PrepareListIterator[T any, I jsonview.Iterator[T]](ctx context.Context, prepare func(context.Context) I) PreparedListIterator[T] {
	list := registeredListState(ctx)
	ctx, history := withListHistory(ctx, list)
	return checkListPagination[T](prepare(ctx), list, history)
}

func withListHistory(ctx context.Context, list *registeredList) (context.Context, *listCursorHistory) {
	var history *listCursorHistory
	if list != nil {
		history = new(listCursorHistory)
		ctx = context.WithValue(ctx, listCursorKey{list}, history)
	}
	return ctx, history
}

var errIncompleteSinglePage = &localcommands.LocalError{
	Message: "The API reported more results than this command can retrieve. Output may be incomplete.",
}

// SDK pagers can report EOF despite a promised continuation. Check EOF in
// Next so every output writer sees the failure before finalizing its output.
// Writers that stop at an item limit never ask for that next item.
type listPageIterator[T any] struct {
	jsonview.Iterator[T]
	list       *registeredList
	usesLastID bool
	loadedPage bool
	history    *listCursorHistory
	bound      bool
	hadItems   bool
	err        error
	errAtEOF   error
}

// This unnamed struct can only forward the embedded methods. Named decorators
// can override them and must receive the checked pager from PrepareListIterator.
type forwardedListIterator[T any] = struct{ jsonview.Iterator[T] }

func forwardedListSource[T any](source jsonview.Iterator[T]) jsonview.Iterator[T] {
	var pointers map[*forwardedListIterator[T]]bool
	for {
		switch wrapped := source.(type) {
		case forwardedListIterator[T]:
			source = wrapped.Iterator
		case *forwardedListIterator[T]:
			if wrapped == nil || pointers[wrapped] {
				return nil
			}
			if pointers == nil {
				pointers = make(map[*forwardedListIterator[T]]bool)
			}
			pointers[wrapped] = true
			source = wrapped.Iterator
		default:
			return source
		}
	}
}

func checkListPagination[T any](source jsonview.Iterator[T], list *registeredList, history *listCursorHistory) PreparedListIterator[T] {
	underlying := forwardedListSource(source)
	if underlying == nil {
		return &listPageIterator[T]{list: list, history: new(listCursorHistory),
			err: &localcommands.LocalError{Message: "The list iterator has an empty or cyclic forwarding source."}}
	}
	if prepared, ok := underlying.(PreparedListIterator[T]); ok {
		return prepared
	}
	checked := &listPageIterator[T]{Iterator: underlying, list: list, history: history, bound: history != nil}
	switch underlying.(type) {
	case *pagination.PageAutoPager[T]:
		// PageAutoPager holds a loaded page. The Models SDK can also
		// fetch subsequent pages through this same type.
		checked.loadedPage = true
	case *pagination.ConversationCursorPageAutoPager[T]:
		checked.usesLastID = true
	case *pagination.CursorPageAutoPager[T], *pagination.NextCursorPageAutoPager[T], *pagination.TokenPageAutoPager[T]:
	default:
		if !checked.bound {
			return checked
		}
	}
	if list == nil {
		return checked
	}
	list.mu.Lock()
	defer list.mu.Unlock()
	if !checked.bound {
		checked.history = new(listCursorHistory)
		if underlying.Err() == nil {
			list.pending.claim(checked.history)
		}
	}
	if checked.loadedPage {
		// Keep observing a promised continuation. Older SDKs stop here,
		// while newer model pagers can fetch the next page inside Next.
		if page := checked.history.page; page != nil && page.more {
			checked.errAtEOF = errIncompleteSinglePage
			return checked
		} else if page == nil && checked.history.unboundMore {
			checked.errAtEOF = listSourceOwnershipError()
		}
		checked.history = nil
		return checked
	}
	// Without an observed SDK page the middleware cannot signal its end.
	checked.loadedPage = checked.history.page != nil
	_, checked.history.rowIDCursor = underlying.(*pagination.CursorPageAutoPager[T])
	return checked
}

func (it *listPageIterator[T]) listPageSource() (*listCursorHistory, bool) {
	return it.history, it.loadedPage
}

func (it *listPageIterator[T]) Next() bool {
	if it.err != nil {
		return false
	}
	if it.history == nil {
		advanced := it.Iterator.Next()
		if !advanced && it.errAtEOF != nil && it.Iterator.Err() == nil {
			it.err = it.errAtEOF
		}
		return advanced
	}
	// The SDK issues follow-up requests synchronously inside Next. A separate
	// iterator in the same command, including one with the same URL, starts fresh.
	list := it.list
	list.mu.Lock()
	it.history.reading = true
	if !it.bound {
		it.history.readNumber++
		it.history.requested, it.history.accepted, it.history.overlap = false, false, false
		list.readers++
		if list.readers == 1 {
			list.history = it.history
		} else {
			// Unbound callers lack a source identity during concurrent reads.
			it.history.overlap = true
			it.history.unboundMore = true
			if list.history != nil {
				list.history.overlap = true
				list.history.unboundMore = true
				list.history.page = nil
			}
			it.history.page = nil
			list.history = nil
		}
	}
	list.mu.Unlock()

	advanced := it.Iterator.Next()

	list.mu.Lock()
	defer list.mu.Unlock()
	it.history.reading = false
	if !it.bound {
		list.readers--
		list.history = nil
	}
	if advanced {
		it.hadItems = true
		// A successful HTTP status alone does not establish that the SDK
		// accepted the page. It may still retry the request.
		if page := it.history.page; page != nil && !page.hadItems {
			page.hadItems = true
			if it.history.seen == nil {
				it.history.seen = make(map[[sha256.Size]byte]bool)
			}
			it.history.seen[page.requestKey] = true
		}
		return true
	}
	page := it.history.page
	if it.errAtEOF != nil && page != nil && (page.more || !page.hasMoreField) {
		// A missing cursor can produce an SDK error instead of clean EOF.
		// Preserve the cause and the safe warning about partial output.
		it.err = errors.Join(it.errAtEOF, it.Iterator.Err())
	} else if it.Iterator.Err() == nil {
		if page != nil && (page.more || it.usesLastID && !page.hasMoreField && page.hadItems) {
			it.err = &listview.PaginationError{}
		} else if page == nil && !it.bound {
			// A row-ID pager with a row must ask for another page unless the
			// current one is explicitly final. This proves EOF on a serial read.
			provenFinal := it.history.rowIDCursor && it.hadItems && !it.history.requested && !it.history.overlap
			couldContinue := it.history.unboundMore || it.usesLastID && it.hadItems && it.history.unboundMissingFlag
			if it.history.overlap || !provenFinal && couldContinue {
				it.err = listSourceOwnershipError()
			}
		}
	}
	return false
}

func (it *listPageIterator[T]) Err() error {
	if it.err != nil {
		return it.err
	}
	err := it.Iterator.Err()
	if errors.Is(err, pagination.ErrRepeatedContinuationToken) {
		return &listview.PaginationError{}
	}
	return err
}
