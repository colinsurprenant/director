#!/usr/bin/env bash
# sanitize.sh: turn raw identity-canary captures into the sanitized files that
# are committed under <module>/findings/identity-*/.
#
# Raw captures hold session ids, home and temp paths, prompts, model and agent
# names and (Codex) account data. They stay private. This script copies only
# what a findings.md entry cites, with every id and path replaced by a
# placeholder, so the equality observations stay checkable and nothing private
# reaches the public repo. Run it once per findings dir; hack/canary/leakcheck.sh
# is the safety net behind it.
#
# Usage:
#   sanitize.sh [--out DIR] [--map PREFIX=PLACEHOLDER]... RAW_DIR FINDINGS_DIR
#       Read FINDINGS_DIR/manifest.json, take the raw files it names from
#       RAW_DIR, write the sanitized files and print, per output file, the kept
#       field or line list. With --out the new generation is written to DIR (a
#       new dir), with a verbatim copy of manifest.json and findings.md, so that
#       `diff -r DIR FINDINGS_DIR` is the whole reproduction check. With no --out
#       FINDINGS_DIR itself is regenerated in place: manifest.json and findings.md
#       are kept, every other file in it is replaced, and a file no manifest entry
#       produces is gone. Either way it is all or nothing: the new generation is
#       staged in a dir beside the target (same filesystem), then renamed in (for
#       an in-place run: the old dir is renamed aside, the stage renamed in, and on
#       any failure the old dir is renamed back before the old copy is removed), so
#       a failure leaves the target exactly as it was.
#   sanitize.sh --check FINDINGS_DIR
#       Check that findings.md cites every kept file, field and line under the
#       O-label that the manifest names, quotes every kept command line, that every
#       file the manifest produces is there (a regular file), that the dir holds no
#       file or dir the manifest does not produce (findings.md and manifest.json
#       aside), that nothing in the dir (nor FINDINGS_DIR itself) is a symbolic
#       link (a link is never accepted, whatever its name, and this script never
#       writes one: a manifest.json or findings.md that is a link is refused), and
#       that findings.md cites no script internals: outside its "## Commands"
#       section (the sanitized command lines, quoted verbatim) it names no .sh, .py,
#       .js or .go file and no canary_ function except sanitize.sh and leakcheck.sh
#       (the commands a reader runs) and the files of its own dir.
#   sanitize.sh --selftest
#       Run a synthetic sample of the NEW capture layout (built in a temp dir,
#       never committed) through the sanitizer, the check and the leak check.
#       CANARY_SELFTEST_SUT=<path to another copy of this script> runs the sanitizer
#       cases against that copy (to show that a case fails on an older version).
#
# Extra path prefixes (a private build root, say) come from an uncommitted input
# only: --map PREFIX=PLACEHOLDER (repeatable) or CANARY_SANITIZE_MAP (one such pair
# per line). The placeholder is one of <HOME> <TMP> <SCRATCH> <PROJECT>. Never put a
# prefix in manifest.json or findings.md (findings.md may say that a prefix was
# replaced, not what it was); the sanitizer never prints one. leakcheck.sh's abs-path
# class catches an absolute path that was not replaced. A prefix is replaced where a
# path starts, by the rule of that class: its "/" comes after a character outside
# [A-Za-z0-9_.] that is not the ">" closing a named placeholder (so --opt=/p, a,/p,
# 2>/p, x@/p, ${X:-/p} and an attached option -I/p are replaced, and <scratch>/p, p
# under a placeholder, is not), and it ends at a path component boundary.
#
# Capture layouts it accepts (kinds below; a manifest entry names one):
#   old (2026-11-13)  fired.log "<epoch.ms> <Event> pid=.. ppid=.. cwd=..";
#                     env.<Event>.<n>.<pid>.txt as sorted NAME=value lines
#                     (absent name = not set); rollout-*.line1.json extracts.
#   new               fired.log "<ISO-UTC-seconds> <Event> <pid>" (the Claude Code,
#                     Codex and Copilot loggers; the pid names the payload file of
#                     the line) or "<ISO-UTC-seconds> <Event>" (older captures);
#                     env.* with six "set NAME=<value>" or "unset NAME" lines;
#                     Codex line1.<Event>.<n>.<pid>.jsonl (raw first line) plus a
#                     .status line; Copilot envnames.* (names only).
#
# Manifest (JSON):
#   { "harness": "...", "version": "...",
#     "files": [ { "src": "cc/run/payload.X.1.123.json",   # relative to RAW_DIR; a glob
#                                                          # needs "pick": N (Nth match)
#                  "dst": "run/payload.X.1.123.json",      # the committed file name; a raw
#                                                          # id in the src name must appear
#                                                          # in it as its placeholder
#                  "kind": "json|line1|text|env|envnames|firedlog",
#                  "keep": [ { "item": "...", "cites": ["O-XX1"] } ],
#                  "absent": ["literal that must NOT occur in the raw file"] } ] }
#   item by kind:  json/line1  a jq-style path (.a.b), plus the item "keys" (required):
#                              the file always keeps its full top-level key list,
#                              every uncited value becomes "<redacted>". For line1
#                              the key list is type and payload_keys.
#                  text        an ERE; the lines it matches are kept.
#                  env         a variable NAME; "mode":"present" keeps only that it
#                              is set (value "<redacted>"). Output is always
#                              "set NAME=<value>" or "unset NAME", in item order.
#                  envnames    an ERE on variable names; output is the sorted names.
#                  firedlog    an ERE on the event name; output is "<ISO> <Event>"
#                              (milliseconds kept when the raw stamp has them), plus
#                              " <pid>" when the raw line has exactly three fields and
#                              the third is all digits; any other line (the old layout's
#                              pid=.. ppid=.. cwd=.. fields) gives the two fields only.
#   cites          the findings.md entries (### O-XX1) that name this item, or
#                  "commands" for the sanitized command lines.
#
# Placeholders are keyed by the raw VALUE, never by the field it sits in. Within
# one findings dir the same raw id gets the same placeholder in every file, field,
# line and file name, and different ids get different ones:
#   UUID-n  full UUID (Claude Code, Copilot ids)    UUIDV7-n  UUID with version 7 (Codex)
#   SES-n   OpenCode ses_ id                        AGENT-n   Claude agent id (a + 16 hex)
# numbered by first appearance. Paths: <HOME>, <TMP>, <SCRATCH> replace the home,
# temp and session-scratch prefixes, <PROJECT> a Claude Code project-dir name (and
# any --map prefix mapped to it); id segments after them become placeholders.
#
# Needs: bash, jq, grep, sed, awk (nothing else).

set -euo pipefail
unset CDPATH
# A caller's shell functions (for example a grep wrapper) must not stand in for the tools.
unset -f grep sed awk jq cat sort head cut paste mktemp 2>/dev/null || true

PROG="sanitize.sh"
SELF_DIR="$(CDPATH='' cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd -P)"
SELF="$SELF_DIR/$(basename -- "${BASH_SOURCE[0]}")"

die() { printf '%s: %s\n' "$PROG" "$*" >&2; exit 1; }

need() { command -v "$1" >/dev/null 2>&1 || die "missing dependency: $1"; }
for _t in jq grep sed awk mktemp sort head cut paste; do need "$_t"; done

# The placeholders this script emits for a path prefix; --map may only name one of them.
# leakcheck.sh keeps the full list (these plus the capture-time ones) for its abs-path class.
SANITIZER_PLACEHOLDERS="<HOME> <TMP> <SCRATCH> <PROJECT>"

SENTINEL="$(printf '\001')"   # masks the "/" after a placeholder while the --map rules run
STAGE=""          # working dir for the run (scrub temp files, the new generation before it is staged)
NEWDIR=""         # the new generation, staged beside the target; renamed in when complete
OLDHOLD=""        # for an in-place run: a dir that holds the old generation as OLDHOLD/prev
DEST=""           # the target dir
MAP_PAIRS=""      # extra prefix<TAB>placeholder lines (see add_map)
SELFTEST_TMP=""

