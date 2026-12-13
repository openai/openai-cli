package requestflag

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/urfave/cli/v3"
)

type completionTestProvider interface {
	CompletionValues() []string
	CompletionValuesForPrefix(string) []string
	CompletionPath() CompletionPath
	ValidateCompletion() error
}

func closedCompletion(values ...string) CompletionSpec {
	return CompletionSpec{Domain: CompletionClosed, Values: values}
}

func TestCompletionIntrinsicValues(t *testing.T) {
	for _, tc := range []struct {
		name string
		flag completionTestProvider
		want []string
	}{
		{"free string", &Flag[string]{Completion: CompletionSpec{Domain: CompletionOpen}}, nil},
		{"free number", &Flag[int64]{Default: 42, Completion: CompletionSpec{Domain: CompletionOpen}}, nil},
		{"free object", &Flag[map[string]any]{Completion: CompletionSpec{Domain: CompletionOpen}}, nil},
		{"free untyped", &Flag[any]{Completion: CompletionSpec{Domain: CompletionOpen}}, nil},
		{"boolean", &Flag[bool]{Default: true, Completion: CompletionSpec{Domain: CompletionOpen}}, []string{"true", "false"}},
		{"optional boolean without schema null", &Flag[*bool]{Completion: CompletionSpec{Domain: CompletionOpen}}, []string{"true", "false"}},
		{"nullable number", &Flag[*int64]{Completion: CompletionSpec{Domain: CompletionOpen, Values: []string{"null"}}}, []string{"null"}},
		{"nullable text", &Flag[*string]{Completion: CompletionSpec{Domain: CompletionOpen, Values: []string{"null"}}}, []string{"null"}},
		{"outer boolean array", &Flag[[]bool]{Completion: CompletionSpec{Domain: CompletionOpen}}, []string{"true", "false"}},
		{"inner boolean", &InnerFlag[bool]{Completion: CompletionSpec{Domain: CompletionOpen}}, []string{"true", "false"}},
		{"inner optional boolean without schema null", &InnerFlag[*bool]{Completion: CompletionSpec{Domain: CompletionOpen}}, []string{"true", "false"}},
		// A nested flag consumes a whole array. Only the schema knows its item count.
		{"inner boolean array with minItems 2", &InnerFlag[[]bool]{Completion: CompletionSpec{Domain: CompletionOpen}}, nil},
		{"inner boolean array with declared pair", &InnerFlag[[]bool]{Completion: CompletionSpec{Domain: CompletionOpen, Values: []string{"[true,false]"}}}, []string{"[true,false]"}},
		{"inner boolean array with declared singletons", &InnerFlag[[]bool]{Completion: CompletionSpec{Domain: CompletionOpen, Values: []string{"[true]", "[false]"}}}, []string{"[true]", "[false]"}},
		{"closed Boolean", &Flag[bool]{Completion: closedCompletion("false")}, []string{"false"}},
		{"closed nullable Boolean", &Flag[*bool]{Completion: closedCompletion("false", "null")}, []string{"false", "null"}},
		{"explicit constant", &Flag[string]{Const: true, Default: "unrelated", Completion: closedCompletion(`"json"`)}, []string{"json"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := tc.flag.ValidateCompletion(); err != nil {
				t.Fatal(err)
			}
			if got := tc.flag.CompletionValues(); !slices.Equal(got, tc.want) {
				t.Fatalf("suggestions = %q; want %q", got, tc.want)
			}
		})
	}
}

