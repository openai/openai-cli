package vectorstores

import (
	"os"
	"path/filepath"
	"slices"
)

func (m *workspace) toggleBrowserFile() {
	if m.focus != 0 || len(m.entries) == 0 || m.entries[m.selected].directory {
		return
	}
	path := filepath.Join(m.directory, m.entries[m.selected].name)
	m.note, m.lastErr = "", nil
	if _, selected := m.selectedInfo[path]; selected {
		i := slices.Index(m.selectedPaths, path)
		m.selectedPaths = slices.Delete(m.selectedPaths, i, i+1)
		delete(m.selectedInfo, path)
		return
	}
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		m.note = "Choose an available regular file."
		return
	}
	if m.selectedInfo == nil {
		m.selectedInfo = make(map[string]os.FileInfo)
	}
	m.selectedInfo[path] = info
	m.selectedPaths = append(m.selectedPaths, path)
}
