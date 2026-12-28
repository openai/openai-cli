// Package browsercompanion manages private files and origins for local browser tools.
package browsercompanion

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"

	"github.com/openai/openai-cli/internal/privatefile"
)

// PrivateDirectory creates a private directory for browser attachments.
func PrivateDirectory(parent, prefix string) (string, error) {
	path, root, err := privatefile.TempDir(parent, prefix)
	if err != nil {
		return "", err
	}
	if err := root.Close(); err != nil {
		return "", errors.Join(err, os.Remove(path))
	}
	return path, nil
}

// LaunchFile keeps the session capability out of command-line arguments.
func LaunchFile(origin, token, proof string) (string, func(), error) {
	directory, root, err := privatefile.TempDir(os.TempDir(), "openai-browser-")
	if err != nil {
		return "", nil, err
	}
	identity, err := root.Stat(".")
	if err != nil {
		return "", nil, errors.Join(err, root.Close())
	}
	removeDirectory := func() {
		root.Close()
		if current, err := os.Lstat(directory); err == nil && os.SameFile(current, identity) {
			os.Remove(directory)
		}
	}
	file, err := privatefile.Create(root, "start.html")
	if err != nil {
		removeDirectory()
		return "", nil, err
	}
	created, err := file.Stat()
	if err != nil {
		file.Close()
		removeDirectory()
		return "", nil, err
	}
	cleanup := func() {
		if current, err := root.Lstat("start.html"); err == nil && os.SameFile(current, created) {
			root.Remove("start.html")
		}
		removeDirectory()
	}
	// The capability stays in a private file and browser memory, never process arguments.
	// The launch requires desktop Chromium's built-in loopback resolution.
	// Client Hints exclude browsers that merely advertise a compatible user-agent string.
	launchURL, _ := json.Marshal(origin + "/#" + token + "." + proof)
	_, err = fmt.Fprintf(file, `<!doctype html><meta charset="utf-8"><meta name="referrer" content="no-referrer"><title>Open the CLI browser companion</title>
<p>Open this private launch page in current Chrome or Edge.</p>
<script>
try {
  const agent = navigator.userAgentData;
  if (globalThis.isSecureContext === true && agent && agent.mobile === false &&
      ["Windows", "macOS", "Linux", "Chrome OS"].includes(agent.platform) &&
      Array.isArray(agent.brands) && agent.brands.some(entry => entry && entry.brand === "Chromium" &&
        typeof entry.version === "string" && /^[0-9]{3}$/.test(entry.version) && Number(entry.version) >= 100)) {
    location.replace(%s);
  }
} catch {}
</script>`, launchURL)
	err = errors.Join(err, file.Close())
	if err != nil {
		cleanup()
		return "", nil, err
	}
	return filepath.Join(directory, "start.html"), cleanup, nil
}

// SameOrigin validates private browser requests after the caller checks the host and capability.
func SameOrigin(r *http.Request, expected string) bool {
	origin := r.Header.Get("Origin")
	site := r.Header.Get("Sec-Fetch-Site")
	return (origin == expected || r.Method == http.MethodGet && origin == "") && (site == "" || site == "same-origin")
}
