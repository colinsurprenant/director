#!/usr/bin/env bash
# summarize.sh <run-dir>... — one line per hook firing of a Claude Code identity
# capture, in firing order (fired.log line order, which is the order that
# counts; timestamps only have second resolution).
#
#   <seq> <iso-ts> <Event>  <payload ids>  <six env values>
#
# Sequence and timestamp come from the fired.log line. The payload (and its env
# file) are attached BY COUNT: the k-th fired.log line of an event gets the k-th
# payload.<Event>.<n>.<pid>.json of that event, files sorted numerically by <n>
# and then pid (never by name: concurrent firings can share an <n>, and the
# logger's counter is only rough arrival order). The pairing is a best reading,
# not a proof, so a WARNING line heads the run when an event's fired.log line
# count differs from its payload file count, or when a counter value is repeated.
#
# payload: session_id, source, reason, session_title, agent_id, agent_type, tool, the
# first line of a Bash call's stdout (out), cwd.
# env: ATT, EP, SID (eq when equal to the payload session_id), CX, OC, DIS.
# Reads the capture layout of hooks/logger.sh; prints values, never prompt text.
unset CDPATH
# shellcheck source=../../lib.sh
. "$(CDPATH= cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)/../../lib.sh"
command -v jq >/dev/null 2>&1 || { echo "summarize.sh: needs jq" >&2; exit 1; }
[ "$#" -ge 1 ] || { echo "usage: summarize.sh <run-dir>..." >&2; exit 2; }

summarize_one() {
  local d="$1" seq ts ev k p base e line psid
  printf '== %s\n' "$d"
  [ -f "$d/fired.log" ] || { echo "(no fired.log: no hook fired)"; return 0; }
  canary_attach_warnings "$d"
  # seq = firing order; k = which firing of this event: the k-th payload file of
  # the event, by <n> then pid
  while read -r seq ts ev k; do
    p="$(canary_nth_payload "$d" "$ev" "$k")"
    if [ -z "$p" ]; then printf '%3d %s %s  (no payload file: firing %s of %s)\n' "$seq" "$ts" "$ev" "$k" "$ev"; continue; fi
    base="${p##*/payload.}"; base="${base%.json}"
    e="$d/env.$base.txt"
    line="$(jq -c '{sid:.session_id, src:.source, reason:.reason, title:.session_title, agent_id:.agent_id, agent_type:.agent_type, tool:.tool_name, out:(if .hook_event_name == "PostToolUse" and .tool_name == "Bash" then ((.tool_response.stdout // "") | split("\n")[0] | .[0:80]) else null end), cwd:.cwd} | with_entries(select(.value != null))' "$p" 2>/dev/null || echo '(unparsed payload)')"
    printf '%3d %s %-17s %s' "$seq" "$ts" "$ev" "$line"
    if [ -f "$e" ]; then
      psid="$(jq -r '.session_id // empty' "$p" 2>/dev/null)"
      awk -v psid="$psid" '
        function val(l) { if (l ~ /^unset /) return "unset"; sub(/^set [A-Z_]+=/, "", l); return l }
        /CLAUDE_CODE_SESSION_ATTENDED/ { att = val($0) }
        /CLAUDE_CODE_ENTRYPOINT/       { ep  = val($0) }
        /CLAUDE_CODE_SESSION_ID/       { sid = val($0) }
        /CODEX_THREAD_ID/              { cx  = val($0) }
        /OPENCODE_SESSION_ID/          { oc  = val($0) }
        /DIRECTOR_DISABLE/             { dis = val($0) }
        END { if (sid != "unset" && sid == psid) sid = "eq";
              printf "  | env ATT=%s EP=%s SID=%s CX=%s OC=%s DIS=%s\n", att, ep, sid, cx, oc, dis }' "$e"
    else
      printf '  | (no env file)\n'
    fi
  done < <(awk 'NF >= 2 { n++; c[$2]++; print n, $1, $2, c[$2] }' "$d/fired.log")
}

for d in "$@"; do summarize_one "$d"; done
