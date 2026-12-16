// Command snapshot selects one platform from the shipping GoReleaser config
// for a disposable, unprivileged CI snapshot. It never edits the release file.
package main

import (
	"fmt"
	"log"
	"os"

	"go.yaml.in/yaml/v3"
)

func main() {
	if len(os.Args) != 2 {
		log.Fatal("usage: snapshot <linux|macos|windows>")
	}
	data, err := os.ReadFile(".goreleaser.yml")
	if err != nil {
		log.Fatal(err)
	}
	out, err := platformConfig(data, os.Args[1])
	if err != nil {
		log.Fatal(err)
	}
	if _, err := os.Stdout.Write(out); err != nil {
		log.Fatal(err)
	}
}

// Keep the original nodes, including file modes, templates and YAML aliases.
// Each build and archive must have exactly one owner in the workflow matrix.
func platformConfig(data []byte, platform string) ([]byte, error) {
	var doc yaml.Node
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return nil, err
	}
	if len(doc.Content) != 1 || doc.Content[0].Kind != yaml.MappingNode {
		return nil, fmt.Errorf("expected a GoReleaser configuration")
	}
	root := doc.Content[0]
	required := map[string]bool{"builds": true, "archives": true}
	var fields []*yaml.Node
	for i := 0; i < len(root.Content); i += 2 {
		key, value := root.Content[i], root.Content[i+1]
		switch key.Value {
		case "builds", "archives":
			if !required[key.Value] || value.Kind != yaml.SequenceNode {
				return nil, fmt.Errorf("expected one %s list", key.Value)
			}
			delete(required, key.Value)
			if err := selectPlatform(value, key.Value, platform); err != nil {
				return nil, err
			}
		case "nfpms":
			if platform != "linux" {
				continue
			}
		case "homebrew_casks":
			// The shipping cask includes both on_linux and on_macos.
			if platform == "windows" {
				continue
			}
		case "notarize":
			if platform != "macos" {
				continue
			}
		}
		fields = append(fields, key, value)
	}
	if len(required) != 0 {
		return nil, fmt.Errorf("snapshot requires both builds and archives")
	}
	root.Content = fields
	return yaml.Marshal(&doc)
}

func selectPlatform(list *yaml.Node, section, platform string) error {
	remaining := map[string]bool{"linux": true, "macos": true, "windows": true}
	var selected *yaml.Node
	for _, item := range list.Content {
		var entry struct {
			ID  string
			IDs []string
		}
		if err := item.Decode(&entry); err != nil {
			return err
		}
		owner := entry.ID
		if section == "archives" {
			if len(entry.IDs) != 1 {
				return fmt.Errorf("archive %q must reference one build", entry.ID)
			}
			owner = entry.IDs[0]
		}
		if !remaining[owner] {
			return fmt.Errorf("unknown or duplicate %s platform %q", section, owner)
		}
		delete(remaining, owner)
		if owner == platform {
			selected = item
		}
	}
	if len(remaining) != 0 || selected == nil {
		return fmt.Errorf("incomplete %s for platform %q", section, platform)
	}
	list.Content = []*yaml.Node{selected}
	return nil
}
