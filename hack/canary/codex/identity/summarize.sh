#!/usr/bin/env bash
# summarize.sh <run-dir>... — one line per hook firing of a Codex identity
# capture, in firing order (fired.log line order; timestamps only have second
# resolution), then one line for its rollout line-1 copy.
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
# Reads the capture layout of hooks/logger.sh.
unset CDPATH
command -v jq >/dev/null 2>&1 || { echo "summarize.sh: needs jq" >&2; exit 1; }
[ "$#" -ge 1 ] || { echo "usage: summarize.sh <run-dir>..." >&2; exit 2; }

summarize_one() {
  local d="$1" seq ts ev k p base e f psid tp tpid line l1 l1status l1file
  printf '== %s\n' "$d"
  [ -f "$d/fired.log" ] || { echo "(no fired.log: no hook fired)"; return 0; }
  while read -r seq ts ev k; do
    p=""
    for f in "$d"/payload."$ev"."$k".*.json; do [ -f "$f" ] && { p="$f"; break; }; done
    if [ -z "$p" ]; then printf '%3d %s %s  (no payload file %s.%s)\n' "$seq" "$ts" "$ev" "$ev" "$k"; continue; fi
    base="${p##*/payload.}"; base="${base%.json}"
    psid="$(jq -r '.session_id // empty' "$p" 2>/dev/null)"
    tp="$(jq -r '.transcript_path // empty' "$p" 2>/dev/null)"
    tpid=""
    if [ -n "$tp" ]; then
      tpid="${tp##*/}"; tpid="${tpid%.jsonl}"; tpid="${tpid: -36}"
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
      fi
    else
      printf '  | (no line1 status)'
    fi
    printf '\n'
  done < <(awk 'NF >= 2 { n++; c[$2]++; print n, $1, $2, c[$2] }' "$d/fired.log")
}

for d in "$@"; do summarize_one "$d"; done
