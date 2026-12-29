# Source this launcher from an interactive Linux Bash or zsh session.
if ! (
  case $- in *i*) ;; *) exit 1 ;; esac
  if [ -n "${BASH_VERSION:-}" ]; then
    [ "${BASH_SOURCE[0]}" != "$0" ]
  else
    case ${ZSH_EVAL_CONTEXT:-} in *:file) exit 0 ;; *) exit 1 ;; esac
  fi
); then
  printf '%s\n' 'Run source ./openai.sh in an interactive Bash or zsh terminal.' >&2
  return 1 2>/dev/null || exit 1
fi

(
  installer=$(mktemp /tmp/openai-install.XXXXXXXX) || exit
  trap 'rm -f -- "$installer"' EXIT
  trap 'exit 129' HUP
  trap 'exit 130' INT
  trap 'exit 143' TERM
  printf 'Downloading the OpenAI CLI installer...\n' >&2
  curl -qfsSL --retry 3 --retry-max-time 60 --max-time 60 --proto '=https' --proto-redir '=https' \
    -H 'Accept: application/vnd.github.raw+json' \
    -o "$installer" https://api.github.com/repos/openai/openai-cli/git/blobs/54377bb636b1f9e59a8aaf435183a548d8c305e8 || exit
  printf '%s  %s\n' e0f3815985d769f021694c468729a8deb655e6dd6797d0b6402fd1ca0cbbacd1 "$installer" | sha256sum --check --quiet || exit
  /bin/bash -p "$installer"
) && source /usr/share/openai-cli/enable-updates.sh
