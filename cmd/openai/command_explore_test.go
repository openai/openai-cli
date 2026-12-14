package main

import (
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/openai/openai-cli/internal/terminal"
	"github.com/stretchr/testify/require"
)

func TestMainExploreHelpShowsLocalOptions(t *testing.T) {
	got := runMainDispatch(t, "zsh", "openai", "explore", "--help")
	if got.code != 0 || got.stderr != "" {
		t.Fatalf("Explore help failed: %+v", got)
	}
	for _, want := range []string{"--full-screen", "Ctrl+G", "--format", "--format-error", "openai help --all explore"} {
		if !strings.Contains(got.stdout, want) {
			t.Errorf("Explore help omitted %q", want)
		}
	}
	for _, unrelated := range []string{"--api-key", "--mtls-client-key-file", "Key setup:", "\nNOTES\n"} {
		if strings.Contains(got.stdout, unrelated) {
			t.Errorf("Explore help included %q", unrelated)
		}
	}
}

func TestMainExploreRootHelpIntroducesOfflineSearch(t *testing.T) {
	for _, args := range [][]string{{"openai"}, {"openai", "--help"}, {"openai", "help"}, {"openai", "help", "--all"}} {
		t.Run(strings.Join(args, "/"), func(t *testing.T) {
			got := runMainDispatchWithEnv(t, "zsh", []string{"OPENAI_BASE_URL=not%url", "OPENAI_API_KEY="}, args...)
			if got.code != 0 || got.stderr != "" {
				t.Fatalf("root help failed: %+v", got)
			}
			_, start, found := strings.Cut(got.stdout, "\nSTART HERE\n")
			rows := strings.SplitN(start, "\n", 3)
			if !found || len(rows) < 3 || !strings.HasPrefix(rows[0], "  openai help setup ") {
				t.Fatalf("root help does not introduce setup and local search: %s", got.stdout)
			}
			example, _, _ := strings.Cut(strings.TrimSpace(rows[1]), "  ")
			if example != "openai explore browse" {
				t.Fatalf("missing copyable search example: %q", example)
			}
			search := runMainDispatchWithEnv(t, "zsh", []string{"OPENAI_BASE_URL=not%url", "OPENAI_API_KEY="}, strings.Fields(example)...)
			if search.code != 0 || search.stderr != "" || !strings.HasPrefix(search.stdout, "MATCHING COMMANDS\n  openai batches browse ") {
				t.Fatalf("copied command did not find Batch Browser first: %+v", search)
			}
			adminRow, _, _ := strings.Cut(rows[2], "\n")
			admin, description, _ := strings.Cut(strings.TrimSpace(adminRow), "  ")
			require.Equal(t, "openai admin", admin)
			require.Equal(t, "Admin commands for keys and limits.", strings.TrimSpace(description))
			help := runMainDispatchWithEnv(t, "zsh", []string{"OPENAI_BASE_URL=not%url", "OPENAI_ADMIN_KEY="}, strings.Fields(admin)...)
			require.Zero(t, help.code, "%+v", help)
			require.Empty(t, help.stderr)
			for _, route := range []string{"auth status", "org --help", "projects setup --help"} {
				require.Contains(t, help.stdout, route)
			}
			require.Contains(t, help.stdout, "\nACCESS\n  admin-api-keys ")
			require.Contains(t, help.stdout, "\nUSAGE AND SPENDING\n  limits ")
		})
	}
}

func TestMainExploreStaysLocalWithInvalidAPIConfiguration(t *testing.T) {
	for _, args := range [][]string{
		{"explore"},
		{"--format", "text", "explore"},
		{"explore", "--shell-integration", "--shell", "zsh"},
	} {
		t.Run(strings.Join(args, "/"), func(t *testing.T) {
			got := runMainDispatchWithEnv(t, "zsh", []string{
				"OPENAI_BASE_URL=not%url",
				"OPENAI_MTLS_CLIENT_CERT_FILE=/synthetic-private/cert.pem",
				"OPENAI_MTLS_CLIENT_KEY_FILE=/synthetic-private/key.pem",
			}, append([]string{"openai"}, args...)...)
			if got.code != 2 || got.stdout != "" || !strings.Contains(got.stderr, "terminal") {
				t.Fatalf("expected terminal requirement instead of API setup: %+v", got)
			}
			if strings.Contains(got.stderr, "synthetic-private") || strings.Contains(got.stderr, "OPENAI_BASE_URL") {
				t.Fatalf("local search used API configuration: %+v", got)
			}
		})
	}
}

