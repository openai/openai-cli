package main

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// Keep the task guide aligned with the shipped binary and the public API snapshot.
// Only invoke --help. The table also contains mutating commands.
func TestMainAdminReference(t *testing.T) {
	read := func(dir, name string) string {
		t.Helper()
		b, err := os.ReadFile(filepath.Join("..", "..", dir, name))
		require.NoError(t, err)
		return string(b)
	}
	doc := read("docs", "admin-reference.md")
	schema := read("api_reference", "openapi.transformed.yml")
	routes := map[string]bool{}
	path := ""
	for line := range strings.SplitSeq(schema, "\n") {
		if strings.HasPrefix(line, "  /") {
			path = strings.TrimSuffix(strings.TrimSpace(line), ":")
		} else if path != "" && strings.HasPrefix(line, "    ") && !strings.HasPrefix(line, "     ") && strings.HasSuffix(line, ":") {
			method := strings.TrimSuffix(strings.TrimSpace(line), ":")
			routes[strings.ToUpper(method)+" /v1"+path] = true
		}
	}
	rows := regexp.MustCompile("(?m)^\\| [^|]+ \\| `openai ([a-z0-9 -]+)` \\| ([^|]+) \\|").FindAllStringSubmatch(doc, -1)
	require.NotEmpty(t, rows)
	seen := map[string]bool{}
	for _, row := range rows {
		command, endpoint := row[1], strings.Trim(row[2], "`")
		if endpoint != "Local" && !routes[endpoint] {
			t.Errorf("%s has no public API operation %q", command, endpoint)
		}
		if seen[command] {
			continue
		}
		seen[command] = true
		t.Run(command, func(t *testing.T) {
			args := append([]string{"openai"}, strings.Fields(command)...)
			got := runMainDispatch(t, "bash", append(args, "--help")...)
			require.Zero(t, got.code, got.stderr)
			require.Contains(t, strings.Join(strings.Fields(got.stdout), " "), command)
		})
	}
}

func TestMainOrgHelpRoutes(t *testing.T) {
	for _, tc := range []struct {
		path     string
		examples []string
	}{
		{"org", []string{"admin org projects list", "org costs report --since 30d --compare previous", "org audit --health"}},
		{"org projects", []string{"admin org projects list", "admin org projects create --help", "org projects bootstrap --name Reports --disable-tool mcp --dry-run"}},
		{"org audit", []string{"org audit"}},
		{"org keys", []string{"org keys list --project Reports", "org keys cleanup --help"}},
	} {
		t.Run(tc.path, func(t *testing.T) {
			got := runMainDispatch(t, "bash", append(append([]string{"openai"}, strings.Fields(tc.path)...), "--help")...)
			require.Zero(t, got.code, got.stderr)
			help := strings.Join(strings.Fields(got.stdout), " ")
			for _, example := range tc.examples {
				require.Contains(t, help, "openai "+example)
				if strings.Contains(example, "--dry-run") || strings.HasSuffix(example, "--help") {
					result := runMainDispatch(t, "bash", append([]string{"openai"}, strings.Fields(example)...)...)
					require.Zero(t, result.code, result.stderr)
					require.NotEmpty(t, result.stdout)
				}
			}
		})
	}
}
