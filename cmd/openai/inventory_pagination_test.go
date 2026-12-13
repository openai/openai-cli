package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/tidwall/gjson"
)

type inventoryPage struct {
	path, after, body string
}

const abortInventoryResponse = "<abort before headers>"

// Check every request, including continuations, through the production entrypoint.
func runInventoryPages(t *testing.T, family string, pages []inventoryPage, wantExit int, forbidden ...string) gjson.Result {
	t.Helper()
	auth := "Bearer synthetic-scope-api-key"
	if family == "groups" {
		auth = "Bearer synthetic-scope-admin-key"
	}
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		i := int(calls.Add(1)) - 1
		if i >= len(pages) {
			t.Errorf("unexpected extra inventory request (after contains U+FFFD: %t)", strings.ContainsRune(r.URL.Query().Get("after"), '\uFFFD'))
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		page := pages[i]
		query := url.Values{"limit": {"100"}}
		if page.after != "" {
			query.Set("after", page.after)
		}
		if r.Method != http.MethodGet || r.URL.Path != page.path || r.URL.RawQuery != query.Encode() ||
			r.Header.Get("OpenAI-Project") != "proj_scope" || r.Header.Get("Authorization") != auth ||
			r.Header.Get("X-Inventory-Marker") != "synthetic-private-header" {
			t.Errorf("unexpected operation, cursor, scope or credential on request %d", i+1)
		}
		if page.body == abortInventoryResponse {
			panic(http.ErrAbortHandler)
		}
		if i+1 < len(pages) && pages[i+1].body == abortInventoryResponse {
			// Use a fresh connection so net/http cannot retry a stale connection.
			w.Header().Set("Connection", "close")
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("X-Request-ID", "synthetic-private-request-id")
		io.WriteString(w, page.body)
	}))
	defer server.Close()

	env := append(inventoryScopeEnv(server), "OPENAI_CUSTOM_HEADERS=X-Inventory-Marker: synthetic-private-header")
	result := runMainDispatchWithEnv(t, "bash", env, "openai", "inventory", "export", "--project-id", "proj_scope", "--only", strings.ReplaceAll(family, "_", "-"))
	assertInventoryScopeNoCredentials(t, result)
	assertInventoryScriptRedacted(t, result)
	for _, marker := range forbidden {
		for _, value := range []string{marker, url.QueryEscape(marker)} {
			if strings.Contains(result.stdout, value) || strings.Contains(result.stderr, value) {
				t.Fatal("inventory exposed a forbidden value on stdout or stderr")
			}
		}
	}
	if result.code != wantExit || int(calls.Load()) != len(pages) || !json.Valid([]byte(result.stdout)) {
		t.Fatalf("unexpected export: exit=%d requests=%d valid JSON=%t", result.code, calls.Load(), json.Valid([]byte(result.stdout)))
	}
	if wantExit != 0 && !strings.Contains(result.stderr, "Inventory incomplete") {
		t.Error("missing incomplete inventory diagnostic")
	}
	report := gjson.Parse(result.stdout)
	if report.Get("scope.project_id").Str != "proj_scope" || report.Get("complete").Value() != (wantExit == 0) {
		t.Fatal("incorrect project or report completion")
	}
	return report
}

func TestInventoryGroupContinuation(t *testing.T) {
	const path = "/organization/projects/proj_scope/groups"
	const first = `{"object":"list","data":[{"object":"project.group","group_id":"group_a","project_id":"proj_scope","group_name":"synthetic-private-name","group_type":"group","created_at":1}],"has_more":true,"next":"group_a"}`
	emptyPage := func(cursor string) string {
		return `{"object":"list","data":[],"has_more":true,"next":"` + cursor + `"}`
	}
	const last = `{"object":"list","data":[{"object":"project.group","group_id":"group_c","project_id":"proj_scope","group_name":"synthetic-private-name","group_type":"tenant_group","created_at":2}],"has_more":false,"next":null}`
	for _, tc := range []struct {
		name, cursor, third string
		wantExit            int
	}{
		{"empty intermediate page", "group_b", last, 0},
		{"opaque cursor", "opaque+/=", last, 0},
		{"query delimiters", "opaque+/=&limit=7#fragment", last, 0},
		{"wrong project after empty page", "group_b", strings.Replace(last, "proj_scope", "proj_other", 1), 1},
		{"repeated cursor", "group_a", "", 1},
		{"repeated opaque cursor", "opaque+/=", emptyPage("opaque+/="), 1},
		{"cycle to first cursor", "opaque+/=", emptyPage("group_a"), 1},
		{"reflected header", "group_synthetic-private-header", "", 1},
		{"reflected opaque header", "+synthetic-private-header/=", "", 1},
		{"escaped reflected header", `+\uFFFDsynthetic-priv\u0061te-header/=`, "", 1},
		{"unpaired high surrogate", `cursorProbe+\uD800/=`, "", 1},
		{"unpaired low surrogate", `cursorProbe+\udfff/=`, "", 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pages := []inventoryPage{{path, "", first}, {path, "group_a", emptyPage(tc.cursor)}}
			if tc.third != "" {
				pages = append(pages, inventoryPage{path, tc.cursor, tc.third})
			}
			report := runInventoryPages(t, "groups", pages, tc.wantExit, "group_b", "proj_other", "opaque+/=",
				"cursorProbe", `\uD800`, `\udfff`, "\uFFFD", `\uFFFD`, `\ufffd`, `synthetic-priv\u0061te-header`)
			groups := report.Get(`families.#(name=="groups")`)
			if groups.Get("selected").Raw != "true" || groups.Get("complete").Value() != (tc.wantExit == 0) ||
				groups.Get("items.0.group_id").Str != "group_a" {
				t.Fatal("incorrect group coverage")
			}
			if tc.wantExit == 0 {
				if groups.Get("status").Str != "complete" || groups.Get("pages").Int() != 3 ||
					groups.Get("items.#").Int() != 2 || groups.Get("items.1.group_id").Str != "group_c" {
					t.Error("expected both groups across three validated pages")
				}
			} else if groups.Get("status").Str != "invalid_page" || groups.Get("items.#").Int() != 1 ||
				groups.Get("pages").Int() != int64(len(pages)-1) {
				t.Error("invalid group page changed prior results")
			}
		})
	}
}

