package commandsuggest

import (
	"bufio"
	"bytes"
	"errors"
	"io"
	"slices"
	"strings"
	"unicode"

	"github.com/urfave/cli/v3"
)

// Candidate is a declared command, never an instruction to execute it.
type Candidate struct {
	Command     string
	Description string
	CanGuide    bool
	// Only installed routes contribute a command path and flags to search.
	path         string
	taskPhrases  []TaskPhrase
	help         *CatalogHelp
	definition   *cli.Command
	exampleOwner *cli.Command
	// Catalog entries keep the command body separate from shell-specific executable quoting.
	commandText string
	browseKey   string
}

// Route returns the installed command for a catalog row. Examples and
// shell-provided suggestions have no route of their own.
func (c Candidate) Route() *cli.Command { return c.definition }

// RoutePath returns the canonical command names without the executable or example arguments.
func (c Candidate) RoutePath() []string { return strings.Fields(c.path) }

// Example keeps the exact shell invocation for selection and its arguments for discovery.
func Example(invocation, command, description string) Candidate {
	return Candidate{Command: invocation + " " + command, Description: description, commandText: command}
}

// HelpCommand returns a declared command, without evaluating a shell invocation.
// Examples can point to another route, such as a group's example for a child.
// An example starting with shell syntax or global flags belongs to its author's help page.
func (c Candidate) HelpCommand(root *cli.Command) *cli.Command {
	if c.definition != nil {
		return c.definition
	}
	if c.exampleOwner == nil {
		return nil // Shell-provided suggestions only support insertion.
	}
	target := root
	for word := range strings.FieldsSeq(c.commandText) {
		child := target.Command(word)
		if child == nil || child.Hidden {
			break
		}
		target = child
	}
	if target == root {
		return c.exampleOwner
	}
	return target
}

// TaskPhrase describes a search for an installed command. Keep the default
// word order when reversing the words could change the requested operation.
type TaskPhrase struct {
	Text         string
	AnyWordOrder bool
}

// CatalogHelp resolves display-only text on demand, after simpler searches miss.
type CatalogHelp struct {
	Command func(*cli.Command, string) (summary, detail string)
	Flag    func(*cli.Command, cli.Flag) string
}

// Catalog derives discovery from the current command tree on every invocation.
// The callbacks reuse help's ordering and authored examples without rendering help.
func Catalog(root *cli.Command, invocation string, taskPhrases map[string][]TaskPhrase, help CatalogHelp, children func(*cli.Command) []*cli.Command, examples func(*cli.Command, string) []Candidate) []Candidate {
	var result []Candidate
	seen := map[string]int{}
	add := func(candidate Candidate, owner string) {
		if !validCommand(candidate.Command) {
			return
		}
		if candidate.commandText == "" {
			candidate.commandText = strings.TrimPrefix(candidate.Command, invocation+" ")
		}
		key := candidate.commandText
		if candidate.path != "" {
			key = candidate.path
		} else if strings.HasPrefix(key, "-") {
			// Keep leading global flags with their documented command. Root flags follow named commands.
			if owner == "" {
				owner = "\U0010ffff"
			}
			key = owner + " " + key
		}
		candidate.browseKey = strings.ToLower(key)
		if index, ok := seen[candidate.Command]; ok {
			// An earlier help example can also be the installed command itself.
			if candidate.path != "" {
				result[index].browseKey = candidate.browseKey
				result[index].path = candidate.path
				result[index].definition = candidate.definition
				result[index].help = candidate.help
				result[index].taskPhrases = candidate.taskPhrases
			}
			return
		}
		seen[candidate.Command] = len(result)
		candidate.Description = cleanDescription(candidate.Description)
		result = append(result, candidate)
	}
	var walk func(*cli.Command, string)
	walk = func(command *cli.Command, path string) {
		for _, candidate := range examples(command, path) {
			candidate.exampleOwner = command
			add(candidate, path)
		}
		for _, child := range children(command) {
			if child.Hidden || !safeCatalogName(child.Name) {
				continue
			}
			childPath := strings.TrimSpace(path + " " + child.Name)
			target := invocation + " " + childPath
			if len(children(child)) > 0 {
				target += " --help"
			}
			// Retired endpoints remain in help, but discovery should offer their
			// authored replacement examples instead of unavailable operations.
			if child.Metadata["help-command-section"] != "Retired commands" {
				add(Candidate{Command: target, Description: child.Usage, definition: child, help: &help, path: childPath, taskPhrases: taskPhrases[childPath]}, childPath)
			}
			walk(child, childPath)
		}
	}
	if root != nil && validCommand(invocation) {
		walk(root, "")
	}
	return result
}

// browseOrder sorts catalog entries without changing search ties or the order of shell suggestions.
func browseOrder(candidates []Candidate) []int {
	indices := make([]int, len(candidates))
	for i := range indices {
		indices[i] = i
	}
	slices.SortStableFunc(indices, func(i, j int) int {
		a, b := candidates[i], candidates[j]
		if order := strings.Compare(a.browseKey, b.browseKey); order != 0 {
			return order
		}
		// Show the installed route before an example displaying the same bare path.
		if a.path != "" && b.path == "" {
			return -1
		}
		if b.path != "" && a.path == "" {
			return 1
		}
		return 0
	})
	return indices
}

func safeCatalogName(name string) bool {
	if name == "" || strings.HasPrefix(name, "-") {
		return false
	}
	for _, r := range name {
		if !unicode.IsLetter(r) && !unicode.IsDigit(r) && !strings.ContainsRune("_-.:@", r) {
			return false
		}
	}
	return true
}

func cleanDescription(text string) string {
	return strings.Join(strings.Fields(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			return ' '
		}
		return r
	}, text)), " ")
}

// ReadCandidates accepts the bounded, single-line suggestion transport only.
// Reject the whole input on malformed data; never silently select from a partial list.
func ReadCandidates(input io.Reader) ([]Candidate, error) {
	limited := &io.LimitedReader{R: input, N: maxCaptureBytes + 1}
	scanner := bufio.NewScanner(limited)
	scanner.Buffer(make([]byte, 4096), maxCommandBytes+2)
	scanner.Split(func(data []byte, eof bool) (int, []byte, error) {
		if i := bytes.IndexByte(data, '\n'); i >= 0 {
			return i + 1, data[:i], nil
		}
		if eof && len(data) > 0 {
			return 0, nil, io.ErrUnexpectedEOF
		}
		return 0, nil, nil
	})
	var result []Candidate
	seen := map[string]bool{}
	count := 0
	for scanner.Scan() {
		command := scanner.Text()
		count++
		if count > maxCommands || !validCommand(command) {
			return nil, errors.New("invalid command suggestions")
		}
		if !seen[command] {
			result = append(result, Candidate{Command: command})
			seen[command] = true
		}
	}
	if scanner.Err() != nil || limited.N == 0 {
		return nil, errors.New("invalid command suggestions")
	}
	if len(result) == 0 {
		return nil, errors.New("no recent command suggestions")
	}
	return result, nil
}
