#!/usr/bin/env bash
# m-session.sh — an interactive Codex session for the identity rows only a person
# can run, with the repo's logging hook (line-1 copy on) in the same scratch home
# and isolation as s-rows.sh (see common.sh). It runs in the foreground of the
# terminal you start it in; when you exit Codex it prints the capture summary.
#
# Usage:
#   m-session.sh --out DIR [--mode MODE] [--label NAME] [--prompt TEXT] [--model NAME] [--effort LEVEL] [--dry-run]
#     --out    output dir (absolute, no ".." component, outside any git work
#              tree; created). RAW. It may hold other captures
#     --mode   fresh        (default) a new interactive session
#              exec-fork    first a `codex exec` thread, then an interactive
#                           `codex fork` of it (CX-F)
#              exec-resume  first a `codex exec` thread, then an interactive
#                           `codex resume` of it (CX-G's interactive arm)
#     --label  capture dir name under --out (default = the mode): one path
#              component of A-Za-z0-9._- (no "/", no ".."). A label whose dir
#              already exists, empty or not, is refused (the logger appends, so a
#              reused dir would mix two runs): pick another label. The exec parent
#              of the last two modes is captured in <label>-exec-parent, held to
#              the same rule (with `fresh` that name is not used, so a dir already
#              there is left alone and not summarized).
#     --prompt TEXT given to the interactive session as its first prompt (default:
#              none, you type it)
#     --model  default gpt-5.6-luna      --effort  default low
#     --dry-run set up, print the codex commands, run nothing, clean up
#
# The scratch workspace is trusted and the interactive run uses --sandbox
# workspace-write --ask-for-approval never, so a shell command asked of the model
# runs without a prompt. Hook trust is bypassed with --dangerously-bypass-hook-trust
# (interactive `codex`, `codex fork` and `codex resume` all accept it): a session
# whose hooks do not fire is still a real run, and an empty capture says so.
# The scratch CODEX_HOME is removed on exit, after its auth copy is compared with
# the real file; the rollouts in it go with it, so read the capture before you
# forget what you did. The logger's SessionStart injects a CANARY-TOKEN- line:
# when you prompt the model, add "then reply ok, followed by any CANARY-TOKEN-
# string from your context", or it may answer with the token alone. Every launch
# is `env -i` with HOME, PATH, USER, TERM, DIRECTOR_DISABLE=1, CODEX_HOME and
# CANARY_RESULTS_DIR.
#
# At the end it prints the summary (summarize.sh) of the capture dirs THIS run
# created: <label>, and <label>-exec-parent in the exec modes. Exit status: you end
# the interactive session, so Codex's own status is recorded (rc: N in command.txt)
# and never fails the script; the exec parent is a scripted arm, so a failed launch
# of it is marked in its summary and the script exits 1 at the end. A refusal or
# setup failure before the first launch exits nonzero and removes the capture dirs
# this run made, so the same --label can be tried again.
set -uo pipefail
unset CDPATH
# shellcheck source=common.sh
. "$(CDPATH= cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)/common.sh"

OUT_ARG="" MODE=fresh LABEL="" PROMPT="" MODEL=gpt-5.6-luna EFFORT=low
while [ "$#" -gt 0 ]; do
  case "$1" in
    --out) cdx_val "$#" "$1"; OUT_ARG="$2"; shift 2 ;;
    --mode) cdx_val "$#" "$1"; MODE="$2"; shift 2 ;;
    --label) cdx_val "$#" "$1"; LABEL="$2"; shift 2 ;;
    --prompt) cdx_val "$#" "$1"; PROMPT="$2"; shift 2 ;;
    --model) cdx_val "$#" "$1"; MODEL="$2"; shift 2 ;;
    --effort) cdx_val "$#" "$1"; EFFORT="$2"; shift 2 ;;
    --dry-run) CDX_DRY=1; shift ;;
    -h|--help) sed -n '2,/^set -uo/p' "${BASH_SOURCE[0]}" | grep -E '^#' | sed -E 's/^# ?//'; exit 0 ;;
    *) cdx_die "unknown argument: $1 (try --help)" 2 ;;
  esac
done
[ -n "$OUT_ARG" ] || cdx_die "--out is required" 2
case "$MODE" in fresh|exec-fork|exec-resume) : ;; *) cdx_die "--mode must be fresh, exec-fork or exec-resume" 2 ;; esac
[ -n "$LABEL" ] || LABEL="$MODE"
canary_safe_component "$LABEL" "--label" || exit 2
cdx_safe_path "$MODEL" "--model"
cdx_safe_path "$EFFORT" "--effort"
cdx_need codex jq
CODEX_VERSION="$(codex --version 2>/dev/null | awk '{print $NF; exit}')"
cdx_prepare_out "$OUT_ARG"
case "$MODE" in
  fresh) cdx_preflight "$LABEL" ;;
  *) cdx_preflight "$LABEL" "$LABEL-exec-parent" ;;
esac
cdx_check_flags

trap cdx_cleanup EXIT
trap 'exit 130' INT TERM HUP
cdx_make_home "$MODEL" "$EFFORT"
cdx_log "codex $CODEX_VERSION, mode $MODE, capture $CDX_OUT/$LABEL"

# shellcheck disable=SC2016
P_TID='Run the shell command: echo TID=$CODEX_THREAD_ID  then reply with the single word ok, followed by any CANARY-TOKEN- string from your context'
COMMON=("$CDX_BYPASS" --sandbox workspace-write --ask-for-approval never -C "$CDX_WS")

case "$MODE" in
  fresh)
    cdx_interactive "$LABEL" "$CDX_WS" "${COMMON[@]}" ${PROMPT:+"$PROMPT"}
    ;;
  exec-fork|exec-resume)
    cdx_arm cdx_run "$LABEL-exec-parent" "$CDX_WS" exec "$CDX_BYPASS" --sandbox workspace-write -C "$CDX_WS" "$P_TID"
    ID="$(cdx_hook_thread "$CDX_OUT/$LABEL-exec-parent")"
    [ "$CDX_DRY" = 1 ] && ID="<thread of the exec parent>"
    [ -n "$ID" ] || cdx_die "the exec parent captured no SessionStart: no thread to ${MODE#exec-} (see $CDX_OUT/$LABEL-exec-parent/stderr.txt)"
    cdx_log "exec parent thread: $ID"
    sub=fork; [ "$MODE" = exec-resume ] && sub=resume
    cdx_interactive "$LABEL" "$CDX_WS" "$sub" "${COMMON[@]}" "$ID" ${PROMPT:+"$PROMPT"}
    ;;
esac

[ "$CDX_DRY" = 1 ] && { cdx_log "dry run: nothing was run"; exit 0; }
# only the capture dirs this run created, in the order it made them
while IFS= read -r name; do
  [ -n "$name" ] || continue
  "$CDX_DIR/summarize.sh" "$CDX_OUT/$name"
  if st="$(cdx_arm_failed "$name")"; then printf '  !! LAUNCH FAILED, status %s (command.txt has the details)\n' "$st"; fi
done <<<"$CDX_CREATED"
cdx_exit_status
