// Package browsercompanion manages private files and origins for local browser tools.
package browsercompanion

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
)

// LaunchFile keeps the session capability out of command-line arguments.
func LaunchFile(origin, token, proof string) (string, func(), error) {
	directory, err := PrivateDirectory(os.TempDir(), "openai-browser-")
	if err != nil {
		return "", nil, err
	}
	root, err := os.OpenRoot(directory)
	if err != nil {
		os.Remove(directory)
		return "", nil, err
	}
	cleanup := func() { root.Remove("start.html"); root.Close(); os.Remove(directory) }
	file, err := privateFile(root, "start.html")
	if err != nil {
		cleanup()
		return "", nil, err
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
