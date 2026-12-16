# Optional command insertion. Ctrl-X, then Tab searches displayed commands.
# Existing bindings remain untouched. Selection never executes a command.
# Double Tab is a separate opt-in and can delay ordinary Tab completion.
if [[ -o interactive && -o zle && -t 0 && -t 1 && -t 2 && ${TERM-} != dumb ]]; then
  # Re-sourcing keyboard-only integration disables a prior click transport.
  (( $+functions[____APPNAME___suggestions_click_disable] )) && ____APPNAME___suggestions_click_disable
  ____APPNAME___suggestions_owns_command() {
    [[ -n ${____APPNAME___suggestions_wrapper_body-} &&
      ${functions[__APPNAME__]-} == $____APPNAME___suggestions_wrapper_body &&
      -z ${aliases[__APPNAME__]-} ]]
  }

  ____APPNAME___suggestions_clear() {
    (( $+functions[____APPNAME___suggestions_click_clear] )) && ____APPNAME___suggestions_click_clear
    typeset -ga ____APPNAME___suggestions=()
    typeset -g ____APPNAME___suggestions_index=0 ____APPNAME___suggestions_last=''
  }

  # preexec receives the submitted line, before the shell executes any part of it.
  # Remember one boolean. Never retain or export the contents of the command line.
  ____APPNAME___remember_bare_input() {
    emulate -L zsh
    setopt extendedglob
    unset ____APPNAME___bare_input
    if [[ $1 == [[:blank:]]#'__APPNAME__'[[:blank:]]# ]]; then
      typeset -g ____APPNAME___bare_input=1
    fi
  }

  ____APPNAME___clear_help_reply_map() {
    emulate -L zsh
    add-zsh-hook -d precmd ____APPNAME___clear_help_reply_map
    add-zsh-hook -d preexec ____APPNAME___clear_help_reply_map
    if (( ${+____APPNAME___help_reply_length} )); then
      unset ____APPNAME___help_reply_length
      builtin bindkey -D ____APPNAME___help_prefix_map
      builtin zle -D ____APPNAME___resume_help_reply
    fi
    builtin bindkey -D ____APPNAME___help_reply_map 2>/dev/null
  }

  ____APPNAME___resume_help_reply() {
    emulate -L zsh
    local cursor=$'\e[1;1R' opener=$'\e[200~' first=${____APPNAME___help_reply_length-} length=${#KEYS}
    [[ $first == [1-5] && $length == [1-6] ]] && (( length >= first )) || return 0
    local sequence=$cursor
    if (( first <= 2 )) && [[ $KEYS == ${opener[1,length]} ]]; then
      sequence=$opener
    fi
    [[ $KEYS == ${sequence[1,length]} ]] || return 0
    # ZLE puts a mismatching key back on its queue. An empty queue after a
    # partial match means its key timer expired. Wait with paste mode enabled.
    if (( length < ${#cursor} && ! KEYS_QUEUED_COUNT )); then
      local -a ready
      if (( PENDING )) || { zmodload zsh/zselect && zselect -a ready -r 0 <"$TTY"; }; then
        builtin zle -U "${sequence[1,length]}"
        return 0
      fi
    fi
    builtin zle -K ____APPNAME___help_reply_map
    if [[ $KEYS == "$opener" ]]; then
      builtin zle -U "$opener"
    elif (( first < length && length < ${#cursor} )); then
      # Restore tentative bytes typed on either side of the handoff.
      builtin zle -U "${sequence[first+1,length]}"
    fi
  }

  # Resume the terminal frame in the original editor. Only fixed framing can
  # enter the key queue. Draft text always uses print -rz instead.
  ____APPNAME___restore_help_frame() {
    emulate -L zsh
    [[ ${WIDGET-} == zle-line-init && ${widgets[zle-line-init]-} == user:____APPNAME___restore_help_frame ]] || return 0
    local marker=${____APPNAME___pending_help_frame-} opener=$'\e[200~' closer=$'\e[201~' frame='' code=0
    unset ____APPNAME___pending_help_frame
    if (( ${+widgets[____APPNAME___prior_line_init]} )); then
      builtin zle -A ____APPNAME___prior_line_init zle-line-init
      builtin zle -D ____APPNAME___prior_line_init
      builtin zle zle-line-init -f nolast -N -- "$@" || code=$?
    else
      builtin zle -D zle-line-init
    fi
    local paste=${marker%%r*} cursor=$'\e[1;1R'
    local report=${marker#"$paste"}
    case $paste in
      '') [[ -n $report ]] || return $code ;;
      o[1-5]) frame=${opener[1,${marker[2]}]} ;;
      p0) frame=$opener ;;
      p[1-5]) frame=$opener${closer[1,${marker[2]}]} ;;
      *) return $code ;;
    esac
    local first=0
    case $report in
      '') ;;
      r) [[ $paste == o[12] ]] && first=${paste[2]} ;;
      r[1-5]) first=${report[2]}; frame=${cursor[1,first]}$frame ;;
      # Only ESC was the quit key. Replay the full fixed prefix, but keep
      # its printable suffix on mismatch, even if the pager already read it.
      r1[2-5]) first=1; frame=${cursor[1,${report[3]}]} ;;
      *) return $code ;;
    esac
    # The pager requests its cursor report at 1,1. Ignore only that exact
    # response. The temporary map inherits the user's bindings for this line.
    if [[ -n $report ]] && ! builtin bindkey -M ____APPNAME___help_reply_map "$cursor" >/dev/null 2>&1 &&
      builtin bindkey -N ____APPNAME___help_reply_map "$KEYMAP"; then
      builtin bindkey -M ____APPNAME___help_reply_map "$cursor" .redisplay
      builtin zle -K ____APPNAME___help_reply_map
      if (( first )) && ! builtin bindkey -M ____APPNAME___help_prefix_map "$cursor" >/dev/null 2>&1 &&
        builtin bindkey -N ____APPNAME___help_prefix_map .safe; then
        # ESC and ESC [ can also start a bracketed paste. ZLE distinguishes
        # the two fixed sequences and puts a nonmatching key back on its queue.
        typeset -g ____APPNAME___help_reply_length=$first
        builtin zle -N ____APPNAME___resume_help_reply
        local n sequence
        local -a sequences=("$cursor")
        (( first > 2 )) || sequences+=("$opener")
        for sequence in "${sequences[@]}"; do
          for (( n = first; n <= ${#sequence}; n++ )); do
            builtin bindkey -M ____APPNAME___help_prefix_map "${sequence[1,n]}" ____APPNAME___resume_help_reply
          done
        done
        builtin zle -K ____APPNAME___help_prefix_map
      fi
      add-zsh-hook preexec ____APPNAME___clear_help_reply_map
      add-zsh-hook precmd ____APPNAME___clear_help_reply_map
    fi
    [[ -z $frame ]] || builtin zle -U "$frame"
    return $code
  }

  ____APPNAME___arm_help_frame() {
    # Other precmd hooks may replace line-init. Capture the final owner.
    add-zsh-hook -d precmd ____APPNAME___arm_help_frame
    [[ -n ${____APPNAME___pending_help_frame-} ]] || return 0
    zmodload zsh/zleparameter || return 1
    [[ ${widgets[zle-line-init]-} != user:____APPNAME___restore_help_frame ]] || return 0
    (( ! ${+widgets[____APPNAME___prior_line_init]} )) || return 1
    if (( ${+widgets[zle-line-init]} )); then
      builtin zle -A zle-line-init ____APPNAME___prior_line_init || return 1
    fi
    if ! builtin zle -N zle-line-init ____APPNAME___restore_help_frame; then
      (( ! ${+widgets[____APPNAME___prior_line_init]} )) || builtin zle -D ____APPNAME___prior_line_init
      unset ____APPNAME___pending_help_frame
      return 1
    fi
  }

  ____APPNAME___run_with_help_draft() {
    emulate -L zsh
    unsetopt multios xtrace verbose
    local file code draft marker extra
    if [[ $OPENAI_CLI_BARE_INPUT == 1 && -o zle && -t 0 && -t 1 && -t 2 &&
      ! -e /dev/fd/5 && ! -e /dev/fd/6 ]] && ____APPNAME___suggestions_owns_command &&
      file=$(command mktemp "${TMPDIR:-/tmp}/__APPNAME__-help-draft.XXXXXXXX" 2>/dev/null); then
      {
        # The reader and writer need independent offsets. Unlink before the CLI can write.
        {
          if command rm -f -- "$file" 2>/dev/null; then
            file=''
            OPENAI_CLI_HELP_DRAFT_FD=6 command '__APPNAME__' 5<&-
            code=$?
            # A paste may contain newlines. Reject malformed UTF-8 and Unicode C0/C1 controls.
            # Locale-defined cntrl also includes format characters such as the emoji joiner.
            local LC_ALL=C.UTF-8
            if IFS= builtin read -r -d '' -u5 draft; then
              if IFS= builtin read -r -d '' -u5 marker; then
                [[ -n $marker ]] && ! LC_ALL=C IFS= builtin read -r -k 1 -u5 extra || return $code
              elif [[ -n $marker ]]; then
                return $code
              fi
              local paste=${marker%%r*}
              local report=${marker#"$paste"}
              [[ -z $report || $report == r || $report == r[1-5] ||
                ( -z $paste && $report == r1[2-5] ) ]] || return $code
              case $code in
                0)
                  [[ -z $paste ]] || return $code
                  [[ $draft != *[[:INVALID:][:INCOMPLETE:]]* &&
                    ${draft//$'\n'/} != *[$'\x01'-$'\x1f'$'\x7f'-$'\u009f']* ]] || return $code
                  [[ -z $draft ]] || builtin print -rz -- "$draft"
                  ;;
                130|143)
                  [[ -z $draft && -n $marker && ( -z $paste || $paste == o[1-5] || $paste == p[0-5] ) ]] || return $code
                  ;;
                *) return $code ;;
              esac
              if [[ -n $marker ]]; then
                add-zsh-hook precmd ____APPNAME___arm_help_frame && typeset -g ____APPNAME___pending_help_frame=$marker
              fi
            fi
            return $code
          fi
        } 7>&2 2>/dev/null 5<"$file" 6>"$file" 2>&7 7>&-
      } always {
        [[ -z $file ]] || command rm -f -- "$file" 2>/dev/null
      }
    fi
    command '__APPNAME__' "$@"
  }

  ____APPNAME___suggestions_collect() {
    emulate -L zsh
    local code data line
    ____APPNAME___suggestions_started=1
    # FD8 and FD9 have independent offsets. Unlink before running the command.
    if ! command rm -f -- "$1" 2>/dev/null; then
      shift
      OPENAI_CLI_COMMANDS_FD= OPENAI_CLI_COMMANDS_SHELL= OPENAI_CLI_COMMANDS_CLICK_SESSION= OPENAI_CLI_COMMANDS_CLICK_GENERATION= command '__APPNAME__' "$@" 9>&-
      return $?
    fi
    shift
    local click_session='' click_generation=''
    (( $+functions[____APPNAME___suggestions_click_prepare] )) && ____APPNAME___suggestions_click_prepare
    if OPENAI_CLI_COMMANDS_FD=9 OPENAI_CLI_COMMANDS_SHELL=zsh OPENAI_CLI_COMMANDS_CLICK_SESSION=$click_session OPENAI_CLI_COMMANDS_CLICK_GENERATION=$click_generation ____APPNAME___run_with_help_draft "$@"; then
      code=0
    else
      code=$?
    fi
    local LC_ALL=C
    data=$(command head -c 2097153 <&8 2>/dev/null; printf '.')
    data=${data%.}
    if (( ${#data} > 2097152 )) || [[ $data != *$'\n' ]]; then
      return $code
    fi
    while IFS= read -r line; do
      if [[ -z $line || $line == *[[:cntrl:]]* ]] || (( ${#line} > 16384 || ${#____APPNAME___suggestions} >= 128 )); then
        ____APPNAME___suggestions_clear
        return $code
      fi
      ____APPNAME___suggestions+=("$line")
    done <<<"${data%$'\n'}"
    typeset -g ____APPNAME___suggestions_directory=$PWD
    (( $+functions[____APPNAME___suggestions_click_publish] )) && ____APPNAME___suggestions_click_publish
    return $code
  }

  ____APPNAME___suggestions_run() {
    emulate -L zsh
    # Sequential stderr redirections must retain the terminal, not a multios pipe.
    unsetopt multios
    local -x OPENAI_CLI_HELP_DRAFT_FD='' OPENAI_CLI_BARE_INPUT=''
    if (( $# == 0 && ZSH_SUBSHELL == 0 && ${#funcstack} == 2 )) &&
      [[ ${____APPNAME___bare_input-} == 1 && ${funcstack[2]} == '__APPNAME__' ]]; then
      OPENAI_CLI_BARE_INPUT=1
      unset ____APPNAME___bare_input
    fi
    local file code ____APPNAME___suggestions_started=0
    ____APPNAME___suggestions_clear
    if (( ZSH_SUBSHELL == 0 )) && [[ ${1-} == explore && -t 0 && -t 1 && -t 2 ]] &&
      { (( $# == 1 )) || { (( $# == 2 )) && [[ $2 == --full-screen ]]; }; }; then
      local selected
      if selected=$(OPENAI_CLI_COMMANDS_FD= OPENAI_CLI_COMMANDS_SHELL= command '__APPNAME__' "$@" --shell-integration --shell zsh); then
        local LC_ALL=C
        [[ -n $selected && $selected != *[[:cntrl:]]* ]] && (( ${#selected} <= 16384 )) || return 1
        typeset -ga ____APPNAME___suggestions=("$selected")
        typeset -g ____APPNAME___suggestions_directory=$PWD
        typeset -g ____APPNAME___suggestions_index=1 ____APPNAME___suggestions_last=$selected
        typeset -g ____APPNAME___suggestions_draft='' ____APPNAME___suggestions_cursor=0
        print -rz -- "$selected"
        return 0
      else
        return $?
      fi
    fi
    # Optional capture must not replace descriptors used by CLI arguments.
    if [[ -e /dev/fd/7 || -e /dev/fd/8 || -e /dev/fd/9 ]]; then
      OPENAI_CLI_COMMANDS_CLICK_SESSION= OPENAI_CLI_COMMANDS_CLICK_GENERATION= command '__APPNAME__' "$@"
      return $?
    fi
    if ! file=$(command mktemp "${TMPDIR:-/tmp}/__APPNAME__-suggestions.XXXXXXXX" 2>/dev/null); then
      OPENAI_CLI_COMMANDS_CLICK_SESSION= OPENAI_CLI_COMMANDS_CLICK_GENERATION= command '__APPNAME__' "$@"
      return $?
    fi
    {
      # Suppress setup failures only. Restore stderr before the CLI starts.
      if ____APPNAME___suggestions_collect "$file" "$@" 7>&2 2>/dev/null 8<"$file" 9>"$file" 2>&7 7>&-; then
        code=0
      else
        code=$?
      fi
      if (( ! ____APPNAME___suggestions_started )); then
        OPENAI_CLI_COMMANDS_CLICK_SESSION= OPENAI_CLI_COMMANDS_CLICK_GENERATION= command '__APPNAME__' "$@"
        code=$?
      fi
    } always {
      command rm -f -- "$file" 2>/dev/null
    }
    return $code
  }

  __APPNAME___suggestion_restore() {
    emulate -L zsh
    if [[ -n ${WIDGET-} && ${____APPNAME___suggestions_index-0} -gt 0 && $BUFFER == $____APPNAME___suggestions_last ]]; then
      BUFFER=$____APPNAME___suggestions_draft
      CURSOR=$____APPNAME___suggestions_cursor
    fi
    typeset -g ____APPNAME___suggestions_index=0 ____APPNAME___suggestions_last=''
  }

  __APPNAME___suggestion_next() {
    emulate -L zsh
    [[ -n ${WIDGET-} && ${____APPNAME___suggestions_enabled-} == 1 ]] || return 0
    if [[ $PWD != ${____APPNAME___suggestions_directory-} ]]; then
      ____APPNAME___suggestions_clear
    fi
    (( ${#____APPNAME___suggestions} )) || { zle -M 'No commands from the last openai invocation.'; return 0; }
    local selected code row=0 candidate
    (( $+functions[____APPNAME___suggestions_click_revoke] )) && ____APPNAME___suggestions_click_revoke
    zle -I
    if selected=$(printf '%s\n' "${____APPNAME___suggestions[@]}" | OPENAI_CLI_HELP_DRAFT_FD= OPENAI_CLI_COMMANDS_FD= OPENAI_CLI_COMMANDS_SHELL= command '__APPNAME__' explore --suggestions --shell-integration --shell zsh); then
      code=0
    else
      code=$?
    fi
    (( $+functions[____APPNAME___suggestions_click_publish] )) && ____APPNAME___suggestions_click_publish
    (( code == 0 )) || return 0
    # Accept only an exact current suggestion, never arbitrary helper output.
    for candidate in "${____APPNAME___suggestions[@]}"; do
      (( ++row ))
      [[ $candidate == "$selected" ]] && break
    done
    [[ -n $selected && $candidate == "$selected" ]] || return 0
    if (( ____APPNAME___suggestions_index == 0 )) || [[ $BUFFER != $____APPNAME___suggestions_last ]]; then
      typeset -g ____APPNAME___suggestions_draft=$BUFFER ____APPNAME___suggestions_cursor=$CURSOR
    fi
    typeset -g ____APPNAME___suggestions_index=$row
    BUFFER=$selected
    CURSOR=${#BUFFER}
    typeset -g ____APPNAME___suggestions_last=$BUFFER
    # The picker returns at its origin. Rebuild ZLE's display before a message
    # uses its cursor geometry, or the message can overwrite prior help output.
    zle -R
    zle -M 'Command inserted. Enter runs it.'
  }

  __APPNAME___command_insertion_disable() {
    emulate -L zsh
    (( $+functions[____APPNAME___suggestions_click_disable] )) && ____APPNAME___suggestions_click_disable
    typeset -g ____APPNAME___suggestions_enabled=0
    local keymap key
    for keymap in emacs viins; do
      for key in '^X^I' '^I^I'; do
        if [[ $(bindkey -M "$keymap" "$key") == *' __APPNAME___suggestion_next' ]]; then
          bindkey -M "$keymap" -r "$key"
        fi
      done
    done
    if ____APPNAME___suggestions_owns_command; then
      unfunction '__APPNAME__'
    fi
    add-zsh-hook -d chpwd ____APPNAME___suggestions_clear
    add-zsh-hook -d preexec ____APPNAME___suggestions_clear
    add-zsh-hook -d preexec ____APPNAME___remember_bare_input
    unset ____APPNAME___bare_input
    ____APPNAME___suggestions_clear
  }

  () {
    emulate -L zsh
    # Preserve aliases, user functions, and replacements made after setup.
    [[ $(whence -w '__APPNAME__') == '__APPNAME__: command' ]] || ____APPNAME___suggestions_owns_command || return 0
    function __APPNAME__ { ____APPNAME___suggestions_run "$@"; }
    typeset -g ____APPNAME___suggestions_wrapper_body=$functions[__APPNAME__]
    typeset -g ____APPNAME___suggestions_enabled=1
    ____APPNAME___suggestions_clear
    zle -N __APPNAME___suggestion_next
    zle -N __APPNAME___suggestion_restore
    autoload -Uz add-zsh-hook
    add-zsh-hook chpwd ____APPNAME___suggestions_clear
    add-zsh-hook preexec ____APPNAME___suggestions_clear
    add-zsh-hook preexec ____APPNAME___remember_bare_input
    local keymap key
    local -a keys=('^X^I')
    [[ __DOUBLE_TAB__ == 1 ]] && keys+=('^I^I')
    for keymap in emacs viins; do
      for key in $keys; do
        if [[ $(bindkey -M "$keymap" "$key") == *' undefined-key' ]]; then
          bindkey -M "$keymap" "$key" __APPNAME___suggestion_next
        fi
      done
    done
  }
fi
