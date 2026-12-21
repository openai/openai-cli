package vectorstores

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/openai/openai-go/v4"
	"github.com/openai/openai-go/v4/option"
	"github.com/tidwall/gjson"
)

// DuplicateStore validates the source before creating a store. A non-nil result
// identifies the destination even when a later indexing request fails.
func DuplicateStore(ctx context.Context, service Service, sourceID, newName string) (*openai.VectorStore, error) {
	if !validStoreID(sourceID) || strings.TrimSpace(newName) == "" {
		return nil, workspaceFailure("Provide a valid source store ID and a nonempty destination name.", nil)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	source, err := service.GetStore(ctx, sourceID)
	if err != nil {
		return nil, err
	}
	return duplicateReviewedStore(ctx, service, source, newName)
}

// The interactive flow passes the exact source shown on its confirmation screen.
func duplicateReviewedStore(ctx context.Context, service Service, source *openai.VectorStore, newName string) (*openai.VectorStore, error) {
	if source == nil || !validStoreID(source.ID) || strings.TrimSpace(newName) == "" {
		return nil, workspaceFailure("Provide a valid source store and a nonempty destination name.", nil)
	}
	sourceID := source.ID
	params, err := duplicateSettings(source, newName)
	if err != nil {
		return nil, err
	}
	files, err := duplicateInventory(ctx, service, sourceID, source.FileCounts.Total)
	if err != nil {
		return nil, err
	}
	// Listing can span many pages. Check the count and settings again before writing.
	current, err := service.GetStore(ctx, sourceID)
	if err != nil {
		return nil, err
	}
	rechecked, err := duplicateSettings(current, newName)
	if err != nil {
		return nil, err
	}
	if source.Name != current.Name || current.FileCounts.Total != int64(len(files)) || compactJSON(params) != compactJSON(rechecked) {
		return nil, workspaceFailure("The source changed during duplication. Check the source and try again.", nil)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	store, err := service.createConfiguredStore(ctx, params)
	if err != nil {
		var uncertain *unconfirmedMutation
		if errors.As(err, &uncertain) {
			return nil, workspaceFailure("Store creation was not confirmed. Check vector-stores list before retrying.", err)
		}
		return nil, err
	}
	if !uniqueFields(store.RawJSON(), "id") || !validStoreID(store.ID) || store.ID == sourceID {
		return nil, workspaceFailure("The API returned an unexpected destination ID. Check vector-stores list before retrying.", nil)
	}
	if !duplicateDestinationMatches(store, params) {
		return store, workspaceFailure("Check the settings of "+store.ID+". No files were submitted.", nil)
	}
	for batch := range slices.Chunk(files, maxUploadBatchFiles) {
		if err := service.submitDuplicateBatch(ctx, store.ID, batch); err != nil {
			return store, workspaceFailure("Store "+store.ID+" was created. Check its files before retrying. Indexing may be incomplete.", err)
		}
	}
	return store, nil
}

// The SDK may coerce malformed counts to zero. Check the original integer
// values before treating a store as empty or a batch as accepted.
func validDuplicateCounts(raw string) bool {
	seen := make(map[string]bool)
	valid := true
	gjson.Parse(raw).ForEach(func(key, value gjson.Result) bool {
		switch key.Str {
		case "total", "completed", "failed", "cancelled", "in_progress":
			n, err := strconv.ParseInt(value.Raw, 10, 64)
			valid = !seen[key.Str] && err == nil && n >= 0
			seen[key.Str] = true
		}
		return valid
	})
	return valid && seen["total"] && seen["completed"]
}

func validDuplicateStore(store *openai.VectorStore) bool {
	return uniqueFields(store.RawJSON(), "id", "name", "status", "metadata", "description", "expires_after", "file_counts") &&
		uniqueFields(store.JSON.Metadata.Raw()) && uniqueFields(store.JSON.ExpiresAfter.Raw()) &&
		validDuplicateCounts(store.FileCounts.RawJSON())
}

func duplicateDestinationMatches(store *openai.VectorStore, params openai.VectorStoreNewParams) bool {
	counts := store.FileCounts
	if !validDuplicateStore(store) || (store.Status != "completed" && store.Status != "in_progress") ||
		counts.Total != 0 || counts.Completed != 0 || counts.InProgress != 0 || counts.Failed != 0 || counts.Cancelled != 0 ||
		!MatchesName(*store, params.Name.Value) || !maps.Equal(store.Metadata, params.Metadata) ||
		store.ExpiresAfter.Days != params.ExpiresAfter.Days {
		return false
	}
	if raw := store.JSON.ExpiresAfter.Raw(); raw != "" && raw != "null" {
		if store.ExpiresAfter.Anchor != "last_active_at" || store.ExpiresAfter.Days == 0 || len(store.ExpiresAfter.JSON.ExtraFields) != 0 {
			return false
		}
	}
	// Some responses omit description. Check it whenever the API returns it.
	switch raw := store.JSON.ExtraFields["description"].Raw(); raw {
	case "":
		return true
	case "null":
		return !params.Description.Valid()
	default:
		var description string
		return json.Unmarshal([]byte(raw), &description) == nil && description == params.Description.Or("")
	}
}

func duplicateSettings(source *openai.VectorStore, name string) (openai.VectorStoreNewParams, error) {
	params := openai.VectorStoreNewParams{Name: openai.String(name)}
	counts := source.FileCounts
	if !validDuplicateStore(source) || source.Status != "completed" ||
		counts.Completed != counts.Total || counts.Failed != 0 || counts.Cancelled != 0 || counts.InProgress != 0 {
		return params, workspaceFailure("Only completed stores with all files indexed can be duplicated. Check the source store.", nil)
	}
	if raw := source.JSON.Metadata.Raw(); raw != "null" {
		if _, err := decodePairs(raw, false); err != nil {
			return params, workspaceFailure("The source returned incomplete or unsupported metadata.", nil)
		}
		params.Metadata = source.Metadata
	}
	// The store response schema does not declare the optional creation description.
	if raw := source.JSON.ExtraFields["description"].Raw(); raw != "" && raw != "null" {
		var description string
		if json.Unmarshal([]byte(raw), &description) != nil {
			return params, workspaceFailure("The source returned an unsupported description.", nil)
		}
		params.Description = openai.String(description)
	}
	if raw := source.JSON.ExpiresAfter.Raw(); raw != "" && raw != "null" {
		expiry := source.ExpiresAfter
		if expiry.Anchor != "last_active_at" || expiry.Days < 1 || expiry.Days > 365 || len(expiry.JSON.ExtraFields) != 0 {
			return params, workspaceFailure("The source returned an unsupported expiration policy.", nil)
		}
		params.ExpiresAfter.Days = expiry.Days
	}
	return params, nil
}

// Keep JSON numbers exact when reattaching files with distinct attributes.
type duplicateFile struct {
	FileID string `json:"file_id"`
	AttachOptions
}

var duplicateFileID = regexp.MustCompile(`^file[-_][a-zA-Z0-9_-]+$`)

func duplicateInventory(ctx context.Context, service Service, id string, total int64) ([]duplicateFile, error) {
	var files []duplicateFile
	seen := make(map[string]bool)
	after := ""
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		page, err := service.ListFiles(ctx, id, after)
		if err != nil {
			return nil, err
		}
		if page.ambiguousLookup {
			return nil, workspaceFailure("The source returned an ambiguous file list. Check its files before retrying.", nil)
		}
		for _, file := range page.Files {
			chunk := file.JSON.ChunkingStrategy.Raw()
			if !uniqueFields(file.RawJSON(), "id", "vector_store_id", "status", "attributes", "chunking_strategy") ||
				!uniqueFields(file.JSON.Attributes.Raw()) || !uniqueFields(chunk) || !uniqueFields(gjson.Get(chunk, "static").Raw) ||
				!duplicateFileID.MatchString(file.ID) || seen[file.ID] || file.VectorStoreID != id || file.Status != "completed" ||
				int64(len(files)) >= total {
				return nil, workspaceFailure("The source returned an inconsistent or unfinished file list. Check its files before retrying.", nil)
			}
			seen[file.ID] = true
			fields := map[string]json.RawMessage{"chunking_strategy": json.RawMessage(chunk)}
			if raw := file.JSON.Attributes.Raw(); raw != "" {
				fields["attributes"] = json.RawMessage(raw)
			}
			opts, err := parseAttachOptions(compactJSON(fields))
			if err != nil || opts.Chunking == nil || opts.Chunking["type"] != "static" {
				return nil, workspaceFailure("Cannot duplicate files with unknown chunking or unsupported attributes. Check the source files.", nil)
			}
			files = append(files, duplicateFile{FileID: file.ID, AttachOptions: opts})
		}
		if page.Next == "" {
			break
		}
		after = page.Next
	}
	if int64(len(files)) != total {
		return nil, workspaceFailure("The source file count changed. Refresh the store before retrying.", nil)
	}
	return files, nil
}

func (s *sdkService) submitDuplicateBatch(ctx context.Context, id string, files []duplicateFile) error {
	var attempt mutationAttempt
	opts := []option.RequestOption{option.WithJSONSet("files", files), option.WithMaxRetries(0), option.WithMiddleware(attempt.observe)}
	batch, err := s.client.VectorStores.FileBatches.New(ctx, id, openai.VectorStoreFileBatchNewParams{}, append(opts, s.storeCreationOptions...)...)
	batch, err = checkBatch(batch, err, id, "")
	if err == nil && !duplicateBatchAccepted(batch, int64(len(files))) {
		err = workspaceFailure(fmt.Sprintf("The API did not confirm all %d files.", len(files)), nil)
	}
	return attempt.failure(err)
}

func duplicateBatchAccepted(batch *openai.VectorStoreFileBatch, expected int64) bool {
	counts := batch.FileCounts
	if !uniqueFields(batch.RawJSON(), "id", "vector_store_id", "status", "file_counts") ||
		!validDuplicateCounts(counts.RawJSON()) || !counts.JSON.InProgress.Valid() ||
		!counts.JSON.Failed.Valid() || !counts.JSON.Cancelled.Valid() ||
		counts.Total != expected || counts.Failed != 0 || counts.Cancelled != 0 ||
		counts.Completed < 0 || counts.Completed > expected || counts.InProgress != expected-counts.Completed {
		return false
	}
	return batch.Status == "in_progress" || batch.Status == "completed" && counts.Completed == expected
}
