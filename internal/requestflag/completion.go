package requestflag

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math/big"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"unicode"
)

// CompletionDomain distinguishes missing metadata from an explicitly open input domain.
type CompletionDomain uint8

const (
	CompletionUnknown CompletionDomain = iota
	CompletionOpen
	CompletionClosed
)

// CompletionPath describes shell path suggestions without changing request encoding.
type CompletionPath uint8

const (
	CompletionPathNone CompletionPath = iota
	CompletionPathFile
	CompletionPathFileOrStdout // A local output file, or a literal dash for standard output.
)

// CompletionSpec contains suggestions, not additional input validation.
// Values contain JSON encodings of semantic arguments. Outer slice flags use
// element values; inner slice flags use complete arrays. Shell quoting is separate.
type CompletionSpec struct {
	Domain CompletionDomain
	Values []string
	Path   CompletionPath
}

func (f *Flag[T]) CompletionPath() CompletionPath {
	if f.FileInput {
		return CompletionPathFile
	}
	return f.Completion.Path
}

func (f *InnerFlag[T]) CompletionPath() CompletionPath { return f.Completion.Path }

// CompletionValues reads declaration metadata without accessing runtime values or sources.
// Invalid metadata returns no suggestions; ValidateCompletion reports the exact failure.
func (f *Flag[T]) CompletionValues() []string {
	values, _ := f.completionValues(nil)
	return values
}

func (f *InnerFlag[T]) CompletionValues() []string {
	values, _ := f.completionValues(nil)
	return values
}

// CompletionValuesForPrefix also matches semantic strings that require argument encoding.
// A nil result permits fallback suggestions. An empty, non-nil result means
// this flag has valid choices, but none match the prefix.
func (f *Flag[T]) CompletionValuesForPrefix(prefix string) []string {
	if f.Completion.Domain == CompletionUnknown {
		return nil
	}
	values, _ := f.completionValues(&prefix)
	return values
}

func (f *InnerFlag[T]) CompletionValuesForPrefix(prefix string) []string {
	if f.Completion.Domain == CompletionUnknown {
		return nil
	}
	values, _ := f.completionValues(&prefix)
	return values
}

// ValidateCompletion checks metadata coverage and representation, not request input.
func (f *Flag[T]) ValidateCompletion() error {
	_, err := f.completionValues(nil)
	return err
}

func (f *InnerFlag[T]) ValidateCompletion() error {
	_, err := f.completionValues(nil)
	return err
}

// EquivalentCompletionArguments checks a shell-specific spelling against an
// already validated suggestion. Literal text must keep its exact whitespace.
func EquivalentCompletionArguments(flag any, original, alternate string) bool {
	parser, ok := flag.(interface{ parseCompletionArgument(string) (any, error) })
	if !ok {
		return false
	}
	want, err := parser.parseCompletionArgument(original)
	if err != nil {
		return false
	}
	got, err := parser.parseCompletionArgument(alternate)
	return err == nil && reflect.DeepEqual(want, got)
}

// Probe one operand without running sources, validators or callbacks.
func (f *InnerFlag[T]) parseCompletionArgument(argument string) (any, error) {
	if !f.legacyInput && f.InputPolicy.preservesText() {
		return literalArgument[T](argument)
	}
	return parseCLIArg[T](argument)
}

func (f *Flag[T]) parseCompletionArgument(argument string) (any, error) {
	var zero T
	value := &cliValue[T]{value: zero}
	var parsed any
	var err error
	if !f.legacyInput && f.InputPolicy.preservesText() {
		detached := Flag[T]{value: value}
		err = detached.setLiteralValue(argument)
		parsed = detached.value.Get()
	} else {
		err = value.Set(argument)
		parsed = value.Get()
	}
	if err != nil {
		return nil, err
	}
	if reflect.TypeFor[T]().Kind() == reflect.Slice {
		return reflect.ValueOf(parsed).Index(0).Interface(), nil
	}
	return parsed, nil
}

