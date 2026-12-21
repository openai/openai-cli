package app

import (
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// Failure paths return no receipt. Locate the owned file in the isolated test directory.
func automaticDownloadName(t *testing.T) string {
	t.Helper()
	names, err := filepath.Glob("file-*")
	require.NoError(t, err)
	require.Len(t, names, 1)
	return names[0]
}

func TestAutomaticDownloadIgnoresContentDisposition(t *testing.T) {
	for _, tc := range []struct{ name, header string }{
		{"build", `attachment; filename="GNUmakefile"`},
		{"startup", "attachment; filename*=UTF-8''..%2Fsitecustomize.py"},
		{"hidden", `attachment; filename=".zshenv"`},
		{"extension", `attachment; filename="module.go"`},
		{"stream", "attachment; filename*=UTF-8''existing.txt%3Astream"},
		{"device", `attachment; filename="CON"`},
		{"controls", "attachment; filename*=UTF-8''%FF%00%09%E2%80%AEreport.bin"},
		{"legacy bytes", "attachment; filename=\"report-\xff\xfe.bin\""},
		{"long", "attachment; filename=" + strings.Repeat("a", 256)},
		{"continued", "attachment; filename*0=site; filename*1=customize.py"},
		{"traversal", `attachment; filename="../outside.txt"`},
		{"symlink", `attachment; filename="link.txt"`},
		{"collision", `attachment; filename="existing.txt"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			work := filepath.Join(root, "downloads")
			require.NoError(t, os.Mkdir(work, 0700))
			t.Chdir(work)
			require.NoError(t, os.WriteFile("existing.txt", []byte("keep"), 0600))
			wantEntries := 2
			if tc.name == "symlink" {
				if err := os.Symlink("existing.txt", "link.txt"); err != nil {
					t.Skipf("symlinks unavailable: %v", err)
				}
				wantEntries++
			}
			const data = "%PDF-1.7\nsynthetic"
			response := &http.Response{
				Header: http.Header{"Content-Disposition": {tc.header}},
				Body:   io.NopCloser(strings.NewReader(data)),
			}
			message, err := writeAutomaticBinaryResponse(response, io.Discard)
			require.NoError(t, err)
			name := automaticDownloadName(t)
			require.Regexp(t, `^file-[a-zA-Z0-9]+\.pdf$`, name)
			require.Equal(t, name, filepath.Clean(strings.TrimPrefix(message, "Wrote output to: ")))
			assertDownloadPermissions(t, name, 0600)
			saved, err := os.ReadFile(name)
			require.NoError(t, err)
			require.Equal(t, data, string(saved))
			original, err := os.ReadFile("existing.txt")
			require.NoError(t, err)
			require.Equal(t, "keep", string(original))
			entries, err := os.ReadDir(".")
			require.NoError(t, err)
			require.Len(t, entries, wantEntries)
			require.NoFileExists(t, filepath.Join(root, "outside.txt"))
		})
	}
}
