package requestflag

import (
	"fmt"
	"reflect"
	"strconv"
	"strings"

	"github.com/urfave/cli/v3"
)

// InnerFlag[T] represents a CLI flag for the urfave/cli package that allows setting
// nested fields within other flags. For example, using `--foo.baz` will set the "baz"
// field on a parent flag named `--foo`.
type InnerFlag[
	T []any | []map[string]any | []DateTimeValue | []DateValue | []TimeValue | []string |
		[]float64 | []int64 | []bool | any | map[string]any | DateTimeValue | DateValue | TimeValue |
		string | float64 | int64 | bool |
		*string | *float64 | *int64 | *bool | *DateTimeValue | *DateValue | *TimeValue,
] struct {
	Completion  CompletionSpec
	InputPolicy InputPolicy
	Name        string
	DefaultText string
	Usage       string
	Aliases     []string
	Validator   func(T) error

	OuterFlag   cli.Flag
	InnerField  string
	DataAliases []string // alternate names recognized in YAML values passed as the outer flag

	// OuterIsArrayOfObjects tells an untyped outer flag (Flag[any], used for nullable
	// complex schemas) to seed its underlying value as []map[string]any rather than
	// map[string]any before SetInnerField runs. The hint is ignored for typed outer
	// flags whose zero value already carries a dispatchable reflect.Kind.
	OuterIsArrayOfObjects bool
	legacyInput           bool
	structured            bool
	literal               bool
}

// GetDataAliases returns the aliases recognized when parsing inner field keys from piped or flag YAML.
func (f *InnerFlag[T]) GetDataAliases() []string {
	return f.DataAliases
}

// GetInnerField returns the API field name that this inner flag sets on its outer flag's value.
// For example, the flag --parent.foo targeting a parameter whose OpenAPI property name is "foo"
// would return "foo". This is distinct from the flag's CLI name and from any DataAliases entries.
func (f *InnerFlag[T]) GetInnerField() string {
	return f.InnerField
}

type HasOuterFlag interface {
	cli.Flag
	SetOuterFlag(cli.Flag)
	GetOuterFlag() cli.Flag
	GetInnerField() string
	GetDataAliases() []string
}

func (f *InnerFlag[T]) SetOuterFlag(flag cli.Flag) {
	f.OuterFlag = flag
}

func (f *InnerFlag[T]) GetOuterFlag() cli.Flag {
	return f.OuterFlag
}

var _ cli.Flag = (*InnerFlag[any])(nil)

func (f *InnerFlag[T]) PreParse() error {
	return nil
}

func (f *InnerFlag[T]) PostParse() error {
	return nil
}

func (f *InnerFlag[T]) Set(name string, rawVal string) error {
	if f.structured {
		return fmt.Errorf("cannot combine --%s with --%s-structured", f.Name, f.Name)
	}
	var parsedValue T
	var err error
	if !f.legacyInput && f.InputPolicy.preservesText() {
		parsedValue, err = literalArgument[T](rawVal)
	} else {
		parsedValue, err = parseCLIArg[T](rawVal)
	}
	if err != nil {
		return err
	} else {
		err = f.setParsedValue(parsedValue)
		if err != nil {
			return err
		}
		f.literal = true
		return nil
	}
}

func (f *InnerFlag[T]) setParsedValue(parsedValue T) error {
	if f.Validator != nil {
		if err := f.Validator(parsedValue); err != nil {
			return err
		}
	}
	if _, protected := f.OuterFlag.Get().(InputValue); protected {
		return f.setInnerValue(InputValue{value: parsedValue, option: f.Name, expandSources: true})
	}
	return f.setInnerValue(parsedValue)
}

func (f *InnerFlag[T]) setInnerValue(parsedValue any) error {
	if f.OuterFlag.IsSet() {
		if input, ok := f.OuterFlag.Get().(InputValue); ok && len(input.pending) != 0 {
			return structuredInputError(f.Name, "cannot combine nested flags with a structured parent source")
		}
		v := reflect.ValueOf(unwrappedInput(f.OuterFlag.Get()))
		if v.IsValid() && v.Kind() != reflect.Map && v.Kind() != reflect.Slice {
			return fmt.Errorf("cannot combine --%s with a non-structured --%s value", f.Name, f.OuterFlag.Names()[0])
		}
	}
	if seeder, ok := f.OuterFlag.(InnerFieldSeeder); ok {
		seeder.SeedInnerCollection(f.OuterIsArrayOfObjects)
	}
	if settableInnerField, ok := f.OuterFlag.(SettableInnerField); ok {
		settableInnerField.SetInnerField(f.InnerField, parsedValue)
		return nil
	}
	return fmt.Errorf("Cannot set inner field on %v", f.OuterFlag)
}

func (f *InnerFlag[T]) setUntypedStdin(value any) (bool, error) {
	// Document fields are already decoded. Passing them through Set would
	// interpret a quoted "null" as nil or a string containing JSON as an object.
	var zero T
	switch any(zero).(type) {
	case string, *string, map[string]any, []string, []map[string]any, []any, nil:
	case int64, *int64, float64, *float64:
		// Keep existing numeric normalization and range checks, but reject
		// quoted numbers like any other incompatible document value.
		if _, text := value.(string); !text {
			return false, nil
		}
	case bool, *bool:
		if _, ok := value.(bool); ok {
			return false, nil
		}
		// Keep the original syntax error for malformed text. Parseable strings
		// and numbers (including 0 and 1) still fail the type check below.
		if text, ok := value.(string); ok {
			if _, err := strconv.ParseBool(text); err != nil {
				return true, err
			}
		}
	default:
		return false, nil
	}
	converted, err := inputAsType(value, reflect.TypeFor[T]())
	if err != nil {
		return true, err
	}
	parsed := inputTyped[T](converted)
	return true, f.setParsedValue(parsed)
}