func TestCompletionArgumentsPreserveTypes(t *testing.T) {
	checkCompletionArguments(t, &Flag[string]{Completion: closedCompletion(`"true"`, `"null"`, `"012"`, `"a: b"`, `"a:b"`, `"two words"`)},
		[]string{"true", "null", "012", "a: b", "a:b", "two words"},
		[]string{`"true"`, `"null"`, `"012"`, `"a: b"`, `"a:b"`, `"two words"`})
	checkCompletionArguments(t, &Flag[any]{Completion: closedCompletion(`"true"`, "true", `"null"`, "null", `"1"`, "1", `"ordinary"`, `""`, `"line\nnext"`)},
		[]string{`"true"`, "true", `"null"`, "null", `"1"`, "1", "ordinary", `""`, `"line\nnext"`},
		[]string{`"true"`, "true", `"null"`, "null", `"1"`, "1", `"ordinary"`, `""`, `"line\nnext"`})
	checkCompletionArguments(t, &Flag[int64]{Completion: closedCompletion("9223372036854775807", "-9223372036854775808", "1e3", "0.0")},
		[]string{"9223372036854775807", "-9223372036854775808", "1000", "0"},
		[]string{"9223372036854775807", "-9223372036854775808", "1000", "0"})
	checkCompletionArguments(t, &Flag[float64]{Completion: closedCompletion("0.1", "1e-7", "-2.5")},
		[]string{"0.1", "1e-7", "-2.5"}, []string{"0.1", "1e-7", "-2.5"})
	checkCompletionArguments(t, &Flag[*string]{Completion: closedCompletion(`"true"`, "null")},
		[]string{"true", "null"}, []string{`"true"`, "null"})
	checkCompletionArguments(t, &Flag[DateValue]{Completion: closedCompletion(`"2026-10-10"`)},
		[]string{"2026-10-10"}, []string{`"2026-10-10"`})
}

func checkCompletionArguments[T any](t *testing.T, flag *Flag[T], arguments, parsedJSON []string) {
	t.Helper()
	if err := flag.ValidateCompletion(); err != nil {
		t.Fatal(err)
	}
	if got := flag.CompletionValues(); !slices.Equal(got, arguments) {
		t.Fatalf("%T suggestions = %q; want %q", flag, got, arguments)
	}
	for i, argument := range arguments {
		copy := *flag
		if err := copy.Set("value", argument); err != nil {
			t.Fatalf("%T cannot parse suggested argument %q: %v", flag, argument, err)
		}
		got, err := json.Marshal(copy.Get())
		if err != nil || string(got) != parsedJSON[i] {
			t.Fatalf("%T argument %q produced %s, %v; want %s", flag, argument, got, err, parsedJSON[i])
		}
	}
}

func TestCompletionNestedRepeatedParserContracts(t *testing.T) {
	checkCompletionArguments(t, &Flag[[]any]{Completion: closedCompletion("null")},
		[]string{"null"}, []string{"[null]"})
	checkCompletionArguments(t, &Flag[[][]any]{Completion: closedCompletion(`["a",true]`, `[]`)},
		[]string{`["a",true]`, `[]`}, []string{`[["a",true]]`, `[[]]`})
	checkCompletionArguments(t, &Flag[[]map[string]any]{Completion: closedCompletion("null", `{"key":"value"}`)},
		[]string{"null", `{"key":"value"}`}, []string{"[null]", `[{"key":"value"}]`})

	for _, tc := range []struct {
		name string
		flag completionTestProvider
	}{
		{"typed nested array", &Flag[[][]string]{Completion: closedCompletion(`["a"]`)}},
		{"typed empty nested array", &Flag[[][]string]{Completion: closedCompletion(`[]`)}},
		{"typed nested null", &Flag[[][]string]{Completion: closedCompletion("null")}},
		{"untyped nested null", &Flag[[][]any]{Completion: closedCompletion("null")}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := tc.flag.ValidateCompletion(); err == nil {
				t.Fatal("completion accepted an argument that repeated Set cannot represent")
			}
			if got := tc.flag.CompletionValues(); len(got) != 0 {
				t.Fatalf("invalid completion produced suggestions: %q", got)
			}
		})
	}
}

