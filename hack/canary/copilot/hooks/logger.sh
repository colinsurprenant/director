#!/bin/sh
# logger.sh: the capture hook for the Copilot CLI identity canary.
#
# Copilot invokes this once per wired event with the event name as argv[1]
# (the output dir is argv[2], or CANARY_RESULTS_DIR) and the JSON payload on
# stdin. It writes, per firing, into the output dir:
#
#   fired.log                          "<ISO-UTC-seconds> <Event> <pid>", one per firing,
#                                      in firing order: the line is appended first, before
#                                      anything else is written, and its third field is this
#                                      hook's pid, the <pid> of its payload.<Event>.<n>.<pid>.json
#   payload.<Event>.<n>.<pid>.json     the raw payload
#   env.<Event>.<n>.<pid>.txt          six lines, in this order, each "set NAME=<value>"
#                                      or "unset NAME": CLAUDE_CODE_SESSION_ATTENDED,
#                                      CLAUDE_CODE_ENTRYPOINT, CLAUDE_CODE_SESSION_ID,
#                                      CODEX_THREAD_ID, OPENCODE_SESSION_ID, DIRECTOR_DISABLE
#   envnames.<Event>.<n>.<pid>.txt     the sorted names of every variable in the hook
#                                      environment, no values
#
# Unlike the private logger of the 2026-11-13 runs, which dumped every variable
# with a harness-related prefix, env.* holds the six allowlisted names only, so no
# credential or login-variable value can be captured, and envnames.* holds names
# only. Copilot's own session id lives in the payload (session_id) and, for the
# agent's shell, in COPILOT_AGENT_SESSION_ID; the hook environment has none (that
# is what envnames.* shows).
#
# The files are raw captures (payloads hold prompts, paths and ids): keep the
# output dir out of any git work tree, and run hack/canary/sanitize.sh before
# anything is committed. capture.sh refuses an output dir inside a work tree.
# env.* and envnames.* (the files that can hold a session id or the names of the
# login environment) and an output dir this logger has to create are created under
# umask 077 (owner only), whatever umask the harness runs the hook with.
#
# CONTRACT INVARIANT: this hook must NEVER fail or slow a session. Every path is
# best-effort, the exit status is always 0, nothing is written to stdout. POSIX
# sh only, no jq.

# Drain stdin first, before anything can go wrong.
PAYLOAD="$(cat 2>/dev/null || true)"

# A hook must not be steered by a CDPATH the harness or a shell exported.
unset CDPATH

EVENT="${1:-unknown}"
OUT="${2:-${CANARY_RESULTS_DIR:-}}"

# No output dir, nothing to do (there is no fixed fallback path to write to).
[ -n "$OUT" ] || exit 0

# The event name becomes part of file names: keep it to plain characters.
case "$EVENT" in
  *[!A-Za-z0-9_.-]*|'') EVENT=unknown ;;
esac

ENV_NAMES="CLAUDE_CODE_SESSION_ATTENDED CLAUDE_CODE_ENTRYPOINT CLAUDE_CODE_SESSION_ID CODEX_THREAD_ID OPENCODE_SESSION_ID DIRECTOR_DISABLE"

# env_lines: one line per allowlisted name. The names come from the constant
# above, so the evals never see outside input. A value's newlines become spaces
# so the file stays six lines.
env_lines() {
  for name in $ENV_NAMES; do
    if eval "[ \"\${$name+x}\" = x ]"; then
      eval "val=\${$name}"
      val="$(printf '%s' "$val" | tr '\n\r' '  ')"
      printf 'set %s=%s\n' "$name" "$val"
    else
      printf 'unset %s\n' "$name"
    fi
  done
}

# env_names: sorted variable names of this process. A line that does not start
# with NAME= is the continuation of a multi-line value and is skipped.
env_names() {
  env 2>/dev/null | awk -F= '/^[A-Za-z_][A-Za-z0-9_]*=/ { print $1 }' | LC_ALL=C sort -u
}

# put_file <dest> <content>: write to a dot-named temp file, then mv into place,
# so a reader never sees a half-written capture file.
put_file() {
  pf_tmp="${1%/*}/.${1##*/}.tmp.$$"
  if printf '%s\n' "$2" >"$pf_tmp" 2>/dev/null; then
    mv -f "$pf_tmp" "$1" 2>/dev/null || rm -f "$pf_tmp" 2>/dev/null
  else
    rm -f "$pf_tmp" 2>/dev/null
  fi
  return 0
}

record() {
  [ -d "$OUT" ] || ( umask 077; mkdir -p "$OUT" ) 2>/dev/null || return 0

  # The line goes in first, so fired.log order is firing order, and it carries this
  # hook's pid: a reader attaches it to the payload whose name has that event and pid.
  ts="$(date -u +%Y-%m-%dT%H:%M:%SZ 2>/dev/null || echo unknown-time)"
  printf '%s %s %s\n' "$ts" "$EVENT" "$$" >>"$OUT/fired.log" 2>/dev/null || true

  # n is the per-event arrival count; the pid makes the name unique when two
  # firings of one event overlap (subagents).
  set -- "$OUT"/payload."$EVENT".*.json
  if [ -e "$1" ]; then n=$#; else n=0; fi
  n=$((n + 1))
  base="$EVENT.$n.$$"

  put_file "$OUT/payload.$base.json" "$PAYLOAD"
  ( umask 077; put_file "$OUT/env.$base.txt" "$(env_lines)" )
  ( umask 077; put_file "$OUT/envnames.$base.txt" "$(env_names)" )
}

record || true
exit 0
