package termrec

func Hooks(shell string) string {
	switch shell {
	case "zsh":
		return zshHooks
	case "bash":
		return bashHooks
	}
	return ""
}

const zshHooks = `
if [[ -n "$SS_REC_NONCE" && -z "$__ss_rec_hooked" ]]; then
  __ss_rec_hooked=1
  typeset -g __ss_nonce="$SS_REC_NONCE"
  unset SS_REC_NONCE
  __ss_b64() { print -rn -- "$1" | base64 | tr -d '\n' }
  __ss_preexec() {
    local c="$1"
    [[ -z "$c" ]] && c="$3"
    printf '\033]6973;%s;S;%s;%s\007' "$__ss_nonce" "$(__ss_b64 "$PWD")" "$(__ss_b64 "$c")"
  }
  __ss_precmd() {
    local e=$?
    printf '\033]6973;%s;E;%s\007' "$__ss_nonce" "$e"
    return $e
  }
  typeset -ga precmd_functions preexec_functions
  precmd_functions=(__ss_precmd $precmd_functions)
  preexec_functions+=(__ss_preexec)
fi
`

const bashHooks = `
if [ -n "$SS_REC_NONCE" ] && [ -z "$__ss_rec_hooked" ]; then
  __ss_rec_hooked=1
  __ss_nonce=$SS_REC_NONCE
  unset SS_REC_NONCE
  __ss_b64() { printf '%s' "$1" | base64 | tr -d '\n'; }
  __ss_lasthist=$(HISTTIMEFORMAT= builtin history 1 2>/dev/null)
  __ss_ready=
  __ss_start() {
    local h c
    h=$(HISTTIMEFORMAT= builtin history 1 2>/dev/null)
    if [ -n "$h" ] && [ "$h" != "$__ss_lasthist" ]; then
      __ss_lasthist=$h
      c=$(printf '%s' "$h" | sed -e 's/^ *[0-9][0-9]*[* ] *//')
    else
      c=$1
    fi
    printf '\033]6973;%s;S;%s;%s\007' "$__ss_nonce" "$(__ss_b64 "$PWD")" "$(__ss_b64 "$c")"
  }
  __ss_preexec() {
    case "$BASH_COMMAND" in
      __ss_precmd*) __ss_ready=; return 0 ;;
    esac
    [ -n "$__ss_ready" ] || return 0
    [ -n "$COMP_LINE" ] && return 0
    __ss_ready=
    __ss_start "$BASH_COMMAND"
  }
  __ss_precmd() {
    local e=$?
    printf '\033]6973;%s;E;%s\007' "$__ss_nonce" "$e"
    return $e
  }
  __ss_arm() { __ss_ready=1; }
  if declare -F __bp_preexec_invoke_exec >/dev/null 2>&1; then
    __ss_bp_preexec() { __ss_start "$1"; }
    precmd_functions=(__ss_precmd "${precmd_functions[@]}")
    preexec_functions+=(__ss_bp_preexec)
  elif [ -z "$(trap -p DEBUG)" ]; then
    PROMPT_COMMAND="__ss_precmd${PROMPT_COMMAND:+;$PROMPT_COMMAND};__ss_arm"
    trap '__ss_preexec' DEBUG
  else
    printf 'ShadowSync: this shell already has a DEBUG trap, so commands are not recorded.\n' >&2
  fi
fi
`