func TestCompletionObjectParserRejectsScalarCandidates(t *testing.T) {
	for _, tc := range []struct {
		name string
		flag interface {
			completionTestProvider
			Set(string, string) error
		}
		argument string
	}{
		{"outer decimal", &Flag[map[string]any]{Completion: closedCompletion("1.5")}, "1.5"},
		{"inner string", &InnerFlag[map[string]any]{
			InnerField: "value", OuterFlag: &Flag[map[string]any]{},
			Completion: closedCompletion(`"kept"`),
		}, `"kept"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := tc.flag.ValidateCompletion(); err == nil {
				t.Fatal("object parser accepted scalar completion metadata")
			}
			if got := tc.flag.CompletionValues(); len(got) != 0 {
				t.Fatalf("object parser offered scalar suggestions: %q", got)
			}
			if err := tc.flag.Set("value", tc.argument); err == nil {
				t.Fatal("public object parser accepted a scalar argument")
			}
		})
	}

	t.Run("object controls", func(t *testing.T) {
		const object = `{"key":"value"}`
		checkCompletionArguments(t, &Flag[map[string]any]{Completion: closedCompletion(object)},
			[]string{object}, []string{object})
		outer := &Flag[map[string]any]{}
		inner := &InnerFlag[map[string]any]{InnerField: "value", OuterFlag: outer, Completion: closedCompletion(object)}
		if err := inner.ValidateCompletion(); err != nil {
			t.Fatal(err)
		}
		if got := inner.CompletionValues(); !slices.Equal(got, []string{object}) {
			t.Fatalf("inner object suggestions = %q", got)
		}
		if err := inner.Set("value", object); err != nil {
			t.Fatal(err)
		}
		got, err := json.Marshal(outer.Get())
		if err != nil || string(got) != `{"value":{"key":"value"}}` {
			t.Fatalf("inner object produced %s, %v", got, err)
		}
	})
}

func TestCompletionArrayArgumentGranularity(t *testing.T) {
	checkCompletionArguments(t, &Flag[[]string]{Completion: closedCompletion(`"true"`, `"a"`)},
		[]string{"true", "a"}, []string{`["true"]`, `["a"]`})
	checkCompletionArguments(t, &Flag[[]any]{Completion: closedCompletion(`"true"`, "true", `["a"]`)},
		[]string{`"true"`, "true", `["a"]`}, []string{`["true"]`, `[true]`, `[["a"]]`})
	checkCompletionArguments(t, &Flag[any]{Completion: closedCompletion(`["a"]`, "null")},
		[]string{`["a"]`, "null"}, []string{`["a"]`, "null"})
	inner := &InnerFlag[[]string]{InnerField: "value", Completion: closedCompletion(`["a"]`, `["true","null"]`)}
	if err := inner.ValidateCompletion(); err != nil {
		t.Fatal(err)
	}
	want := []string{`["a"]`, `["true","null"]`}
	if got := inner.CompletionValues(); !slices.Equal(got, want) {
		t.Fatalf("inner array suggestions = %q; want %q", got, want)
	}
	for _, argument := range want {
		outer := &Flag[map[string]any]{}
		inner.OuterFlag = outer
		if err := inner.Set("value", argument); err != nil {
			t.Fatal(err)
		}
		got, err := json.Marshal(outer.Get().(map[string]any)["value"])
		if err != nil || string(got) != argument {
			t.Fatalf("inner argument %s produced %s, %v", argument, got, err)
		}
	}
}

func TestCompletionFileReferenceEncoding(t *testing.T) {
	for _, flag := range []*Flag[string]{
		{BodyPath: "mode"}, {BodyRoot: true}, {QueryPath: "mode"}, {HeaderPath: "Mode"},
	} {
		flag.Completion = closedCompletion(`"@file://synthetic"`)
		checkCompletionArguments(t, flag, []string{`\@file://synthetic`}, []string{`"\\@file://synthetic"`})
	}
	for _, flag := range []*Flag[string]{{PathParam: "mode"}, {}} {
		flag.Completion = closedCompletion(`"@file://synthetic"`)
		checkCompletionArguments(t, flag, []string{"@file://synthetic"}, []string{`"@file://synthetic"`})
	}
	checkCompletionArguments(t, &Flag[any]{BodyPath: "mode", Completion: closedCompletion(`{"kind":"@file://synthetic","nested":["@data://synthetic"]}`)},
		[]string{`{"kind":"\\@file://synthetic","nested":["\\@data://synthetic"]}`},
		[]string{`{"kind":"\\@file://synthetic","nested":["\\@data://synthetic"]}`})
	inner := &InnerFlag[string]{OuterFlag: &Flag[map[string]any]{BodyPath: "object"}, Completion: closedCompletion(`"@literal"`)}
	if got := inner.CompletionValues(); !slices.Equal(got, []string{`\@literal`}) {
		t.Fatalf("inner request reference was not escaped: %q", got)
	}
	// The request layer removes this escape. Existing embedFiles tests cover that boundary.
}

func TestCompletionMatchesSemanticAndEncodedPrefixes(t *testing.T) {
	flag := &Flag[any]{BodyPath: "mode", Completion: closedCompletion(`"true"`, "true", `"@literal"`, `"ordinary"`)}
	for _, tc := range []struct {
		prefix string
		want   []string
	}{
		{"tr", []string{`"true"`, "true"}},
		{`"tr`, []string{`"true"`}},
		{"@li", []string{`\@literal`}},
		{`\@li`, []string{`\@literal`}},
		{"ord", []string{"ordinary"}},
		{"unknown", nil},
	} {
		if got := flag.CompletionValuesForPrefix(tc.prefix); !slices.Equal(got, tc.want) {
			t.Fatalf("prefix %q produced %q; want %q", tc.prefix, got, tc.want)
		}
	}
	inner := &InnerFlag[any]{Completion: closedCompletion(`"true"`, "true")}
	if got := inner.CompletionValuesForPrefix("tr"); !slices.Equal(got, []string{`"true"`, "true"}) {
		t.Fatalf("inner prefix lost a distinct union alternative: %q", got)
	}
}

func TestCompletionRejectsUnsupportedMetadata(t *testing.T) {
	for _, tc := range []struct {
		name string
		flag completionTestProvider
		err  string
	}{
		{"unknown", &Flag[string]{}, "completion domain"},
		{"unknown domain", &Flag[string]{Completion: CompletionSpec{Domain: 99}}, "completion domain"},
		{"empty closed", &Flag[string]{Completion: closedCompletion()}, "no values"},
		{"malformed JSON", &Flag[string]{Completion: closedCompletion(`"a"`, `broken`)}, "JSON literal"},
		{"multiple JSON values", &Flag[string]{Completion: closedCompletion(`"a" "b"`)}, "JSON literal"},
		{"wrong scalar type", &Flag[string]{Completion: closedCompletion("true")}, "not a string"},
		{"nullable literal null", &Flag[*string]{Completion: closedCompletion(`"null"`, "null")}, "nullable string parser"},
		{"empty raw argument", &Flag[string]{Completion: closedCompletion(`""`)}, "record protocol"},
		{"control raw argument", &Flag[string]{Completion: closedCompletion(`"line\nnext"`)}, "record protocol"},
		{"integer overflow", &Flag[int64]{Completion: closedCompletion("9223372036854775808")}, "int64"},
		{"integer fraction", &Flag[int64]{Completion: closedCompletion("0.5")}, "int64"},
		{"float fidelity", &Flag[float64]{Completion: closedCompletion("9007199254740993")}, "changes the literal"},
		{"huge exponent", &Flag[int64]{Completion: closedCompletion("1e1000000000")}, "int64"},
		{"inner array element", &InnerFlag[[]string]{Completion: closedCompletion(`"a"`)}, "parser"},
		{"escaped request literal", &Flag[string]{BodyPath: "mode", Completion: closedCompletion(`"\\@literal"`)}, "backslash-at"},
		{"unknown path", &Flag[string]{Completion: CompletionSpec{Domain: CompletionOpen, Path: 99}}, "path role"},
		{"closed path", &Flag[string]{Completion: CompletionSpec{Domain: CompletionClosed, Path: CompletionPathFile, Values: []string{`"a"`}}}, "path completion"},
		{"conflicting binary path", &Flag[string]{FileInput: true, Completion: CompletionSpec{Domain: CompletionOpen, Path: CompletionPathFileOrStdout}}, "standard output"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := tc.flag.ValidateCompletion(); err == nil || !strings.Contains(err.Error(), tc.err) {
				t.Fatalf("validation = %v; want error containing %q", err, tc.err)
			}
			if got := tc.flag.CompletionValues(); len(got) != 0 {
				t.Fatalf("invalid metadata leaked partial suggestions: %q", got)
			}
		})
	}
}

