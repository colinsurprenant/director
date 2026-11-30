#!/usr/bin/env bash
# common.sh — helpers for the Claude Code identity scripts. Sourced, never run.
#
# The identity runs answer the attendance row of the identity spec's canary
# table (CC-E, every release) with the repo's own logging hook, hooks/logger.sh:
# per firing it saves the payload and the six allowlisted environment variables
# (see the logger's header for the capture layout).
#
# Isolation of every run:
#   - env -i with HOME, PATH, USER, TERM and DIRECTOR_DISABLE=1 (idc_launch, the
#     one place a launch environment is built): the real HOME (Claude Code's auth
#     lives there), nothing else inherited, and the maintainer's own Director
#     hooks muted. Every launch of these scripts goes through it;
#   - the logging hooks arrive through --settings, per run, so no settings file
#     is edited; the results dir rides in the hook command string, not in the
#     environment. That string is parsed by a shell, so the logger's dir and the
#     results dir must be plain paths (idc_safe_path: A-Za-z0-9._/@+:=,- only; "~"
#     is out, since a shell expands it after a ":" in an assignment) or the run is
#     refused;
#   - the output dir must be outside every git work tree (raw payloads carry
#     prompts, paths and ids, and are never committed), and has no ".."
#     component. A capture dir (<out>/<name>) is one
#     safe path component that does NOT EXIST yet (a reused dir, empty or not,
#     would mix two runs: the logger appends); it is reserved with one atomic mkdir
#     and rechecked outside git once created. <out> may hold any number of other
#     captures. A run that stops before its first launch removes every capture dir
#     it created (idc_undo_fresh), so a retry with the same name works.
#
# Launch status. Every launch helper returns the status of what it launched, and
# the capture's command.txt records it (rc: N):
#   idc_headless  the child's own exit status; 124 when the 180 s cap ended it
#                 (canary_run_capped: a portable watchdog, no timeout/gtimeout
#                 needed); 97 when the cwd cannot be entered;
#   idc_pty       ptyrun.py's exit table: 0 when ptyrun ended the session after the
#                 Stop line (the child then dies of the SIGHUP, by design), 124 when
#                 it had to end it at the cap, the child's own code when the child
#                 exited first (128+signal for a signal), 127 when it cannot be
#                 executed, 125 when the pty could not be set up; 97 as above; and 96
#                 when ptyrun reported 0 but fired.log has no Stop line (the child
#                 exited 0 before reaching a turn). 96 is not unique: a child can
#                 exit with it too, so command.txt's "no-stop:" line, not the number,
#                 says which it was.
# attendance.sh runs its arms through idc_arm, which records a failed arm; the
# summary marks it and the script exits 1 at the end (idc_exit_status).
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
# Events wired in every identity run: the registered four, which the summaries
# read, plus four more a session fires, which summarize.sh prints.
IDC_EVENTS="SessionStart UserPromptSubmit PreToolUse PostToolUse Stop SubagentStart SubagentStop SessionEnd"
# --dry-run: print the claude commands instead of running them.
IDC_DRY=0

idc_log() { printf '[identity] %s\n' "$*" >&2; }
idc_die() { printf '[identity] ERROR: %s\n' "$*" >&2; exit "${2:-1}"; }

# idc_val <argc> <option>: an option that takes a value needs one more argument.
# Call it as `idc_val "$#" "$1"` before reading "$2" and shifting two.
idc_val() { [ "$1" -ge 2 ] || idc_die "$2 needs a value (try --help)" 2; }

# idc_safe_path <path> <label>: paths end up inside hook command strings that a
# shell parses, so only a conservative character set is accepted. "~" is not in it:
# a shell expands it after a ":" in the CANARY_RESULTS_DIR=<dir> assignment of a hook
# command, so an accepted path would change under expansion.
idc_safe_path() {
  case "$1" in
    ''|*[!A-Za-z0-9._/@+:=,-]*)
      idc_die "$2 '$1' has characters outside A-Za-z0-9._/@+:=,- (it is spliced into shell-form hook commands)" ;;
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

