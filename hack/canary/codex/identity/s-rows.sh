#!/usr/bin/env bash
# s-rows.sh — the scripted Codex arms of the identity canary rows, with the repo's
# own logging hook (hooks/logger.sh, line-1 copy on):
#   CX-A  `codex exec`: hook session_id, the shell's CODEX_THREAD_ID, rollout line 1 id
#   CX-B  is line 1 of transcript_path readable when SessionStart(startup) runs
#   CX-C  (exec parent) does a subagent spawn fire SessionStart, with which
#         transcript_path and session_id
#   CX-D  the hook source of `codex exec resume <id>`
#   CX-E  the hook source and session_id of `codex exec fork <id>`, beside the
#         fork's own line 1
#   CX-G  (exec resume) at a resume start, does line 1's id equal the hook
#         session_id: the same capture as CX-D
#
# Usage:
#   s-rows.sh --out DIR [--model NAME] [--effort LEVEL] [--dry-run]
#     --out     output dir (absolute, no ".." component, outside any git work
#               tree; created). The captures are RAW (line 1 can hold
#               instructions and account data). It may hold other captures; the
#               four below must not exist yet (refused up front otherwise, empty
#               or not: the logger appends, so a reused dir would mix two runs)
#     --model   default gpt-5.6-luna      --effort  default low
#     --dry-run set up, print the codex commands, run nothing, clean up
#
# Needs a Codex whose exec, exec resume, exec fork, resume and fork accept
# --dangerously-bypass-hook-trust (it checks), and ~/.codex/auth.json. The flag
# is in every codex command below by design: a permission layer that refuses it
# refuses this script; run it from a shell that allows it. Every launch is
# `env -i` with HOME, PATH, USER, TERM, DIRECTOR_DISABLE=1, CODEX_HOME and
# CANARY_RESULTS_DIR.
#
# Captures: <out>/cx-a  cx-c  cx-d  cx-e  (each: command.txt, stdout.txt,
# stderr.txt, fired.log, payload.*, env.*, line1.*), <out>/auth-check.txt, and
# <out>/s-rows-summary.txt, printed at the end: per row the values that select
# its outcome, for the arms THIS run created. The outcome itself is chosen
# afterwards, against the row's text. Exit 0 when every arm launched and ended
# cleanly, whatever they showed; exit 1 when a launch failed (the summary marks the
# arm with its status; see common.sh for the launch statuses).
set -uo pipefail
unset CDPATH
# shellcheck source=common.sh
. "$(CDPATH= cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)/common.sh"

OUT_ARG="" MODEL=gpt-5.6-luna EFFORT=low
while [ "$#" -gt 0 ]; do
  case "$1" in
    --out) cdx_val "$#" "$1"; OUT_ARG="$2"; shift 2 ;;
    --model) cdx_val "$#" "$1"; MODEL="$2"; shift 2 ;;
    --effort) cdx_val "$#" "$1"; EFFORT="$2"; shift 2 ;;
    --dry-run) CDX_DRY=1; shift ;;
    -h|--help) sed -n '2,/^set -uo/p' "${BASH_SOURCE[0]}" | grep -E '^#' | sed -E 's/^# ?//'; exit 0 ;;
    *) cdx_die "unknown argument: $1 (try --help)" 2 ;;
  esac
done
[ -n "$OUT_ARG" ] || cdx_die "--out is required" 2
cdx_safe_path "$MODEL" "--model"
cdx_safe_path "$EFFORT" "--effort"
cdx_need codex jq
CODEX_VERSION="$(codex --version 2>/dev/null | awk '{print $NF; exit}')"
cdx_prepare_out "$OUT_ARG"
cdx_preflight cx-a cx-c cx-d cx-e
cdx_check_flags

trap cdx_cleanup EXIT
trap 'exit 130' INT TERM HUP
cdx_make_home "$MODEL" "$EFFORT"
cdx_log "codex $CODEX_VERSION, model $MODEL ($EFFORT), out $CDX_OUT"

# shellcheck disable=SC2016
P_TID='Run the shell command: echo TID=$CODEX_THREAD_ID  then reply with the single word ok'
# shellcheck disable=SC2016
# The logger's SessionStart hook injects a CANARY-TOKEN- instruction (the probe's
# injection check). A prompt that does not account for it can lose to it: the
# first run of this arm answered with the token alone and never spawned. So the
# prompt says where the token goes.
P_SUB='Spawn exactly one subagent. Tell it to run the shell command: echo CHILD_TID=$CODEX_THREAD_ID  and to report the output. Wait for the subagent to finish. Only then reply with the single word ok, followed by any CANARY-TOKEN- string from your context'

# CX-A, CX-B: a fresh exec run.
cdx_arm cdx_run cx-a "$CDX_WS" exec "$CDX_BYPASS" --sandbox workspace-write -C "$CDX_WS" "$P_TID"
# CX-C (exec parent): a subagent spawn.
cdx_arm cdx_run cx-c "$CDX_WS" exec "$CDX_BYPASS" --sandbox workspace-write -C "$CDX_WS" "$P_SUB"