func TestCompletionPathRolesPreserveFileInput(t *testing.T) {
	for _, path := range []CompletionPath{CompletionPathFile, CompletionPathFileOrStdout} {
		flag := &Flag[string]{Completion: CompletionSpec{Domain: CompletionOpen, Path: path}}
		if err := flag.ValidateCompletion(); err != nil || flag.CompletionPath() != path || flag.IsFileInput() {
			t.Fatalf("path role changed request semantics: role=%d file=%v error=%v", flag.CompletionPath(), flag.IsFileInput(), err)
		}
	}
	file := &Flag[string]{FileInput: true, Completion: CompletionSpec{Domain: CompletionOpen}}
	if err := file.ValidateCompletion(); err != nil || file.CompletionPath() != CompletionPathFile || !file.IsFileInput() {
		t.Fatalf("binary file metadata changed: %v", err)
	}
}

type completionForbiddenSource struct{}

func (completionForbiddenSource) Lookup() (string, bool) { panic("completion read sources") }
func (completionForbiddenSource) String() string         { return "forbidden completion source" }
func (completionForbiddenSource) GoString() string       { return "completionForbiddenSource{}" }

func TestCompletionDoesNotParseOrRestrictRequestFlags(t *testing.T) {
	values := make([]string, 1, 4)
	values[0] = `"known"`
	flag := &Flag[string]{Name: "mode", BodyPath: "mode", Completion: CompletionSpec{Domain: CompletionOpen, Values: values},
		Sources:   cli.NewValueSourceChain(completionForbiddenSource{}),
		Validator: func(string) error { panic("completion called validator") }}
	if err := flag.ValidateCompletion(); err != nil {
		t.Fatal(err)
	}
	first := flag.CompletionValues()
	first[0] = "changed"
	if got := flag.CompletionValues(); !slices.Equal(got, []string{"known"}) || values[0] != `"known"` || values[:cap(values)][1] != "" {
		t.Fatalf("completion shares or changes metadata storage: %q, %q", got, values[:cap(values)])
	}
	if flag.applied || flag.IsSet() || flag.value != nil || flag.Count() != 0 {
		t.Fatal("completion initialized or modified the request flag")
	}
	flag.Validator = nil
	if err := flag.Set("mode", "future-value"); err != nil || flag.Get() != "future-value" {
		t.Fatalf("completion metadata restricted input: %v, %v", flag.Get(), err)
	}
	if got := flag.CompletionValues(); !slices.Equal(got, []string{"known"}) {
		t.Fatalf("runtime value changed declaration suggestions: %q", got)
	}
	outer := &Flag[map[string]any]{}
	inner := &InnerFlag[string]{OuterFlag: outer, InnerField: "mode", Completion: closedCompletion(`"known"`),
		Validator: func(string) error { panic("completion called inner validator") }}
	if err := inner.ValidateCompletion(); err != nil || len(inner.CompletionValues()) != 1 || outer.IsSet() || outer.value != nil {
		t.Fatalf("inner completion modified request state: %v", err)
	}
	inner.Validator = nil
	if err := inner.Set("mode", "future-value"); err != nil || outer.Get().(map[string]any)["mode"] != "future-value" {
		t.Fatalf("closed suggestions restricted existing inner input: %v", err)
	}
}

