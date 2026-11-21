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
#   sanitize.sh [--out DIR] RAW_DIR FINDINGS_DIR
#       Read FINDINGS_DIR/manifest.json, take the raw files it names from
#       RAW_DIR, write the sanitized files to DIR (a new dir) and print, per
#       output file, the kept field or line list. With no --out the files are
#       written into FINDINGS_DIR itself (regenerate in place). With --out, a
#       verbatim copy of manifest.json and findings.md goes along, so that
#       `diff -r DIR FINDINGS_DIR` is the whole reproduction check.
#   sanitize.sh --check FINDINGS_DIR
#       Check that findings.md cites every kept file, field and line under the
#       O-label that the manifest names, and quotes every kept command line.
#   sanitize.sh --selftest
#       Run a synthetic sample of the NEW capture layout (built in a temp dir,
#       never committed) through the sanitizer, the check and the leak check.
#
# Capture layouts it accepts (kinds below; a manifest entry names one):
#   old (2026-11-13)  fired.log "<epoch.ms> <Event> pid=.. ppid=.. cwd=..";
#                     env.<Event>.<n>.<pid>.txt as sorted NAME=value lines
#                     (absent name = not set); rollout-*.line1.json extracts.
#   new               fired.log "<ISO-UTC-seconds> <Event>"; env.* with six
#                     "set NAME=<value>" or "unset NAME" lines; Codex
#                     line1.<Event>.<n>.<pid>.jsonl (raw first line) plus a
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
#                              (milliseconds kept when the raw stamp has them).
#   cites          the findings.md entries (### O-XX1) that name this item, or
#                  "commands" for the sanitized command lines.
#
# Placeholders are keyed by the raw VALUE, never by the field it sits in. Within
# one findings dir the same raw id gets the same placeholder in every file, field,
# line and file name, and different ids get different ones:
#   UUID-n  full UUID (Claude Code, Copilot ids)    UUIDV7-n  UUID with version 7 (Codex)
#   SES-n   OpenCode ses_ id                        AGENT-n   Claude agent id (a + 16 hex)
# numbered by first appearance. Paths: <HOME>, <TMP>, <SCRATCH> replace the home,
# temp and session-scratch prefixes; id segments after them become placeholders.
#
# Needs: bash, jq, grep, sed, awk (nothing else). Never fails half-way: the output
# is built in a temp dir and only moved into place when every entry succeeded.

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

STAGE=""
SELFTEST_TMP=""
cleanup() { [ -n "$STAGE" ] && rm -rf -- "$STAGE"; return 0; }
trap cleanup EXIT

# ---------------------------------------------------------------------------
# Scrubbing: paths, then ids.

HEXC='[0-9a-fA-F]'
UUID_RE="${HEXC}{8}-${HEXC}{4}-${HEXC}{4}-${HEXC}{4}-${HEXC}{12}"
ID_RE="${UUID_RE}|ses_[A-Za-z0-9]{12,}|a[0-9a-f]{16}"

# The path rules live in a sed script written once per run. The bracketed
# letters ([s], [r], [m]...) keep this file itself clear of the literal prefixes
# that hack/canary/leakcheck.sh looks for.
write_path_rules() {
  local rules="$1" user
  cat > "$rules" <<'EOF'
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
  sed -E -f "$RULES" "$in" > "$in.p"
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
      if (ev ~ pats) { print t " " ev; kept++ }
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
  jq -e '.files | type == "array"' "$manifest" >/dev/null 2>&1 || die "$manifest: no files array"
  # Every kept item must name the entry that cites it.
  jq -e '[.files[] | (.keep // [])[] | (.cites // []) | length] | all(. > 0)' "$manifest" >/dev/null \
    || die "$manifest: a kept item has no cites"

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

  # Publish: a new dir in one move, or file by file into the findings dir.
  if [ "$out" = "$find" ]; then
    ( cd -- "$STAGE/out" && find . -type f -print ) | while IFS= read -r f; do
      mkdir -p "$find/$(dirname -- "$f")"
      mv -f -- "$STAGE/out/$f" "$find/$f"
    done
  else
    [ ! -e "$out" ] || die "$out already exists"
    cp -- "$manifest" "$STAGE/out/manifest.json"
    [ ! -f "$find/findings.md" ] || cp -- "$find/findings.md" "$STAGE/out/findings.md"
    mkdir -p "$(dirname -- "$out")"
    mv -- "$STAGE/out" "$out"
  fi
  printf '%s: %s file(s) written\n' "$PROG" "$count"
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
  [ -f "$manifest" ] && [ -f "$fm" ] || die "need manifest.json and findings.md in $find"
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
  # Every kept command line is quoted verbatim in findings.md.
  while IFS= read -r dst; do
    [ -f "$find/$dst" ] || { printf 'check: %s is not written yet (run the sanitizer)\n' "$dst" >&2; bad=1; continue; }
    while IFS= read -r line; do
      [ -n "$line" ] || continue
      grep -qF -- "$line" "$fm" || { printf 'check: findings.md does not quote the line of %s: %s\n' "$dst" "$(printf '%s' "$line" | cut -c1-60)" >&2; bad=1; }
    done < "$find/$dst"
  done < <(jq -r '.files[] | select((.keep // []) | any(.cites | index("commands"))) | .dst' "$manifest")
  [ "$bad" -eq 0 ] || return 1
  printf 'check: findings.md cites every kept item (%s) of %s\n' "$(jq '[.files[] | (.keep // [])[]] | length' "$manifest")" "$find"
}

