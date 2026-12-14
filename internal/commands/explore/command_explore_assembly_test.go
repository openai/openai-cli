package explore_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/openai/openai-cli/generated/commands"
	"github.com/openai/openai-cli/internal/app"
	"github.com/openai/openai-cli/internal/clihelp"
	"github.com/openai/openai-cli/internal/commands/explore"
	"github.com/openai/openai-cli/internal/commandsuggest"
	"github.com/stretchr/testify/require"
	"github.com/urfave/cli/v3"
)

func TestExploreBrowsesInstalledCommandsAlphabetically(t *testing.T) {
	root := commands.Command
	app.ConfigureCommand(root)
	_, _, err := app.ConfigureHelp(root, []string{"openai", "explore"})
	require.NoError(t, err)
	candidates := commandsuggest.Search(explore.CandidatesForTest(root, "openai", "openai", "bash"), "")
	var commands []string
	for _, candidate := range candidates {
		commands = append(commands, candidate.Command)
	}

	previous := -1
	for _, command := range []string{
		"admin --help", "audio --help", "batches --help", "files list",
		"images models", "--format json images models", "models list", "tokenizer count",
	} {
		index := slices.Index(commands, "openai "+command)
		require.Greater(t, index, previous, "expected %q after index %d", command, previous)
		previous = index
	}
}

func TestExploreFilesGetExampleStandsAlone(t *testing.T) {
	root := commands.Command
	app.ConfigureCommand(root)
	_, _, err := app.ConfigureHelp(root, []string{"openai", "explore"})
	require.NoError(t, err)
	candidates := explore.CandidatesForTest(root, "openai", "openai", "bash")

	matches := commandsuggest.Search(candidates, "files get file-example")
	require.NotEmpty(t, matches)
	require.Equal(t, "openai files get file-example", matches[0].Command)
	require.Equal(t, "Inspect its metadata with the returned ID in place of file-example:", matches[0].Description)
}

func TestEveryTaskPhraseFindsItsInstalledCommandFirst(t *testing.T) {
	root := commands.Command
	app.ConfigureCommand(root)
	_, _, err := app.ConfigureHelp(root, []string{"openai", "explore"})
	require.NoError(t, err)
	candidates := explore.CandidatesForTest(root, "openai", "openai", "bash")

	for command, phrases := range explore.TaskPhrasesForTest {
		t.Run(command, func(t *testing.T) {
			path, _, _ := strings.Cut(command, " --")
			target := root
			for _, name := range strings.Split(path, " ") {
				if len(target.Commands) == 0 {
					break // Positional example arguments follow the leaf command.
				}
				target = target.Command(name)
				require.NotNil(t, target, "unknown command in task phrase registry: %s", path)
				require.Equal(t, name, target.Name, "use the canonical command path")
				require.False(t, target.Hidden, "hidden command in task phrase registry: %s", path)
			}
			for _, phrase := range phrases {
				t.Run(phrase.Text, func(t *testing.T) {
					require.NotEmpty(t, strings.TrimSpace(phrase.Text), "task phrase cannot be blank")
					matches := commandsuggest.Search(candidates, phrase.Text)
					require.NotEmpty(t, matches, "no results for %q", phrase.Text)
					require.Same(t, target, matches[0].HelpCommand(root))
					require.Equal(t, "openai "+command, strings.TrimSuffix(matches[0].Command, " --help"),
						"first result for %q", phrase.Text)
				})
			}
		})
	}
}

func TestExploreFindsShortAudioTaskPhrases(t *testing.T) {
	root := commands.Command
	app.ConfigureCommand(root)
	_, _, err := app.ConfigureHelp(root, []string{"openai", "explore"})
	require.NoError(t, err)
	candidates := explore.CandidatesForTest(root, "openai", "openai", "zsh")
	for _, tc := range []struct{ query, command string }{
		{"transcribe recording", "audio transcribe"},
		{"recording history", "audio history"},
		{"play recording", "audio play"},
		{"save recording", "audio export"},
		{"create custom voice", "audio voices create"},
		{"delete custom voice", "audio voices delete"},
	} {
		t.Run(tc.query, func(t *testing.T) {
			matches := commandsuggest.Search(candidates, tc.query)
			require.NotEmpty(t, matches)
			require.Equal(t, "openai "+tc.command, matches[0].Command)
		})
	}
}

func TestExploreDiscoversEveryVisibleRoute(t *testing.T) {
	root := commands.Command
	app.ConfigureCommand(root)
	_, _, err := app.ConfigureHelp(root, []string{"openai", "explore"})
	require.NoError(t, err)
	catalog := explore.CandidatesForTest(root, "openai", "openai", "zsh")
	phrases := map[string]string{"create": "make a new", "list": "enumerate", "retrieve": "look up", "update": "modify", "delete": "remove"}
	var routes, operations int
	first := func(query, want string) {
		t.Helper()
		matches := commandsuggest.Search(catalog, query)
		require.NotEmpty(t, matches, "search for %q", query)
		require.Equal(t, want, matches[0].Command, "first result for %q", query)
	}
	var walk func(*cli.Command, string)
	walk = func(parent *cli.Command, path string) {
		for _, child := range parent.VisibleCommands() {
			name := strings.TrimSpace(path + " " + child.Name)
			if child.Metadata["help-command-section"] != "Retired commands" {
				want := "openai " + name
				if len(child.VisibleCommands()) > 0 {
					want += " --help"
				}
				first(name, want)
				routes++
				phrase := phrases[child.Name]
				if path != "" && phrase != "" {
					first(phrase+" "+strings.ReplaceAll(path, "-", " "), want)
					operations++
				}
			}
			walk(child, name)
		}
	}
	walk(root, "")
	require.Positive(t, operations)
	t.Logf("checked %d visible routes and %d resource operations", routes, operations)
}

