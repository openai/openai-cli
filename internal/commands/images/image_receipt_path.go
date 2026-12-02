package images

import (
	"context"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/openai/openai-cli/internal/terminal"
)

// imageReceiptPath keeps an explicitly relative destination usable from the
// caller's directory. The file writer chooses the final name after collisions.
func imageReceiptPath(ctx context.Context, requestedDir, savedPath string) string {
	path := savedPath
	if requestedDir != "" && !filepath.IsAbs(requestedDir) && filepath.VolumeName(requestedDir) == "" {
		if directory, err := filepath.Abs(requestedDir); err == nil && directory == filepath.Dir(savedPath) {
			path = filepath.Join(requestedDir, filepath.Base(savedPath))
			if strings.HasPrefix(path, "-") {
				path = "." + string(filepath.Separator) + path
			}
		}
	}

	if plain, _ := terminal.QuoteProperties(path); plain {
		return path
	}
	if quote := terminal.ShellQuoter(terminal.ParentShell(ctx)); quote != nil {
		if quoted := quote(path); quoted != "" {
			return quoted
		}
	}
	return strconv.Quote(path)
}
