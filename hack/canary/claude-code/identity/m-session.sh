#!/usr/bin/env bash
# m-session.sh — a keyboard session for the Claude Code identity rows only a
# person can run: /clear, /compact, /rename, /fork and the hook order around
# them (CC-A to CC-D). It starts an interactive Claude Code in the foreground of
# the terminal you run it in, with the repo's logging hook wired in, in the same
# isolation as the scripted arms (env -i with HOME, PATH, USER, TERM and
# DIRECTOR_DISABLE=1; the hooks arrive through --settings, no settings file is
# edited), and summarizes the capture when you exit.
#
# Usage:
#   m-session.sh --out DIR --cwd DIR [--label NAME] [--model NAME] [--dry-run] [-- CLAUDE_ARGS...]
#     --out    output dir (absolute, no ".." component, outside any git work
#              tree; created). It may hold other captures
#     --cwd    directory to start Claude Code in: one it already trusts. A later
#              `-- --resume <id>` launch must use the same --cwd (a session
#              belongs to its cwd)
#     --label  capture dir name under --out (default m-session): one path
#              component of A-Za-z0-9._- (no "/", no ".."). A label whose dir
#              already exists, empty or not, is refused (the logger appends, so a
#              reused dir would mix two runs): pick another label
#     --model  default haiku
#     --dry-run print the claude command, run nothing
#     --       everything after goes to claude as is (e.g. --resume <id>)
#
# The capture (<out>/<label>/) has the layout of hooks/logger.sh, with PreCompact
# and PostCompact wired as well. Order the hooks by fired.log LINE order, not by
# timestamp: two firings in the same second have no timestamp order.
#
# Exit status: you end the session, so Claude Code's own status is recorded (rc: N
# in command.txt, and in the log line) and never fails the script: it exits 0 once
# the session was launched. It exits nonzero only for a refusal or a setup failure
# before the launch, and then the capture dir this run made is removed again, so the
# same --label can be tried again.
set -uo pipefail
unset CDPATH
# shellcheck source=common.sh
. "$(CDPATH= cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)/common.sh"

OUT_ARG="" CWD="" LABEL=m-session MODEL=haiku EXTRA=()
while [ "$#" -gt 0 ]; do
  case "$1" in
    --out) idc_val "$#" "$1"; OUT_ARG="$2"; shift 2 ;;
    --cwd) idc_val "$#" "$1"; CWD="$2"; shift 2 ;;
    --label) idc_val "$#" "$1"; LABEL="$2"; shift 2 ;;
    --model) idc_val "$#" "$1"; MODEL="$2"; shift 2 ;;
    --dry-run) IDC_DRY=1; shift ;;
    --) shift; EXTRA=("$@"); break ;;
    -h|--help) sed -n '2,/^set -uo/p' "${BASH_SOURCE[0]}" | grep -E '^#' | sed -E 's/^# ?//'; exit 0 ;;
    *) idc_die "unknown argument: $1 (try --help)" 2 ;;
  esac
done
[ -n "$OUT_ARG" ] || idc_die "--out is required" 2
[ -n "$CWD" ] || idc_die "--cwd is required" 2
[ -d "$CWD" ] || idc_die "--cwd '$CWD' is not a directory"
canary_safe_component "$LABEL" "--label" || exit 2
idc_safe_path "$MODEL" "--model"
idc_need claude jq
CWD="$(idc_abs_dir "$CWD")"
idc_prepare_out "$OUT_ARG"
idc_check_capture "$LABEL" "--label"
trap idc_undo_fresh EXIT
trap 'exit 130' INT TERM HUP
CLAUDE_VERSION="$(idc_claude_version)"
D="$OUT/$LABEL"
IDC_EVENTS="$IDC_EVENTS PreCompact PostCompact"
SETTINGS="$(idc_settings "$D")" || exit 1
IDC_TERM="${TERM:-xterm}"
if [ "$IDC_DRY" = 1 ]; then
  printf 'dry-run: (cd %s) env -i HOME PATH USER TERM=%s DIRECTOR_DISABLE=1 claude --model %s' "$CWD" "$IDC_TERM" "$MODEL"; printf ' %q' ${EXTRA[@]+"${EXTRA[@]}"}; printf ' --settings <hooks -> %s>\n' "$D"
  exit 0
fi
idc_new_capture "$LABEL" "--label"

idc_note "$D" "$CWD" interactive-keyboard --model "$MODEL" ${EXTRA[@]+"${EXTRA[@]}"}
idc_log "claude $CLAUDE_VERSION; capture dir $D; starting in $CWD (exit Claude Code to get the summary)"
idc_launched "$D"
# A ^C meant for the session is the person's: the script records the status and goes on.
trap ':' INT
(
  CDPATH= cd -- "$CWD" || exit 97
  idc_launch claude --model "$MODEL" ${EXTRA[@]+"${EXTRA[@]}"} --settings "$SETTINGS"
)
rc=$?
trap 'exit 130' INT
printf 'rc: %s\n' "$rc" >>"$D/command.txt"
idc_log "claude ended with status $rc (recorded in $D/command.txt)"
"$IDC_DIR/summarize.sh" "$D"
exit 0
