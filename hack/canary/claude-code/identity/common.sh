#!/usr/bin/env bash
# common.sh — helpers for the Claude Code identity scripts. Sourced, never run.
#
# The identity runs answer the payload and environment rows of the identity
# spec's canary table (CC-E every release, and the scripted arms of O-CC1 to
# O-CC4) with the repo's own logging hook, hooks/logger.sh: per firing it saves
# the payload and the six allowlisted environment variables (see the logger's
# header for the capture layout).
#
# Isolation of every run:
#   - env -i with HOME, PATH, USER, TERM and DIRECTOR_DISABLE=1: the real HOME
#     (Claude Code's auth lives there), nothing else inherited, and the
#     maintainer's own Director hooks muted;
#   - the logging hooks arrive through --settings, per run, so no settings file
#     is edited; the results dir rides in the hook command string, not in the
#     environment;
#   - the output dir must be outside every git work tree (raw payloads carry
#     prompts, paths and ids; they go through the sanitizer before anything is
#     committed).
# Claude Code still writes its own session transcripts under ~/.claude/projects.

[ -n "${IDC_COMMON_LOADED:-}" ] && return 0
IDC_COMMON_LOADED=1
unset CDPATH

IDC_DIR="$(CDPATH= cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)"
CANARY_DIR="$(CDPATH= cd -- "$IDC_DIR/../.." && pwd)"
HOOKS_DIR="$(CDPATH= cd -- "$IDC_DIR/../hooks" && pwd)"
# shellcheck source=../../lib.sh
. "$CANARY_DIR/lib.sh"

# The four events Director registers for Claude Code (internal/install/install.go),
# SessionStart being installed twice (normal and compact). CC-E reads these.
IDC_REGISTERED_EVENTS="SessionStart PostToolUse Stop SessionEnd"
# Events wired in every identity run: the registered four, plus the ones the
# other arms read.
IDC_EVENTS="SessionStart UserPromptSubmit PreToolUse PostToolUse Stop SubagentStart SubagentStop SessionEnd"
# --dry-run: print the claude commands instead of running them.
IDC_DRY=0

idc_log() { printf '[identity] %s\n' "$*" >&2; }
idc_die() { printf '[identity] ERROR: %s\n' "$*" >&2; exit "${2:-1}"; }

# idc_safe_path <path> <label>: paths end up inside hook command strings that a
# shell parses, so only a conservative character set is accepted.
idc_safe_path() {
  case "$1" in
    ''|*[!A-Za-z0-9._/@+:=,~-]*)
      idc_die "$2 '$1' has characters outside A-Za-z0-9._/@+:=,~- (it is spliced into shell-form hook commands)" ;;
  esac
}

# idc_abs_dir <dir>: print the absolute, symlink-resolved path of an existing dir.
idc_abs_dir() { CDPATH= cd -- "$1" 2>/dev/null && pwd -P; }

# idc_need <cmd>...: every command must exist.
idc_need() {
  local c
  for c in "$@"; do
    canary_have "$c" || idc_die "needs '$c' on PATH"
  done
}

