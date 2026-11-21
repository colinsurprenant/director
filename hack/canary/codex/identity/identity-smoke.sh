#!/usr/bin/env bash
# identity-smoke.sh — smoke test of the identity row scripts of both harnesses
# (claude-code/identity/{attendance,s-rows,m-session,m-project}.sh and
# codex/identity/{s-rows,m-session,m-service}.sh) against STUB claude and codex
# binaries in a temp dir. No harness is ever started: the stubs record what they
# were launched with and exit, HOME is a temp dir with a fake auth.json, and
# nothing is written outside the temp dir (m-service.sh makes and removes one
# short socket dir under /tmp, its documented behaviour, even in --dry-run).
#
# Usage: identity-smoke.sh      (IDENTITY_SMOKE_CAP=SECONDS changes the per-case cap, default 30)
#
# Checks, for every script that takes the option or has the dir:
#   - a label, surface or arm with "/" or "..", or one that starts with "." or "-",
#     is refused; so is a capture dir that is a symlink;
#   - an --out or --project with a ".." component is refused;
#   - a capture dir that already holds files is refused (the scripted scripts
#     refuse up front, before any run, whichever arm it is), while another capture
#     in the same --out is accepted, and the summarize mode (m-project.sh
#     --summarize) reads a non-empty capture;
#   - an option with no value is a usage error (exit 2), never a hang;
#   - nothing was launched by any refusal;
#   - every launch of the scripts, seen from the stub (a real, non-dry-run flow),
#     has DIRECTOR_DISABLE=1 and none of the caller's session ids, and the
#     capture's command.txt says the same; m-service.sh's service and client are
#     the exception and carry DIRECTOR_DISABLE and CLAUDE_CODE_SESSION_ID per arm
#     (read from its --dry-run lines).
set -uo pipefail
unset CDPATH

HERE="$(CDPATH= cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)"
CANARY_DIR="$(CDPATH= cd -- "$HERE/../.." && pwd)"
CC="$CANARY_DIR/claude-code/identity"
CX="$CANARY_DIR/codex/identity"
# shellcheck source=../../lib.sh
. "$CANARY_DIR/lib.sh"

for c in jq python3 git; do
  canary_have "$c" || { printf 'identity-smoke: needs %s\n' "$c" >&2; exit 2; }
done
T="$(mktemp -d "${TMPDIR:-/tmp}/canary-identity-smoke.XXXXXX")" || exit 1
trap 'chmod -R u+rwx "$T" 2>/dev/null; rm -rf -- "$T"' EXIT
T="$(CDPATH= cd -- "$T" && pwd -P)"
if canary_in_git_worktree "$T"; then
  printf 'identity-smoke: the temp dir %s is inside a git work tree (or cannot be shown to be outside one); set TMPDIR elsewhere\n' "$T" >&2
  exit 2
fi
# Each case runs under a cap (a script that loops on a missing value would hang
# the test); IDENTITY_SMOKE_CAP overrides the 30 seconds.
TO=()
if canary_have timeout; then TO=(timeout "${IDENTITY_SMOKE_CAP:-30}"); elif canary_have gtimeout; then TO=(gtimeout "${IDENTITY_SMOKE_CAP:-30}"); fi

FAIL=0
pass() { printf 'PASS %s\n' "$1"; }
fail() { printf 'FAIL %s\n' "$1"; FAIL=1; }

# --- stubs, a fake HOME, a clean caller environment -------------------------------
mkdir -p "$T/stubs" "$T/fakehome/.codex" "$T/launches" "$T/cwd"
printf '{}\n' >"$T/fakehome/.codex/auth.json"
# A stub prints its version, answers --help with the bypass flag, and otherwise
# records its environment (sorted) and arguments in launches/ and exits 0.
stub() { # stub <name> <version line>
  cat >"$T/stubs/$1" <<STUB
#!/bin/sh
case "\$1" in
  --version) echo "$2"; exit 0 ;;
esac
for a in "\$@"; do
  [ "\$a" = --help ] && { echo "--dangerously-bypass-hook-trust"; exit 0; }
