package inventory

import "testing"

func TestProjectPageAcceptsDocumentedValues(t *testing.T) {
	cases := []struct {
		name, family, body, field string
		want                      any
	}{
		{"service account none", "service_accounts", `{"object":"list","data":[{"id":"svc_example","object":"organization.project.service_account","role":"none","created_at":1}],"has_more":false}`, "role", "none"},
		{"project null status", "project", `{"id":"proj_example","object":"organization.project","created_at":1,"status":null}`, "status", nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			items, more, _, err := projectPage([]byte(tc.body), testFamily(tc.family), "proj_example", nil)
			if err != nil || more || len(items) != 1 {
				t.Fatalf("projection: items=%v more=%v err=%v", items, more, err)
			}
			got, ok := items[0][tc.field]
			if !ok || got != tc.want {
				t.Fatalf("%s = %v (present %v), want %v", tc.field, got, ok, tc.want)
			}
		})
	}
}
