#!/usr/bin/env bash
# logger-smoke.sh — smoke test of the two canary loggers' capture contract
# (claude-code/hooks/logger.sh and codex/hooks/logger.sh) and of the two identity
# summarizers, with sample payloads and temp dirs. Nothing here calls a harness.
#
# Usage: logger-smoke.sh [--against GIT_REF]
#   --against  git ref holding the logger to compare stdout with (default HEAD;
#              before the logger change is committed that is the old logger, and
#              the stdout comparison is the "byte-identical" check)
#
# Checks, per logger: stdout byte-identical to the --against logger for
# SessionStart, PostToolUse and a silent event; exit 0; payload file names and
# count equal to the old logger's; the fired.log line is "<ISO-UTC-seconds> <Event>
# <pid>" with the pid of the payload's name, also under six concurrent firings of
# one event (each line names the pid of its own payload); one env file per firing
# with the same <Event>.<n>.<pid> as the payload and exactly the six allowlisted lines in order
# (a secret in the environment is not captured), also when the logger is run with
# no argument at all; and with the results dir unset or empty, no env.* (and, for
# Codex, no line1.*, status included) while fired.log and the payload still land
# in the fallback dir (the fallback path is redirected into the temp dir in a copy
# of the logger, so the test writes nothing outside it). Files are created under
# umask 077 whatever the caller's umask (env.*, line1.*, and a results dir the
# logger creates).
#
# Codex arguments and line 1: no line1.* file without --line1, none through an
# environment variable; --line1 is found after the event in any order beside
# other arguments, which are ignored; the status values (complete, partial, absent,
# unparsed, unreadable); a results dir inside a git work tree (a plain directory,
# a symlink into one, a linked-worktree gitfile) gets refused-git and no copy; the
# value read is that of the FIRST transcript_path key at depth 1 of the payload
# (the top-level object): a nested one is never looked at (nested before the
# top-level key: the top-level value; nested only: absent), the key text inside a
# string, escaped or not, is not a key, a first value that is not a plain string
# is unparsed whatever follows, and an awk that fails is unparsed.
#
# The hook command strings that claude-code/identity/common.sh (idc_settings) and
# codex/identity/common.sh (cdx_render_hooks) generate are replayed through a
# shell, one per event, and each must leave its env file (Codex: and its line-1
# status); a hooks dir that cannot ride in a shell-form command is refused.
#
# The identity summarizers (claude-code/identity/summarize.sh and
# codex/identity/summarize.sh): a fired.log line takes the payload whose name carries
# its event and its pid, whatever the file counters say (a simulated reversed
# interleaving attaches exactly by pid); a payload no line names, a pid repeated
# within an event and a line whose pid has no payload warn; a two-field line (an
# older capture) falls back to counting, with a warning; and a Codex line-1 copy
# whose id is not the thread of the payload's transcript_path is flagged as a logger
# error. The probes' fired-log summaries (which read two fields) are the same for
# three-field and two-field lines.
#
# Unwritable destinations are inside the temp dir (a path below a regular file,
# and a read-only dir, skipped when run as root), and no results dir literal in
# this script is an absolute path.
set -uo pipefail
unset CDPATH

AGAINST=HEAD
while [ "$#" -gt 0 ]; do
  case "$1" in
    --against)
      if [ "$#" -lt 2 ]; then printf 'logger-smoke.sh: --against needs a value (try --help)\n' >&2; exit 2; fi
      AGAINST="$2"; shift 2 ;;
    -h|--help) sed -n '2,/^set -uo/p' "${BASH_SOURCE[0]}" | grep -E '^#' | sed -E 's/^# ?//'; exit 0 ;;
    *) printf 'logger-smoke.sh: unknown argument: %s\n' "$1" >&2; exit 2 ;;
  esac
done

HERE="$(CDPATH= cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)"
CANARY_DIR="$(CDPATH= cd -- "$HERE/../.." && pwd)"
REPO="$(git -C "$CANARY_DIR" rev-parse --show-toplevel)" || exit 1
T="$(mktemp -d "${TMPDIR:-/tmp}/canary-logger-smoke.XXXXXX")" || exit 1
# a read-only dir below $T is made writable again so the removal can finish
trap 'chmod -R u+rwx "$T" 2>/dev/null; rm -rf -- "$T"' EXIT
FAIL=0
pass() { printf 'PASS %s\n' "$1"; }
fail() { printf 'FAIL %s\n' "$1"; FAIL=1; }
skip() { printf 'SKIP %s\n' "$1"; }
check() { if [ "$1" = ok ]; then pass "$2"; else fail "$2"; fi; }
exp() { [ "$2" = "$3" ] && check ok "$1 -> $3" || check bad "$1: got [$2], want [$3]"; }
# mode_of <path>: the ls -ld permission string, e.g. -rw-------
mode_of() { ls -ld "$1" 2>/dev/null | cut -c1-10; }

