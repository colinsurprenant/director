#!/usr/bin/env bash
# logger-smoke.sh — smoke test of the two canary loggers' capture contract
# (claude-code/hooks/logger.sh and codex/hooks/logger.sh), with sample payloads
# and temp results dirs. Nothing here calls a harness.
#
# Usage: logger-smoke.sh [--against GIT_REF]
#   --against  git ref holding the logger to compare stdout with (default HEAD;
#              before the logger change is committed that is the old logger, and
#              the stdout comparison is the "byte-identical" check)
#
# Checks, per logger: stdout byte-identical to the --against logger for
# SessionStart, PostToolUse and a silent event; exit 0; payload file names and
# count equal to the old logger's; one env file per firing with the same
# <Event>.<n>.<pid> as the payload and exactly the six allowlisted lines in order
# (a secret in the environment is not captured); no line1.* file without the
# argument (Codex), and none through an environment variable; with --line1 the
# status values (complete, partial, absent, unparsed, unreadable) and that a
# results dir inside a git work tree (a plain directory, a symlink into one, a
# linked-worktree gitfile) gets refused-git and no copy.
set -uo pipefail
unset CDPATH

AGAINST=HEAD
while [ "$#" -gt 0 ]; do
  case "$1" in
    --against) AGAINST="${2:-}"; shift 2 ;;
    -h|--help) sed -n '2,/^set -uo/p' "${BASH_SOURCE[0]}" | grep -E '^#' | sed -E 's/^# ?//'; exit 0 ;;
    *) printf 'logger-smoke.sh: unknown argument: %s\n' "$1" >&2; exit 2 ;;
  esac
done

HERE="$(CDPATH= cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)"
CANARY_DIR="$(CDPATH= cd -- "$HERE/../.." && pwd)"
REPO="$(git -C "$CANARY_DIR" rev-parse --show-toplevel)" || exit 1
T="$(mktemp -d "${TMPDIR:-/tmp}/canary-logger-smoke.XXXXXX")" || exit 1
trap 'rm -rf -- "$T"' EXIT
FAIL=0
pass() { printf 'PASS %s\n' "$1"; }
fail() { printf 'FAIL %s\n' "$1"; FAIL=1; }
check() { if [ "$1" = ok ]; then pass "$2"; else fail "$2"; fi; }

NAMES6="CLAUDE_CODE_SESSION_ATTENDED CLAUDE_CODE_ENTRYPOINT CLAUDE_CODE_SESSION_ID CODEX_THREAD_ID OPENCODE_SESSION_ID DIRECTOR_DISABLE"

