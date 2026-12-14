package inventory

import (
	"strings"
	"testing"

	"github.com/openai/openai-cli/internal/request"
)

func TestInventoryHeaderValues(t *testing.T) {
	got := request.AppendPrivateHeaderValues(nil, []string{
		"OpenAI-Project: proj_scope", "X-Private:  a:b  ",
		"X-Short: x", "X-Empty: ", "malformed",
	}, "x-other: two\nopenai-project: proj_scope")
	if len(got) != 3 || got[0] != "a:b" || got[1] != "x" || got[2] != "two" {
		t.Fatalf("unexpected custom-header protection: %#v", got)
	}
	if !safeToken("proj_scope", got) {
		t.Fatal("explicit project context must remain usable")
	}
	for _, id := range []string{"file_x", "file_two"} {
		if safeToken(id, got) {
			t.Fatal("a header value reflected in an identifier must be rejected")
		}
	}
}

func TestInventoryHeaderBudget(t *testing.T) {
	tests := []struct {
		name      string
		headers   []string
		inherited string
		want      bool
	}{
		{"empty", nil, "", true},
		{"flags at count", make([]string, 128), "", true},
		{"flags over count", make([]string, 129), "", false},
		{"env at count", nil, strings.Repeat("X: v\n", 128), true},
		{"env over count", nil, strings.Repeat("X: v\n", 129), false},
		{"mixed at count", []string{"Y: v"}, strings.Repeat("X: v\n", 127), true},
		{"mixed over count", []string{"Y: v"}, strings.Repeat("X: v\n", 128), false},
		{"blank env lines", nil, strings.Repeat("\n", 128), true},
		{"flag bytes at limit", []string{strings.Repeat("x", 32768)}, "", true},
		{"flag bytes over limit", []string{strings.Repeat("x", 32769)}, "", false},
		{"env bytes at limit", nil, strings.Repeat("x", 32768), true},
		{"env bytes over limit", nil, strings.Repeat("x", 32769), false},
		{"mixed bytes at limit", []string{"x"}, strings.Repeat("y", 32767), true},
		{"mixed bytes over limit", []string{"xx"}, strings.Repeat("y", 32767), false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := inventoryHeadersWithinBudget(tt.headers, tt.inherited); got != tt.want {
				t.Fatalf("got %v, want %v", got, tt.want)
			}
		})
	}
}