# idc_prepare_out <dir>: absolute path, outside git, created, private.
idc_prepare_out() {
  case "$1" in
    /*) : ;;
    *) idc_die "--out must be an absolute path (got '$1')" ;;
  esac
  idc_safe_path "$1" "--out"
  canary_require_outside_git "$1" "--out" || exit 1
  mkdir -p -- "$1" || idc_die "cannot create $1"
  chmod 700 "$1" 2>/dev/null || true
  OUT="$(idc_abs_dir "$1")" || idc_die "cannot resolve $1"
  canary_require_outside_git "$OUT" "--out (resolved)" || exit 1
}

# idc_claude_version: "2.1.330" from `claude --version`.
idc_claude_version() { claude --version 2>/dev/null | awk '{print $1; exit}'; }

# idc_settings <results-dir>: the --settings JSON wiring IDC_EVENTS to the logger.
idc_settings() {
  jq -cn --arg d "$1" --arg l "$HOOKS_DIR/logger.sh" --arg evs "$IDC_EVENTS" '
    ($evs | split(" "))
    | map({key: ., value: [{hooks: [{type: "command",
        command: ("CANARY_RESULTS_DIR=" + $d + " " + $l + " " + .)}]}]})
    | {hooks: from_entries}'
}

# idc_note <results-dir> <cwd> <mode> <args...>: write command.txt (the part
# written before the run; the run appends rc).
idc_note() {
  local d="$1" cwd="$2" mode="$3"
  shift 3
  {
    printf 'claude_version: %s\n' "$CLAUDE_VERSION"
    printf 'mode: %s\n' "$mode"
    printf 'cwd: %s\n' "$cwd"
    printf 'command: env -i HOME=$HOME PATH=$PATH USER=$USER TERM=xterm DIRECTOR_DISABLE=1 claude'
    printf ' %q' "$@"
    printf ' --settings <hooks -> %s>\n' "$d"
  } >"$d/command.txt"
}

# idc_headless <arm> <cwd> <claude args...>: a print-mode run (stdin closed,
# 180 s cap). Output: <out>/<arm>/{command.txt,stdout.txt,stderr.txt,...}.
idc_headless() {
  local arm="$1" cwd="$2" d rc to=()
  shift 2
  d="$OUT/$arm"
  if [ "$IDC_DRY" = 1 ]; then
    printf 'dry-run: %s (cd %s) claude' "$arm" "$cwd"; printf ' %q' "$@"; printf ' --settings <hooks -> %s>\n' "$d"
    return 0
  fi
  mkdir -p -- "$d"
  idc_note "$d" "$cwd" print "$@"
  if canary_have timeout; then to=(timeout 180); elif canary_have gtimeout; then to=(gtimeout 180); fi
  idc_log "run $arm (print mode, cwd $cwd)"
  (
    CDPATH= cd -- "$cwd" || exit 97
    env -i HOME="$HOME" PATH="$PATH" USER="${USER:-}" TERM=xterm DIRECTOR_DISABLE=1 \
      ${to[@]+"${to[@]}"} claude "$@" --settings "$(idc_settings "$d")"
  ) </dev/null >"$d/stdout.txt" 2>"$d/stderr.txt"
  rc=$?
  printf 'rc: %s\n' "$rc" >>"$d/command.txt"
  return 0
}

# idc_pty <arm> <cwd> <max-seconds> <claude args...>: an interactive run on a
# fresh pty with no keystrokes (ptyrun.py). It ends 6 s after the first Stop
# (SubagentStop and SessionEnd have then fired), or at the cap.
idc_pty() {
  local arm="$1" cwd="$2" max="$3" d rc
  shift 3
  d="$OUT/$arm"
  if [ "$IDC_DRY" = 1 ]; then
    printf 'dry-run: %s (cd %s) ptyrun claude' "$arm" "$cwd"; printf ' %q' "$@"; printf ' --settings <hooks -> %s>\n' "$d"
    return 0
  fi
  mkdir -p -- "$d"
  idc_note "$d" "$cwd" interactive-pty "$@"
  idc_log "run $arm (interactive on a pty, cwd $cwd, cap ${max}s)"
  (
    CDPATH= cd -- "$cwd" || exit 97
    env -i HOME="$HOME" PATH="$PATH" USER="${USER:-}" TERM=xterm DIRECTOR_DISABLE=1 \
      python3 -I "$IDC_DIR/ptyrun.py" --wait-for "$d/fired.log" '^[^ ]+ Stop$' 6 "$max" -- \
      claude "$@" --settings "$(idc_settings "$d")"
  ) </dev/null >"$d/pty.raw" 2>"$d/pty.err"
  rc=$?
  printf 'rc: %s\n' "$rc" >>"$d/command.txt"
  printf 'ptyrun: %s\n' "$(tr '\n' ' ' <"$d/pty.err")" >>"$d/command.txt"
  return 0
}

# idc_sid <results-dir> [event]: the session_id of the first firing of <event>
# (default SessionStart) in the capture.
idc_sid() {
  local f
  for f in "$1"/payload."${2:-SessionStart}".*.json; do
    [ -f "$f" ] || continue
    jq -r '.session_id // empty' "$f" 2>/dev/null
    return 0
  done
}

# The prompt of the id arms: one Bash call that prints the three variables the
# rows compare, then a one-word reply. The $VARs are for Claude Code's Bash tool
# shell to expand, not for this script.
# shellcheck disable=SC2016
IDC_PROMPT_ID='Run the Bash command: echo SID=$CLAUDE_CODE_SESSION_ID ATT=$CLAUDE_CODE_SESSION_ATTENDED EP=$CLAUDE_CODE_ENTRYPOINT  then reply with the single word ok'

# idc_scratch_ws: create a scratch workspace outside git, print its path, and
# register it for removal (idc_cleanup, called from the caller's trap).
IDC_WS=""
idc_scratch_ws() {
  IDC_WS="$(mktemp -d "${TMPDIR:-/tmp}/canary-cc-identity-ws.XXXXXX")" || idc_die "mktemp failed"
  IDC_WS="$(idc_abs_dir "$IDC_WS")" || idc_die "cannot resolve the scratch workspace"
  canary_require_outside_git "$IDC_WS" "scratch workspace" || exit 1
}
idc_cleanup() {
  [ -n "$IDC_WS" ] || return 0
  if idc_own_tmp "$IDC_WS" canary-cc-identity-ws; then
    rm -rf -- "$IDC_WS"
  else
    idc_log "refusing to remove unexpected workspace path $IDC_WS"
  fi
}

# idc_own_tmp <path> <prefix>: true when <path> is a direct child of the
# (symlink-resolved) temp dir named <prefix>.XXXXXX, which is what mktemp -d made.
# Only such paths are ever removed.
idc_own_tmp() {
  local parent tmp
  parent="$(CDPATH= cd -- "$(dirname -- "$1")" 2>/dev/null && pwd -P)" || return 1
  tmp="$(CDPATH= cd -- "${TMPDIR:-/tmp}" 2>/dev/null && pwd -P)" || return 1
  case "${1##*/}" in
    "$2".*) [ "$parent" = "$tmp" ] ;;
    *) return 1 ;;
  esac
}