for h in claude-code codex; do
  NEW="$CANARY_DIR/$h/hooks/logger.sh"
  mkdir -p "$T/$h"
  OLD="$T/$h/old.sh"
  rel="${NEW#"$REPO"/}"
  git -C "$REPO" show "$AGAINST:$rel" >"$OLD" 2>/dev/null || { fail "$h: cannot read $AGAINST:$rel"; continue; }
  chmod +x "$OLD"
  TP="$T/$h/rollout.jsonl"
  printf '{"timestamp":"t","type":"session_meta","payload":{"id":"abc","source":"exec"}}\n{"type":"x"}\n' >"$TP"
  for ev in SessionStart PostToolUse Stop; do
    P="{\"session_id\":\"abc\",\"hook_event_name\":\"$ev\",\"transcript_path\":\"$TP\"}"
    mkdir -p "$T/$h/o-$ev" "$T/$h/n-$ev"
    printf '%s' "$P" | CANARY_RESULTS_DIR="$T/$h/o-$ev" "$OLD" "$ev" >"$T/$h/o-$ev.out"; orc=$?
    printf '%s' "$P" | CANARY_RESULTS_DIR="$T/$h/n-$ev" "$NEW" "$ev" >"$T/$h/n-$ev.out"; nrc=$?
    if cmp -s "$T/$h/o-$ev.out" "$T/$h/n-$ev.out" && [ "$orc" = 0 ] && [ "$nrc" = 0 ]; then
      pass "$h $ev: stdout byte-identical ($(wc -c <"$T/$h/n-$ev.out" | tr -d ' ') bytes), exit 0"
    else
      fail "$h $ev: stdout or exit status differs"
    fi
    on="$(cd "$T/$h/o-$ev" && ls payload.*.json | sed -E 's/\.[0-9]+\.json$//' | sort | tr '\n' ' ')"
    nn="$(cd "$T/$h/n-$ev" && ls payload.*.json | sed -E 's/\.[0-9]+\.json$//' | sort | tr '\n' ' ')"
    [ "$on" = "$nn" ] && check ok "$h $ev: payload names and count match ($nn)" || check bad "$h $ev: payload names old=[$on] new=[$nn]"
    pf="$(ls "$T/$h/n-$ev"/payload.*.json)"
    pb="${pf##*/payload.}"; pb="${pb%.json}"
    ef="$T/$h/n-$ev/env.$pb.txt"
    if [ -f "$ef" ] && [ "$(wc -l <"$ef" | tr -d ' ')" = 6 ] && [ "$(ls "$T/$h/n-$ev"/env.*.txt | wc -l | tr -d ' ')" = 1 ]; then
      order="$(sed -E 's/^(set|unset) ([A-Z_]+).*/\2/' "$ef" | tr '\n' ' ')"
      [ "$order" = "$NAMES6 " ] && check ok "$h $ev: env file shares <Event>.<n>.<pid>, six lines in order" || check bad "$h $ev: env line order [$order]"
    else
      check bad "$h $ev: env file missing or not six lines"
    fi
    ls "$T/$h/n-$ev"/line1.* >/dev/null 2>&1 && check bad "$h $ev: line1.* without the argument" || check ok "$h $ev: no line1.* without the argument"
  done
  mkdir -p "$T/$h/envtest"
  printf '{}' | env -i PATH="$PATH" CLAUDE_CODE_SESSION_ATTENDED=0 CLAUDE_CODE_ENTRYPOINT=sdk-cli CLAUDE_CODE_SESSION_ID= DIRECTOR_DISABLE=1 SECRET_TOKEN=nope CANARY_RESULTS_DIR="$T/$h/envtest" "$NEW" Stop >/dev/null
  want="$(printf 'set CLAUDE_CODE_SESSION_ATTENDED=0\nset CLAUDE_CODE_ENTRYPOINT=sdk-cli\nset CLAUDE_CODE_SESSION_ID=\nunset CODEX_THREAD_ID\nunset OPENCODE_SESSION_ID\nset DIRECTOR_DISABLE=1')"
  [ "$(cat "$T/$h/envtest"/env.Stop.1.*.txt)" = "$want" ] && check ok "$h: set, set-but-empty and unset are told apart; SECRET_TOKEN not captured" || check bad "$h: env content"
  printf '' | CANARY_RESULTS_DIR=/nonexistent-dir/x "$NEW" Stop >/dev/null 2>&1
  [ $? = 0 ] && check ok "$h: exits 0 when the results dir cannot be created" || check bad "$h: unwritable results dir"
done

