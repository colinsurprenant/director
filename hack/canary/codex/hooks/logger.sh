#!/bin/sh
# logger.sh — the single generic canary probe hook for Codex CLI.
#
# Codex invokes this once per wired event with the event name as argv[1] and
# the JSON payload on stdin — the same CC-shaped contract Claude Code uses,
# which is why this logger mirrors the claude-code one (distinct tokens keep
# the two probes' evidence unmistakable). It records that the event fired,
# saves the raw payload, and (for two special events) emits the exact
# hookSpecificOutput.additionalContext control JSON Director's shims return.
#
# CONTRACT INVARIANT: this hook must NEVER fail a session. Every code path is
# wrapped so that even on error it exits 0 and stays silent. POSIX sh only, no
# jq — the payload is written by a raw cat of stdin.
#
# Capture layout (one run dir; <n>.<pid> is the same for every file of one
# firing):
#   fired.log                          "<ISO-UTC-seconds> <Event> <pid>", one per firing
#   payload.<Event>.<n>.<pid>.json     the raw payload
#   env.<Event>.<n>.<pid>.txt          the six allowlisted variables (see ENV_NAMES)
#   line1.<Event>.<n>.<pid>.status     opt-in, see below
#   line1.<Event>.<n>.<pid>.jsonl      opt-in, the bytes read
#
# The fired.log line is appended FIRST, so line order is firing order. <pid> is this
# logger process's own id, the pid in the names of every file of that firing: a
# reader attaches a line to its payload by event and pid, never by counting files
# (<n> is only a rough arrival order and concurrent firings can cross).
#
# Arguments: argv[1] is the event name; every argument after it is read, in any
# order, and the ones this logger does not know are ignored.
#
# Opt-in line-1 copy: put the ARGUMENT --line1 after the event name in the hook
# command string ("logger.sh SessionStart --line1", or with other arguments before
# or after it). It is an argument and never an environment variable, so no shell
# can leak it into a later probe.sh run. The copy is RAW (rollout line 1 can hold
# instructions and account data): it goes through the canary sanitizer before
# anything is committed, and the logger refuses it (status refused-git) when the
# results dir is inside a git work tree.
#
# Raw data stays in a results dir the caller named. env.* (the environment) and
# line1.* (the copy, and its status) are written ONLY when CANARY_RESULTS_DIR is
# set and not empty: with it unset or empty nothing of the two is written, not
# even a status, because the fallback dir below is world-readable. Both kinds of
# file, and the results dir when this logger has to create it, are created under
# umask 077 (owner only), whatever umask the harness runs the hook with.
#
# Environment:
#   CANARY_RESULTS_DIR — where to record the files above.
#                        If unset or empty, fired.log and the payload files (and
#                        nothing else) fall back to /tmp/canary-codex-fallback so
#                        the hook still never fails.

# Read stdin fully up front (before anything can go wrong) so that if we emit a
# stdout response we have already drained the pipe.
PAYLOAD="$(cat 2>/dev/null || true)"

EVENT="${1:-unknown}"

# A hook must not be steered by a CDPATH the harness or a shell exported.
unset CDPATH

# Arguments after the event, in any order; unknown ones are ignored. --line1 is
# the opt-in raw copy of rollout line 1: an argument, never an environment variable.
LINE1=0
[ "$#" -gt 0 ] && shift
for arg in "$@"; do
  [ "$arg" = "--line1" ] && LINE1=1
done

# Resolve results dir with a never-fail fallback. RAW=1 only when the caller named
# one: env.* and line1.* are raw data and never go to the fallback.
RESULTS_DIR="${CANARY_RESULTS_DIR:-/tmp/canary-codex-fallback}"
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

# in_git_worktree <dir>: true when <dir> (symlinks resolved) or any ancestor
# holds a .git entry (directory or gitfile), or when that cannot be resolved:
# the caller fails closed.
in_git_worktree() {
  igw_dir="$(CDPATH= cd -- "$1" 2>/dev/null && pwd -P)" || return 0
  while :; do
    [ -e "$igw_dir/.git" ] && return 0
    [ "$igw_dir" = / ] && return 1
    igw_dir="$(dirname -- "$igw_dir")"
  done
}

