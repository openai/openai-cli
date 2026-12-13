package inventory

import (
	"context"
	"encoding/json"
	"net/url"
	"strings"
	"testing"
)

func TestProjectRolesInventoryPaginationAndProjection(t *testing.T) {
	found := false
	for _, f := range families {
		if f.name == "roles" {
			found = true
		}
	}
	if !found {
		t.Fatal("project roles family is not registered")
	}
	calls := 0
	r := collect(t.Context(), scope{ProjectID: "proj_example"}, []string{"roles"}, []string{"private-value"}, func(ctx context.Context, f family, path string, q url.Values) ([]byte, int, error) {
		calls++
		if !f.admin || path != "projects/proj_example/roles" || q.Get("limit") != "100" {
			t.Fatalf("wrong request: family=%s path=%s query=%v", f.name, path, q)
		}
		switch calls {
		case 1:
			if q.Get("after") != "" {
				t.Fatal("unexpected first cursor")
			}
			return []byte(`{"object":"list","data":[{"object":"role","id":"role_a","predefined_role":true,"name":"private-value","description":"private-value","permissions":["private-value"],"resource_type":"api.project"}],"has_more":true,"next":"opaque+/="}`), 200, nil
		case 2:
			if q.Get("after") != "opaque+/=" {
				t.Fatalf("wrong continuation: %q", q.Get("after"))
			}
			return []byte(`{"object":"list","data":[{"object":"role","id":"role_b","predefined_role":false}],"has_more":false,"next":null}`), 200, nil
		default:
			t.Fatal("unexpected extra request")
			return nil, 0, nil
		}
	})
	if !r.Complete || calls != 2 {
		t.Fatalf("incomplete result: complete=%v calls=%d", r.Complete, calls)
	}
	var selected *familyResult
	for i := range r.Families {
		if r.Families[i].Name == "roles" {
			selected = &r.Families[i]
		}
	}
	if selected == nil || !selected.Complete || selected.Pages != 2 || len(selected.Items) != 2 {
		t.Fatalf("wrong role result: %#v", selected)
	}
	if selected.Items[0]["predefined_role"] != true || selected.Items[1]["predefined_role"] != false {
		t.Fatalf("boolean projection missing: %#v", selected.Items)
	}
	encoded, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(encoded), "private-value") || strings.Contains(string(encoded), `"permissions"`) || strings.Contains(string(encoded), `"resource_type"`) {
		t.Fatalf("unreviewed field or secret leaked: %s", encoded)
	}
}
func TestProjectRolePageValidation(t *testing.T) {
	f := testFamily("roles")
	cases := []struct{ name, body string }{
		{"null boolean", `{"object":"list","data":[{"object":"role","id":"role_a","predefined_role":null}],"has_more":false,"next":null}`},
		{"string boolean", `{"object":"list","data":[{"object":"role","id":"role_a","predefined_role":"true"}],"has_more":false,"next":null}`},
		{"missing next", `{"object":"list","data":[],"has_more":false}`},
		{"terminal cursor", `{"object":"list","data":[],"has_more":false,"next":"still_more"}`},
		{"empty cursor", `{"object":"list","data":[],"has_more":true,"next":""}`},
		{"credential cursor", `{"object":"list","data":[],"has_more":true,"next":"prefix-private-value-suffix"}`},
		{"control cursor", `{"object":"list","data":[],"has_more":true,"next":"cursor\nvalue"}`},
		{"oversized cursor", `{"object":"list","data":[],"has_more":true,"next":"` + strings.Repeat("x", 4097) + `"}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, _, _, err := projectPage([]byte(tc.body), f, "proj_example", []string{"private-value"}); err == nil {
				t.Fatal("invalid page accepted")
			}
		})
	}
	body := []byte(`{"object":"list","data":[],"has_more":true,"next":"opaque+/="}`)
	items, more, cursor, err := projectPage(body, f, "proj_example", nil)
	if err != nil || !more || cursor != "opaque+/=" || len(items) != 0 {
		t.Fatalf("empty continuation: items=%v more=%v cursor=%q err=%v", items, more, cursor, err)
	}
}
func TestProjectRolesRepeatedOpaqueCursor(t *testing.T) {
	calls := 0
	r := collect(t.Context(), scope{ProjectID: "proj_example"}, []string{"roles"}, nil, func(ctx context.Context, f family, path string, q url.Values) ([]byte, int, error) {
		calls++
		if calls == 1 {
			return []byte(`{"object":"list","data":[{"object":"role","id":"role_a"}],"has_more":true,"next":"abc+/="}`), 200, nil
		}
		if calls == 2 {
			return []byte(`{"object":"list","data":[{"object":"role","id":"role_b"}],"has_more":true,"next":"abc+/="}`), 200, nil
		}
		t.Fatal("repeated cursor caused a third request")
		return nil, 0, nil
	})
	if r.Complete || calls != 2 {
		t.Fatalf("complete=%v calls=%d", r.Complete, calls)
	}
	for _, f := range r.Families {
		if f.Name == "roles" {
			if f.Complete || f.Status != "invalid_page" || f.Pages != 1 || len(f.Items) != 1 {
				t.Fatalf("unexpected roles result: %#v", f)
			}
			return
		}
	}
	t.Fatal("roles result missing")
}
