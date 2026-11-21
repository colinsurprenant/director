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
#     OUTDIR  a new (or empty) directory outside any git work tree. A path with a ..
#             component is refused outright (a lexically checked path can name a place
#             a symlink or a later mkdir resolves into a repo). The parent is resolved
#             (symlinks) and checked again once it exists, and once more right before
#             the capture is renamed into place; any doubt refuses.
#     --keep      keep the scratch COPILOT_HOME and workspace
#     --dry-run   set everything up, print the command it would run, run nothing
#   capture.sh --selftest
#     Run the OUTDIR refusal cases (a temp git repo, built and removed here).
#     CANARY_SELFTEST_SUT=<path to another copy of this script> runs them against that
#     copy, to show that a case fails on an older version.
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

# selftest: the OUTDIR refusal cases, against a temp git repo. Each refusal must also
# leave nothing behind: no dir created by the refused run, in or beside the repo.
selftest() {
  local sut="${CANARY_SELFTEST_SUT:-${BASH_SOURCE[0]}}" t fails=0 rc fake
  [ -f "$sut" ] || die "no such script under test: $sut"
  t="$(mktemp -d "${TMPDIR:-/tmp}/canary-copilot-selftest.XXXXXX")"
  SELFTEST_TMP="$t"
  trap 'rm -rf -- "$SELFTEST_TMP"' EXIT
  git init -q -- "$t/repo" || die "selftest needs git"
  mkdir -p -- "$t/plain"
  ln -s "$t/repo" "$t/link"
  ln -s "$t/repo" "$t/linkout"
  fake="$t/fake-copilot"
  # A stand-in binary that, mid-run, turns the OUTDIR parent into a link into the repo.
  printf '#!/bin/sh\nrm -rf "$1/par"; ln -s "$1/repo" "$1/par"\nexit 0\n' > "$fake"; chmod +x "$fake"

  case_refused() { # case_refused <message> <must-not-exist> <args...>
    local msg="$1" gone="$2" rc=0; shift 2
    COPILOT_BIN="$fake" bash "$sut" "$@" > "$t/out.log" 2>&1 || rc=$?
    if [ "$rc" -ne 0 ] && [ ! -e "$gone" ]; then printf 'PASS  %s\n' "$msg"
    else printf 'FAIL  %s (exit %s, %s %s)\n' "$msg" "$rc" "$gone" "$([ -e "$gone" ] && echo 'was created' || echo 'absent')"; fails=1; fi
  }
  case_refused "--dry-run: OUTDIR with a .. component into a repo, parent not yet existing, is refused" "$t/repo/raw" --dry-run "$t/new/../repo/raw"
  case_refused "... and the parent it named is not created" "$t/new" --dry-run "$t/new/../repo/raw"
  case_refused "--dry-run: a plain OUTDIR in the repo is refused" "$t/repo/raw" --dry-run "$t/repo/raw"
  case_refused "--dry-run: an OUTDIR under a link into the repo is refused" "$t/repo/raw2" --dry-run "$t/link/raw2"
  case_refused "--dry-run: an OUTDIR that is itself a link is refused" "$t/linkout/x" --dry-run "$t/linkout"
  case_refused "--dry-run: a .. component outside any repo is refused too" "$t/plain2" --dry-run "$t/plain/../plain2"
  case_refused "run: a parent turned into a link into the repo during the run is refused before the move" "$t/repo/raw3" "$t/par/raw3" "$t"
  rc=0; COPILOT_BIN="$fake" bash "$sut" --dry-run "$t/plain/raw" > "$t/out.log" 2>&1 || rc=$?
  if [ "$rc" -eq 0 ]; then printf 'PASS  --dry-run: a plain OUTDIR outside any repo is accepted\n'; else printf 'FAIL  --dry-run: a plain OUTDIR outside any repo was refused (exit %s)\n' "$rc"; fails=1; fi
  rc=0; COPILOT_BIN="$fake" bash "$sut" "$t/plain/real" "$t/none" > "$t/out.log" 2>&1 || rc=$?
  if [ "$rc" -eq 0 ] && [ -f "$t/plain/real/command.txt" ] && [ -z "$(find "$t/plain" -maxdepth 1 -name '.canary-copilot-out.*')" ]; then
    printf 'PASS  run: a capture outside any repo is published, with no staging dir left\n'
  else printf 'FAIL  run: a capture outside any repo was not published cleanly (exit %s)\n' "$rc"; fails=1; fi
  [ "$fails" -eq 0 ] || die "selftest failed"
  printf 'capture.sh: selftest passed\n'
}

