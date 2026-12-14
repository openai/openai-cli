package main

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestMainCompletionValuesProtocols(t *testing.T) {
	for _, style := range []string{"bash", "zsh", "fish", "pwsh"} {
		for _, tc := range []struct {
			name   string
			args   []string
			values []string
		}{
			{"audit formats", []string{"org", "audit", "--format", "j"}, []string{"json"}},
			{"project cleanup formats", []string{"org", "keys", "cleanup", "--format", "j"}, []string{"json"}},
			{"admin cleanup formats", []string{"admin", "admin-api-keys", "cleanup", "--format", "j"}, []string{"json"}},
			{"profile field", []string{"profile", "set", "work", "--unset", "p"}, []string{"project"}},
			{"key owner access", []string{"org", "keys", "list", "--owner-project-access", "i"}, []string{"inactive"}},
			{"org setup residency", []string{"org", "projects", "bootstrap", "--residency", "EU"}, []string{"EU_STORAGE_PROCESSING"}},
			{"project residency", []string{"admin", "org", "projects", "create", "--residency", "JP"}, []string{"JP_STORAGE", "JP_STORAGE_PROCESSING"}},
			{"org setup tools", []string{"org", "projects", "bootstrap", "--disable-tool=w"}, []string{"web_search"}},
			{"setup tools", []string{"projects", "setup", "--enable-tool", "m"}, []string{"mcp"}},
			{"setup models", []string{"projects", "setup", "--model-permission-mode", "a"}, []string{"allow_list"}},
			{"org cost comparison", []string{"org", "costs", "report", "--compare", ""}, []string{"previous"}},
			{"org costs formats", []string{"org", "costs", "report", "--format", ""}, []string{"auto", "text", "json"}},
			{"auth status formats", []string{"auth", "status", "--format", ""}, []string{"auto", "text", "json"}},
			{"doctor formats", []string{"doctor", "--format", ""}, []string{"auto", "text", "json"}},
			{"doctor error formats", []string{"doctor", "--format-error", ""}, []string{"auto", "text", "explore", "json", "jsonl", "pretty", "raw", "yaml"}},
			{"all formats", []string{"--format", ""}, []string{"auto", "text", "explore", "json", "jsonl", "pretty", "raw", "yaml"}},
			{"format prefix", []string{"--format", "j"}, []string{"json", "jsonl"}},
			{"error format prefix", []string{"--format-error", "j"}, []string{"json", "jsonl"}},
			{"assigned format", []string{"--format=j"}, []string{"json", "jsonl"}},
			{"empty assigned format", []string{"--format="}, []string{"auto", "text", "explore", "json", "jsonl", "pretty", "raw", "yaml"}},
			{"assigned error format", []string{"--format-error=r"}, []string{"raw"}},
			{"nested root format", []string{"responses", "create", "--format", "j"}, []string{"json", "jsonl"}},
			{"group root format", []string{"responses", "--format", "j"}, []string{"json", "jsonl"}},
			{"earlier root flags", []string{"--format", "json", "--organization=org-synthetic", "files", "upload", "--purpose", "b"}, []string{"batch"}},
			{"interspersed root flag", []string{"files", "--format", "json", "upload", "--purpose", "v"}, []string{"vision"}},
			{"command alias", []string{"audio:transcriptions", "create", "--format", "j"}, []string{"json", "jsonl"}},
			{"shortcut", []string{"transcribe", "--format-error", "t"}, []string{"text"}},
			{"codex formats", []string{"codex", "--format", ""}, []string{"auto", "text", "json"}},
			{"cost report formats", []string{"costs", "report", "--format", ""}, []string{"auto", "text", "json"}},
			{"cost report error formats", []string{"costs", "report", "--format-error=j"}, []string{"json", "jsonl"}},
			{"cost report grouping", []string{"costs", "report", "--group-by", ""}, []string{"project", "line-item"}},
			{"cost report export", []string{"costs", "report", "--export", ""}, []string{"csv"}},
			{"project setup formats", []string{"projects", "setup", "--format", ""}, []string{"auto", "text", "json", "jsonl", "pretty", "raw", "yaml"}},
			{"admin setup formats", []string{"admin", "projects", "setup", "--format", "j"}, []string{"json", "jsonl"}},
			{"rotation owner", []string{"org", "keys", "rotation-plan", "--owner", "s"}, []string{"service-account"}},
			{"rotation formats", []string{"org", "keys", "rotation-plan", "--format", "j"}, []string{"json"}},
			{"nested setup role", []string{"admin", "organization", "projects", "setup", "--role", ""}, []string{"member", "owner"}},
			{"compatibility setup role", []string{"admin:organization:projects", "setup", "--role", "o"}, []string{"owner"}},
			{"org usage period", []string{"org", "usage", "report", "--period", "last"}, []string{"last-month"}},
			{"org costs period", []string{"org", "costs", "report", "--period", ""}, []string{"last-month"}},
			{"usage summary formats", []string{"usage", "summary", "--format", ""}, []string{"auto", "text", "json"}},
			{"usage report formats", []string{"admin", "usage", "report", "--format", ""}, []string{"auto", "text", "json"}},
			{"usage report grouping", []string{"admin", "usage", "report", "--group-by", ""}, []string{"project", "user", "api-key", "model"}},
			{"usage report activities", []string{"admin", "usage", "report", "--activity", ""}, []string{"all", "audio-speeches", "audio-transcriptions", "code-interpreter-sessions", "completions", "decisions", "embeddings", "file-search-calls", "images", "moderations", "vector-stores", "web-search-calls"}},
			{"nested usage report export", []string{"admin", "organization", "usage", "report", "--export", ""}, []string{"csv"}},
			{"compatibility usage report formats", []string{"admin:organization:usage", "report", "--format", "j"}, []string{"json"}},
			{"audit formats", []string{"admin", "audit", "--format", ""}, []string{"auto", "text", "json"}},
			{"tokenizer editor formats", []string{"tokenizer", "--format", ""}, []string{"auto", "text"}},
			{"tokenizer count formats", []string{"tokenizer", "count", "--format", ""}, []string{"auto", "text", "json"}},
			{"tokenizer inspect formats", []string{"tokenizer", "inspect", "--format", ""}, []string{"auto", "text", "json"}},
			{"tokenizer encodings formats", []string{"tokenizer", "encodings", "--format", ""}, []string{"auto", "text", "json"}},
			{"tokenizer licenses formats", []string{"tokenizer", "licenses", "--format", ""}, []string{"auto", "text", "json"}},
			{"image preview formats", []string{"images", "preview", "--format", ""}, []string{"auto", "text"}},
			{"image inline on formats", []string{"images", "inline", "on", "--format", ""}, []string{"auto", "text"}},
			{"image inline off formats", []string{"images", "inline", "off", "--format", ""}, []string{"auto", "text"}},
			{"image preview error formats", []string{"images", "preview", "--format-error=j"}, []string{"json", "jsonl"}},
			{"codex assigned format", []string{"codex", "--format=j"}, []string{"json"}},
			{"tokenizer assigned format", []string{"tokenizer", "count", "--format=j"}, []string{"json"}},
			{"count encoding", []string{"tokenizer", "count", "--encoding", "o2"}, []string{"o200k_base"}},
			{"inspect assigned encoding", []string{"tokenizer", "inspect", "--encoding=cl"}, []string{"cl100k_base"}},
			{"codex error formats", []string{"codex", "--format-error", ""}, []string{"auto", "text", "explore", "json", "jsonl", "pretty", "raw", "yaml"}},
			{"tokenizer editor error formats", []string{"tokenizer", "--format-error", ""}, []string{"auto", "text", "explore", "json", "jsonl", "pretty", "raw", "yaml"}},
			{"tokenizer child error format", []string{"tokenizer", "count", "--format-error=j"}, []string{"json", "jsonl"}},
			{"upload purposes", []string{"files", "upload", "--purpose", ""}, []string{"assistants", "batch", "evals", "user_data", "vision"}},
			{"multipart purposes", []string{"uploads", "create", "--purpose", ""}, []string{"assistants", "batch", "vision"}},
			{"speech formats", []string{"audio", "speech", "create", "--response-format", ""}, []string{"wav", "pcm"}},
			{"speech stream formats", []string{"speak", "--stream-format="}, []string{"audio"}},
			{"transcription formats", []string{"transcribe", "--response-format", ""}, []string{"json"}},
			{"translation formats", []string{"audio:translations", "create", "--response-format", ""}, []string{"json", "text"}},
			{"embedding encodings", []string{"embeddings", "create", "--encoding-format", ""}, []string{"float", "base64"}},
			{"assigned embedding encoding", []string{"embeddings", "create", "--encoding-format=b"}, []string{"base64"}},
			{"legacy create purposes", []string{"files", "create", "--purpose", ""}, []string{"assistants", "batch", "evals", "user_data", "vision"}},
			{"assigned purpose", []string{"files", "upload", "--purpose=u"}, []string{"user_data"}},
			{"empty assigned purpose", []string{"files", "upload", "--purpose="}, []string{"assistants", "batch", "evals", "user_data", "vision"}},
			{"list purposes", []string{"files", "list", "--purpose", ""}, []string{"assistants", "assistants_output", "batch", "batch_output", "evals", "user_data", "vision"}},
			{"list output purpose", []string{"files", "list", "--purpose=batch_"}, []string{"batch_output"}},
			{"file list order", []string{"files", "list", "--order="}, []string{"asc", "desc"}},
			{"stored export order", []string{"chat", "completions", "export", "--order", ""}, []string{"asc", "desc"}},
			{"stored export formats", []string{"chat:completions", "export", "--format", ""}, []string{"auto", "jsonl"}},
			// This case models a shell-decoded preceding filename.
			// Current-token quotes have separate coverage below.
			{"quoted filename precedes value", []string{"files", "upload", "upload space.txt", "--purpose", "u"}, []string{"user_data"}},
		} {
			t.Run(style+"/"+tc.name, func(t *testing.T) {
				prefix := ""
				if name, _, assigned := strings.Cut(tc.args[len(tc.args)-1], "="); assigned && style != "bash" {
					prefix = name + "="
				}
				want := ""
				for _, value := range tc.values {
					want += prefix + value + "\n"
				}
				got := runMainDispatchWithEnv(t, style, []string{"OPENAI_CLI_COMPLETION_STATIC_VALUES=1"}, mainCompletionArgs(style, tc.args...)...)
				if got != (mainDispatchResult{stdout: want}) {
					t.Fatalf("completion got %+v; want stdout %q and status 0", got, want)
				}
			})
		}
	}
}

