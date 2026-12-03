package autocomplete

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"unicode/utf8"
)

// jsonReferenceOperand recognizes an inline container, including a flag assignment.
func jsonReferenceOperand(word string) (string, bool) {
	if strings.HasPrefix(word, "-") {
		_, word, _ = strings.Cut(word, "=")
	}
	word = strings.TrimLeft(word, " \t\r\n")
	return word, len(word) != 0 && (word[0] == '{' || word[0] == '[') && strings.Contains(word, `"`) && strings.Contains(word, "@")
}

type inlineJSONReference struct {
	path     string
	prefix   string // original argument bytes before the decoded path
	document []byte
}

// Find the last unclosed JSON string. The closing delimiters make json.Valid
// reject keys, malformed prefixes, and mismatched containers without guessing.
func jsonReferencePath(operand, assignment string) *inlineJSONReference {
	var closes []byte
	start := -1
	for i := 0; i < len(operand); i++ {
		c := operand[i]
		if start >= 0 {
			switch c {
			case '\\':
				i++
			case '"':
				start = -1
			}
			continue
		}
		switch c {
		case '"':
			start = i
		case '{':
			closes = append(closes, '}')
		case '[':
			closes = append(closes, ']')
		case '}', ']':
			if len(closes) == 0 || closes[len(closes)-1] != c {
				return nil
			}
			closes = closes[:len(closes)-1]
		}
	}
	if start < 0 || !strings.HasPrefix(operand[start:], `"@`) || len(closes) == 0 {
		return nil
	}
	complete := append([]byte(operand), '"')
	var reference string
	if err := json.Unmarshal(complete[start:], &reference); err != nil {
		return nil
	}
	for i := len(closes) - 1; i >= 0; i-- {
		complete = append(complete, closes[i])
	}
	if !json.Valid(complete) {
		return nil
	}
	path := reference[1:]
	if strings.HasPrefix(path, "file://") {
		path = strings.TrimPrefix(path, "file://")
	} else {
		path = strings.TrimPrefix(path, "data://")
	}
	return &inlineJSONReference{path: path, prefix: assignment + operand[:start+1] + strings.TrimSuffix(reference, path), document: complete}
}

var jsonShellEscapes = strings.NewReplacer(`\"`, `\u0022`, `\\`, `\u005c`, "'", `\u0027`, "$", `\u0024`, "`", `\u0060`, "!", `\u0021`)

// Suffix records preserve the user's typed JSON. PowerShell also matches
// filenames without regard to case and can replace the complete argument.
func (reference *inlineJSONReference) records(directory string, style CompletionStyle) []string {
	if !filepath.IsAbs(directory) {
		return nil
	}
	typedParent, leaf := filepath.Split(reference.path)
	parent, ok := jsonReferenceDirectory(directory, typedParent)
	if !ok {
		return nil
	}
	entries, err := os.ReadDir(parent)
	if err != nil {
		return nil
	}
	var records []string
	for _, entry := range entries {
		name := entry.Name()
		if !utf8.ValidString(name) || leaf == "" && strings.HasPrefix(name, ".") {
			continue
		}
		suffix, exact := strings.CutPrefix(name, leaf)
		if !exact {
			if style != CompletionStylePowershell {
				continue
			}
			letters := []rune(name)
			count := utf8.RuneCountInString(leaf)
			if count > len(letters) || !strings.EqualFold(string(letters[:count]), leaf) {
				continue
			}
		}
		isDir := entry.IsDir()
		if entry.Type()&os.ModeSymlink != 0 {
			info, err := os.Stat(parent + string(filepath.Separator) + name)
			isDir = err == nil && info.IsDir()
		}
		if isDir {
			suffix += "/"
			name += "/"
		}
		if exact {
			records = append(records, "="+jsonPathText(suffix))
		} else {
			// JSON framing preserves tabs and newlines in the original operand.
			word, _ := json.Marshal(reference.prefix + jsonPathText(typedParent+name))
			records = append(records, "~"+string(word))
		}
	}
	return records
}

func jsonPathText(path string) string {
	encoded, _ := json.Marshal(path)
	// Unicode escapes also survive single and double shell quotes.
	return jsonShellEscapes.Replace(string(encoded[1 : len(encoded)-1]))
}

// Resolve relative names against the editor's directory, even when a command
// wrapper changes directories. Preserve symlink/.. traversal as typed.
func jsonReferenceDirectory(directory, parent string) (string, bool) {
	if filepath.IsAbs(parent) {
		return parent, true
	}
	if runtime.GOOS == "windows" {
		volume := filepath.VolumeName(parent)
		if volume != "" {
			// A different drive's current directory belongs to the editor.
			if !strings.EqualFold(volume, filepath.VolumeName(directory)) {
				return "", false
			}
			parent = parent[len(volume):]
		} else if len(parent) != 0 && os.IsPathSeparator(parent[0]) {
			return filepath.VolumeName(directory) + parent, true
		}
	}
	return directory + string(filepath.Separator) + parent, true
}
