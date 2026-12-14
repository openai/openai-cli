package inventory

import (
	"fmt"
	"maps"
	"math"
	"strings"
	"testing"
)

func TestVectorStoreProjectedNumbers(t *testing.T) {
	for _, tc := range []struct {
		name, fields string
		want         map[string]any
	}{
		{"omitted", "", map[string]any{}},
		{"zero", `,"usage_bytes":0,"created_at":0`, map[string]any{"usage_bytes": int64(0), "created_at": int64(0)}},
		{"nullable times", `,"expires_at":null,"last_active_at":null`, map[string]any{"expires_at": nil, "last_active_at": nil}},
		{"null usage", `,"usage_bytes":null`, nil},
		{"null created", `,"created_at":null`, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := `{"object":"list","data":[{"id":"vs_a","object":"vector_store"` + tc.fields + `}],"has_more":false}`
			items, _, _, err := projectPage([]byte(body), testFamily("vector_stores"), "proj_example", nil)
			if tc.want == nil {
				if err != errInvalid || len(items) != 0 {
					t.Fatalf("expected invalid page, got %v, %v", items, err)
				}
				return
			}
			want := map[string]any{"id": "vs_a", "object": "vector_store"}
			maps.Copy(want, tc.want)
			if err != nil || len(items) != 1 || !maps.Equal(items[0], want) {
				t.Fatalf("projected store = %v, %v, want %v", items, err, want)
			}
		})
	}
}

func TestVectorStoreFileParentProjection(t *testing.T) {
	f := vectorFilesFamily
	valid := `{"object":"list","data":[{"id":"file_a","object":"vector_store.file","vector_store_id":"vs_a","created_at":1,"usage_bytes":2,"status":"completed","attributes":{"private":"secret"},"last_error":{"message":"secret"}}],"has_more":false}`
	items, more, _, err := projectPage([]byte(valid), f, "vs_a", []string{"secret"})
	if err != nil || more || len(items) != 1 {
		t.Fatalf("valid page rejected: items=%v more=%v err=%v", items, more, err)
	}
	want := map[string]any{
		"id": "file_a", "object": "vector_store.file", "vector_store_id": "vs_a",
		"usage_bytes": int64(2), "created_at": int64(1), "status": "completed",
	}
	if !maps.Equal(items[0], want) {
		t.Fatal("expected exactly the six typed vector file fields")
	}
	cases := []struct{ name, body string }{
		{"missing", strings.Replace(valid, `"vector_store_id":"vs_a",`, "", 1)},
		{"wrong", strings.Replace(valid, `"vector_store_id":"vs_a"`, `"vector_store_id":"vs_b"`, 1)},
		{"secret", strings.Replace(valid, `"vector_store_id":"vs_a"`, `"vector_store_id":"secret"`, 1)},
		{"missing usage", strings.Replace(valid, `"usage_bytes":2,`, "", 1)},
		{"missing created", strings.Replace(valid, `"created_at":1,`, "", 1)},
		{"missing status", strings.Replace(valid, `"status":"completed",`, "", 1)},
		{"null status", strings.Replace(valid, `"status":"completed"`, `"status":null`, 1)},
		{"invalid usage", strings.Replace(valid, `"usage_bytes":2`, `"usage_bytes":"2"`, 1)},
		{"null usage", strings.Replace(valid, `"usage_bytes":2`, `"usage_bytes":null`, 1)},
		{"null created", strings.Replace(valid, `"created_at":1`, `"created_at":null`, 1)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, _, _, err := projectPage([]byte(tc.body), f, "vs_a", []string{"secret"}); err == nil {
				t.Fatal("accepted invalid vector file metadata")
			}
		})
	}
}

func TestVectorInventoryIntegerBoundaries(t *testing.T) {
	for _, fixture := range []struct {
		family family
		record string
	}{
		{testFamily("vector_stores"), `{"id":"vs_a","object":"vector_store","usage_bytes":%s,"created_at":%s,"status":"completed"}`},
		{vectorFilesFamily, `{"id":"file_a","object":"vector_store.file","vector_store_id":"vs_a","usage_bytes":%s,"created_at":%s,"status":"completed","last_error":null}`},
	} {
		for _, field := range []string{"usage_bytes", "created_at"} {
			for _, tc := range []struct {
				name, value string
				want        any
			}{
				{"zero", "0", int64(0)},
				{"maximum", "9223372036854775807", int64(math.MaxInt64)},
				{"negative", "-1", nil},
				{"fraction", "1.5", nil},
				{"overflow", "9223372036854775808", nil},
			} {
				t.Run(fixture.family.name+"/"+field+"/"+tc.name, func(t *testing.T) {
					usage, created := "2", "1"
					if field == "usage_bytes" {
						usage = tc.value
					} else {
						created = tc.value
					}
					body := `{"object":"list","data":[` + fmt.Sprintf(fixture.record, usage, created) + `],"has_more":false}`
					items, _, _, err := projectPage([]byte(body), fixture.family, "vs_a", nil)
					if tc.want == nil {
						if err != errInvalid || len(items) != 0 {
							t.Fatal("invalid integer did not reject the page")
						}
					} else if err != nil || len(items) != 1 || items[0][field] != tc.want {
						t.Fatalf("expected int64(%d) for %s", tc.want, field)
					}
				})
			}
		}
	}
}