done
f="$T/launches/$1.\$\$"
env | sort >"\$f.env"
echo "\$@" >"\$f.args"
exit 0
STUB
  chmod +x "$T/stubs/$1"
}
stub claude "2.1.999 (Claude Code)"
stub codex "codex-cli 0.999.0"
export HOME="$T/fakehome"
export PATH="$T/stubs:$PATH"
# The caller's ids: none of them may reach a launch (every launch is env -i).
export CLAUDE_CODE_SESSION_ID=leak-cc CODEX_THREAD_ID=leak-cx OPENCODE_SESSION_ID=leak-oc CLAUDE_CODE_SESSION_ATTENDED=9 CLAUDE_CODE_ENTRYPOINT=leak-ep
unset DIRECTOR_DISABLE

launched() { ls "$T/launches" 2>/dev/null | grep -c '\.env$' | tr -d ' '; }

# r <name> <want> <needle> <cmd...>: run (30 s cap, stdin closed); want is
# "refuse" (nonzero, not a timeout, output has <needle>) or "ok" (exit 0).
r() {
  local name="$1" want="$2" needle="$3" out rc
  shift 3
  out="$("${TO[@]+"${TO[@]}"}" "$@" 2>&1 </dev/null)"; rc=$?
  LAST_OUT="$out"
  if [ "$rc" = 124 ]; then fail "$name: hung (timeout)"; return 1; fi
  case "$want" in
    refuse)
      if [ "$rc" != 0 ] && printf '%s\n' "$out" | grep -qF -- "$needle"; then pass "$name"; else fail "$name: rc $rc, wanted a refusal mentioning [$needle]; got: $(printf '%s' "$out" | head -n 3 | tr '\n' '|')"; fi ;;
    ok)
      if [ "$rc" = 0 ]; then pass "$name"; else fail "$name: rc $rc, wanted 0; got: $(printf '%s' "$out" | head -n 3 | tr '\n' '|')"; fi ;;
  esac
}
nonempty() { mkdir -p "$1" && printf x >"$1/held"; }

COMP='must be one path component'
DOTS='has a ".." component'
HELD='already holds files'
NEEDV='needs a value'

# --- Claude Code ------------------------------------------------------------------
O="$T/cc-out"
B_ATT=(--pty-cwd "$T/cwd" --dry-run)
r "cc attendance: --out with .."        refuse "$DOTS" "$CC/attendance.sh" --out "$T/cc-x/../cc-y" "${B_ATT[@]}"
for opt in --out --pty-cwd --model; do
  r "cc attendance: $opt without a value" refuse "$NEEDV" "$CC/attendance.sh" "${B_ATT[@]}" "$opt"
  r "cc s-rows: $opt without a value"     refuse "$NEEDV" "$CC/s-rows.sh" "${B_ATT[@]}" "$opt"
done
nonempty "$O-a/cc-e-i"
r "cc attendance: an arm dir that holds files" refuse "$HELD" "$CC/attendance.sh" --out "$O-a" "${B_ATT[@]}"
nonempty "$O-b/i-agent"
r "cc s-rows: the LAST arm holds files, refused before any run" refuse "$HELD" "$CC/s-rows.sh" --out "$O-b" "${B_ATT[@]}"
case "$LAST_OUT" in *'dry-run:'*) fail "cc s-rows: an arm was planned before the refusal" ;; *) pass "cc s-rows: nothing planned before the refusal" ;; esac
mkdir -p "$O-c" "$T/elsewhere"; ln -s "$T/elsewhere" "$O-c/cc-e-p"
r "cc attendance: an arm dir that is a symlink" refuse "symbolic link" "$CC/attendance.sh" --out "$O-c" "${B_ATT[@]}"
nonempty "$O-d/some-other-capture"
r "cc attendance: another capture in the same --out is fine" ok "" "$CC/attendance.sh" --out "$O-d" "${B_ATT[@]}"
case "$LAST_OUT" in *'DIRECTOR_DISABLE=1'*) pass "cc attendance: --dry-run lines show DIRECTOR_DISABLE=1" ;; *) fail "cc attendance: --dry-run lines lack DIRECTOR_DISABLE=1" ;; esac
r "cc s-rows: a dry run twice in one --out (nothing was created)" ok "" "$CC/s-rows.sh" --out "$O-d" "${B_ATT[@]}"
r "cc s-rows: ... and again" ok "" "$CC/s-rows.sh" --out "$O-d" "${B_ATT[@]}"

