package completionschema

import (
	"testing"

	"github.com/openai/openai-cli/internal/requestflag"
	"github.com/urfave/cli/v3"
)

func TestNumericCompletionChoices(t *testing.T) {
	for _, tc := range []struct {
		name     string
		enum     string
		declared []string
		matches  bool
	}{
		{"exponent", "[1000]", []string{"1e3"}, true},
		{"decimal zero", "[0]", []string{"-0.0e5"}, true},
		{"fraction", "[0.125]", []string{"125e-3"}, true},
		{"YAML leading decimal", "[-.125]", []string{"-125e-3"}, true},
		{"YAML trailing decimal", "[+001.e3]", []string{"1000"}, true},
		{"YAML separators", "[1_0.0_1]", []string{"10.01"}, true},
		{"leading decimal keeps precision", "[.5000000000000000001]", []string{"0.5"}, false},
		{"explicit sign keeps precision", "[+1.000000000000000000017]", []string{"1"}, false},
		{"separators keep precision", "[1.000000000_000000000017]", []string{"1"}, false},
		{"plain overflow stays numeric", "[1e350]", []string{`"1e350"`}, false},
		{"large exponent", "[1e350]", []string{"10e349"}, true},
		{"small exponent", "[1e-400]", []string{"10e-401"}, true},
		{"tagged overflow stays numeric", "[!!float 1e350]", []string{"10e349"}, true},
		{"arbitrary exponent", "[1e-1000000000000000000000]", []string{"10e-1000000000000000000001"}, true},
		{"nested exponents", "[{n: [1e350, 1e-400]}]", []string{`{"n":[10e349,10e-401]}`}, true},
		{"different nested exponent", "[{n: [1e350]}]", []string{`{"n":[1e351]}`}, false},
		{"quoted overflow stays text", `["1e350"]`, []string{`"1e350"`}, true},
		{"tagged string stays text", "[!!str 1e350]", []string{`"1e350"`}, true},
		{"nested numbers", "[{a: [1000, 0], b: 2}]", []string{`{"b":2.00,"a":[1e3,-0.0]}`}, true},
		{"different nested value", "[{a: [1000, 0]}]", []string{`{"a":[1e3,1]}`}, false},
		{"different array order", "[[1, 2]]", []string{`[2.0,1.0]`}, false},
		{"string is not a number", "[1000]", []string{`"1000"`}, false},
		{"equivalent schema choices", "[1000, 1000.0]", []string{"1e3"}, true},
		{"duplicate declaration", "[1000]", []string{"1000", "1e3"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			flag := &requestflag.Flag[any]{Name: "choice", Completion: requestflag.CompletionSpec{
				Domain: requestflag.CompletionClosed, Values: tc.declared,
			}}
			if err := flag.ValidateCompletion(); err != nil {
				t.Fatal(err)
			}
			command := &cli.Command{Name: "test", Flags: []cli.Flag{flag}}
			doc, err := decodeSchema([]byte("rule: {enum: " + tc.enum + "}"))
			if err != nil {
				t.Fatal(err)
			}
			failures := verify(doc, command, []Source{{Command: command, Flag: "choice", Pointers: []string{"#/rule"}}})
			if (len(failures) == 0) != tc.matches {
				t.Errorf("schema %s, declaration %v: %v", tc.enum, tc.declared, failures)
			}
		})
	}
}

func TestIntegerSchemaWithLargeExponents(t *testing.T) {
	// The exponent exceeds machine integer range. Its spelling still determines integer membership.
	const exponent = "1000000000000000000000"
	large, small := "1e"+exponent, "1e-"+exponent
	doc, err := decodeSchema([]byte("rule: {type: integer, enum: [" + large + ", " + small + ", 0e-" + exponent + "]}"))
	if err != nil {
		t.Fatal(err)
	}
	flag := &requestflag.Flag[any]{Name: "n", Completion: requestflag.CompletionSpec{
		Domain: requestflag.CompletionClosed, Values: []string{large, "0"},
	}}
	command := &cli.Command{Name: "test", Flags: []cli.Flag{flag}}
	rows := []Source{{Command: command, Flag: "n", Pointers: []string{"#/rule"}}}
	if failures := verify(doc, command, rows); len(failures) != 0 {
		t.Fatal(failures)
	}
	flag.Completion.Values = append(flag.Completion.Values, small)
	if failures := verify(doc, command, rows); len(failures) == 0 {
		t.Fatal("checker accepted a fractional choice for an integer schema")
	}
}

func TestNumericCompletionKeepsExactSchemaDecimal(t *testing.T) {
	// This integer rounds down in float64. YAML aliases must retain the same exact decimal.
	doc, err := decodeSchema([]byte("base: &base {type: integer, const: 9007199254740993.0}\nrule: {<<: *base}\n"))
	if err != nil {
		t.Fatal(err)
	}
	flag := &requestflag.Flag[int64]{Name: "n", Completion: requestflag.CompletionSpec{
		Domain: requestflag.CompletionClosed, Values: []string{"9007199254740993"},
	}}
	command := &cli.Command{Name: "test", Flags: []cli.Flag{flag}}
	rows := []Source{{Command: command, Flag: "n", Pointers: []string{"#/rule"}}}
	if failures := verify(doc, command, rows); len(failures) != 0 {
		t.Fatal(failures)
	}
	flag.Completion.Values = []string{"9007199254740992"}
	if failures := verify(doc, command, rows); len(failures) == 0 {
		t.Fatal("checker accepted a different integer beyond float64 precision")
	}
}