func TestInventoryGroupCursorTransportFailure(t *testing.T) {
	const path = "/organization/projects/proj_scope/groups"
	const raw = `cursorProbe+/=&q=\uD834\udd1e\uFFFD\\uD800`
	const decoded = "cursorProbe+/=&q=\U0001D11E\uFFFD\\uD800"
	pages := []inventoryPage{
		{path, "", `{"object":"list","data":[{"object":"project.group","group_id":"group_a","project_id":"proj_scope","group_name":"synthetic-private-name","group_type":"group","created_at":1}],"has_more":true,"next":"` + raw + `"}`},
		{path, decoded, abortInventoryResponse},
	}
	report := runInventoryPages(t, "groups", pages, 1, raw, decoded, "cursorProbe", "after=", "\uFFFD", `\uD800`)
	groups := report.Get(`families.#(name=="groups")`)
	if groups.Get("status").Str != "request_failed" || groups.Get("http_status").Exists() ||
		groups.Get("complete").Raw != "false" || groups.Get("pages").Int() != 1 ||
		groups.Get("items.#").Int() != 1 || groups.Get("items.0.group_id").Str != "group_a" {
		t.Fatal("transport failure changed the validated group page or its coverage")
	}
}

func TestInventoryVectorFilesInvalidDiscoveryPage(t *testing.T) {
	pages := []inventoryPage{
		{"/vector_stores", "", `{"object":"list","data":[{"object":"vector_store","id":"vs_a","usage_bytes":0,"created_at":1,"last_active_at":null,"expires_at":null}],"first_id":"vs_a","last_id":"vs_a","has_more":true}`},
		{"/vector_stores", "vs_a", `{"object":"list","data":[{"object":"vector_store","id":"vs_invalid","created_at":null,"name":"synthetic-private-store"}],"first_id":"vs_invalid","last_id":"vs_invalid","has_more":false}`},
		{"/vector_stores/vs_a/files", "", `{"object":"list","data":[],"has_more":false}`},
	}
	report := runInventoryPages(t, "vector_store_files", pages, 1, "vs_invalid")
	stores := report.Get(`families.#(name=="vector_stores")`)
	if stores.Get("dependency").Raw != "true" || stores.Get("status").Str != "invalid_page" ||
		stores.Get("pages").Int() != 1 || stores.Get("items.#").Int() != 1 {
		t.Fatal("incorrect store discovery after a malformed second page")
	}
	store := stores.Get("items.0")
	if len(store.Map()) != 6 || store.Get("id").Str != "vs_a" || store.Get("object").Str != "vector_store" ||
		store.Get("usage_bytes").Raw != "0" || store.Get("created_at").Raw != "1" ||
		store.Get("last_active_at").Raw != "null" || store.Get("expires_at").Raw != "null" {
		t.Fatal("incorrect serialized store projection")
	}
	files := report.Get(`families.#(name=="vector_store_files")`)
	if files.Get("complete").Raw != "false" || files.Get("status").Str != "parent_discovery_incomplete" ||
		files.Get("parent_discovery.status").Str != "invalid_page" || files.Get("unattempted_parents").Raw != "0" ||
		files.Get("parents.#").Int() != 1 || files.Get("parents.0.id").Str != "vs_a" || files.Get("parents.0.complete").Raw != "true" {
		t.Fatal("successful file enumeration masked incomplete store discovery")
	}
}