B_SES=(--cwd "$T/cwd" --dry-run)
for lab in a/b ../x .. . a..b .hidden -dash "" "a b"; do
  r "cc m-session: --label [$lab]" refuse "$COMP" "$CC/m-session.sh" --out "$O-s" "${B_SES[@]}" --label "$lab"
done
r "cc m-session: --out with .."  refuse "$DOTS" "$CC/m-session.sh" --out "$T/cc-x/../cc-z" "${B_SES[@]}"
for opt in --out --cwd --label --model; do
  r "cc m-session: $opt without a value" refuse "$NEEDV" "$CC/m-session.sh" "${B_SES[@]}" "$opt"
done
nonempty "$O-s/taken"
r "cc m-session: a label that holds files" refuse "$HELD" "$CC/m-session.sh" --out "$O-s" "${B_SES[@]}" --label taken
r "cc m-session: another label in the same --out" ok "" "$CC/m-session.sh" --out "$O-s" "${B_SES[@]}" --label second
case "$LAST_OUT" in *'DIRECTOR_DISABLE=1'*) pass "cc m-session: --dry-run line shows DIRECTOR_DISABLE=1" ;; *) fail "cc m-session: --dry-run line lacks DIRECTOR_DISABLE=1" ;; esac

# m-project: prepare writes files (no --dry-run), so use real temp dirs.
PO="$T/cc-proj-out"
r "cc m-project: --surface a/b"  refuse "$COMP" "$CC/m-project.sh" --out "$PO" --project "$T/p0" --surface a/b
r "cc m-project: --surface .."   refuse "$COMP" "$CC/m-project.sh" --out "$PO" --project "$T/p0" --surface ..
r "cc m-project: --surface a..b" refuse "$COMP" "$CC/m-project.sh" --out "$PO" --project "$T/p0" --surface a..b
r "cc m-project: --out with .."  refuse "$DOTS" "$CC/m-project.sh" --out "$T/cc-x/../cc-q" --project "$T/p0" --surface desk
r "cc m-project: --project with .." refuse "$DOTS" "$CC/m-project.sh" --out "$PO" --project "$T/pp/../p0" --surface desk
for opt in --out --project --surface; do
  r "cc m-project: $opt without a value" refuse "$NEEDV" "$CC/m-project.sh" --out "$PO" --project "$T/p0" --surface desk "$opt"
done
[ ! -e "$T/p0" ] && pass "cc m-project: no project dir left by the refusals" || fail "cc m-project: a refusal left $T/p0"
r "cc m-project: first surface" ok "" "$CC/m-project.sh" --out "$PO" --project "$T/p1" --surface desktop
[ -f "$T/p1/.claude/settings.json" ] && pass "cc m-project: settings written" || fail "cc m-project: no settings"
mkdir -p "$PO/cc-e-desktop" && printf '2026-11-20T10:00:00Z SessionStart\n' >"$PO/cc-e-desktop/fired.log"
r "cc m-project: a surface whose capture holds files" refuse "$HELD" "$CC/m-project.sh" --out "$PO" --project "$T/p2" --surface desktop
[ ! -e "$T/p2" ] && pass "cc m-project: no project dir left by that refusal" || fail "cc m-project: that refusal left $T/p2"
r "cc m-project: a second surface in the same --out" ok "" "$CC/m-project.sh" --out "$PO" --project "$T/p3" --surface ide-vscode
r "cc m-project: --summarize reads a non-empty capture" ok "" "$CC/m-project.sh" --out "$PO" --surface desktop --summarize
r "cc m-project: --summarize still refuses a bad surface" refuse "$COMP" "$CC/m-project.sh" --out "$PO" --surface a/b --summarize
mkdir -p "$T/pnon" && printf x >"$T/pnon/f"
r "cc m-project: --project that is not empty" refuse "not an empty directory" "$CC/m-project.sh" --out "$PO" --project "$T/pnon" --surface other

