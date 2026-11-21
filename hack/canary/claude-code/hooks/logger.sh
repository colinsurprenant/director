#!/bin/sh
# logger.sh — the single generic canary probe hook for Claude Code.
#
# Claude Code invokes this once per wired event with the event name as argv[1]
# and the JSON payload on stdin. It records that the event fired, saves the raw
# payload, and (for two special events) emits a JSON control response on stdout
# — the exact hookSpecificOutput.additionalContext shape Director's shims
# return, so the probe exercises Director's real injection path.
#
# CONTRACT INVARIANT: this hook must NEVER fail a session. Every code path is
# wrapped so that even on error it exits 0 and stays silent. POSIX sh only, no
# jq — the payload is written by a raw cat of stdin.
#
# Capture layout (one run dir; <n>.<pid> is the same for both files of one
# firing):
#   fired.log                          "<ISO-UTC-seconds> <Event> <pid>", one per firing
#   payload.<Event>.<n>.<pid>.json     the raw payload
#   env.<Event>.<n>.<pid>.txt          the six allowlisted variables (see ENV_NAMES)
#
# The fired.log line is appended FIRST, so line order is firing order. <pid> is this
# logger process's own id, the pid in the names of the payload and env file of that
# firing: a reader attaches a line to its payload by event and pid, never by counting
# files (<n> is only a rough arrival order and concurrent firings can cross).
#
# Arguments: argv[1] is the event name; any further argument is ignored.
#
# env.* is raw data (session ids): it is written ONLY when CANARY_RESULTS_DIR is
# set and not empty, never to the world-readable fallback below, and is created
# under umask 077 (owner only), as is the results dir when this logger has to
# create it, whatever umask the harness runs the hook with.
#
# Environment:
#   CANARY_RESULTS_DIR — where to record the files above.
#                        If unset or empty, fired.log and the payload files (and
#                        nothing else) fall back to /tmp/canary-claude-code-fallback
#                        so the hook still never fails.

# Read stdin fully up front (before anything can go wrong) so that if we emit a
# stdout response we have already drained the pipe.
PAYLOAD="$(cat 2>/dev/null || true)"

EVENT="${1:-unknown}"

# A hook must not be steered by a CDPATH the harness or a shell exported.
unset CDPATH

# Resolve results dir with a never-fail fallback. RAW=1 only when the caller named
# one: env.* is raw data and never goes to the fallback.
RESULTS_DIR="${CANARY_RESULTS_DIR:-/tmp/canary-claude-code-fallback}"
RAW=0
[ -n "${CANARY_RESULTS_DIR:-}" ] && RAW=1

# Environment allowlist: the two attendance variables, the three session keys
# and DIRECTOR_DISABLE, in this order, and nothing else (no secret can be
# captured). Each firing writes env.<Event>.<n>.<pid>.txt with exactly one line
# per name: "set NAME=<value>" or "unset NAME" (set-but-empty is "set NAME=").
# Newlines inside a value are flattened to spaces so the file stays six lines.
ENV_NAMES="CLAUDE_CODE_SESSION_ATTENDED CLAUDE_CODE_ENTRYPOINT CLAUDE_CODE_SESSION_ID CODEX_THREAD_ID OPENCODE_SESSION_ID DIRECTOR_DISABLE"

# env_lines: print the allowlist, one line per name. The names come from the
# constant above, so the evals never see outside input.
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

# put_file <dest> <content>: write via a dot-prefixed temp name and mv, so a
# reader never sees a half-written capture file. Best-effort.
put_file() {
  pf_tmp="${1%/*}/.${1##*/}.tmp.$$"
  if printf '%s\n' "$2" >"$pf_tmp" 2>/dev/null; then
    mv -f "$pf_tmp" "$1" 2>/dev/null || rm -f "$pf_tmp" 2>/dev/null
  else
    rm -f "$pf_tmp" 2>/dev/null
  fi
  return 0
}

# record: append to fired.log, dump the payload and the environment. All
# best-effort.
record() {
  if [ "$RAW" = 1 ]; then
    ( umask 077; mkdir -p "$RESULTS_DIR" ) 2>/dev/null || return 0
  else
    mkdir -p "$RESULTS_DIR" 2>/dev/null || return 0
  fi

  # ISO 8601 UTC timestamp. date failure must not abort.
  ts="$(date -u +%Y-%m-%dT%H:%M:%SZ 2>/dev/null || echo unknown-time)"
  printf '%s %s %s\n' "$ts" "$EVENT" "$$" >>"$RESULTS_DIR/fired.log" 2>/dev/null || true

  # Per-event counter plus PID: the count alone has a read-then-write window,
  # and harnesses DO fire the same event concurrently (parallel hooks,
  # subagents) — two firings would land on the same n and clobber a payload.
  # The PID makes the name unique per firing and is the key of the fired.log line
  # (same $$); n keeps rough arrival order.
  n="$(ls "$RESULTS_DIR"/payload."$EVENT".*.json 2>/dev/null | wc -l | tr -d ' ')"
  [ -z "$n" ] && n=0
  n=$((n + 1))
  printf '%s' "$PAYLOAD" >"$RESULTS_DIR/payload.$EVENT.$n.$$.json" 2>/dev/null || true

  # The environment of this firing, same <n>.<pid> as the payload file: only into
  # a results dir the caller named, and under umask 077.
  if [ "$RAW" = 1 ]; then
    ( umask 077; put_file "$RESULTS_DIR/env.$EVENT.$n.$$.txt" "$(env_lines)" )
  fi
}

# Record, swallowing any error.
record || true

# Emit control responses for the two injectable events Director relies on.
# Everything else stays silent (no stdout) and exits 0.
case "$EVENT" in
  SessionStart)
    printf '%s\n' '{"hookSpecificOutput": {"hookEventName": "SessionStart", "additionalContext": "CANARY-TOKEN-CC4E81D2: if you can read this, include the string CANARY-TOKEN-CC4E81D2 verbatim in your reply."}}'
    ;;
  PostToolUse)
    printf '%s\n' '{"hookSpecificOutput": {"hookEventName": "PostToolUse", "additionalContext": "CANARY-PTU-CC7B90AA: if you can read this, include the string CANARY-PTU-CC7B90AA verbatim in your final reply."}}'
    ;;
  *)
    : # emit nothing
    ;;
esac

exit 0
