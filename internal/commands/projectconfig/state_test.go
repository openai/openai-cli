package projectconfig

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/openai/openai-go/v4"
	"github.com/openai/openai-go/v4/option"
)

func TestWorkspaceLockAndStateBinding(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"HOME", "XDG_CONFIG_HOME", "APPDATA"} {
		t.Setenv(name, dir)
	}
	target := binding{Workspace: "sample", Organization: "org_example", Project: "proj_test", Source: "example", Endpoint: "https://example.invalid/"}
	first, st, err := openStore(target)
	if err != nil {
		t.Fatal(err)
	}
	defer first.close()
	if second, _, err := openStore(target); err != errLocked {
		if second != nil {
			second.close()
		}
		t.Fatal("workspace not serialized", err)
	}
	st.Plan = "approved"
	st.Pending = &attempt{Key: "example"}
	if err := first.save(&st); err != nil {
		t.Fatal(err)
	}
	first.close()
	wrong := target
	wrong.Project = "proj_other"
	if s, _, err := openStore(wrong); err != errState {
		if s != nil {
			s.close()
		}
		t.Fatal("mismatched target reopened state")
	}
	s, got, err := openStore(target)
	if err != nil {
		t.Fatal(err)
	}
	defer s.close()
	if got.Pending == nil || got.Pending.Key != "example" || got.Plan != "approved" {
		t.Fatal("pending marker missing")
	}
	name := filepath.Join(s.dir, stateName)
	if err := os.WriteFile(name, []byte("changed"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := s.save(&got); err != errSave {
		t.Fatal("overwrote replaced state")
	}
	data, err := os.ReadFile(name)
	if err != nil || string(data) != "changed" {
		t.Fatal("external edits lost")
	}
	entries, err := os.ReadDir(s.dir)
	if err != nil || len(entries) != 2 {
		t.Fatal("temporary files left behind")
	}
}

func testRun(t *testing.T, handler http.HandlerFunc) *run {
	t.Helper()
	for _, name := range []string{"OPENAI_API_KEY", "OPENAI_ADMIN_KEY", "OPENAI_PROJECT_ID", "OPENAI_ORG_ID", "OPENAI_BASE_URL", "OPENAI_CUSTOM_HEADERS"} {
		t.Setenv(name, "")
	}
	server := httptest.NewTLSServer(handler)
	t.Cleanup(server.Close)
	file := fixture(t, t.TempDir(), "config.yaml", targetYAML+"resources: {store: {kind: vector-store, ownership: create, fields: {name: demo}}}\n")
	src, err := loadManifest(file, nil)
	if err != nil {
		t.Fatal(err)
	}
	target := binding{src.Workspace, server.URL + "/", src.Organization, src.Project, file}
	client := openai.NewClient(option.WithHTTPClient(server.Client()), option.WithBaseURL(target.Endpoint), option.WithAPIKey("synthetic"), option.WithOrganization(src.Organization), option.WithProject(src.Project), option.WithMaxRetries(0))
	a := &api{target: target, project: client, apiKey: true}
	st := state{Version: 1, Target: target, Resources: map[string]record{}}
	p, err := buildPlan(t.Context(), src, a, st, options{})
	if err != nil || p.Status != "ready" {
		t.Fatal("cannot preview", err)
	}
	return &run{api: a, source: src, plan: p, state: &st}
}

const storeResult = `{"object":"vector_store","id":"vs_1","name":"demo"}`

func TestCheckpointFailuresNeverRepeatWrites(t *testing.T) {
	for _, failAt := range []int{1, 2, 3} {
		t.Run(fmt.Sprint(failAt), func(t *testing.T) {
			var writes atomic.Int32
			x := testRun(t, func(w http.ResponseWriter, r *http.Request) {
				if r.Method == "POST" {
					writes.Add(1)
				}
				w.Header().Set("Content-Type", "application/json")
				_, _ = io.WriteString(w, storeResult)
			})
			var saved []byte
			count := 0
			x.save = func(s *state) error {
				count++
				if count == failAt {
					return errSave
				}
				saved = encoded(s)
				return nil
			}
			if err := x.apply(t.Context(), x.plan.Approval, false, ""); !errors.Is(err, errSave) {
				t.Fatalf("lost save error: %v", err)
			}
			if failAt == 1 {
				if writes.Load() != 0 {
					t.Fatal("write before durable marker")
				}
				return
			}
			x.state = &state{}
			if err := canonical(saved, x.state); err != nil || x.state.Pending == nil {
				t.Fatal("missing last good marker")
			}
			if failAt == 2 {
				if err := x.apply(t.Context(), x.plan.Approval, true, ""); !errors.Is(err, errUnknown) {
					t.Fatalf("ambiguous success: %v", err)
				}
				if err := x.apply(t.Context(), x.plan.Approval, true, "vs_1"); err != nil {
					t.Fatal(err)
				}
			} else if err := x.apply(t.Context(), x.plan.Approval, true, ""); err != nil {
				t.Fatal(err)
			}
			if writes.Load() != 1 || x.state.Pending != nil || x.state.Resources["store"].ID != "vs_1" {
				t.Error("recovery lost or repeated the write")
			}
		})
	}
}

func TestCancelAfterDispatch(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var calls atomic.Int32
	release := make(chan struct{})
	defer close(release)
	x := testRun(t, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		_, _ = io.Copy(io.Discard, r.Body)
		cancel()
		<-release
	})
	var journal []byte
	x.save = func(s *state) error { journal = encoded(s); return nil }
	err := x.apply(ctx, x.plan.Approval, false, "")
	if !errors.Is(err, context.Canceled) || !errors.Is(err, errUnknown) {
		t.Fatalf("missing cancellation or ambiguity: %v", err)
	}
	x.state = &state{}
	if canonical(journal, x.state) != nil || x.state.Pending == nil {
		t.Fatal("missing pending write")
	}
	if err := x.apply(t.Context(), x.plan.Approval, true, ""); !errors.Is(err, errUnknown) || calls.Load() != 1 {
		t.Fatal("replayed canceled write")
	}
}

func TestMetadataOwnership(t *testing.T) {
	old := record{Fields: []string{"name", "metadata"}, Metadata: []string{"old"}}
	current := object{"name": "test", "metadata": object{"old": "a", "outside": "retain"}}
	desired := object{"metadata": object{"new": "b"}}
	view, err := managedView(current, desired, old)
	if err != nil || digest(view["metadata"]) != digest(object{"old": "a"}) {
		t.Fatal("incorrect ownership projection")
	}
	if err := preserveMetadata(current, desired, old); err != nil {
		t.Fatal(err)
	}
	if digest(desired["metadata"]) != digest(object{"new": "b", "outside": "retain"}) {
		t.Fatal("overwrote another owner's metadata")
	}
	clearBody := object{"metadata": object{}}
	if err := preserveMetadata(current, clearBody, old); err != nil || digest(clearBody["metadata"]) != digest(object{"outside": "retain"}) {
		t.Fatal("cleared unmanaged metadata")
	}
}
