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
#   fired.log                          "<ISO-UTC-seconds> <Event> <pid>", firing order; the
#                                      pid is the hook's, the <pid> of its payload file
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
#     OUTDIR  a directory that does not exist yet, outside any git work tree: one that
#             exists is refused, empty or not (a reused dir would mix two captures, and
#             an unreadable one reads as empty). A path with a .. component is refused
#             outright (a lexically checked path can name a place a symlink or a later
#             mkdir resolves into a repo). The parent is resolved (symlinks) and checked
#             again once it exists; OUTDIR is then reserved with one atomic mkdir (so of
#             two runs for one OUTDIR exactly one gets it), the check runs once more
#             before anything is copied into it, and a dir this run made is removed again
#             if the run stops before the capture is complete; any doubt refuses.
#     --keep      keep the scratch COPILOT_HOME and workspace
#     --dry-run   set everything up, print the command it would run, run nothing
#   capture.sh --selftest
#     Run the OUTDIR refusal cases (a temp git repo, built and removed here) and the
#     logger cases (hooks/logger.sh beside the script under test: the fired.log line, the
#     owner-only modes under a permissive umask). CANARY_SELFTEST_SUT=<path to another
#     copy of this script, with its hooks/logger.sh beside it> runs them against that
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
  local sut="${CANARY_SELFTEST_SUT:-${BASH_SOURCE[0]}}" t fails=0 rc fake slow e n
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
  if [ "$rc" -eq 0 ] && [ -f "$t/plain/real/command.txt" ] && [ "$(ls -ld "$t/plain/real" | awk '{ print substr($1, 1, 10) }')" = "drwx------" ]; then
    printf 'PASS  run: a capture outside any repo is published, in an owner-only dir\n'
  else printf 'FAIL  run: a capture outside any repo was not published cleanly (exit %s)\n' "$rc"; fails=1; fi

  # An OUTDIR that exists is refused, empty or not, readable or not, and left as it was.
  mkdir -p -- "$t/plain/empty" "$t/plain/full" "$t/plain/closed"
  printf 'keep\n' > "$t/plain/full/keep.txt"
  chmod 311 "$t/plain/closed"
  for e in empty full closed; do
    rc=0; COPILOT_BIN="$fake" bash "$sut" --dry-run "$t/plain/$e" > "$t/out.log" 2>&1 || rc=$?
    if [ "$rc" -ne 0 ] && grep -q 'already exists' "$t/out.log"; then printf 'PASS  --dry-run: an existing %s OUTDIR is refused\n' "$e"; else printf 'FAIL  --dry-run: an existing %s OUTDIR was not refused (exit %s)\n' "$e" "$rc"; fails=1; fi
    rc=0; COPILOT_BIN="$fake" bash "$sut" "$t/plain/$e" "$t/none" > "$t/out.log" 2>&1 || rc=$?
    if [ "$rc" -ne 0 ] && [ ! -e "$t/plain/$e/command.txt" ]; then printf 'PASS  run: an existing %s OUTDIR is refused and left alone\n' "$e"; else printf 'FAIL  run: an existing %s OUTDIR was used (exit %s)\n' "$e" "$rc"; fails=1; fi
  done
  chmod 755 "$t/plain/closed"
  [ "$(cat "$t/plain/full/keep.txt")" = keep ] && [ -z "$(ls -A -- "$t/plain/empty")" ] || { printf 'FAIL  run: an existing OUTDIR was changed\n'; fails=1; }

  # Two runs for one OUTDIR: exactly one gets it, and it holds a whole capture.
  slow="$t/slow-copilot"
  printf '#!/bin/sh\nsleep 2\nexit 0\n' > "$slow"; chmod +x "$slow"
  ( r=0; COPILOT_BIN="$slow" bash "$sut" "$t/plain/race" "$t/none" > "$t/race1.log" 2>&1 || r=$?; echo "$r" > "$t/race1.rc" ) &
  ( r=0; COPILOT_BIN="$slow" bash "$sut" "$t/plain/race" "$t/none" > "$t/race2.log" 2>&1 || r=$?; echo "$r" > "$t/race2.rc" ) &
  wait
  n=0; for e in 1 2; do [ "$(cat "$t/race$e.rc")" = 0 ] && n=$((n + 1)); done
  if [ "$n" -eq 1 ] && [ -f "$t/plain/race/command.txt" ] && [ -f "$t/plain/race/hooks.json" ]; then printf 'PASS  run: of two runs for one OUTDIR exactly one wins, with a whole capture\n'
  else printf 'FAIL  run: %s of two runs for one OUTDIR succeeded (command.txt %s)\n' "$n" "$([ -f "$t/plain/race/command.txt" ] && echo present || echo absent)"; fails=1; fi
  [ -z "$(find "$t/plain" -maxdepth 1 -name 'race' -type d -empty)" ] || { printf 'FAIL  run: a losing run left an empty dir\n'; fails=1; }
  selftest_logger "$t" "$sut"
  [ "$fails" -eq 0 ] || die "selftest failed"
  printf 'capture.sh: selftest passed\n'
}

