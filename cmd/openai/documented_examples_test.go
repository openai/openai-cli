package main

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

func TestDocumentedCLIExamples(t *testing.T) {
	// Use the configured production tree without dispatching any documented command.
	manifest := readErrorCoverageManifest(t, errorCoverageEnvironment(t.TempDir(), "http://127.0.0.1:1"))
	commands := map[string]errorCoverageCommand{}
	for _, c := range manifest.Commands {
		commands[strings.Join(c.Path, " ")] = c
		if len(c.Path) == 0 {
			continue
		}
		for _, alias := range c.Aliases {
			path := slices.Clone(c.Path)
			path[len(path)-1] = alias
			commands[strings.Join(path, " ")] = c
		}
	}

	// Exercise both scanner and lookup, even if the examples change.
	for _, tc := range []struct {
		line      string
		wantError bool
	}{
		{"openai responses no-such-command", true},
		{"openai help setup admin", false},
		{"openai help --all responses create", false},
		{"openai help responses create --all", false},
		{"openai help responses create --input hello", true},
		{"openai help responses create typo", true},
		{"openai help responses no-such-command", true},
		{"openai tokenizer count --text=\"--hello\" --number", false},
		{"openai tokenizer count --text", true},
		{"openai tokenizer count --text --dry-run", false},
		{"openai projects archive --project-id proj_demo --dry-run", false},
		{"openai admin projects archive --project-id --dry-run", true},
		{"openai projects users delete --project-id proj_demo --user-id --dry-run", true},
		{"openai --organization -dry-run=true projects archive proj_demo", true},
		{"OPENAI_PROFILE=\"optional\" openai responses nope", true},
		{"openai models list > out.json 2>&1 --not-a-flag", true},
		{"openai responses create --input $(printf hello) --not-a-flag", true},
		{"openai models nonsense \\", true},
		{"openai responses create --input hello \\\n  --prompt.id pmpt_demo", true},
		{"printf data | openai responses create \\\n  --input 'literal | openai nope --fake' --format=json", false},
	} {
		seen := 0
		visitDocumentedCLI("```sh\n"+tc.line+"\n```", func(_ int, args []string) {
			seen++
			err := checkDocumentedCLI(commands, args)
			if (err != nil) != tc.wantError {
				t.Errorf("control %q: got %v, want error %t", tc.line, err, tc.wantError)
			}
		})
		if seen != 1 {
			t.Fatalf("control %q yielded %d commands", tc.line, seen)
		}
	}

	files := []string{"README.md"}
	root := os.DirFS(filepath.Join("..", ".."))
	err := fs.WalkDir(root, "docs", func(path string, d os.DirEntry, err error) error {
		if err == nil && d.Type().IsRegular() && filepath.Ext(path) == ".md" {
			files = append(files, path)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}

	var checked, guides int
	for _, file := range files {
		data, err := fs.ReadFile(root, file)
		if err != nil {
			t.Fatal(err)
		}
		before := checked
		visitDocumentedCLI(string(data), func(line int, args []string) {
			// These two examples demonstrate machine-readable unknown-command errors.
			if file == "docs/error-recovery.md" && (strings.Join(args, " ") == "--format-error json modles list" ||
				strings.Join(args, " ") == "--format-error json --transform-error message modles list") {
				return
			}
			checked++
			if err := checkDocumentedCLI(commands, args); err != nil {
				t.Errorf("%s:%d: %v", file, line, err)
			}
		})
		if file == "README.md" && checked == 0 {
			t.Fatal("no README examples found")
		}
		if file != "README.md" && checked > before {
			guides++
		}
	}
	if guides == 0 {
		t.Fatal("no guide examples found")
	}
	t.Logf("checked %d CLI examples in README and %d guides", checked, guides)
}

// Match adjacent quoted and unquoted parts as one shell word, including --name="value".
// Recognize the pipes, redirects and comments used by our docs without evaluating them.
var exampleWord = regexp.MustCompile(`#[^\n]*|[0-9]*(?:>>?|<<?)(?:&[0-9-]+)?|[|;&()]|(?:'[^']*'|"(?:\\.|[^"\\])*"|\\.|[^\\'"\s|;&()<>])+`)

func visitDocumentedCLI(markdown string, visit func(int, []string)) {
	var fenced, shell bool
	lines := strings.Split(markdown, "\n")
	for i := 0; i < len(lines); i++ {
		line := strings.TrimSpace(lines[i])
		if strings.HasPrefix(line, "```") {
			fenced = !fenced
			shell = fenced && slices.Contains([]string{"sh", "bash", "zsh", "fish", "powershell"}, strings.TrimSpace(line[3:]))
			continue
		}
		if !shell {
			continue
		}
		start := i + 1
		for i+1 < len(lines) && (strings.HasSuffix(line, "\\") || strings.HasSuffix(line, "`")) {
			next := strings.TrimSpace(lines[i+1])
			if strings.HasPrefix(next, "```") {
				break
			}
			i++
			line = line[:len(line)-1] + " " + next
		}
		// The Bash completion guide wraps its invocation in eval "$(...)".
		words := exampleWord.FindAllString(strings.TrimPrefix(line, "eval \"$("), -1)
		for j, word := range words {
			// Exclude path-qualified installers, which have platform-specific commands.
			if word != "openai" {
				continue
			}
			if j > 0 && !slices.Contains([]string{"|", "(", ";", "&", "if", "env"}, words[j-1]) &&
				!(strings.HasPrefix(words[j-1], "OPENAI_") && strings.Contains(words[j-1], "=")) {
				continue
			}
			// The reference uses <command> for syntax templates without a real route.
			if j+3 < len(words) && words[j+1] == "<" && words[j+2] == "command" && words[j+3] == ">" {
				continue
			}
			if args := documentedArgs(words[j+1:]); len(args) > 0 {
				visit(start, args)
			}
		}
	}
}

// Shell redirects can precede other flags. A nested command's flags belong to
// that command, which the outer scan visits separately if it invokes openai.
func documentedArgs(words []string) []string {
	var args []string
	depth := 0
	for i := 0; i < len(words); i++ {
		arg := words[i]
		if arg == "(" {
			depth++
		}
		if depth > 0 {
			if arg == ")" {
				depth--
			}
			continue
		}
		if strings.HasPrefix(arg, "#") || slices.Contains([]string{"|", ")", ";", "&"}, arg) {
			break
		}
		if op := strings.TrimLeft(arg, "0123456789"); strings.HasPrefix(op, ">") || strings.HasPrefix(op, "<") {
			if !strings.Contains(op, "&") {
				i++ // The next word names the redirected file.
			}
			continue
		}
		args = append(args, strings.Trim(arg, "'\""))
	}
	return args
}

func checkDocumentedCLI(commands map[string]errorCoverageCommand, args []string) error {
	c := commands[""]
	helpTarget := false
	var consumedPreview string
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--" {
			break
		}
		if strings.HasPrefix(arg, "-") && arg != "-" {
			// In "openai help responses create --all", help owns the flags.
			owner := c
			if helpTarget {
				owner = commands["help"]
			}
			name, _, assigned := strings.Cut(strings.TrimPrefix(strings.TrimPrefix(arg, "-"), "-"), "=")
			f := slices.IndexFunc(owner.Effective, func(flag errorCoverageFlag) bool {
				return flag.Name == name || slices.Contains(flag.Aliases, name)
			})
			if f < 0 {
				return fmt.Errorf("unknown flag %q for openai %s", name, strings.Join(owner.Path, " "))
			}
			if owner.Effective[f].TakesValue && !assigned {
				i++
				if i == len(args) {
					return fmt.Errorf("missing value for %q", arg)
				}
				// A global flag can consume the preview before we know the command.
				value, _, _ := strings.Cut(args[i], "=")
				if value == "--dry-run" || value == "-dry-run" {
					consumedPreview = arg
				}
			}
		} else if c.HasChildren || helpTarget {
			child, ok := commands[strings.Join(append(slices.Clone(c.Path), arg), " ")]
			// Help accepts both its own topics and paths from the root command.
			if !ok && !helpTarget && len(c.Path) == 1 && c.Path[0] == "help" {
				child, ok = commands[arg]
				helpTarget = true
			}
			if !ok {
				return fmt.Errorf("unknown command %q under openai %s", arg, strings.Join(c.Path, " "))
			}
			c = child
		}
	}
	// Project removals reject a consumed preview. Other commands can accept it as literal text.
	if consumedPreview != "" && !helpTarget {
		path := strings.Join(c.Path, " ")
		for _, removal := range projectRemovalCases {
			if slices.Contains(removal.routes, path) {
				return fmt.Errorf("missing value for %q before --dry-run", consumedPreview)
			}
		}
	}
	return nil
}