func TestCompletionUsesTheSelectedInputMode(t *testing.T) {
	spec := CompletionSpec{Domain: CompletionOpen, Values: []string{`"true"`, "null"}}
	outer := &Flag[any]{Name: "value", BodyPath: "value", InputPolicy: InputPolicyTextStructured, Completion: spec}
	root := &cli.Command{Flags: []cli.Flag{outer}}
	AddStructuredFlags(root)
	if got := outer.CompletionValues(); !slices.Equal(got, []string{"true"}) {
		t.Fatalf("ordinary text suggestions: %q", got)
	}
	companion := root.Flags[1].(*structuredFlag)
	if got := companion.CompletionValues(); !slices.Equal(got, []string{"null"}) {
		t.Fatalf("structured suggestions: %q", got)
	}
	if err := companion.Set("value-structured", "null"); err != nil || unwrappedInput(outer.Get()) != nil {
		t.Fatalf("structured null submitted %#v: %v", outer.Get(), err)
	}
	for _, legacy := range []bool{false, true} {
		f := &Flag[any]{Name: "value", BodyPath: "value", InputPolicy: InputPolicyTextStructured, Completion: spec, legacyInput: legacy}
		candidates := f.CompletionValues()
		if len(candidates) == 0 {
			t.Fatal("missing string choice")
		}
		if err := f.Set("value", candidates[0]); err != nil || f.Get() != "true" {
			t.Fatalf("legacy=%t: suggestion %q submitted %#v: %v", legacy, candidates[0], f.Get(), err)
		}
	}
	parent := &Flag[map[string]any]{}
	inner := &InnerFlag[any]{Name: "item.value", InnerField: "value", OuterFlag: parent, InputPolicy: InputPolicyTextStructured, Completion: spec}
	if got := inner.CompletionValues(); !slices.Equal(got, []string{"true"}) {
		t.Fatalf("nested text suggestions: %q", got)
	}
	if err := inner.Set("item.value", "true"); err != nil || parent.Get().(map[string]any)["value"] != "true" {
		t.Fatalf("nested text submitted %#v: %v", parent.Get(), err)
	}
}

