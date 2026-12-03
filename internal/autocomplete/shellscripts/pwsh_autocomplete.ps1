Register-ArgumentCompleter -Native -CommandName __APPNAME__ -ScriptBlock {
  param($wordToComplete, $commandAst, $cursorPosition)

  # PowerShell includes quotes in $wordToComplete. Match the logical contents;
  # filesystem candidates are quoted as complete literal arguments below.
  $wordContent = $wordToComplete
  if ($wordToComplete -match '^([''"])(.*)(\1)$') {
    # Fully quoted: "content" or 'content'
    $wordContent = $Matches[2]
  } elseif ($wordToComplete -match '^([''"])(.*)$') {
    # Opening quote only: "content or 'content
    $wordContent = $Matches[2]
  }


  # The backend completes its final argument. Exclude the current AST element
  # and later arguments, then append PowerShell's normalized current word once.
  $completionArgs = @()
  $jsonRight = ''
  $currentElement = $null
  foreach ($element in $commandAst.CommandElements) {
    if ($element.Extent.EndOffset -ge $cursorPosition) {
      if ($element.Extent.StartOffset -le $cursorPosition) { $currentElement = $element }
      break
    }
    if ($element -is [System.Management.Automation.Language.StringConstantExpressionAst]) {
      $completionArgs += $element.Value
    } else {
      $completionArgs += $element.Extent.Text
    }
  }
  if ($currentElement -and $wordContent -match '[[{].*@') {
    $offset = $cursorPosition - $currentElement.Extent.StartOffset
    $raw = $currentElement.Extent.Text
    if ($offset -lt $raw.Length -and $raw[$offset] -eq '"') {
      # Parse only the left part as a shell argument, without evaluating it.
      $tokens = $null
      $errors = $null
      $leftAst = [System.Management.Automation.Language.Parser]::ParseInput(
        'openai ' + $raw.Substring(0, $offset), [ref]$tokens, [ref]$errors)
      $left = $leftAst.EndBlock.Statements[0].PipelineElements[0].CommandElements[-1].Value
      if ($left -and $wordContent.StartsWith($left, [System.StringComparison]::Ordinal)) {
        $jsonRight = $wordContent.Substring($left.Length)
        $wordContent = $left
      }
    }
  }
  # Legacy native argument passing drops empty strings, including a new value after a space.
  if ($wordContent.Length -eq 0 -and ($PSVersionTable.PSVersion -lt [version]'7.3' -or $PSNativeCommandArgumentPassing -eq 'Legacy')) {
    $completionArgs += '""'
  } else {
    $completionArgs += $wordContent
  }

  $previousJsonCwd = $env:OPENAI_CLI_COMPLETION_JSON_CWD
  $previousStyle = $env:COMPLETION_STYLE
  $previousFileValues = $env:OPENAI_CLI_COMPLETION_FILE_VALUES
  $previousStdinPath = $env:OPENAI_CLI_COMPLETION_STDIN_PATH
  $previousPreserveWords = $env:OPENAI_CLI_COMPLETION_PRESERVE_WORDS
  $previousDescriptions = $env:OPENAI_CLI_COMPLETION_DESCRIPTIONS
  try {
    $env:OPENAI_CLI_COMPLETION_JSON_CWD = $ExecutionContext.SessionState.Path.CurrentFileSystemLocation.ProviderPath
    $env:COMPLETION_STYLE = 'pwsh'
    $env:OPENAI_CLI_COMPLETION_FILE_VALUES = '1'
    $env:OPENAI_CLI_COMPLETION_STDIN_PATH = '1'
    $env:OPENAI_CLI_COMPLETION_PRESERVE_WORDS = '1'
    $env:OPENAI_CLI_COMPLETION_DESCRIPTIONS = '1'
    $output = __APPNAME__ __complete @completionArgs 2>$null
    $exitCode = $LASTEXITCODE
  } finally {
    $env:OPENAI_CLI_COMPLETION_JSON_CWD = $previousJsonCwd
    $env:COMPLETION_STYLE = $previousStyle
    $env:OPENAI_CLI_COMPLETION_FILE_VALUES = $previousFileValues
    $env:OPENAI_CLI_COMPLETION_STDIN_PATH = $previousStdinPath
    $env:OPENAI_CLI_COMPLETION_PRESERVE_WORDS = $previousPreserveWords
    $env:OPENAI_CLI_COMPLETION_DESCRIPTIONS = $previousDescriptions
  }

  if ($exitCode -eq 13) {
    if (!$output) {
      # An empty native result falls through to wildcard completion.
      $keep = if ($currentElement) { $currentElement.Extent.Text } else { $wordToComplete }
      [System.Management.Automation.CompletionResult]::new($keep, $keep, 'ParameterValue', $keep)
      return
    }
    foreach ($record in $output) {
      if ($record.StartsWith('=')) {
        $value = $wordContent + $record.Substring(1) + $jsonRight
      } elseif ($record.StartsWith('~')) {
        # Use the real filename spelling, including on case-sensitive volumes.
        $value = (ConvertFrom-Json -InputObject $record.Substring(1)) + $jsonRight
      } else {
        continue
      }
      $literal = [System.Management.Automation.Language.CodeGeneration]::EscapeSingleQuotedStringContent($value)
      # Keep the operand open so the user can finish this JSON value.
      $completed = if ($jsonRight) { "'$literal'" } else { "'$literal" }
      [System.Management.Automation.CompletionResult]::new($completed, $value, 'ParameterValue', $value)
    }
    return
  }

  # Check for custom file completion patterns
  # Patterns can appear anywhere in the word (e.g., inside quotes: 'my file is @file://path')
  $prefix = ""
  $filePart = $wordContent
  $forceFileCompletion = $false


  if ($exitCode -ne 10 -and $exitCode -ne 12 -and $wordContent -match '^(.*)@(file://|data://)?(.*)$') {
    $prefix = $Matches[1] + '@' + $Matches[2]
    $filePart = $Matches[3]
    $forceFileCompletion = $true
  }

  # References and literal file flags share path enumeration and argument quoting.
  $completionBehavior = if ($forceFileCompletion) { 10 } else { $exitCode }
  switch ($completionBehavior) {
    { $_ -in 10,12 } {
      # A nonempty backend result identifies an assigned file flag.
      $assignment = if ($forceFileCompletion) { $prefix } else { [string]($output | Select-Object -First 1) }
      $fileValue = if ($forceFileCompletion) { $filePart } else { $wordContent }
      if (!$forceFileCompletion -and $assignment.Length -gt 0) {
        $fileValue = $wordContent.Substring($assignment.Length)
      }
      if ($exitCode -eq 12) {
        [System.Management.Automation.CompletionResult]::new(
          "$assignment-", '-', 'ParameterValue', 'Read the request from the command before |'
        )
      }
      # Enumerate the literal parent. Provider wildcard completion can add
      # backticks that native FileInput would treat as filename characters.
      $fileValue = $fileValue.Replace('\', [System.IO.Path]::DirectorySeparatorChar).Replace('/', [System.IO.Path]::DirectorySeparatorChar)
      $separator = $fileValue.LastIndexOf([System.IO.Path]::DirectorySeparatorChar)
      $directory = '.'
      $pathPrefix = '.' + [System.IO.Path]::DirectorySeparatorChar
      $leaf = $fileValue
      if ($separator -ge 0) {
        $directory = $fileValue.Substring(0, $separator + 1)
        $pathPrefix = $directory
        $leaf = $fileValue.Substring($separator + 1)
      } elseif (($drive = [System.IO.Path]::GetPathRoot($fileValue)).Length -gt 0) {
        # C:relative uses the drive's current directory, not C:\.
        $directory = $drive
        $pathPrefix = $drive
        $leaf = $fileValue.Substring($drive.Length)
      }
      $fileMatches = @(Get-ChildItem -LiteralPath $directory -Force -ErrorAction SilentlyContinue | ForEach-Object {
        if ($_ -is [System.IO.FileSystemInfo] -and $_.Name.StartsWith($leaf, [System.StringComparison]::OrdinalIgnoreCase)) {
          $path = $pathPrefix + $_.Name
          if ($directory.StartsWith('~')) {
            $path = $_.FullName
          }
          $type = 'ProviderItem'
          if ($_.PSIsContainer) {
            $path += [System.IO.Path]::DirectorySeparatorChar
            $type = 'ProviderContainer'
          }
          $literal = [System.Management.Automation.Language.CodeGeneration]::EscapeSingleQuotedStringContent($assignment + $path)
          $label = if ($exitCode -eq 12 -and $_.Name -eq '-') { $path } else { $_.Name }
          [System.Management.Automation.CompletionResult]::new("'$literal'", $label, $type, $_.FullName)
        }
      })
      if ($fileMatches.Count -gt 0) {
        $fileMatches
      } elseif ($exitCode -ne 12) {
        # Prevent PowerShell's wildcard fallback for unmatched literal paths.
        [System.Management.Automation.CompletionResult]::new(' ', ' ', 'ParameterValue', ' ')
      }
    }
    11 {
      # No reasonable suggestions
      [System.Management.Automation.CompletionResult]::new(' ', ' ', 'ParameterValue', ' ')
    }
    0 {
      foreach ($record in $output) {
        $candidate, $description = $record -split "`t", 2
        if (!$description) { $description = $candidate }
        [System.Management.Automation.CompletionResult]::new($candidate, $candidate, 'ParameterValue', $description)
      }
    }
    default {
      # Keep the current word when the backend returns a diagnostic.
      $current = if ($wordToComplete) { $wordToComplete } else { ' ' }
      [System.Management.Automation.CompletionResult]::new($current, $current, 'ParameterValue', $current)
    }
  }
}
