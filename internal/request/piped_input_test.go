package request

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/openai/openai-cli/internal/requestflag"
	"github.com/stretchr/testify/require"
	"github.com/urfave/cli/v3"
)

func TestReadPipedInputPreservesRoutingAndProvenance(t *testing.T) {
	t.Parallel()

	for _, untrusted := range []bool{false, true} {
		for _, acceptBody := range []bool{false, true} {
			for _, input := range []string{
				`{"input":"@piped-override","cursor":"@piped-query","beta_alias":"@piped-header","id_alias":"synthetic-id","upload_alias":"synthetic-private.txt","metadata":{"value":"@piped-nested"}}`,
				"input: '@piped-override'\ncursor: '@piped-query'\nbeta_alias: '@piped-header'\nid_alias: synthetic-id\nupload_alias: synthetic-private.txt\nmetadata:\n  value: '@piped-nested'\n",
			} {
				t.Run(fmt.Sprintf("untrusted=%t/body=%t/JSON=%t", untrusted, acceptBody, strings.HasPrefix(input, "{")), func(t *testing.T) {
					explicit := &requestflag.Flag[string]{Name: "input", BodyPath: "input"}
					query := &requestflag.Flag[string]{Name: "after", QueryPath: "after", DataAliases: []string{"cursor"}}
					header := &requestflag.Flag[string]{Name: "beta", HeaderPath: "X-Test", DataAliases: []string{"beta_alias"}}
					path := &requestflag.Flag[string]{Name: "id", PathParam: "resource_id", DataAliases: []string{"id_alias"}}
					file := &requestflag.Flag[string]{Name: "upload", BodyPath: "file", DataAliases: []string{"upload_alias"}, FileInput: true}
					for _, flag := range []*requestflag.Flag[string]{explicit, query, header, path, file} {
						require.NoError(t, flag.PreParse())
					}
					require.NoError(t, explicit.Set("input", "@explicit-reference"))
					command := &cli.Command{Flags: []cli.Flag{explicit, query, header, path, file}}
					contents := requestflag.ExtractRequestContents(command)
					security := &StdinSecurity{enabled: untrusted}

					consumed, err := ReadPipedInput(t.Context(), command, strings.NewReader(input), &contents, security, acceptBody)

					require.NoError(t, err)
					require.True(t, consumed)
					literal := func(value string) any {
						if untrusted {
							return UntrustedStdinValue(value)
						}
						return value
					}
					require.Equal(t, literal("@piped-query"), contents.Queries["after"])
					require.Equal(t, literal("@piped-header"), contents.Headers["X-Test"])
					require.Equal(t, "synthetic-id", path.Get())
					body := contents.Body.(map[string]any)
					require.Equal(t, "@explicit-reference", body["input"])
					if !acceptBody {
						require.Len(t, body, 1)
						return
					}
					require.Len(t, body, 3)
					require.Equal(t, literal("@piped-nested"), body["metadata"].(map[string]any)["value"])
					require.Equal(t, literal("synthetic-private.txt"), body["file"])
					err = WrapFileInputValues(command, &contents, security)
					if untrusted {
						require.ErrorContains(t, err, "provide --upload explicitly")
					} else {
						require.NoError(t, err)
						require.Equal(t, FilePathValue("synthetic-private.txt"), body["file"])
					}
				})
			}
		}
	}
}

func TestReadPipedInputPreservesBodyShapesAndErrors(t *testing.T) {
	t.Parallel()

	for _, test := range []struct {
		name, input, explicit string
		acceptBody            bool
		want                  any
		wantConsumed          bool
		wantError             string
	}{
		{"empty", "", "", true, map[string]any{}, false, ""},
		{"empty with explicit body", "", "synthetic-explicit", true, map[string]any{"input": "synthetic-explicit"}, false, ""},
		{"whitespace", " \n", "", true, nil, true, ""},
		{"comment", "# synthetic\n", "", true, nil, true, ""},
		{"empty YAML document", "---\n", "", true, nil, true, ""},
		{"YAML array", "- synthetic\n", "", true, []any{"synthetic"}, true, ""},
		{"literal separator", "|\n  ---\n", "", true, "---\n", true, ""},
		{"YAML directive scalar", "%YAML 1.2\n---\ntrue\n", "", true, true, true, ""},
		{"YAML directive empty", "%YAML 1.2\n---\n", "", true, nil, true, ""},
		{"BOM scalar", "\ufefftrue", "", true, true, true, ""},
		{"array", `["synthetic"]`, "", true, []any{"synthetic"}, true, ""},
		{"scalar", "true", "", true, true, true, ""},
		{"null", "null", "", true, nil, true, ""},
		{"bodyless array", `["synthetic"]`, "", false, map[string]any{}, true, ""},
		{"scalar conflict", `["synthetic"]`, "synthetic-explicit", true, nil, true, "cannot merge flags with a non-object request body"},
		{"malformed", "{", "", true, nil, true, "invalid piped data: expected one YAML or JSON document"},
	} {
		t.Run(test.name, func(t *testing.T) {
			flag := &requestflag.Flag[string]{Name: "input", BodyPath: "input"}
			require.NoError(t, flag.PreParse())
			if test.explicit != "" {
				require.NoError(t, flag.Set("input", test.explicit))
			}
			command := &cli.Command{Flags: []cli.Flag{flag}}
			contents := requestflag.ExtractRequestContents(command)

			consumed, err := ReadPipedInput(t.Context(), command, strings.NewReader(test.input), &contents, &StdinSecurity{}, test.acceptBody)

			require.Equal(t, test.wantConsumed, consumed)
			if test.wantError != "" {
				require.EqualError(t, err, test.wantError)
				return
			}
			require.NoError(t, err)
			require.Equal(t, test.want, contents.Body)
		})
	}
}