NAMES6="CLAUDE_CODE_SESSION_ATTENDED CLAUDE_CODE_ENTRYPOINT CLAUDE_CODE_SESSION_ID CODEX_THREAD_ID OPENCODE_SESSION_ID DIRECTOR_DISABLE"
HAVE_JQ=0; command -v jq >/dev/null 2>&1 && HAVE_JQ=1

# The fallback dirs are fixed paths in the loggers; a copy with the fallback
# redirected into $T lets the no-results-dir cases run without writing outside it.
SED_SAFE=1
case "$T" in *[\&\\\#]*) SED_SAFE=0 ;; esac
mk_fb() { # mk_fb <logger> <copy> <fallback-dir>
  sed "s#/tmp/canary-[a-z-]*-fallback#$3#" "$1" >"$2" && chmod +x "$2"
}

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
    fl="$T/$h/n-$ev/fired.log"
    if [ "$(wc -l <"$fl" | tr -d ' ')" = 1 ] && [ "$(awk '{print NF}' "$fl")" = 3 ] && [ "$(awk '{print $2}' "$fl")" = "$ev" ] \
       && [ "$(awk '{print $3}' "$fl")" = "${pb##*.}" ] && awk '{print $1}' "$fl" | grep -qE '^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}Z$'; then
      check ok "$h $ev: fired.log line is <ISO-UTC-seconds> <Event> <pid>, the pid being the one in the payload's name"
    else
      check bad "$h $ev: fired.log line [$(cat "$fl")] for payload $pb"
    fi
  done

  # Six concurrent firings of one event: every line names the pid of its own
  # payload, and the summarizer shows each line with the payload of ITS pid.
  if [ "$HAVE_JQ" = 1 ]; then
    conc="$T/$h/conc"; mkdir -p "$conc"
    for i in 1 2 3 4 5 6; do
      ( printf '{"session_id":"s","tool_name":"t%s"}' "$i" | CANARY_RESULTS_DIR="$conc" "$NEW" PostToolUse >/dev/null ) &
    done
    wait
    bad=0; seq=0
    sumout="$("$CANARY_DIR/$h/identity/summarize.sh" "$conc" 2>&1)"
    while read -r lts lev lpid; do
      seq=$((seq + 1))
      pf="$(ls "$conc"/payload.PostToolUse.*."$lpid".json 2>/dev/null)"
      [ -n "$pf" ] && [ "$(printf '%s\n' "$pf" | wc -l | tr -d ' ')" = 1 ] || { bad=1; continue; }
      want="$(jq -r '.tool_name' "$pf")"
      case "$(printf '%s\n' "$sumout" | awk -v n="$seq" '$1 == n')" in *"\"tool\":\"$want\""*) : ;; *) bad=1 ;; esac
    done <"$conc/fired.log"
    case "$sumout" in *WARNING*) bad=1 ;; esac
    if [ "$bad" = 0 ] && [ "$seq" = 6 ]; then
      check ok "$h: six concurrent PostToolUse firings: each fired.log line names its own payload's pid, the summary pairs them by pid, no warning"
    else
      check bad "$h: concurrent firings (lines $seq, mispaired $bad)"
    fi
  fi
  mkdir -p "$T/$h/envtest"
  printf '{}' | env -i PATH="$PATH" CLAUDE_CODE_SESSION_ATTENDED=0 CLAUDE_CODE_ENTRYPOINT=sdk-cli CLAUDE_CODE_SESSION_ID= DIRECTOR_DISABLE=1 SECRET_TOKEN=nope CANARY_RESULTS_DIR="$T/$h/envtest" "$NEW" Stop >/dev/null
  want="$(printf 'set CLAUDE_CODE_SESSION_ATTENDED=0\nset CLAUDE_CODE_ENTRYPOINT=sdk-cli\nset CLAUDE_CODE_SESSION_ID=\nunset CODEX_THREAD_ID\nunset OPENCODE_SESSION_ID\nset DIRECTOR_DISABLE=1')"
  [ "$(cat "$T/$h/envtest"/env.Stop.1.*.txt)" = "$want" ] && check ok "$h: set, set-but-empty and unset are told apart; SECRET_TOKEN not captured" || check bad "$h: env content"

  # No argument at all: the event is "unknown", the env file is still written.
  mkdir -p "$T/$h/noarg"
  printf '{}' | CANARY_RESULTS_DIR="$T/$h/noarg" "$NEW" >/dev/null; nrc=$?
  nf="$(ls "$T/$h/noarg"/env.unknown.1.*.txt 2>/dev/null | head -n 1)"
  if [ "$nrc" = 0 ] && [ -n "$nf" ] && [ "$(wc -l <"$nf" | tr -d ' ')" = 6 ]; then
    check ok "$h: no argument at all -> exit 0 and env.unknown.1.<pid>.txt with six lines"
  else
    check bad "$h: no argument at all (rc $nrc, env file [${nf:-none}])"
  fi

  # Extra arguments after the event are ignored by the Claude Code logger (it has
  # no option), and never cost it the env file.
  if [ "$h" = claude-code ]; then
    mkdir -p "$T/$h/extra"
    printf '{}' | CANARY_RESULTS_DIR="$T/$h/extra" "$NEW" Stop --line1 --env >/dev/null
    if [ -f "$(ls "$T/$h/extra"/env.Stop.1.*.txt 2>/dev/null | head -n 1)" ] && ! ls "$T/$h/extra"/line1.* >/dev/null 2>&1; then
      check ok "$h: extra arguments are ignored (env file written, no line1.*)"
    else
      check bad "$h: extra arguments"
    fi
  fi

  # Results dir unset or empty: nothing raw goes to the world-readable fallback.
  if [ "$SED_SAFE" = 1 ]; then
    FB="$T/$h/fallback"
    mk_fb "$NEW" "$T/$h/fbcopy.sh" "$FB"
    for mode in unset empty; do
      rm -rf "$FB"
      if [ "$mode" = unset ]; then
        printf '{"transcript_path":"%s"}' "$TP" | env -u CANARY_RESULTS_DIR "$T/$h/fbcopy.sh" SessionStart --line1 >/dev/null; nrc=$?
      else
        printf '{"transcript_path":"%s"}' "$TP" | CANARY_RESULTS_DIR= "$T/$h/fbcopy.sh" SessionStart --line1 >/dev/null; nrc=$?
      fi
      raw="$(ls "$FB" 2>/dev/null | grep -E '^(env|line1)\.' | tr '\n' ' ')"
      if [ "$nrc" = 0 ] && [ -f "$FB/fired.log" ] && ls "$FB"/payload.SessionStart.*.json >/dev/null 2>&1 && [ -z "$raw" ]; then
        check ok "$h: results dir $mode -> fired.log and payload only in the fallback, no env.* and no line1.*"
      else
        check bad "$h: results dir $mode (rc $nrc; fallback holds: $(ls "$FB" 2>/dev/null | tr '\n' ' '))"
      fi
    done
  else
    skip "$h: results dir unset/empty cases (the temp dir name has characters sed cannot take)"
  fi

  # Files are created under umask 077, whatever the caller's umask.
  rm -rf "$T/$h/modes"
  ( umask 022; printf '{"transcript_path":"%s"}' "$TP" | CANARY_RESULTS_DIR="$T/$h/modes/made" "$NEW" SessionStart --line1 >/dev/null )
  em="$(mode_of "$(ls "$T/$h/modes/made"/env.SessionStart.1.*.txt 2>/dev/null | head -n 1)")"
  dm="$(mode_of "$T/$h/modes/made")"
  exp "$h: env file mode under umask 022" "$em" "-rw-------"
  exp "$h: a results dir the logger creates" "$dm" "drwx------"
  mkdir -p "$T/$h/modes/pre"; chmod 755 "$T/$h/modes/pre"
  ( umask 022; printf '{"transcript_path":"%s"}' "$TP" | CANARY_RESULTS_DIR="$T/$h/modes/pre" "$NEW" SessionStart --line1 >/dev/null )
  exp "$h: env file mode in an existing 755 dir" "$(mode_of "$(ls "$T/$h/modes/pre"/env.SessionStart.1.*.txt 2>/dev/null | head -n 1)")" "-rw-------"
  if [ "$h" = codex ]; then
    exp "$h: line1 status mode under umask 022" "$(mode_of "$(ls "$T/$h/modes/pre"/line1.SessionStart.1.*.status 2>/dev/null | head -n 1)")" "-rw-------"
    exp "$h: line1 copy mode under umask 022" "$(mode_of "$(ls "$T/$h/modes/pre"/line1.SessionStart.1.*.jsonl 2>/dev/null | head -n 1)")" "-rw-------"
  fi

  # Unwritable destinations, inside $T: a path below a regular file (also under
  # root) and a read-only dir (not under root: root writes anywhere).
  : >"$T/$h/afile"
  printf '' | CANARY_RESULTS_DIR="$T/$h/afile/x" "$NEW" Stop >/dev/null 2>&1
  [ $? = 0 ] && check ok "$h: exits 0 when the results dir cannot be created (below a regular file)" || check bad "$h: results dir below a regular file"
  if [ "$(id -u)" = 0 ]; then
    skip "$h: read-only results dir (running as root, which writes anywhere)"
  else
    mkdir -p "$T/$h/ro"; chmod 500 "$T/$h/ro"
    printf '' | CANARY_RESULTS_DIR="$T/$h/ro/x" "$NEW" Stop >/dev/null 2>&1
    rc=$?
    if [ "$rc" = 0 ] && [ ! -e "$T/$h/ro/x" ]; then check ok "$h: exits 0 and writes nothing when the results dir is read-only"; else check bad "$h: read-only results dir (rc $rc)"; fi
    chmod 700 "$T/$h/ro"
  fi