# cleanup: remove every temp dir. A run stopped between the two renames of an in-place
# swap (the old generation is in OLDHOLD/prev and the target is missing) puts the old
# generation back first, and keeps its hold dir if it cannot.
cleanup() {
  if [ -n "$OLDHOLD" ] && [ -d "$OLDHOLD/prev" ] && [ ! -e "$DEST" ]; then
    mv -- "$OLDHOLD/prev" "$DEST" \
      || printf '%s: could not put the previous generation back; it is in %s\n' "$PROG" "$OLDHOLD" >&2
  fi
  [ -z "$STAGE" ] || rm -rf -- "$STAGE"
  [ -z "$NEWDIR" ] || rm -rf -- "$NEWDIR"
  if [ -n "$OLDHOLD" ] && { [ ! -e "$OLDHOLD/prev" ] || [ -e "$DEST" ]; }; then rm -rf -- "$OLDHOLD"; fi
  return 0
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM
trap 'exit 129' HUP

# ---------------------------------------------------------------------------
# Scrubbing: paths, then ids.

HEXC='[0-9a-fA-F]'
UUID_RE="${HEXC}{8}-${HEXC}{4}-${HEXC}{4}-${HEXC}{4}-${HEXC}{12}"
ID_RE="${UUID_RE}|ses_[A-Za-z0-9]{12,}|a[0-9a-f]{16}"

# add_map <PREFIX=PLACEHOLDER>: record one extra prefix. Refuses on any doubt, and
# never repeats a prefix in a message (a private path must not reach a log).
add_map() {
  local pair="$1" prefix ph
  case "$pair" in *=*) ;; *) die "--map: expected PREFIX=PLACEHOLDER" ;; esac
  prefix="${pair%%=*}"; ph="${pair#*=}"
  while :; do case "$prefix" in ?*/) prefix="${prefix%/}" ;; *) break ;; esac; done
  case "$prefix" in /?*) ;; *) die "--map: the prefix must be an absolute path other than /" ;; esac
  case "$prefix" in *[!A-Za-z0-9_./-]*) die "--map: a prefix may hold only letters, digits and the characters _ . / -" ;; esac
  case "$prefix/" in */../*|*/./*|*//*) die "--map: a prefix may have no empty, . or .. component" ;; esac
  case " $SANITIZER_PLACEHOLDERS " in *" $ph "*) ;; *) die "--map: the placeholder must be one of: $SANITIZER_PLACEHOLDERS" ;; esac
  MAP_PAIRS="${MAP_PAIRS}${prefix}"$'\t'"${ph}"$'\n'
}

load_env_maps() {
  local line
  while IFS= read -r line; do
    [ -n "$line" ] || continue
    add_map "$line"
  done <<< "${CANARY_SANITIZE_MAP:-}"
}

# The path rules live in a sed script written once per run. The bracketed
# letters ([s], [r], [m]...) keep this file itself clear of the literal prefixes
# that hack/canary/leakcheck.sh looks for.
write_path_rules() {
  local rules="$1" user prefix ph esc mask hi="" i oct ch
  : > "$rules"
  # The bytes above 0x7F, as characters of a bracket expression (the rules run under
  # LC_ALL=C): they count like letters, as they do in leakcheck.sh's abs-path class.
  for ((i = 128; i < 256; i++)); do printf -v oct '%03o' "$i"; printf -v ch "\\$oct"; hi="$hi$ch"; done
  # Extra prefixes first, longest first. A prefix starts a path where leakcheck.sh's
  # abs-path class says one starts: after a character outside [A-Za-z0-9_.] that is not
  # the ">" closing a named placeholder, or as the "/" of an attached option (-I/p). The
  # "/" after a placeholder is masked (one control byte, SENTINEL) for the duration of
  # the map rules, so <scratch>/p is left alone; an unmasking rule follows the last map.
  mask="s#(<[^<>/[:space:]]+>)/#\\1$SENTINEL#g"
  while IFS=$'\t' read -r prefix ph; do
    [ -n "$prefix" ] || continue
    esc="${prefix//./\\.}"
    # Twice: the boundary character after one occurrence is also the one before the next.
    for _ in 1 2; do
      printf '%s\n' "$mask" >> "$rules"
      printf 's#(^|[^A-Za-z0-9_.%s])%s([^A-Za-z0-9_.%s-]|$)#\\1%s\\2#g\n' "$hi" "$esc" "$hi" "$ph" >> "$rules"
      printf 's#(^|[^-A-Za-z0-9_./<>+@%%~$%s])(-+[A-Za-z]*)%s([^A-Za-z0-9_.%s-]|$)#\\1\\2%s\\3#g\n' "$hi" "$esc" "$hi" "$ph" >> "$rules"
    done
  done < <(printf '%s' "$MAP_PAIRS" | awk -F'\t' '{ print length($1) "\t" $0 }' | LC_ALL=C sort -rn | cut -f2-)
  [ -z "$MAP_PAIRS" ] || printf 's#%s#/#g\n' "$SENTINEL" >> "$rules"
  cat >> "$rules" <<'EOF'
s#/\.claude/projects/[^/[:space:]"']+#/.claude/projects/<PROJECT>#g
s#(/p[r]ivate)?/t[m]p/claude-[0-9]+/[^[:space:]"']*/scratchpad#<SCRATCH>#g
s#(/p[r]ivate)?/v[a]r/folders/[^/[:space:]"']+/[^/[:space:]"']+/T#<TMP>#g
s#(/p[r]ivate)?/t[m]p([^A-Za-z0-9_.-]|$)#<TMP>\2#g
EOF
  user="$(id -un 2>/dev/null || true)"
  if [ -n "$user" ] && [ "${#user}" -ge 3 ]; then
    # The dash-encoded home that Claude Code puts in project dir names.
    printf 's#-U[s]ers-%s#-<HOME>#g\n' "$user" >> "$rules"
  fi
  cat >> "$rules" <<'EOF'
s#/U[s]ers/[^/[:space:]"']+#<HOME>#g
s#/h[o]me/[^/[:space:]"']+#<HOME>#g
EOF
}

# ph_for <raw> <class>: the placeholder for a raw id, allocating one on first sight.
ph_for() {
  local raw="$1" cls="$2" ph n
  ph="$(awk -F'\t' -v t="$raw" '$1 == t { print $2; exit }' "$MAP")"
  if [ -z "$ph" ]; then
    n="$(awk -F'\t' -v c="$cls-" 'index($2, c) == 1 { n++ } END { print n + 1 }' "$MAP")"
    ph="$cls-$n"
    printf '%s\t%s\n' "$raw" "$ph" >> "$MAP"
  fi
  printf '%s' "$ph"
}

# scrub: stdin to stdout, paths first (so the scratch prefix, which embeds the
# dispatching session's id, never takes a placeholder number), then ids.
scrub() {
  local in="$STAGE/scrub.in" tok cls ph script="$STAGE/scrub.sed"
  cat > "$in"
  if [ -n "$MAP_PAIRS" ] && grep -q "$SENTINEL" "$in"; then die "an input holds the control byte (0x01) that the --map rules use as a mask"; fi
  LC_ALL=C sed -E -f "$RULES" "$in" > "$in.p"
  : > "$script"
  while IFS= read -r tok; do
    [ -n "$tok" ] || continue
    if [ "${tok#ses_}" != "$tok" ]; then cls=SES
    elif [ "${#tok}" -eq 17 ]; then cls=AGENT
    elif [ "${tok:14:1}" = 7 ]; then cls=UUIDV7
    else cls=UUID; fi
    ph="$(ph_for "$tok" "$cls")"
    printf 's/%s/%s/g\n' "$tok" "$ph" >> "$script"
  done < <(grep -owE "$ID_RE" "$in.p" | awk '!seen[$0]++' || true)
  if [ -s "$script" ]; then sed -f "$script" "$in.p"; else cat "$in.p"; fi
}

# ---------------------------------------------------------------------------
# Kinds. Each takes: <rawfile> <entry-json> and prints the sanitized text
# (before scrub) on stdout; the kept list goes to $LIST.

# json_redact <file> <paths-json>: every top-level key stays; any value that is
# not cited (and holds no cited descendant) becomes "<redacted>".
json_redact() {
  jq --argjson paths "$2" '
    def keep($cur):
      . as $v
      | if ($paths | any(. == $cur)) then $v
        elif (($v | type) == "object")
             and (($cur | length) == 0 or ($paths | any(.[0:($cur | length)] == $cur)))
          then with_entries(.key as $k | .value |= keep($cur + [$k]))
        else "<redacted>" end;
    if type == "object" then keep([]) else error("not a JSON object") end' "$1"
}

item_paths() { # item_paths <entry-json> [extra-path-json ...]: jq-path items as a JSON array of arrays
  printf '%s' "$1" | jq -c '[.keep[].item | select(. != "keys") | ltrimstr(".") | split(".")]'
}

require_paths() { # require_paths <jsonfile> <paths-json>: every cited path exists in the raw JSON
  jq -e --argjson paths "$2" '[paths] as $all | $paths | all(. as $p | $all | any(. == $p))' "$1" >/dev/null \
    || die "$ENTRY_DESC: a kept json path does not exist in the raw file"
}