func (f *Flag[T]) completionValues(prefix *string) ([]string, error) {
	if f.FileInput && f.Completion.Path == CompletionPathFileOrStdout {
		return nil, fmt.Errorf("file input cannot be a standard output destination")
	}
	typ := reflect.TypeFor[T]()
	argumentType := typ
	if typ.Kind() == reflect.Slice {
		argumentType = typ.Elem()
	}
	spec := f.Completion
	if !f.legacyInput && f.InputPolicy.preservesText() {
		spec = literalTextChoices(spec)
		argumentType = reflect.TypeFor[string]()
	}
	return completionArguments(spec, argumentType, f.CompletionPath(), completionEmbedsFiles(f), prefix, f.parseCompletionArgument)
}

func (f *InnerFlag[T]) completionValues(prefix *string) ([]string, error) {
	embedded := false
	if outer, ok := f.OuterFlag.(InRequest); ok {
		embedded = completionEmbedsFiles(outer)
	}
	spec, typ := f.Completion, reflect.TypeFor[T]()
	if !f.legacyInput && f.InputPolicy.preservesText() {
		spec, typ = literalTextChoices(spec), reflect.TypeFor[string]()
	}
	return completionArguments(spec, typ, f.CompletionPath(), embedded, prefix, f.parseCompletionArgument)
}

// Strict text operands submit strings. Other alternatives belong to the structured companion.
func literalTextChoices(spec CompletionSpec) CompletionSpec {
	if len(spec.Values) == 0 {
		return spec
	}
	var values []string
	for _, raw := range spec.Values {
		v, err := completionJSON([]byte(raw))
		if _, text := v.(string); text || err != nil {
			values = append(values, raw)
		}
	}
	if len(values) == 0 && spec.Domain == CompletionClosed {
		spec.Domain = CompletionOpen
	}
	spec.Values = values
	return spec
}

// The companion accepts JSON or YAML text. Offer canonical JSON for non-string choices.
func structuredCompletion(target structuredTarget) CompletionSpec {
	spec, _ := target.CompletionDeclaration()
	result := CompletionSpec{Domain: CompletionOpen}
	for _, raw := range spec.Values {
		var compact bytes.Buffer
		if err := json.Compact(&compact, []byte(raw)); err != nil {
			return CompletionSpec{}
		}
		if compact.Bytes()[0] == '"' {
			continue
		}
		literal, _ := json.Marshal(compact.String())
		result.Values = append(result.Values, string(literal))
	}
	return result
}

func completionEmbedsFiles(flag InRequest) bool {
	return !flag.IsFileInput() && flag.GetPathParam() == "" &&
		(flag.IsBodyRoot() || flag.GetBodyPath() != "" || flag.GetQueryPath() != "" || flag.GetHeaderPath() != "")
}

func completionArguments(spec CompletionSpec, typ reflect.Type, path CompletionPath, embedded bool, prefix *string, parse func(string) (any, error)) ([]string, error) {
	if spec.Domain != CompletionOpen && spec.Domain != CompletionClosed {
		return nil, fmt.Errorf("missing or unknown completion domain %d", spec.Domain)
	}
	if path > CompletionPathFileOrStdout || spec.Path > CompletionPathFileOrStdout {
		return nil, fmt.Errorf("unknown completion path role")
	}
	if path != CompletionPathNone {
		if spec.Domain != CompletionOpen || len(spec.Values) != 0 || typ.Kind() != reflect.String {
			return nil, fmt.Errorf("path completion requires an open string domain without finite choices")
		}
		return nil, nil
	}
	if spec.Domain == CompletionClosed && len(spec.Values) == 0 {
		return nil, fmt.Errorf("closed completion domain has no values")
	}
	literals := slices.Clone(spec.Values)
	if spec.Domain == CompletionOpen {
		scalar := typ
		if scalar.Kind() == reflect.Pointer {
			scalar = scalar.Elem()
		}
		if scalar.Kind() == reflect.Bool {
			literals = append(literals, "true", "false")
		}
	}
	if len(literals) == 0 {
		return nil, nil
	}
	values := []string{}
	for index, literal := range literals {
		argument, err := completionArgument(literal, typ, embedded, parse)
		if err != nil {
			return nil, fmt.Errorf("completion value %d for %s: %w", index, typ, err)
		}
		if prefix != nil && !strings.HasPrefix(argument, *prefix) {
			semantic, _ := completionJSON([]byte(literal))
			text, ok := semantic.(string)
			if !ok || !strings.HasPrefix(text, *prefix) {
				continue
			}
		}
		if !slices.Contains(values, argument) {
			values = append(values, argument)
		}
	}
	return values, nil
}

