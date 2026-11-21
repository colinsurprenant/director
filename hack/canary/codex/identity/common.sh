#!/usr/bin/env bash
# common.sh — helpers for the Codex identity scripts. Sourced, never run.
#
# The identity runs answer the scripted rows of the identity spec's canary table
# (CX-A to CX-E, CX-G's exec arm) with the repo's own logging hook,
# hooks/logger.sh: per firing it saves the payload, the six allowlisted
# environment variables and, because the hook command carries --line1, a RAW copy
# of rollout line 1 taken at hook time (see the logger's header). Raw means raw:
# line 1 can hold instructions and account data. The output dir must be outside
# every git work tree, and the sanitizer runs before anything is committed.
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
#     capture dir (<out>/<name>) is one safe path component, new or empty (a
#     reused dir would mix two runs: the logger appends), and is rechecked
#     outside git once created. <out> may hold any number of other captures.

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

# cdx_safe_path <path> <label>: paths end up inside a hooks.json command string.
cdx_safe_path() {
  case "$1" in
    ''|*[!A-Za-z0-9._/@+:=,~-]*)
      cdx_die "$2 '$1' has characters outside A-Za-z0-9._/@+:=,~- (it is spliced into a hook command string)" ;;
  esac
}

cdx_abs_dir() { CDPATH= cd -- "$1" 2>/dev/null && pwd -P; }

cdx_need() {
  local c
  for c in "$@"; do canary_have "$c" || cdx_die "needs '$c' on PATH"; done
}

# cdx_prepare_out <dir>: absolute without a ".." component, outside git, created,
# private; sets CDX_OUT.
cdx_prepare_out() {
  case "$1" in
    /*) : ;;
    *) cdx_die "--out must be an absolute path (got '$1')" ;;
  esac
  canary_no_dotdot "$1" "--out" || exit 1
  cdx_safe_path "$1" "--out"
  canary_require_outside_git "$1" "--out" || exit 1
  mkdir -p -- "$1" || cdx_die "cannot create $1"
  chmod 700 "$1" 2>/dev/null || true
  CDX_OUT="$(cdx_abs_dir "$1")" || cdx_die "cannot resolve $1"
  canary_require_outside_git "$CDX_OUT" "--out (resolved)" || exit 1
}

# cdx_check_capture <name> <what>: <name> must be one safe path component, and
# <out>/<name> a new or empty dir (not a symlink). Creates nothing.
cdx_check_capture() { canary_check_capture_dir "$CDX_OUT" "$1" "$2" || exit 1; }

# cdx_new_capture <name> <what>: create <out>/<name> (private, rechecked outside
# git after creation).
cdx_new_capture() { canary_make_capture_dir "$CDX_OUT" "$1" "$2" >/dev/null || exit 1; }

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

# cdx_cleanup: the trap body. Never leaves the scratch home behind.
cdx_cleanup() {
  local rc=$? note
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
# exec also reads stdin: an inherited open stdin would stall it), 300 s cap. The
# capture dir <out>/<arm> must be new or empty (refused even under --dry-run).
cdx_run() {
  local arm="$1" cwd="$2" d rc to=()
  shift 2
  cdx_check_capture "$arm" "capture"
  d="$CDX_OUT/$arm"
  if [ "$CDX_DRY" = 1 ]; then
    printf 'dry-run: (cd %s) env -i HOME PATH USER TERM=xterm DIRECTOR_DISABLE=1 CODEX_HOME=<scratch> CANARY_RESULTS_DIR=%s codex' "$cwd" "$d"; printf ' %q' "$@"; printf '\n'
    return 0
  fi
  cdx_new_capture "$arm" "capture"
  cdx_note "$d" "$cwd" xterm "$@"
  if canary_have timeout; then to=(timeout 300); elif canary_have gtimeout; then to=(gtimeout 300); fi
  cdx_log "run $arm (cwd $cwd)"
  (
    CDPATH= cd -- "$cwd" || exit 97
    cdx_launch xterm "$d" ${to[@]+"${to[@]}"} codex "$@"
  ) </dev/null >"$d/stdout.txt" 2>"$d/stderr.txt"
  rc=$?
  printf 'rc: %s\n' "$rc" >>"$d/command.txt"
  return 0
}

# cdx_rollout_id <file>: the thread id a rollout file name ends with.
cdx_rollout_id() {
  local b="${1##*/}"
  b="${b%.jsonl}"
  printf '%s' "${b: -36}"
}

# cdx_hook_thread <arm-dir>: the rollout-file thread id named by the first
# SessionStart payload's transcript_path (first by <n>, then pid); falls back to
# its session_id.
cdx_hook_thread() {
  local f tp
  f="$(canary_nth_payload "$1" SessionStart 1)"
  [ -n "$f" ] || return 0
  tp="$(jq -r '.transcript_path // empty' "$f" 2>/dev/null)"
  if [ -n "$tp" ]; then cdx_rollout_id "$tp"; else jq -r '.session_id // empty' "$f"; fi
}

# cdx_interactive <arm> <cwd> <codex args...>: an interactive run in the
# foreground of the caller's terminal (a person types). Hooks log to <out>/<arm>,
# which must be new or empty (refused even under --dry-run).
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
  (
    CDPATH= cd -- "$cwd" || exit 97
    cdx_launch "$term" "$d" codex "$@"
  )
  rc=$?
  printf 'rc: %s\n' "$rc" >>"$d/command.txt"
  return 0
}