func (f *InnerFlag[T]) isUntyped() bool { return reflect.TypeFor[T]().Kind() == reflect.Interface }

func (f *InnerFlag[T]) Get() any {
	var zeroValue T
	return zeroValue
}

func (f *InnerFlag[T]) String() string {
	return cli.FlagStringer(f)
}

func (f *InnerFlag[T]) IsSet() bool {
	return false
}

func (f *InnerFlag[T]) Names() []string {
	return cli.FlagNames(f.Name, f.Aliases)
}

var _ cli.DocGenerationFlag = (*InnerFlag[any])(nil)

func (f *InnerFlag[T]) TakesValue() bool {
	var t T
	return reflect.TypeOf(t) == nil || reflect.TypeOf(t).Kind() != reflect.Bool
}

func (f *InnerFlag[T]) GetUsage() string {
	return f.Usage
}

func (f *InnerFlag[T]) GetValue() string {
	return ""
}

func (f *InnerFlag[T]) GetDefaultText() string {
	return f.DefaultText
}

func (f *InnerFlag[T]) GetEnvVars() []string {
	return nil
}

func (f *InnerFlag[T]) IsDefaultVisible() bool {
	return false
}

func (f *InnerFlag[T]) TypeName() string {
	var zeroValue T
	ty := reflect.TypeOf(zeroValue)
	if ty == nil {
		return ""
	}
	if ty.Kind() == reflect.Pointer {
		ty = ty.Elem()
	}

	getTypeName := func(t reflect.Type) string {
		switch t.Kind() {
		case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
			reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
			return "int"
		case reflect.Float32, reflect.Float64:
			return "float"
		case reflect.Bool:
			return "boolean"
		case reflect.String:
			switch t.Name() {
			case "DateTimeValue":
				return "datetime"
			case "DateValue":
				return "date"
			case "TimeValue":
				return "time"
			default:
				return "string"
			}
		default:
			if t.Name() == "" {
				return "any"
			}
			return strings.ToLower(t.Name())
		}
	}

	switch ty.Kind() {
	case reflect.Slice:
		elemType := ty.Elem()
		return getTypeName(elemType)
	case reflect.Map:
		keyType := ty.Key()
		valueType := ty.Elem()
		return fmt.Sprintf("%s=%s", getTypeName(keyType), getTypeName(valueType))
	default:
		return getTypeName(ty)
	}
}

var _ cli.DocGenerationMultiValueFlag = (*InnerFlag[any])(nil)

func (f *InnerFlag[T]) IsMultiValueFlag() bool {
	return false
}

func (f *InnerFlag[T]) IsBoolFlag() bool {
	var zeroValue T
	_, isBool := any(zeroValue).(bool)
	return isBool
}

// WithInnerFlags takes a command and a map of flag names to inner flags,
// and returns a modified command with the appropriate inner flags set.
func WithInnerFlags(cmd cli.Command, innerFlagMap map[string][]HasOuterFlag) cli.Command {
	if len(innerFlagMap) == 0 {
		return cmd
	}

	// If any keys are unused by the end, we know that they were not valid
	unusedInnerFlagKeys := make(map[string]struct{})
	for name := range innerFlagMap {
		unusedInnerFlagKeys[name] = struct{}{}
	}

	updatedFlags := make([]cli.Flag, 0, len(cmd.Flags))
	for _, flag := range cmd.Flags {
		updatedFlags = append(updatedFlags, flag)
		for _, name := range flag.Names() {
			innerFlags, hasInnerFlags := innerFlagMap[name]
			if !hasInnerFlags {
				continue
			}

			delete(unusedInnerFlagKeys, name)

			for _, innerFlag := range innerFlags {
				innerFlag.SetOuterFlag(flag)
				updatedFlags = append(updatedFlags, innerFlag)
			}
		}
	}

	// If there are inner flags that don't correspond to any valid outer flag
	// names, then panic because the user probably made a typo or forgot to
	// delete inner flags that correspond to missing outer flags.
	if len(unusedInnerFlagKeys) > 0 {
		unusedKeys := make([]string, 0, len(unusedInnerFlagKeys))
		for key := range unusedInnerFlagKeys {
			unusedKeys = append(unusedKeys, key)
		}
		panic(fmt.Sprintf("Missing outer flags to use with inner flags: %v", unusedKeys))
	}

	result := cmd
	result.Flags = updatedFlags
	return result
}

// Helper function to verify that all inner flags have an outer flag set and
// follow the --foo.baz prefix format
func CheckInnerFlags(cmd cli.Command) error {
	var errors []string
	for _, flag := range cmd.Flags {
		if innerFlag, ok := flag.(HasOuterFlag); ok {
			outerFlag := innerFlag.GetOuterFlag()
			if outerFlag == nil {
				errors = append(errors, fmt.Sprintf("inner flag %s is missing an outer flag", flag.Names()))
				continue
			}

			innerFlagName := flag.Names()[0]
			valid := false
			for _, outerName := range outerFlag.Names() {
				if strings.HasPrefix(innerFlagName, outerName+".") {
					valid = true
					break
				}
			}

			if !valid {
				errors = append(errors, fmt.Sprintf("inner flag %s must start with one of its outer flag's names followed by a dot", innerFlagName))
			}
		}
	}

	if len(errors) > 0 {
		return fmt.Errorf("%s", strings.Join(errors, "; "))
	}
	return nil
}
