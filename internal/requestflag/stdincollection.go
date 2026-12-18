package requestflag

import (
	"encoding/json"
	"fmt"
	"math"
	"reflect"

	"github.com/urfave/cli/v3"
)

// Query flags accept a whole collection from stdin. Other request locations
// retain their existing formatting and assignment rules.
func setRequestFlagFromStdin(flag cli.Flag, value any, onSet func(cli.Flag)) error {
	if handled, err := setUntypedFlagFromStdin(flag, value, onSet); handled {
		return err
	}
	if setter, ok := flag.(interface{ setStdinCollection(any) (bool, error) }); ok {
		if handled, err := setter.setStdinCollection(value); handled {
			if err != nil {
				return stdinValueError(flag, fmt.Errorf("cannot set flag %q from piped data: %w", flag.Names()[0], err))
			}
			if onSet != nil {
				onSet(flag)
			}
			return nil
		}
	}
	formatted, err := formatStdinFlagValue(flag, value)
	if err != nil {
		return stdinValueError(flag, fmt.Errorf("cannot format piped value for flag %q: %w", flag.Names()[0], err))
	}
	return setFlagFromStdin(flag, formatted, onSet)
}

func setUntypedFlagFromStdin(flag cli.Flag, value any, onSet func(cli.Flag)) (bool, error) {
	setter, ok := flag.(interface {
		setUntypedStdin(any) (bool, error)
	})
	if !ok {
		return false, nil
	}
	if !knownJSONValue(value, 0) {
		// Keep encoding/json's error types for unsupported values and cycles.
		if _, err := json.Marshal(value); err != nil {
			return true, stdinValueError(flag, fmt.Errorf("cannot format piped value for flag %q: %w", flag.Names()[0], err))
		}
	}
	handled, err := setter.setUntypedStdin(value)
	if !handled {
		return false, nil
	}
	if err != nil {
		return true, stdinValueError(flag, fmt.Errorf("cannot set flag %q from piped data: %w", flag.Names()[0], err))
	}
	if onSet != nil {
		onSet(flag)
	}
	return true, nil
}

// knownJSONValue recognizes decoded values that can be passed directly to
// the setter without formatting a throwaway JSON copy. Deep or unfamiliar
// values fall back to the standard encoder before any flag is mutated.
func knownJSONValue(value any, depth int) bool {
	if depth > 1000 { // Defer cycle detection to encoding/json.
		return false
	}
	switch v := value.(type) {
	case nil, bool, string, int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64:
		return true
	case float64:
		return !math.IsNaN(v) && !math.IsInf(v, 0)
	case json.Number:
		// json.Valid alone also accepts non-numbers and surrounding whitespace.
		return len(v) > 0 && (v[0] == '-' || '0' <= v[0] && v[0] <= '9') &&
			'0' <= v[len(v)-1] && v[len(v)-1] <= '9' && json.Valid([]byte(v))
	case map[string]any:
		for _, child := range v {
			if !knownJSONValue(child, depth+1) {
				return false
			}
		}
	case []any:
		for _, child := range v {
			if !knownJSONValue(child, depth+1) {
				return false
			}
		}
	default:
		return false
	}
	return true
}

func (f *Flag[T]) setUntypedStdin(value any) (bool, error) {
	if !acceptsParsedInput[T](f.InputPolicy) {
		return false, nil
	}
	converted, err := inputAsType(value, reflect.TypeFor[T]())
	if err != nil {
		return true, err
	}
	parsed := inputTyped[T](converted)
	if f.Validator != nil {
		if err := f.Validator(parsed); err != nil {
			return true, err
		}
	}
	if !f.applied {
		if err := f.PreParse(); err != nil {
			return true, err
		}
		f.applied = true
	}
	f.value = &cliValue[T]{parsed}
	f.count++
	f.hasBeenSet = true
	return true, nil
}

func (f *Flag[T]) setStdinCollection(value any) (bool, error) {
	input := reflect.ValueOf(value)
	typ := reflect.TypeFor[T]()
	if f.QueryPath == "" || input.Kind() != reflect.Slice || typ.Kind() != reflect.Slice {
		return false, nil
	}

	// Convert into a fresh value so errors cannot leave a partially assigned flag.
	// Reuse element conversion to match repeated CLI arguments, without changing
	// Set's append semantics or appending to a default collection.
	var collection T
	if !input.IsNil() {
		collection = reflect.MakeSlice(typ, 0, input.Len()).Interface().(T)
	}
	parsed := &cliValue[T]{collection}
	for i := 0; i < input.Len(); i++ {
		element, err := formatStdinFlagValue(f, input.Index(i).Interface())
		if err != nil {
			return true, err
		}
		if err := parsed.Set(element); err != nil {
			return true, err
		}
	}
	if !f.applied {
		if err := f.PreParse(); err != nil {
			return true, err
		}
	}
	if f.Validator != nil {
		if err := f.Validator(parsed.value); err != nil {
			return true, err
		}
	}
	f.value = parsed
	f.count++
	f.hasBeenSet = true
	return true, nil
}

// Normalize JSON numbers only at declared integer destinations. Other flags and
// request bodies retain the original number text; strings keep CLI syntax.
func formatStdinFlagValue(flag cli.Flag, value any) (string, error) {
	if number, ok := value.(json.Number); ok {
		switch flag.(type) {
		case *Flag[int64], *Flag[*int64], *Flag[[]int64],
			*InnerFlag[int64], *InnerFlag[*int64]:
			integer, err := jsonInteger(number)
			if err != nil {
				return "", err
			}
			return formatForFlagSet(integer)
		}
	}
	return formatForFlagSet(value)
}