func TestOptionalNumberDoesNotImplySchemaNull(t *testing.T) {
	f := &Flag[*int64]{Completion: CompletionSpec{Domain: CompletionOpen}}
	if got := f.CompletionValues(); len(got) != 0 {
		t.Fatalf("suggested non-schema values: %q", got)
	}
	f.Completion.Values = []string{"null"}
	if got := f.CompletionValues(); !slices.Equal(got, []string{"null"}) {
		t.Fatalf("missing declared null: %q", got)
	}
}

func TestTextAndStructuredCompletionRequireOneJSONValue(t *testing.T) {
	for _, malformed := range []string{"null true", "42 trailing", `{"id":1} {}`} {
		t.Run(malformed, func(t *testing.T) {
			outer := &Flag[any]{Name: "value", BodyPath: "value", InputPolicy: InputPolicyTextStructured,
				Completion: closedCompletion(`"valid"`, "42", malformed)}
			root := &cli.Command{Flags: []cli.Flag{outer}}
			AddStructuredFlags(root)
			if err := outer.ValidateCompletion(); err == nil {
				t.Errorf("accepted trailing data in %q", malformed)
			}
			for _, flag := range root.Flags {
				provider := flag.(interface{ CompletionValues() []string })
				if got := provider.CompletionValues(); len(got) != 0 {
					t.Errorf("--%s offered %q for invalid metadata", flag.Names()[0], got)
				}
			}
		})
	}
	valid := &Flag[any]{Name: "value", BodyPath: "value", InputPolicy: InputPolicyTextStructured,
		Completion: closedCompletion("  null \n", `"a b"`)}
	root := &cli.Command{Flags: []cli.Flag{valid}}
	AddStructuredFlags(root)
	if err := valid.ValidateCompletion(); err != nil {
		t.Fatal(err)
	}
	if got := root.Flags[1].(*structuredFlag).CompletionValues(); !slices.Equal(got, []string{"null"}) {
		t.Fatalf("structured candidate with valid outer whitespace: %q", got)
	}
}
