package autocomplete

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestJSONReferenceSuffixesFollowEditedDirectory(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("this fixture requires unprivileged directory symlinks")
	}
	directory := t.TempDir()
	for _, name := range []string{"real/nested", "real/scan/folder", "scan"} {
		require.NoError(t, os.MkdirAll(filepath.Join(directory, name), 0700))
	}
	require.NoError(t, os.Symlink("real/nested", filepath.Join(directory, "link")))
	require.NoError(t, os.Symlink("folder", filepath.Join(directory, "real/scan/linked")))
	require.NoError(t, os.WriteFile(filepath.Join(directory, "real/scan", `space "quote".txt`), nil, 0600))
	reference := inlineJSONReference{path: "link/../scan/"}
	require.Equal(t, []string{"=folder/", "=linked/", `=space \u0022quote\u0022.txt`}, reference.records(directory, CompletionStyleBash))
}

func TestJSONReferenceDirectoryOnWindows(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("requires Windows volume rules")
	}
	for _, tc := range []struct{ path, want string }{
		{`D:\files\`, `D:\files\`}, {`\\host\share\`, `\\host\share\`},
		{`\files\`, `C:\files\`}, {`c:local\`, `C:\work\local\`}, {`D:local\`, ""},
	} {
		parent, ok := jsonReferenceDirectory(`C:\work`, tc.path)
		require.Equal(t, tc.want != "", ok, tc.path)
		require.Equal(t, tc.want, parent, tc.path)
	}
}
