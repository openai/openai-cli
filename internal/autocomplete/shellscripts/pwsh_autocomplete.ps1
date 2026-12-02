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
  foreach ($element in $commandAst.CommandElements) {
    if ($element.Extent.EndOffset -ge $cursorPosition) {
      break
    }
    if ($element -is [System.Management.Automation.Language.StringConstantExpressionAst]) {
      $completionArgs += $element.Value
    } else {
      $completionArgs += $element.Extent.Text
    }
  }
  # Legacy native argument passing drops empty strings, including a new value after a space.
  if ($wordContent.Length -eq 0 -and ($PSVersionTable.PSVersion -lt [version]'7.3' -or $PSNativeCommandArgumentPassing -eq 'Legacy')) {
    $completionArgs += '""'
  } else {
    $completionArgs += $wordContent
  }

  $previousStyle = $env:COMPLETION_STYLE
  $previousFileValues = $env:OPENAI_CLI_COMPLETION_FILE_VALUES
  $previousStdinPath = $env:OPENAI_CLI_COMPLETION_STDIN_PATH
  $previousPreserveWords = $env:OPENAI_CLI_COMPLETION_PRESERVE_WORDS
  $previousDescriptions = $env:OPENAI_CLI_COMPLETION_DESCRIPTIONS
  try {
    $env:COMPLETION_STYLE = 'pwsh'
    $env:OPENAI_CLI_COMPLETION_FILE_VALUES = '1'
    $env:OPENAI_CLI_COMPLETION_STDIN_PATH = '1'
    $env:OPENAI_CLI_COMPLETION_PRESERVE_WORDS = '1'
    $env:OPENAI_CLI_COMPLETION_DESCRIPTIONS = '1'
    $output = __APPNAME__ __complete @completionArgs 2>$null
    $exitCode = $LASTEXITCODE
  } finally {
    $env:COMPLETION_STYLE = $previousStyle
    $env:OPENAI_CLI_COMPLETION_FILE_VALUES = $previousFileValues
    $env:OPENAI_CLI_COMPLETION_STDIN_PATH = $previousStdinPath
    $env:OPENAI_CLI_COMPLETION_PRESERVE_WORDS = $previousPreserveWords
    $env:OPENAI_CLI_COMPLETION_DESCRIPTIONS = $previousDescriptions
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
