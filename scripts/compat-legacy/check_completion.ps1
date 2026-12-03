param([Parameter(Mandatory=$true)][string]$Binary, [Parameter(Mandatory=$true)][string]$TempDirectory)
$ErrorActionPreference = 'Stop'
$env:PATH = (Split-Path -Parent $Binary) + [IO.Path]::PathSeparator + $env:PATH
if (@(Get-Command openai -CommandType Application)[0].Source -ne $Binary) { throw 'Unexpected completion executable' }
$adapter = Join-Path $TempDirectory 'completion.ps1'
& $Binary '@completion' 'pwsh' | Set-Content -Encoding utf8 $adapter
if ($LASTEXITCODE -ne 0) { throw 'Completion generation failed' }
. $adapter
$cases = [ordered]@{
    'openai --format j' = @('json', 'jsonl')
    'openai --format=y' = @('--format=yaml')
    'openai files upload --purpose u' = @('user_data')
    'openai files list --purpose batch_o' = @('batch_output')
    'openai files upload --purpose batch_o' = @(' ')
    'openai --format=zzz' = @(' ')
}
# The shipping adapter emits a single space to suppress filesystem fallback on an empty result.
foreach ($case in $cases.GetEnumerator()) {
    $line = $case.Key
    $expansion = TabExpansion2 $line $line.Length
    $words = @($expansion.CompletionMatches | ForEach-Object { $_.CompletionText } | Where-Object { $_ })
    if (($words -join '|') -cne ($case.Value -join '|')) { throw "Incorrect completion for $line" }
}
[ordered]@{ shell = 'PowerShell'; version = $PSVersionTable.PSVersion.ToString(); cases = $cases.Count } | ConvertTo-Json -Compress
