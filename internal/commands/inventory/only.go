package inventory

import (
	"slices"
	"strings"

	"github.com/urfave/cli/v3"
)

// CLI selectors use hyphens. The report and API keep their original names.
func selector(name string) string {
	return strings.ReplaceAll(name, "_", "-")
}

func rootSelectors() []string {
	names := make([]string, 0, len(families))
	for _, f := range families {
		names = append(names, selector(f.name))
	}
	return names
}

type onlyFlag struct{ *cli.StringSliceFlag }

// CompletionValuesForPrefix returns the entire shell word. Only echo completed
// components that exactly match the registry, never arbitrary user input.
func (*onlyFlag) CompletionValuesForPrefix(prefix string) []string {
	choices := append(rootSelectors(), selector(vectorFilesFamily.name))
	start := strings.LastIndexByte(prefix, ',') + 1
	base, remaining := prefix[:start], prefix[start:]
	used := make(map[string]bool)
	if base != "" {
		for name := range strings.SplitSeq(strings.TrimSuffix(base, ","), ",") {
			if !slices.Contains(choices, name) {
				return nil
			}
			used[name] = true
		}
	}
	var matches []string
	for _, name := range choices {
		if !used[name] && strings.HasPrefix(name, remaining) {
			matches = append(matches, base+name)
		}
	}
	return matches
}

// The CLI splits commas and combines repeated flags. Walk the registry once
// to deduplicate selectors and keep request and report order stable.
func selectedFamilies(cmd *cli.Command) ([]string, error) {
	only := cmd.StringSlice("only")
	filtered := cmd.IsSet("only")
	requested := make(map[string]bool)
	for _, value := range only {
		requested[strings.TrimSpace(value)] = true
	}
	var selected []string
	for _, f := range families {
		name := selector(f.name)
		if !filtered || requested[name] {
			selected = append(selected, f.name)
			delete(requested, name)
		}
	}
	if name := selector(vectorFilesFamily.name); requested[name] {
		selected = append(selected, vectorFilesFamily.name)
		delete(requested, name)
	}
	if len(requested) != 0 || len(selected) == 0 {
		return nil, localError("Invalid --only selection. See inventory --help for supported resources.")
	}
	return selected, nil
}