func TestMainFilePurposeCompletionDescriptions(t *testing.T) {
	type purpose struct{ value, description string }
	batchInput := purpose{"batch", "Batch API input"}
	batchOutput := purpose{"batch_output", "Batch API output"}
	allPurposes := []purpose{
		{"assistants", "Assistants API input"},
		{"assistants_output", "Assistants API output"},
		batchInput, batchOutput,
		{"evals", "Evaluation datasets"},
		{"user_data", "General-purpose file"},
		{"vision", "Image inputs"},
	}
	env := []string{
		"OPENAI_CLI_COMPLETION_STATIC_VALUES=1",
		"OPENAI_CLI_COMPLETION_DESCRIPTIONS=1",
		"OPENAI_BASE_URL=invalid-completion-url",
	}
	for _, style := range []string{"bash", "zsh", "fish", "pwsh"} {
		for _, tc := range []struct {
			args     []string
			purposes []purpose
		}{
			{[]string{"files", "list", "--purpose", ""}, allPurposes},
			{[]string{"uploads", "create", "--purpose", "b"}, []purpose{batchInput}},
			{[]string{"files", "list", "--purpose=b"}, []purpose{batchInput, batchOutput}},
			{[]string{"files", "create", "--purpose", "b"}, []purpose{batchInput}},
			{[]string{"files", "upload", "sample.jsonl", "--purpose=b"}, []purpose{batchInput}},
		} {
			t.Run(style+"/"+strings.Join(tc.args, " "), func(t *testing.T) {
				var want strings.Builder
				for _, p := range tc.purposes {
					if style != "bash" && strings.HasPrefix(tc.args[len(tc.args)-1], "--purpose=") {
						want.WriteString("--purpose=")
					}
					want.WriteString(p.value)
					switch style {
					case "zsh":
						want.WriteString(":" + p.description)
					case "fish", "pwsh":
						want.WriteString("\t" + p.description)
					}
					want.WriteByte('\n')
				}
				got := runMainDispatchWithEnv(t, style, env, mainCompletionArgs(style, tc.args...)...)
				if got != (mainDispatchResult{stdout: want.String()}) {
					t.Fatalf("completion got %+v; want stdout %q and exit 0", got, want.String())
				}
			})
		}
	}
}