# --- Codex ------------------------------------------------------------------------
X="$T/cx-out"
B_CS=(--dry-run)
r "cx s-rows: --out with .." refuse "$DOTS" "$CX/s-rows.sh" --out "$T/cx-x/../cx-y" "${B_CS[@]}"
for opt in --out --model --effort; do
  r "cx s-rows: $opt without a value" refuse "$NEEDV" "$CX/s-rows.sh" "${B_CS[@]}" "$opt"
done
nonempty "$X-a/cx-e"
r "cx s-rows: the LAST arm holds files, refused before any run" refuse "$HELD" "$CX/s-rows.sh" --out "$X-a" "${B_CS[@]}"
case "$LAST_OUT" in *'dry-run:'*) fail "cx s-rows: an arm was planned before the refusal" ;; *) pass "cx s-rows: nothing planned before the refusal" ;; esac
mkdir -p "$X-b"; ln -s "$T/elsewhere" "$X-b/cx-a"
r "cx s-rows: an arm dir that is a symlink" refuse "symbolic link" "$CX/s-rows.sh" --out "$X-b" "${B_CS[@]}"
nonempty "$X-c/cx-k-service-exports"
r "cx s-rows: another capture in the same --out is fine" ok "" "$CX/s-rows.sh" --out "$X-c" "${B_CS[@]}"
case "$LAST_OUT" in *'DIRECTOR_DISABLE=1'*) pass "cx s-rows: --dry-run lines show DIRECTOR_DISABLE=1" ;; *) fail "cx s-rows: --dry-run lines lack DIRECTOR_DISABLE=1" ;; esac

for lab in a/b ../x .. . a..b .hidden -dash "a b"; do
  r "cx m-session: --label [$lab]" refuse "$COMP" "$CX/m-session.sh" --out "$X-s" "${B_CS[@]}" --label "$lab"
done
r "cx m-session: --out with .." refuse "$DOTS" "$CX/m-session.sh" --out "$T/cx-x/../cx-z" "${B_CS[@]}"
for opt in --out --mode --label --prompt --model --effort; do
  r "cx m-session: $opt without a value" refuse "$NEEDV" "$CX/m-session.sh" --out "$X-s" "${B_CS[@]}" "$opt"
done
nonempty "$X-s/taken"
r "cx m-session: a label that holds files" refuse "$HELD" "$CX/m-session.sh" --out "$X-s" "${B_CS[@]}" --label taken
nonempty "$X-s/forky-exec-parent"
r "cx m-session: the exec parent of a fork holds files" refuse "$HELD" "$CX/m-session.sh" --out "$X-s" "${B_CS[@]}" --mode exec-fork --label forky
r "cx m-session: a fresh run does not mind that parent dir" ok "" "$CX/m-session.sh" --out "$X-s" "${B_CS[@]}" --label forky
r "cx m-session: another label in the same --out" ok "" "$CX/m-session.sh" --out "$X-s" "${B_CS[@]}" --label second
case "$LAST_OUT" in *'DIRECTOR_DISABLE=1'*) pass "cx m-session: --dry-run line shows DIRECTOR_DISABLE=1" ;; *) fail "cx m-session: --dry-run line lacks DIRECTOR_DISABLE=1" ;; esac

for arm in service-exports client-exports; do
  r "cx m-service: --out with .. ($arm)" refuse "$DOTS" "$CX/m-service.sh" --out "$T/cx-x/../cx-w" --arm "$arm" "${B_CS[@]}"
done
r "cx m-service: --arm a/b" refuse "--arm must be" "$CX/m-service.sh" --out "$X-m" --arm a/b "${B_CS[@]}"
r "cx m-service: --arm .."  refuse "--arm must be" "$CX/m-service.sh" --out "$X-m" --arm .. "${B_CS[@]}"
for opt in --out --arm --trust --prompt --model --effort; do
  r "cx m-service: $opt without a value" refuse "$NEEDV" "$CX/m-service.sh" --out "$X-m" --arm service-exports "${B_CS[@]}" "$opt"