func completionArgument(literal string, typ reflect.Type, embedded bool, parse func(string) (any, error)) (argument string, err error) {
	// The existing parser can reject unsupported type combinations by panicking.
	// Metadata inspection must report that limitation without changing the parser.
	defer func() {
		if failure := recover(); failure != nil {
			argument, err = "", fmt.Errorf("existing parser cannot represent this value: %v", failure)
		}
	}()
	want, err := completionJSON([]byte(literal))
	if err != nil {
		return "", err
	}
	if embedded {
		want, err = completionEscapeFiles(want)
		if err != nil {
			return "", err
		}
	}
	scalar := typ
	if scalar.Kind() == reflect.Pointer {
		scalar = scalar.Elem()
	}
	if scalar.Kind() == reflect.String && want != nil {
		text, ok := want.(string)
		if !ok {
			return "", fmt.Errorf("literal is not a string")
		}
		if typ.Kind() == reflect.Pointer && text == "null" {
			return "", fmt.Errorf("literal string null cannot round-trip through the nullable string parser")
		}
		argument = text
	} else if scalar.Kind() == reflect.Int64 && want != nil {
		number, ok := want.(json.Number)
		if !ok {
			return "", fmt.Errorf("literal is not an integer")
		}
		decimal := completionNumber(number)
		zeros, err := strconv.Atoi(decimal.exponent)
		if err != nil || zeros < 0 || zeros > 18 || len(decimal.coefficient) > 20 {
			return "", fmt.Errorf("literal cannot be represented as int64")
		}
		argument = decimal.coefficient + strings.Repeat("0", zeros)
		if _, err := strconv.ParseInt(argument, 10, 64); err != nil {
			return "", fmt.Errorf("literal cannot be represented as int64")
		}
	} else {
		encoded, encodeErr := json.Marshal(want)
		if encodeErr != nil {
			return "", encodeErr
		}
		argument = string(encoded)
		// Keep ordinary untyped strings easy to match. Quote YAML-like strings
		// only when their bare representation changes the parsed value.
		if typ.Kind() == reflect.Interface {
			if text, ok := want.(string); ok && completionRecordSafe(text) {
				if parsed, parseErr := parse(text); parseErr == nil {
					if parsedText, ok := parsed.(string); ok && parsedText == text {
						return text, nil // The bare argument already round-tripped.
					}
				}
			}
		}
	}
	if !completionRecordSafe(argument) {
		return "", fmt.Errorf("argument cannot be represented by the completion record protocol")
	}
	parsed, err := parse(argument)
	if err != nil {
		return "", fmt.Errorf("existing parser rejects the suggestion: %w", err)
	}
	encoded, err := json.Marshal(parsed)
	if err != nil {
		return "", fmt.Errorf("parsed suggestion has no JSON representation: %w", err)
	}
	got, err := completionJSON(encoded)
	if err != nil {
		return "", err
	}
	if !completionEqual(got, want) {
		return "", fmt.Errorf("existing parser changes the literal value")
	}
	return argument, nil
}

func completionRecordSafe(argument string) bool {
	return argument != "" && !strings.ContainsFunc(argument, func(r rune) bool {
		return unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || r == '\u2028' || r == '\u2029'
	})
}

func completionJSON(encoded []byte) (any, error) {
	if !json.Valid(encoded) {
		return nil, fmt.Errorf("value is not a JSON literal")
	}
	var value any
	decoder := json.NewDecoder(bytes.NewReader(encoded))
	decoder.UseNumber()
	err := decoder.Decode(&value)
	return value, err
}