func TestMainAdminCompletionDescriptions(t *testing.T) {
	const hint = "Admin API key required"
	env := []string{"OPENAI_CLI_COMPLETION_DESCRIPTIONS=1", "OPENAI_BASE_URL=invalid-completion-url"}
	for _, style := range []string{"zsh", "fish", "pwsh"} {
		separator := "\t"
		if style == "zsh" {
			separator = ":"
		}
		for _, path := range []string{"admin organization projects", "projects"} {
			t.Run(style+"/"+path, func(t *testing.T) {
				args := append(strings.Fields(path), "lis")
				got := runMainDispatchWithEnv(t, style, env, mainCompletionArgs(style, args...)...)
				if got.code != 0 || got.stderr != "" || !strings.HasPrefix(got.stdout, "list"+separator+hint) {
					t.Fatalf("completion for %s lacks the Admin requirement: %+v", path, got)
				}
			})
		}
	}
}

func TestMainModelCompletion(t *testing.T) {
	textModels := []string{"gpt-6-luna", "gpt-6.1-terra", "gpt-6.2-astra", "gpt-6.2-sol"}
	imageModels := []string{"gpt-image-2.6-flare", "gpt-image-2.6-sunburst"}
	for _, style := range []string{"bash", "zsh", "fish", "pwsh"} {
		for _, tc := range []struct {
			name string
			args []string
			want []string
		}{
			{"responses empty value", []string{"responses", "create", "--model", ""}, textModels},
			{"responses empty assignment", []string{"responses", "create", "--model="}, textModels},
			{"responses prefix", []string{"responses", "create", "--model", "gpt-6.2"}, []string{"gpt-6.2-astra", "gpt-6.2-sol"}},
			{"responses assigned prefix", []string{"responses", "create", "--model=gpt-6.2-s"}, []string{"gpt-6.2-sol"}},
			{"unknown model", []string{"responses", "create", "--model", "future-model"}, nil},
			{"chat", []string{"chat", "completions", "create", "--model", ""}, textModels},
			{"chat compatibility route", []string{"chat:completions", "create", "--model", ""}, textModels},
			{"chat filter", []string{"chat", "completions", "list", "--model", ""}, nil},
			{"embedding", []string{"embeddings", "create", "--model", "text-"}, []string{"text-embedding-3-large", "text-embedding-3-small"}},
			{"moderation", []string{"moderations", "create", "--model", ""}, []string{"omni-moderation-latest"}},
			{"image generation", []string{"images", "generate", "--model", "gpt-"}, imageModels},
			{"image editing", []string{"images", "edit", "--model", "gpt-"}, imageModels},
			{"retired image variation", []string{"images", "create-variation", "--model", ""}, nil},
			{"speech", []string{"audio", "speech", "create", "--model", ""}, []string{"gpt-realtime-2.1-mini"}},
			{"speech shortcut", []string{"speak", "--model", "gpt-r"}, []string{"gpt-realtime-2.1-mini"}},
			{"translation", []string{"audio", "translations", "create", "--model", ""}, []string{"gpt-realtime-translate"}},
			{"translation shortcut", []string{"translate", "--model", ""}, []string{"gpt-realtime-translate"}},
			{"transcription", []string{"audio", "transcriptions", "create", "--model", ""}, []string{"gpt-transcribe"}},
			{"transcription shortcut", []string{"transcribe", "--model", ""}, []string{"gpt-transcribe"}},
			{"model lookup", []string{"models", "retrieve", "--model", ""}, nil},
			{"beta responses", []string{"beta", "responses", "create", "--model", ""}, nil},
		} {
			t.Run(style+"/"+tc.name, func(t *testing.T) {
				want := mainDispatchResult{code: 11}
				if len(tc.want) != 0 {
					want.code = 0
				}
				prefix := ""
				if name, _, assigned := strings.Cut(tc.args[len(tc.args)-1], "="); assigned && style != "bash" {
					prefix = name + "="
				}
				for _, value := range tc.want {
					want.stdout += prefix + value + "\n"
				}
				env := []string{"OPENAI_CLI_COMPLETION_STATIC_VALUES=1"}
				got := runMainDispatchWithEnv(t, style, env, mainCompletionArgs(style, tc.args...)...)
				if got != want {
					t.Fatalf("model completion got %+v; want %+v", got, want)
				}
			})
		}
	}
}