done

# Codex: the opt-in line-1 copy.
NEW="$CANARY_DIR/codex/hooks/logger.sh"
TP="$T/codex/rollout.jsonl"
l1() { # l1 <name> <payload> [args...]: run SessionStart into $T/l1-<name>, print the status
  local n="$1" p="$2"
  shift 2
  mkdir -p "$T/l1-$n"
  printf '%s' "$p" | CANARY_RESULTS_DIR="$T/l1-$n" "$NEW" SessionStart "$@" >/dev/null
  cat "$T/l1-$n"/line1.*.status 2>/dev/null || echo "(no status file)"
}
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
wsp=$'\t\r\n'
exp "tabs, CR and LF around the colon" "$(l1 ws "{\"transcript_path\"${wsp}:${wsp}\"$TP\"}" --line1)" "complete $first_bytes"
exp "near-miss argument does not opt in" "$(l1 nearmiss "{\"transcript_path\":\"$TP\"}" --line1x)" "(no status file)"
exp "--line1 after another argument" "$(l1 argafter "{\"transcript_path\":\"$TP\"}" --env --line1)" "complete $first_bytes"
exp "--line1 before another argument" "$(l1 argbefore "{\"transcript_path\":\"$TP\"}" --line1 --env)" "complete $first_bytes"
exp "--line1 between other arguments" "$(l1 argmid "{\"transcript_path\":\"$TP\"}" --a --line1 --b)" "complete $first_bytes"
exp "an unknown argument alone does not opt in" "$(l1 argonly "{\"transcript_path\":\"$TP\"}" --env)" "(no status file)"
mkdir -p "$T/l1-envvar"
printf '{"transcript_path":"%s"}' "$TP" | CANARY_LINE1=1 LINE1=1 CANARY_RESULTS_DIR="$T/l1-envvar" "$NEW" SessionStart >/dev/null
ls "$T/l1-envvar"/line1.* >/dev/null 2>&1 && check bad "an environment variable opted in" || check ok "CANARY_LINE1 and LINE1 in the environment do not opt in"