func TestMainExploreFlagValueDoesNotBypassAPIConfiguration(t *testing.T) {
	got := runMainDispatchWithEnv(t, "zsh", []string{"OPENAI_BASE_URL=not%url"},
		"openai", "models", "retrieve", "--model", "explore")
	if got.code == 0 || !strings.Contains(got.stderr, "OPENAI_BASE_URL") {
		t.Fatalf("an API argument bypassed request configuration: %+v", got)
	}
}

func TestMainExploreQueryWorksOfflineInPipes(t *testing.T) {
	for _, query := range [][]string{{"models", "list"}, {"MoDeLs LiSt"}} {
		got := runMainDispatchWithEnv(t, "zsh", []string{
			"OPENAI_API_KEY=", "OPENAI_BASE_URL=not%url", "TERM=dumb",
			"OPENAI_MTLS_CLIENT_CERT_FILE=/synthetic-private/cert.pem",
			"OPENAI_MTLS_CLIENT_KEY_FILE=/synthetic-private/key.pem",
		}, append([]string{"openai", "explore"}, query...)...)
		if got.code != 0 || got.stderr != "" || !strings.HasPrefix(got.stdout, "MATCHING COMMANDS\n  openai models list\n") {
			t.Fatalf("offline ranked search failed: %+v", got)
		}
		if strings.Contains(got.stdout, "\x1b") || strings.Contains(got.stdout, "synthetic-private") {
			t.Fatalf("search exposed terminal escapes or API configuration: %+v", got)
		}
	}
	query := "no-results-synthetic-private-operand\x1b[31m"
	got := runMainDispatch(t, "zsh", "openai", "explore", query)
	if got.code != 0 || got.stderr != "" || got.stdout != "No matching commands. Try fewer words.\n" {
		t.Fatalf("empty search should succeed without echoing its query: %+v", got)
	}
	images := runMainDispatch(t, "zsh", "openai", "explore", "images")
	if images.code != 0 || !strings.Contains(images.stdout, "openai images generate") || strings.Contains(images.stdout, "openai explore images") {
		t.Fatalf("search should find image commands without suggesting the same search: %+v", images)
	}
}