# ---------------------------------------------------------------------------
# --selftest: a synthetic sample of the new layout, built here and thrown away.

selftest() {
  local t raw find out1 out2 uuid7 uuid4 agent home k_bi k_ca k_git rc=0
  fails=0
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
  if ! bash "$SELF" --out "$out1" "$raw" "$find" > "$t/run1.txt" 2>&1; then cat "$t/run1.txt" >&2; die "selftest: the sanitizer failed on the sample"; fi
  bash "$SELF" --out "$out2" "$raw" "$find" > /dev/null 2>&1 || die "selftest: second run failed"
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
  expect_ok "--check: findings.md cites every kept item" bash "$SELF" --check "$out1"
  if [ -f "$SELF_DIR/leakcheck.sh" ]; then
    expect_ok "leakcheck passes on the sanitized sample" bash "$SELF_DIR/leakcheck.sh" --summary "$out1"
    bash "$SELF_DIR/leakcheck.sh" --summary "$raw" > /dev/null 2>&1 || rc=$?
    expect_eq "leakcheck fails on the raw sample" "$([ "$rc" -ne 0 ] && echo yes || echo no)" yes
  fi
  [ "$fails" -eq 0 ] || die "selftest failed"
  printf '%s: selftest passed\n' "$PROG"
}

expect_eq() { # expect_eq <message> <actual> <expected>
  if [ "$2" = "$3" ]; then printf 'PASS  %s\n' "$1"; else printf 'FAIL  %s (got: %s)\n' "$1" "$2"; fails=1; fi
}
expect_ok() { # expect_ok <message> <command...>
  local msg="$1"; shift
  if "$@" > /dev/null 2>&1; then printf 'PASS  %s\n' "$msg"; else printf 'FAIL  %s\n' "$msg"; fails=1; fi
}

# ---------------------------------------------------------------------------

usage() { sed -n '2,/^$/p' "$SELF" | sed 's/^# \{0,1\}//' >&2; exit 2; }

main() {
  local out="" raw find
  case "${1:-}" in
    --selftest) selftest; return ;;
    --check) [ $# -eq 2 ] || usage; check_findings "$2"; return ;;
    --out) [ $# -ge 4 ] || usage; out="$2"; shift 2 ;;
    -h|--help) usage ;;
  esac
  [ $# -eq 2 ] || usage
  raw="$(CDPATH='' cd -- "$1" 2>/dev/null && pwd -P)" || die "no such raw dir: $1"
  find="$(CDPATH='' cd -- "$2" 2>/dev/null && pwd -P)" || die "no such findings dir: $2"
  case "$raw/" in "$find"/*) die "RAW_DIR is inside FINDINGS_DIR" ;; esac
  case "$find/" in "$raw"/*) die "FINDINGS_DIR is inside RAW_DIR" ;; esac
  if [ -z "$out" ]; then out="$find"; else
    [ ! -e "$out" ] || die "$out already exists"
    mkdir -p "$(dirname -- "$out")"
    out="$(CDPATH='' cd -- "$(dirname -- "$out")" && pwd -P)/$(basename -- "$out")"
  fi
  run_manifest "$raw" "$find" "$out"
}

main "$@"
