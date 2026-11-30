#!/usr/bin/env bash
# attendance.sh — CC-E, the scripted arms, every Claude Code release.
#
# Question: what do CLAUDE_CODE_SESSION_ATTENDED and CLAUDE_CODE_ENTRYPOINT hold
# in the hook environment at each of the four events Director registers
# (SessionStart, PostToolUse, Stop, SessionEnd), for `claude -p` and for an
# interactive CLI session? The mute stands while `-p` shows 0 and sdk-cli and no
# human-driven surface does. The desktop app and the IDE extension are the
# maintainer's arms (m-project.sh); this script says nothing about them.
#
# Usage:
#   attendance.sh --out DIR --pty-cwd DIR [--model NAME] [--dry-run]
#     --out      output dir (absolute, no ".." component, outside any git work
#                tree; created). It may hold other captures; the two below must
#                not exist yet (refused otherwise, empty or not: the logger appends)
#     --pty-cwd  directory the interactive arm runs in: one Claude Code already
#                trusts (the interactive arm answers no trust prompt)
#     --model    default haiku (the cheapest model that answers the row)
#     --dry-run  print the claude commands, run nothing
#
# Writes <out>/cc-e-p/ and <out>/cc-e-i/ (captures) and <out>/cc-e-summary.txt,
# and prints the summary. Exit 0 when both arms launched and ended cleanly, whatever
# they showed; exit 1 when a launch failed (the summary says which arm and its
# status: an interactive run that never reached its Stop line is one, whether the
# cap ended it or it exited on its own first, even with status 0; see common.sh for
# the launch statuses). Every launch is `env -i` with HOME, PATH,
# USER, TERM and DIRECTOR_DISABLE=1.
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
idc_preflight cc-e-p cc-e-i
CLAUDE_VERSION="$(idc_claude_version)"

trap idc_cleanup EXIT
trap 'exit 130' INT TERM HUP
idc_scratch_ws

idc_arm idc_headless cc-e-p "$IDC_WS" -p "$IDC_PROMPT_ID" --model "$MODEL" --allowedTools Bash
idc_arm idc_pty cc-e-i "$PTY_CWD" 120 "$IDC_PROMPT_ID" --model "$MODEL" --allowedTools Bash

[ "$IDC_DRY" = 1 ] && { idc_log "dry run: nothing was run"; exit 0; }

SUM="$OUT/cc-e-summary.txt"
canary_plain_target "$SUM" "summary file" || exit 1
{
  printf 'CC-E (scripted arms), claude %s, model %s\n' "$CLAUDE_VERSION" "$MODEL"
  printf 'ATTENDED/ENTRYPOINT per firing, at the four registered events:\n'
  p_all=yes i_pair=no
  for arm in cc-e-p cc-e-i; do
    printf '  %s\n' "$arm"
    if ! idc_created "$arm"; then
      printf '    not run\n'
      [ "$arm" = cc-e-p ] && p_all=no
      continue
    fi
    if st="$(idc_arm_failed "$arm")"; then
      printf '    !! LAUNCH FAILED, status %s (command.txt has the details)\n' "$st"
    fi
    for ev in $IDC_REGISTERED_EVENTS; do
      r="$(idc_pairs "$OUT/$arm" "$ev")"
      printf '    %-13s %s\n' "$ev" "$r"
      if [ "$arm" = cc-e-p ]; then
        case ",$r," in
          *,did-not-fire,*) p_all=no ;;
        esac
        # every firing must be the pair
        [ "$(printf '%s' "$r" | tr ',' '\n' | grep -vxc '0/sdk-cli')" = 0 ] || p_all=no
      else
        case ",$r," in *,0/sdk-cli,*) i_pair=yes ;; esac
      fi
    done
  done
  printf 'reading of the scripted arms:\n'
  printf '  -p shows 0 and sdk-cli at all four registered events: %s\n' "$p_all"
  printf '  the interactive CLI shows that pair at a registered event: %s\n' "$i_pair"
  printf 'the row outcome waits for the desktop and IDE arms (m-project.sh).\n'
} | tee "$SUM"
idc_exit_status