# idc_prepare_out <dir>: absolute path without a ".." component, outside git,
# created private when it does not exist yet (an existing dir keeps its mode: it
# is the caller's, and may be shared). Sets OUT.
idc_prepare_out() {
  case "$1" in
    /*) : ;;
    *) idc_die "--out must be an absolute path (got '$1')" ;;
  esac
  canary_no_dotdot "$1" "--out" || exit 1
  idc_safe_path "$1" "--out"
  canary_require_outside_git "$1" "--out" || exit 1
  if [ ! -d "$1" ]; then
    mkdir -p -- "$1" || idc_die "cannot create $1"
    chmod 700 "$1" 2>/dev/null || true
  fi
  OUT="$(idc_abs_dir "$1")" || idc_die "cannot resolve $1"
  canary_require_outside_git "$OUT" "--out (resolved)" || exit 1
}

# idc_claude_version: "2.1.330" from `claude --version`.
idc_claude_version() { claude --version 2>/dev/null | awk '{print $1; exit}'; }

# idc_launch <cmd>...: run a command in the clean launch environment: env -i with
# HOME, PATH, USER, TERM ($IDC_TERM, default xterm) and DIRECTOR_DISABLE=1, and
# nothing else. Every launch of the identity scripts goes through here, so the
# mute cannot be left off one of them; idc_note records this same environment.
IDC_TERM=xterm
idc_launch() {
  env -i HOME="$HOME" PATH="$PATH" USER="${USER:-}" TERM="$IDC_TERM" DIRECTOR_DISABLE=1 "$@"
}

# idc_check_capture <name> <what>: <name> must be one safe path component, and
# nothing may exist at <out>/<name> (a dir, empty or not, readable or not, a file, a
# symlink). Creates nothing.
idc_check_capture() { canary_check_capture_dir "$OUT" "$1" "$2" || exit 1; }

# The capture dirs this run created. The lists are newline-separated: IDC_CREATED
# holds their names (an end-of-run summary covers only these, never a dir that was
# there before), IDC_FRESH their paths until the run launches into them
# (idc_launched) or finishes preparing them; idc_undo_fresh, from the caller's EXIT
# trap, removes what is still in it.
IDC_NL=$'\n'
IDC_CREATED="" IDC_FRESH=""

# idc_new_capture <name> <what>: reserve <out>/<name> with one atomic mkdir (private,
# rechecked outside git after creation), and register it.
idc_new_capture() {
  canary_make_capture_dir "$OUT" "$1" "$2" >/dev/null || exit 1
  IDC_CREATED="$IDC_CREATED$1$IDC_NL"
  IDC_FRESH="$IDC_FRESH$OUT/$1$IDC_NL"
}

# idc_created <name>: true when this run created capture dir <name>.
idc_created() { case "$IDC_NL$IDC_CREATED" in *"$IDC_NL$1$IDC_NL"*) return 0 ;; esac; return 1; }

# idc_launched <dir>: the run is about to launch into <dir> (or has finished
# preparing it): it is no longer removed when the run stops.
idc_launched() {
  local x keep=""
  while IFS= read -r x; do
    [ -n "$x" ] && [ "$x" != "$1" ] && keep="$keep$x$IDC_NL"
  done <<<"$IDC_FRESH"
  IDC_FRESH="$keep"
  return 0
}

# idc_undo_fresh: remove every dir this run created and has not launched into. The
# paths come from idc_new_capture (and m-project.sh's project dir), each made by an
# atomic mkdir of this process a moment ago; a path that is not a real directory any
# more (a symlink, say) is left alone.
idc_undo_fresh() {
  local x
  while IFS= read -r x; do
    case "$x" in /?*) : ;; *) continue ;; esac
    if [ -d "$x" ] && [ ! -L "$x" ]; then
      rm -rf -- "$x"
      idc_log "removed $x: the run stopped before its first launch"
    fi
  done <<<"$IDC_FRESH"
  IDC_FRESH=""
}

# idc_arm <helper> <arm> <args...>: run a launch helper (idc_headless, idc_pty) for
# <arm> and record a nonzero status in IDC_FAILED ("<arm>:<status>", one per line);
# the script goes on with its other arms.
IDC_FAILED=""
idc_arm() {
  local rc
  "$@"
  rc=$?
  [ "$rc" -eq 0 ] || IDC_FAILED="$IDC_FAILED$2:$rc$IDC_NL"
  return 0
}

# idc_arm_failed <arm>: true when <arm> is in IDC_FAILED; prints its status.
idc_arm_failed() {
  local x
  while IFS= read -r x; do
    if [ -n "$x" ] && [ "${x%%:*}" = "$1" ]; then printf '%s' "${x#*:}"; return 0; fi
  done <<<"$IDC_FAILED"
  return 1
}

# idc_failed_list: IDC_FAILED on one line ("arm:status arm:status").
idc_failed_list() { printf '%s' "$IDC_FAILED" | tr '\n' ' ' | sed 's/ $//'; }

# idc_exit_status: the end of a row script: exit 1, naming the arms, when a launch
# failed; otherwise exit 0.
idc_exit_status() {
  if [ -n "$IDC_FAILED" ]; then
    idc_log "launch failed for: $(idc_failed_list) (arm:status; see the summary and each command.txt)"
    exit 1
  fi
  exit 0
}

# idc_preflight <arm>...: check every capture dir a script is about to use, before
# the first live run, so a reused --out is refused before it costs a turn.
idc_preflight() {
  local a
  for a in "$@"; do idc_check_capture "$a" "arm"; done
}

# idc_settings <results-dir>: the --settings JSON wiring IDC_EVENTS to the logger.
# The command strings are parsed by a shell: the logger's dir and the results dir
# are spliced in unquoted, so both must be plain paths (idc_safe_path dies
# otherwise). Call it as s="$(idc_settings "$d")" || exit 1, never inline in an
# argument, so a refusal stops the script instead of passing an empty --settings.
idc_settings() {
  idc_safe_path "$HOOKS_DIR" "hooks dir"
  idc_safe_path "$1" "results dir"
  jq -cn --arg d "$1" --arg l "$HOOKS_DIR/logger.sh" --arg evs "$IDC_EVENTS" '
    ($evs | split(" "))
    | map({key: ., value: [{hooks: [{type: "command",
        command: ("CANARY_RESULTS_DIR=" + $d + " " + $l + " " + .)}]}]})
    | {hooks: from_entries}'
}

# idc_note <results-dir> <cwd> <mode> <args...>: write command.txt (the part
# written before the run; the run appends rc). The command line is the launch
# environment of idc_launch, with this run's TERM.
idc_note() {
  local d="$1" cwd="$2" mode="$3"
  shift 3
  {
    printf 'claude_version: %s\n' "$CLAUDE_VERSION"
    printf 'mode: %s\n' "$mode"
    printf 'cwd: %s\n' "$cwd"
    printf 'command: env -i HOME=$HOME PATH=$PATH USER=$USER TERM=%s DIRECTOR_DISABLE=1 claude' "$IDC_TERM"
    printf ' %q' "$@"
    printf ' --settings <hooks -> %s>\n' "$d"
  } >"$d/command.txt"
}

# idc_headless <arm> <cwd> <claude args...>: a print-mode run (stdin closed, 180 s
# cap). Output:
# <out>/<arm>/{command.txt,stdout.txt,stderr.txt,...}. The capture dir must not exist
# (refused even under --dry-run). Returns the status of the launch: see the header.
idc_headless() {
  local arm="$1" cwd="$2" d rc settings cap=180
  shift 2
  idc_check_capture "$arm" "arm"
  d="$OUT/$arm"
  settings="$(idc_settings "$d")" || exit 1
  if [ "$IDC_DRY" = 1 ]; then
    printf 'dry-run: %s (cd %s) env -i HOME PATH USER TERM DIRECTOR_DISABLE=1 claude' "$arm" "$cwd"; printf ' %q' "$@"; printf ' --settings <hooks -> %s>\n' "$d"
    return 0
  fi
  idc_new_capture "$arm" "arm"
  idc_note "$d" "$cwd" print "$@"
  idc_log "run $arm (print mode, cwd $cwd, cap ${cap}s)"
  idc_launched "$d"
  (
    CDPATH= cd -- "$cwd" || exit 97
    canary_run_capped "$cap" idc_launch claude "$@" --settings "$settings"
  ) </dev/null >"$d/stdout.txt" 2>"$d/stderr.txt"
  rc=$?
  printf 'rc: %s\n' "$rc" >>"$d/command.txt"
  [ "$rc" = 124 ] && printf 'cap: the %ss watchdog ended the run\n' "$cap" >>"$d/command.txt"
  return "$rc"
}

# idc_pty <arm> <cwd> <max-seconds> <claude args...>: an interactive run on a
# fresh pty with no keystrokes (ptyrun.py). It ends 6 s after the first Stop line of
# fired.log ("<ts> Stop" or "<ts> Stop <pid>"), or at the cap. The capture dir must not exist (refused even under
# --dry-run). Returns ptyrun's exit status (header: 0 after a Stop, 124 at the cap,
# the child's own code, 127, 125), except that a 0 with no Stop line in fired.log
# (the child exited 0 on its own before reaching a turn: ptyrun cannot tell that
# from a match) becomes 96, with a "no-stop:" line in command.txt.
idc_pty() {
  local arm="$1" cwd="$2" max="$3" d rc settings
  shift 3
  idc_check_capture "$arm" "arm"
  d="$OUT/$arm"
  settings="$(idc_settings "$d")" || exit 1
  if [ "$IDC_DRY" = 1 ]; then
    printf 'dry-run: %s (cd %s) env -i HOME PATH USER TERM DIRECTOR_DISABLE=1 ptyrun claude' "$arm" "$cwd"; printf ' %q' "$@"; printf ' --settings <hooks -> %s>\n' "$d"
    return 0
  fi
  idc_new_capture "$arm" "arm"
  idc_note "$d" "$cwd" interactive-pty "$@"
  idc_log "run $arm (interactive on a pty, cwd $cwd, cap ${max}s)"
  idc_launched "$d"
  (
    CDPATH= cd -- "$cwd" || exit 97
    idc_launch python3 -I "$IDC_DIR/ptyrun.py" --wait-for "$d/fired.log" '^[^ ]+ Stop( |$)' 6 "$max" -- \
      claude "$@" --settings "$settings"
  ) </dev/null >"$d/pty.raw" 2>"$d/pty.err"
  rc=$?
  # ptyrun returns the child's own status when the child exits before the
  # --wait-for match, so a 0 can mean "exited 0 without a turn". Every other path
  # already ends non-zero (the cap, a non-zero child exit, a match implies a Stop).
  if [ "$rc" -eq 0 ] && ! grep -Eq -- '^[^ ]+ Stop( |$)' "$d/fired.log" 2>/dev/null; then
    rc=96
    printf 'no-stop: the interactive run exited 0 without reaching Stop (no Stop line in fired.log)\n' >>"$d/command.txt"
  fi
  printf 'rc: %s\n' "$rc" >>"$d/command.txt"
  printf 'ptyrun: %s\n' "$(tr '\n' ' ' <"$d/pty.err")" >>"$d/command.txt"
  return "$rc"
}

# The prompt of the attendance arms: one Bash call that prints the session id and
# the two attendance variables as the Bash tool's shell sees them, then a one-word
# reply. The $VARs are for Claude Code's Bash tool shell to expand, not for this
# script.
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
  idc_undo_fresh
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