func BenchmarkExploreSearchInstalledCatalog(b *testing.B) {
	root := commands.Command
	app.ConfigureCommand(root)
	_, _, err := app.ConfigureHelp(root, []string{"openai", "explore"})
	require.NoError(b, err)
	candidates := explore.CandidatesForTest(root, "openai", "openai", "zsh")
	for _, query := range []string{"models list", "speech composer", "upload mime type", "list files in a vector store", "file expiration policy", "unknown nonsense"} {
		b.Run(query, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				commandsuggest.Search(candidates, query)
			}
		})
	}
}

func TestExploreSearchesResolvedHelp(t *testing.T) {
	local := &cli.StringFlag{Name: "mode", Usage: "supersededflag", Value: "configuredvalue"}
	sibling := &cli.Command{Name: "sibling", Flags: []cli.Flag{&cli.StringFlag{Name: "mode"}}}
	command := &cli.Command{Name: "widgets", Usage: "Inspect widgets.", Description: "supersededcommand",
		Flags: []cli.Flag{local, &cli.StringFlag{Name: "hidden", Usage: "hiddenflagdetail", Hidden: true}},
		Metadata: map[string]any{"help-content": clihelp.Content{
			Summary: "Documented overview", Description: "documentedreference", CompactNote: "compactguidance",
			Examples: []clihelp.Example{{Command: "widgets exampleoperand"}},
		}},
	}
	command.Metadata["help-flag-usages"] = []clihelp.FlagUsage{
		{Owner: sibling, Names: []string{"mode"}, Usage: "wrongowner", Brief: "wrongsynopsis"},
		{Owner: command, Names: []string{"mode"}, Usage: "documentedoption", Brief: "documentedbrief"},
		{Owner: command, Names: []string{"mode"}, Usage: "lowerpriority", Brief: "lowerbrief"},
	}
	fallback := &cli.Command{Name: "fallback", Description: "originalreference", Flags: []cli.Flag{&cli.StringFlag{Name: "setting", Usage: "originalflag"}}}
	catalog := explore.CandidatesForTest(&cli.Command{Commands: []*cli.Command{command, fallback}}, "openai", "openai", "zsh")
	for _, tc := range []struct {
		path  string
		words []string
	}{
		{"widgets", []string{"documentedreference", "compactguidance", "documentedoption", "documentedbrief", "overview"}},
		{"fallback", []string{"originalreference", "originalflag"}},
	} {
		for _, word := range tc.words {
			t.Run(word, func(t *testing.T) {
				matches := commandsuggest.Search(catalog, tc.path+" "+word)
				require.NotEmpty(t, matches)
				require.Equal(t, "openai "+tc.path, matches[0].Command)
			})
		}
	}
	for _, word := range []string{"supersededflag", "supersededcommand", "wrongowner", "wrongsynopsis", "lowerpriority", "lowerbrief", "configuredvalue", "hiddenflagdetail", "exampleoperand"} {
		t.Run(word, func(t *testing.T) {
			for _, candidate := range commandsuggest.Search(catalog, "widgets "+word) {
				require.NotEqual(t, "openai widgets", candidate.Command)
			}
		})
	}
}

func TestExploreWorkflowsSelectInstalledExamples(t *testing.T) {
	root := commands.Command
	app.ConfigureCommand(root)
	_, _, err := app.ConfigureHelp(root, []string{"openai", "explore"})
	require.NoError(t, err)
	for _, shell := range []string{"bash", "zsh", "fish", "pwsh"} {
		t.Run(shell, func(t *testing.T) {
			native, bash := clihelp.ShellInvocations(root, "/tmp/test dir/openai", shell)
			candidates := explore.CandidatesForTest(root, native, bash, shell)
			orders := map[int]string{}
			for _, c := range candidates {
				w := c.Workflow
				if w == nil {
					continue
				}
				require.NotEmpty(t, w.Requires)
				require.NotEmpty(t, w.Detail)
				require.NotContains(t, orders, w.Order)
				orders[w.Order] = w.Title
				require.True(t, strings.HasPrefix(c.Command, native+" "), c.Command)
				require.NotNil(t, c.HelpCommand(root))
				matches := commandsuggest.Search(candidates, w.Title)
				require.NotEmpty(t, matches, w.Title)
				require.Equal(t, c.Command, matches[0].Command, w.Title)
				if w.Requires == "Offline preview" {
					require.True(t, strings.HasSuffix(c.Command, " --dry-run"), c.Command)
				}
			}
			require.Len(t, orders, 10)
			require.Equal(t, "Report last month's spend", orders[0])
		})
	}
}