func TestMainCompletionValuesPreserveWordBoundaries(t *testing.T) {
	env := []string{
		"OPENAI_CLI_COMPLETION_STATIC_VALUES=1",
		"OPENAI_CLI_COMPLETION_PRESERVE_WORDS=1",
		"OPENAI_CLI_COMPLETION_FILE_VALUES=1",
	}
	for _, style := range []string{"bash", "zsh", "fish", "pwsh"} {
		for _, tc := range []struct {
			name string
			args []string
			want mainDispatchResult
		}{
			{"colon input before format", []string{"responses", "create", "--input", ":", "--format", "j"}, mainDispatchResult{stdout: "json\njsonl\n"}},
			{"colon organization before purpose", []string{"--organization", ":", "files", "upload", "--purpose", "u"}, mainDispatchResult{stdout: "user_data\n"}},
			{"alias before format", []string{"chat:completions", "create", "--format", "j"}, mainDispatchResult{stdout: "json\njsonl\n"}},
			{"literal colon format value", []string{"--format", ":"}, mainDispatchResult{code: 11}},
			{"separate command colon", []string{"chat", ":", "comple"}, mainDispatchResult{code: 11}},
			{"root end of options", []string{"--", "--format=j"}, mainDispatchResult{}},
			{"nested end of options", []string{"responses", "create", "--", "--format=j"}, mainDispatchResult{}},
			{"literal upload path", []string{"files", "upload", "--", "--purpose=u"}, mainDispatchResult{code: 10}},
		} {
			t.Run(style+"/"+tc.name, func(t *testing.T) {
				got := runMainDispatchWithEnv(t, style, env, mainCompletionArgs(style, tc.args...)...)
				if got != tc.want {
					t.Fatalf("combined capabilities changed argument boundaries: got %+v; want %+v", got, tc.want)
				}
			})
		}
	}
}

func TestMainCompletionValuesPreserveOtherInputs(t *testing.T) {
	for _, style := range []string{"bash", "zsh", "fish", "pwsh"} {
		for _, tc := range []struct {
			args []string
			want mainDispatchResult
		}{
			{[]string{"--format", "unknown"}, mainDispatchResult{code: 11}},
			{[]string{"--format=unknown"}, mainDispatchResult{code: 11}},
			{[]string{"translate", "--response-format", "diarized"}, mainDispatchResult{code: 11}},
			{[]string{"images", "edit", "--mask", "fixture"}, mainDispatchResult{code: 10}},
			{[]string{"audio:transcriptions", "create", "--file=fixture"}, mainDispatchResult{code: 10, stdout: "--file=\n"}},
			{[]string{"batches", "submit", "fixture"}, mainDispatchResult{code: 10}},
			{[]string{"batches", "submit", "--file", "one", "fixture"}, mainDispatchResult{code: 11}},
			{[]string{"batches", "submit", "one", "fixture"}, mainDispatchResult{code: 11}},
			{[]string{"codex", "--format=jsonl"}, mainDispatchResult{code: 11}},
			{[]string{"tokenizer", "--format", "j"}, mainDispatchResult{code: 11}},
			{[]string{"tokenizer", "inspect", "--format", "y"}, mainDispatchResult{code: 11}},
			{[]string{"images", "preview", "--format=j"}, mainDispatchResult{code: 11}},
			{[]string{"images", "inline", "on", "--format", "j"}, mainDispatchResult{code: 11}},
			{[]string{"images", "inline", "off", "--format", "y"}, mainDispatchResult{code: 11}},
			{[]string{"files", "upload", "--purpose", "batch_output"}, mainDispatchResult{code: 11}},
			{[]string{"files", "create", "--purpose=fine-tune-results"}, mainDispatchResult{code: 11}},
			{[]string{"responses", "create", "--model", "j"}, mainDispatchResult{code: 11}},
			{[]string{"responses", "create", "--model=j"}, mainDispatchResult{code: 11}},
			{[]string{"responses", "create", "--", "--format=j"}, mainDispatchResult{}},
			{[]string{"--", "--format=j"}, mainDispatchResult{}},
			{[]string{"files", "upload", "--purpose", "batch", "--file", "j"}, mainDispatchResult{code: 10}},
			{[]string{"files", "upload", "--purpose", "batch", "--file=j"}, mainDispatchResult{code: 10, stdout: "--file=\n"}},
			{[]string{"files", "upload", "--purpose", "batch", "j"}, mainDispatchResult{code: 10}},
			{[]string{"files", "upload", "--purpose", "batch", "--", "--purpose=j"}, mainDispatchResult{code: 10}},
		} {
			t.Run(style+"/"+strings.Join(tc.args, " "), func(t *testing.T) {
				got := runMainDispatchWithEnv(t, style, []string{"OPENAI_CLI_COMPLETION_FILE_VALUES=1", "OPENAI_CLI_COMPLETION_STATIC_VALUES=1"}, mainCompletionArgs(style, tc.args...)...)
				if got != tc.want {
					t.Fatalf("completion got %+v; want %+v", got, tc.want)
				}
			})
		}
	}
}