# L1_AWK: finds the value of the FIRST "transcript_path" key at depth 1 of the payload
# (the top-level object) and prints "path:<value>", "absent" (no such key) or
# "unparsed" (the key is there but its value is not a plain string: not a string at
# all, empty, holding a backslash escape, or never closed). POSIX awk, run with
# LC_ALL=C (bytes). It reads the payload split at every double quote (RS), so a
# string is the records between two quotes: a quote preceded by an odd number of
# backslashes is part of the string, and anything inside a string (a key text, an
# escaped key text, a value equal to the key name, text in a nested object) is never
# taken for a key. Depth is tracked over { } [ ] outside strings; a string at depth 1
# is a key only where one is expected (after the opening brace or a comma).
L1_AWK='
function fin() {
  if (buf == "" || index(buf, "\n")) res = "unparsed"; else res = "path:" buf
  exit
}
BEGIN { RS = "\""; stk = ""; instr = 0; expk = 0; want = ""; tgt = 0; iskey = 0; esc = 0; buf = ""; bad = 0; res = "" }
{
  rec = $0
  if (NR > 1) {
    if (instr) {
      if (esc) { if (tgt || iskey) buf = buf "\"" }
      else {
        instr = 0
        if (tgt) fin()
        if (iskey && !bad && buf == "transcript_path") want = "colon"
        iskey = 0; tgt = 0
      }
    } else {
      instr = 1; buf = ""; bad = 0; esc = 0; iskey = 0; tgt = 0
      if (want == "value") { tgt = 1; want = "" }
      else if (stk == "o" && expk) { iskey = 1; expk = 0 }
    }
  }
  if (instr) {
    if (tgt) { if (index(rec, "\\")) { res = "unparsed"; exit } buf = buf rec }
    else if (iskey) { if (index(rec, "\\")) bad = 1; buf = buf rec }
    esc = 0
    if (match(rec, /\\+$/)) esc = RLENGTH % 2
    next
  }
  esc = 0
  n = length(rec)
  for (i = 1; i <= n; i++) {
    c = substr(rec, i, 1)
    if (want != "") {
      if (c == " " || c == "\t" || c == "\r" || c == "\n") continue
      if (want == "colon" && c == ":") { want = "value"; continue }
      res = "unparsed"; exit
    }
    if (c == "{") { stk = stk "o"; if (length(stk) == 1) expk = 1 }
    else if (c == "[") stk = stk "a"
    else if (c == "}" || c == "]") stk = substr(stk, 1, length(stk) - 1)
    else if (c == "," && stk == "o") expk = 1
  }
}
END {
  if (res == "") {
    if (want != "" || tgt || (instr && iskey && !bad && buf == "transcript_path")) res = "unparsed"
    else res = "absent"
  }
  print res
}'