# CX-D and CX-G (exec resume), CX-E (exec fork) of cx-a's thread. exec resume and
# exec fork have no -C: they run from the scratch workspace.
ID_A="$(cdx_hook_thread "$CDX_OUT/cx-a")"
[ "$CDX_DRY" = 1 ] && ID_A="<thread of cx-a>"
if [ -n "$ID_A" ]; then
  cdx_arm cdx_run cx-d "$CDX_WS" exec resume "$CDX_BYPASS" "$ID_A" "$P_TID"
  cdx_arm cdx_run cx-e "$CDX_WS" exec fork "$CDX_BYPASS" "$ID_A" "$P_TID"
else
  cdx_log "cx-a captured no SessionStart: no thread id to resume or fork; cx-d and cx-e are skipped"
fi

[ "$CDX_DRY" = 1 ] && { cdx_log "dry run: nothing was run"; exit 0; }

# --- facts ---------------------------------------------------------------------
L1FIELDS='.payload | {id, session_id, source, thread_source, originator, parent_thread_id, forked_from_id} | with_entries(select(.value != null))'

# printed_tids <dir>: ids the tool shell printed (TID= / CHILD_TID=), by PostToolUse payload.
printed_tids() {
  local f
  for f in "$1"/payload.PostToolUse.*.json; do
    [ -f "$f" ] || continue
    printf '    %s: payload session_id %s; shell printed [%s]\n' "${f##*/}" \
      "$(jq -r '.session_id // "none"' "$f")" \
      "$(jq -r 'tojson' "$f" | grep -oE '(CHILD_)?TID=[0-9a-f-]{36}' | sort -u | tr '\n' ' ' | sed 's/ $//')"
  done
}

# line1_facts <dir>: per SessionStart, the logger's status against what is in the
# rollout now.
line1_facts() {
  local f base tp st cap now
  for f in "$1"/payload.SessionStart.*.json; do
    [ -f "$f" ] || continue
    base="${f##*/payload.}"; base="${base%.json}"
    tp="$(jq -r '.transcript_path // empty' "$f" 2>/dev/null)"
    st="$(cat "$1/line1.$base.status" 2>/dev/null || echo '(no status file)')"
    cap="-"; now="-"
    [ -f "$1/line1.$base.jsonl" ] && cap="$(wc -c <"$1/line1.$base.jsonl" | tr -d ' ')"
    [ -n "$tp" ] && [ -f "$tp" ] && now="$(head -n 1 "$tp" | wc -c | tr -d ' ')"
    printf '    SessionStart %s: payload transcript_path %s; logger status [%s]; bytes captured %s; line 1 bytes in the rollout after the run %s\n' \
      "$base" "$([ -n "$tp" ] && echo present || (jq -e 'has("transcript_path")' "$f" >/dev/null 2>&1 && echo null-or-empty || echo absent))" "$st" "$cap" "$now"
  done
}

# rollout_table: line-1 selection fields of every rollout in the scratch home.
rollout_table() {
  local f
  while IFS= read -r f; do
    printf '    rollout %s: %s\n' "$(cdx_rollout_id "$f")" "$(head -n 1 "$f" | jq -c "$L1FIELDS" 2>/dev/null || echo '(line 1 not parseable)')"
  done < <(find "$CDX_HOME_DIR/sessions" -name 'rollout-*.jsonl' 2>/dev/null | sort)
}

SUMMARY="$CDX_OUT/s-rows-summary.txt"
canary_plain_target "$SUMMARY" "summary file" || exit 1
{
  printf 'Codex %s, model %s (%s)\n' "$CODEX_VERSION" "$MODEL" "$EFFORT"
  printf 'thread of cx-a (the id cx-d and cx-e resume and fork): %s\n\n' "${ID_A:-none}"
  for arm in cx-a cx-c cx-d cx-e; do
    cdx_created "$arm" || { printf '== %s: not run\n\n' "$arm"; continue; }
    "$CDX_DIR/summarize.sh" "$CDX_OUT/$arm"
    printf '  %s\n' "$(grep -E '^rc:' "$CDX_OUT/$arm/command.txt" | tr '\n' ' ')"
    if st="$(cdx_arm_failed "$arm")"; then printf '  !! LAUNCH FAILED, status %s\n' "$st"; fi
    printed_tids "$CDX_OUT/$arm"
    line1_facts "$CDX_OUT/$arm"
    printf '\n'
  done
  printf '== rollouts in the scratch CODEX_HOME (line-1 selection fields)\n'
  rollout_table
  if [ -n "$CDX_FAILED" ]; then printf '!! launch failed for (arm:status): %s\n' "$(cdx_failed_list)"; fi
} | tee "$SUMMARY"
cdx_exit_status