func TestMainCompletionValuesAdapterCompatibility(t *testing.T) {
	for _, marker := range []struct {
		name string
		env  []string
	}{
		{"missing", nil},
		{"empty", []string{"OPENAI_CLI_COMPLETION_STATIC_VALUES="}},
		{"zero", []string{"OPENAI_CLI_COMPLETION_STATIC_VALUES=0"}},
		{"true", []string{"OPENAI_CLI_COMPLETION_STATIC_VALUES=true"}},
		{"two", []string{"OPENAI_CLI_COMPLETION_STATIC_VALUES=2"}},
	} {
		for _, style := range []string{"bash", "zsh", "fish", "pwsh"} {
			for _, tc := range []struct {
				args []string
				want string
			}{
				{[]string{"--format", "j"}, "json\njsonl\n"},
				{[]string{"--format=j"}, "--format=json\n--format=jsonl\n"},
				{[]string{"--format-error=y"}, "--format-error=yaml\n"},
				{[]string{"files", "upload", "--purpose=u"}, "--purpose=user_data\n"},
			} {
				t.Run(marker.name+"/"+style+"/"+strings.Join(tc.args, " "), func(t *testing.T) {
					want := mainDispatchResult{stdout: tc.want}
					if style == "bash" || style == "zsh" {
						want = mainDispatchResult{code: 11}
					}
					got := runMainDispatchWithEnv(t, style, marker.env, mainCompletionArgs(style, tc.args...)...)
					if got != want {
						t.Fatalf("adapter marker changed completion: got %+v; want %+v", got, want)
					}
				})
			}
			t.Run(marker.name+"/"+style+"/command", func(t *testing.T) {
				got := runMainDispatchWithEnv(t, style, marker.env, mainCompletionArgs(style, "models", "li")...)
				name, _, _ := strings.Cut(got.stdout, ":")
				name, _, _ = strings.Cut(name, "\t")
				if got.code != 0 || got.stderr != "" || strings.TrimSuffix(name, "\n") != "list" {
					t.Fatalf("static marker changed command completion: %+v", got)
				}
			})
			t.Run(marker.name+"/"+style+"/file", func(t *testing.T) {
				env := append([]string{"OPENAI_CLI_COMPLETION_FILE_VALUES=1"}, marker.env...)
				got := runMainDispatchWithEnv(t, style, env, mainCompletionArgs(style, "files", "upload", "--file", "fixture")...)
				if got != (mainDispatchResult{code: 10}) {
					t.Fatalf("static marker changed file completion: %+v", got)
				}
			})
		}
	}
}

func TestMainCompletionValuesDirectoryCollisions(t *testing.T) {
	for _, tc := range []struct {
		name, directory, replacementPrefix string
		args                               []string
		values                             string
		suppress                           bool
	}{
		{"separated", "yaml", "", []string{"--format", "y"}, "yaml\n", true},
		{"assigned", "yaml", "", []string{"--format=y"}, "yaml\n", true},
		{"whole set", "json", "", []string{"--format", "j"}, "json\njsonl\n", true},
		{"restored assignment", "--format=yaml", "--format=", []string{"--format=y"}, "yaml\n", true},
		{"unrestored assignment", "--format=yaml", "", []string{"--format=y"}, "yaml\n", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Chdir(t.TempDir())
			if err := os.Mkdir(tc.directory, 0o700); err != nil {
				t.Fatal(err)
			}
			for _, style := range []string{"bash", "zsh", "fish", "pwsh"} {
				t.Run(style, func(t *testing.T) {
					env := []string{"OPENAI_CLI_COMPLETION_STATIC_VALUES=1", "OPENAI_CLI_COMPLETION_BASH_VALUE_PREFIX=" + tc.replacementPrefix}
					want := mainDispatchResult{stdout: tc.values}
					if style == "bash" && tc.suppress {
						want = mainDispatchResult{code: 11}
					} else if style != "bash" && strings.Contains(tc.args[len(tc.args)-1], "=") {
						want.stdout = "--format=" + strings.ReplaceAll(strings.TrimSuffix(tc.values, "\n"), "\n", "\n--format=") + "\n"
					}
					got := runMainDispatchWithEnv(t, style, env, mainCompletionArgs(style, tc.args...)...)
					if got != want {
						t.Fatalf("directory collision got %+v; want %+v", got, want)
					}
				})
			}
		})
	}
	t.Run("replacement prefix does not bypass old adapter gate", func(t *testing.T) {
		t.Chdir(t.TempDir())
		for _, style := range []string{"bash", "zsh", "fish", "pwsh"} {
			want := mainDispatchResult{stdout: "--format=text\n"}
			if style == "bash" || style == "zsh" {
				want = mainDispatchResult{code: 11}
			}
			got := runMainDispatchWithEnv(t, style, []string{"OPENAI_CLI_COMPLETION_BASH_VALUE_PREFIX=--format="}, mainCompletionArgs(style, "--format=t")...)
			if got != want {
				t.Fatalf("%s replacement prefix bypassed adapter gate: got %+v; want %+v", style, got, want)
			}
		}
	})
}

func TestMainCompletionValuesDirectoryScope(t *testing.T) {
	for _, style := range []string{"bash", "zsh", "fish", "pwsh"} {
		for _, tc := range []struct {
			name  string
			args  []string
			names []string
			code  int
		}{
			{"flags", []string{"--forma"}, []string{"--format", "--format-error"}, 0},
			{"commands", []string{"models", "li"}, []string{"list"}, 0},
			{"flags after flag-like data", []string{"--organization", "--format", "--forma"}, []string{"--format", "--format-error"}, 0},
			{"commands after flag-like data", []string{"--organization", "--format", "models", "li"}, []string{"list"}, 0},
			{"files", []string{"files", "upload", "--file", "y"}, nil, 10},
		} {
			t.Run(style+"/"+tc.name, func(t *testing.T) {
				t.Chdir(t.TempDir())
				env := []string{"OPENAI_CLI_COMPLETION_STATIC_VALUES=1", "OPENAI_CLI_COMPLETION_FILE_VALUES=1"}
				args := mainCompletionArgs(style, tc.args...)
				before := runMainDispatchWithEnv(t, style, env, args...)
				if before.code != tc.code || before.stderr != "" {
					t.Fatalf("completion control failed: %+v", before)
				}
				names := make(map[string]bool)
				if before.stdout != "" {
					for _, line := range strings.Split(strings.TrimSuffix(before.stdout, "\n"), "\n") {
						name, _, _ := strings.Cut(line, ":")
						name, _, _ = strings.Cut(name, "\t")
						names[name] = true
					}
				}
				if len(names) != len(tc.names) {
					t.Fatalf("unexpected control candidates: %+v", before)
				}
				for _, name := range tc.names {
					if !names[name] {
						t.Fatalf("control lacks candidate %q: %+v", name, before)
					}
				}
				for _, directory := range []string{"yaml", "json", "list", "--format"} {
					if err := os.Mkdir(directory, 0o700); err != nil {
						t.Fatal(err)
					}
				}
				if got := runMainDispatchWithEnv(t, style, env, args...); got != before {
					t.Fatalf("directories changed non-static completion: got %+v; want %+v", got, before)
				}
			})
		}
	}
}

