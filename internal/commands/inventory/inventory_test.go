package inventory

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"reflect"
	"strings"
	"testing"
)

type fixtureRead func(context.Context, family, string, url.Values) ([]byte, int, error)

func fixtureResponse(read fixtureRead) readPage {
	return func(ctx context.Context, f family, path string, query url.Values) (*http.Response, error) {
		body, status, err := read(ctx, f, path, query)
		return &http.Response{StatusCode: status, Body: io.NopCloser(bytes.NewReader(body))}, err
	}
}

func collect(ctx context.Context, target scope, selected []string, secrets []string, read fixtureRead) report {
	return collectInventory(ctx, target, selected, secrets, fixtureResponse(read), nil)
}

func projectPage(body []byte, f family, project string, secrets []string) ([]map[string]any, bool, string, error) {
	return decodePage(bytes.NewReader(body), f, project, secrets, maxTotalItems)
}

func testFamily(name string) family {
	for _, f := range families {
		if f.name == name {
			return f
		}
	}
	panic("unknown test family")
}

func selectedResult(t *testing.T, r report, name string) familyResult {
	t.Helper()
	for _, f := range r.Families {
		if f.Name == name && f.Selected {
			return f
		}
	}
	t.Fatalf("missing selected resource %q", name)
	return familyResult{}
}

func checkSettingProjection(t *testing.T, name, path, body string, want []map[string]any) {
	t.Helper()
	calls := 0
	r := collect(t.Context(), scope{ProjectID: "proj_example"}, []string{name}, []string{"private-value"}, func(_ context.Context, f family, got string, q url.Values) ([]byte, int, error) {
		calls++
		if !f.admin || !f.single || got != "organization/projects/proj_example/"+path || len(q) != 0 {
			t.Fatalf("unexpected request for %s: %s %v", name, got, q)
		}
		return []byte(body), 200, nil
	})
	if !strings.Contains(r.Redaction, "financial policy") || !strings.Contains(r.Redaction, "sensitive") {
		t.Fatal("report omits retained financial sensitivity")
	}
	got := selectedResult(t, r, name)
	if !r.Complete || calls != 1 || !got.Complete || got.Status != "complete" || got.Pages != 1 || !reflect.DeepEqual(got.Items, want) {
		t.Fatalf("%s returned %#v after %d requests", name, got, calls)
	}
}

func TestEveryFamilyProjectsOnlyReviewedFields(t *testing.T) {
	for _, f := range families {
		t.Run(f.name, func(t *testing.T) {
			id := "resource_example"
			if f.single {
				id = "proj_example"
			}
			record := map[string]any{f.id: id, "object": f.object, "project_id": "proj_example", "unknown": "private-value", "metadata": map[string]any{"secret": "private-value"}, "name": "private-value", "filename": "private-value", "email": "private-value", "redacted_value": "private-value", "api_key": map[string]any{"value": "private-value"}}
			for _, key := range f.numbers {
				record[key] = 123
			}
			for key, allowed := range f.enums {
				record[key] = strings.Fields(allowed)[0]
			}
			for _, key := range f.bools {
				record[key] = true
			}

			for _, key := range f.tokens {
				record[key] = "model-example"
			}
			if f.name == "hosted_tools" {
				for _, tool := range []string{"file_search", "web_search", "image_generation", "mcp", "code_interpreter"} {
					record[tool] = map[string]any{"enabled": true}
				}
			}

			if f.name == "data_retention" {
				record["object"] = "project.data_retention"
				record["type"] = "none"
			}

			if f.name == "spend_limit" {
				record["object"] = "project.spend_limit"
				record["threshold_amount"] = 123
				record["currency"] = "USD"
				record["interval"] = "month"
				record["enforcement"] = map[string]any{"status": "enforcing", "unknown": "private-value"}
			}
			if f.name == "spend_alerts" {
				record["threshold_amount"] = 123
				record["currency"] = "USD"
				record["interval"] = "month"
				record["notification_channel"] = map[string]any{"recipients": []string{"private-value"}}
			}

			if f.name == "model_permissions" {
				record["object"] = "project.model_permissions"
				record["mode"] = "allow_list"
				record["model_ids"] = []string{"model-example"}
			}
			var payload any = map[string]any{"object": "list", "data": []any{record}, "has_more": false, "next": nil, "unknown": "private-value"}
			if f.pageCursor {
				payload.(map[string]any)["object"] = "page"
			}
			if f.single {
				payload = record
			}
			body, err := json.Marshal(payload)
			if err != nil {
				t.Fatal(err)
			}
			items, more, _, err := projectPage(body, f, "proj_example", []string{"private-value"})
			if err != nil || more || len(items) != 1 {
				t.Fatalf("projection failed: items=%d more=%t err=%v", len(items), more, err)
			}
			encoded, _ := json.Marshal(items)
			for _, forbidden := range []string{"private-value", "unknown", "metadata", "filename", "email", "redacted_value", "api_key"} {
				// The fixed API-key object discriminator is intentionally retained.
				if forbidden == "api_key" {
					continue
				}
				if strings.Contains(string(encoded), forbidden) {
					t.Fatalf("unreviewed field retained: %s", forbidden)
				}
			}
			if f.id != "" && items[0][f.id] != id {
				t.Fatal("identifier not retained")
			}
		})
	}
}