# The FIRST transcript_path key is the one read. (The payloads sit in variables:
# macOS's bash 3.2 brace-expands a comma inside braces that is written inline in a
# "$( )" argument.)
TPB="$T/codex/nested.jsonl"
printf '{"timestamp":"t","type":"session_meta","payload":{"id":"nested"}}\n' >"$TPB"
P1="{\"transcript_path\":\"$TP\",\"x\":{\"transcript_path\":\"$TPB\"}}"
P2="{\"transcript_path\":null,\"x\":{\"transcript_path\":\"$TPB\"}}"
P3="{\"transcript_path\":{\"p\":\"$TPB\"},\"transcript_path2\":\"$TPB\"}"
P4="{\"transcript_path\":5,\"x\":{\"transcript_path\":\"$TPB\"}}"
P5="{\"transcript_path\":\"\",\"x\":{\"transcript_path\":\"$TPB\"}}"
P6="{\"transcript_path\":\"$TPB"
P7="{\"a\":\"transcript_path\",\"transcript_path\":\"$TPB\"}"
P8="{\"x\":{\"transcript_path\":\"$TPB\"},\"transcript_path\":\"$TP\"}"
P9="{\"x\":{\"transcript_path\":\"$TPB\"}}"
P10="{\"a\":\"x \\\"transcript_path\\\": \\\"/evil\\\" y\",\"transcript_path\":\"$TP\"}"
P11="{\"x\":[{\"transcript_path\":\"$TPB\"}],\"y\":[\"transcript_path\"],\"transcript_path\":\"$TP\"}"
exp "top-level key before a nested one" "$(l1 nest1 "$P1" --line1)" "complete $first_bytes"
head -n 1 "$TP" | cmp -s - "$T/l1-nest1"/line1.*.jsonl && check ok "the copy is of the top-level path, not the nested one" || check bad "the copy is not of the top-level path"
exp "null first, a nested string later" "$(l1 nest2 "$P2" --line1)" "unparsed"
ls "$T/l1-nest2"/line1.*.jsonl >/dev/null 2>&1 && check bad "a copy was made after a non-string first value" || check ok "no copy after a non-string first value"
exp "an object first, a string later" "$(l1 nest3 "$P3" --line1)" "unparsed"
exp "a number first" "$(l1 nest4 "$P4" --line1)" "unparsed"
exp "an empty string first" "$(l1 nest5 "$P5" --line1)" "unparsed"
exp "an unterminated string" "$(l1 nest6 "$P6" --line1)" "unparsed"
nested_bytes="$(head -n 1 "$TPB" | wc -c | tr -d ' ')"
exp "a string VALUE equal to the key name before the real key (not a key)" "$(l1 nest7 "$P7" --line1)" "complete $nested_bytes"
exp "nested key BEFORE the top-level key: the top-level one" "$(l1 nest8 "$P8" --line1)" "complete $first_bytes"
head -n 1 "$TP" | cmp -s - "$T/l1-nest8"/line1.*.jsonl && check ok "the copy is of the top-level path, not of the nested one that came first" || check bad "the copy is not of the top-level path"
exp "nested key ONLY" "$(l1 nest9 "$P9" --line1)" "absent"
ls "$T/l1-nest9"/line1.*.jsonl >/dev/null 2>&1 && check bad "a copy was made from a nested-only transcript_path" || check ok "no copy from a nested-only transcript_path"
exp "an escaped key text inside a string value (regression)" "$(l1 nest10 "$P10" --line1)" "complete $first_bytes"
head -n 1 "$TP" | cmp -s - "$T/l1-nest10"/line1.*.jsonl && check ok "the copy is of the real top-level path, not of the escaped text" || check bad "the copy is not of the real path"
exp "the key name in an array and a nested array, then the real key" "$(l1 nest11 "$P11" --line1)" "complete $first_bytes"
# an awk that fails, or prints nothing, is unparsed (the logger never fails the session)
mkdir -p "$T/badawk1" "$T/badawk2"
printf '#!/bin/sh\nexit 3\n' >"$T/badawk1/awk"; printf '#!/bin/sh\ncat >/dev/null\nexit 0\n' >"$T/badawk2/awk"
chmod +x "$T/badawk1/awk" "$T/badawk2/awk"
for ba in badawk1 badawk2; do
  mkdir -p "$T/l1-$ba"
  printf '{"transcript_path":"%s"}' "$TP" | PATH="$T/$ba:$PATH" CANARY_RESULTS_DIR="$T/l1-$ba" "$NEW" SessionStart --line1 >/dev/null; rc=$?
  exp "an awk that fails or prints nothing ($ba): status, exit 0" "$(cat "$T/l1-$ba"/line1.*.status 2>/dev/null) rc=$rc" "unparsed rc=0"
