#!/usr/bin/env bash
# summarize.sh <run-dir>... — one line per hook firing of a Codex identity
# capture, in firing order (fired.log line order; timestamps only have second
# resolution), then one line for its rollout line-1 copy.
#
# Sequence and timestamp come from the fired.log line. The payload (and its env
# and line-1 files) are attached BY COUNT: the k-th fired.log line of an event gets
# the k-th payload.<Event>.<n>.<pid>.json of that event, files sorted numerically
# by <n> and then pid (never by name: concurrent firings can share an <n>, and the
# logger's counter is only rough arrival order). The pairing is a best reading, not
# a proof, so a WARNING line heads the run when an event's fired.log line count
# differs from its payload file count, or when a counter value is repeated.
#
#   <seq> <iso-ts> <Event>  payload: session_id, source, transcript thread id (tp), tool, cwd
#                           | env ATT EP SID CX OC DIS
#                           | line1 <status> [fields]
#
# tp is the thread id the payload's transcript_path file name ends with; "eq"
# marks equality with the payload session_id. The line-1 fields are the ones that
# select an outcome (id, session_id, source, thread_source, originator,
# parent_thread_id, forked_from_id) and nothing else: line 1 itself is never
# printed. l1id=eq means line 1's id equals the payload session_id.
# A line-1 copy is also checked against the payload: its .payload.id must equal the
# thread id at the end of the file name of the payload's top-level transcript_path
# (the thread the copy should be of). A difference, or a copy beside a payload with
# no top-level transcript_path string, prints "!! LOGGER ERROR": the copy came from
# a different path than the payload names, which is a bug of the logger, not an
# outcome. Reads the capture layout of hooks/logger.sh.
unset CDPATH
# shellcheck source=../../lib.sh
. "$(CDPATH= cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)/../../lib.sh"
command -v jq >/dev/null 2>&1 || { echo "summarize.sh: needs jq" >&2; exit 1; }
[ "$#" -ge 1 ] || { echo "usage: summarize.sh <run-dir>..." >&2; exit 2; }

summarize_one() {
  local d="$1" seq ts ev k p base e psid tp tpraw tpid line l1 l1status l1file l1id l1flag
  printf '== %s\n' "$d"
  [ -f "$d/fired.log" ] || { echo "(no fired.log: no hook fired)"; return 0; }
  canary_attach_warnings "$d"
  # k = which firing of this event: the k-th payload file of the event, by <n> then pid
  while read -r seq ts ev k; do
    p="$(canary_nth_payload "$d" "$ev" "$k")"
    if [ -z "$p" ]; then printf '%3d %s %s  (no payload file: firing %s of %s)\n' "$seq" "$ts" "$ev" "$k" "$ev"; continue; fi
    base="${p##*/payload.}"; base="${base%.json}"
    psid="$(jq -r '.session_id // empty' "$p" 2>/dev/null)"
    tp="$(jq -r '(.transcript_path | if type == "string" then . else empty end)' "$p" 2>/dev/null)"
    tpid="" tpraw=""
    if [ -n "$tp" ]; then
      tpraw="${tp##*/}"; tpraw="${tpraw%.jsonl}"; tpraw="${tpraw: -36}"
      tpid="$tpraw"
      [ "$tpid" = "$psid" ] && tpid=eq
    elif jq -e 'has("transcript_path")' "$p" >/dev/null 2>&1; then tpid="(null)"; else tpid="(absent)"; fi
    line="$(jq -c '{sid:.session_id, src:.source, tool:.tool_name, cwd:.cwd, turn:.turn_id} | with_entries(select(.value != null))' "$p" 2>/dev/null || echo '(unparsed payload)')"
    printf '%3d %s %-17s %s tp=%s' "$seq" "$ts" "$ev" "$line" "$tpid"
    e="$d/env.$base.txt"
    if [ -f "$e" ]; then
      awk '
        function val(l) { if (l ~ /^unset /) return "unset"; sub(/^set [A-Z_]+=/, "", l); return l }
        /CLAUDE_CODE_SESSION_ATTENDED/ { att = val($0) }
        /CLAUDE_CODE_ENTRYPOINT/       { ep  = val($0) }
        /CLAUDE_CODE_SESSION_ID/       { sid = val($0) }
        /CODEX_THREAD_ID/              { cx  = val($0) }
        /OPENCODE_SESSION_ID/          { oc  = val($0) }
        /DIRECTOR_DISABLE/             { dis = val($0) }
        END { printf "  | env ATT=%s EP=%s SID=%s CX=%s OC=%s DIS=%s", att, ep, sid, cx, oc, dis }' "$e"
    else
      printf '  | (no env file)'
    fi
    l1status="$d/line1.$base.status"
    if [ -f "$l1status" ]; then
      printf '  | line1 %s' "$(cat "$l1status")"
      l1file="$d/line1.$base.jsonl"
      if [ -f "$l1file" ]; then
        l1="$(jq -c --arg psid "$psid" '.payload | {id, session_id, source, thread_source, originator, parent_thread_id, forked_from_id} | with_entries(select(.value != null)) | (if .id == $psid then .id = "eq-hook-sid" else . end)' "$l1file" 2>/dev/null || true)"
        [ -n "$l1" ] && printf ' %s' "$l1" || printf ' (line 1 not parseable as complete JSON)'
        # the copy must be of the thread the payload's own transcript_path names
        l1id="$(jq -r '.payload.id // empty' "$l1file" 2>/dev/null)"
        l1flag=""
        if [ -z "$tp" ]; then
          l1flag="a line-1 copy exists but the payload has no top-level transcript_path string"
        elif [ -n "$l1id" ]; then
          case "$tpraw" in
            ????????-????-????-????-????????????) [ "$l1id" = "$tpraw" ] || l1flag="line-1 id differs from the thread id of the payload's transcript_path" ;;
            *) l1flag="" ;;
          esac
        fi
        [ -n "$l1flag" ] && printf '  !! LOGGER ERROR: %s' "$l1flag"
      fi
    else
      printf '  | (no line1 status)'
    fi
    printf '\n'
  done < <(awk 'NF >= 2 { n++; c[$2]++; print n, $1, $2, c[$2] }' "$d/fired.log")
}

for d in "$@"; do summarize_one "$d"; done