func TestMainExploreRanksCommandsForCommonTasks(t *testing.T) {
	for _, tc := range []struct{ query, first string }{
		{"explore text", "tokenizer --help"},
		{"modles list", "models list"},
		{"models ls", "models list"},
		{"show models", "models list"},
		{"see all models", "models list"},
		{"list all models", "models list"},
		{"image generation", "images generate"},
		{"make image", "images generate"},
		{"create an image", "images generate"},
		{"images genrate", "images generate"},
		{"retrieve model", "models retrieve"},
		{"download file", "files download"},
		{"download file to terminal", "files download"},
		{"download terminal stdout", "files download"},
		{"download existing file", "files download"},
		{"download local file", "files --help"},
		{"local file download", "files --help"},
		{"upload local user_data", `files upload "upload space.txt" --purpose user_data`},
		{"save file", `files download file-example --output "downloaded copy.txt"`},
		{"save its contents", `files download file-example --output "downloaded copy.txt"`},
		{"download batch file", "batches download"},
		{"batch write", "batches submit"},
		{"batch requests", "batches submit requests.jsonl"},
		{"batch requests jsonl", "batches submit requests.jsonl"},
		{"batch data", "batches browse"},
		{"list project permissions", "projects setup"},
		{"project permissions list", "projects setup"},
		{"list local files", "audio history"},
		{"input data", "responses create"},
		{"data stdout", "responses create"},
		{"save batch file", "batches download batch_example --output results.jsonl"},
		{"list my files", "files list"},
		{"how do I count tokens offline", "tokenizer count"},
		{"show me all vector stores", "vector-stores list"},
		{"look up a batch by id", "batches retrieve"},
		{"remove a vector store", "vector-stores delete"},
		{"list files in a vector store", "vector-stores files list"},
		{"show service accounts in a project", "projects service-accounts list"},
		{"start a new conversation", "conversations create"},
		{"file expiration policy", "files upload"},
		{"images models quota", "images models"},
		{"files upload until deleted", "files upload"},
		{"file permissions", "files --help"},
		{"files permissions", "files --help"},
		{"permissions for files", "files --help"},
		{"files upload permissions", "files --help"},
		{"files download permissions", "files --help"},
		{"files l", "files list"},
		{"files list permissions", "files list"},
		{"files write", "files --help"},
		{"files read", "files --help"},
		{"speech composer", "speak"},
		{"turn text into speech", "speak"},
		{"convert speech into text", "transcribe"},
		{"open the speech editor", "speak"},
		{"speech compo", "speak"},
		{"speach composer", "speak"},
		{"voice editor", "speak"},
		{"image studio", "images generate"},
		{"image quality settings", "images generate"},
		{"upload mime type", "uploads create"},
		{"embedding dimensions", "embeddings create"},
		{"transcribe timestamps", "transcribe"},
		{"text-to-speech", "speak"},
		{"speech-to-text", "transcribe"},
		{"count tokens offline", "tokenizer count"},
		{"offline token count", "tokenizer count"},
		{"tokens offline co", "tokenizer count"},
		{"  COUNT   tokens off  ", "tokenizer count"},
		{"text to speec", "speak"},
		{"text to audio", "speak"},
		{"read text aloud", "speak"},
		{"speech to text", "transcribe"},
		{"audio to text", "audio transcribe"},
		{"upload a JSONL file", "files upload"},
		{"upload JSONL file", "files upload"},
		{"upload a JSONL f", "files upload"},
		{"files JSONL", `files upload "sample file.jsonl" --purpose batch`},
		{"upload a skill", "skills create --files ./demo-skill"},
		{"use a skill", "skills use"},
		{"run a skill", "skills use"},
		{"upload a file for a future batch", "files upload"},
		{"start a batch", "batches submit requests.jsonl"},
		{"create a production project", "admin org projects create production --geography eu --dry-run"},
		{"invite a teammate", "org members invite alice@example.com --project production --dry-run"},
		{"what was my usage last month?", "org usage report --period last-month"},
		{"which project keys are unused?", "org audit --unused-before 2026-09-01"},
		{"how much did I spend last month?", "org costs report --period last-month"},
		{"how much did we spend last month", "org costs report --period last-month"},
		{"what did we spend last month", "org costs report --period last-month"},
		{"which keys are unused?", "org audit --unused-before 2026-09-01"},
		{"which API keys are stale", "org audit --unused-before 2026-09-01"},
		{"audit stale keys", "org audit --unused-before 2026-09-01"},
		{"stale keys", "org audit --unused-before 2026-09-01"},
		{"stale project keys", "org audit --unused-before 2026-09-01"},
		{"review stale project keys", "org keys cleanup --project-id proj_example --unused-before 2025-01-01"},
		{"old project keys", "org keys cleanup --project-id proj_example --unused-before 2025-01-01"},
		{"keys with unknown last use", "admin admin-api-keys cleanup --organization org_example --unused-before 2025-01-01"},
		{"stale organization admin keys", "admin admin-api-keys cleanup --organization org_example --unused-before 2025-01-01"},
		{"unused API keys", "org audit --unused-before 2026-09-01"},
		{"report last month's spend", "org costs report --period last-month"},
		{"last month’s spend", "org costs report --period last-month"},
		{"last month’s spending", "org costs report --period last-month"},
		{"last month costs", "org costs report --period last-month"},
		{"last month API costs", "org costs report --period last-month"},
		{"last month usage", "org usage report --period last-month"},
		{"last month API usage", "org usage report --period last-month"},
		{"last month's API usage", "org usage report --period last-month"},
		{"last month’s usage", "org usage report --period last-month"},
		{"coding agent", "doctor --format json"},
		{"usage for last month", "org usage report --period last-month"},
		{"last month usage by model", "org usage report --period last-month --group-by model"},
		{"last month usage by user", "org usage report --period last-month --group-by user"},
		{"usage relative range", "org usage report"},
	} {
		t.Run(tc.query, func(t *testing.T) {
			got := runMainDispatchWithEnv(t, "zsh", []string{"OPENAI_BASE_URL=not%url"}, "openai", "explore", tc.query)
			_, results, found := strings.Cut(got.stdout, "MATCHING COMMANDS\n")
			line, _, _ := strings.Cut(results, "\n")
			first, _, _ := strings.Cut(strings.TrimSpace(line), "  ")
			if got.code != 0 || got.stderr != "" || !found || first != "openai "+tc.first {
				t.Fatalf("unexpected search result for %q: %+v", tc.query, got)
			}
		})
	}
}

