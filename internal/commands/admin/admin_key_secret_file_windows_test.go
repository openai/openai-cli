package admin

import (
	"path/filepath"
	"testing"

	"github.com/openai/openai-cli/internal/testutil/fileperms"
	"github.com/stretchr/testify/require"
)

func TestAdminKeySecretFileWindowsPermissions(t *testing.T) {
	dest, err := reserveAdminKeySecretFile(filepath.Join(t.TempDir(), "key.json"))
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, dest.finish(true)) })
	fileperms.AssertPrivate(t, dest.file)
}
