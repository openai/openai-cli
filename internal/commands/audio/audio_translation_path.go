package audio

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"github.com/openai/openai-cli/internal/audiomedia"
	"github.com/openai/openai-cli/internal/readable"
)

func expandTranslationPath(path string) string {
	// A backslash is a literal filename character on Unix.
	if len(path) > 1 && path[0] == '~' && !os.IsPathSeparator(path[1]) {
		return path
	}
	expanded, err := audioExpandSaveHome(path)
	if err != nil {
		return path
	}
	return expanded
}

// The save folder editor retains the full path. Other views use the folder name.
func translationSaveFolderLabel(folder string) string {
	if folder == "" {
		return "Default"
	}
	folder = filepath.Clean(folder)
	if home, err := os.UserHomeDir(); folder == "~" || (err == nil && folder == home) {
		return "Home"
	}
	if folder == "." {
		return "Current folder"
	}
	return audioHistoryCell(filepath.Base(folder))
}

func translationSavedLabel(saved string) string {
	if stamp, ok := translationHistoryName(filepath.Base(saved)); ok {
		return "History · " + stamp.Format("Jan 2, 15:04")
	}
	return "Translation History"
}

// Show the directory used for relative completions. Preserve parent components
// in the label because a symlink can change where a subsequent ".." leads.
func translationFileFolder(path, workingDir string, expandHome bool) string {
	if expandHome {
		if path == "~" {
			path += string(filepath.Separator)
		}
		path = expandTranslationPath(path)
	}
	dir, _ := filepath.Split(filepath.FromSlash(path))
	if !filepath.IsAbs(dir) && filepath.VolumeName(dir) == "" && workingDir != "" {
		dir = strings.TrimSuffix(workingDir, string(filepath.Separator)) + string(filepath.Separator) + dir
	}
	if dir == "" {
		return "."
	}
	if strings.Contains(string(filepath.Separator)+dir, string(filepath.Separator)+".."+string(filepath.Separator)) {
		dir = strings.TrimSuffix(dir, string(filepath.Separator))
	} else {
		dir = filepath.Clean(dir)
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		if dir == home {
			return "Home"
		}
		if rel, ok := strings.CutPrefix(dir, strings.TrimSuffix(home, string(filepath.Separator))+string(filepath.Separator)); ok {
			dir = "Home" + string(filepath.Separator) + rel
		}
	}
	return readable.InlineText(dir)
}

func completeTranslationPath(ctx context.Context, typed string) ([]string, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	path := expandTranslationPath(typed)
	if readable.InlineText(typed) != typed || strings.Contains(path, "://") ||
		strings.HasPrefix(filepath.FromSlash(filepath.VolumeName(path)), `\\`) {
		return nil, errors.New("Enter a local file path.")
	}
	if typed == "~" && path != typed {
		return []string{"~" + string(filepath.Separator)}, nil
	}
	dir, prefix := filepath.Split(typed)
	if prefix == ".." {
		if _, err := os.Stat(path); err != nil {
			return nil, err
		}
		return []string{typed + string(filepath.Separator)}, nil
	}
	parent := expandTranslationPath(dir)
	if parent == "" {
		parent = "."
	}
	// A file or FIFO can replace a directory before it opens.
	folder, err := os.OpenFile(parent, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	defer folder.Close()
	var matches []string
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		entries, err := folder.ReadDir(128)
		if err != nil && !errors.Is(err, io.EOF) {
			return nil, err
		}
		for _, entry := range entries {
			name := entry.Name()
			if !strings.HasPrefix(name, prefix) || (prefix == "" && strings.HasPrefix(name, ".")) || readable.InlineText(name) != name {
				continue
			}
			path := dir + name
			mode := entry.Type()
			if mode&os.ModeSymlink != 0 {
				info, err := os.Stat(expandTranslationPath(path))
				if err != nil {
					continue
				}
				mode = info.Mode()
			}
			switch {
			case mode.IsDir():
				matches = append(matches, path+string(filepath.Separator))
			case mode.IsRegular() && audiomedia.IsCaptureFilePath(path):
				matches = append(matches, path)
			}
		}
		if errors.Is(err, io.EOF) {
			break
		}
	}
	slices.Sort(matches)
	return matches, nil
}
