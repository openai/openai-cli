package autocomplete

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/openai/openai-cli/internal/requestflag"
	"github.com/stretchr/testify/require"
	"github.com/urfave/cli/v3"
)

func TestMain(m *testing.M) {
	// Run the completion backend or parse the selected request flag when PowerShell invokes openai.
	if record := os.Getenv("OPENAI_CLI_SCHEMA_ARGV_RECORD"); record != "" && strings.TrimSuffix(filepath.Base(os.Args[0]), ".exe") == "openai" {
		arguments, err := json.Marshal(os.Args[1:])
		if err != nil {
			panic(err)
		}
		if err := os.WriteFile(record, arguments, 0600); err != nil {
			panic(err)
		}
		choice := &requestflag.Flag[any]{Name: "choice", BodyPath: "choice", Completion: requestflag.CompletionSpec{
			Domain: requestflag.CompletionClosed, Values: []string{`"true"`, "true", `["true"]`, "[true]"},
		}}
		root := &cli.Command{
			Name: "openai",
			Flags: []cli.Flag{
				&cli.StringFlag{Name: "label"},
				choice,
				&requestflag.Flag[any]{Name: "object", BodyPath: "object", Completion: requestflag.CompletionSpec{
					Domain: requestflag.CompletionClosed,
					Values: []string{`{"contact":"a@b.example"}`, `{"@tag":"yes"}`, `{"contact":"@@team"}`},
				}},
			},
			Commands:       []*cli.Command{{Name: "__complete", Hidden: true, SkipFlagParsing: true, Action: ExecuteShellCompletion}},
			ExitErrHandler: func(context.Context, *cli.Command, error) {},
			Action: func(context.Context, *cli.Command) error {
				return json.NewEncoder(os.Stdout).Encode(choice.Get())
			},
		}
		err = root.Run(context.Background(), os.Args)
		if status, ok := err.(cli.ExitCoder); ok {
			os.Exit(status.ExitCode())
		}
		if err != nil {
			panic(err)
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func TestPowerShellSchemaValueNativeArguments(t *testing.T) {
	if os.Getenv("OPENAI_CLI_SCHEMA_ARGV_HELPER") == "1" {
		separator := slices.Index(os.Args, "--")
		require.NotEqual(t, -1, separator)
		require.NoError(t, json.NewEncoder(os.Stdout).Encode(os.Args[separator+1:]))
		os.Exit(0)
	}
	pwsh, err := exec.LookPath("pwsh")
	if err != nil {
		t.Skip("PowerShell is not available")
	}
	binary, err := os.Executable()
	require.NoError(t, err)
	adapter, err := shellCompletions[CompletionStylePowershell](&cli.Command{}, "openai")
	require.NoError(t, err)
	// PowerShell can parse the correct string and still change it when launching a native binary.
	// Run the exact text selected by Tab and inspect the argument received by the Go process.
	script := `
$ErrorActionPreference = 'Stop'
function openai {
  $global:LASTEXITCODE = 14
  $script:candidate
}
` + adapter + `
$modes = if ($PSVersionTable.PSVersion -lt [version]'7.3') { 'Legacy' } else { 'Legacy', 'Standard', 'Windows' }
foreach ($mode in $modes) {
  if ($PSVersionTable.PSVersion -ge [version]'7.3') { $PSNativeCommandArgumentPassing = $mode }
  foreach ($case in @(
    @{prefix='n'; value='n\\"q'},
    @{prefix='q'; value='q"z"\'},
    @{prefix='a'; value="author's"},
    @{prefix='t'; value='two words'},
    @{prefix='t'; value='two "quoted" words'; declineLegacy=$true}
  )) {
    $script:candidate = $case.value
    $line = 'openai ' + $case.prefix
    $expansion = TabExpansion2 $line $line.Length
    $matches = @($expansion.CompletionMatches)
    if ($matches.Count -ne 1) { throw "$mode returned $($matches.Count) matches for $($case.value)" }
    $expected = $case.value
    if ($mode -eq 'Legacy' -and $case.declineLegacy) {
      $expected = $case.prefix
      if ($matches[0].CompletionText -cne $case.prefix) { throw "$mode changed an unsupported prefix" }
    } elseif ($matches[0].ListItemText -cne $case.value) {
      throw "$mode changed the display value"
    }
    $invocation = '& $env:OPENAI_CLI_SCHEMA_ARGV_BINARY ''-test.run=^TestPowerShellSchemaValueNativeArguments$'' -- ' + $matches[0].CompletionText
    $actual = @((& ([scriptblock]::Create($invocation))) | ConvertFrom-Json)
    if ($LASTEXITCODE -ne 0 -or $actual.Count -ne 1 -or $actual[0] -cne $expected) {
      throw "$mode submitted [$($actual -join ', ')] instead of [$expected]"
    }
  }
}

Remove-Item Function:openai
$name = if ($IsWindows) { 'openai.exe' } else { 'openai' }
Copy-Item -LiteralPath $env:OPENAI_CLI_SCHEMA_ARGV_BINARY -Destination (Join-Path $PWD $name)
$env:PATH = $PWD.Path + [IO.Path]::PathSeparator + $env:PATH
foreach ($mode in $modes) {
  if ($PSVersionTable.PSVersion -ge [version]'7.3') { $PSNativeCommandArgumentPassing = $mode }
  foreach ($case in @(
    @{word=("--choice '" + '"tr'); argv=@('--choice', '"tr'); choices=@('"true"'); wire='"true"'},
    @{word=('--choice ' + [char]96 + '"tr'); argv=@('--choice', '"tr'); choices=@('"true"'); wire='"true"'},
    @{word=("'--choice=" + '"tr'); argv=@('--choice="tr'); choices=@('--choice="true"'); wire='"true"'},
    @{word='--choice tr'; argv=@('--choice', 'tr'); choices=@('"true"', 'true'); wire='true'},
    @{word='--choice="tr'; argv=@('--choice=tr'); choices=@('--choice="true"', '--choice=true'); wire='true'},
    @{word=("--choice '" + '["tr'); argv=@('--choice', '["tr'); choices=@('["true"]'); wire='["true"]'}
  )) {
    $line = 'openai ' + $case.word
    $expansion = TabExpansion2 $line $line.Length
    $matches = @($expansion.CompletionMatches)
    $expected = ConvertTo-Json -InputObject (@('__complete', 'openai') + $case.argv) -Compress
    $observed = Get-Content -Raw -LiteralPath $env:OPENAI_CLI_SCHEMA_ARGV_RECORD
    if ($observed -cne $expected) { throw "$mode $line sent $observed instead of $expected" }
    if (($matches.ListItemText -join '|') -cne ($case.choices -join '|')) {
      throw "$mode $line offered [$($matches.ListItemText -join ', ')]"
    }
    $selected = $line.Substring(0, $expansion.ReplacementIndex) + $matches[-1].CompletionText
    $wire = & ([scriptblock]::Create($selected))
    if ($LASTEXITCODE -ne 0 -or $wire -cne $case.wire) { throw "$mode $selected submitted [$wire]" }
  }
  foreach ($case in @(
    @{prefix='{"contact":"a@'; want='{"contact":"a@b.example"}'},
    @{prefix='{"@t'; want='{"@tag":"yes"}'},
    @{prefix='{"contact":"\\@@'; want='{"contact":"\\@@team"}'},
    @{prefix='{"nested":{"path":"@folder space/@notes'; want='{"nested":{"path":"@folder space/@notes.txt'}
  )) {
    foreach ($assigned in @($false, $true)) {
      $argsBefore = @('__complete', 'openai')
      $line = 'openai '
      if ($assigned -and $case.prefix -ceq '{"contact":"a@') {
        $line += '--label '''' --label ''two words'' --label ''""'' '
        $argsBefore += @('--label', '', '--label', 'two words', '--label', '""')
      }
      if ($assigned) {
        $value = '--object=' + $case.prefix
        $word = "'" + $value
        $want = '--object=' + $case.want
      } else {
        $argsBefore += '--object'
        $value = $case.prefix
        $word = "--object '" + $value
        $want = $case.want
      }
      $line += $word
      $matches = @((TabExpansion2 $line $line.Length).CompletionMatches)
      $expected = ConvertTo-Json -InputObject ($argsBefore + $value) -Compress
      $observed = Get-Content -Raw -LiteralPath $env:OPENAI_CLI_SCHEMA_ARGV_RECORD
      if ($observed -cne $expected) { throw "$mode $line sent $observed instead of $expected" }
      if ($matches.Count -ne 1 -or $matches[0].ListItemText -cne $want) {
        throw "$mode $line offered [$($matches.ListItemText -join ', ')] instead of [$want]"
      }
    }
  }
  # No schema candidate matches these values. Apply the reported replacement
  # to the full command so losing a flag, quotes or an escape fails the test.
  foreach ($word in @('future', '--choice=future', '--choice="future value"', "'unfinished", ('future' + [char]96 + '$value'))) {
    $line = if ($word.StartsWith('--')) { "openai $word" } else { "openai --choice $word" }
    $expansion = TabExpansion2 $line $line.Length
    $matches = @($expansion.CompletionMatches)
    if ($matches.Count -ne 1 -or $matches[0].ListItemText -cne ' ' -or $matches[0].ToolTip -cne ' ') {
      throw "$mode displayed a suggestion for $line"
    }
    $edited = $line.Substring(0, $expansion.ReplacementIndex) + $matches[0].CompletionText +
      $line.Substring($expansion.ReplacementIndex + $expansion.ReplacementLength)
    if ($edited -cne $line) { throw "$mode changed [$line] to [$edited]" }
  }
  # At the start of the next argument the replacement has zero width.
  $line = 'openai --label next'
  $expansion = TabExpansion2 $line $line.IndexOf('next')
  $matches = @($expansion.CompletionMatches)
  if ($expansion.ReplacementLength -eq 0 -and ($matches.Count -ne 1 -or $matches[0].CompletionText -cne ' ')) {
    throw "$mode duplicated the next argument"
  }
  $line = 'openai --object '
  $matches = @((TabExpansion2 $line $line.Length).CompletionMatches)
  $expected = ConvertTo-Json -InputObject @('__complete', 'openai', '--object', '') -Compress
  $observed = Get-Content -Raw -LiteralPath $env:OPENAI_CLI_SCHEMA_ARGV_RECORD
  if ($observed -cne $expected -or '{"@tag":"yes"}' -cnotin $matches.ListItemText) {
    throw "$mode lost the empty final argument or its completion candidates: $observed"
  }
}
`
	dir := t.TempDir()
	require.NoError(t, os.Mkdir(filepath.Join(dir, "folder space"), 0700))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "folder space", "@notes.txt"), nil, 0600))
	path := filepath.Join(dir, "schema-arguments.ps1")
	require.NoError(t, os.WriteFile(path, []byte(script), 0600))
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, pwsh, "-NoLogo", "-NoProfile", "-NonInteractive", "-File", path)
	cmd.Dir = dir
	// Keep PowerShell startup files and module caches in this fixture.
	cmd.Env = append(os.Environ(), "HOME="+dir, "USERPROFILE="+dir,
		"XDG_CONFIG_HOME="+filepath.Join(dir, "config"), "XDG_CACHE_HOME="+filepath.Join(dir, "cache"),
		"XDG_DATA_HOME="+filepath.Join(dir, "data"), "OPENAI_CLI_SCHEMA_ARGV_BINARY="+binary, "OPENAI_CLI_SCHEMA_ARGV_HELPER=1",
		"OPENAI_CLI_SCHEMA_ARGV_RECORD="+filepath.Join(dir, "backend-args.json"))
	out, err := cmd.CombinedOutput()
	require.NoError(t, err, string(out))
	require.Empty(t, string(out))
}