kind_json() {
  local raw="$1" entry="$2" paths
  jq -e . "$raw" >/dev/null 2>&1 || die "$ENTRY_DESC: raw file is not valid JSON"
  paths="$(item_paths "$entry")"
  require_paths "$raw" "$paths"
  json_redact "$raw" "$paths"
  printf '  keys (%s): %s\n' "$(jq 'keys_unsorted | length' "$raw")" "$(jq -r 'keys_unsorted | join(" ")' "$raw")" >> "$LIST"
  printf '  kept: %s\n' "$(printf '%s' "$entry" | jq -r '[.keep[].item] | join(" ")')" >> "$LIST"
}

kind_line1() {
  local raw="$1" entry="$2" paths norm="$STAGE/line1.norm"
  head -n 1 "$raw" | jq -c '
    if (type == "object") and ((.payload | type) == "object")
      then { type: .type, payload_keys: (.payload_keys // (.payload | keys_unsorted)), payload: .payload }
      else error("line 1 is not a session_meta object") end' > "$norm" 2>/dev/null \
    || die "$ENTRY_DESC: line 1 is not a parseable session_meta object"
  paths="$(item_paths "$entry" | jq -c '. + [["type"], ["payload_keys"]]')"
  require_paths "$norm" "$paths"
  json_redact "$norm" "$paths"
  printf '  keys (%s): %s\n' "$(jq '.payload_keys | length' "$norm")" "$(jq -r '.payload_keys | join(" ")' "$norm")" >> "$LIST"
  printf '  kept: %s (keys = type, payload_keys)\n' "$(printf '%s' "$entry" | jq -r '[.keep[].item] | join(" ")')" >> "$LIST"
}

kind_text() {
  local raw="$1" entry="$2" pat nums args=() all
  while IFS= read -r pat; do
    nums="$(grep -anE -e "$pat" "$raw" | cut -d: -f1 | paste -sd, - || true)"
    [ -n "$nums" ] || die "$ENTRY_DESC: kept line pattern /$pat/ matched nothing"
    printf '  kept lines %s: /%s/\n' "$nums" "$pat" >> "$LIST"
    args+=(-e "$pat")
  done < <(printf '%s' "$entry" | jq -r '.keep[].item')
  # Trailing blanks go: the committed files must pass git's whitespace check.
  all="$(grep -aE "${args[@]}" "$raw" | sed -E 's/[[:space:]]+$//')"
  printf '%s\n' "$all"
}

# env_state <rawfile> <NAME>: "U" when unset, "S<value>" when set. Reads both layouts.
env_state() {
  awk -v n="$2" '
    { line = $0; sub(/\r$/, "", line)
      if (line ~ /^unset /) { if (substr(line, 7) == n) { print "U"; found = 1; exit } ; next }
      s = line; if (s ~ /^set /) s = substr(s, 5)
      i = index(s, "="); if (i == 0) next
      if (substr(s, 1, i - 1) == n) { print "S" substr(s, i + 1); found = 1; exit } }
    END { if (!found) print "U" }' "$1"
}

kind_env() {
  local raw="$1" entry="$2" name mode st
  while IFS=$'\t' read -r name mode; do
    case "$name" in *[!A-Za-z0-9_]*|'') die "$ENTRY_DESC: bad env name in the manifest" ;; esac
    st="$(env_state "$raw" "$name")"
    case "$st" in
      U) printf 'unset %s\n' "$name" ;;
      S*) if [ "$mode" = present ]; then printf 'set %s=<redacted>\n' "$name"; else printf 'set %s=%s\n' "$name" "${st#S}"; fi ;;
    esac
    printf '  kept: %s%s\n' "$name" "$([ "$mode" = present ] && printf ' (presence only)')" >> "$LIST"
  done < <(printf '%s' "$entry" | jq -r '.keep[] | [.item, (.mode // "value")] | @tsv')
}

kind_envnames() {
  local raw="$1" entry="$2" pats names kept
  pats="$(printf '%s' "$entry" | jq -r '[.keep[].item] | join("|")')"
  names="$(awk '
    { line = $0; sub(/\r$/, "", line)
      if (line ~ /^unset /) next
      if (line ~ /^set /) line = substr(line, 5)
      i = index(line, "="); if (i > 0) line = substr(line, 1, i - 1)
      if (line ~ /^[A-Za-z_][A-Za-z0-9_]*$/) print line }' "$raw" | LC_ALL=C sort -u)"
  kept="$(printf '%s\n' "$names" | grep -E "$pats" || true)"
  [ -n "$kept" ] || die "$ENTRY_DESC: no variable name matches /$pats/"
  printf '%s\n' "$kept"
  printf '  kept names matching /%s/: %s of %s\n' "$pats" "$(printf '%s\n' "$kept" | wc -l | tr -d ' ')" "$(printf '%s\n' "$names" | wc -l | tr -d ' ')" >> "$LIST"
}

kind_firedlog() {
  local raw="$1" entry="$2" pats out rc=0
  pats="^($(printf '%s' "$entry" | jq -r '[.keep[].item] | join("|")'))$"
  out="$(awk -v pats="$pats" '
    function pad(n, w,   s) { s = n ""; while (length(s) < w) s = "0" s; return s }
    function iso(t,   p, sec, ms, days, rem, z, era, doe, yoe, y, doy, mp, d, m, h, mi, s) {
      p = index(t, "."); if (p) { sec = substr(t, 1, p - 1); ms = substr(t, p + 1) } else { sec = t; ms = "" }
      sec = sec + 0
      days = int(sec / 86400); rem = sec - days * 86400
      z = days + 719468; era = int(z / 146097); doe = z - era * 146097
      yoe = int((doe - int(doe / 1460) + int(doe / 36524) - int(doe / 146096)) / 365)
      y = yoe + era * 400; doy = doe - (365 * yoe + int(yoe / 4) - int(yoe / 100)); mp = int((5 * doy + 2) / 153)
      d = doy - int((153 * mp + 2) / 5) + 1; m = (mp < 10) ? mp + 3 : mp - 9; if (m <= 2) y++
      h = int(rem / 3600); mi = int((rem - h * 3600) / 60); s = rem - h * 3600 - mi * 60
      return pad(y, 4) "-" pad(m, 2) "-" pad(d, 2) "T" pad(h, 2) ":" pad(mi, 2) ":" pad(s, 2) ((ms == "") ? "" : "." ms) "Z"
    }
    NF == 0 { next }
    {
      t = $1; ev = $2
      if (t ~ /^[0-9]+\.[0-9]+$/ || t ~ /^[0-9]+$/) t = iso(t)
      else if (t !~ /^[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9]T[0-9][0-9]:[0-9][0-9]:[0-9][0-9](\.[0-9]+)?Z$/) { bad = NR; exit 2 }
      if (ev == "") { bad = NR; exit 2 }
      pid = ""
      if (NF == 3 && $3 ~ /^[0-9]+$/) pid = " " $3
      if (ev ~ pats) { print t " " ev pid; kept++ }
    }
    END { if (bad) { print "bad line " bad > "/dev/stderr"; exit 2 } if (!kept) exit 3 }' "$raw")" || rc=$?
  case "$rc" in
    0) ;;
    3) die "$ENTRY_DESC: no fired.log line matches the kept events" ;;
    *) die "$ENTRY_DESC: unrecognised fired.log line" ;;
  esac
  printf '%s\n' "$out"
  printf '  kept: %s lines, events /%s/\n' "$(printf '%s\n' "$out" | wc -l | tr -d ' ')" "$pats" >> "$LIST"
}

# ---------------------------------------------------------------------------
# Run.

