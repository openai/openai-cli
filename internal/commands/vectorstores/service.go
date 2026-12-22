package vectorstores

import (
	"context"
	"encoding/json"
	"mime"
	"net/http"
	"os"
	"slices"
	"strings"

	"github.com/openai/openai-cli/internal/jsoncheck"
	"github.com/openai/openai-go/v4"
	"github.com/openai/openai-go/v4/option"
	"github.com/openai/openai-go/v4/packages/pagination"
	"github.com/openai/openai-go/v4/packages/respjson"
	"github.com/tidwall/gjson"
)

// StorePage and FilePage retain the cursor for an explicit Load more action.
type StorePage struct {
	Stores          []openai.VectorStore
	Next            string
	ambiguousLookup bool
}

type FilePage struct {
	Files           []openai.VectorStoreFile
	Next            string
	ambiguousLookup bool
}

// SearchPage reports continuation without inventing an unsupported API input.
// The current search request has no cursor, although its response can report more.
type SearchPage struct {
	Results []openai.VectorStoreSearchResponse
	More    bool
}

// Service separates request execution from terminal input and workspace state.
// Upload and attachment stay separate so a failed attachment retains its file ID.
type Service interface {
	ListStores(context.Context, string) (StorePage, error)
	GetStore(context.Context, string) (*openai.VectorStore, error)
	CreateStore(context.Context, string) (*openai.VectorStore, error)
	createConfiguredStore(context.Context, openai.VectorStoreNewParams) (*openai.VectorStore, error)
	submitDuplicateBatch(context.Context, string, []duplicateFile) error
	UpdateStore(context.Context, string, map[string]any) (*openai.VectorStore, error)
	DeleteStore(context.Context, string) error
	ListFiles(context.Context, string, string) (FilePage, error)
	ListSourceFiles(context.Context, string) (SourcePage, error)
	UploadFile(context.Context, string, os.FileInfo) (*openai.FileObject, error)
	AttachFile(context.Context, string, string, AttachOptions) (*openai.VectorStoreFile, error)
	GetFile(context.Context, string, string) (*openai.VectorStoreFile, error)
	UpdateFile(context.Context, string, string, map[string]any) (*openai.VectorStoreFile, error)
	RemoveFile(context.Context, string, string) error
	FileContent(context.Context, string, string) (IndexedContent, error)
	CreateBatch(context.Context, string, []string, AttachOptions) (*openai.VectorStoreFileBatch, error)
	GetBatch(context.Context, string, string) (*openai.VectorStoreFileBatch, error)
	CancelBatch(context.Context, string, string) (*openai.VectorStoreFileBatch, error)
	ListBatchFiles(context.Context, string, string, string) (FilePage, error)
	Search(context.Context, string, string) (SearchPage, error)
}

type sdkService struct {
	client               openai.Client
	storeCreationOptions []option.RequestOption
}

// NewService applies storeCreationOptions to store creation and the file
// batches submitted as part of a duplicate operation.
func NewService(client openai.Client, storeCreationOptions ...option.RequestOption) Service {
	return &sdkService{client: client, storeCreationOptions: storeCreationOptions}
}

// The SDK decodes numeric and boolean fields into strings. Only trust IDs sent as strings.
func validResponseID(field respjson.Field) bool {
	raw := field.Raw()
	return strings.HasPrefix(raw, `"`) && raw != `""`
}

// SDK fields can only represent one value. Inspect the original keys before
// trusting a page, target ID or receipt to authorize another write.
func uniqueFields(raw string, names ...string) bool {
	seen := make(map[string]bool)
	unique := true
	gjson.Parse(raw).ForEach(func(key, _ gjson.Result) bool {
		if len(names) == 0 || slices.Contains(names, key.Str) {
			unique = !seen[key.Str]
			seen[key.Str] = true
		}
		return unique
	})
	return unique
}

// The SDK accepts the first value in a concatenated response. Before using
// an inventory to select a target, require one complete JSON document and
// check its original bytes for lossy Unicode conversions.
type inventoryResponse struct {
	response *http.Response
	body     []byte
}

func (r *inventoryResponse) options() []option.RequestOption {
	return []option.RequestOption{option.WithResponseInto(&r.response), option.WithResponseBodyInto(&r.body)}
}