func TestInventoryVectorFilesInvalidLaterPage(t *testing.T) {
	pages := []inventoryPage{
		{"/vector_stores", "", `{"object":"list","data":[{"object":"vector_store","id":"vs_a"},{"object":"vector_store","id":"vs_b"}],"first_id":"vs_a","last_id":"vs_b","has_more":false}`},
		{"/vector_stores/vs_a/files", "", `{"object":"list","data":[{"object":"vector_store.file","id":"file_a","vector_store_id":"vs_a","usage_bytes":0,"created_at":1,"status":"completed","last_error":null,"attributes":{"note":"synthetic-private-attribute"}}],"first_id":"file_a","last_id":"file_a","has_more":true}`},
		{"/vector_stores/vs_a/files", "file_a", `{"object":"list","data":[
			{"object":"vector_store.file","id":"file_discard","vector_store_id":"vs_a","usage_bytes":2,"created_at":1,"status":"completed","last_error":null},
			{"object":"vector_store.file","id":"file_invalid","vector_store_id":"vs_a","usage_bytes":null,"created_at":2,"status":"failed","last_error":{"code":"invalid_file","message":"synthetic-private-error"}}
		],"first_id":"file_discard","last_id":"file_invalid","has_more":false}`},
		{"/vector_stores/vs_b/files", "", `{"object":"list","data":[{"object":"vector_store.file","id":"file_b","vector_store_id":"vs_b","usage_bytes":3,"created_at":4,"status":"in_progress","last_error":null}],"first_id":"file_b","last_id":"file_b","has_more":false}`},
	}
	report := runInventoryPages(t, "vector_store_files", pages, 1, "file_discard", "file_invalid")
	files := report.Get(`families.#(name=="vector_store_files")`)
	if files.Get("complete").Raw != "false" || files.Get("status").Str != "incomplete" ||
		files.Get("parent_discovery.complete").Raw != "true" || files.Get("unattempted_parents").Raw != "0" ||
		files.Get("pages").Int() != 2 || files.Get("parents.#").Int() != 2 || files.Get("items.#").Int() != 2 {
		t.Fatal("incorrect vector file coverage")
	}
	for i, want := range []struct{ store, file, status, usage, created, fileStatus string }{
		{"vs_a", "file_a", "invalid_page", "0", "1", "completed"},
		{"vs_b", "file_b", "complete", "3", "4", "in_progress"},
	} {
		parent, item := files.Get("parents").Array()[i], files.Get("items").Array()[i]
		if parent.Get("id").Str != want.store || parent.Get("status").Str != want.status ||
			parent.Get("complete").Value() != (want.status == "complete") || parent.Get("pages").Int() != 1 ||
			parent.Get("items").Int() != 1 {
			t.Errorf("incorrect parent outcome for %s", want.store)
		}
		if len(item.Map()) != 6 || item.Get("id").Str != want.file || item.Get("object").Str != "vector_store.file" ||
			item.Get("vector_store_id").Str != want.store || item.Get("status").Str != want.fileStatus ||
			item.Get("usage_bytes").Raw != want.usage || item.Get("created_at").Raw != want.created {
			t.Errorf("incorrect file projection for %s", want.store)
		}
	}
}

func TestInventoryVectorFilesMaxInt64(t *testing.T) {
	const maximum = "9223372036854775807"
	pages := []inventoryPage{
		{"/vector_stores", "", `{"object":"list","data":[{"object":"vector_store","id":"vs_max","usage_bytes":9223372036854775807,"created_at":9223372036854775807}],"first_id":"vs_max","last_id":"vs_max","has_more":false}`},
		{"/vector_stores/vs_max/files", "", `{"object":"list","data":[{"object":"vector_store.file","id":"file_max","vector_store_id":"vs_max","usage_bytes":9223372036854775807,"created_at":9223372036854775807,"status":"completed","last_error":null}],"first_id":"file_max","last_id":"file_max","has_more":false}`},
	}
	report := runInventoryPages(t, "vector_store_files", pages, 0)
	for _, want := range []struct{ family, id string }{{"vector_stores", "vs_max"}, {"vector_store_files", "file_max"}} {
		family := report.Get(`families.#(name=="` + want.family + `")`)
		if family.Get("complete").Raw != "true" || family.Get("status").Str != "complete" ||
			family.Get("items.#").Int() != 1 || family.Get("items.0.id").Str != want.id {
			t.Fatalf("unexpected %s coverage at maximum int64", want.family)
		}
		// Compare the JSON tokens directly. Floating-point conversion loses precision here.
		for _, field := range []string{"usage_bytes", "created_at"} {
			if family.Get("items.0."+field).Raw != maximum {
				t.Errorf("%s.%s did not serialize as the exact maximum int64", want.family, field)
			}
		}
	}
}