done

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

# Replays: the exact hook command strings the identity scripts generate, run
# through a shell the way a harness runs them, one per event.
if [ "$HAVE_JQ" = 0 ]; then
  skip "hook command replays and summarizer cases (no jq)"
else
  CCJSON="$T/replay-cc-settings.json"
  ( . "$CANARY_DIR/claude-code/identity/common.sh" && idc_settings "$T/replay-cc" ) >"$CCJSON" 2>"$T/replay-cc.err"
  if [ ! -s "$CCJSON" ]; then
    skip "claude-code hook command replays (idc_settings refused this temp dir: $(head -n 1 "$T/replay-cc.err"))"
  else
    n=0; bad=0
    for ev in $(jq -r '.hooks | keys[]' "$CCJSON"); do
      cmd="$(jq -r --arg e "$ev" '.hooks[$e][0].hooks[0].command' "$CCJSON")"
      printf '{"session_id":"abc","hook_event_name":"%s"}' "$ev" | sh -c "$cmd" >/dev/null 2>&1
      n=$((n + 1))
      [ -f "$(ls "$T/replay-cc"/env.$ev.1.*.txt 2>/dev/null | head -n 1)" ] && ls "$T/replay-cc"/payload.$ev.1.*.json >/dev/null 2>&1 || { bad=1; printf '  no capture for %s from: %s\n' "$ev" "$cmd"; }
    done
    [ "$bad" = 0 ] && check ok "claude-code: $n hook command strings from idc_settings replay and each leaves payload and env file" || check bad "claude-code: a replayed hook command left no capture"
  fi
  mkdir -p "$T/with space/hooks"
  ( . "$CANARY_DIR/claude-code/identity/common.sh" && HOOKS_DIR="$T/with space/hooks" && idc_settings "$T/replay-cc" ) >"$T/unsafe-cc.out" 2>"$T/unsafe-cc.err"; rc=$?
  if [ "$rc" != 0 ] && [ ! -s "$T/unsafe-cc.out" ]; then check ok "claude-code: a hooks dir that cannot ride in a shell-form command is refused (rc $rc, no settings)"; else check bad "claude-code: unsafe hooks dir accepted (rc $rc)"; fi

  CXJSON="$T/replay-cx-hooks.json"
  ( . "$CANARY_DIR/codex/identity/common.sh" && cdx_render_hooks "$CXJSON" ) 2>"$T/replay-cx.err"
  if [ ! -s "$CXJSON" ]; then
    skip "codex hook command replays (cdx_render_hooks refused: $(head -n 1 "$T/replay-cx.err"))"
  else
    n=0; bad=0
    for ev in $(jq -r '.hooks | keys[]' "$CXJSON"); do
      cmd="$(jq -r --arg e "$ev" '.hooks[$e][0].hooks[0].command' "$CXJSON")"
      printf '{"session_id":"abc","hook_event_name":"%s","transcript_path":"%s"}' "$ev" "$TP" | CANARY_RESULTS_DIR="$T/replay-cx" sh -c "$cmd" >/dev/null 2>&1
      n=$((n + 1))
      st="$(cat "$T/replay-cx"/line1.$ev.1.*.status 2>/dev/null)"
      if [ -f "$(ls "$T/replay-cx"/env.$ev.1.*.txt 2>/dev/null | head -n 1)" ] && [ "$st" = "complete $first_bytes" ]; then :; else bad=1; printf '  %s: line-1 status [%s] from: %s\n' "$ev" "$st" "$cmd"; fi
    done
    [ "$bad" = 0 ] && check ok "codex: $n hook command strings from cdx_render_hooks replay and each leaves env file and line-1 copy" || check bad "codex: a replayed hook command left no capture"
  fi
  ( . "$CANARY_DIR/codex/identity/common.sh" && HOOKS_DIR="$T/with space/hooks" && cdx_render_hooks "$T/unsafe-cx.json" ) >/dev/null 2>"$T/unsafe-cx.err"; rc=$?
  if [ "$rc" != 0 ] && [ ! -s "$T/unsafe-cx.json" ]; then check ok "codex: a hooks dir that cannot ride in a shell-form command is refused (rc $rc, no hooks.json)"; else check bad "codex: unsafe hooks dir accepted (rc $rc)"; fi

  # Summarizers: attachment by name (event and pid). Sample captures are built here.
  mkcap() { # mkcap <dir>: a reversed interleaving, and file counters against line order
    mkdir -p "$1"
    printf '2026-11-20T10:00:00Z SessionStart 50\n2026-11-20T10:00:01Z PostToolUse 200\n2026-11-20T10:00:01Z PostToolUse 100\n2026-11-20T10:00:02Z Stop 4\n2026-11-20T10:00:03Z Stop 5\n' >"$1/fired.log"
    printf '{"session_id":"s","tool_name":"tSS"}' >"$1/payload.SessionStart.1.50.json"
    # pid 200's line was logged first, but pid 100 took the counter value 1
    printf '{"session_id":"s","tool_name":"t200"}' >"$1/payload.PostToolUse.2.200.json"
    printf '{"session_id":"s","tool_name":"t100"}' >"$1/payload.PostToolUse.1.100.json"
    # pid 4's line came first, but its file carries <n> 10 (numeric order puts 2 first)
    printf '{"session_id":"s","tool_name":"t10"}' >"$1/payload.Stop.10.4.json"
    printf '{"session_id":"s","tool_name":"t2"}' >"$1/payload.Stop.2.5.json"
  }
  mkcap2() { # mkcap2 <dir>: the same firings as an older capture, two-field lines
    mkdir -p "$1"
    printf '2026-11-20T10:00:00Z SessionStart\n2026-11-20T10:00:01Z PostToolUse\n2026-11-20T10:00:01Z PostToolUse\n2026-11-20T10:00:02Z Stop\n2026-11-20T10:00:03Z Stop\n' >"$1/fired.log"
    printf '{"session_id":"s","tool_name":"tSS"}' >"$1/payload.SessionStart.1.50.json"
    printf '{"session_id":"s","tool_name":"t200"}' >"$1/payload.PostToolUse.1.200.json"
    printf '{"session_id":"s","tool_name":"t100"}' >"$1/payload.PostToolUse.1.100.json"
    printf '{"session_id":"s","tool_name":"t10"}' >"$1/payload.Stop.10.4.json"
    printf '{"session_id":"s","tool_name":"t2"}' >"$1/payload.Stop.2.5.json"
  }
  row() { printf '%s\n' "$1" | awk -v n="$2" '$1 == n'; } # row <summary> <seq>
  for sd in claude-code codex; do
    SUM="$CANARY_DIR/$sd/identity/summarize.sh"
    cap="$T/sum-$sd"; mkcap "$cap"
    out="$("$SUM" "$cap" 2>&1)"
    case "$(row "$out" 2)" in *'"tool":"t200"'*) check ok "$sd summarizer: reversed interleaving, the first PostToolUse line (pid 200) takes pid 200's payload" ;; *) check bad "$sd summarizer: line 2 is [$(row "$out" 2)]" ;; esac
    case "$(row "$out" 3)" in *'"tool":"t100"'*) check ok "$sd summarizer: ... and the second (pid 100) takes pid 100's payload" ;; *) check bad "$sd summarizer: line 3 is [$(row "$out" 3)]" ;; esac
    case "$(row "$out" 4)" in *'"tool":"t10"'*) check ok "$sd summarizer: Stop line 1 (pid 4, file <n> 10) takes its own payload, not the lowest <n>" ;; *) check bad "$sd summarizer: line 4 is [$(row "$out" 4)]" ;; esac
    case "$(row "$out" 5)" in *'"tool":"t2"'*) check ok "$sd summarizer: Stop line 2 (pid 5, file <n> 2) takes its own payload" ;; *) check bad "$sd summarizer: line 5 is [$(row "$out" 5)]" ;; esac
    printf '%s\n' "$out" | grep -q WARNING && check bad "$sd summarizer: a warning on a cleanly named capture" || check ok "$sd summarizer: no warning when every line is named by pid"
    # a payload no line names
    printf '{"session_id":"s","tool_name":"torphan"}' >"$cap/payload.Stop.3.9.json"
    out="$("$SUM" "$cap" 2>&1)"
    printf '%s\n' "$out" | grep -q 'WARNING Stop: payload file payload.Stop.3.9.json is named by no fired.log line' && check ok "$sd summarizer: an orphan payload warns" || check bad "$sd summarizer: no warning for an orphan payload"
    case "$(row "$out" 4)$(row "$out" 5)" in *torphan*) check bad "$sd summarizer: the orphan was attached to a line" ;; *) check ok "$sd summarizer: ... and is attached to no line" ;; esac
    rm -f "$cap/payload.Stop.3.9.json"
    # a line whose pid has no payload file
    rm -f "$cap/payload.Stop.2.5.json"
    out="$("$SUM" "$cap" 2>&1)"
    printf '%s\n' "$out" | grep -q 'WARNING Stop: fired.log names pid 5 1 time(s) but 0 payload file(s) carry that pid' && check ok "$sd summarizer: a line whose pid has no payload file warns" || check bad "$sd summarizer: no warning for a line without a payload"
    printf '%s\n' "$out" | grep -q 'no payload file' && check ok "$sd summarizer: the unmatched firing says so" || check bad "$sd summarizer: unmatched firing not shown"
    # a pid repeated within one event
    rp="$T/rep-$sd"; mkdir -p "$rp"
    printf '2026-11-20T10:00:00Z Stop 7\n2026-11-20T10:00:01Z Stop 7\n' >"$rp/fired.log"
    printf '{"session_id":"s","tool_name":"r1"}' >"$rp/payload.Stop.1.7.json"
    printf '{"session_id":"s","tool_name":"r2"}' >"$rp/payload.Stop.2.7.json"
    out="$("$SUM" "$rp" 2>&1)"
    printf '%s\n' "$out" | grep -q 'WARNING Stop: pid 7 is repeated within this event' && check ok "$sd summarizer: a pid repeated within an event warns" || check bad "$sd summarizer: no warning for a repeated pid"
    case "$(row "$out" 1)$(row "$out" 2)" in *'"tool":"r1"'*'"tool":"r2"'*) check ok "$sd summarizer: ... and its lines take that pid's payloads in <n> order" ;; *) check bad "$sd summarizer: repeated pid attachment [$(row "$out" 1)] [$(row "$out" 2)]" ;; esac
    # an older capture: two-field lines fall back to counting, with a warning
    cap2="$T/sum2-$sd"; mkcap2 "$cap2"
    out="$("$SUM" "$cap2" 2>&1)"
    printf '%s\n' "$out" | grep -q 'WARNING PostToolUse: 2 fired.log line(s) carry no pid' && check ok "$sd summarizer: two-field lines warn that they fall back to counting" || check bad "$sd summarizer: no fallback warning"
    exp "$sd summarizer (two-field): the first PostToolUse line takes the lower pid of a repeated <n>" "$(row "$out" 2 | awk '/t100/ { print "t100" }')" "t100"
    exp "$sd summarizer (two-field): the second PostToolUse line takes the higher pid" "$(row "$out" 3 | awk '/t200/ { print "t200" }')" "t200"
    exp "$sd summarizer (two-field): Stop payloads attach in numeric order (2 before 10)" "$(row "$out" 4 | awk '/t2/ && !/t10/ { print "t2" }')$(row "$out" 5 | awk '/t10/ { print "t10" }')" "t2t10"
    printf '%s\n' "$out" | grep -q 'WARNING PostToolUse: the counter value(s) 1 appear in more than one payload file' && check ok "$sd summarizer (two-field): a repeated <n> warns" || check bad "$sd summarizer (two-field): no warning for a repeated <n>"
    rm -f "$cap2/payload.Stop.2.5.json"
    out="$("$SUM" "$cap2" 2>&1)"
    printf '%s\n' "$out" | grep -q 'WARNING Stop: fired.log has 2 line(s) without a pid but 1 payload file(s) no line names' && check ok "$sd summarizer (two-field): a count mismatch warns" || check bad "$sd summarizer (two-field): no warning for a count mismatch"
    # mixed: a line with a pid takes its payload by name, a two-field line the one left
    mx="$T/mix-$sd"; mkdir -p "$mx"
    printf '2026-11-20T10:00:00Z Stop\n2026-11-20T10:00:01Z Stop 9\n' >"$mx/fired.log"
    printf '{"session_id":"s","tool_name":"m9"}' >"$mx/payload.Stop.1.9.json"
    printf '{"session_id":"s","tool_name":"mold"}' >"$mx/payload.Stop.2.3.json"
    out="$("$SUM" "$mx" 2>&1)"
    case "$(row "$out" 1)$(row "$out" 2)" in *'"tool":"mold"'*'"tool":"m9"'*) check ok "$sd summarizer: a mixed fired.log: the pid line takes its own payload, the two-field line the one left" ;; *) check bad "$sd summarizer: mixed [$(row "$out" 1)] [$(row "$out" 2)]" ;; esac
    # a payload name the logger does not write
    echo '{}' >"$cap/payload.Odd.json"
    out="$("$SUM" "$cap" 2>&1)"
    printf '%s\n' "$out" | grep -q 'WARNING payload file payload.Odd.json does not have the <Event>.<n>.<pid> name' && check ok "$sd summarizer: a payload name the logger does not write warns" || check bad "$sd summarizer: no warning for an unrecognised payload name"
  done

  # The probes (which read only the first two fields of fired.log) summarize a run dir
  # with three-field lines exactly as one with two-field lines. probe_summary is the
  # fired-events part of the probes' findings, called the way claude-code/probe.sh and
  # codex/probe.sh call it.
  if grep -q 'canary_fired_summary "$RESULTS_DIR/fired.log" | while read -r ev cnt' "$CANARY_DIR/claude-code/probe.sh" \
     && grep -q 'canary_fired_summary "$RESULTS_DIR/fired.log" | while read -r ev cnt' "$CANARY_DIR/codex/probe.sh"; then
    check ok "the probes call canary_fired_summary the way this test does"
  else
    check bad "the probes' fired-events code changed: this test no longer mirrors it"
  fi
  probe_summary() { # probe_summary <run-dir>
    ( . "$CANARY_DIR/lib.sh"
      printf 'fired events: %s\n' "$(canary_unique_events "$1/fired.log")"
      canary_fired_summary "$1/fired.log" | while read -r ev cnt; do [ -n "$ev" ] && printf '| %s | %s |\n' "$ev" "$cnt"; done )
  }
  mkdir -p "$T/pr3" "$T/pr2"
  printf '2026-11-20T10:00:00Z SessionStart 11\n2026-11-20T10:00:01Z PostToolUse 12\n2026-11-20T10:00:01Z PostToolUse 13\n2026-11-20T10:00:02Z Stop 14\n' >"$T/pr3/fired.log"
  printf '2026-11-20T10:00:00Z SessionStart\n2026-11-20T10:00:01Z PostToolUse\n2026-11-20T10:00:01Z PostToolUse\n2026-11-20T10:00:02Z Stop\n' >"$T/pr2/fired.log"
  p3="$(probe_summary "$T/pr3")"; p2="$(probe_summary "$T/pr2")"
  if [ -n "$p3" ] && [ "$p3" = "$p2" ] && printf '%s\n' "$p3" | grep -q '| PostToolUse | 2 |'; then
    check ok "probe summary of three-field fired.log lines equals that of two-field lines ($(printf '%s' "$p3" | tr '\n' ' '))"
  else
    check bad "probe summary differs: three-field [$p3] two-field [$p2]"
  fi

  # Codex summarizer: the line-1 copy against the payload's own transcript_path.
  UA="$(printf '%s-%s-%s-%s-%s' 11111111 2222 3333 4444 555555555555)"
  UB="$(printf '%s-%s-%s-%s-%s' 66666666 7777 8888 9999 000000000000)"
  mkl1() { # mkl1 <name> <payload-json> <line1-id>
    local d="$T/l1sum-$1"
    mkdir -p "$d"
    printf '2026-11-20T10:00:00Z SessionStart 50\n' >"$d/fired.log"
    printf '%s' "$2" >"$d/payload.SessionStart.1.50.json"
    printf 'complete 60\n' >"$d/line1.SessionStart.1.50.status"
    printf '{"type":"session_meta","payload":{"id":"%s","source":"exec"}}\n' "$3" >"$d/line1.SessionStart.1.50.jsonl"
    "$CANARY_DIR/codex/identity/summarize.sh" "$d" 2>&1
  }
  RA="/x/rollout-2026-11-20T10-00-00-$UA.jsonl"; RB="/x/rollout-2026-11-20T10-00-00-$UB.jsonl"
  out="$(mkl1 same "{\"session_id\":\"$UA\",\"transcript_path\":\"$RA\"}" "$UA")"
  case "$out" in *'LOGGER ERROR'*) check bad "codex summarizer: a matching line-1 id was flagged" ;; *) check ok "codex summarizer: a matching line-1 id is not flagged" ;; esac
  out="$(mkl1 diff "{\"session_id\":\"$UA\",\"transcript_path\":\"$RA\"}" "$UB")"
  case "$out" in *'LOGGER ERROR: line-1 id differs'*) check ok "codex summarizer: a line-1 id that is not the transcript_path thread is a logger error" ;; *) check bad "codex summarizer: mismatch not flagged" ;; esac
  out="$(mkl1 nested "{\"session_id\":\"$UA\",\"x\":{\"transcript_path\":\"$RB\"}}" "$UB")"
  case "$out" in *'LOGGER ERROR: a line-1 copy exists but the payload has no top-level'*) check ok "codex summarizer: a copy beside a payload with only a nested transcript_path is a logger error" ;; *) check bad "codex summarizer: nested-only payload not flagged" ;; esac
fi

# No results dir literal in this script is an absolute path: every destination is
# under $T. (The pattern is assembled here so this line does not match itself.)
pat="CANARY_RESULTS_DIR=""/"
n="$(grep -c -- "$pat" "${BASH_SOURCE[0]}")"
exp "no absolute results dir literal in this script" "$n" "0"

if find "$T" -name '.*.tmp.*' -o -name '.line1.*' | grep -q .; then fail "temp files left behind"; else pass "no temp files left behind"; fi
if [ "$FAIL" = 0 ]; then echo "logger-smoke: all checks passed"; else echo "logger-smoke: FAILED"; fi
exit "$FAIL"
