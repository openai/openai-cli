package app

import (
	"testing"

	"github.com/openai/openai-cli/internal/commands/auth"
	"github.com/openai/openai-cli/internal/commands/schema"
	"github.com/stretchr/testify/require"
	"github.com/urfave/cli/v3"
)

func TestSchemaSkipsFirstRunSetup(t *testing.T) {
	root := audioFirstRunTestRoot()
	root.Version = "1.0"
	schema.Register(root, schema.Options{})
	for _, args := range [][]string{
		{"openai", "schema", "generate"},
		{"openai", "--format", "json", "schema", "check"},
		{"openai", "--version=false", "schema", "check"},
		{"openai", "-v=false", "schema", "generate"},
		{"openai", "help", "schema", "check"},
	} {
		require.True(t, skipFirstRunSetup(root, args), "%q", args)
	}
	require.False(t, skipFirstRunSetup(root, []string{"openai", "--project", "schema", "models", "list"}))
	root.HideVersion = true
	require.False(t, skipFirstRunSetup(root, []string{"openai", "--version=false", "schema", "check"}))
	root.HideVersion = false
	root.Flags = append(root.Flags, &cli.StringFlag{Name: "version"})
	require.False(t, skipFirstRunSetup(root, []string{"openai", "-v=false", "schema", "check"}))
}

func TestDoctorSkipsFirstRunSetup(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	root := audioFirstRunTestRoot()
	auth.RegisterDoctor(root, GetDefaultRequestOptions)
	for _, tc := range []struct {
		args []string
		skip bool
	}{
		{[]string{"openai", "doctor"}, true},
		{[]string{"openai", "--format", "json", "doctor", "--network"}, true},
		{[]string{"openai", "--project", "synthetic", "doctor", "extra"}, true},
		{[]string{"openai", "doctor", "--unknown"}, true},
		{[]string{"openai", "doctor", "--help"}, true},
		{[]string{"openai", "doctor", "-h", "--network"}, true},
		{[]string{"openai", "--project", "synthetic", "help", "doctor"}, true},
		{[]string{"openai", "help", "--all", "doctor"}, true},
		{[]string{"openai", "--all", "--help", "doctor"}, true},
		{[]string{"openai", "--project", "doctor", "models", "list"}, false},
		{[]string{"openai", "--project=doctor", "help", "models", "list"}, false},
		{[]string{"openai", "--help", "--", "doctor"}, false},
	} {
		_, _, err := ConfigureHelp(root, tc.args)
		require.NoError(t, err)
		require.Equal(t, tc.skip, skipFirstRunSetup(root, tc.args), "%q", tc.args)
	}
}

func TestAuthStatusSkipsFirstRunSetupByDeclaredCommand(t *testing.T) {
	root := audioFirstRunTestRoot()
	root.Flags = append(root.Flags, &cli.StringFlag{Name: "api-key"}, &cli.StringFlag{Name: "base-url"}, &cli.BoolFlag{Name: "debug"})
	auth.Register(root)
	for _, tc := range []struct {
		args []string
		want bool
	}{
		{[]string{"openai", "auth", "status"}, true},
		{[]string{"openai", "--api-key", "synthetic", "auth", "status"}, true},
		{[]string{"openai", "--api-key=synthetic", "auth", "--format=json", "status"}, true},
		{[]string{"openai", "help", "auth", "status"}, true},
		{[]string{"openai", "--", "auth", "status"}, true},
		{[]string{"openai", "auth", "--help"}, true},
		{[]string{"openai", "auth", "status", "--unknown"}, true},
		{[]string{"openai", "--debug=false", "auth", "status"}, true},
		{[]string{"openai", "--debug=bad", "auth", "status"}, true},
		{[]string{"openai", "--api-key", "auth", "models", "list"}, false},
		{[]string{"openai", "--header", "X-Test: auth", "models", "list"}, false},
		{[]string{"openai", "--base-url=auth", "models", "list"}, false},
		{[]string{"openai", "models", "list", "auth"}, false},
		{[]string{"openai", "--unknown", "auth", "status"}, false},
		{[]string{"openai", "--api-key", "auth"}, false},
		{[]string{"openai"}, false},
	} {
		require.Equal(t, tc.want, skipFirstRunSetup(root, tc.args), "%q", tc.args)
	}
	require.False(t, skipFirstRunSetup(nil, []string{"openai", "auth", "status"}))
	require.False(t, skipFirstRunSetup(&cli.Command{}, []string{"openai", "auth", "status"}))
}

func TestAuthFirstRunSetupUsesSelectedHelpCommand(t *testing.T) {
	root := audioFirstRunTestRoot()
	auth.Register(root)
	for _, tc := range []struct {
		args []string
		skip bool
	}{
		{[]string{"openai", "--all", "--help", "auth", "status"}, true},
		{[]string{"openai", "--all", "--help", "auth"}, true},
		{[]string{"openai", "--all", "--help", "--", "auth", "status"}, false},
		{[]string{"openai", "--help", "--", "auth", "status"}, false},
	} {
		_, help, err := ConfigureHelp(root, tc.args)
		require.NoError(t, err)
		require.True(t, help)
		require.Equal(t, tc.skip, skipFirstRunSetup(root, tc.args), "%q", tc.args)
	}
}

func TestFirstRunSetupWithRequestSwitches(t *testing.T) {
	for _, tc := range []struct {
		args  []string
		allow bool
	}{
		{[]string{"openai", "--help"}, true},
		{[]string{"openai", "models", "retrieve", "--help"}, true},
		{[]string{"openai", "models", "retrieve", "--model", "--help"}, false},
		{[]string{"openai", "models", "retrieve", "--model=--help"}, true},
		{[]string{"openai", "--version"}, false},
		{[]string{"openai", "models", "retrieve", "--model", "-v"}, false},
		{[]string{"openai", "models", "retrieve", "--model", " --version=false "}, false},
		{[]string{"openai", "models", "retrieve", "--model=--version"}, true},
		{[]string{"openai", "models", "retrieve", "--model", "--dry-run"}, false},
		{[]string{"openai", "models", "retrieve", "--dry-run", "--help"}, false},
	} {
		root := &cli.Command{Name: "openai", Commands: []*cli.Command{{
			Name: "models", Commands: []*cli.Command{{
				Name: "retrieve", Flags: []cli.Flag{&cli.StringFlag{Name: "model"}},
			}},
		}}}
		_, help, err := ConfigureHelp(root, tc.args)
		require.NoError(t, err)
		require.Equal(t, tc.allow, allowFirstRunSetup(tc.args, help), "%q", tc.args)
	}
}