func (r *inventoryResponse) decode(out any) bool {
	if r.response == nil || r.response.StatusCode != http.StatusOK {
		return false
	}
	values := r.response.Header.Values("Content-Type")
	if len(values) != 1 {
		return false
	}
	media, _, err := mime.ParseMediaType(values[0])
	_, subtype, _ := strings.Cut(media, "/")
	if err != nil || (media != "application/json" && !strings.HasSuffix(subtype, "+json")) {
		return false
	}
	return jsoncheck.ValidUnicode(r.body) && json.Unmarshal(r.body, out) == nil
}

// Unknown fields can be marked invalid by the SDK even when present.
func hasResponseError(extra map[string]respjson.Field) bool {
	raw := extra["error"].Raw()
	return raw != "" && raw != "null"
}

// Browsing can display a page even when a lookup cannot prove completeness.
func ambiguousInventory[T any](page *pagination.CursorPage[T]) bool {
	more := page.JSON.HasMore.Raw()
	return hasResponseError(page.JSON.ExtraFields) || (more != "true" && more != "false") ||
		!gjson.Parse(page.JSON.Data.Raw()).IsArray() ||
		!uniqueFields(page.RawJSON(), "data", "has_more", "last_id", "error")
}

// An attempted write can succeed remotely even if its response is lost or malformed.
// Track dispatch separately from local request preparation and explicit HTTP rejection.
type mutationAttempt struct{ uncertain bool }

func (a *mutationAttempt) observe(req *http.Request, next option.MiddlewareNext) (*http.Response, error) {
	response, err := next(req)
	// A redirect can follow a completed write even if its destination rejects the request.
	a.uncertain = response == nil || response.StatusCode < http.StatusBadRequest ||
		response.StatusCode == http.StatusRequestTimeout || response.StatusCode >= http.StatusInternalServerError ||
		response.Request != nil && response.Request.Response != nil
	return response, err
}

type unconfirmedMutation struct{ error }

func (e *unconfirmedMutation) Unwrap() error { return e.error }

func (a mutationAttempt) failure(err error) error {
	if err != nil && a.uncertain {
		return &unconfirmedMutation{err}
	}
	return err
}

func (s *sdkService) ListStores(ctx context.Context, after string) (StorePage, error) {
	params := openai.VectorStoreListParams{Limit: openai.Int(20), Order: openai.VectorStoreListParamsOrderDesc}
	if after != "" {
		params.After = openai.String(after)
	}
	var resultBody inventoryResponse
	_, err := s.client.VectorStores.List(ctx, params, resultBody.options()...)
	if err != nil {
		return StorePage{}, err
	}
	var page pagination.CursorPage[openai.VectorStore]
	if !resultBody.decode(&page) || !page.JSON.Data.Valid() || !page.JSON.HasMore.Valid() {
		return StorePage{}, workspaceFailure("The API returned an incomplete store list. Refresh stores to try again.", nil)
	}
	result := StorePage{Stores: page.Data, ambiguousLookup: ambiguousInventory(&page)}
	var last string
	for _, store := range page.Data {
		if !validResponseID(store.JSON.ID) {
			return result, workspaceFailure("The API returned a store without an ID. Refresh stores to try again.", nil)
		}
		last = store.ID
	}
	if cursor := page.JSON.ExtraFields["last_id"]; page.HasMore && cursor.Raw() != "" && gjson.Parse(cursor.Raw()).Str != last {
		return StorePage{}, workspaceFailure("The store list returned an inconsistent cursor. Refresh stores to try again.", nil)
	}
	result.Next, err = nextCursor(after, last, page.HasMore)
	return result, err
}

func (s *sdkService) GetStore(ctx context.Context, id string) (*openai.VectorStore, error) {
	var resultBody inventoryResponse
	_, err := s.client.VectorStores.Get(ctx, id, resultBody.options()...)
	if err != nil {
		return nil, err
	}
	var store openai.VectorStore
	if !resultBody.decode(&store) || !validResponseID(store.JSON.ID) || store.ID != id ||
		!uniqueFields(store.RawJSON(), "id", "name", "error") || hasResponseError(store.JSON.ExtraFields) {
		return nil, workspaceFailure("The API returned an unexpected store. Refresh stores to try again.", nil)
	}
	return &store, nil
}

func (s *sdkService) CreateStore(ctx context.Context, name string) (*openai.VectorStore, error) {
	return s.createConfiguredStore(ctx, openai.VectorStoreNewParams{Name: openai.String(name)})
}