func TestMainCompletionValuesCallerDirectory(t *testing.T) {
	for _, replacementPrefix := range []string{"", "--format="} {
		for _, collisionLocation := range []string{"caller", "backend"} {
			t.Run(collisionLocation+"/"+replacementPrefix, func(t *testing.T) {
				root := t.TempDir()
				caller, backend := filepath.Join(root, "caller"), filepath.Join(root, "backend")
				for _, directory := range []string{caller, backend} {
					if err := os.Mkdir(directory, 0o700); err != nil {
						t.Fatal(err)
					}
				}
				if err := os.Mkdir(filepath.Join(root, collisionLocation, replacementPrefix+"yaml"), 0o700); err != nil {
					t.Fatal(err)
				}
				t.Chdir(backend)
				env := []string{
					"OPENAI_CLI_COMPLETION_STATIC_VALUES=1",
					"OPENAI_CLI_COMPLETION_BASH_VALUE_PREFIX=" + replacementPrefix,
					"OPENAI_CLI_COMPLETION_BASH_CWD=" + caller,
				}
				want := mainDispatchResult{stdout: "yaml\n"}
				if collisionLocation == "caller" {
					want = mainDispatchResult{code: 11}
				}
				got := runMainDispatchWithEnv(t, "bash", env, mainCompletionArgs("bash", "--format=y")...)
				if got != want {
					t.Fatalf("completion used the wrong directory: got %+v; want %+v", got, want)
				}
			})
		}
	}
}

func TestMainCompletionValuesBashCallerDirectoryCapture(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("This Bash callback test requires Unix executable wrappers and newline directory names.")
	}
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("Bash is unavailable")
	}
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	adapter := runMainDispatch(t, "bash", "openai", "@completion", "bash")
	if adapter.code != 0 || adapter.stderr != "" || adapter.stdout == "" {
		t.Fatalf("adapter generation failed: %+v", adapter)
	}
	for _, tc := range []struct {
		name, collision, candidates string
		failedPwd, command          bool
	}{
		{"caller-only newline", "caller", "", false, false},
		{"backend-only newline", "backend", "yaml\n", false, false},
		{"failed pwd static", "", "", true, false},
		{"failed pwd command", "", "list\n", true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			caller, backend, bindir := filepath.Join(root, "caller\n"), filepath.Join(root, "backend"), filepath.Join(root, "bin")
			for _, directory := range []string{caller, backend, bindir} {
				if err := os.Mkdir(directory, 0o700); err != nil {
					t.Fatal(err)
				}
			}
			if tc.collision != "" {
				directory := backend
				if tc.collision == "caller" {
					directory = caller
				}
				if err := os.Mkdir(filepath.Join(directory, "yaml"), 0o700); err != nil {
					t.Fatal(err)
				}
			}
			adapterPath := filepath.Join(root, "adapter.bash")
			if err := os.WriteFile(adapterPath, []byte(adapter.stdout), 0o600); err != nil {
				t.Fatal(err)
			}
			const wrapper = `#!/bin/sh
printf '%s' "$OPENAI_CLI_COMPLETION_BASH_CWD" > "$COMPLETION_TEST_CWD"
printf '%s' "$OPENAI_CLI_COMPLETION_STATIC_VALUES" > "$COMPLETION_TEST_MARKER"
cd "$COMPLETION_TEST_BACKEND" || exit 91
exec "$COMPLETION_TEST_BINARY" -test.run='^TestMainDispatchProcess$' -- openai "$@"
`
			if err := os.WriteFile(filepath.Join(bindir, "openai"), []byte(wrapper), 0o700); err != nil {
				t.Fatal(err)
			}
			const probe = `
source "$COMPLETION_TEST_ADAPTER" || exit 92
if [[ "$COMPLETION_TEST_FAILED_PWD" == 1 ]]; then pwd() { return 1; }; fi
if [[ "$COMPLETION_TEST_COMMAND" == 1 ]]; then
  COMP_LINE='openai models li'
  COMP_WORDS=(openai models li)
else
  COMP_LINE='openai --format y'
  COMP_WORDS=(openai --format y)
fi
COMP_CWORD=2
COMP_POINT=${#COMP_LINE}
__openai_bash_autocomplete openai "${COMP_WORDS[2]}" "${COMP_WORDS[1]}"
for candidate in "${COMPREPLY[@]}"; do printf '%s\n' "$candidate"; done
`
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			process := exec.CommandContext(ctx, bash, "--noprofile", "--norc", "-c", probe)
			process.Dir = caller
			process.WaitDelay = 2 * time.Second
			process.Env = []string{
				"PATH=" + bindir + ":/usr/bin:/bin", "HOME=" + root, "LC_ALL=C", "GOMAXPROCS=2",
				"OPENAI_CLI_MAIN_DISPATCH_PROCESS=1", "OPENAI_BASE_URL=invalid-completion-url",
				"COMPLETION_TEST_BINARY=" + binary, "COMPLETION_TEST_BACKEND=" + backend,
				"COMPLETION_TEST_ADAPTER=" + adapterPath,
				"COMPLETION_TEST_CWD=" + filepath.Join(root, "cwd"),
				"COMPLETION_TEST_MARKER=" + filepath.Join(root, "marker"),
			}
			if tc.failedPwd {
				process.Env = append(process.Env, "COMPLETION_TEST_FAILED_PWD=1")
			}
			if tc.command {
				process.Env = append(process.Env, "COMPLETION_TEST_COMMAND=1")
			}
			var stdout, stderr bytes.Buffer
			process.Stdout, process.Stderr = &stdout, &stderr
			if err := process.Run(); err != nil || ctx.Err() != nil || stderr.Len() != 0 || stdout.String() != tc.candidates {
				t.Fatalf("Bash callback failed: error=%v context=%v stdout=%q stderr=%q", err, ctx.Err(), stdout.String(), stderr.String())
			}
			wantDirectory, err := filepath.EvalSymlinks(caller)
			if err != nil {
				t.Fatal(err)
			}
			wantMarker := "1"
			if tc.failedPwd {
				wantDirectory, wantMarker = "", "0"
			}
			for name, want := range map[string]string{"cwd": wantDirectory, "marker": wantMarker} {
				got, err := os.ReadFile(filepath.Join(root, name))
				if err != nil || string(got) != want {
					t.Fatalf("callback %s bytes changed: got %q error=%v; want %q", name, got, err, want)
				}
			}
		})
	}
}