KEEP=0
DRY=0
SELFTEST_TMP=""
while [ $# -gt 0 ]; do
  case "$1" in
    --keep) KEEP=1; shift ;;
    --dry-run) DRY=1; shift ;;
    --selftest) selftest; exit 0 ;;
    -h|--help) usage ;;
    --) shift; break ;;
    -*) die "unknown option $1 (see --help)" 2 ;;
    *) break ;;
  esac
done
[ $# -ge 1 ] || usage
OUT="$1"; shift
[ -n "$OUT" ] || die "OUTDIR is empty" 2
# A .. component is refused outright: the checks below read the path lexically, and a
# path like /tmp/new/../repo/raw is judged from /tmp but created inside the repo.
case "/$OUT/" in */../*) die "OUTDIR $OUT has a .. component; give a plain path" 2 ;; esac
case "$OUT" in /*) ;; *) OUT="$PWD/$OUT" ;; esac

COPILOT_BIN="${COPILOT_BIN:-$(command -v copilot 2>/dev/null || true)}"
[ -n "$COPILOT_BIN" ] || [ "$DRY" -eq 1 ] || die "copilot not found on PATH (set COPILOT_BIN)"
[ -f "$LOGGER" ] || die "missing $LOGGER"

# The output dir: new or empty, not a link, and provably outside any git work tree.
if in_git_worktree "$OUT"; then
  die "OUTDIR $OUT is inside a git work tree (or cannot be shown to be outside one); raw captures never go there"
fi
[ ! -L "$OUT" ] || die "OUTDIR $OUT is a symbolic link; give the real directory"
if [ -e "$OUT" ]; then
  [ -d "$OUT" ] || die "OUTDIR $OUT exists and is not a directory"
  [ -z "$(ls -A -- "$OUT")" ] || die "OUTDIR $OUT is not empty"
fi

# Scratch COPILOT_HOME and workspace, and the staging dir the logger writes into.
# Nothing reaches OUTDIR until the run is over, so a failure leaves no partial dir.
SCRATCH="$(mktemp -d "${TMPDIR:-/tmp}/canary-copilot.XXXXXX")"
PUB=""   # the capture copied beside OUTDIR, renamed to OUTDIR when every guard passed
cleanup() {
  case "$PUB" in */.canary-copilot-out.*) rm -rf -- "$PUB" ;; esac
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

# Publish: the output dir appears in one rename. The parent is created and resolved
# (symlinks) now that it exists in full, and refused if it is, or cannot be shown not to
# be, inside a git work tree; the capture is copied to a hidden dir beside OUTDIR (same
# filesystem), and the same checks run once more right before the rename.
OUT_BASE="$(basename -- "$OUT")"
case "$OUT_BASE" in .|..|'') die "OUTDIR $OUT has no usable last component" ;; esac
mkdir -p -- "$(dirname -- "$OUT")"
OUT_CANON="$(CDPATH='' cd -- "$(dirname -- "$OUT")" 2>/dev/null && pwd -P)" || die "cannot resolve the parent of OUTDIR $OUT"
publish_guard() { # publish_guard: refuse (die) on any doubt about where OUTDIR now resolves
  local now
  now="$(CDPATH='' cd -- "$(dirname -- "$OUT")" 2>/dev/null && pwd -P)" || die "cannot resolve the parent of OUTDIR $OUT"
  [ "$now" = "$OUT_CANON" ] || die "the parent of OUTDIR $OUT now resolves elsewhere than before; refusing"
  if in_git_worktree "$now"; then
    die "OUTDIR $OUT resolves into a git work tree (or cannot be shown to be outside one); nothing was written there (re-run with --keep to keep the capture in the scratch dir)"
  fi
  [ ! -L "$OUT_CANON/$OUT_BASE" ] || die "OUTDIR $OUT is a symbolic link; refusing"
}
publish_guard
PUB="$(mktemp -d "$OUT_CANON/.canary-copilot-out.XXXXXX")"
cp -R -- "$STAGE/." "$PUB/"
publish_guard
if [ -d "$OUT_CANON/$OUT_BASE" ]; then
  [ -z "$(ls -A -- "$OUT_CANON/$OUT_BASE")" ] || die "OUTDIR $OUT is not empty"
  rmdir -- "$OUT_CANON/$OUT_BASE"
elif [ -e "$OUT_CANON/$OUT_BASE" ]; then
  die "OUTDIR $OUT exists and is not a directory"
fi
mv -- "$PUB" "$OUT_CANON/$OUT_BASE"
PUB=""
log "captured into $OUT_CANON/$OUT_BASE (copilot exit status $rc)"
