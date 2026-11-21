#!/usr/bin/env bash
# capture.sh: run the Copilot CLI once and capture what its hooks see.
#
# This is the run script of the Copilot identity canary (the 2026-11-13 runs in
# findings/identity-20261113-v1.0.111/, reconstructed). It is NOT a probe.sh
# module: it has no --dry-run verdicts, no turns, no findings/run-* dir and no
# last-tested.json entry. It answers identity questions (which session id does a
# hook payload carry, what does the hook environment hold, what does a subagent's
# hook say) by recording raw captures that you then sanitize and read.
#
# What one run captures, into OUTDIR:
#   hooks.json                         the hooks file the run used
#   command.txt                        the command line (placeholders for scratch paths)
#                                      and, last, "rc=<exit status>"
#   stdout.txt  stderr.txt             Copilot's output
#   fired.log                          "<ISO-UTC-seconds> <Event>", firing order
#   payload.<Event>.<n>.<pid>.json     each hook's raw payload
#   env.<Event>.<n>.<pid>.txt          the six allowlisted variables (set NAME=<value> /
#                                      unset NAME); see hooks/logger.sh
#   envnames.<Event>.<n>.<pid>.txt     the sorted variable names of the hook environment
# These are RAW captures: payloads hold prompts, paths and ids. They never go in a
# git work tree (this script refuses an OUTDIR in one); sanitize them with
# hack/canary/sanitize.sh and check the result with hack/canary/leakcheck.sh before
# anything is committed.
#
# Isolation: a scratch COPILOT_HOME holding only hooks/canary.json (PascalCase event
# names, the file shape Director installs, internal/install/copilot.go), a scratch
# workspace, both from mktemp -d and removed on exit; a clean environment (env -i
# with HOME, PATH, USER, TERM and DIRECTOR_DISABLE=1, so no Director hook of the
# user can fire); no credential is copied (the run authenticates the way your login
# does, through HOME). The user's own Copilot home is never read or written here.
#
# Usage:
#   capture.sh [--keep] [--dry-run] OUTDIR [copilot args...]
#     OUTDIR  a new (or empty) directory outside any git work tree
#     --keep      keep the scratch COPILOT_HOME and workspace
#     --dry-run   set everything up, print the command it would run, run nothing
#   Examples (RAWROOT is a plain directory of yours, outside any repository):
#     capture.sh "$RAWROOT/cp-startup" -p 'Run exactly this shell command: echo hello' \
#         --allow-tool='shell(echo:*)' --model auto
#     capture.sh "$RAWROOT/cp-name" -p 'Run: echo hi' --allow-tool='shell(echo:*)' -n some-name
#
# Environment:
#   COPILOT_BIN                  the copilot binary (default: copilot on PATH)
#   CANARY_COPILOT_EVENTS        space-separated events to wire (default: SessionStart
#                                UserPromptSubmit PreToolUse PostToolUse Stop
#                                SubagentStart SubagentStop SessionEnd)
#   CANARY_COPILOT_TIMEOUT       seconds before the run is cut off (default 240; needs
#                                timeout or gtimeout on PATH, else no limit)
#
# Exit codes: 0 the run happened (Copilot's own status is rc= in command.txt),
# 1 setup or operational error, 2 usage.

set -euo pipefail
unset CDPATH

SELF_DIR="$(CDPATH='' cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd -P)"
LOGGER="$SELF_DIR/hooks/logger.sh"

die() { printf 'capture.sh: %s\n' "$*" >&2; exit "${2:-1}"; }
log() { printf 'capture.sh: %s\n' "$*" >&2; }

usage() { sed -n '2,/^$/p' "${BASH_SOURCE[0]}" | sed 's/^# \{0,1\}//' >&2; exit 2; }

# in_git_worktree <dir>: true (0) when <dir>, symlinks resolved, is inside a git
# work tree, or when that cannot be told; false (1) only when it provably is not.
# <dir> need not exist yet: the nearest existing ancestor is checked. Two tests, either
# is enough: a .git entry (directory or gitfile) in the dir or an ancestor, and git's
# own answer with GIT_* variables removed.
in_git_worktree() {
  local probe="$1" dir out
  while [ ! -d "$probe" ]; do
    case "$probe" in /|.|'') return 0 ;; esac
    probe="$(dirname -- "$probe")"
  done
  dir="$(CDPATH='' cd -- "$probe" 2>/dev/null && pwd -P)" || return 0
  probe="$dir"
  while :; do
    [ -e "$probe/.git" ] && return 0
    [ "$probe" = / ] && break
    probe="$(dirname -- "$probe")"
  done
  if command -v git >/dev/null 2>&1; then
    if out="$(env -u GIT_DIR -u GIT_WORK_TREE -u GIT_COMMON_DIR git -C "$dir" rev-parse --is-inside-work-tree 2>&1)"; then
      [ "$out" = false ] && return 1
      return 0
    fi
    case "$out" in
      *"not a git repository"*) return 1 ;;
      *) return 0 ;;
    esac
  fi
  return 1
}

# shquote <string>: the string single-quoted for a shell.
shquote() { printf "'%s'" "$(printf '%s' "$1" | sed "s/'/'\\\\''/g")"; }

# jsonstr <string>: the string as a JSON string literal (backslash and quote escaped).
jsonstr() { printf '"%s"' "$(printf '%s' "$1" | sed -e 's/\\/\\\\/g' -e 's/"/\\"/g')"; }

KEEP=0
DRY=0
while [ $# -gt 0 ]; do
  case "$1" in
    --keep) KEEP=1; shift ;;
    --dry-run) DRY=1; shift ;;
    -h|--help) usage ;;
    --) shift; break ;;
    -*) die "unknown option $1 (see --help)" 2 ;;
    *) break ;;
  esac