func TestMainCompletionValuesQuotedArguments(t *testing.T) {
	for _, style := range []string{"zsh", "fish"} {
		for _, quote := range []string{"'", `"`} {
			for _, closing := range []string{"", quote} {
				for _, tc := range []struct {
					path        []string
					flag, value string
					completion  string
				}{
					{nil, "--format", "j", "json\njsonl\n"},
					{nil, "--format", "", "auto\ntext\nexplore\njson\njsonl\npretty\nraw\nyaml\n"},
					{[]string{"files", "upload"}, "--purpose", "u", "user_data\n"},
					{[]string{"files", "upload"}, "--purpose", "", "assistants\nbatch\nevals\nuser_data\nvision\n"},
				} {
					for _, form := range []string{"separated", "assigned", "whole assignment"} {
						args := append([]string(nil), tc.path...)
						want := tc.completion
						switch form {
						case "separated":
							args = append(args, tc.flag, quote+tc.value+closing)
						case "assigned":
							args = append(args, tc.flag+"="+quote+tc.value+closing)
						case "whole assignment":
							args = append(args, quote+tc.flag+"="+tc.value+closing)
						}
						if form != "separated" {
							want = tc.flag + "=" + strings.ReplaceAll(strings.TrimSuffix(want, "\n"), "\n", "\n"+tc.flag+"=") + "\n"
						}
						t.Run(style+"/"+form+"/"+strings.Join(args, " "), func(t *testing.T) {
							got := runMainDispatchWithEnv(t, style, []string{"OPENAI_CLI_COMPLETION_STATIC_VALUES=1"}, mainCompletionArgs(style, args...)...)
							if got != (mainDispatchResult{stdout: want}) {
								t.Fatalf("quoted completion got %+v; want stdout %q and status 0", got, want)
							}
						})
					}
				}
			}
		}
	}
}

func TestMainCompletionValuesQuotesPreserveOtherInputs(t *testing.T) {
	for _, style := range []string{"bash", "zsh", "fish", "pwsh"} {
		for _, tc := range []struct {
			args []string
			want mainDispatchResult
		}{
			{[]string{"responses", "create", "--model", `'j'`}, mainDispatchResult{code: 11}},
			{[]string{"responses", "create", `--model="j"`}, mainDispatchResult{code: 11}},
			{[]string{"responses", "create", `'--model=j'`}, mainDispatchResult{}},
			{[]string{"files", "upload", "--file", `"fixture"`}, mainDispatchResult{code: 10}},
			{[]string{"files", "upload", `--file='fixture'`}, mainDispatchResult{code: 10, stdout: "--file=\n"}},
			{[]string{`'--mtls-client-cert-file=fixture'`}, mainDispatchResult{}},
			{[]string{"responses", "create", "--", `'--format=j'`}, mainDispatchResult{}},
		} {
			t.Run(style+"/"+strings.Join(tc.args, " "), func(t *testing.T) {
				got := runMainDispatchWithEnv(t, style, []string{"OPENAI_CLI_COMPLETION_FILE_VALUES=1", "OPENAI_CLI_COMPLETION_STATIC_VALUES=1"}, mainCompletionArgs(style, tc.args...)...)
				if got != tc.want {
					t.Fatalf("quoted control got %+v; want %+v", got, tc.want)
				}
			})
		}
	}
	// Bash and PowerShell dispatch decoded values. Remaining quotes are literal data.
	for _, style := range []string{"bash", "pwsh"} {
		for _, tc := range []struct {
			args []string
			code int
		}{
			{[]string{"--format", `'j`}, 11},
			{[]string{"--format", `"j"`}, 11},
			{[]string{`--format='j'`}, 11},
			{[]string{`'--format=j'`}, 0},
		} {
			t.Run(style+" literal/"+strings.Join(tc.args, " "), func(t *testing.T) {
				got := runMainDispatchWithEnv(t, style, []string{"OPENAI_CLI_COMPLETION_STATIC_VALUES=1"}, mainCompletionArgs(style, tc.args...)...)
				if got != (mainDispatchResult{code: tc.code}) {
					t.Fatalf("completion interpreted literal quotes as shell syntax: %+v", got)
				}
			})
		}
	}
}