func (s *sdkService) createConfiguredStore(ctx context.Context, params openai.VectorStoreNewParams) (*openai.VectorStore, error) {
	var attempt mutationAttempt
	opts := []option.RequestOption{option.WithMaxRetries(0), option.WithMiddleware(attempt.observe)}
	store, err := s.client.VectorStores.New(ctx, params, append(opts, s.storeCreationOptions...)...)
	if err != nil {
		return nil, attempt.failure(err)
	}
	if store == nil || !validResponseID(store.JSON.ID) {
		return nil, attempt.failure(workspaceFailure("The API returned no store ID.", nil))
	}
	return store, nil
}

func (s *sdkService) ListFiles(ctx context.Context, storeID, after string) (FilePage, error) {
	params := openai.VectorStoreFileListParams{Limit: openai.Int(20), Order: openai.VectorStoreFileListParamsOrderDesc}
	if after != "" {
		params.After = openai.String(after)
	}
	var resultBody inventoryResponse
	_, err := s.client.VectorStores.Files.List(ctx, storeID, params, resultBody.options()...)
	if err != nil {
		return FilePage{}, err
	}
	var page pagination.CursorPage[openai.VectorStoreFile]
	if !resultBody.decode(&page) || !page.JSON.Data.Valid() || !page.JSON.HasMore.Valid() {
		return FilePage{}, workspaceFailure("The API returned an incomplete file list. Refresh files to try again.", nil)
	}
	result := FilePage{Files: page.Data, ambiguousLookup: ambiguousInventory(&page)}
	var last string
	for _, file := range page.Data {
		if !validAttachmentID(file, storeID) {
			return result, workspaceFailure("The API returned an unexpected file. Refresh files to try again.", nil)
		}
		last = file.ID
	}
	if cursor := page.JSON.ExtraFields["last_id"]; page.HasMore && cursor.Raw() != "" && gjson.Parse(cursor.Raw()).Str != last {
		return FilePage{}, workspaceFailure("The file list returned an inconsistent cursor. Refresh files to try again.", nil)
	}
	result.Next, err = nextCursor(after, last, page.HasMore)
	return result, err
}

func nextCursor(after, last string, more bool) (string, error) {
	if !more {
		return "", nil
	}
	if last == "" || last == after {
		return "", workspaceFailure("The API returned an invalid page cursor. Refresh the list to try again.", nil)
	}
	return last, nil
}

func (s *sdkService) AttachFile(ctx context.Context, storeID, fileID string, opts AttachOptions) (*openai.VectorStoreFile, error) {
	file, err := s.client.VectorStores.Files.New(ctx, storeID, openai.VectorStoreFileNewParams{
		FileID: fileID,
	}, opts.requestOptions()...)
	return checkAttachedFile(file, err, storeID, fileID)
}

func (s *sdkService) GetFile(ctx context.Context, storeID, fileID string) (*openai.VectorStoreFile, error) {
	file, err := s.client.VectorStores.Files.Get(ctx, storeID, fileID)
	return checkAttachedFile(file, err, storeID, fileID)
}

func checkAttachedFile(file *openai.VectorStoreFile, err error, storeID, fileID string) (*openai.VectorStoreFile, error) {
	if err != nil {
		return nil, err
	}
	if file == nil || !validAttachmentID(*file, storeID) || file.ID != fileID {
		return nil, workspaceFailure("The API returned an unexpected attachment. Refresh files to check its status.", nil)
	}
	return file, nil
}

func validAttachmentID(file openai.VectorStoreFile, storeID string) bool {
	return validResponseID(file.JSON.ID) &&
		(file.VectorStoreID == "" || validResponseID(file.JSON.VectorStoreID) && file.VectorStoreID == storeID)
}

func (s *sdkService) Search(ctx context.Context, storeID, query string) (SearchPage, error) {
	page, err := s.client.VectorStores.Search(ctx, storeID, openai.VectorStoreSearchParams{
		Query:         openai.VectorStoreSearchParamsQueryUnion{OfString: openai.String(query)},
		MaxNumResults: openai.Int(10),
	})
	if err != nil {
		return SearchPage{}, err
	}
	if page == nil || !page.JSON.Data.Valid() {
		return SearchPage{}, workspaceFailure("The API returned incomplete search results. Submit your search to try again.", nil)
	}
	for _, result := range page.Data {
		if err := ValidateSearchResult(result); err != nil {
			return SearchPage{}, err
		}
	}
	raw := page.RawJSON()
	return SearchPage{
		Results: page.Data,
		More:    gjson.Get(raw, "has_more").Bool() || gjson.Get(raw, "next_page").String() != "",
	}, nil
}
