#!/usr/bin/env bash
# m-project.sh — CC-E's desktop-app and IDE-extension arms (the maintainer's):
# the two attendance variables in the hook environment, at each of the four events
# Director registers, on a surface that is not the CLI. It prepares a scratch
# project whose project-level settings file carries the logging hook and an env
# block pinning DIRECTOR_DISABLE=1, then, after you have used the surface, reads
# the capture.
#
# Usage:
#   m-project.sh --out DIR --project DIR --surface NAME      prepare
#   m-project.sh --out DIR --surface NAME --summarize        read the capture
#     --out      output dir (absolute, no ".." component, outside any git work
#                tree). It may hold other captures
#     --project  the scratch project dir to create (absolute, no ".." component,
#                outside any git work tree, must not exist yet: an existing one is
#                refused, empty or not). Its parents are made if missing
#     --surface  a short label: desktop, ide-vscode, ... One path component of
#                A-Za-z0-9._- (no "/", no ".."). The capture dir is
#                <out>/cc-e-<surface>: prepare refuses one that already exists,
#                empty or not (the logger appends, so a reused dir would mix two
#                runs), --summarize only reads it
#
# Prepare writes <project>/.claude/settings.json: hooks for the events of the
# scripted arms (logger.sh, results dir inlined in each command, so nothing
# depends on the app passing environment through) and env {DIRECTOR_DISABLE: "1"}.
# Whether that reached the hooks is what the capture shows: the summary prints the
# DIRECTOR_DISABLE line of every env file. If it did not arrive, your own
# installed Director hooks fired in that session and may have written to the hub
# (see the runbook for where to look); the CC-E run stands either way.
#
# The hook command does NOT set DIRECTOR_DISABLE itself: the capture must show
# what the surface passes.
#
# Both dirs are made with one atomic mkdir each. If prepare stops before it has
# finished (a refusal, a failed write), it removes the project dir and the capture
# dir it made, so the same --surface and --project can be tried again.
set -uo pipefail
unset CDPATH
# shellcheck source=common.sh
. "$(CDPATH= cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)/common.sh"

OUT_ARG="" PROJECT="" SURFACE="" SUMMARIZE=0
while [ "$#" -gt 0 ]; do
  case "$1" in
    --out) idc_val "$#" "$1"; OUT_ARG="$2"; shift 2 ;;
    --project) idc_val "$#" "$1"; PROJECT="$2"; shift 2 ;;
    --surface) idc_val "$#" "$1"; SURFACE="$2"; shift 2 ;;
    --summarize) SUMMARIZE=1; shift ;;
    -h|--help) sed -n '2,/^set -uo/p' "${BASH_SOURCE[0]}" | grep -E '^#' | sed -E 's/^# ?//'; exit 0 ;;
    *) idc_die "unknown argument: $1 (try --help)" 2 ;;
  esac
done
[ -n "$OUT_ARG" ] || idc_die "--out is required" 2
[ -n "$SURFACE" ] || idc_die "--surface is required" 2
canary_safe_component "$SURFACE" "--surface" || exit 2
idc_need jq
idc_prepare_out "$OUT_ARG"
D="$OUT/cc-e-$SURFACE"

if [ "$SUMMARIZE" -eq 1 ]; then
  [ -f "$D/fired.log" ] || idc_die "no capture at $D (nothing fired: the settings file was not read, or the surface was not used)"
  printf 'CC-E, surface %s: ATTENDED/ENTRYPOINT per firing at the four registered events\n' "$SURFACE"
  for ev in $IDC_REGISTERED_EVENTS; do
    printf '  %-13s %s\n' "$ev" "$(idc_pairs "$D" "$ev")"
  done
  printf 'DIRECTOR_DISABLE in the hook environment:\n'
  idc_disable_arrival "$D" | sed 's/^/  /'
  "$IDC_DIR/summarize.sh" "$D"
  exit 0
fi

[ -n "$PROJECT" ] || idc_die "--project is required" 2
case "$PROJECT" in /*) : ;; *) idc_die "--project must be an absolute path" ;; esac
canary_no_dotdot "$PROJECT" "--project" || exit 1
idc_safe_path "$PROJECT" "--project"
canary_require_outside_git "$PROJECT" "--project" || exit 1
if [ -e "$PROJECT" ] || [ -L "$PROJECT" ]; then
  idc_die "--project $PROJECT already exists (empty or not, a dir, a file or a link); give a path that does not exist yet"
fi
idc_check_capture "cc-e-$SURFACE" "--surface"
SETTINGS="$(idc_settings "$D")" || exit 1
# From here every dir this run makes is removed again unless prepare finishes.
trap idc_undo_fresh EXIT
trap 'exit 130' INT TERM HUP
idc_new_capture "cc-e-$SURFACE" "--surface"
# The parents may be made with -p (outside git: checked above); the project dir
# itself, like the capture dir, with one atomic mkdir.
mkdir -p -- "$(dirname -- "$PROJECT")" || idc_die "cannot create the parent of $PROJECT"
mkdir -- "$PROJECT" || idc_die "cannot create $PROJECT (another run may have made it first)"
IDC_FRESH="$IDC_FRESH$PROJECT$IDC_NL"
mkdir -- "$PROJECT/.claude" || idc_die "cannot create the project"
PROJECT_REAL="$(idc_abs_dir "$PROJECT")" || idc_die "cannot resolve $PROJECT"
canary_require_outside_git "$PROJECT_REAL" "--project (resolved)" || exit 1
PROJECT="$PROJECT_REAL"

printf '%s\n' "$SETTINGS" | jq --indent 2 '. + {env: {DIRECTOR_DISABLE: "1"}}' >"$PROJECT/.claude/settings.json" || idc_die "cannot write the settings file"
printf '# CC-E scratch project (surface %s). Not a git repo on purpose.\n' "$SURFACE" >"$PROJECT/README.md"

cat <<MSG
Prepared:
  project   $PROJECT
  settings  $PROJECT/.claude/settings.json   (logging hooks + env DIRECTOR_DISABLE=1)
  capture   $D

Now open the project on the surface, trust it when asked, send one prompt that makes
a Bash call (for example: Run the Bash command: echo hello  then reply ok), wait for
the reply, then close the session (a SessionEnd needs the session to end). Then:
  $IDC_DIR/m-project.sh --out $OUT --surface $SURFACE --summarize
MSG
# prepared: keep both dirs
IDC_FRESH=""
exit 0