type pipedInputBorrowedReader struct {
	io.Reader
	closed bool
}

func (r *pipedInputBorrowedReader) Close() error {
	r.closed = true
	return nil
}

func TestReadPipedInputPreservesBorrowedReaderAndReadCause(t *testing.T) {
	t.Parallel()

	cause := errors.Join(context.Canceled, io.ErrUnexpectedEOF)
	for _, fail := range []bool{false, true} {
		t.Run(fmt.Sprintf("read_failure=%t", fail), func(t *testing.T) {
			var source io.Reader = strings.NewReader(`{"input":"synthetic"}`)
			if fail {
				source = iotest.ErrReader(cause)
			}
			reader := &pipedInputBorrowedReader{Reader: source}
			command := &cli.Command{}
			contents := requestflag.RequestContents{Body: map[string]any{"existing": "synthetic"}}

			consumed, err := ReadPipedInput(t.Context(), command, reader, &contents, &StdinSecurity{}, true)

			require.False(t, reader.closed)
			if fail {
				require.False(t, consumed)
				require.ErrorIs(t, err, context.Canceled)
				require.ErrorIs(t, err, io.ErrUnexpectedEOF)
				require.Equal(t, map[string]any{"existing": "synthetic"}, contents.Body)
			} else {
				require.NoError(t, err)
				require.True(t, consumed)
				require.Equal(t, map[string]any{"input": "synthetic"}, contents.Body)
			}
		})
	}
}

func TestReadPipedInputPreservesAliasedObjectSiblings(t *testing.T) {
	for _, input := range []string{
		`{"parent_alias":{"field_alias":{"old":true},"future_field":123}}`,
		"parent_alias:\n  field_alias:\n    old: true\n  future_field: 123\n",
	} {
		for _, override := range []string{"", `{"new":true}`, `null`, `[]`} {
			t.Run(input+"/"+override, func(t *testing.T) {
				outer := &requestflag.Flag[map[string]any]{Name: "parent", BodyPath: "parent", DataAliases: []string{"parent_alias"}}
				inner := &requestflag.InnerFlag[any]{Name: "parent.field", InnerField: "field", OuterFlag: outer, DataAliases: []string{"field_alias"}}
				require.NoError(t, outer.PreParse())
				if override != "" {
					require.NoError(t, inner.Set("parent.field", override))
				}
				command := &cli.Command{Flags: []cli.Flag{outer, inner}}
				contents := requestflag.ExtractRequestContents(command)
				consumed, err := ReadPipedInput(t.Context(), command, strings.NewReader(input), &contents, &StdinSecurity{}, true)
				require.NoError(t, err)
				require.True(t, consumed)
				wantField := override
				if wantField == "" {
					wantField = `{"old":true}`
				}
				encoded, err := json.Marshal(contents.Body)
				require.NoError(t, err)
				require.JSONEq(t, `{"parent":{"field":`+wantField+`,"future_field":123}}`, string(encoded))
			})
		}
	}
}

func TestReadPipedInputRejectsAdditionalDocuments(t *testing.T) {
	for _, acceptBody := range []bool{false, true} {
		for _, input := range []string{
			"input: synthetic-private-first\n---\ninput: synthetic-private-second\n",
			"input: synthetic-private-first\n---\n",
			"---\n---\ninput: synthetic-private-second\n",
			"true\n---\nfalse\n",
		} {
			contents := requestflag.RequestContents{Body: map[string]any{"existing": "synthetic"}}
			consumed, err := ReadPipedInput(t.Context(), &cli.Command{}, strings.NewReader(input), &contents, &StdinSecurity{}, acceptBody)
			require.True(t, consumed)
			require.ErrorContains(t, err, "piped data", "input=%q", input)
			require.NotContains(t, err.Error(), "synthetic-private")
			require.Equal(t, map[string]any{"existing": "synthetic"}, contents.Body)
		}
	}
}