# selftest_logger <tmp> <sut>: the logger beside the script under test. It appends the
# fired.log line first as "<ISO> <Event> <pid>" with the pid of its payload file, and
# creates env.*, envnames.* and an output dir it has to create under umask 077 whatever
# umask the harness runs it with. (Sets fails in selftest's scope.)
selftest_logger() {
  local t="$1" sut="$2" lg out fl line pf pid m rc
  lg="$(dirname -- "$sut")/hooks/logger.sh"
  [ -f "$lg" ] || { printf 'FAIL  no logger beside the script under test (%s)\n' "$lg"; fails=1; return 0; }
  out="$t/logger-out"
  rc=0
  ( umask 022; printf '{"session_id":"s1"}' | sh "$lg" SessionStart "$out" > "$t/logger.stdout" 2>&1 ) || rc=$?
  if [ "$rc" -eq 0 ] && [ ! -s "$t/logger.stdout" ]; then printf 'PASS  logger: exits 0 and writes nothing to stdout\n'; else printf 'FAIL  logger: exit %s, stdout %s bytes\n' "$rc" "$(wc -c < "$t/logger.stdout" | tr -d ' ')"; fails=1; fi
  fl="$out/fired.log"
  line="$(sed -n 1p "$fl" 2>/dev/null || true)"
  pf="$(ls "$out"/payload.SessionStart.1.*.json 2>/dev/null | sed -n 1p || true)"
  pid="${pf##*payload.SessionStart.1.}"; pid="${pid%.json}"
  case "$line" in
    [0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9]T[0-9][0-9]:[0-9][0-9]:[0-9][0-9]Z\ SessionStart\ [0-9]*)
      if [ -n "$pid" ] && [ "${line##* }" = "$pid" ] && [ "$(printf '%s\n' "$line" | awk '{ print NF }')" = 3 ]; then
        printf 'PASS  logger: fired.log line is "<ISO> <Event> <pid>" and the pid is the <pid> of the payload file\n'
      else printf 'FAIL  logger: fired.log third field %s is not the payload pid %s\n' "${line##* }" "$pid"; fails=1; fi ;;
    *) printf 'FAIL  logger: fired.log line is not "<ISO> <Event> <pid>" (%s)\n' "$line"; fails=1 ;;
  esac
  m="$(ls -ld "$out" | awk '{ print substr($1, 1, 10) }')"
  if [ "$m" = "drwx------" ]; then printf 'PASS  logger: an output dir it creates is owner-only under umask 022\n'; else printf 'FAIL  logger: the output dir it created has mode %s under umask 022\n' "$m"; fails=1; fi
  for pf in "$out"/env.SessionStart.1.*.txt "$out"/envnames.SessionStart.1.*.txt; do
    m="$(ls -l "$pf" 2>/dev/null | awk '{ print substr($1, 1, 10) }')"
    if [ "$m" = "-rw-------" ]; then printf 'PASS  logger: %s is owner-only under umask 022\n' "$(basename -- "$pf" | sed 's/\.[0-9]*\.[0-9]*\.txt$//')"
    else printf 'FAIL  logger: %s has mode %s under umask 022\n' "$(basename -- "$pf")" "${m:-<missing>}"; fails=1; fi
  done
  # A second firing appends a second line, after the first.
  ( umask 022; printf '{}' | sh "$lg" Stop "$out" > /dev/null 2>&1 ) || true
  line="$(sed -n 2p "$fl" 2>/dev/null || true)"
  case "$line" in
    *\ Stop\ [0-9]*) printf 'PASS  logger: a second firing is the second line of fired.log\n' ;;
    *) printf 'FAIL  logger: second line of fired.log is %s\n' "$line"; fails=1 ;;
  esac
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

# The output dir: provably outside any git work tree, and nothing there yet (not a link,
# not a dir, empty or not, not a file).
if in_git_worktree "$OUT"; then
  die "OUTDIR $OUT is inside a git work tree (or cannot be shown to be outside one); raw captures never go there"
fi
[ ! -L "$OUT" ] || die "OUTDIR $OUT is a symbolic link; give a path that does not exist yet"
[ ! -e "$OUT" ] || die "OUTDIR $OUT already exists (empty or not); give a path that does not exist yet"

# Scratch COPILOT_HOME and workspace, and the staging dir the logger writes into.
# Nothing reaches OUTDIR until the run is over, so a failure leaves no partial dir.
SCRATCH="$(mktemp -d "${TMPDIR:-/tmp}/canary-copilot.XXXXXX")"
MADE=""        # OUTDIR as this run created it, until the capture in it is complete
OUT_CANON=""   # the resolved parent of OUTDIR, once it has been resolved
cleanup() {
  local now
  if [ -n "$MADE" ]; then
    # Only the dir this run made, and only while its parent still resolves as the guard saw it.
    now="$(CDPATH='' cd -- "$(dirname -- "$MADE")" 2>/dev/null && pwd -P)" || now=""
    if [ -n "$OUT_CANON" ] && [ "$now" = "$OUT_CANON" ] && [ ! -L "$MADE" ]; then rm -rf -- "$MADE"
    else rmdir -- "$MADE" 2>/dev/null || log "left $MADE in place (its parent no longer resolves as before)"; fi
  fi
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

# Publish: the parent is created and resolved (symlinks) now that it exists in full, and
# refused if it is, or cannot be shown not to be, inside a git work tree; OUTDIR is then
# reserved with one atomic mkdir (private, 0700; it fails when anything is there, so of two
# runs for one OUTDIR one gets it and the other stops), the same checks run once more
# before anything is copied into it, and the cleanup removes the dir if the copy fails.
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
( umask 077; mkdir -- "$OUT_CANON/$OUT_BASE" ) 2>/dev/null || die "OUTDIR $OUT already exists (or cannot be created); nothing was written"
MADE="$OUT_CANON/$OUT_BASE"
publish_guard
cp -R -- "$STAGE/." "$MADE/"
MADE=""
log "captured into $OUT_CANON/$OUT_BASE (copilot exit status $rc)"