// Escaping happens before JSON encoding, including nested request strings.
func completionEscapeFiles(value any) (any, error) {
	switch value := value.(type) {
	case string:
		if strings.HasPrefix(value, `\@`) {
			return nil, fmt.Errorf("literal backslash-at cannot round-trip through request file expansion")
		}
		if strings.HasPrefix(value, "@") {
			return `\` + value, nil
		}
		return value, nil
	case []any:
		for i := range value {
			var err error
			value[i], err = completionEscapeFiles(value[i])
			if err != nil {
				return nil, err
			}
		}
	case map[string]any:
		for key := range value {
			var err error
			value[key], err = completionEscapeFiles(value[key])
			if err != nil {
				return nil, err
			}
		}
	}
	return value, nil
}

// CompletionLiteralKey gives equal JSON values the same representation for schema checks.
func CompletionLiteralKey(literal string) (string, error) {
	value, err := completionJSON([]byte(literal))
	if err != nil {
		return "", fmt.Errorf("expected a single JSON literal: %w", err)
	}
	encoded, err := json.Marshal(normalizeCompletionNumbers(value))
	return string(encoded), err
}

func completionEqual(left, right any) bool {
	switch left := left.(type) {
	case json.Number:
		right, ok := right.(json.Number)
		return ok && (left == right || completionNumber(left) == completionNumber(right))
	case []any:
		right, ok := right.([]any)
		if !ok || len(left) != len(right) {
			return false
		}
		for i := range left {
			if !completionEqual(left[i], right[i]) {
				return false
			}
		}
		return true
	case map[string]any:
		right, ok := right.(map[string]any)
		if !ok || len(left) != len(right) {
			return false
		}
		for key, value := range left {
			other, exists := right[key]
			if !exists || !completionEqual(value, other) {
				return false
			}
		}
		return true
	default:
		return reflect.DeepEqual(left, right)
	}
}

// Normalize only a private decoded copy. Preserve JSON types and array order.
func normalizeCompletionNumbers(value any) any {
	switch v := value.(type) {
	case json.Number:
		decimal := completionNumber(v)
		if decimal.exponent == "0" {
			return json.Number(decimal.coefficient)
		}
		return json.Number(decimal.coefficient + "e" + decimal.exponent)
	case []any:
		for i, item := range v {
			v[i] = normalizeCompletionNumbers(item)
		}
	case map[string]any:
		for key, item := range v {
			v[key] = normalizeCompletionNumbers(item)
		}
	}
	return value
}

// CompletionNumberIsInteger checks the mathematical value of a JSON number.
func CompletionNumberIsInteger(number json.Number) bool {
	value, err := completionJSON([]byte(number))
	n, ok := value.(json.Number)
	return err == nil && ok && !strings.HasPrefix(completionNumber(n).exponent, "-")
}

type completionDecimal struct {
	coefficient string
	exponent    string
}

// Represent a validated JSON number as coefficient times ten to the exponent.
// Keep the exponent separate so storage follows the spelling, even for 1e1000000000.
func completionNumber(number json.Number) completionDecimal {
	mantissa, negative := strings.CutPrefix(string(number), "-")
	var power string
	if i := strings.IndexAny(mantissa, "eE"); i >= 0 {
		mantissa, power = mantissa[:i], mantissa[i+1:]
	}
	whole, fraction, _ := strings.Cut(mantissa, ".")
	digits := strings.TrimLeft(whole+fraction, "0")
	if digits == "" {
		return completionDecimal{"0", "0"}
	}
	coefficient := strings.TrimRight(digits, "0")
	shift := len(digits) - len(coefficient) - len(fraction)
	var exponent big.Int
	if power != "" {
		exponent.SetString(power, 10)
	}
	exponent.Add(&exponent, big.NewInt(int64(shift)))
	if negative {
		coefficient = "-" + coefficient
	}
	return completionDecimal{coefficient, exponent.String()}
}
