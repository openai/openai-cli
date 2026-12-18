package app

import (
	"context"
	"errors"
	"testing"

	requestconfig "github.com/openai/openai-cli/internal/request"
	"github.com/openai/openai-cli/internal/requestflag"
	"github.com/stretchr/testify/require"
	"github.com/urfave/cli/v3"
)

func TestConfigureCommandComposesBeforeAndRunsOnce(t *testing.T) {
	type contextKey struct{}
	beforeCalls, actionCalls := 0, 0
	root := &cli.Command{
		Name: "openai-test",
		Before: func(ctx context.Context, command *cli.Command) (context.Context, error) {
			beforeCalls++
			command.Root().Metadata[requestconfig.MTLSHTTPClientMetadata] = "stale"
			return context.WithValue(ctx, contextKey{}, "preserved"), nil
		},
		Commands: []*cli.Command{{
			Name: "child",
			Action: func(ctx context.Context, command *cli.Command) error {
				actionCalls++
				require.Equal(t, "preserved", ctx.Value(contextKey{}))
				require.NotContains(t, command.Root().Metadata, requestconfig.MTLSHTTPClientMetadata)
				return nil
			},
		}},
	}
	ConfigureCommand(root)
	ConfigureCommand(root)
	for _, name := range []string{requestconfig.MTLSClientCertFileFlag, requestconfig.MTLSClientKeyFileFlag} {
		count := 0
		for _, flag := range root.Flags {
			if flag.Names()[0] == name {
				count++
			}
		}
		require.Equal(t, 1, count, name)
	}
	require.NoError(t, root.Run(t.Context(), []string{root.Name, "child"}))
	require.Equal(t, 1, beforeCalls)
	require.Equal(t, 1, actionCalls)
}

func TestConfigureCommandPreservesBeforeError(t *testing.T) {
	expected := errors.New("existing hook failed")
	root := &cli.Command{
		Name:   "openai-test",
		Before: func(ctx context.Context, _ *cli.Command) (context.Context, error) { return ctx, expected },
		Action: func(context.Context, *cli.Command) error { t.Fatal("action must not run"); return nil },
	}
	ConfigureCommand(root)
	require.ErrorIs(t, root.Run(t.Context(), []string{root.Name}), expected)
}

func TestConfigureCommandPreservesMTLSValidation(t *testing.T) {
	root := &cli.Command{
		Name:   "openai-test",
		Action: func(context.Context, *cli.Command) error { t.Fatal("invalid mTLS must stop the action"); return nil },
	}
	ConfigureCommand(root)
	require.EqualError(t, root.Run(t.Context(), []string{root.Name, "--mtls-client-cert-file", "synthetic.pem"}), "mTLS client certificate and key files must be configured together")
}

// Commands are cloned for nested invocation, but their request flags and
// list controls must stay shared with the original colon routes.
func TestConfigureCommandSharesFlagsAcrossRoutes(t *testing.T) {
	action := func(context.Context, *cli.Command) error { return nil }
	root := &cli.Command{Commands: []*cli.Command{
		{Name: "responses:input-tokens", Category: "API RESOURCE", Commands: []*cli.Command{{
			Name: "count", Action: action,
			Flags: []cli.Flag{&requestflag.Flag[any]{Name: "input", BodyPath: "input"}},
		}}},
		{Name: "future:items", Category: "API RESOURCE", Commands: []*cli.Command{{
			Name: "list", Action: action,
		}}},
	}}
	ConfigureCommand(root)
	ConfigureCommand(root)
	for _, tc := range []struct {
		group, resource, method string
		flags                   []string
	}{
		{"responses", "input-tokens", "count", []string{"input", "request-file", "dry-run", "input-structured"}},
		{"future", "items", "list", []string{"browse", "pager"}},
	} {
		t.Run(tc.method, func(t *testing.T) {
			canonical := root.Command(tc.group + ":" + tc.resource).Command(tc.method)
			nested := root.Command(tc.group).Command(tc.resource).Command(tc.method)
			require.NotSame(t, canonical, nested)
			require.Len(t, nested.Flags, len(canonical.Flags))
			var names []string
			for i, flag := range canonical.Flags {
				require.Same(t, flag, nested.Flags[i])
				names = append(names, flag.Names()[0])
			}
			require.Equal(t, tc.flags, names)
			require.NotNil(t, nested.OnUsageError)
			require.NotNil(t, canonical.OnUsageError)
		})
	}
}

func TestFinalizeCommandTreeDecoratesLateListsOnce(t *testing.T) {
	action := func(context.Context, *cli.Command) error { return nil }
	early := &cli.Command{Name: "list", Action: action}
	late := &cli.Command{Name: "list-items", Action: action}
	root := &cli.Command{Commands: []*cli.Command{early}}
	configureRegisteredLists(root)
	root.Commands = append(root.Commands, late)
	finalizeCommandTree(root)
	for _, cmd := range []*cli.Command{early, late} {
		var names []string
		for _, flag := range cmd.Flags {
			names = append(names, flag.Names()[0])
		}
		require.Equal(t, []string{"browse", "pager"}, names)
		require.NotNil(t, cmd.OnUsageError)
	}
}