func TestUntrustedScalarAndInvalidPages(t *testing.T) {
	cases := []struct{ name, family, body string }{
		{"reflected credential", "files", `{"object":"list","data":[{"object":"file","id":"prefix-private-value"}],"has_more":false}`},
		{"key-shaped identifier", "files", `{"object":"list","data":[{"object":"file","id":"sk-proj-aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}],"has_more":false}`},
		{"terminal control", "files", `{"object":"list","data":[{"object":"file","id":"file_\u001b"}],"has_more":false}`},
		{"missing has more", "files", `{"object":"list","data":[]}`},
		{"null data", "files", `{"object":"list","data":null,"has_more":false}`},
		{"empty continuation", "files", `{"object":"list","data":[],"has_more":true,"last_id":"file_a"}`},
		{"wrong cursor", "files", `{"object":"list","data":[{"object":"file","id":"file_a"}],"has_more":true,"last_id":"file_b"}`},
		{"missing required cursor", "files", `{"object":"list","data":[{"object":"file","id":"file_a"}],"has_more":true}`},
		{"invalid enum", "users", `{"object":"list","data":[{"object":"organization.project.user","id":"user_a","role":"owner member"}],"has_more":false}`},
		{"wrong group project", "groups", `{"object":"list","data":[{"object":"project.group","group_id":"group_a","project_id":"proj_other"}],"has_more":false,"next":null}`},
		{"wrong project", "project", `{"object":"organization.project","id":"proj_other"}`},
		{"wrong number", "files", `{"object":"list","data":[{"object":"file","id":"file_a","bytes":"private-value"}],"has_more":false}`},
		{"trailing JSON", "files", `{"object":"list","data":[],"has_more":false} {}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, _, _, err := projectPage([]byte(tc.body), testFamily(tc.family), "proj_example", []string{"private-value"})
			if err == nil {
				t.Fatal("accepted invalid page")
			}
			if strings.Contains(err.Error(), "private-value") {
				t.Fatal("error reflected data")
			}
		})
	}
}

func TestPaginationPerFamily(t *testing.T) {
	for _, f := range families {
		if f.single {
			continue
		}
		t.Run(f.name, func(t *testing.T) {
			calls := 0
			r := collect(t.Context(), scope{ProjectID: "proj_example"}, []string{f.name}, nil, func(ctx context.Context, actual family, path string, q url.Values) ([]byte, int, error) {
				calls++
				if actual.name != f.name || q.Get("limit") != "100" {
					t.Fatal("incorrect request")
				}
				if f.projectPath && path != "projects/proj_example/"+f.path {
					t.Fatal("incorrect project path")
				}
				if f.admin && !f.projectPath && path != "organization/projects/proj_example/"+f.path {

					t.Fatal("incorrect admin path")
				}
				if !f.admin && path != f.path {
					t.Fatal("incorrect resource path")
				}
				if f.name == "api_keys" && q.Get("owner_project_access") != "any" {
					t.Fatal("missing key visibility filter")
				}
				cursor := "resource_1"
				if f.nextCursor {
					cursor = "opaque_cursor"
				}
				cursorParam := "after"
				if f.pageCursor {
					cursorParam = "page"
				}
				if calls == 2 && q.Get(cursorParam) != cursor {
					t.Fatal("incorrect cursor")
				}
				record := map[string]any{f.id: fmt.Sprintf("resource_%d", calls), "object": f.object, "project_id": "proj_example"}
				if f.name == "spend_alerts" {
					record["threshold_amount"] = 123
					record["currency"] = "USD"
					record["interval"] = "month"
				}

				page := map[string]any{"object": "list", "data": []any{record}, "has_more": calls == 1}
				if f.pageCursor {
					page["object"] = "page"
				}
				if !f.admin {
					page["last_id"] = record[f.id]
				}
				if f.nextCursor {
					page["next"] = nil
					if calls == 1 {
						page["next"] = cursor
					}
				}
				body, _ := json.Marshal(page)
				return body, 200, nil
			})
			if !r.Complete || calls != 2 {
				t.Fatalf("pagination: complete=%t calls=%d", r.Complete, calls)
			}
			for _, result := range r.Families {
				if result.Selected && (result.Pages != 2 || len(result.Items) != 2) {
					t.Fatal("wrong page/item counts")
				}
			}
		})
	}
}

func TestPartialFailureAndCancellation(t *testing.T) {
	for _, mode := range []string{"denied", "failed", "cancelled", "repeated_page", "invalid_page"} {
		t.Run(mode, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			calls := 0
			r := collect(ctx, scope{ProjectID: "proj_example"}, []string{"files", "vector_stores"}, nil, func(ctx context.Context, f family, path string, q url.Values) ([]byte, int, error) {
				calls++
				if f.name == "vector_stores" {
					return []byte(`{"object":"list","data":[],"has_more":false}`), 200, nil
				}
				if calls == 1 || mode == "repeated_page" {
					return []byte(`{"object":"list","data":[{"object":"file","id":"file_a"}],"has_more":true,"last_id":"file_a"}`), 200, nil
				}
				switch mode {
				case "denied":
					return []byte("private-body"), 403, errors.New("private-body")
				case "failed":
					return nil, 500, errors.New("private-network-error")
				case "cancelled":
					cancel()
					return nil, 0, ctx.Err()
				default:
					return []byte(`{"data":null}`), 200, nil
				}
			})
			if r.Complete {
				t.Fatal("partial report marked complete")
			}
			files := r.Families[1]
			if files.Complete || files.Pages != 1 || len(files.Items) != 1 {
				t.Fatal("lost valid first page or marked complete")
			}
			want := map[string]string{"denied": "permission_denied", "failed": "request_failed", "cancelled": "cancelled", "repeated_page": "invalid_page", "invalid_page": "invalid_page"}[mode]
			if files.Status != want {
				t.Fatalf("status %q, want %q", files.Status, want)
			}
			if mode == "cancelled" && calls != 2 {
				t.Fatal("request sent after cancellation")
			}
			encoded, _ := json.Marshal(r)
			if strings.Contains(string(encoded), "private-") {
				t.Fatal("error data leaked")
			}
		})
	}
}

func TestOpaqueCursorDecoding(t *testing.T) {
	for _, name := range []string{"groups", "roles", "health_alert_rules"} {
		t.Run(name, func(t *testing.T) {
			f := testFamily(name)
			object := "list"
			if f.pageCursor {
				object = "page"
			}
			prefix := `{"object":"` + object + `","data":[],"has_more":true,"next":"`
			if _, more, next, err := projectPage([]byte(prefix+`\ud800"}`), f, "proj_example", nil); err != errInvalid || more || next != "" {
				t.Error("accepted a damaged cursor")
			}
			if _, more, next, err := projectPage([]byte(prefix+`\ufffd"}`), f, "proj_example", nil); err != nil || !more || next != "\uFFFD" {
				t.Error("lost a genuine replacement character")
			}
		})
	}
}
