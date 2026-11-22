#!/usr/bin/env bash
# common.sh — helpers for the Codex identity scripts. Sourced, never run.
#
# The identity runs answer the scripted rows of the identity spec's canary table
# (CX-A to CX-E, CX-G's exec arm) with the repo's own logging hook,
# hooks/logger.sh: per firing it saves the payload, the six allowlisted
# environment variables and, because the hook command carries --line1, a RAW copy
# of rollout line 1 taken at hook time (see the logger's header). Raw means raw:
# line 1 can hold instructions and account data. The output dir must be outside
# every git work tree, and a capture is never committed.
#
# Isolation of every run:
#   - a scratch CODEX_HOME (mktemp -d) holding a 0600 copy of the real auth.json,
#     a hooks.json wired to the logger, and a config.toml (model, effort, the
#     scratch workspace marked trusted). The real ~/.codex is only read (auth.json),
#     never written, and nothing is ever copied back;
#   - env -i with HOME, PATH, USER, TERM, DIRECTOR_DISABLE=1, CODEX_HOME and
#     CANARY_RESULTS_DIR (cdx_launch, the one place a launch environment is
#     built: every run and interactive launch goes through it). The one
#     exception is m-service.sh's service and client, where DIRECTOR_DISABLE is a
#     variable under test and is set per arm;
#   - hook trust bypassed with --dangerously-bypass-hook-trust, the way
#     codex/probe.sh does (its header explains why that is safe here: the only
#     hooks in the scratch home are the logger). The trust gate itself is not
#     under test. If a harness refuses the flag, run the script from a shell
#     that allows it, or trust the hooks in-product once in the scratch home.
#   - an EXIT/INT/TERM/HUP trap compares the auth copy with the real file
#     (reporting any difference, which can happen when codex rotates a token),
#     then removes the scratch home.
#   - the output dir has no ".." component and is outside every git work tree. A
#     capture dir (<out>/<name>) is one safe path component that does NOT EXIST yet
#     (a reused dir, empty or not, would mix two runs: the logger appends); it is
#     reserved with one atomic mkdir and rechecked outside git once created. <out>
#     may hold any number of other captures. A run that stops before its first
#     launch removes every capture dir it created (cdx_undo_fresh), so a retry with
#     the same name works.
#   - paths spliced into a hook command string come from cdx_safe_path's charset
#     (A-Za-z0-9._/@+:=,- only: "~" is out, since a shell expands it after a ":"
#     in an assignment).
#
# Launch status. Every launch helper returns the status of what it launched, and the
# capture's command.txt records it (rc: N):
#   cdx_run          the child's own exit status; 124 when the 300 s cap ended it
#                    (canary_run_capped: a portable watchdog, no timeout/gtimeout
#                    needed; CDX_RUN_CAP shortens it for tests); 97 when the cwd
#                    cannot be entered;
#   cdx_interactive  the child's own exit status: a person ends that session, so
#                    its callers record the status and never fail on it.
# A row script runs its arms through cdx_arm, which records a failed arm; the summary
# marks it and the script exits 1 at the end (cdx_exit_status).

[ -n "${CDX_COMMON_LOADED:-}" ] && return 0
CDX_COMMON_LOADED=1
unset CDPATH

CDX_DIR="$(CDPATH= cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)"
CANARY_DIR="$(CDPATH= cd -- "$CDX_DIR/../.." && pwd)"
HOOKS_DIR="$(CDPATH= cd -- "$CDX_DIR/../hooks" && pwd)"
# shellcheck source=../../lib.sh
. "$CANARY_DIR/lib.sh"

# Every event Codex 0.161 can fire as a hook.
CDX_EVENTS="SessionStart UserPromptSubmit PreToolUse PermissionRequest PostToolUse PreCompact PostCompact SubagentStart SubagentStop Stop SessionEnd"
CDX_BYPASS="--dangerously-bypass-hook-trust"

CDX_HOME_DIR="" CDX_WS="" CDX_OUT="" CDX_REAL_AUTH="${HOME}/.codex/auth.json"
# --dry-run: set everything up (scratch home, hooks, flag checks), print the codex
# commands instead of running them, clean up.
CDX_DRY=0

cdx_log() { printf '[identity] %s\n' "$*" >&2; }
cdx_die() { printf '[identity] ERROR: %s\n' "$*" >&2; exit "${2:-1}"; }

