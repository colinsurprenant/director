#!/usr/bin/env bash
# m-service.sh — CX-K: do DIRECTOR_DISABLE and an inherited CLAUDE_CODE_SESSION_ID
# reach the hook environment when Codex runs through a shared background service?
# Both arms, through an ISOLATED service (never the daemon of your own Codex):
#   service-exports  the service is started from a shell that exports them; the
#                    client that attaches does not
#   client-exports   the service is already running without them when a shell
#                    that exports them attaches
# The capture's env files (DIRECTOR_DISABLE and CLAUDE_CODE_SESSION_ID lines) say
# which side's environment the hooks see.
#
# Usage:
#   m-service.sh --out DIR --arm ARM [--trust bypass|in-product] [--prompt TEXT] [--model NAME] [--effort LEVEL] [--dry-run]
#     --out    output dir (absolute, no ".." component, outside any git work
#              tree; created). RAW. It may hold other captures; this arm's
#              (cx-k-<arm>, and cx-k-<arm>-trust-round with --trust in-product)
#              must not exist yet, refused otherwise, empty or not (the logger
#              appends, so a reused dir would mix two runs)
#     --arm    service-exports | client-exports
#     --trust  bypass (default): the client gets --dangerously-bypass-hook-trust.
#                Whether a remote client's flag reaches the service's hook
#                loader is not known: if the capture has no fired.log, hooks did
#                not run, and the next try is in-product.
#              in-product: first a local interactive Codex in the scratch home
#                with no flag, so the product's own hook-trust prompt appears:
#                approve the canary hooks, then exit Codex (/exit); the trust is
#                saved in the scratch config, and the service starts after. That
#                round is captured in <out>/cx-k-<arm>-trust-round (one per arm)
#                and, as a local run, is launched with DIRECTOR_DISABLE=1.
#     --prompt TEXT given to the client as its first prompt (default: none, you type it)
#     --model  default gpt-5.6-luna      --effort  default low
#     --dry-run set up, print the service and client commands, start nothing, clean up
#
# What it does: a scratch CODEX_HOME as in s-rows.sh; `codex app-server --listen
# unix://<private short dir>/app.sock` started in the background from a clean
# environment (plus the two variables in arm service-exports); then, in the
# foreground, `codex --remote unix://...` as the client (plus the two variables in
# arm client-exports). The service and the client are the one exception to the
# DIRECTOR_DISABLE=1 rule of the identity scripts: DIRECTOR_DISABLE and
# CLAUDE_CODE_SESSION_ID are the variables under test, so they are set per arm and
# nowhere else. Type one prompt that runs a shell command (for example:
# Run the shell command: echo hello  then reply ok, followed by any CANARY-TOKEN-
# string from your context), wait for the reply, exit the client. The service is
# then stopped, the scratch home and the socket dir are removed, and the capture
# is summarized. The dummy id is canary-cxk-dummy-<arm>.
#
# Exit status: you end the client, so its status is recorded (client rc: N in
# command.txt, and the trust round's rc: N in its own command.txt) and never fails
# the script: it exits 0 once the client ran. It exits nonzero for a refusal, or a
# service that did not start (that capture dir is kept: service.err says why); a
# refusal before the service starts removes the capture dir this run made, so the
# same --arm can be tried again.
set -uo pipefail
unset CDPATH
# shellcheck source=common.sh
. "$(CDPATH= cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)/common.sh"

OUT_ARG="" ARM="" TRUST=bypass PROMPT="" MODEL=gpt-5.6-luna EFFORT=low
while [ "$#" -gt 0 ]; do
  case "$1" in
    --out) cdx_val "$#" "$1"; OUT_ARG="$2"; shift 2 ;;
    --arm) cdx_val "$#" "$1"; ARM="$2"; shift 2 ;;
    --trust) cdx_val "$#" "$1"; TRUST="$2"; shift 2 ;;
    --prompt) cdx_val "$#" "$1"; PROMPT="$2"; shift 2 ;;
    --model) cdx_val "$#" "$1"; MODEL="$2"; shift 2 ;;
    --effort) cdx_val "$#" "$1"; EFFORT="$2"; shift 2 ;;
    --dry-run) CDX_DRY=1; shift ;;
    -h|--help) sed -n '2,/^set -uo/p' "${BASH_SOURCE[0]}" | grep -E '^#' | sed -E 's/^# ?//'; exit 0 ;;
    *) cdx_die "unknown argument: $1 (try --help)" 2 ;;
  esac
done
[ -n "$OUT_ARG" ] || cdx_die "--out is required" 2
case "$ARM" in service-exports|client-exports) : ;; *) cdx_die "--arm must be service-exports or client-exports" 2 ;; esac
case "$TRUST" in bypass|in-product) : ;; *) cdx_die "--trust must be bypass or in-product" 2 ;; esac
cdx_safe_path "$MODEL" "--model"
cdx_safe_path "$EFFORT" "--effort"
cdx_need codex jq
CODEX_VERSION="$(codex --version 2>/dev/null | awk '{print $NF; exit}')"
cdx_prepare_out "$OUT_ARG"
D="$CDX_OUT/cx-k-$ARM"
TRUST_ROUND="cx-k-$ARM-trust-round"
cdx_preflight "cx-k-$ARM"
[ "$TRUST" = in-product ] && cdx_preflight "$TRUST_ROUND"

SVC_PID="" SOCK_DIR=""
svc_cleanup() {
  local rc=$?
  if [ -n "$SVC_PID" ] && kill -0 "$SVC_PID" 2>/dev/null; then
    kill "$SVC_PID" 2>/dev/null
    sleep 1
    kill -0 "$SVC_PID" 2>/dev/null && kill -9 "$SVC_PID" 2>/dev/null
  fi
  if [ -n "$SOCK_DIR" ] && cdx_own_tmp "$SOCK_DIR" canary-cxk /tmp; then
    rm -rf -- "$SOCK_DIR"
  fi
  cdx_cleanup
  return "$rc"
}
trap svc_cleanup EXIT
trap 'exit 130' INT TERM HUP