# Codex: the opt-in line-1 copy.
NEW="$CANARY_DIR/codex/hooks/logger.sh"
TP="$T/codex/rollout.jsonl"
l1() { # l1 <name> <payload> [arg]: run SessionStart into $T/l1-<name>, print the status
  mkdir -p "$T/l1-$1"
  printf '%s' "$2" | CANARY_RESULTS_DIR="$T/l1-$1" "$NEW" SessionStart ${3:+"$3"} >/dev/null
  cat "$T/l1-$1"/line1.*.status 2>/dev/null || echo "(no status file)"
}
exp() { [ "$2" = "$3" ] && check ok "$1 -> $3" || check bad "$1: got [$2], want [$3]"; }
first_bytes="$(head -n 1 "$TP" | wc -c | tr -d ' ')"
exp "line 1 complete" "$(l1 complete "{\"transcript_path\":\"$TP\"}" --line1)" "complete $first_bytes"
head -n 1 "$TP" | cmp -s - "$T/l1-complete"/line1.*.jsonl && check ok "the .jsonl equals line 1 of the rollout" || check bad "the .jsonl differs from line 1"
printf '{"type":"session_meta","payload":{"id":"x"' >"$T/partial.jsonl"
exp "line 1 not finished" "$(l1 partial "{\"transcript_path\":\"$T/partial.jsonl\"}" --line1)" "partial 42"
: >"$T/empty.jsonl"
exp "empty rollout" "$(l1 empty "{\"transcript_path\":\"$T/empty.jsonl\"}" --line1)" "partial 0"
exp "no transcript_path key" "$(l1 absent '{"session_id":"s"}' --line1)" "absent"
exp "transcript_path null" "$(l1 null '{"transcript_path":null}' --line1)" "unparsed"
exp "transcript_path with a JSON escape" "$(l1 esc '{"transcript_path":"/a\\b/c.jsonl"}' --line1)" "unparsed"
exp "transcript_path names a missing file" "$(l1 missing "{\"transcript_path\":\"$T/nope.jsonl\"}" --line1)" "unreadable"
exp "transcript_path names a directory" "$(l1 dir "{\"transcript_path\":\"$T\"}" --line1)" "unreadable"
exp "pretty-printed payload" "$(l1 pretty "{
  \"transcript_path\": \"$TP\"
}" --line1)" "complete $first_bytes"
exp "near-miss argument does not opt in" "$(l1 nearmiss "{\"transcript_path\":\"$TP\"}" --line1x)" "(no status file)"
mkdir -p "$T/l1-envvar"
printf '{"transcript_path":"%s"}' "$TP" | CANARY_LINE1=1 LINE1=1 CANARY_RESULTS_DIR="$T/l1-envvar" "$NEW" SessionStart >/dev/null
ls "$T/l1-envvar"/line1.* >/dev/null 2>&1 && check bad "an environment variable opted in" || check ok "CANARY_LINE1 and LINE1 in the environment do not opt in"

# refused-git: a results dir inside a git work tree gets a status and no copy.
G="$T/gitrepo"; mkdir -p "$G"
env -i PATH="$PATH" HOME=/nonexistent GIT_CONFIG_GLOBAL=/dev/null git -C "$G" init -q
mkdir -p "$G/sub"
mkdir -p "$G/sub/r"
printf '%s' "{\"transcript_path\":\"$TP\"}" | CANARY_RESULTS_DIR="$G/sub/r" "$NEW" SessionStart --line1 >/dev/null
exp "results dir inside a git work tree" "$(cat "$G/sub/r"/line1.*.status 2>/dev/null)" "refused-git"
ls "$G/sub/r"/line1.*.jsonl >/dev/null 2>&1 && check bad "a copy was made inside a git work tree" || check ok "no copy inside a git work tree"
ln -s "$G/sub" "$T/linkto"
printf '%s' "{\"transcript_path\":\"$TP\"}" | CANARY_RESULTS_DIR="$T/linkto/viasym" "$NEW" SessionStart --line1 >/dev/null
exp "results dir reached through a symlink into a work tree" "$(cat "$G/sub/viasym"/line1.*.status 2>/dev/null)" "refused-git"
W="$T/gitfile"; mkdir -p "$W/r"; printf 'gitdir: /nonexistent\n' >"$W/.git"
printf '%s' "{\"transcript_path\":\"$TP\"}" | CANARY_RESULTS_DIR="$W/r" "$NEW" SessionStart --line1 >/dev/null
exp "results dir under a .git file (linked worktree)" "$(cat "$W/r"/line1.*.status 2>/dev/null)" "refused-git"

if find "$T" -name '.*.tmp.*' -o -name '.line1.*' | grep -q .; then fail "temp files left behind"; else pass "no temp files left behind"; fi
if [ "$FAIL" = 0 ]; then echo "logger-smoke: all checks passed"; else echo "logger-smoke: FAILED"; fi
exit "$FAIL"