# cdx_val <argc> <option>: an option that takes a value needs one more argument.
# Call it as `cdx_val "$#" "$1"` before reading "$2" and shifting two.
cdx_val() { [ "$1" -ge 2 ] || cdx_die "$2 needs a value (try --help)" 2; }

# cdx_safe_path <path> <label>: paths end up inside a hooks.json command string. "~"
# is not accepted: a shell expands it after a ":" in an assignment.
cdx_safe_path() {
  case "$1" in
    ''|*[!A-Za-z0-9._/@+:=,-]*)
      cdx_die "$2 '$1' has characters outside A-Za-z0-9._/@+:=,- (it is spliced into a hook command string)" ;;
  esac
}

cdx_abs_dir() { CDPATH= cd -- "$1" 2>/dev/null && pwd -P; }

cdx_need() {
  local c
  for c in "$@"; do canary_have "$c" || cdx_die "needs '$c' on PATH"; done
}

# cdx_prepare_out <dir>: absolute without a ".." component, outside git, created,
# private when it does not exist yet (an existing dir keeps its mode: it is the
# caller's, and may be shared); sets CDX_OUT.
cdx_prepare_out() {
  case "$1" in
    /*) : ;;
    *) cdx_die "--out must be an absolute path (got '$1')" ;;
  esac
  canary_no_dotdot "$1" "--out" || exit 1
  cdx_safe_path "$1" "--out"
  canary_require_outside_git "$1" "--out" || exit 1
  if [ ! -d "$1" ]; then
    mkdir -p -- "$1" || cdx_die "cannot create $1"
    chmod 700 "$1" 2>/dev/null || true
  fi
  CDX_OUT="$(cdx_abs_dir "$1")" || cdx_die "cannot resolve $1"
  canary_require_outside_git "$CDX_OUT" "--out (resolved)" || exit 1
}

# cdx_check_capture <name> <what>: <name> must be one safe path component, and
# nothing may exist at <out>/<name> (a dir, empty or not, readable or not, a file, a
# symlink). Creates nothing.
cdx_check_capture() { canary_check_capture_dir "$CDX_OUT" "$1" "$2" || exit 1; }

# The capture dirs this run created. The lists are newline-separated: CDX_CREATED
# holds their names in creation order (an end-of-run summary covers only these, never
# a dir that was there before), CDX_FRESH their paths until the run launches into
# them (cdx_launched); cdx_undo_fresh, from the EXIT trap, removes what is still in it.
CDX_NL=$'\n'
CDX_CREATED="" CDX_FRESH=""

# cdx_new_capture <name> <what>: reserve <out>/<name> with one atomic mkdir (private,
# rechecked outside git after creation), and register it.
cdx_new_capture() {
  canary_make_capture_dir "$CDX_OUT" "$1" "$2" >/dev/null || exit 1
  CDX_CREATED="$CDX_CREATED$1$CDX_NL"
  CDX_FRESH="$CDX_FRESH$CDX_OUT/$1$CDX_NL"
}

# cdx_created <name>: true when this run created capture dir <name>.
cdx_created() { case "$CDX_NL$CDX_CREATED" in *"$CDX_NL$1$CDX_NL"*) return 0 ;; esac; return 1; }

# cdx_launched <dir>: the run is about to launch into <dir>: it is no longer removed
# when the run stops.
cdx_launched() {
  local x keep=""
  while IFS= read -r x; do
    [ -n "$x" ] && [ "$x" != "$1" ] && keep="$keep$x$CDX_NL"
  done <<<"$CDX_FRESH"
  CDX_FRESH="$keep"
  return 0
}

# cdx_undo_fresh: remove every capture dir this run created and has not launched
# into (each made by an atomic mkdir of this process a moment ago; a path that is not
# a real directory any more, a symlink say, is left alone).
cdx_undo_fresh() {
  local x
  while IFS= read -r x; do
    case "$x" in /?*) : ;; *) continue ;; esac
    if [ -d "$x" ] && [ ! -L "$x" ]; then
      rm -rf -- "$x"
      cdx_log "removed $x: the run stopped before its first launch"
    fi
  done <<<"$CDX_FRESH"
  CDX_FRESH=""
}

# cdx_arm <helper> <arm> <args...>: run a launch helper (cdx_run) for <arm> and record
# a nonzero status in CDX_FAILED ("<arm>:<status>", one per line); the script goes on.
CDX_FAILED=""
cdx_arm() {
  local rc
  "$@"
  rc=$?
  [ "$rc" -eq 0 ] || CDX_FAILED="$CDX_FAILED$2:$rc$CDX_NL"
  return 0
}

# cdx_arm_failed <arm>: true when <arm> is in CDX_FAILED; prints its status.
cdx_arm_failed() {
  local x
  while IFS= read -r x; do
    if [ -n "$x" ] && [ "${x%%:*}" = "$1" ]; then printf '%s' "${x#*:}"; return 0; fi
  done <<<"$CDX_FAILED"
  return 1
}

# cdx_failed_list: CDX_FAILED on one line ("arm:status arm:status").
cdx_failed_list() { printf '%s' "$CDX_FAILED" | tr '\n' ' ' | sed 's/ $//'; }

# cdx_exit_status: the end of a script: exit 1, naming the arms, when a launch failed;
# otherwise exit 0.
cdx_exit_status() {
  if [ -n "$CDX_FAILED" ]; then
    cdx_log "launch failed for: $(cdx_failed_list) (arm:status; see the summary and each command.txt)"
    exit 1
  fi
  exit 0
}

# cdx_preflight <name>...: check every capture dir a script is about to use,
# before the scratch home is made and before the first run.
cdx_preflight() {
  local a
  for a in "$@"; do cdx_check_capture "$a" "capture"; done
}

# cdx_own_tmp <path> <prefix> [<tmpdir>]: true when <path> is a direct child of
# the (symlink-resolved) temp dir named <prefix>.XXXXXX, which is what mktemp -d
# made. Only such paths are ever removed.
cdx_own_tmp() {
  local parent tmp
  parent="$(CDPATH= cd -- "$(dirname -- "$1")" 2>/dev/null && pwd -P)" || return 1
  tmp="$(CDPATH= cd -- "${3:-${TMPDIR:-/tmp}}" 2>/dev/null && pwd -P)" || return 1
  case "${1##*/}" in
    "$2".*) [ "$parent" = "$tmp" ] ;;
    *) return 1 ;;
  esac
}

