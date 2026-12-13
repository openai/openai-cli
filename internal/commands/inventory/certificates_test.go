package inventory

import (
	"context"
	"encoding/json"
	"net/url"
	"strings"
	"testing"
)

func TestProjectCertificatesInventoryPaginationAndProjection(t *testing.T) {
	found := false
	for _, f := range families {
		if f.name == "certificates" {
			found = true
		}
	}
	if !found {
		t.Fatal("project certificates family is not registered")
	}
	calls := 0
	r := collect(t.Context(), scope{ProjectID: "proj_example"}, []string{"certificates"}, []string{"private-value"}, func(ctx context.Context, f family, path string, q url.Values) ([]byte, int, error) {
		calls++
		if !f.admin || path != "organization/projects/proj_example/certificates" || q.Get("limit") != "100" {
			t.Fatalf("wrong request: family=%s path=%s query=%v", f.name, path, q)
		}
		switch calls {
		case 1:
			if q.Get("after") != "" {
				t.Fatal("unexpected first cursor")
			}
			return []byte(`{"object":"list","data":[{"object":"organization.project.certificate","id":"cert_a","created_at":10,"active":true,"name":"private-value","certificate_details":{"valid_at":1,"expires_at":2},"unknown":"private-value"}],"has_more":true,"first_id":"cert_a","last_id":"cert_a"}`), 200, nil
		case 2:
			if q.Get("after") != "cert_a" {
				t.Fatalf("wrong continuation: %q", q.Get("after"))
			}
			return []byte(`{"object":"list","data":[{"object":"organization.project.certificate","id":"cert_b","created_at":20,"active":false}],"has_more":false,"first_id":"cert_b","last_id":"cert_b"}`), 200, nil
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
		if r.Families[i].Name == "certificates" {
			selected = &r.Families[i]
		}
	}
	if selected == nil || !selected.Complete || selected.Pages != 2 || len(selected.Items) != 2 {
		t.Fatalf("wrong certificates result: %#v", selected)
	}
	if selected.Items[0]["active"] != true || selected.Items[1]["active"] != false || selected.Items[0]["created_at"] != int64(10) {
		t.Fatalf("projection missing reviewed fields: %#v", selected.Items)
	}
	encoded, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(encoded), "private-value") || strings.Contains(string(encoded), `"certificate_details"`) {
		t.Fatalf("unreviewed data leaked: %s", encoded)
	}
	if _, ok := selected.Items[0]["name"]; ok {
		t.Fatal("certificate name leaked")
	}

}

func TestProjectCertificatePageValidation(t *testing.T) {
	found := false
	for _, f := range families {
		if f.name == "certificates" {
			found = true
		}
	}
	if !found {
		t.Fatal("project certificates family is not registered")
	}
	f := testFamily("certificates")
	cases := []struct{ name, body string }{
		{"null active", `{"object":"list","data":[{"object":"organization.project.certificate","id":"cert_a","active":null}],"has_more":false,"first_id":"cert_a","last_id":"cert_a"}`},
		{"string active", `{"object":"list","data":[{"object":"organization.project.certificate","id":"cert_a","active":"true"}],"has_more":false,"first_id":"cert_a","last_id":"cert_a"}`},
		{"duplicate id", `{"object":"list","data":[{"object":"organization.project.certificate","id":"cert_a","id":"cert_b","active":true}],"has_more":false,"first_id":"cert_a","last_id":"cert_a"}`},
		{"wrong object", `{"object":"list","data":[{"object":"other","id":"cert_a","active":true}],"has_more":false,"first_id":"cert_a","last_id":"cert_a"}`},
		{"wrong cursor", `{"object":"list","data":[{"object":"organization.project.certificate","id":"cert_a","active":true}],"has_more":true,"first_id":"cert_a","last_id":"other"}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, _, _, err := projectPage([]byte(tc.body), f, "proj_example", nil); err == nil {
				t.Fatal("invalid certificate page accepted")
			}
		})
	}
}
