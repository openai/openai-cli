package vectorstores

import (
	"os"
	"path/filepath"
	"slices"
	"syscall"
)

type pickedUpload struct {
	path string
	info os.FileInfo
}

// Both picker shortcuts capture the file identity in the folder we displayed.
// A manually entered path has no picker snapshot.
func (m *workspace) browserFileInfo(name string) os.FileInfo {
	m.note, m.lastErr = "Choose an available regular file.", nil
	folder, err := os.OpenRoot(m.directory)
	if err != nil {
		return nil
	}
	defer folder.Close()
	dir, err := folder.Stat(".")
	if err != nil || !os.SameFile(m.directoryInfo, dir) {
		return nil
	}
	before, err := folder.Lstat(name)
	if err != nil || !before.Mode().IsRegular() {
		return nil
	}
	file, err := folder.OpenFile(name, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !os.SameFile(before, info) || !info.Mode().IsRegular() {
		return nil
	}
	m.note = ""
	return info
}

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
	info := m.browserFileInfo(m.entries[m.selected].name)
	if info == nil {
		return
	}
	if m.selectedInfo == nil {
		m.selectedInfo = make(map[string]os.FileInfo)
	}
	m.selectedInfo[path] = info
	m.selectedPaths = append(m.selectedPaths, path)
}