func TestMainCompletionValuesPreserveLiteralInnerQuotes(t *testing.T) {
	for _, tc := range []struct {
		path        []string
		flag, value string
	}{
		{nil, "--format", "y"},
		{[]string{"files", "list"}, "--purpose", "u"},
	} {
		for _, quotes := range []struct{ outer, inner string }{{"'", `"`}, {`"`, "'"}} {
			value := quotes.inner + tc.value + quotes.inner
			for _, closing := range []string{"", quotes.outer} {
				for _, form := range []string{"separated", "assigned", "whole assignment"} {
					args := append([]string(nil), tc.path...)
					code := 11
					switch form {
					case "separated":
						args = append(args, tc.flag, quotes.outer+value+closing)
					case "assigned":
						args = append(args, tc.flag+"="+quotes.outer+value+closing)
					case "whole assignment":
						args = append(args, quotes.outer+tc.flag+"="+value+closing)
						code = 0
					}
					t.Run("zsh/"+form+"/"+strings.Join(args, " "), func(t *testing.T) {
						got := runMainDispatchWithEnv(t, "zsh", []string{"OPENAI_CLI_COMPLETION_STATIC_VALUES=1"}, mainCompletionArgs("zsh", args...)...)
						if got != (mainDispatchResult{code: code}) {
							t.Fatalf("completion removed literal inner quotes: %+v", got)
						}
					})
				}
			}
			// These adapters remove the outer shell quotes before dispatch.
			for _, style := range []string{"bash", "pwsh"} {
				for _, assigned := range []bool{false, true} {
					args := append([]string(nil), tc.path...)
					if assigned {
						args = append(args, tc.flag+"="+value)
					} else {
						args = append(args, tc.flag, value)
					}
					t.Run(style+"/"+strings.Join(args, " "), func(t *testing.T) {
						got := runMainDispatchWithEnv(t, style, []string{"OPENAI_CLI_COMPLETION_STATIC_VALUES=1"}, mainCompletionArgs(style, args...)...)
						if got != (mainDispatchResult{code: 11}) {
							t.Fatalf("completion removed literal inner quotes: %+v", got)
						}
					})
				}
			}
		}
	}
}

func TestMainCompletionValuesStayLocal(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer server.Close()
	for _, style := range []string{"bash", "zsh", "fish", "pwsh"} {
		for _, tc := range []struct {
			name string
			env  []string
		}{
			{"configured server", []string{"OPENAI_API_KEY=sk-fake-completion-test", "OPENAI_BASE_URL=" + server.URL}},
			{"invalid configuration", []string{
				"OPENAI_BASE_URL=invalid-completion-url", "OPENAI_CUSTOM_HEADERS=invalid-completion-headers",
				"OPENAI_MTLS_CLIENT_CERT_FILE=/missing/completion-cert.pem", "OPENAI_MTLS_CLIENT_KEY_FILE=/missing/completion-key.pem",
			}},
		} {
			t.Run(style+"/"+tc.name, func(t *testing.T) {
				env := append([]string{"OPENAI_CLI_COMPLETION_STATIC_VALUES=1", "OPENAI_CLI_COMPLETION_PRESERVE_WORDS=1"}, tc.env...)
				for _, probe := range []struct {
					args []string
					want string
				}{
					{[]string{"files", "upload", "--purpose", "u"}, "user_data\n"},
					{[]string{"responses", "create", "--input", ":", "--format", "y"}, "yaml\n"},
					{[]string{"responses", "create", "--model", "gpt-6.2-s"}, "gpt-6.2-sol\n"},
					{[]string{"--organization", ":", "files", "upload", "--purpose", "u"}, "user_data\n"},
					{[]string{"chat:completions", "create", "--format", "y"}, "yaml\n"},
				} {
					got := runMainDispatchWithEnv(t, style, env, mainCompletionArgs(style, probe.args...)...)
					if got != (mainDispatchResult{stdout: probe.want}) {
						t.Fatalf("completion depends on request configuration for %q: %+v", probe.args, got)
					}
				}
			})
		}
	}
	if got := requests.Load(); got != 0 {
		t.Fatalf("completion made %d requests", got)
	}
}

func TestMainCompletionValuesDoNotRestrictPurpose(t *testing.T) {
	for _, operation := range []string{"list", "upload", "create"} {
		t.Run(operation, func(t *testing.T) {
			const purpose = "synthetic_future_purpose"
			var requests atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				requests.Add(1)
				if r.URL.Path != "/files" {
					t.Errorf("unexpected request path %q", r.URL.Path)
				}
				w.Header().Set("Content-Type", "application/json")
				if operation == "list" {
					if r.Method != http.MethodGet || r.URL.Query().Get("purpose") != purpose {
						t.Errorf("purpose filter changed: %s %s", r.Method, r.URL)
					}
					_, _ = io.WriteString(w, `{"object":"list","data":[],"has_more":false}`)
					return
				}
				if r.Method != http.MethodPost {
					t.Errorf("unexpected upload method %q", r.Method)
				}
				if err := r.ParseMultipartForm(1 << 20); err != nil {
					t.Error(err)
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				defer r.MultipartForm.RemoveAll()
				if got := r.FormValue("purpose"); got != purpose {
					t.Errorf("upload purpose changed: %q", got)
				}
				_, _ = io.WriteString(w, `{"id":"file-synthetic","object":"file","bytes":9,"created_at":1700000000,"filename":"upload.txt","purpose":"synthetic_future_purpose","status":"uploaded"}`)
			}))
			defer server.Close()
			args := []string{"openai", "--format", "json", "files", operation, "--purpose", purpose}
			if operation != "list" {
				path := filepath.Join(t.TempDir(), "upload.txt")
				if err := os.WriteFile(path, []byte("synthetic"), 0o600); err != nil {
					t.Fatal(err)
				}
				args = append(args, "--file", path)
			}
			got := runMainDispatchWithEnv(t, "bash", []string{"OPENAI_API_KEY=sk-fake-completion-test", "OPENAI_BASE_URL=" + server.URL}, args...)
			if got.code != 0 || got.stderr != "" || requests.Load() != 1 {
				t.Fatalf("completion metadata restricted a request: %+v; requests=%d", got, requests.Load())
			}
		})
	}
}