valid_dst() { # a safe relative file name: no absolute path, no .., plain characters
  case "$1" in /*|*..*|'') return 1 ;; esac
  case "$1" in *[!A-Za-z0-9._/+-]*) return 1 ;; esac
  return 0
}

resolve_src() { # resolve_src <raw-dir> <src> <pick>: the one raw file the entry names
  local raw="$1" src="$2" pick="$3" hits n=0 f
  case "$src" in
    *[\*\?\[]*)
      [ -n "$pick" ] || die "$ENTRY_DESC: a glob src needs a pick"
      hits="$( cd -- "$raw" && set +f && for f in $src; do [ -e "$f" ] && printf '%s\n' "$f"; done | LC_ALL=C sort)"
      printf '%s\n' "$hits" | sed -n "${pick}p"
      ;;
    *) printf '%s\n' "$src" ;;
  esac
}

run_manifest() {
  local raw="$1" find="$2" out="$3" manifest entry i=0 count src pick kind dst srcfile want
  manifest="$find/manifest.json"
  [ -f "$manifest" ] || die "no $manifest"
  [ ! -L "$manifest" ] || die "$manifest is a symbolic link; refusing"
  [ ! -L "$find/findings.md" ] || die "$find/findings.md is a symbolic link; refusing"
  jq -e '.files | type == "array"' "$manifest" >/dev/null 2>&1 || die "$manifest: no files array"
  # Every kept item must name the entry that cites it.
  jq -e '[.files[] | (.keep // [])[] | (.cites // []) | length] | all(. > 0)' "$manifest" >/dev/null \
    || die "$manifest: a kept item has no cites"

  DEST="$out"
  STAGE="$(mktemp -d "${TMPDIR:-/tmp}/canary-sanitize.XXXXXX")"
  MAP="$STAGE/map.tsv"; : > "$MAP"
  RULES="$STAGE/path.sed"; write_path_rules "$RULES"
  mkdir -p "$STAGE/out"

  count="$(jq '.files | length' "$manifest")"
  while [ "$i" -lt "$count" ]; do
    entry="$(jq -c ".files[$i]" "$manifest")"
    src="$(printf '%s' "$entry" | jq -r '.src // empty')"
    pick="$(printf '%s' "$entry" | jq -r '.pick // empty')"
    kind="$(printf '%s' "$entry" | jq -r '.kind // empty')"
    dst="$(printf '%s' "$entry" | jq -r '.dst // empty')"
    ENTRY_DESC="entry $((i + 1)) ($kind)"
    [ -n "$src" ] || die "$ENTRY_DESC: no src"
    [ -n "$dst" ] || die "$ENTRY_DESC: no dst"
    case "$kind" in
      json|line1)
        printf '%s' "$entry" | jq -e '[.keep[]?.item] | index("keys") != null' >/dev/null \
          || die "$ENTRY_DESC: a json entry must keep the item \"keys\" (its key list is always kept, so an entry cites it)" ;;
    esac
    src="$(resolve_src "$raw" "$src" "$pick")"
    [ -n "$src" ] && [ -f "$raw/$src" ] || die "$ENTRY_DESC: raw file not found"
    srcfile="$raw/$src"

    valid_dst "$dst" || die "$ENTRY_DESC: unusable dst name"
    if printf '%s' "$dst" | grep -qE "$ID_RE"; then die "$ENTRY_DESC: dst carries a raw id; use its placeholder"; fi
    if printf '%s' "$(basename -- "$src")" | grep -qE "$ID_RE"; then
      want="$(printf '%s' "$(basename -- "$src")" | scrub)"
      [ "$want" = "$(basename -- "$dst")" ] || die "$ENTRY_DESC: the src name carries an id; dst must end in $want"
    fi
    [ ! -e "$STAGE/out/$dst" ] || die "$ENTRY_DESC: two entries write $dst"
    ENTRY_DESC="$dst ($kind)"

    LIST="$STAGE/list.part"; : > "$LIST"
    mkdir -p "$STAGE/out/$(dirname -- "$dst")"
    case "$kind" in
      json) kind_json "$srcfile" "$entry" ;;
      line1) kind_line1 "$srcfile" "$entry" ;;
      text) kind_text "$srcfile" "$entry" ;;
      env) kind_env "$srcfile" "$entry" ;;
      envnames) kind_envnames "$srcfile" "$entry" ;;
      firedlog) kind_firedlog "$srcfile" "$entry" ;;
      *) die "$ENTRY_DESC: unknown kind" ;;
    esac | scrub > "$STAGE/out/$dst.part"
    [ "${PIPESTATUS[0]}" -eq 0 ] || die "$ENTRY_DESC: failed"
    mv -- "$STAGE/out/$dst.part" "$STAGE/out/$dst"

    # absent: literals that must not occur in the raw file at all.
    while IFS= read -r lit; do
      [ -n "$lit" ] || continue
      if grep -qaF -- "$lit" "$srcfile"; then die "$ENTRY_DESC: the raw file contains the absent literal \"$lit\""; fi
      printf '  absent "%s": not found in the raw file\n' "$lit" >> "$LIST"
    done < <(printf '%s' "$entry" | jq -r '(.absent // [])[]')

    printf '%s\n' "$dst"
    cat "$LIST"
    i=$((i + 1))
  done

  publish "$find" "$out" "$manifest"
  printf '%s: %s file(s) written%s\n' "$PROG" "$count" "$([ -z "$MAP_PAIRS" ] || printf ' (extra prefixes replaced; values not shown)')"
}

# publish <findings-dir> <target> <manifest>: all or nothing. The new generation is
# built in a dir beside the target (same filesystem, so every step is a rename), with
# manifest.json and findings.md carried over, then:
#   new target       renamed into place;
#   in-place run     the old dir is renamed aside, the new one renamed in, the old one
#                    removed. Any failure between the two renames puts the old one back
#                    (cleanup), so the target is never left missing or half-written.
# A file the manifest does not produce is not carried over: it is gone.
publish() {
  local find="$1" target="$2" manifest="$3" parent base mode
  parent="$(dirname -- "$target")"; base="$(basename -- "$target")"
  mkdir -p -- "$parent"
  NEWDIR="$(mktemp -d "$parent/.$base.new.XXXXXX")"
  mode="$(printf '%o' $(( 0777 & ~0$(umask) )))"
  chmod -- "$mode" "$NEWDIR"
  cp -R -- "$STAGE/out/." "$NEWDIR/"
  cp -p -- "$manifest" "$NEWDIR/manifest.json"
  [ ! -f "$find/findings.md" ] || cp -p -- "$find/findings.md" "$NEWDIR/findings.md"
  # This script never writes a symbolic link: nothing above can make one, and this says so.
  [ -z "$(find "$NEWDIR" -type l -print -quit)" ] || die "the new generation holds a symbolic link; refusing"
  if [ "$target" = "$find" ]; then
    OLDHOLD="$(mktemp -d "$parent/.$base.old.XXXXXX")"
    mv -- "$target" "$OLDHOLD/prev"
    if [ "${CANARY_SANITIZE_FAULT:-}" = swap ]; then die "fault injected between the two renames (selftest hook)"; fi
    mv -- "$NEWDIR" "$target"
    NEWDIR=""
    rm -rf -- "$OLDHOLD"; OLDHOLD=""
  else
    [ ! -e "$target" ] || die "$target already exists"
    mv -- "$NEWDIR" "$target"
    NEWDIR=""
  fi
}

# ---------------------------------------------------------------------------
# --check: findings.md cites every kept item.

section_of() { # section_of <findings.md> <heading>: text under "### <heading>" (or "## <heading>") up to the next heading
  awk -v h="$2" '
    /^#+ / {
      inside = 0
      t = $0; sub(/^#+ /, "", t)
      if ((substr($0, 1, 4) == "### " || substr($0, 1, 3) == "## ") && (t == h || index(t, h " ") == 1)) { inside = 1; next }
    }
    inside { print }' "$1"
}

check_findings() {
  local find="$1" manifest fm bad=0 labels lab sec dst item line
  manifest="$find/manifest.json"; fm="$find/findings.md"
  [ ! -L "$find" ] || die "$find is a symbolic link; give the real findings dir"
  [ -f "$manifest" ] && [ -f "$fm" ] || die "need manifest.json and findings.md in $find"
  while IFS= read -r dst; do
    valid_dst "$dst" || die "$manifest: an unusable dst name in the files array"
  done < <(jq -r '.files[].dst // ""' "$manifest")
  labels="$(jq -r '[.files[] | (.keep // [])[] | .cites[]] | unique[]' "$manifest")"
  for lab in $labels; do
    case "$lab" in commands) sec="$(section_of "$fm" Commands | tr -d '\r')" ;; *) sec="$(section_of "$fm" "$lab" | tr -d '\r')" ;; esac
    [ -n "$sec" ] || { printf 'check: no entry for %s in findings.md\n' "$lab" >&2; bad=1; continue; }
    [ "$lab" != commands ] || continue   # the command lines are checked below, verbatim
    while IFS=$'\t' read -r dst item; do
      line="$(printf '%s\n' "$sec" | grep -F -- "\`$dst\`" | grep -F -- "$item" || true)"
      if [ -z "$line" ]; then
        printf 'check: %s does not cite %s item %s\n' "$lab" "$dst" "$item" >&2; bad=1
      fi
    done < <(jq -r --arg lab "$lab" '
      .files[] | . as $f | (.keep // [])[] | select(.cites | index($lab)) | [$f.dst, .item] | @tsv' "$manifest")
  done
  # Every file the manifest produces is there and is a regular file: evidence an entry
  # cites must be in the dir, not only named by the manifest. A link is reported with the
  # other links below and never read.
  while IFS= read -r dst; do
    [ ! -L "$find/$dst" ] || continue
    [ -f "$find/$dst" ] || { printf 'check: %s is produced by manifest.json but is absent or not a regular file (run the sanitizer)\n' "$dst" >&2; bad=1; }
  done < <(jq -r '.files[].dst' "$manifest")
  # No symbolic link anywhere in the dir, whatever its name.
  while IFS= read -r line; do
    printf 'check: %s is a symbolic link (a findings dir holds regular files only)\n' "$line" >&2; bad=1
  done < <(cd -- "$find" && find . -type l | sed 's#^\./##' | LC_ALL=C sort)
  # Every kept command line is quoted verbatim in findings.md.
  while IFS= read -r dst; do
    [ -f "$find/$dst" ] && [ ! -L "$find/$dst" ] || continue
    while IFS= read -r line; do
      [ -n "$line" ] || continue
      grep -qF -- "$line" "$fm" || { printf 'check: findings.md does not quote the line of %s: %s\n' "$dst" "$(printf '%s' "$line" | cut -c1-60)" >&2; bad=1; }
    done < "$find/$dst"
  done < <(jq -r '.files[] | select((.keep // []) | any(.cites | index("commands"))) | .dst' "$manifest")
  # findings.md cites only files of its own dir and the commands to run: no script or
  # function internals (those can change or not exist), outside the verbatim command lines.
  if ! awk -v dsts="$(jq -r '[.files[].dst] | join(" ")' "$manifest")" '
      BEGIN { n = split(dsts, a, " "); for (i = 1; i <= n; i++) { own[a[i]] = 1; b = a[i]; sub(/.*\//, "", b); own[b] = 1 }
              own["sanitize.sh"] = 1; own["leakcheck.sh"] = 1; own["hack/canary/sanitize.sh"] = 1; own["hack/canary/leakcheck.sh"] = 1 }
      { sub(/\r$/, "") }
      /^#+ / { cmd = ($0 ~ /^## Commands/) }
      cmd { next }
      { line = $0; gsub("[^A-Za-z0-9_./-]", " ", line); m = split(line, t, " ")
        for (i = 1; i <= m; i++) { tok = t[i]; sub(/[.]+$/, "", tok)
          if ((tok ~ /\.(sh|py|js|go)$/ || tok ~ /^canary_/) && !(tok in own)) { printf "check: findings.md line %d cites %s: script internals are not evidence; cite only files of this dir and the sanitize.sh and leakcheck.sh commands\n", NR, tok > "/dev/stderr"; bad = 1 } } }
      END { exit bad }' "$fm"; then bad=1; fi
  # The dir holds nothing the manifest does not produce (findings.md and manifest.json
  # aside): a stale file would be evidence no entry cites.
  local want_f have_f want_d have_d extra
  want_f="$(jq -r '.files[].dst, "findings.md", "manifest.json"' "$manifest" | LC_ALL=C sort -u)"
  have_f="$( cd -- "$find" && find . ! -type d -print | sed 's#^\./##' | LC_ALL=C sort -u )"
  extra="$(printf '%s\n' "$have_f" | grep -v '^$' | grep -vxF -f <(printf '%s\n' "$want_f") || true)"
  if [ -n "$extra" ]; then
    while IFS= read -r line; do printf 'check: %s is not produced by manifest.json (stale; regenerate in place to remove it)\n' "$line" >&2; done <<< "$extra"
    bad=1
  fi
  want_d="$(jq -r '.files[].dst' "$manifest" | awk '{ n = split($0, a, "/"); p = ""; for (i = 1; i < n; i++) { p = p (i > 1 ? "/" : "") a[i]; print p } }' | LC_ALL=C sort -u)"
  have_d="$( cd -- "$find" && find . -mindepth 1 -type d -print | sed 's#^\./##' | LC_ALL=C sort -u )"
  extra="$(printf '%s\n' "$have_d" | grep -v '^$' | grep -vxF -f <(printf '%s\n' "$want_d" | grep -v '^$' || printf '\n') || true)"
  if [ -n "$extra" ]; then
    while IFS= read -r line; do printf 'check: dir %s holds no file the manifest produces (stale)\n' "$line" >&2; done <<< "$extra"
    bad=1
  fi
  [ "$bad" -eq 0 ] || return 1
  printf 'check: findings.md cites every kept item (%s) of %s, every produced file is there, the dir holds nothing else (no link, no stale file), and findings.md cites no script internals\n' "$(jq '[.files[] | (.keep // [])[]] | length' "$manifest")" "$find"
}

# ---------------------------------------------------------------------------
# --selftest: a synthetic sample of the new layout, built here and thrown away.

selftest() {
  local t raw find out1 out2 uuid7 uuid4 agent home k_bi k_ca k_git rc=0 SUT="${CANARY_SELFTEST_SUT:-$SELF}"
  fails=0
  [ -f "$SUT" ] || die "no such script under test: $SUT"
  t="$(mktemp -d "${TMPDIR:-/tmp}/canary-sanitize-selftest.XXXXXX")"
  SELFTEST_TMP="$t"
  # CANARY_SELFTEST_KEEP=1 keeps the sample dir for inspection.
  if [ -n "${CANARY_SELFTEST_KEEP:-}" ]; then trap 'printf "%s: sample kept in %s\n" "$PROG" "$SELFTEST_TMP" >&2; cleanup' EXIT; else trap 'rm -rf -- "$SELFTEST_TMP"; cleanup' EXIT; fi
  raw="$t/raw"; find="$t/findings"; mkdir -p "$raw/run" "$find"
  # The sample values are assembled from parts so that this file carries no
  # literal id, home path or line-1 key (leakcheck.sh scans it like any other).
  uuid4="3f2b8c1e""-5a47-4d9e-8b21-c0ffee123456"
  uuid7="a1b2c3d4""-e5f6-7a8b-9c0d-112233445566"
  agent="a0123456""789abcdef"
  home="/Use""rs/someone"
  k_bi="base_instr""uctions"; k_ca="creator_acc""ount_id"; k_git="gi""t"
  printf '2026-11-20T10:00:01Z SessionStart\n2026-11-20T10:00:02Z SubagentStop\n2026-11-20T10:00:02Z Stop\n' > "$raw/run/fired.log"
  printf '{"session_id":"%s","agent_id":"%s","cwd":"%s/proj","prompt":"secret words","tool_response":{"stdout":"SID=%s","stderr":"x"}}' \
    "$uuid4" "$agent" "$home" "$uuid4" > "$raw/run/payload.SessionStart.1.4242.json"
  printf 'set CLAUDE_CODE_SESSION_ATTENDED=0\nset CLAUDE_CODE_ENTRYPOINT=sdk-cli\nset CLAUDE_CODE_SESSION_ID=%s\nunset CODEX_THREAD_ID\nunset OPENCODE_SESSION_ID\nset DIRECTOR_DISABLE=1\n' \
    "$uuid4" > "$raw/run/env.SessionStart.1.4242.txt"
  {
    jq -nc --arg u7 "$uuid7" --arg u4 "$uuid4" --arg kb "$k_bi" --arg kc "$k_ca" --arg kg "$k_git" \
      '{timestamp: "2026-11-20T10:00:00Z", type: "session_meta",
        payload: ({id: $u7, session_id: $u7, source: "exec", forked_from_id: $u4}
                  + {($kb): {text: "private words"}, ($kc): "acct-9", ($kg): {branch: "x"}})}'
    printf '{"second":"line"}\n'
  } > "$raw/run/line1.SessionStart.1.4242.jsonl"
  printf 'complete 321\n' > "$raw/run/line1.SessionStart.1.4242.status"
  printf 'COPILOT_HOME\nHOME\nPATH\nSECRET_THING\nCOPILOT_CLI\n' > "$raw/run/envnames.SessionStart.1.4242.txt"
  printf 'cd %s/proj && tool --id %s --home %s/x\n' "$home" "$uuid4" "$home" > "$raw/run/command.txt"
  cat > "$find/manifest.json" <<'EOF'
{ "harness": "selftest", "version": "0",
  "files": [
    { "src": "run/command.txt", "dst": "run/command.txt", "kind": "text", "keep": [ { "item": "^cd ", "cites": ["commands"] } ] },
    { "src": "run/payload.SessionStart.1.4242.json", "dst": "run/payload.SessionStart.1.4242.json", "kind": "json", "absent": ["no-such-literal"],
      "keep": [ { "item": "keys", "cites": ["O-ST1"] }, { "item": ".session_id", "cites": ["O-ST1"] }, { "item": ".agent_id", "cites": ["O-ST1"] },
                { "item": ".tool_response.stdout", "cites": ["O-ST1"] } ] },
    { "src": "run/env.SessionStart.1.4242.txt", "dst": "run/env.SessionStart.1.4242.txt", "kind": "env",
      "keep": [ { "item": "CLAUDE_CODE_SESSION_ID", "cites": ["O-ST1"] }, { "item": "CODEX_THREAD_ID", "cites": ["O-ST1"] },
                { "item": "CLAUDE_CODE_ENTRYPOINT", "mode": "present", "cites": ["O-ST1"] } ] },
    { "src": "run/line1.SessionStart.1.4242.jsonl", "dst": "run/line1.SessionStart.1.4242.jsonl", "kind": "line1",
      "keep": [ { "item": "keys", "cites": ["O-ST2"] }, { "item": ".payload.id", "cites": ["O-ST2"] }, { "item": ".payload.forked_from_id", "cites": ["O-ST2"] },
                { "item": ".payload.source", "cites": ["O-ST2"] } ] },
    { "src": "run/line1.SessionStart.1.4242.status", "dst": "run/line1.SessionStart.1.4242.status", "kind": "text", "keep": [ { "item": "^complete", "cites": ["O-ST2"] } ] },
    { "src": "run/envnames.SessionStart.1.4242.txt", "dst": "run/envnames.SessionStart.1.4242.txt", "kind": "envnames", "keep": [ { "item": "^COPILOT_", "cites": ["O-ST3"] } ] },
    { "src": "run/fired.log", "dst": "run/fired.log", "kind": "firedlog", "keep": [ { "item": ".*", "cites": ["O-ST3"] } ] }
  ] }
EOF
  cat > "$find/findings.md" <<'EOF'
## Commands
```
cd <HOME>/proj && tool --id UUID-1 --home <HOME>/x
```
### O-ST1
- `run/payload.SessionStart.1.4242.json`: keys, `.session_id`, `.agent_id`, `.tool_response.stdout`
- `run/env.SessionStart.1.4242.txt`: `CLAUDE_CODE_SESSION_ID`, `CODEX_THREAD_ID`, `CLAUDE_CODE_ENTRYPOINT`
### O-ST2
- `run/line1.SessionStart.1.4242.jsonl`: keys, `.payload.id`, `.payload.forked_from_id`, `.payload.source`
- `run/line1.SessionStart.1.4242.status`: `^complete`
### O-ST3
- `run/envnames.SessionStart.1.4242.txt`: `^COPILOT_`
- `run/fired.log`: all lines (`.*`)
EOF
  out1="$t/out1"; out2="$t/out2"
  if ! bash "$SUT" --out "$out1" "$raw" "$find" > "$t/run1.txt" 2>&1; then cat "$t/run1.txt" >&2; die "selftest: the sanitizer failed on the sample"; fi
  bash "$SUT" --out "$out2" "$raw" "$find" > /dev/null 2>&1 || die "selftest: second run failed"
  cat "$t/run1.txt" | head -12

  local P="$out1/run/payload.SessionStart.1.4242.json" L="$out1/run/line1.SessionStart.1.4242.jsonl" E="$out1/run/env.SessionStart.1.4242.txt"
  expect_ok "two runs write identical files" diff -r "$out1" "$out2"
  expect_eq "payload session_id -> UUID-1" "$(jq -r '.session_id' "$P")" UUID-1
  expect_eq "tool stdout carries the same placeholder" "$(jq -r '.tool_response.stdout' "$P")" "SID=UUID-1"
  expect_eq "agent id -> AGENT-1" "$(jq -r '.agent_id' "$P")" AGENT-1
  expect_eq "prompt text is redacted" "$(jq -r '.prompt' "$P")" '<redacted>'
  expect_eq "payload key list is complete" "$(jq -r 'keys_unsorted | join(",")' "$P")" "session_id,agent_id,cwd,prompt,tool_response"
  expect_eq "env value carries the same placeholder" "$(sed -n 1p "$E")" "set CLAUDE_CODE_SESSION_ID=UUID-1"
  expect_eq "unset name stays unset" "$(sed -n 2p "$E")" "unset CODEX_THREAD_ID"
  expect_eq "presence-only env value is redacted" "$(sed -n 3p "$E")" "set CLAUDE_CODE_ENTRYPOINT=<redacted>"
  expect_eq "line 1 forked_from_id matches the payload id" "$(jq -r '.payload.forked_from_id' "$L")" UUID-1
  expect_eq "line 1 id -> UUIDV7-1" "$(jq -r '.payload.id' "$L")" UUIDV7-1
  expect_eq "uncited line 1 field is redacted" "$(jq -r '.payload.session_id' "$L")" '<redacted>'
  expect_eq "line 1 key list is complete" "$(jq -r --arg k "$k_bi" '.payload_keys | index($k) != null' "$L")" true
  expect_eq "envnames keeps the matching names, sorted" "$(paste -sd, "$out1/run/envnames.SessionStart.1.4242.txt")" "COPILOT_CLI,COPILOT_HOME"
  expect_eq "ISO fired.log passes through" "$(head -n 1 "$out1/run/fired.log")" "2026-11-20T10:00:01Z SessionStart"
  expect_eq "command line: home paths and id replaced" "$(cat "$out1/run/command.txt")" "cd <HOME>/proj && tool --id UUID-1 --home <HOME>/x"
  expect_ok "--check: findings.md cites every kept item" bash "$SUT" --check "$out1"
  if [ -f "$SELF_DIR/leakcheck.sh" ]; then
    expect_ok "leakcheck passes on the sanitized sample" bash "$SELF_DIR/leakcheck.sh" --summary "$out1"
    bash "$SELF_DIR/leakcheck.sh" --summary "$raw" > /dev/null 2>&1 || rc=$?
    expect_eq "leakcheck fails on the raw sample" "$([ "$rc" -ne 0 ] && echo yes || echo no)" yes
  fi
  selftest_regen "$t" "$raw" "$find" "$out1" "$SUT"
  selftest_links "$t" "$raw" "$find" "$out1" "$SUT"
  selftest_prose "$t" "$out1" "$SUT"
  selftest_fired "$t" "$SUT"
  selftest_map "$t" "$SUT"
  expect_ok "leakcheck accepts every placeholder this script emits" selftest_placeholders
  [ "$fails" -eq 0 ] || die "selftest failed"
  printf '%s: selftest passed\n' "$PROG"
}

selftest_placeholders() {
  local ph all
  all="$(bash "$SELF_DIR/leakcheck.sh" --placeholders)"
  for ph in $SANITIZER_PLACEHOLDERS; do printf '%s\n' "$all" | grep -qxF -- "$ph" || return 1; done
}

# selftest_regen <tmp> <raw> <findings> <good-out> <sut>: in-place regeneration is all or
# nothing, drops files no entry produces, and --check refuses a dir that holds one.
selftest_regen() {
  local t="$1" raw="$2" find="$3" good="$4" sut="$5" ip="$1/inplace" rb="$1/rollback" ck="$1/chk" bad="$1/badentry" rc left
  mkdir -p "$ip/run" "$ip/stale-dir"
  cp -p -- "$find/manifest.json" "$find/findings.md" "$ip/"
  printf 'old\n' > "$ip/run/payload.old.json"; printf 'x\n' > "$ip/stale-dir/x.txt"; printf 'y\n' > "$ip/stale-top.txt"
  expect_ok "in-place run succeeds" bash "$sut" "$raw" "$ip"
  expect_ok "in-place run: files no entry produces are gone, the rest equals the --out run" diff -r "$good" "$ip"
  left="$(find "$t" -maxdepth 1 \( -name '.inplace.new.*' -o -name '.inplace.old.*' \) | wc -l | tr -d ' ')"
  expect_eq "in-place run leaves no staging or hold dir beside the target" "$left" 0

  # A failure between the two renames puts the old generation back, byte for byte.
  cp -R -- "$ip" "$rb"; printf 'extra\n' > "$rb/stale-top.txt"; cp -R -- "$rb" "$t/rollback.ref"
  rc=0; CANARY_SANITIZE_FAULT=swap bash "$sut" "$raw" "$rb" > /dev/null 2>&1 || rc=$?
  expect_eq "a failure between the two renames makes the run fail" "$([ "$rc" -ne 0 ] && echo yes || echo no)" yes
  expect_ok "... and the old generation is back, unchanged" diff -r "$t/rollback.ref" "$rb"
  left="$(find "$t" -maxdepth 1 \( -name '.rollback.new.*' -o -name '.rollback.old.*' \) | wc -l | tr -d ' ')"
  expect_eq "... and no staging or hold dir is left" "$left" 0

  # A failing entry stops before anything is replaced.
  cp -R -- "$ip" "$bad"; cp -R -- "$bad" "$t/badentry.ref"
  jq '.files[0].src = "run/no-such-file"' "$bad/manifest.json" > "$bad/m.tmp" && mv -- "$bad/m.tmp" "$bad/manifest.json"
  cp -R -- "$bad" "$t/badentry.ref2"
  rc=0; bash "$sut" "$raw" "$bad" > /dev/null 2>&1 || rc=$?
  expect_eq "an entry that fails makes the run fail" "$([ "$rc" -ne 0 ] && echo yes || echo no)" yes
  expect_ok "... and the dir is untouched" diff -r "$t/badentry.ref2" "$bad"

  # --check: a dir with a stale file or dir fails, the clean one passes.
  cp -R -- "$good" "$ck"
  expect_ok "--check passes on a dir that holds only what the manifest produces" bash "$sut" --check "$ck"
  printf 'x\n' > "$ck/run/stale.txt"
  expect_fail "--check fails on a file the manifest does not produce" bash "$sut" --check "$ck"
  rm -f -- "$ck/run/stale.txt"; mkdir -p "$ck/empty-stale-dir"
  expect_fail "--check fails on a dir that holds no produced file" bash "$sut" --check "$ck"
}

# selftest_links <tmp> <raw> <findings> <good-out> <sut>: --check fails when a file the
# manifest produces is absent, and on any symbolic link (also one with an expected name, a
# dir link, a dangling one, or the findings dir itself being a link); the sanitizer never
# writes a link and refuses a manifest.json or findings.md that is one.
selftest_links() {
  local t="$1" raw="$2" find="$3" good="$4" sut="$5" ck="$1/lnk" ip="$1/lnk-ip" n
  cp -R -- "$good" "$ck"
  expect_ok "--check passes on the clean generation (before the link and absence cases)" bash "$sut" --check "$ck"
  rm -f -- "$ck/run/fired.log"
  expect_fail "--check fails when a file the manifest produces (not a command file) is absent" bash "$sut" --check "$ck"
  cp -- "$good/run/fired.log" "$ck/run/fired.log"
  rm -f -- "$ck/run/command.txt"
  expect_fail "--check fails when a command file the manifest produces is absent" bash "$sut" --check "$ck"
  cp -- "$good/run/command.txt" "$ck/run/command.txt"

  # A link with an expected name: the target is a copy of the right content outside the dir.
  cp -- "$good/run/payload.SessionStart.1.4242.json" "$t/lnk-target.json"
  rm -f -- "$ck/run/payload.SessionStart.1.4242.json"
  ln -s "$t/lnk-target.json" "$ck/run/payload.SessionStart.1.4242.json"
  expect_fail "--check fails on a symbolic link that carries an expected file name" bash "$sut" --check "$ck"
  rm -f -- "$ck/run/payload.SessionStart.1.4242.json"
  cp -- "$t/lnk-target.json" "$ck/run/payload.SessionStart.1.4242.json"
  expect_ok "--check passes again with the regular file back" bash "$sut" --check "$ck"
  ln -s "$t/lnk-target.json" "$ck/run/extra-link.json"
  expect_fail "--check fails on a stale symbolic link" bash "$sut" --check "$ck"
  rm -f -- "$ck/run/extra-link.json"
  ln -s "$t/no-such-target" "$ck/run/dangling.json"
  expect_fail "--check fails on a dangling symbolic link" bash "$sut" --check "$ck"
  rm -f -- "$ck/run/dangling.json"
  mkdir -p "$t/lnk-dir-target"; ln -s "$t/lnk-dir-target" "$ck/linked-dir"
  expect_fail "--check fails on a symbolic link to a dir" bash "$sut" --check "$ck"
  rm -f -- "$ck/linked-dir"
  ln -s "$ck" "$t/lnk-root"
  expect_fail "--check fails when the findings dir itself is a symbolic link" bash "$sut" --check "$t/lnk-root"
  expect_ok "--check passes on the real dir after the link cases" bash "$sut" --check "$ck"

  # In-place regeneration drops a stale link and replaces a link that carries an expected
  # name by a regular file; no link is written.
  mkdir -p "$ip"
  cp -p -- "$find/manifest.json" "$find/findings.md" "$ip/"
  mkdir -p "$ip/run"; ln -s "$t/lnk-target.json" "$ip/run/payload.SessionStart.1.4242.json"; ln -s "$t/lnk-target.json" "$ip/stale-link.json"
  expect_ok "in-place run succeeds over a dir that holds links" bash "$sut" "$raw" "$ip"
  n="$(find "$ip" -type l | wc -l | tr -d ' ')"
  expect_eq "in-place run: no symbolic link is left in the dir" "$n" 0
  expect_ok "in-place run: the link with an expected name became the regular file of the --out run" diff -r "$good" "$ip"
  n="$(find "$good" -type l | wc -l | tr -d ' ')"
  expect_eq "the --out generation holds no symbolic link" "$n" 0
  expect_ok "--check passes on the regenerated dir" bash "$sut" --check "$ip"

  # A manifest.json or findings.md that is a link is refused (the new generation would copy
  # its target's content and hide that the source was a link).
  cp -R -- "$find" "$t/lnk-m"; cp -p -- "$find/manifest.json" "$t/lnk-m.json"
  rm -f -- "$t/lnk-m/manifest.json"; ln -s "$t/lnk-m.json" "$t/lnk-m/manifest.json"
  expect_fail "a manifest.json that is a symbolic link is refused" bash "$sut" --out "$t/lnk-m-out" "$raw" "$t/lnk-m"
  cp -R -- "$find" "$t/lnk-f"; cp -p -- "$find/findings.md" "$t/lnk-f.md"
  rm -f -- "$t/lnk-f/findings.md"; ln -s "$t/lnk-f.md" "$t/lnk-f/findings.md"
  expect_fail "a findings.md that is a symbolic link is refused" bash "$sut" --out "$t/lnk-f-out" "$raw" "$t/lnk-f"
}

# selftest_prose <tmp> <good-out> <sut>: --check fails on a findings.md that cites script
# internals outside its command lines, and passes when it names only sanitize.sh,
# leakcheck.sh and files of its own dir.
selftest_prose() {
  local t="$1" good="$2" sut="$3" pr="$1/prose"
  cp -R -- "$good" "$pr"
  printf 'See `hack/canary/sanitize.sh` and `hack/canary/leakcheck.sh`, and `run/command.txt` of this dir.\n' >> "$pr/findings.md"
  expect_ok "--check passes when findings.md names only sanitize.sh, leakcheck.sh and files of its dir" bash "$sut" --check "$pr"
  printf 'The summarizers (`lib.sh`, `canary_firing_payload`) attach a line to the payload with its pid.\n' >> "$pr/findings.md"
  expect_fail "--check fails on findings.md prose that cites lib.sh and a function of it" bash "$sut" --check "$pr"
  cp -- "$good/findings.md" "$pr/findings.md"
  printf 'The logger (`hooks/logger.sh`) writes it, see `internal/install/copilot.go`.\n' >> "$pr/findings.md"
  expect_fail "--check fails on findings.md prose that cites a logger script and a Go file" bash "$sut" --check "$pr"
  cp -- "$good/findings.md" "$pr/findings.md"
  expect_ok "--check passes again with the prose back" bash "$sut" --check "$pr"
}

# selftest_fired <tmp> <sut>: the firedlog kind keeps a third field only when the line has
# exactly three fields and the third is all digits (the pid the logger wrote); any other
# line gives today's output.
selftest_fired() {
  local t="$1" sut="$2" fraw="$1/fraw" ffind="$1/ffind" rc=0 got
  mkdir -p "$fraw/run" "$ffind"
  {
    printf '2026-11-20T10:00:01Z SessionStart 4242\n'
    printf '2026-11-20T10:00:02Z Stop 4243\n'
    printf '2026-11-20T10:00:03Z Stop pid=77\n'
    printf '2026-11-20T10:00:04Z Stop 12 extra\n'
    printf '2026-11-20T10:00:05Z Stop\n'
    printf '1794580017.442 SessionStart pid=59777 ppid=59722 cwd=/x/y\n'
  } > "$fraw/run/fired.log"
  cat > "$ffind/manifest.json" <<'EOF'
{ "harness": "selftest", "version": "0",
  "files": [ { "src": "run/fired.log", "dst": "run/fired.log", "kind": "firedlog", "keep": [ { "item": ".*", "cites": ["O-FL1"] } ] } ] }
EOF
  printf '### O-FL1\n- `run/fired.log`: all lines (`.*`)\n' > "$ffind/findings.md"
  bash "$sut" --out "$t/fout" "$fraw" "$ffind" > /dev/null 2>&1 || rc=$?
  expect_eq "firedlog: the run succeeds" "$rc" 0
  got="$(sed -n 1,2p "$t/fout/run/fired.log" 2>/dev/null)"
  expect_eq "firedlog: a three-field line with a numeric third field keeps the pid" "$got" "$(printf '2026-11-20T10:00:01Z SessionStart 4242\n2026-11-20T10:00:02Z Stop 4243')"
  got="$(sed -n 3,6p "$t/fout/run/fired.log" 2>/dev/null | awk '{ print NF }' | paste -sd, -)"
  expect_eq "firedlog: a non-numeric third field, four fields, two fields and the old layout give two fields" "$got" "2,2,2,2"
}

# selftest_map <tmp> <sut>: extra prefixes come from --map or CANARY_SANITIZE_MAP only,
# replace a private root at component boundaries (also next to each other), and are
# never echoed; a private root left unmapped is caught by leakcheck's abs-path class.
selftest_map() {
  local t="$1" sut="$2" priv mraw="$1/mraw" mfind="$1/mfind" want rc
  priv="/s""rv/priv-builds"
  mkdir -p "$mraw/run" "$mfind"
  printf 'env TMPDIR=%s/work build\nPATH=%s/bin:%s/bin2:/usr/bin tool\nunrelated %s-other /x%s/y\n' "$priv" "$priv" "$priv" "$priv" "$priv" > "$mraw/run/command.txt"
  # A prefix after a character that starts a path (an attached option, a default in ${X:-},
  # a dash, a redirect), and one that does not (under a placeholder, after a letter).
  printf 'cc -I%s/include main.c\nsh ${X:-%s/dflt} -%s/x 2>%s/log\nunder <scratch>%s/x and glued x%s/y\n' "$priv" "$priv" "$priv" "$priv" "$priv" "$priv" >> "$mraw/run/command.txt"
  cat > "$mfind/manifest.json" <<'EOF'
{ "harness": "selftest", "version": "0",
  "files": [ { "src": "run/command.txt", "dst": "run/command.txt", "kind": "text",
               "keep": [ { "item": "^env |^PATH=|^cc |^sh |^under ", "cites": ["commands"] } ] } ] }
EOF
  printf '## Commands\n```\nenv TMPDIR=<PROJECT>/work build\nPATH=<PROJECT>/bin:<PROJECT>/bin2:/usr/bin tool\ncc -I<PROJECT>/include main.c\nsh ${X:-<PROJECT>/dflt} -<PROJECT>/x 2><PROJECT>/log\nunder <scratch>%s/x and glued x%s/y\n```\n' "$priv" "$priv" > "$mfind/findings.md"
  want="$(printf 'env TMPDIR=<PROJECT>/work build\nPATH=<PROJECT>/bin:<PROJECT>/bin2:/usr/bin tool\ncc -I<PROJECT>/include main.c\nsh ${X:-<PROJECT>/dflt} -<PROJECT>/x 2><PROJECT>/log\nunder <scratch>%s/x and glued x%s/y' "$priv" "$priv")"

  bash "$sut" --out "$t/m-none" "$mraw" "$mfind" > /dev/null 2>&1 || true
  expect_fail "without a map the private root survives and leakcheck's abs-path class catches it" bash "$SELF_DIR/leakcheck.sh" --summary "$t/m-none"
  rc=0; bash "$sut" --out "$t/m-opt" --map "$priv=<PROJECT>" "$mraw" "$mfind" > "$t/m-opt.log" 2>&1 || rc=$?
  expect_eq "--map: the run succeeds" "$rc" 0
  expect_eq "--map: the private root becomes the placeholder, also in a chain" "$(cat "$t/m-opt/run/command.txt" 2>/dev/null)" "$want"
  expect_ok "--map: the sanitized dir passes leakcheck" bash "$SELF_DIR/leakcheck.sh" --summary "$t/m-opt"
  expect_eq "--map: the sanitizer never prints the prefix" "$(grep -cF -- "$priv" "$t/m-opt.log" || true)" 0
  rc=0; CANARY_SANITIZE_MAP="$priv=<PROJECT>" bash "$sut" --out "$t/m-env" "$mraw" "$mfind" > /dev/null 2>&1 || rc=$?
  expect_eq "CANARY_SANITIZE_MAP: the same result" "$([ "$rc" -eq 0 ] && cat "$t/m-env/run/command.txt" 2>/dev/null)" "$want"
  # A byte above 0x7F counts like a letter, as in leakcheck's abs-path class: a name that
  # continues the prefix with one is a different path (so it is left, and leakcheck then
  # catches it), and the prefix glued after one is not a path start.
  mkdir -p "$t/mraw2/run" "$t/mfind2"
  printf 'under \303\251%s/z and %s\303\251/y and %s/ok\n' "$priv" "$priv" "$priv" > "$t/mraw2/run/command.txt"
  cat > "$t/mfind2/manifest.json" <<'EOF'
{ "harness": "selftest", "version": "0",
  "files": [ { "src": "run/command.txt", "dst": "run/command.txt", "kind": "text",
               "keep": [ { "item": "^under ", "cites": ["commands"] } ] } ] }
EOF
  : > "$t/mfind2/findings.md"
  rc=0; bash "$sut" --out "$t/m-hi" --map "$priv=<PROJECT>" "$t/mraw2" "$t/mfind2" > /dev/null 2>&1 || rc=$?
  expect_eq "--map: a byte above 0x7F before or after the prefix makes it another path (left alone)" "$([ "$rc" -eq 0 ] && cat "$t/m-hi/run/command.txt" 2>/dev/null)" "$(printf 'under \303\251%s/z and %s\303\251/y and <PROJECT>/ok' "$priv" "$priv")"
  expect_fail "--map refuses a relative prefix" bash "$sut" --out "$t/m-bad1" --map "relative/dir=<HOME>" "$mraw" "$mfind"
  expect_fail "--map refuses a placeholder this script does not emit" bash "$sut" --out "$t/m-bad2" --map "/x=<BOGUS>" "$mraw" "$mfind"
  expect_fail "--map refuses a .. component" bash "$sut" --out "$t/m-bad3" --map "/a/../b=<HOME>" "$mraw" "$mfind"
  expect_fail "--map without a value is a usage error" bash "$sut" --map
}

expect_eq() { # expect_eq <message> <actual> <expected>
  if [ "$2" = "$3" ]; then printf 'PASS  %s\n' "$1"; else printf 'FAIL  %s (got: %s)\n' "$1" "$2"; fails=1; fi
}
expect_ok() { # expect_ok <message> <command...>
  local msg="$1"; shift
  if "$@" > /dev/null 2>&1; then printf 'PASS  %s\n' "$msg"; else printf 'FAIL  %s\n' "$msg"; fails=1; fi
}
expect_fail() { # expect_fail <message> <command...>: the command must exit non-zero
  local msg="$1"; shift
  if "$@" > /dev/null 2>&1; then printf 'FAIL  %s\n' "$msg"; fails=1; else printf 'PASS  %s\n' "$msg"; fi
}

# ---------------------------------------------------------------------------

usage() { sed -n '2,/^$/p' "$SELF" | sed 's/^# \{0,1\}//' >&2; exit 2; }

main() {
  local out="" raw find
  case "${1:-}" in
    --selftest) selftest; return ;;
    --check) [ $# -eq 2 ] || usage; check_findings "$2"; return ;;
    -h|--help) usage ;;
  esac
  while [ $# -gt 0 ]; do
    case "$1" in
      --out) [ $# -ge 2 ] || usage; out="$2"; shift 2 ;;
      --map) [ $# -ge 2 ] || usage; add_map "$2"; shift 2 ;;
      --) shift; break ;;
      -*) printf '%s: unknown option %s\n' "$PROG" "$1" >&2; usage ;;
      *) break ;;
    esac
  done
  [ $# -eq 2 ] || usage
  load_env_maps
  raw="$(CDPATH='' cd -- "$1" 2>/dev/null && pwd -P)" || die "no such raw dir: $1"
  find="$(CDPATH='' cd -- "$2" 2>/dev/null && pwd -P)" || die "no such findings dir: $2"
  case "$raw/" in "$find"/*) die "RAW_DIR is inside FINDINGS_DIR" ;; esac
  case "$find/" in "$raw"/*) die "FINDINGS_DIR is inside RAW_DIR" ;; esac
  if [ -z "$out" ]; then out="$find"; else
    [ ! -e "$out" ] || die "$out already exists"
    mkdir -p -- "$(dirname -- "$out")"
    out="$(CDPATH='' cd -- "$(dirname -- "$out")" && pwd -P)/$(basename -- "$out")"
  fi
  run_manifest "$raw" "$find" "$out"
}

main "$@"