done
nonempty "$X-m/cx-k-service-exports"
r "cx m-service: an arm capture that holds files" refuse "$HELD" "$CX/m-service.sh" --out "$X-m" --arm service-exports "${B_CS[@]}"
nonempty "$X-m2/cx-k-client-exports-trust-round"
r "cx m-service: the trust-round capture of that arm holds files" refuse "$HELD" "$CX/m-service.sh" --out "$X-m2" --arm client-exports --trust in-product "${B_CS[@]}"
r "cx m-service: that dir does not matter with --trust bypass" ok "" "$CX/m-service.sh" --out "$X-m2" --arm client-exports "${B_CS[@]}"
# per arm: the variables under test ride on one side only
r "cx m-service: service-exports dry run" ok "" "$CX/m-service.sh" --out "$X-m3" --arm service-exports "${B_CS[@]}"
svc="$(printf '%s\n' "$LAST_OUT" | grep 'dry-run: service:')"; cli="$(printf '%s\n' "$LAST_OUT" | grep 'dry-run: client:')"
case "$svc" in *DIRECTOR_DISABLE=1*CLAUDE_CODE_SESSION_ID=canary-cxk-dummy-service-exports*) pass "cx m-service: service-exports: the service carries DIRECTOR_DISABLE and the dummy id" ;; *) fail "cx m-service: service-exports service line: $svc" ;; esac
case "$cli" in *DIRECTOR_DISABLE*|*CLAUDE_CODE_SESSION_ID*) fail "cx m-service: service-exports: the client carries a variable under test: $cli" ;; *) pass "cx m-service: service-exports: the client carries neither" ;; esac
r "cx m-service: client-exports dry run" ok "" "$CX/m-service.sh" --out "$X-m3" --arm client-exports "${B_CS[@]}"
svc="$(printf '%s\n' "$LAST_OUT" | grep 'dry-run: service:')"; cli="$(printf '%s\n' "$LAST_OUT" | grep 'dry-run: client:')"
case "$cli" in *DIRECTOR_DISABLE=1*CLAUDE_CODE_SESSION_ID=canary-cxk-dummy-client-exports*) pass "cx m-service: client-exports: the client carries DIRECTOR_DISABLE and the dummy id" ;; *) fail "cx m-service: client-exports client line: $cli" ;; esac
case "$svc" in *DIRECTOR_DISABLE*|*CLAUDE_CODE_SESSION_ID*) fail "cx m-service: client-exports: the service carries a variable under test: $svc" ;; *) pass "cx m-service: client-exports: the service carries neither" ;; esac
r "cx m-service: the dry run leaves nothing in --out" ok "" "$CX/m-service.sh" --out "$X-m3" --arm client-exports "${B_CS[@]}"
[ -z "$(ls -A "$X-m3")" ] && pass "cx m-service: --out is empty after dry runs" || fail "cx m-service: a dry run left $(ls "$X-m3" | tr '\n' ' ')"
r "cx m-service: the trust round dry run" ok "" "$CX/m-service.sh" --out "$X-m3" --arm client-exports --trust in-product "${B_CS[@]}"
tr_line="$(printf '%s\n' "$LAST_OUT" | grep -F 'cx-k-client-exports-trust-round' | head -n 1)"
case "$tr_line" in *'DIRECTOR_DISABLE=1'*) pass "cx m-service: the trust round is per arm (cx-k-<arm>-trust-round) and launches with DIRECTOR_DISABLE=1" ;; *) fail "cx m-service: trust round line: $tr_line" ;; esac

# --- nothing was launched by any refusal or dry run --------------------------------
[ "$(launched)" = 0 ] && pass "no stub harness was launched by any refusal or dry run" || fail "$(launched) stub launch(es) during refusals and dry runs"

