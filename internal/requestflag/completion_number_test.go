package requestflag

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestCompletionPreservesLargeAndSmallNumbers(t *testing.T) {
	literals := []string{"1e350", "1e-400", `{"n":1e350}`, `[1e350,{"n":1e-400}]`, "1e10000"}
	checkCompletionArguments(t, &Flag[any]{Completion: closedCompletion(literals...)}, literals, literals)

	floats := []string{"1.7976931348623157e308", "5e-324"}
	checkCompletionArguments(t, &Flag[float64]{Completion: closedCompletion(floats...)},
		floats, []string{"1.7976931348623157e+308", "5e-324"})
	checkCompletionArguments(t, &Flag[int64]{Completion: closedCompletion("92233720368547758070e-1", "-92233720368547758080e-1", "0e350")},
		[]string{"9223372036854775807", "-9223372036854775808", "0"},
		[]string{"9223372036854775807", "-9223372036854775808", "0"})

	for _, flag := range []completionTestProvider{
		&Flag[float64]{Completion: closedCompletion("1e350")},
		&Flag[float64]{Completion: closedCompletion("1e-400")},
		&Flag[float64]{Completion: closedCompletion("4e-324")},
		&Flag[int64]{Completion: closedCompletion("9223372036854775808")},
		&Flag[int64]{Completion: closedCompletion("-9223372036854775809")},
		&Flag[int64]{Completion: closedCompletion("1e-400")},
	} {
		if flag.ValidateCompletion() == nil || len(flag.CompletionValues()) != 0 {
			t.Errorf("%T suggested a number the parser cannot preserve", flag)
		}
	}
}

func TestCompletionNumberKeepsExponentCompact(t *testing.T) {
	// Adding one crosses every digit. Expanding ten to this power cannot fit in memory.
	nines := strings.Repeat("9", 4096)
	next := "1" + strings.Repeat("0", len(nines))
	for _, tc := range []struct{ value, key string }{
		{"10e" + nines, "1e" + next},
		{"0.1e-" + nines, "1e-" + next},
		{"-0.000e-" + nines, "0"},
		{"-100.00E+000002", "-1e4"},
		{`{"n":[10e350,"1e351"]}`, `{"n":[1e351,"1e351"]}`},
	} {
		got, err := CompletionLiteralKey(tc.value)
		if err != nil || got != tc.key {
			t.Fatalf("wrong compact representation for %d-byte literal: %v", len(tc.value), err)
		}
	}
	for literal, want := range map[json.Number]bool{
		json.Number("10e" + nines): true, json.Number("0.1e-" + nines): false,
		"-0e-1000000000": true, "150e-1": true, "15e-1": false, "null": false,
	} {
		if CompletionNumberIsInteger(literal) != want {
			t.Fatalf("incorrect integer membership for %d-byte literal", len(literal))
		}
	}
}
