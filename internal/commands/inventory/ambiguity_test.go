package inventory

import (
	"strings"
	"testing"
)

func TestDuplicateKeysRejected(t *testing.T) {
	cases := []struct{ name, body string }{
		{"envelope", `{"object":"list","data":[],"has_more":true,"has_more":false}`},
		{"record", `{"object":"list","data":[{"object":"file","id":"file_a","id":"file_b"}],"has_more":false}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, _, _, err := projectPage([]byte(tc.body), testFamily("files"), "proj_example", nil)
			if err == nil {
				t.Fatal("accepted duplicate JSON keys")
			}
		})
	}
}

func TestInventoryEnvelopeSyntax(t *testing.T) {
	cases := []struct {
		name, data string
		want       bool
	}{
		{"valid", `{"data":[{"id":1}],"more":false}`, true},
		{"escaped_duplicate", `{"id":1,"\u0069d":2}`, false},
		{"trailing", `{} {}`, false},
		{"array", `[]`, false},
		{"broken", `{"a":`, false},
		{"invalid_utf8", "{\"a\":\"\xff\"}", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, _, err := decodeEnvelope(strings.NewReader(tc.data), testFamily("project"), "proj_example", nil, maxTotalItems)
			if got := err == nil; got != tc.want {
				t.Fatalf("got %v, want %v", got, tc.want)
			}
		})
	}
}
