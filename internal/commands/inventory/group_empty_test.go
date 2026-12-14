package inventory

import (
	"context"
	"net/url"
	"strings"
	"testing"
)

func TestGroupsEmptyContinuingPage(t *testing.T) {
	calls := 0
	r := collect(t.Context(), scope{ProjectID: "proj_example"}, []string{"groups"}, nil, func(_ context.Context, f family, path string, q url.Values) ([]byte, int, error) {
		calls++
		if f.name != "groups" || !f.admin || path != "organization/projects/proj_example/groups" || q.Get("limit") != "100" {
			t.Fatal("unexpected group request")
		}
		if calls == 1 {
			if q.Get("after") != "" {
				t.Fatalf("initial cursor = %q", q.Get("after"))
			}
			return []byte(`{"object":"list","data":[],"has_more":true,"next":"cursor_a"}`), 200, nil
		}
		if calls != 2 || q.Get("after") != "cursor_a" {
			t.Fatalf("unexpected request %d cursor %q", calls, q.Get("after"))
		}
		return []byte(`{"object":"list","data":[{"object":"project.group","group_id":"group_a","project_id":"proj_example","group_name":"private-name","group_type":"group","created_at":1}],"has_more":false,"next":null}`), 200, nil
	})
	if !r.Complete || calls != 2 {
		t.Fatalf("incomplete groups: calls=%d report=%+v", calls, r)
	}
	for _, got := range r.Families {
		if got.Name == "groups" {
			if !got.Complete || got.Pages != 2 || len(got.Items) != 1 || got.Items[0]["group_id"] != "group_a" {
				t.Fatalf("unexpected groups: %+v", got)
			}
			if _, ok := got.Items[0]["group_name"]; ok {
				t.Fatal("projected the group name")
			}
			return
		}
	}
	t.Fatal("groups missing")
}

func TestGroupsRejectInvalidEmptyPageCursors(t *testing.T) {
	for name, body := range map[string]string{
		"missing":          `{"object":"list","data":[],"has_more":true}`,
		"null":             `{"object":"list","data":[],"has_more":true,"next":null}`,
		"empty":            `{"object":"list","data":[],"has_more":true,"next":""}`,
		"non-string":       `{"object":"list","data":[],"has_more":true,"next":1}`,
		"control":          `{"object":"list","data":[],"has_more":true,"next":"group_\n"}`,
		"missing terminal": `{"object":"list","data":[],"has_more":false}`,
		"extra terminal":   `{"object":"list","data":[],"has_more":false,"next":"group_a"}`,
	} {
		t.Run(name, func(t *testing.T) {
			if _, _, _, err := projectPage([]byte(body), testFamily("groups"), "proj_example", nil); err != errInvalid {
				t.Fatalf("expected invalid group page, got %v", err)
			}
		})
	}
}

func TestGroupCursorCompatibility(t *testing.T) {
	for _, tc := range []struct {
		name, cursor string
		accept       bool
	}{
		{"opaque", "opaque+/=", true},
		{"opaque byte limit", strings.Repeat("é", 2048), true},
		{"opaque over limit", strings.Repeat("é", 2048) + "a", false},
		{"long ID", strings.Repeat("a", 4097), true},
		{"long reflected ID", strings.Repeat("a", 4097) + "private-value", false},
		{"reflected opaque", "+private-value/=", false},
		{"key pattern", "+sk-proj-" + strings.Repeat("a", 32), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := `{"object":"list","data":[{"object":"project.group","group_id":"group_a","project_id":"proj_example","group_name":"private-name","group_type":"group","created_at":1}],"has_more":true,"next":"` + tc.cursor + `"}`
			_, more, cursor, err := projectPage([]byte(body), testFamily("groups"), "proj_example", []string{"private-value"})
			if tc.accept {
				if err != nil || !more || cursor != tc.cursor {
					t.Fatal("lost or changed a group continuation")
				}
			} else if err != errInvalid || more || cursor != "" {
				t.Fatal("accepted an unsafe group continuation")
			}
		})
	}
}

func TestLosslessCursorTruncatedEscape(t *testing.T) {
	for _, raw := range []string{`\`, `\u`, `\u0`, `\u00`, `\u000`} {
		if losslessCursor([]byte(raw), "\uFFFD") {
			t.Fatalf("accepted truncated escape %q", raw)
		}
	}
}

func TestGroupCursorUnicode(t *testing.T) {
	// Supply JSON escapes verbatim. An empty want means the entire page must fail.
	for _, tc := range []struct{ name, raw, want string }{
		{"high alone", `\uD800`, ""},
		{"low alone", `\udfff`, ""},
		{"reversed", `\uDC00\uD800`, ""},
		{"two high", `\uD800\uDBFF`, ""},
		{"non-low escape", `\uD800\u0041`, ""},
		{"separated pair", `\uD834x\uDD1E`, ""},
		{"escaped second backslash", `\uD834\\uDD1E`, ""},
		{"backslash then high", `\\\uD800`, ""},
		{"replacement then low", `\uFFFD\uDC00`, ""},
		{"pair then high", `\uD834\uDD1E\ud800`, ""},
		{"pair", `\ud834\uDD1e`, "\U0001D11E"},
		{"literal replacement", "\uFFFD", "\uFFFD"},
		{"escaped replacement", `\ufffd`, "\uFFFD"},
		{"literal backslash", `\\uD800`, `\uD800`},
		{"mixed valid escapes", `\uFFFD\\uD800\ud834\uDD1e\u002b\/=`, "\uFFFD\\uD800\U0001D11E+/="},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := `{"object":"list","data":[{"object":"project.group","group_id":"group_a","project_id":"proj_example"}],"has_more":true,"next":"` + tc.raw + `"}`
			items, more, cursor, err := projectPage([]byte(body), testFamily("groups"), "proj_example", nil)
			if tc.want == "" {
				if err != errInvalid || len(items) != 0 || more || cursor != "" {
					t.Fatal("retained a group page with a malformed cursor")
				}
			} else if err != nil || len(items) != 1 || !more || cursor != tc.want {
				t.Fatal("changed or rejected a valid Unicode cursor")
			}
		})
	}
}

func TestGroupCursorEscapedFields(t *testing.T) {
	const start = `{"object":"list","data":[{"object":"project.group","group_id":"group_a","project_id":"proj_example"}],"has_more":true,`
	// A genuine U+FFFD makes even the valid cases exercise the escape scanner.
	for _, tc := range []struct{ name, fields, want string }{
		{"escaped key", `"n\u0065xt":"a\uFFFD"`, "a\uFFFD"},
		{"escaped key with lone surrogate", `"\u006eext":"a\uD800"`, ""},
		{"duplicate decoded key", `"next":"a","ne\u0078t":"b"`, ""},
		{"embedded quote", `"next":"a\"b\uFFFD"`, "a\"b\uFFFD"},
		{"lone surrogate after quote", `"next":"a\"b\uDC00"`, ""},
		{"unrelated surrogates", `"ignored":{"next":"\uD800"},"next":"a\uFFFDb","other":"\uDC00"`, "a\uFFFDb"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := []byte(start + tc.fields + "}")
			items, more, cursor, err := projectPage(body, testFamily("groups"), "proj_example", nil)
			if tc.want == "" {
				if err != errInvalid || more || cursor != "" || len(items) != 0 {
					t.Fatal("accepted an ambiguous or malformed group continuation")
				}
				return
			}
			if err != nil || !more || cursor != tc.want || len(items) != 1 || items[0]["group_id"] != "group_a" {
				t.Fatal("lost the group or changed its continuation")
			}
		})
	}
}
