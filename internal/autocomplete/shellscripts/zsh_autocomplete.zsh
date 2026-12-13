#compdef __APPNAME__

____APPNAME___zsh_autocomplete() {

  local -a opts
  local temp
  local exit_code
  local cur="${words[CURRENT]}" static_values=1

  # Ambiguous empty matches move the cursor inside an existing closing quote.
  # Decline only static values in these forms; command/file behavior stays intact.
  if [[ "$cur" == "''" || "$cur" == '""' || "$cur" == \'-*=\' || "$cur" == \"-*=\" ]]; then
    static_values=0
  fi

  # The backend completes the last argument, so stop at the cursor's word.
  local -a args=("${words[@]:1:$((CURRENT - 1))}")
  local logical="$PREFIX" json_right=""
  [[ -n "$QIPREFIX" ]] || logical="${(Q)PREFIX}"
  if [[ "$logical" == *'@'* && ( "$logical" == *'{'* || "$logical" == *'['* ) && ${#args} -gt 0 ]]; then
    # Without COMPLETE_IN_WORD, Zsh supplies the entire word as PREFIX.
    # LBUFFER and RBUFFER still describe the cursor inside a quoted JSON value.
    if [[ "$RBUFFER" == '"'* ]]; then
      local anchor="${logical%%@*}@" left
      left="$anchor${LBUFFER##*"$anchor"}"
      if [[ "$LBUFFER" == *"$anchor"* && "$logical" == "$left"* && "$RBUFFER" == "${logical#"$left"}"* ]]; then
        json_right="${logical#"$left"}"
        logical="$left"
      fi
    fi
    args[-1]="$logical"
  fi
  temp=$(OPENAI_CLI_COMPLETION_JSON_CWD="$PWD" OPENAI_CLI_COMPLETION_SCHEMA_VALUES=1 COMPLETION_STYLE=zsh OPENAI_CLI_COMPLETION_DESCRIPTIONS=1 OPENAI_CLI_COMPLETION_FILE_VALUES=1 OPENAI_CLI_COMPLETION_STDIN_PATH=1 OPENAI_CLI_COMPLETION_PRESERVE_WORDS=1 OPENAI_CLI_COMPLETION_STATIC_VALUES="$static_values" "${words[1]}" __complete "${args[@]}")
  exit_code=$?

  if (( exit_code == 13 )); then
    [[ -n "$temp" ]] || return 1
    local record suffix raw="${cur#"$QIPREFIX"}" right="$json_right"
    raw="${raw%"$QISUFFIX"}"
    if [[ -n "$right" && "$raw" != *"$right" ]]; then
      # Assigned shell quotes remain in words[CURRENT].
      if [[ "$raw" == *"$right'" ]]; then right+="'"; else return 1; fi
    fi
    # Zsh reports the opening quote of a word even when it closes before the
    # filename. Ask the lexer which delimiter ends the word at insertion.
    # The inert JSON escape loses its backslash unquoted, survives ordinary
    # quotes, and becomes x in $'...'. Only accept an exact prefix round trip.
    # (z) splits shell text and (Q) removes quotes without evaluation.
    local head="${raw%"$right"}" close probe decoded quoting=''
    local -a parsed
    for close in '' "'" '"'; do
      probe="$QIPREFIX$head"'\u0078'"$close x"
      parsed=("${(@z)probe}")
      (( ${#parsed} == 2 )) && [[ "$parsed[2]" == x ]] || continue
      decoded="${(Q)parsed[1]}"
      case "$decoded" in
        "${logical}u0078") [[ -z "$close" ]] && quoting=unquoted ;;
        "${logical}"'\u0078') [[ -n "$close" ]] && quoting=quoted ;;
        "${logical}x") [[ "$close" == "'" ]] && quoting=dollar_quoted ;;
      esac
      [[ -n "$quoting" ]] && break
    done
    [[ -n "$quoting" ]] || return 1
    for record in "${(@f)temp}"; do
      [[ "$record" == '='* ]] || continue
      suffix="${record#=}"
      if [[ "$quoting" == unquoted && -n "$suffix" ]]; then
        suffix="${(q)suffix}"
      elif [[ "$quoting" == dollar_quoted ]]; then
        suffix="${suffix//\\/\\\\}"
      fi
      opts+=("$head$suffix$right")
    done
    compadd -Q -U -S '' -- "${opts[@]}"
    return
  fi

  if (( exit_code == 14 )); then
    # Values already match the typed argument. Zsh quotes each replacement.
    opts=("${(@f)temp}")
    compstate[to_end]=always
    compadd -U -- "${opts[@]}"
    return
  fi

  # Check for custom file completion patterns
  # Patterns can appear anywhere in the word (e.g., inside quotes: 'my file is @file://path')
  if [[ "$exit_code" -ne 10 && "$exit_code" -ne 12 && "$exit_code" -ne 15 && "$cur" = *'@'* ]]; then
    local after_last_at="${cur##*@}"

    case "$after_last_at" in
      file://*) compset -P '*@file://' ;;
      data://*) compset -P '*@data://' ;;
      *) compset -P '*@' ;;
    esac
    _files
    return
  fi

  case $exit_code in
    10|12|15)
      # The backend returns a prefix only for an assigned file flag.
      if [[ -n "$temp" ]]; then
        compset -P "${(b)temp}"
      fi
      if (( exit_code == 12 || exit_code == 15 )); then
        opts=('-:Read the request from the command before |')
        (( exit_code == 15 )) && opts=('-:Write to standard output')
        local ret=1
        _describe 'input' opts && ret=0
        _files -F '(-)' && ret=0
        return ret
      fi
      _files
      ;;
    11)
      # No completion behavior - return nothing
      return 1
      ;;
    0)
      # Default behavior - show command completions
      opts=("${(@f)temp}")
      # A normal suffix lands inside an existing closing quote. Keep the
      # completed argument exact; ordinary unquoted spacing stays unchanged.
      if [[ "$cur" == \'*\' || "$cur" == \"*\" ]]; then
        _describe 'values' opts -S ''
      else
        _describe 'values' opts
      fi
      ;;
  esac
}

# When installed in fpath (e.g., via Homebrew's zsh_completion stanza), this file
# is autoloaded as the function ___APPNAME__ and its body becomes that function's
# body. Detect that case via funcstack and dispatch to the completion function.
# When sourced (e.g., `source <(__APPNAME__ @completion zsh)`), register the
# function with compdef instead.
if [[ "${funcstack[1]}" = "___APPNAME__" ]]; then
  ____APPNAME___zsh_autocomplete "$@"
else
  compdef ____APPNAME___zsh_autocomplete __APPNAME__
fi