# cdx_cleanup: the trap body. Never leaves the scratch home behind, and removes the
# capture dirs a run made but never launched into.
cdx_cleanup() {
  local rc=$? note
  cdx_undo_fresh
  if [ -n "$CDX_HOME_DIR" ] && [ -d "$CDX_HOME_DIR" ]; then
    if [ -f "$CDX_HOME_DIR/auth.json" ] && [ -f "$CDX_REAL_AUTH" ]; then
      if cmp -s "$CDX_REAL_AUTH" "$CDX_HOME_DIR/auth.json"; then
        note="auth copy identical to the real auth.json at exit"
      else
        note="auth copy DIFFERS from the real auth.json at exit (codex rotated the token in the copy; the real file was not touched and nothing is copied back)"
      fi
      cdx_log "$note"
      # a dry run launched nothing, so it leaves no note in --out
      if [ "$CDX_DRY" != 1 ] && [ -n "$CDX_OUT" ] && [ -d "$CDX_OUT" ] && canary_plain_target "$CDX_OUT/auth-check.txt" "auth check file"; then
        printf '%s\n' "$note" >>"$CDX_OUT/auth-check.txt"
      fi
    fi
    if cdx_own_tmp "$CDX_HOME_DIR" canary-codex-identity-home; then
      rm -rf -- "$CDX_HOME_DIR"
    else
      cdx_log "refusing to remove unexpected scratch home $CDX_HOME_DIR"
    fi
  fi
  if [ -n "$CDX_WS" ]; then
    if cdx_own_tmp "$CDX_WS" canary-codex-identity-ws; then
      rm -rf -- "$CDX_WS"
    else
      cdx_log "refusing to remove unexpected workspace path $CDX_WS"
    fi
  fi
  return "$rc"
}

# cdx_render_hooks <file>: hooks.json wiring every event to the logger, with the
# --line1 argument. The command strings are parsed by a shell, so the logger's dir
# must be a plain path.
cdx_render_hooks() {
  cdx_safe_path "$HOOKS_DIR" "hooks dir"
  jq -n --arg l "$HOOKS_DIR/logger.sh" --arg evs "$CDX_EVENTS" '
    ($evs | split(" "))
    | map({key: ., value: [{matcher: "", hooks: [{type: "command",
        command: ($l + " " + . + " --line1")}]}]})
    | {hooks: from_entries}' >"$1"
}

