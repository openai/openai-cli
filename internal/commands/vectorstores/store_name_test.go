package vectorstores

import (
	"context"
	"net/http"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/openai/openai-go/v4"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestResolveNameRequiresCompleteInventory(t *testing.T) {
	const first = `{"data":[{"id":"vs_1","name":"Docs"}],"has_more":true}`
	for _, tc := range []struct{ name, page string }{
		{"reverse drift", `{"data":[{"id":"vs_1","name":"Docs"}],"has_more":false}`},
		{"conflicting name", `{"data":[{"id":"vs_1","name":"Changed"}],"has_more":false}`},
		{"different ID", `{"data":[{"id":"vs_2","name":"Docs"}],"has_more":false}`},
		{"missing name", `{"data":[{"id":"vs_2"}],"has_more":false}`},
		{"numeric name", `{"data":[{"id":"vs_2","name":1}],"has_more":false}`},
		{"invalid ID", `{"data":[{"id":"vs_2/path","name":"Docs"}],"has_more":false}`},
		{"inconsistent cursor", `{"data":[{"id":"vs_2","name":"other"}],"has_more":true,"last_id":"vs_99"}`},
		{"missing continuation", `{"data":[]}`},
		{"repeated cursor", first},
	} {
		t.Run(tc.name, func(t *testing.T) {
			service := testService(t, func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Query().Get("after") {
				case "":
					if tc.name == "reverse drift" {
						serviceJSON(w, 200, `{"data":[{"id":"vs_1","name":"other"}],"has_more":true}`)
					} else {
						serviceJSON(w, 200, first)
					}
				case "vs_1":
					serviceJSON(w, 200, tc.page)
				default:
					t.Error("unexpected page")
					serviceJSON(w, 400, `{}`)
				}
			})
			id, err := ResolveName(t.Context(), service, "Docs")
			require.Error(t, err)
			require.Empty(t, id)
		})
	}
}

func TestResolveNameHonorsCancellationAndCycles(t *testing.T) {
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	calls := 0
	service := modelService{listStores: func(_ context.Context, after string) (StorePage, error) {
		calls++
		if calls > 3 {
			t.Fatal("repeated cursor was followed")
		}
		if after == "vs_a" {
			return StorePage{Next: "vs_b"}, nil
		}
		return StorePage{Next: "vs_a"}, nil
	}}
	_, err := ResolveName(ctx, service, "A")
	require.ErrorContains(t, err, "repeated")
	require.Equal(t, 3, calls)
	stop()
	_, err = ResolveName(ctx, service, "A")
	require.ErrorIs(t, err, context.Canceled)
}

func TestDirectOpenLoadsPickerOnReturn(t *testing.T) {
	calls := 0
	current := openai.VectorStore{ID: "vs_right", Name: "right"}
	m := modelForTest(t, modelService{listStores: func(_ context.Context, after string) (StorePage, error) {
		calls++
		assert.Empty(t, after)
		return StorePage{Stores: []openai.VectorStore{{ID: "vs_other"}, current}}, nil
	}})
	m.directOpen = true
	m.setStore(&current)
	m.Init()
	require.Equal(t, "home", m.page)
	require.Zero(t, calls)
	modelComplete(t, m, modelKey(m, tea.KeyEscape))
	require.Equal(t, "stores", m.page)
	require.Equal(t, 1, calls)
	require.Equal(t, "vs_right", m.storeShortcutTarget().ID)
}

func TestResolveNameChecksOriginalPage(t *testing.T) {
	const docs = `{"data":[{"id":"vs_one","name":"Docs"}],"has_more":false}`
	for _, tc := range []struct {
		name, page, query string
		status            int
		media             string
		ok                bool
	}{
		{"partial", docs, "Docs", 206, "application/json", false},
		{"accepted", docs, "Docs", 202, "application/json", false},
		{"unexpected content type", docs, "Docs", 200, "text/plain", false},
		{"malformed parameters", docs, "Docs", 200, "application/json; charset", false},
		{"invalid media type", docs, "Docs", 200, "suffix+json", false},
		{"JSON with charset", docs, "Docs", 200, "application/json; charset=utf-8", true},
		{"vendor JSON", docs, "Docs", 200, "application/vnd.fixture+json", true},
		{"lone surrogate", `{"data":[{"id":"vs_one","name":"\uD800"}],"has_more":false}`, "�", 200, "application/json", false},
		{"invalid bytes", `{"data":[{"id":"vs_one","name":"` + "\xff" + `"}],"has_more":false}`, "�", 200, "application/json", false},
		{"valid escapes", `{"data":[{"id":"vs_one","name":"\uFFFD\\uD800\ud834\uDD1E"}],"has_more":false}`, `�\uD800𝄞`, 200, "application/json", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			service := testService(t, func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", tc.media)
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.page))
			})
			id, err := ResolveName(t.Context(), service, tc.query)
			if tc.ok {
				require.NoError(t, err)
				require.Equal(t, "vs_one", id)
			} else {
				require.Error(t, err)
				require.Empty(t, id)
			}
		})
	}
}

func TestResolveNameRejectsConflictingContentTypes(t *testing.T) {
	service := testService(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Add("Content-Type", "text/plain")
		_, _ = w.Write([]byte(`{"data":[{"id":"vs_one","name":"Docs"}],"has_more":false}`))
	})
	id, err := ResolveName(t.Context(), service, "Docs")
	require.Error(t, err)
	require.Empty(t, id)
}