cdx_make_home "$MODEL" "$EFFORT"
# A unix socket path is limited to about 100 bytes; the scratch home's is too long.
SOCK_DIR="$(mktemp -d /tmp/canary-cxk.XXXXXX)" || cdx_die "mktemp failed"
chmod 700 "$SOCK_DIR"
SOCK="$SOCK_DIR/app.sock"
DUMMY="canary-cxk-dummy-$ARM"

if [ "$TRUST" = in-product ]; then
  cdx_log "trust round: Codex starts in the scratch home with NO bypass flag. Approve the canary hooks in its hook-trust prompt, then exit Codex (/exit)."
  cdx_interactive "$TRUST_ROUND" "$CDX_WS" --sandbox workspace-write --ask-for-approval never -C "$CDX_WS"
fi

SVC_ENV=() CLI_ENV=()
case "$ARM" in
  service-exports) SVC_ENV=(DIRECTOR_DISABLE=1 "CLAUDE_CODE_SESSION_ID=$DUMMY") ;;
  client-exports) CLI_ENV=(DIRECTOR_DISABLE=1 "CLAUDE_CODE_SESSION_ID=$DUMMY") ;;
esac

if [ "$CDX_DRY" = 1 ]; then
  CLIENT_ARGS_DRY=(--remote "unix://<private>/app.sock" --sandbox workspace-write --ask-for-approval never -C "<ws>")
  [ "$TRUST" = bypass ] && CLIENT_ARGS_DRY=("$CDX_BYPASS" "${CLIENT_ARGS_DRY[@]}")
  printf 'dry-run: service: env -i HOME PATH USER TERM=xterm CODEX_HOME=<scratch> CANARY_RESULTS_DIR=%s %s codex app-server --listen unix://<private>/app.sock\n' "$D" "${SVC_ENV[*]:-}"
  printf 'dry-run: client:  env -i HOME PATH USER TERM CODEX_HOME=<scratch> CANARY_RESULTS_DIR=%s %s codex' "$D" "${CLI_ENV[*]:-}"; printf ' %q' "${CLIENT_ARGS_DRY[@]}"; printf '\n'
  cdx_log "dry run: nothing was started"
  exit 0
fi

# The arm's capture dir: made only now, so a dry run leaves nothing behind.
cdx_new_capture "cx-k-$ARM" "capture"
{
  printf 'codex_version: %s\narm: %s\ntrust: %s\n' "$CODEX_VERSION" "$ARM" "$TRUST"
  printf 'service: env -i HOME=$HOME PATH=$PATH USER=$USER TERM=xterm CODEX_HOME=<scratch> CANARY_RESULTS_DIR=%s %s codex app-server --listen unix://<private>/app.sock\n' "$D" "${SVC_ENV[*]:-}"
  printf 'client:  env -i HOME=$HOME PATH=$PATH USER=$USER TERM=%s CODEX_HOME=<scratch> CANARY_RESULTS_DIR=%s %s codex --remote unix://<private>/app.sock ...\n' "${TERM:-xterm}" "$D" "${CLI_ENV[*]:-}"
} >"$D/command.txt"

cdx_log "starting the isolated service (arm $ARM)"
cdx_launched "$D"
env -i HOME="$HOME" PATH="$PATH" USER="${USER:-}" TERM=xterm CODEX_HOME="$CDX_HOME_DIR" CANARY_RESULTS_DIR="$D" \
  ${SVC_ENV[@]+"${SVC_ENV[@]}"} \
  codex app-server --listen "unix://$SOCK" </dev/null >"$D/service.out" 2>"$D/service.err" &
SVC_PID=$!
for _ in 1 2 3 4 5 6 7 8 9 10 11 12 13 14 15 16 17 18 19 20; do
  [ -S "$SOCK" ] && break
  kill -0 "$SVC_PID" 2>/dev/null || cdx_die "the service exited at start (see $D/service.err)"
  sleep 1
done
[ -S "$SOCK" ] || cdx_die "the service socket did not appear within 20 s (see $D/service.err)"
printf 'service pid %s, socket up\n' "$SVC_PID" >>"$D/command.txt"

CLIENT_ARGS=(--remote "unix://$SOCK" --sandbox workspace-write --ask-for-approval never -C "$CDX_WS")
[ "$TRUST" = bypass ] && CLIENT_ARGS=("$CDX_BYPASS" "${CLIENT_ARGS[@]}")
[ -n "$PROMPT" ] && CLIENT_ARGS+=("$PROMPT")
cdx_log "starting the client in the foreground: send one shell-command prompt, wait for the reply, exit"
# A ^C meant for the client is the person's: the script records the status and goes on.
trap ':' INT
(
  CDPATH= cd -- "$CDX_WS" || exit 97
  env -i HOME="$HOME" PATH="$PATH" USER="${USER:-}" TERM="${TERM:-xterm}" CODEX_HOME="$CDX_HOME_DIR" CANARY_RESULTS_DIR="$D" \
    ${CLI_ENV[@]+"${CLI_ENV[@]}"} \
    codex "${CLIENT_ARGS[@]}"
)
client_rc=$?
trap 'exit 130' INT
printf 'client rc: %s\n' "$client_rc" >>"$D/command.txt"
cdx_log "the client ended with status $client_rc (recorded in $D/command.txt)"
"$CDX_DIR/summarize.sh" "$D"
exit 0
