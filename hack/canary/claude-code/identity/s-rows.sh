#!/usr/bin/env bash
# s-rows.sh — the scripted Claude Code arms behind the identity canary rows
# O-CC1 to O-CC4 (re-run on a new release), O-CC3's print-mode subagent fact,
# and the two arms the spec runs beside the table: a `-p` Bash call that writes
# to stderr, and an interactive `--agent` start.
#
# Usage:
#   s-rows.sh --out DIR --pty-cwd DIR [--model NAME] [--dry-run]
#     --out      output dir (absolute, no ".." component, outside any git work
#                tree; created). It may hold other captures; every arm below
#                must not exist yet (refused up front otherwise, empty or not: the
#                logger appends, so a reused dir would mix two runs)
#     --pty-cwd  a directory Claude Code already trusts: the interactive arms
#                run there, and so does the print-mode resume of the id the
#                interactive start created (a session belongs to its cwd)
#     --model    default haiku
#     --dry-run  print the claude commands, run nothing
#
# Arms, in order (each is a capture dir under --out; see common.sh for layout):
#   p-startup  p-resume  p-continue  p-resume-fork     print mode, scratch cwd
#   p-subagent                                        print mode, a subagent runs Bash
#   p-stderr                                          print mode, Bash writes stderr
#   i-startup                                         interactive, --pty-cwd
#   p-resume-of-interactive                           print resume of i-startup's id
#   i-resume  i-resume-fork                           interactive resume and fork
#   i-agent                                           interactive --agent
# CC-E's own arms are attendance.sh (separate, every release).
#
# Every launch is `env -i` with HOME, PATH, USER, TERM and DIRECTOR_DISABLE=1.
# Exit 0 when every arm launched and ended cleanly, whatever they showed; exit 1
# when a launch failed (the summary marks the arm with its status; see common.sh for
# the launch statuses). Prints, and saves to <out>/s-rows-summary.txt, the
# firing-by-firing summary (summarize.sh) of the arms THIS run created, and the
# per-arm facts (shell id against payload id, stderr placement, agent_id).
set -uo pipefail
unset CDPATH
# shellcheck source=common.sh
. "$(CDPATH= cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)/common.sh"

OUT_ARG="" PTY_CWD="" MODEL=haiku
while [ "$#" -gt 0 ]; do
  case "$1" in
    --out) idc_val "$#" "$1"; OUT_ARG="$2"; shift 2 ;;
    --pty-cwd) idc_val "$#" "$1"; PTY_CWD="$2"; shift 2 ;;
    --model) idc_val "$#" "$1"; MODEL="$2"; shift 2 ;;
    --dry-run) IDC_DRY=1; shift ;;
    -h|--help) sed -n '2,/^set -uo/p' "${BASH_SOURCE[0]}" | grep -E '^#' | sed -E 's/^# ?//'; exit 0 ;;
    *) idc_die "unknown argument: $1 (try --help)" 2 ;;
  esac
done
[ -n "$OUT_ARG" ] || idc_die "--out is required" 2
[ -n "$PTY_CWD" ] || idc_die "--pty-cwd is required" 2
[ -d "$PTY_CWD" ] || idc_die "--pty-cwd '$PTY_CWD' is not a directory"
idc_safe_path "$MODEL" "--model"
idc_need claude jq python3
PTY_CWD="$(idc_abs_dir "$PTY_CWD")"
idc_prepare_out "$OUT_ARG"
S_ARMS="p-startup p-resume p-continue p-resume-fork p-subagent p-stderr i-startup p-resume-of-interactive i-resume i-resume-fork i-agent"
# shellcheck disable=SC2086
idc_preflight $S_ARMS
CLAUDE_VERSION="$(idc_claude_version)"
idc_log "claude $CLAUDE_VERSION, model $MODEL, out $OUT, interactive cwd $PTY_CWD"

trap idc_cleanup EXIT
trap 'exit 130' INT TERM HUP
idc_scratch_ws

# shellcheck disable=SC2016
P_SUBAGENT='Use the Agent tool with subagent_type general-purpose and this prompt: Run the Bash command: echo CHILD_SID=$CLAUDE_CODE_SESSION_ID  and report its output. After the subagent returns, reply with the single word ok'
# shellcheck disable=SC2016
P_STDERR='Run the Bash command: echo STDERR-CANARY-91C4 1>&2 ; echo STDOUT-CANARY-91C4  then reply with the single word ok'
BASH_ONLY=(--model "$MODEL" --allowedTools Bash)

# --- print mode, scratch cwd -------------------------------------------------
idc_arm idc_headless p-startup "$IDC_WS" -p "$IDC_PROMPT_ID" "${BASH_ONLY[@]}"
SID1="$(idc_sid "$OUT/p-startup")"
[ "$IDC_DRY" = 1 ] && SID1="<id of p-startup>"
if [ -n "$SID1" ]; then
  idc_arm idc_headless p-resume "$IDC_WS" -p "$IDC_PROMPT_ID" "${BASH_ONLY[@]}" --resume "$SID1"
  idc_arm idc_headless p-continue "$IDC_WS" -p "$IDC_PROMPT_ID" "${BASH_ONLY[@]}" --continue
  idc_arm idc_headless p-resume-fork "$IDC_WS" -p "$IDC_PROMPT_ID" "${BASH_ONLY[@]}" --resume "$SID1" --fork-session