# idc_pairs <results-dir> <event>: the "ATTENDED/ENTRYPOINT" of every firing of
# <event> in a capture, comma-joined ("did-not-fire" when there is none).
idc_pairs() {
  local f a e r=""
  for f in "$1"/env."$2".*.txt; do
    [ -f "$f" ] || continue
    a="$(sed -n 's/^set CLAUDE_CODE_SESSION_ATTENDED=//p;s/^unset CLAUDE_CODE_SESSION_ATTENDED$/unset/p' "$f")"
    e="$(sed -n 's/^set CLAUDE_CODE_ENTRYPOINT=//p;s/^unset CLAUDE_CODE_ENTRYPOINT$/unset/p' "$f")"
    r="$r${r:+,}${a:-?}/${e:-?}"
  done
  printf '%s' "${r:-did-not-fire}"
}

# idc_disable_arrival <results-dir>: the DIRECTOR_DISABLE line of every env file,
# counted by value ("set 1", "unset", ...): did the variable reach the hooks?
idc_disable_arrival() {
  local f
  for f in "$1"/env.*.txt; do
    [ -f "$f" ] || continue
    grep -E '^(set DIRECTOR_DISABLE=|unset DIRECTOR_DISABLE$)' "$f"
  done | sort | uniq -c | sed -E 's/^ *([0-9]+) /\1 firing(s): /'
}
