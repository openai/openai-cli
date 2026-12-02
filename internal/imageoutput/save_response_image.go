package imageoutput

import (
	"context"
	"strconv"
)

// SaveResponseImage saves a single completed Responses tool result.
// The local ordinal keeps provider-controlled strings out of filenames.
func SaveResponseImage(ctx context.Context, encoded, directory string, ordinal int) (SavedImage, error) {
	return saveImage(ctx, encoded, directory, "response-image-"+strconv.Itoa(ordinal))
}