# cdx_make_home <model> <effort>: create the scratch CODEX_HOME and the scratch
# workspace (a one-commit git repo, as probe.sh makes). Sets CDX_HOME_DIR, CDX_WS.
cdx_make_home() {
  local model="$1" effort="$2"
  cdx_safe_path "$HOOKS_DIR" "hooks dir"
  [ -f "$CDX_REAL_AUTH" ] || cdx_die "no $CDX_REAL_AUTH to copy into the scratch home (run: codex login)" 2
  CDX_HOME_DIR="$(mktemp -d "${TMPDIR:-/tmp}/canary-codex-identity-home.XXXXXX")" || cdx_die "mktemp failed"
  chmod 700 "$CDX_HOME_DIR"
  CDX_HOME_DIR="$(cdx_abs_dir "$CDX_HOME_DIR")" || cdx_die "cannot resolve the scratch home"
  CDX_WS="$(mktemp -d "${TMPDIR:-/tmp}/canary-codex-identity-ws.XXXXXX")" || cdx_die "mktemp failed"
  CDX_WS="$(cdx_abs_dir "$CDX_WS")" || cdx_die "cannot resolve the scratch workspace"
  canary_require_outside_git "$CDX_HOME_DIR" "scratch CODEX_HOME" || exit 1
  canary_require_outside_git "$CDX_WS" "scratch workspace" || exit 1
  ( umask 077 && cp -- "$CDX_REAL_AUTH" "$CDX_HOME_DIR/auth.json" ) || cdx_die "cannot copy auth.json"
  chmod 600 "$CDX_HOME_DIR/auth.json"
  cdx_render_hooks "$CDX_HOME_DIR/hooks.json" || cdx_die "cannot render hooks.json"
  cat >"$CDX_HOME_DIR/config.toml" <<TOML
model = "$model"
model_reasoning_effort = "$effort"

[projects."$CDX_WS"]
trust_level = "trusted"
TOML
  (
    cd -- "$CDX_WS" || exit 1
    canary_scratch_git init -q . &&
    printf '# Canary workspace\n' >README.md &&
    canary_scratch_git add README.md &&
    canary_scratch_git commit -q -m "canary: initial commit"
  ) || cdx_die "cannot initialise the scratch workspace repo"
}

# cdx_check_flags: every subcommand the scripts use must still accept the bypass
# flag. Help text is captured and matched with case (not piped into grep -q, which
# can SIGPIPE codex under pipefail).
cdx_check_flags() {
  local sub h
  for sub in "exec" "exec resume" "exec fork" "resume" "fork"; do
    # shellcheck disable=SC2086
    h="$(codex $sub --help 2>&1 || true)"
    case "$h" in
      *dangerously-bypass-hook-trust*) : ;;
      *) cdx_die "'codex $sub' lacks $CDX_BYPASS in this codex version; trust the canary hooks in-product in the scratch home instead" ;;
    esac
  done
}

# cdx_launch <term> <results-dir> <cmd>...: run a command in the clean launch
# environment: env -i with HOME, PATH, USER, TERM, DIRECTOR_DISABLE=1, CODEX_HOME
# (the scratch home) and CANARY_RESULTS_DIR, and nothing else. cdx_run and
# cdx_interactive both go through here, so the mute cannot be left off one of them;
# cdx_note records this same environment.
cdx_launch() {
  local term="$1" res="$2"
  shift 2
  env -i HOME="$HOME" PATH="$PATH" USER="${USER:-}" TERM="$term" DIRECTOR_DISABLE=1 \
    CODEX_HOME="$CDX_HOME_DIR" CANARY_RESULTS_DIR="$res" "$@"
}

# cdx_note <arm-dir> <cwd> <term> <args...>: command.txt, before the run.
cdx_note() {
  local d="$1" cwd="$2" term="$3"
  shift 3
  {
    printf 'codex_version: %s\n' "$CODEX_VERSION"
    printf 'cwd: %s\n' "$cwd"
    printf 'command: env -i HOME=$HOME PATH=$PATH USER=$USER TERM=%s DIRECTOR_DISABLE=1 CODEX_HOME=<scratch> CANARY_RESULTS_DIR=%s codex' "$term" "$d"
    printf ' %q' "$@"
    printf '\n'
  } >"$d/command.txt"
}