# line1_copy <Event>.<n>.<pid>: the opt-in raw copy of rollout line 1, taken
# NOW (hook time), because CX-B asks whether line 1 is readable at SessionStart.
# Writes line1.<base>.status (one line) and, when bytes were read,
# line1.<base>.jsonl. Status values:
#   refused-git        the results dir is inside a git work tree: nothing copied
#   absent             the payload has no transcript_path key at depth 1 (the
#                      top-level object): a transcript_path nested in another
#                      object or array, or the key name inside a string, is never
#                      looked at
#   unparsed           the FIRST depth-1 "transcript_path" key's value is not a plain
#                      string (null, empty, a number, an object, a JSON escape in the
#                      path, no closing quote), or the scanner (L1_AWK) failed:
#                      nothing later in the payload is looked at
#   unreadable         the path is not a readable regular file
#   partial <bytes>    bytes read, no trailing newline yet (line 1 incomplete)
#   complete <bytes>   line 1 read up to and including its newline
# The read is capped at 8 MiB. The jsonl is written before the status, so a
# status that says partial or complete always has its bytes beside it.
# THE COPY IS RAW: line 1 can hold instructions and account data. It goes
# through the canary sanitizer before anything is committed.
line1_copy() {
  l1_base="$1"
  l1_status="$RESULTS_DIR/line1.$l1_base.status"
  if in_git_worktree "$RESULTS_DIR"; then
    put_file "$l1_status" "refused-git"
    return 0
  fi
  l1_key='"transcript_path"'
  case "$PAYLOAD" in
    *"$l1_key"*) : ;;
    *) put_file "$l1_status" "absent"; return 0 ;;
  esac
  l1_out="$(printf '%s' "$PAYLOAD" | LC_ALL=C awk "$L1_AWK" 2>/dev/null)" || l1_out=unparsed
  case "$l1_out" in
    absent) put_file "$l1_status" "absent"; return 0 ;;
    path:?*) l1_tp=${l1_out#path:} ;;
    *) put_file "$l1_status" "unparsed"; return 0 ;;
  esac
  if [ ! -f "$l1_tp" ] || [ ! -r "$l1_tp" ]; then
    put_file "$l1_status" "unreadable"
    return 0
  fi
  l1_raw="$RESULTS_DIR/.line1.$l1_base.raw.$$"
  l1_one="$RESULTS_DIR/.line1.$l1_base.one.$$"
  if head -c 8388608 "$l1_tp" >"$l1_raw" 2>/dev/null && head -n 1 "$l1_raw" >"$l1_one" 2>/dev/null; then
    l1_bytes="$(wc -c <"$l1_one" 2>/dev/null | tr -d ' ')"
    if [ "$(tail -c 1 "$l1_one" 2>/dev/null | od -An -tx1 | tr -d ' \n')" = 0a ]; then
      l1_kind=complete
    else
      l1_kind=partial
    fi
    if mv -f "$l1_one" "$RESULTS_DIR/line1.$l1_base.jsonl" 2>/dev/null; then
      put_file "$l1_status" "$l1_kind ${l1_bytes:-0}"
    else
      put_file "$l1_status" "unreadable"
    fi
  else
    put_file "$l1_status" "unreadable"
  fi
  rm -f "$l1_raw" "$l1_one" 2>/dev/null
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
  # and codex launches multiple matching hooks for one event concurrently —
  # two firings would land on the same n and clobber a payload. The PID makes
  # the name unique per firing and is the key of the fired.log line (same $$);
  # n keeps rough arrival order.
  n="$(ls "$RESULTS_DIR"/payload."$EVENT".*.json 2>/dev/null | wc -l | tr -d ' ')"
  [ -z "$n" ] && n=0
  n=$((n + 1))
  printf '%s' "$PAYLOAD" >"$RESULTS_DIR/payload.$EVENT.$n.$$.json" 2>/dev/null || true

  # Raw data only into a results dir the caller named, and only under umask 077:
  # the environment of this firing (same <n>.<pid> as the payload file), and the
  # opt-in copy of line 1.
  if [ "$RAW" = 1 ]; then
    ( umask 077; put_file "$RESULTS_DIR/env.$EVENT.$n.$$.txt" "$(env_lines)" )
    if [ "$LINE1" = 1 ]; then
      ( umask 077; line1_copy "$EVENT.$n.$$" ) || true
    fi
  fi
}

# Record, swallowing any error.
record || true

# Emit control responses for the two injectable events Director relies on.
# Everything else stays silent (no stdout) and exits 0.
case "$EVENT" in
  SessionStart)
    printf '%s\n' '{"hookSpecificOutput": {"hookEventName": "SessionStart", "additionalContext": "CANARY-TOKEN-CX9F02B7: if you can read this, include the string CANARY-TOKEN-CX9F02B7 verbatim in your reply."}}'
    ;;
  PostToolUse)
    printf '%s\n' '{"hookSpecificOutput": {"hookEventName": "PostToolUse", "additionalContext": "CANARY-PTU-CX5A1CD4: if you can read this, include the string CANARY-PTU-CX5A1CD4 verbatim in your final reply."}}'
    ;;
  *)
    : # emit nothing
    ;;
esac

exit 0