else
  idc_log "p-startup captured no session id: the resume, continue and fork arms are skipped"
fi
idc_arm idc_headless p-subagent "$IDC_WS" -p "$P_SUBAGENT" --model "$MODEL" --allowedTools Bash,Agent,Task
idc_arm idc_headless p-stderr "$IDC_WS" -p "$P_STDERR" "${BASH_ONLY[@]}"

# --- interactive, trusted cwd ------------------------------------------------
idc_arm idc_pty i-startup "$PTY_CWD" 120 "$IDC_PROMPT_ID" "${BASH_ONLY[@]}"
ISID="$(idc_sid "$OUT/i-startup")"
[ "$IDC_DRY" = 1 ] && ISID="<id of i-startup>"
if [ -n "$ISID" ]; then
  idc_arm idc_headless p-resume-of-interactive "$PTY_CWD" -p "$IDC_PROMPT_ID" "${BASH_ONLY[@]}" --resume "$ISID"
  idc_arm idc_pty i-resume "$PTY_CWD" 120 "$IDC_PROMPT_ID" "${BASH_ONLY[@]}" --resume "$ISID"
  idc_arm idc_pty i-resume-fork "$PTY_CWD" 120 "$IDC_PROMPT_ID" "${BASH_ONLY[@]}" --resume "$ISID" --fork-session
else
  idc_log "i-startup captured no session id: the interactive resume and fork arms and p-resume-of-interactive are skipped"
fi
idc_arm idc_pty i-agent "$PTY_CWD" 120 "$IDC_PROMPT_ID" "${BASH_ONLY[@]}" --agent general-purpose

[ "$IDC_DRY" = 1 ] && { idc_log "dry run: nothing was run"; exit 0; }

# --- facts ---------------------------------------------------------------------
# shell_ids <dir>: for each PostToolUse of an id-printing Bash call, the id the
# tool shell printed against the payload's session_id.
shell_ids() {
  local f sid printed
  for f in "$1"/payload.PostToolUse.*.json; do
    [ -f "$f" ] || continue
    sid="$(jq -r '.session_id // empty' "$f")"
    printed="$(jq -r '(.tool_response.stdout // "") | split("\n")[] | select(test("^(SID|CHILD_SID)="))' "$f" 2>/dev/null |
      head -n 1 | sed -E 's/^(CHILD_)?SID=([^ ]*).*/\2/')"
    [ -n "$printed" ] || continue
    printf '    %s: shell printed %s; payload session_id %s -> %s; agent_id %s\n' "${f##*/}" "$printed" "$sid" \
      "$([ "$printed" = "$sid" ] && echo EQUAL || echo DIFFERENT)" "$(jq -r '.agent_id // "none"' "$f")"
  done
}

# agent_id_payloads <dir>: how many payloads carry an agent_id key, and which.
agent_id_payloads() {
  local f n=0 total=0 names=""
  for f in "$1"/payload.*.json; do
    [ -f "$f" ] || continue
    total=$((total + 1))
    if jq -e 'has("agent_id")' "$f" >/dev/null 2>&1; then
      n=$((n + 1))
      names="$names ${f##*/}"
    fi
  done
  printf '    payloads carrying agent_id: %s of %s%s\n' "$n" "$total" "${names:+ (}${names# }${names:+)}"
}

# marker_places <dir> <marker>: where a marker string sits in PostToolUse payloads.
marker_places() {
  local f
  for f in "$1"/payload.PostToolUse.*.json; do
    [ -f "$f" ] || continue
    printf '    %s: tool_response keys [%s]; marker in .stderr: %s; in .stdout: %s; anywhere in tool_response: %s\n' \
      "${f##*/}" \
      "$(jq -r '.tool_response | if type=="object" then (keys | join(",")) else type end' "$f")" \
      "$(jq -r --arg m "$2" '(.tool_response.stderr // "") | contains($m)' "$f")" \
      "$(jq -r --arg m "$2" '(.tool_response.stdout // "") | contains($m)' "$f")" \
      "$(jq -r --arg m "$2" '(.tool_response | tojson) | contains($m)' "$f")"
  done
}

SUMMARY="$OUT/s-rows-summary.txt"
canary_plain_target "$SUMMARY" "summary file" || exit 1
{
  printf 'Claude Code %s, model %s\n\n' "$CLAUDE_VERSION" "$MODEL"
  for arm in $S_ARMS; do
    idc_created "$arm" || { printf '== %s: not run\n\n' "$arm"; continue; }
    "$IDC_DIR/summarize.sh" "$OUT/$arm"
    printf '  %s\n' "$(grep -E '^(rc|ptyrun):' "$OUT/$arm/command.txt" | tr '\n' ' ')"
    if st="$(idc_arm_failed "$arm")"; then printf '  !! LAUNCH FAILED, status %s\n' "$st"; fi
    case "$arm" in
      p-stderr) marker_places "$OUT/$arm" STDERR-CANARY-91C4 ;;
      i-agent) agent_id_payloads "$OUT/$arm" ;;
      *) shell_ids "$OUT/$arm" ;;
    esac
    printf '\n'
  done
  if [ -n "$IDC_FAILED" ]; then printf '!! launch failed for (arm:status): %s\n' "$(idc_failed_list)"; fi
} | tee "$SUMMARY"
idc_exit_status