func TestMainExploreHelpAndStructuredErrors(t *testing.T) {
	help := runMainDispatch(t, "zsh", "openai", "explore", "--help")
	if help.code != 0 || help.stderr != "" || !strings.Contains(help.stdout, "$ openai explore\n") {
		t.Fatalf("explore help failed: %+v", help)
	}
	full := runMainDispatch(t, "zsh", "openai", "help", "--all", "explore")
	if full.code != 0 || full.stderr != "" || !strings.Contains(full.stdout, `openai explore "count tokens offline"`) {
		t.Fatalf("full Explore help omitted the search example: %+v", full)
	}
	got := runMainDispatch(t, "zsh", "openai", "--format", "json", "explore")
	if got.code != 2 || got.stdout != "" {
		t.Fatalf("unexpected structured failure: %+v", got)
	}
	payload := decodeMainStructuredError(t, "json", got.stderr)
	if !strings.Contains(payload["message"].(string), "format") {
		t.Fatalf("missing format guidance: %#v", payload)
	}
}

func TestMainExploreExplicitMachineErrorsStayStructured(t *testing.T) {
	got := runMainDispatch(t, "zsh", "openai", "--format-error", "json", "explore")
	if got.code != 2 || got.stdout != "" {
		t.Fatalf("unexpected failure: %+v", got)
	}
	payload := decodeMainStructuredError(t, "json", got.stderr)
	if !strings.Contains(payload["message"].(string), "error output") {
		t.Fatalf("missing error-format guidance: %#v", payload)
	}
}

// PowerShell needs its call operator when the executable path is quoted.
func TestMainExploreCopiesTaskFromHelpInPowerShell(t *testing.T) {
	pwsh, err := exec.LookPath("pwsh")
	if err != nil {
		t.Skip("PowerShell unavailable")
	}
	work, binary := buildNativeShellCLI(t)
	shell := nativeShell{name: "pwsh", executable: pwsh, args: []string{"-NoProfile", "-NonInteractive", "-Command"}}
	directory, home := t.TempDir(), t.TempDir()
	run := func(command string) string {
		result := runNativeShell(t, shell, directory, home, "invalid-for-requests", command)
		require.Zero(t, result.code, result.stderr)
		require.Empty(t, result.stderr)
		return strings.ReplaceAll(result.stdout, "\r\n", "\n")
	}
	invocation := "& " + terminal.PowerShellQuote(filepath.Join(work, binary))
	short := run(invocation + " explore --help")
	_, reference, found := strings.Cut(short, "\nFULL REFERENCE\n")
	require.True(t, found)
	reference, _, _ = strings.Cut(strings.TrimSpace(reference), "\n")
	require.Equal(t, invocation+" help --all explore", reference)
	help := run(reference)
	var example string
	for line := range strings.SplitSeq(help, "\n") {
		if strings.HasSuffix(line, ` explore "count tokens offline"`) {
			example = strings.TrimPrefix(strings.TrimSpace(line), "$ ")
			break
		}
	}
	require.NotEmpty(t, example)
	output := run(example)
	_, results, found := strings.Cut(output, "MATCHING COMMANDS\n")
	require.True(t, found)
	first, _, _ := strings.Cut(results, "\n")
	command, _, _ := strings.Cut(strings.TrimSpace(first), "  ")
	require.Equal(t, invocation+" tokenizer count", command)
	require.Equal(t, "1", strings.TrimSpace(run(command+" -n --text hello")))
}
