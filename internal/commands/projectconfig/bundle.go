package projectconfig

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/openai/openai-cli/internal/request"
)

// Fetch only on an explicit bundle command. Preview and apply use the same
// local, content-pinned bytes, even when GitHub is unavailable.
type bundle struct {
	Repository string            `json:"repository"`
	Revision   string            `json:"revision"`
	Directory  string            `json:"directory"`
	Files      map[string][]byte `json:"files"`
}

var revision = regexp.MustCompile(`^[0-9a-f]{40}$`)
var errBundle = errors.New("Cannot read the pinned GitHub skill. Check access, revision, paths and connectivity.")

func (b bundle) valid() bool {
	return strings.Count(b.Repository, "/") == 1 && localPath(b.Repository) && revision.MatchString(b.Revision) && localPath(b.Directory)
}

type githubRead func(string, any) error

func githubReader(ctx context.Context, repo, key string) githubRead {
	client := http.Client{Timeout: time.Minute, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	return func(route string, out any) error {
		req, err := http.NewRequestWithContext(ctx, "GET", "https://api.github.com/repos/"+repo+"/git/"+route, nil)
		if err != nil {
			return errBundle
		}
		req.Header.Set("Accept", "application/vnd.github+json")
		if key != "" {
			req.Header.Set("Authorization", "Bearer "+key)
		}
		resp, err := client.Do(req)
		if err != nil {
			return errBundle
		}
		defer resp.Body.Close()
		decoder := json.NewDecoder(resp.Body)
		if resp.StatusCode != 200 || decoder.Decode(out) != nil || decoder.Decode(new(any)) != io.EOF {
			return errBundle
		}
		return nil
	}
}

func (b *bundle) fetch(get githubRead, secrets []string) error {
	if !b.valid() || request.ContainsCredential(b.Repository+b.Directory+b.Revision, secrets) {
		return errBundle
	}
	var commit struct {
		SHA  string
		Tree struct{ SHA string }
	}
	if err := get("commits/"+b.Revision, &commit); err != nil || commit.SHA != b.Revision || !revision.MatchString(commit.Tree.SHA) {
		return errBundle
	}
	var tree struct {
		SHA       string
		Truncated *bool
		Tree      []struct{ Path, Mode, Type, SHA string }
	}
	if err := get("trees/"+commit.Tree.SHA+"?recursive=1", &tree); err != nil || tree.Truncated == nil || *tree.Truncated || tree.SHA != commit.Tree.SHA {
		return errBundle
	}
	b.Files = map[string][]byte{}
	for _, entry := range tree.Tree {
		name, found := strings.CutPrefix(entry.Path, b.Directory+"/")
		if !found || entry.Type == "tree" {
			continue
		}
		if !localPath(name) || entry.Type != "blob" || entry.Mode != "100644" && entry.Mode != "100755" || !revision.MatchString(entry.SHA) {
			return errBundle
		}
		if _, exists := b.Files[name]; exists {
			return errBundle
		}
		var blob struct {
			SHA, Encoding string
			Content       []byte
		}
		if err := get("blobs/"+entry.SHA, &blob); err != nil || blob.SHA != entry.SHA || blob.Encoding != "base64" {
			return errBundle
		}
		b.Files[name] = blob.Content
	}
	if err := validateSkill(b.Files, secrets); err != nil {
		return fmt.Errorf("Invalid GitHub skill. %w", err)
	}
	return nil
}