# cdx_run <arm> <cwd> <codex args...>: a non-interactive run, stdin closed (codex
# exec also reads stdin: an inherited open stdin would stall it), 300 s cap
# (CDX_RUN_CAP seconds if set). The capture dir <out>/<arm> must not exist (refused
# even under --dry-run). Returns the status of the launch: see the header.
cdx_run() {
  local arm="$1" cwd="$2" d rc cap="${CDX_RUN_CAP:-300}"
  shift 2
  case "$cap" in ''|*[!0-9]*) cdx_die "CDX_RUN_CAP '$cap' is not a number of seconds" 2 ;; esac
  cdx_check_capture "$arm" "capture"
  d="$CDX_OUT/$arm"
  if [ "$CDX_DRY" = 1 ]; then
    printf 'dry-run: (cd %s) env -i HOME PATH USER TERM=xterm DIRECTOR_DISABLE=1 CODEX_HOME=<scratch> CANARY_RESULTS_DIR=%s codex' "$cwd" "$d"; printf ' %q' "$@"; printf '\n'
    return 0
  fi
  cdx_new_capture "$arm" "capture"
  cdx_note "$d" "$cwd" xterm "$@"
  cdx_log "run $arm (cwd $cwd, cap ${cap}s)"
  cdx_launched "$d"
  (
    CDPATH= cd -- "$cwd" || exit 97
    canary_run_capped "$cap" cdx_launch xterm "$d" codex "$@"
  ) </dev/null >"$d/stdout.txt" 2>"$d/stderr.txt"
  rc=$?
  printf 'rc: %s\n' "$rc" >>"$d/command.txt"
  [ "$rc" = 124 ] && printf 'cap: the %ss watchdog ended the run\n' "$cap" >>"$d/command.txt"
  return "$rc"
}

# cdx_rollout_id <file>: the thread id a rollout file name ends with.
cdx_rollout_id() {
  local b="${1##*/}"
  b="${b%.jsonl}"
  printf '%s' "${b: -36}"
}

# cdx_hook_thread <arm-dir>: the rollout-file thread id named by the transcript_path
# of the payload of the FIRST SessionStart fired.log line (attached by name,
# canary_firing_payload); falls back to its session_id.
cdx_hook_thread() {
  local f tp
  f="$(canary_firing_payload "$1" SessionStart 1)"
  [ -n "$f" ] || return 0
  tp="$(jq -r '.transcript_path // empty' "$f" 2>/dev/null)"
  if [ -n "$tp" ]; then cdx_rollout_id "$tp"; else jq -r '.session_id // empty' "$f"; fi
}

# cdx_interactive <arm> <cwd> <codex args...>: an interactive run in the
# foreground of the caller's terminal (a person types). Hooks log to <out>/<arm>,
# which must not exist (refused even under --dry-run). Returns Codex's own exit
# status, recorded as rc: N in command.txt; the person ended the session, so the
# callers (m-session.sh, m-service.sh) record it and never fail on it.
cdx_interactive() {
  local arm="$1" cwd="$2" d rc term="${TERM:-xterm}"
  shift 2
  cdx_check_capture "$arm" "capture"
  d="$CDX_OUT/$arm"
  if [ "$CDX_DRY" = 1 ]; then
    printf 'dry-run: (cd %s) env -i HOME PATH USER TERM=%s DIRECTOR_DISABLE=1 CODEX_HOME=<scratch> CANARY_RESULTS_DIR=%s codex' "$cwd" "$term" "$d"; printf ' %q' "$@"; printf '\n'
    return 0
  fi
  cdx_new_capture "$arm" "capture"
  cdx_note "$d" "$cwd" "$term" "$@"
  cdx_log "start $arm (interactive, cwd $cwd): exit Codex when done"
  cdx_launched "$d"
  # A ^C meant for the session is the person's: the caller records the status and goes on.
  trap ':' INT
  (
    CDPATH= cd -- "$cwd" || exit 97
    cdx_launch "$term" "$d" codex "$@"
  )
  rc=$?
  trap 'exit 130' INT
  printf 'rc: %s\n' "$rc" >>"$d/command.txt"
  return "$rc"
}
