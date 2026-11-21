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
#     --out    output dir (absolute, outside any git work tree; created)
#     --cwd    directory to start Claude Code in: one it already trusts. A later
#              `-- --resume <id>` launch must use the same --cwd (a session
#              belongs to its cwd)
#     --label  capture dir name under --out (default m-session); a label that
#              already holds a capture is refused (the logger appends)
#     --model  default haiku
#     --dry-run print the claude command, run nothing
#     --       everything after goes to claude as is (e.g. --resume <id>)
#
# The capture (<out>/<label>/) has the layout of hooks/logger.sh, with PreCompact
# and PostCompact wired as well. Order the hooks by fired.log LINE order, not by
# timestamp: two firings in the same second have no timestamp order.
set -uo pipefail
unset CDPATH
# shellcheck source=common.sh
. "$(CDPATH= cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)/common.sh"

OUT_ARG="" CWD="" LABEL=m-session MODEL=haiku EXTRA=()
while [ "$#" -gt 0 ]; do
  case "$1" in
    --out) OUT_ARG="${2:-}"; shift 2 ;;
    --cwd) CWD="${2:-}"; shift 2 ;;
    --label) LABEL="${2:-}"; shift 2 ;;
    --model) MODEL="${2:-}"; shift 2 ;;
    --dry-run) IDC_DRY=1; shift ;;
    --) shift; EXTRA=("$@"); break ;;
    -h|--help) sed -n '2,/^set -uo/p' "${BASH_SOURCE[0]}" | grep -E '^#' | sed -E 's/^# ?//'; exit 0 ;;
    *) idc_die "unknown argument: $1 (try --help)" 2 ;;
  esac
done
[ -n "$OUT_ARG" ] || idc_die "--out is required" 2
[ -n "$CWD" ] || idc_die "--cwd is required" 2
[ -d "$CWD" ] || idc_die "--cwd '$CWD' is not a directory"
idc_safe_path "$LABEL" "--label"
idc_safe_path "$MODEL" "--model"
idc_need claude jq
CWD="$(idc_abs_dir "$CWD")"
idc_prepare_out "$OUT_ARG"
CLAUDE_VERSION="$(idc_claude_version)"
D="$OUT/$LABEL"
if [ "$IDC_DRY" = 1 ]; then
  printf 'dry-run: (cd %s) env -i HOME PATH USER TERM DIRECTOR_DISABLE=1 claude --model %s' "$CWD" "$MODEL"; printf ' %q' ${EXTRA[@]+"${EXTRA[@]}"}; printf ' --settings <hooks -> %s>\n' "$D"
  exit 0
fi
[ -e "$D/fired.log" ] && idc_die "$D already holds a capture; pick another --label"
mkdir -p -- "$D"
IDC_EVENTS="$IDC_EVENTS PreCompact PostCompact"

idc_note "$D" "$CWD" interactive-keyboard --model "$MODEL" ${EXTRA[@]+"${EXTRA[@]}"}
idc_log "claude $CLAUDE_VERSION; capture dir $D; starting in $CWD (exit Claude Code to get the summary)"
(
  CDPATH= cd -- "$CWD" || exit 97
  env -i HOME="$HOME" PATH="$PATH" USER="${USER:-}" TERM="${TERM:-xterm}" DIRECTOR_DISABLE=1 \
    claude --model "$MODEL" ${EXTRA[@]+"${EXTRA[@]}"} --settings "$(idc_settings "$D")"
)
rc=$?
printf 'rc: %s\n' "$rc" >>"$D/command.txt"
"$IDC_DIR/summarize.sh" "$D"
exit 0