# --- real flows against the stubs: the launch environment -----------------------------
# check_launches <name> <expected count> [required var...]: every launch since the
# last reset has DIRECTOR_DISABLE=1, none of the caller's ids, and the variables given.
check_launches() {
  local name="$1" want="$2" f v bad=0 got
  shift 2
  got="$(launched)"
  [ "$got" = "$want" ] || { fail "$name: $got launches, wanted $want"; return; }
  for f in "$T/launches"/*.env; do
    [ -f "$f" ] || continue
    grep -qx 'DIRECTOR_DISABLE=1' "$f" || { bad=1; printf '  %s lacks DIRECTOR_DISABLE=1\n' "${f##*/}"; }
    if grep -qE '^(CLAUDE_CODE_SESSION_ID|CODEX_THREAD_ID|OPENCODE_SESSION_ID|CLAUDE_CODE_SESSION_ATTENDED|CLAUDE_CODE_ENTRYPOINT)=' "$f"; then bad=1; printf '  %s carries a caller session variable\n' "${f##*/}"; fi
    for v in "$@"; do grep -q "^$v=" "$f" || { bad=1; printf '  %s lacks %s\n' "${f##*/}" "$v"; }; done
  done
  [ "$bad" = 0 ] && pass "$name: $got launch(es), each with DIRECTOR_DISABLE=1 and none of the caller's ids" || fail "$name: launch environment"
}
# every command.txt under <dir> says DIRECTOR_DISABLE=1 (what it records is what ran)
check_notes() {
  local name="$1" dir="$2" f n=0 bad=0
  for f in "$dir"/*/command.txt; do
    [ -f "$f" ] || continue
    n=$((n + 1))
    grep -q '^command: env -i .*DIRECTOR_DISABLE=1 ' "$f" || { bad=1; printf '  %s does not record DIRECTOR_DISABLE=1\n' "$f"; }
  done
  [ "$n" -gt 0 ] && [ "$bad" = 0 ] && pass "$name: $n command.txt record the launch environment" || fail "$name: command.txt ($n found)"
}
reset() { rm -rf "$T/launches"; mkdir -p "$T/launches"; }

reset
r "cc attendance (stub claude)" ok "" "$CC/attendance.sh" --out "$T/f-cc1" --pty-cwd "$T/cwd"
check_launches "cc attendance" 2
check_notes "cc attendance" "$T/f-cc1"
reset
r "cc s-rows (stub claude)" ok "" "$CC/s-rows.sh" --out "$T/f-cc2" --pty-cwd "$T/cwd"
check_launches "cc s-rows" 5
check_notes "cc s-rows" "$T/f-cc2"
reset
TERM=xterm-smoke r "cc m-session (stub claude)" ok "" "$CC/m-session.sh" --out "$T/f-cc3" --cwd "$T/cwd" --label first
check_launches "cc m-session" 1
grep -qx 'TERM=xterm-smoke' "$T"/launches/*.env && grep -q 'TERM=xterm-smoke DIRECTOR_DISABLE=1' "$T/f-cc3/first/command.txt" && pass "cc m-session: the TERM it launched with is the TERM it recorded" || fail "cc m-session: TERM launched/recorded differ"
check_notes "cc m-session" "$T/f-cc3"
reset
r "cx s-rows (stub codex)" ok "" "$CX/s-rows.sh" --out "$T/f-cx1"
check_launches "cx s-rows" 2 CODEX_HOME CANARY_RESULTS_DIR
check_notes "cx s-rows" "$T/f-cx1"
reset
TERM=xterm-smoke r "cx m-session fresh, interactive (stub codex)" ok "" "$CX/m-session.sh" --out "$T/f-cx2" --label first
check_launches "cx m-session (interactive)" 1 CODEX_HOME CANARY_RESULTS_DIR
grep -qx 'TERM=xterm-smoke' "$T"/launches/*.env && grep -q 'TERM=xterm-smoke DIRECTOR_DISABLE=1' "$T/f-cx2/first/command.txt" && pass "cx m-session: the TERM it launched with is the TERM it recorded" || fail "cx m-session: TERM launched/recorded differ"
check_notes "cx m-session" "$T/f-cx2"
r "cx m-session: a second capture in the same --out, after a real one" ok "" "$CX/m-session.sh" --out "$T/f-cx2" --label second
r "cx m-session: the same label again is refused" refuse "$HELD" "$CX/m-session.sh" --out "$T/f-cx2" --label first

if [ "$FAIL" = 0 ]; then echo "identity-smoke: all checks passed"; else echo "identity-smoke: FAILED"; fi
exit "$FAIL"