done
[ $# -ge 1 ] || usage
OUT="$1"; shift

COPILOT_BIN="${COPILOT_BIN:-$(command -v copilot 2>/dev/null || true)}"
[ -n "$COPILOT_BIN" ] || [ "$DRY" -eq 1 ] || die "copilot not found on PATH (set COPILOT_BIN)"
[ -f "$LOGGER" ] || die "missing $LOGGER"

# The output dir: new or empty, and provably outside any git work tree.
if in_git_worktree "$OUT"; then
  die "OUTDIR $OUT is inside a git work tree (or cannot be shown to be outside one); raw captures never go there"
fi
if [ -e "$OUT" ]; then
  [ -d "$OUT" ] || die "OUTDIR $OUT exists and is not a directory"
  [ -z "$(ls -A -- "$OUT")" ] || die "OUTDIR $OUT is not empty"
fi

# Scratch COPILOT_HOME and workspace, and the staging dir the logger writes into.
# Nothing reaches OUTDIR until the run is over, so a failure leaves no partial dir.
SCRATCH="$(mktemp -d "${TMPDIR:-/tmp}/canary-copilot.XXXXXX")"
cleanup() {
  if [ "$KEEP" -eq 1 ]; then
    log "keeping scratch dir: $SCRATCH"
    return 0
  fi
  case "$SCRATCH" in
    *canary-copilot.*) rm -rf -- "$SCRATCH" ;;
    *) log "refusing to rm unexpected scratch path: $SCRATCH" ;;
  esac
}
trap cleanup EXIT
if in_git_worktree "$SCRATCH"; then
  die "the scratch dir $SCRATCH is inside a git work tree (check TMPDIR)"
fi

COPILOT_HOME_DIR="$SCRATCH/copilot-home"
WORKSPACE="$SCRATCH/workspace"
STAGE="$SCRATCH/capture"
mkdir -p -- "$COPILOT_HOME_DIR/hooks" "$WORKSPACE" "$STAGE"

# The hooks file: one command per event, "<logger> <Event> <stage dir>".
EVENTS="${CANARY_COPILOT_EVENTS:-SessionStart UserPromptSubmit PreToolUse PostToolUse Stop SubagentStart SubagentStop SessionEnd}"
HOOKS_TMP="$COPILOT_HOME_DIR/hooks/.canary.json.tmp"
{
  printf '{"version":1,"hooks":{'
  sep=""
  for ev in $EVENTS; do
    case "$ev" in *[!A-Za-z0-9]*|'') die "bad event name in CANARY_COPILOT_EVENTS: $ev" ;; esac
    printf '%s%s:[{"type":"command","bash":%s,"timeoutSec":10}]' "$sep" "$(jsonstr "$ev")" \
      "$(jsonstr "$(shquote "$LOGGER") $ev $(shquote "$STAGE")")"
    sep=","
  done
  printf '}}\n'
} > "$HOOKS_TMP"
mv -f -- "$HOOKS_TMP" "$COPILOT_HOME_DIR/hooks/canary.json"
cp -- "$COPILOT_HOME_DIR/hooks/canary.json" "$STAGE/hooks.json"

printf '%s\n' "env -i HOME=\$HOME PATH=\$PATH USER=\$USER TERM=xterm DIRECTOR_DISABLE=1 COPILOT_HOME=<scratch>/copilot-home copilot $*   (cwd=<scratch>/workspace, user-level hooks in <scratch>/copilot-home/hooks/canary.json; no credentials copied)" > "$STAGE/command.txt"

TIMEOUT_BIN=""
for t in timeout gtimeout; do
  if command -v "$t" >/dev/null 2>&1; then TIMEOUT_BIN="$t"; break; fi
done

if [ "$DRY" -eq 1 ]; then
  log "dry run: scratch COPILOT_HOME $COPILOT_HOME_DIR, workspace $WORKSPACE"
  log "would run in the workspace: env -i HOME TERM=xterm DIRECTOR_DISABLE=1 COPILOT_HOME=... ${TIMEOUT_BIN:+$TIMEOUT_BIN ${CANARY_COPILOT_TIMEOUT:-240} }${COPILOT_BIN:-copilot} $*"
  log "hooks file:"
  cat -- "$COPILOT_HOME_DIR/hooks/canary.json" >&2
  exit 0
fi

rc=0
(
  cd -- "$WORKSPACE"
  if [ -n "$TIMEOUT_BIN" ]; then
    env -i HOME="$HOME" PATH="$PATH" USER="${USER:-}" TERM=xterm DIRECTOR_DISABLE=1 COPILOT_HOME="$COPILOT_HOME_DIR" \
      "$TIMEOUT_BIN" "${CANARY_COPILOT_TIMEOUT:-240}" "$COPILOT_BIN" "$@" > "$STAGE/stdout.txt" 2> "$STAGE/stderr.txt" < /dev/null
  else
    env -i HOME="$HOME" PATH="$PATH" USER="${USER:-}" TERM=xterm DIRECTOR_DISABLE=1 COPILOT_HOME="$COPILOT_HOME_DIR" \
      "$COPILOT_BIN" "$@" > "$STAGE/stdout.txt" 2> "$STAGE/stderr.txt" < /dev/null
  fi
) || rc=$?
printf 'rc=%s\n' "$rc" >> "$STAGE/command.txt"

# Publish: the output dir appears in one move.
[ ! -d "$OUT" ] || rmdir -- "$OUT"
mkdir -p -- "$(dirname -- "$OUT")"
mv -- "$STAGE" "$OUT"
log "captured into $OUT (copilot exit status $rc)"
