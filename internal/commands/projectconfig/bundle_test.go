package projectconfig

import (
	"io"
	"net/http"
	"strings"
	"testing"
)

type transportFunc func(*http.Request) (*http.Response, error)

func (f transportFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestBundleGitHubAuthorization(t *testing.T) {
	// Intercept GitHub entirely. No external service or key is needed.
	original := http.DefaultTransport
	defer func() { http.DefaultTransport = original }()
	for _, key := range []string{"", "synthetic-github"} {
		calls := 0
		http.DefaultTransport = transportFunc(func(r *http.Request) (*http.Response, error) {
			calls++
			expected := ""
			if key != "" {
				expected = "Bearer " + key
			}
			if r.Method != "GET" || r.URL.String() != "https://api.github.com/repos/test/skills/git/commits/rev" || r.Header.Get("Authorization") != expected {
				t.Error("unexpected GitHub request")
			}
			return &http.Response{StatusCode: 307, Header: http.Header{"Location": {"https://example.invalid/"}}, Body: io.NopCloser(strings.NewReader("private response")), Request: r}, nil
		})
		read := githubReader(t.Context(), "test/skills", key)
		if read("commits/rev", &struct{}{}) != errBundle || calls != 1 {
			t.Fatal("unexpected retry or redirect")
		}
	}
}

func TestPinnedUpgradeRequiresChangedRevision(t *testing.T) {
	key := "skill"
	r := &resource{Kind: "skill", Ownership: "create", Bundle: "one.json", origin: "owner/repo@new/test", digest: "changed"}
	m := &manifest{Project: "proj_test", Resources: map[string]*resource{key: r}, order: []string{key}}
	old := record{Kind: "skill", ID: "skill_test", Project: "proj_test", Ownership: "create", Origin: "owner/repo@old/test", Local: "previous", Version: "1"}
	st := state{Resources: map[string]record{key: old}}
	a := &api{}
	p, err := buildPlan(t.Context(), m, a, st, options{})
	if err != nil || p.Status != "blocked" || p.Operations[0].Reason != "upgrade_required" {
		t.Fatal("unapproved upgrade", err)
	}
	p, err = buildPlan(t.Context(), m, a, st, options{Upgrade: true})
	if err != nil || p.Operations[0].Reason != "missing_credential" {
		t.Fatal("approval bypassed credential check", err)
	}
	r.origin = old.Origin
	p, err = buildPlan(t.Context(), m, a, st, options{Upgrade: true})
	if err != nil || p.Operations[0].Reason != "bundle_content_mismatch" {
		t.Fatal("same revision accepted new bytes", err)
	}
}
