#!/usr/bin/env bash
# leakcheck.sh: fail when a file under hack/canary (name or content) carries
# something that must not reach the public repo: home and temp paths, unknown
# absolute paths, session, thread and agent ids, emails, credentials, model and
# agent names, Codex line-1 account fields. It is the safety net behind
# hack/canary/sanitize.sh.
#
# Usage:
#   leakcheck.sh [--summary] [--allow FILE] PATH...
#       Strict: every class on every file or dir named (dirs are walked; file
#       NAMES are scanned relative to the argument).
#   leakcheck.sh [--summary] [--allow FILE]
#       The new or changed files under hack/canary in the working tree against
#       HEAD (git status --porcelain), this script excluded. Evidence files (any
#       path with a findings/ part) get every class; other files (scripts and
#       prose, which name paths, a default model or an auth file on purpose) skip
#       the path classes, credential-assign, model-name and agent-name.
#   leakcheck.sh --placeholders
#       Print the named placeholders the abs-path class accepts, one per line.
#   leakcheck.sh --selftest
#       Build one positive per class and per form, plus a clean sample, in a temp
#       dir (never committed), run the check on it and report each case.
#       CANARY_SELFTEST_SUT=<path to another copy of this script> runs the same
#       cases against that copy (to show that a case fails on an older version).
#
# Output: one "FILE:LINE: class" line per hit (FILE:name: for a file name), never
# the matched text, then per-class counts; --summary prints only the counts.
# Exit 0 clean, 1 hits, 2 usage or setup error.
#
# Classes (a hit is the class matching the file name or a line):
#   symlink                            any symbolic link, in every mode: a link is a hit by itself
#                                      and is never followed (git would commit the link text, and
#                                      its target is not what a reader of the repo sees). A file
#                                      argument or a directory argument that is a link hits too.
#   home-path temp-path tilde-path     /Users/ /home/; the temp roots; ~/ $HOME/
#   notes-path username                the maintainer's private notes dir; the
#                                      running user's name ($CANARY_LEAK_USERS adds more)
#   uuid uuid7 partial-id              full UUIDs; Codex version-7 thread ids; 8 hex then "-"
#                                      (a calendar date such as 20261113- is exempt)
#   opencode-ses agent-id object-id    ses_ ids; Claude agent ids (a + 16 hex); msg_, call_...
#   long-hex email token               32+ hex; emails (reserved example domains pass);
#                                      sk- ghp_ gho_ github_pat_ JWT shapes
#   credential-assign                  NAME=value where NAME says token, key, secret...
#   line1-key                          the Codex line-1 keys that hold instructions and accounts,
#                                      with a value other than "<redacted>"
#   model-name                         a model alias or id (haiku, sonnet, opus, claude-*, gpt-N,
#                                      big-pickle) anywhere, and the value of --model V,
#                                      --model=V, -m V, --fallback-model V, -c/--config model=V,
#                                      NAME_MODEL=V and the JSON keys model, modelID, providerID,
#                                      model_provider
#   agent-name                         the value of --agent V, --agent=V, prose "subagent_type V"
#                                      and the JSON keys agent_type, subagent_type, agent_name,
#                                      agentName, agent_nickname, agent_role, agent
#   abs-path                           evidence files only. Split every token (a run of path
#                                      characters: letters, digits, _ . / - + @ % ~ $ < > : and any
#                                      byte above 0x7F, which counts like a letter) on ":" into
#                                      elements. Within an element a "/" starts a path when the
#                                      character before it is outside [A-Za-z0-9_.] (so
#                                      --opt=/srv/x, a,/srv/x, 2>/srv/x, x@/srv/x, ${X:-/srv/x}
#                                      all start one) and is not the ">" that closes a named
#                                      placeholder (<NAME>/dir is not a start; an unknown NAME
#                                      is a hit); an element that starts -+[A-Za-z]*/ is an
#                                      attached option (-I/srv/x) and its "/" starts one. A path
#                                      is a hit unless it starts, at a path component boundary,
#                                      with one of the public system roots below; any ".."
#                                      component in any element is a hit. So an unknown root
#                                      (a private build dir), a ":"-list hiding one, /usrdata/x
#                                      (not under /usr), /usr/../srv/x and TMPDIR=/srv/x all hit.
#
# How the model-name and agent-name values are read: the value an option names is a shell
# word: it ends at unquoted whitespace or at an unquoted ( ) ` ; | & < >, quotes are
# removed, and a quoted or backslash-escaped space stays inside it; trailing ".", "," and
# ":" are then dropped. A bare alias (haiku) is the whole token of name characters around
# it. A value that is empty, a $VAR or a whole <placeholder> is not a name. A JSON value
# is the whole JSON string. Every candidate is judged on its own (a class that exempts or
# allows something does not lose the next candidate to a boundary the last one consumed:
# in "haiku opus" both are candidates; run-20261113-3cdb9893-1ff6 passes the date and
# still hits the partial id after it).
#
# Allow file (hack/canary/leakcheck.allow): "<literal><TAB><entry>" lines. The entry
# names the findings.md entry (an O-label) or "commands" (the sanitized command lines)
# that cites the literal, and must exist in a committed identity findings.md. The
# contract is exact match, and only for the model-name and agent-name classes: a hit
# is let through only when its whole value (the whole unquoted word, JSON string or
# token, never a substring of a longer name or of the line) equals the literal.
# haiku@corp.example still hits the email class, general-purpose-private and
# "general-purpose private-review" still hit agent-name, because none equals an allowed
# literal. abs-path has no allow: a path is scrubbed, never allowed.

set -euo pipefail
unset CDPATH
unset -f grep sed awk jq cat sort head cut paste mktemp git tr find 2>/dev/null || true
# Bytes, not characters: a byte above 0x7F is an ordinary byte to every class below, so
# an invalid UTF-8 sequence beside an id can neither hide it nor stop a scan.
export LC_ALL=C

PROG="leakcheck.sh"
SELF="$(CDPATH='' cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd -P)/$(basename -- "${BASH_SOURCE[0]}")"
CANARY="$(dirname -- "$SELF")"

die() { printf '%s: %s\n' "$PROG" "$*" >&2; exit 2; }
for _t in grep sed awk mktemp sort tr find; do command -v "$_t" >/dev/null 2>&1 || die "missing dependency: $_t"; done

WORK=""
cleanup() { [ -n "$WORK" ] && rm -rf -- "$WORK"; return 0; }
trap cleanup EXIT

# class@@scope@@ERE (grep -E). Scope "evidence" classes are skipped for non-evidence files
# in the default scan. model-name, agent-name, partial-id and email are not here: they have
# an exemption or an allow and are judged candidate by candidate in WORDS_AWK below.
CLASSES_STATIC='
home-path@@evidence@@/Users/|/home/
temp-path@@evidence@@/private/var/folders|/var/folders|/tmp/|/private/tmp
tilde-path@@evidence@@(^|[^A-Za-z0-9_.<])~/|[$][{]?HOME[}]?/
notes-path@@all@@\.director/notes
uuid@@all@@[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}
uuid7@@all@@[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-7[0-9a-fA-F]{3}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}
opencode-ses@@all@@(^|[^A-Za-z0-9])ses_[A-Za-z0-9]{10,}
agent-id@@all@@(^|[^A-Za-z0-9])a[0-9a-f]{16}([^A-Za-z0-9]|$)
object-id@@all@@(^|[^A-Za-z0-9])(msg|sh|call|toolu|prt|evt)_[A-Za-z0-9]{10,}
long-hex@@all@@(^|[^0-9A-Za-z])[0-9a-f]{32,}([^0-9A-Za-z]|$)
token@@all@@(^|[^A-Za-z0-9])(sk-[A-Za-z0-9_-]{16,}|ghp_[A-Za-z0-9]{20,}|gho_[A-Za-z0-9]{20,}|github_pat_[A-Za-z0-9_]{20,}|eyJ[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{5,})
credential-assign@@evidence@@[A-Za-z0-9_]*(TOKEN|SECRET|PASSWORD|PASSWD|API_?KEY|ACCESS_?KEY|AUTH)[A-Za-z0-9_]*=[^<[:space:]]
line1-key@@all@@"(base_instructions|instructions|creator_account_id|creator_user_id|git)"[[:space:]]*:[[:space:]]*([^"[:space:]]|"[^<])
'
CLASSES="$CLASSES_STATIC"

# The abs-path class. Public system roots an absolute path may start with (at a path
# component boundary; each is the same on every machine, so naming it reveals nothing):
#   /opt/homebrew  the Homebrew prefix on Apple silicon
#   /usr           the system tree (/usr/bin, /usr/sbin, /usr/lib ...)
#   /bin /sbin     system binaries
#   /System        the macOS system volume
#   /dev/null      the null device (a redirect such as 2>/dev/null)
PUBLIC_ROOTS="/opt/homebrew /usr /bin /sbin /System /dev/null"
# Named placeholders. The sanitizer (sanitize.sh) emits <HOME> <TMP> <SCRATCH> <PROJECT>;
# the capture-time ones come from command lines the capture scripts and the 2026-11-13
# run scripts wrote: <scratch> (codex/identity, copilot/capture.sh), <private> and <ws>
# (codex/identity/m-service.sh), <sandbox> (the claude-code and codex probes), <iso>
# (the OpenCode isolated recipe).
PLACEHOLDERS="<HOME> <TMP> <SCRATCH> <PROJECT> <scratch> <private> <ws> <sandbox> <iso>"

# One awk program, run per file (the bytes above 0x7F already turned into a letter by
# tr): prints the number of every line with an abs-path hit. A line is cut into tokens
# (runs of path characters; "scheme://" and a JSON or C escape such as \n are dropped
# first so neither hides a path glued to it), a token into ":" elements, and every "/" of
# an element that starts a path is checked (see the header for the rule).
read -r -d '' ABS_AWK <<'EOF' || true
BEGIN {
  nr = split(roots, ra, " "); for (i = 1; i <= nr; i++) root[i] = ra[i]
  np = split(phs, pa, " "); for (i = 1; i <= np; i++) ph[pa[i]] = 1
}
# ph_before(e, i): when e[i-1] is the ">" that closes a named placeholder <NAME> (a
# non-empty run of characters other than < > /), NAME; otherwise "".
function ph_before(e, i,   k, c) {
  if (i < 3 || substr(e, i - 1, 1) != ">") return ""
  for (k = i - 2; k >= 1; k--) {
    c = substr(e, k, 1)
    if (c == "<") return (k < i - 2) ? substr(e, k + 1, i - 2 - k) : ""
    if (c == ">" || c == "/") return ""
  }
  return ""
}
function is_public(p,   i) {
  for (i = 1; i <= nr; i++) if (p == root[i] || index(p, root[i] "/") == 1) return 1
  return 0
}
function pathbad(e,   n, i, pc, name, opt, start) {
  if (e ~ "^/+$") return 0
  if (e ~ "(^|/)[.][.](/|$)") return 1
  opt = 0; if (match(e, "^-+[A-Za-z]*/")) opt = RLENGTH
  n = length(e)
  for (i = 1; i <= n; i++) {
    if (substr(e, i, 1) != "/") continue
    pc = (i > 1) ? substr(e, i - 1, 1) : ""
    start = 0
    if (i == 1 || i == opt) start = 1
    else if (pc == ">") {
      name = ph_before(e, i)
      if (name != "") { if (("<" name ">") in ph) continue; return 1 }
      start = 1
    }
    else if (pc !~ "[A-Za-z0-9_.]") start = 1
    if (start && !is_public(substr(e, i))) return 1
  }
  return 0
}
{
  line = $0
  gsub("[A-Za-z][A-Za-z0-9+.-]*://", " ", line)
  gsub("\\\\[nrtbfv]", "  ", line)
  gsub("[^-A-Za-z0-9_./<>:+@%~$]", " ", line)
  nt = split(line, tok, " ")
  for (t = 1; t <= nt; t++) {
    ne = split(tok[t], el, ":")
    for (k = 1; k <= ne; k++) if (el[k] != "" && pathbad(el[k])) { print NR; next }
  }
}
EOF

# The model-name, agent-name, partial-id and email classes, one awk program run per file with
#   -v mode=all|evidence   (evidence also runs model-name and agent-name)
#   -v allowfile=FILE      the allowed literals, one per line
# It prints "H<TAB>class<TAB>line" for a hit and "A<TAB>class<TAB>line" for a candidate
# the allow file let through. Every candidate is found on its own: the search restarts one
# character after the start of the last match, and the characters around a candidate are
# read from the line itself, so no boundary is consumed by a neighbour.
read -r -d '' WORDS_AWK <<'EOF' || true
BEGIN {
  H = "[0-9a-fA-F]"; hex4 = H H H H; hex8 = hex4 hex4; hex12 = hex8 hex4
  uuidre = hex8 "-" hex4 "-" hex4 "-" hex4 "-" hex12
  L = "[0-9a-f]"; hex8dash = L L L L L L L L "-"
  datere = "^20[0-9][0-9](0[1-9]|1[0-2])(0[1-9]|[12][0-9]|3[01])$"
  ALNUM = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789"
  TCH = ALNUM "_./:@+-"
  LOCALCH = ALNUM "._%+-"
  domre = "[A-Za-z0-9-]+(\\.[A-Za-z0-9-]+)*\\.[A-Za-z][A-Za-z]+"
  if (allowfile != "") {
    while ((getline lit < allowfile) > 0) if (lit != "") allow[lit] = 1
    close(allowfile)
  }
}
function chr(s, i) { return (i >= 1 && i <= length(s)) ? substr(s, i, 1) : "" }
function isal(c) { return c != "" && index(ALNUM, c) > 0 }
function ist(c) { return c != "" && index(TCH, c) > 0 }
function isblank_(c) { return c == " " || c == "\t" || c == "\r" }
# find(s, core): every start of the regex core in s, found independently; CP[i] is the
# start, CL[i] the length, the return value the count.
function find(s, core,   n, off, rest) {
  n = 0; off = 0; rest = s
  while (match(rest, core)) {
    n++; CP[n] = off + RSTART; CL[n] = RLENGTH
    off += RSTART; rest = substr(rest, RSTART + 1)
  }
  return n
}
function trimtail(w) { sub(/[.,:]+$/, "", w); return w }
# around(s, p, l): the whole run of name characters that holds s[p .. p+l-1].
function around(s, p, l,   a, b, n) {
  n = length(s); a = p; b = p + l - 1
  while (a > 1 && ist(substr(s, a - 1, 1))) a--
  while (b < n && ist(substr(s, b + 1, 1))) b++
  return substr(s, a, b - a + 1)
}
# A value is a name unless it is empty, a $VAR or a whole <placeholder>.
function isname(v) {
  if (v == "") return 0
  if (v ~ /^[$][A-Za-z_][A-Za-z0-9_]*$/ || v ~ /^[$][{][A-Za-z_][A-Za-z0-9_]*[}]$/) return 0
  if (v ~ /^<[^<>]+>$/) return 0
  return 1
}
# shellword(s, p): the shell word that starts at p, unquoted: it ends at unquoted
# whitespace or an unquoted ( ) ` ; | & < >; single and double quotes and backslash
# escapes keep their text (a space too) inside it. SW_UNTERM is set when a quote never closes.
function shellword(s, p,   n, c, d, w, q) {
  n = length(s); w = ""; q = ""; SW_UNTERM = 0
  while (p <= n) {
    c = substr(s, p, 1)
    if (q == "'") { if (c == "'") q = ""; else w = w c; p++; continue }
    if (q == "\"") {
      if (c == "\"") { q = ""; p++; continue }
      if (c == "\\" && p < n) {
        d = substr(s, p + 1, 1)
        if (d == "\"" || d == "\\" || d == "$" || d == "`") { w = w d; p += 2; continue }
      }
      w = w c; p++; continue
    }
    if (isblank_(c) || index("()`;|&<>", c) > 0) break
    if (c == "\\") { if (p < n) { w = w substr(s, p + 1, 1); p += 2 } else p++; continue }
    if (c == "'" || c == "\"") { q = c; p++; continue }
    w = w c; p++
  }
  if (q != "") SW_UNTERM = 1
  return w
}
# jsonstr(s, p): the JSON string whose first character is at p, unescaped for \" \\ \/.
function jsonstr(s, p,   n, c, d, w) {
  n = length(s); w = ""
  while (p <= n) {
    c = substr(s, p, 1)
    if (c == "\"") return w
    if (c == "\\" && p < n) {
      d = substr(s, p + 1, 1)
      if (d == "\"" || d == "\\" || d == "/") w = w d; else w = w c d
      p += 2; continue
    }
    w = w c; p++
  }
  return w
}
function emit(cls, v) {
  if (v in allow) print "A\t" cls "\t" NR; else print "H\t" cls "\t" NR
}
# optword(q): the word of an option whose name ends just before position q of LINE: after
# "=" or after blanks. Sets OPTW and returns 1, or returns 0 when neither follows.
function optword(q,   c) {
  c = chr(line, q)
  if (c == "=") { OPTW = trimtail(shellword(line, q + 1)); return 1 }
  if (isblank_(c)) {
    while (isblank_(chr(line, q))) q++
    OPTW = trimtail(shellword(line, q)); return 1
  }
  return 0
}
function unquote(v) {
  if (length(v) >= 2 && ((substr(v, 1, 1) == "\"" && substr(v, length(v), 1) == "\"") || (substr(v, 1, 1) == "'" && substr(v, length(v), 1) == "'")))
    return substr(v, 2, length(v) - 2)
  return v
}
# emails(): one candidate per "@": the whole run of local-part characters before it and the
# longest domain after it, so "a@example.com@corp.io" has two (the reserved domain of the
# first does not hide example.com@corp.io).
function emails(   rest, off, p, at, i, m) {
  off = 0; rest = line
  while ((p = index(rest, "@")) > 0) {
    at = off + p
    i = at - 1
    while (i >= 1 && index(LOCALCH, substr(line, i, 1)) > 0) i--
    if (i < at - 1 && match(substr(line, at + 1), "^" domre)) {
      m = tolower(substr(line, i + 1, at - i - 1) "@" substr(line, at + 1, RLENGTH))
      if (m !~ /@example\.(com|org|net)$/ && m !~ /\.(invalid|test|example|localhost)$/) print "H\temail\t" NR
    }
    off = at; rest = substr(rest, p + 1)
  }
}
function models(   n, i, p, l, pc, w, v) {
  n = find(lo, "haiku|sonnet|opus")
  for (i = 1; i <= n; i++) {
    p = CP[i]; l = CL[i]
    if (isal(chr(line, p - 1)) || isal(chr(line, p + l))) continue
    emit("model-name", trimtail(around(line, p, l)))
  }
  n = find(lo, "claude-(haiku|sonnet|opus|fable|mythos|[0-9]+[.-][0-9])")
  for (i = 1; i <= n; i++) emit("model-name", trimtail(around(line, CP[i], CL[i])))
  n = find(lo, "big-pickle")
  for (i = 1; i <= n; i++) emit("model-name", trimtail(around(line, CP[i], CL[i])))
  n = find(lo, "gpt[- ][0-9]")
  for (i = 1; i <= n; i++) {
    if (isal(chr(line, CP[i] - 1))) continue
    emit("model-name", trimtail(around(line, CP[i], CL[i])))
  }
  n = find(lo, "\"(model|modelid|providerid|model_provider)\"[ \t]*:[ \t]*\"")
  for (i = 1; i <= n; i++) {
    v = jsonstr(line, CP[i] + CL[i])
    if (isname(v)) emit("model-name", v)
  }
  n = find(lo, "--(fallback-)?model")
  for (i = 1; i <= n; i++) {
    if (chr(lo, CP[i] - 1) ~ "[A-Za-z0-9_-]") continue
    if (optword(CP[i] + CL[i]) && isname(OPTW)) emit("model-name", OPTW)
  }
  n = find(lo, "-m")
  for (i = 1; i <= n; i++) {
    pc = chr(lo, CP[i] - 1)
    if (pc != "" && !isblank_(pc)) continue
    if (optword(CP[i] + CL[i]) && isname(OPTW)) emit("model-name", OPTW)
  }
  n = find(lo, "-c|--config")
  for (i = 1; i <= n; i++) {
    pc = chr(lo, CP[i] - 1)
    if (pc != "" && !isblank_(pc)) continue
    if (!optword(CP[i] + CL[i])) continue
    w = OPTW
    if (tolower(w) ~ /^model(_provider)?[ \t]*=/) {
      v = substr(w, index(w, "=") + 1); sub(/^[ \t]+/, "", v); v = unquote(v)
      if (isname(v)) emit("model-name", v)
    }
  }
  n = find(lo, "model=")
  for (i = 1; i <= n; i++) {
    w = trimtail(shellword(line, CP[i] + CL[i]))
    if (SW_UNTERM) continue
    if (isname(w)) emit("model-name", w)
  }
}
function agents(   n, i, q, b, w, v) {
  n = find(line, "\"(agent_type|subagent_type|agent_name|agentName|agent_nickname|agent_role|agent)\"[ \t]*:[ \t]*\"")
  for (i = 1; i <= n; i++) {
    v = jsonstr(line, CP[i] + CL[i])
    if (isname(v)) emit("agent-name", v)
  }
  n = find(line, "--agent")
  for (i = 1; i <= n; i++) {
    if (chr(line, CP[i] - 1) ~ "[A-Za-z0-9_-]") continue
    if (optword(CP[i] + CL[i]) && isname(OPTW)) emit("agent-name", OPTW)
  }
  n = find(line, "subagent_type")
  for (i = 1; i <= n; i++) {
    q = CP[i] + CL[i]; b = q
    while (isblank_(chr(line, q))) q++
    if (chr(line, q) == ":" || chr(line, q) == "=") { q++; while (isblank_(chr(line, q))) q++ }
    else if (q == b) continue
    w = trimtail(shellword(line, q))
    if (isname(w)) emit("agent-name", w)
  }
}
{
  line = $0
  s = line; gsub(uuidre, "UUID_STRIPPED", s)
  n = find(s, hex8dash)
  for (i = 1; i <= n; i++) {
    if (isal(chr(s, CP[i] - 1))) continue
    if (substr(s, CP[i], 8) ~ datere) continue
    print "H\tpartial-id\t" NR
  }
  emails()
  if (mode != "evidence") next
  lo = tolower(line)
  models()
  agents()
}
EOF

ALLOW_FILE="${CANARY_LEAK_ALLOW:-$CANARY/leakcheck.allow}"
ALLOW_LITERALS=""
ALLOW_LITS_FILE=""

load_allow() {
  local lit entry n=0 ok
  ALLOW_LITERALS=""
  if [ -f "$ALLOW_FILE" ]; then
    while IFS=$'\t' read -r lit entry; do
      n=$((n + 1))
      case "$lit" in ''|'#'*) continue ;; esac
      [ -n "$entry" ] || die "$ALLOW_FILE:$n: a literal needs the entry that cites it"
      ok=0
      case "$entry" in
        commands) grep -qE '^## Commands' "$CANARY"/*/findings/identity-*/findings.md 2>/dev/null && ok=1 ;;
        O-*) grep -qE "^### $entry( |\$)" "$CANARY"/*/findings/identity-*/findings.md 2>/dev/null && ok=1 ;;
      esac
      [ "$ok" -eq 1 ] || die "$ALLOW_FILE:$n: entry $entry is not in any identity findings.md"
      ALLOW_LITERALS="${ALLOW_LITERALS}${lit}"$'\n'
    done < "$ALLOW_FILE"
  fi
  ALLOW_LITS_FILE="$WORK/allow.lits"
  printf '%s' "$ALLOW_LITERALS" > "$ALLOW_LITS_FILE"
}

USER_RE=""
build_user_re() {
  local names="" u
  for u in "$(id -un 2>/dev/null || true)" "${USER:-}" "$(basename -- "${HOME:-/}")" ${CANARY_LEAK_USERS:-}; do
    [ "${#u}" -ge 3 ] || continue
    case "$u" in *[!A-Za-z0-9._-]*) continue ;; esac
    case "|$names|" in *"|$u|"*) continue ;; esac
    names="${names:+$names|}$u"
  done
  [ -z "$names" ] || USER_RE="(^|[^A-Za-z0-9_])($names)([^A-Za-z0-9_]|\$)"
}

HITS=""   # class<TAB>file<TAB>line ("name" for a file-name hit)
ALLOWED_COUNT=0

# scan_file <realfile> <display-name> <strict:0|1>
scan_file() {
  local f="$1" name="$2" strict="$3" spec rest cls scope re
  while IFS= read -r spec; do
    [ -n "$spec" ] || continue
    cls="${spec%%@@*}"; rest="${spec#*@@}"
    scope="${rest%%@@*}"; re="${rest#*@@}"
    [ "$scope" = evidence ] && [ "$strict" -eq 0 ] && continue
    run_class "$f" "$name" "$cls" "$re"
  done <<< "$CLASSES"
  [ -z "$USER_RE" ] || run_class "$f" "$name" username "$USER_RE"
  run_words "$f" "$name" "$strict"
  [ "$strict" -eq 0 ] || run_abs_path "$f" "$name"
}

run_class() { # run_class <file> <name> <class> <ere>
  local f="$1" name="$2" cls="$3" re="$4" out ln m hit
  out="$(grep -anoE -e "$re" -- "$f" 2>/dev/null || true)"
  [ -n "$out" ] || return 0
  while IFS= read -r hit; do
    ln="${hit%%:*}"; m="${hit#*:}"
    case "$cls" in
      uuid) [ "${m:14:1}" = 7 ] && continue ;;
      email) printf '%s' "$m" | grep -qiE '@example\.(com|org|net)$|\.(invalid|test|example|localhost)$' && continue ;;
    esac
    printf '%s\t%s\t%s\n' "$cls" "$name" "$ln" >> "$HITS"
  done <<< "$out"
}

# run_words <file> <name> <strict>: partial-id always; model-name and agent-name on evidence.
run_words() {
  local f="$1" name="$2" strict="$3" mode=all kind cls ln out="$WORK/words.out"
  [ "$strict" -eq 0 ] || mode=evidence
  awk -v mode="$mode" -v allowfile="$ALLOW_LITS_FILE" "$WORDS_AWK" "$f" > "$out" || die "awk failed on $name (a leak check that cannot read a file must not pass)"
  while IFS=$'\t' read -r kind cls ln; do
    [ -n "$kind" ] || continue
    if [ "$kind" = A ]; then ALLOWED_COUNT=$((ALLOWED_COUNT + 1)); else printf '%s\t%s\t%s\n' "$cls" "$name" "$ln" >> "$HITS"; fi
  done < "$out"
}

run_abs_path() { # run_abs_path <file> <name>
  local f="$1" name="$2" ln out="$WORK/abs.out"
  tr '\200-\377' 'x' < "$f" | awk -v roots="$PUBLIC_ROOTS" -v phs="$PLACEHOLDERS" "$ABS_AWK" > "$out" || die "awk failed on $name (a leak check that cannot read a file must not pass)"
  while IFS= read -r ln; do
    [ -n "$ln" ] || continue
    printf '%s\t%s\t%s\n' abs-path "$name" "$ln" >> "$HITS"
  done < "$out"
}

report() { # report <summary-only>
  local summary="$1" total
  total="$(wc -l < "$HITS" | tr -d ' ')"
  if [ "$summary" -eq 0 ] && [ "$total" -gt 0 ]; then
    awk -F'\t' '{ printf "%s:%s: %s\n", $2, $3, $1 }' "$HITS" | sort -u
  fi
  if [ "$total" -gt 0 ]; then
    printf 'leakcheck: %s hit(s) in %s file(s)\n' "$total" "$(cut -f2 "$HITS" | sort -u | wc -l | tr -d ' ')" >&2
    printf '%-18s %s\n' class hits
    cut -f1 "$HITS" | sort | uniq -c | awk '{ printf "%-18s %s\n", $2, $1 }'
  else
    printf 'leakcheck: clean (%s allowed by %s)\n' "$ALLOWED_COUNT" "$(basename -- "$ALLOW_FILE")"
  fi
  [ "$total" -eq 0 ]
}

# is_self <path>: the path is this script itself (never a symbolic link: a link named like
# the script is a link, and a hit).
is_self() {
  [ ! -L "$1" ] || return 1
  [ "$(CDPATH='' cd -- "$(dirname -- "$1")" && pwd -P)/$(basename -- "$1")" = "$SELF" ]
}

main() {
  local summary=0 selftest=0 repo status path f arg a
  while [ $# -gt 0 ]; do
    case "$1" in
      --summary) summary=1; shift ;;
      --allow) [ $# -ge 2 ] || die "--allow needs a file"; ALLOW_FILE="$2"; shift 2 ;;
      --selftest) selftest=1; shift ;;
      --placeholders) printf '%s\n' $PLACEHOLDERS; exit 0 ;;
      -h|--help) sed -n '2,/^$/p' "$SELF" | sed 's/^# \{0,1\}//' >&2; exit 2 ;;
      --) shift; break ;;
      -*) die "unknown option $1" ;;
      *) break ;;
    esac
  done
  WORK="$(mktemp -d "${TMPDIR:-/tmp}/canary-leakcheck.XXXXXX")"
  HITS="$WORK/hits.tsv"; : > "$HITS"
  [ "$selftest" -eq 0 ] || { selftest_run; return; }
  load_allow
  build_user_re

  if [ $# -gt 0 ]; then
    for arg in "$@"; do
      a="${arg%/}"; [ -n "$a" ] || a="$arg"
      case "$a" in -*) a="./$a" ;; esac   # never an option to find, grep or awk
      if [ ! -L "$a" ] && [ ! -e "$a" ]; then die "no such path: $arg"; fi
      if [ -L "$a" ]; then
        scan_content "$a" "$(basename -- "$a")" 1
      elif [ -d "$a" ]; then
        while IFS= read -r f; do
          ! is_self "$f" || continue
          scan_content "$f" "${f#"$a"/}" 1
        done < <(find "$a" \( -type f -o -type l \) ! -path '*/.git/*' | sort)
      else
        ! is_self "$a" || continue
        scan_content "$a" "$(basename -- "$a")" 1
      fi
    done
  else
    repo="$(git -C "$CANARY" rev-parse --show-toplevel)" || die "not in a git work tree"
    while IFS= read -r status; do
      [ -n "$status" ] || continue
      path="${status:3}"
      case "${status:0:2}" in *D*) continue ;; esac
      case "$path" in *" -> "*) path="${path##* -> }" ;; esac
      path="${path#\"}"; path="${path%\"}"
      if [ ! -L "$repo/$path" ] && [ ! -f "$repo/$path" ]; then continue; fi
      ! is_self "$repo/$path" || continue
      case "$path" in */findings/*) scan_content "$repo/$path" "$path" 1 ;; *) scan_content "$repo/$path" "$path" 0 ;; esac
    done < <(git -C "$repo" status --porcelain -uall -- hack/canary)
  fi
  report "$summary"
}

# scan_content <file> <display-name> <strict>: a symbolic link is a hit by itself and is
# never read; otherwise the content, then (either way) the name.
scan_content() {
  local f="$1" name="$2" strict="$3" before after
  if [ -L "$f" ]; then printf 'symlink\t%s\tname\n' "$name" >> "$HITS"
  else scan_file "$f" "$name" "$strict"; fi
  # The name: scan it as a one-line file, and record any hit as a name hit.
  before="$(wc -l < "$HITS" | tr -d ' ')"
  printf '%s\n' "$name" > "$WORK/name.in"
  scan_file "$WORK/name.in" "$name" "$strict"
  after="$(wc -l < "$HITS" | tr -d ' ')"
  if [ "$after" -gt "$before" ]; then
    # Mark the new rows as name hits (their line field becomes "name").
    awk -F'\t' -v b="$before" 'BEGIN { OFS = "\t" } NR > b { $3 = "name" } { print }' "$HITS" > "$HITS.n" && mv "$HITS.n" "$HITS"
  fi
}

# ---------------------------------------------------------------------------

# has_hit <hits-output> <file> <class>: the FILE:LINE: class line is there.
has_hit() { printf '%s\n' "$1" | grep -qE "^$2:[0-9a-z]+: $3\$"; }

# The class a pos-*.txt file name stands for: pos-<class>.txt or pos-<class>-<form>.txt.
class_of_pos() {
  local f="$1" c
  for c in home-path temp-path tilde-path notes-path username uuid7 uuid partial-id opencode-ses agent-id object-id long-hex email token credential-assign line1-key model-name agent-name abs-path symlink; do
    case "$f" in pos-"$c".txt|pos-"$c"-*.txt) printf '%s' "$c"; return 0 ;; esac
  done
  return 1
}

selftest_run() {
  local d="$WORK/positives" u fails=0 cls n out sut="${CANARY_SELFTEST_SUT:-$SELF}" f e8 rc t
  [ -f "$sut" ] || die "no such script under test: $sut"
  mkdir -p "$d"
  u="$(id -un)"
  [ "${#u}" -ge 3 ] || die "selftest needs a user name of 3+ characters (set CANARY_LEAK_USERS)"
  e8="$(printf '\303\251')"
  # One positive per class, built here so no literal is committed anywhere.
  printf 'cwd=/Users/someone/proj\n' > "$d/pos-home-path.txt"
  printf 'dir=/private/var/folders/ab/cdef/T/x /var/folders/zz/y /tmp/x\n' > "$d/pos-temp-path.txt"
  printf 'cp ~/.config/x $HOME/.config/y\n' > "$d/pos-tilde-path.txt"
  printf 'see /Users/x/.director/notes/a.md\n' > "$d/pos-notes-path.txt"
  printf 'owner %s wrote this\n' "$u" > "$d/pos-username.txt"
  printf 'id 3f2b8c1e-5a47-4d9e-8b21-c0ffee123456\n' > "$d/pos-uuid.txt"
  printf 'thread 01a1d549-d1bd-79b2-8a28-7d4ab162b325\n' > "$d/pos-uuid7.txt"
  printf 'cut id 86686887-… and 3cdb9893-1ff6\n' > "$d/pos-partial-id.txt"
  printf 'SID=ses_e2ab3e3eaffeXIjfWxxe9f2zWu\n' > "$d/pos-opencode-ses.txt"
  printf 'agent a3c1121ba4f2d0d3e\n' > "$d/pos-agent-id.txt"
  printf 'call_6ZAQB5ibSapVO2qgaJvN9mP3\n' > "$d/pos-object-id.txt"
  printf 'dfb530692069625dce1c14c0a6b88ab205a28c40\n' > "$d/pos-long-hex.txt"
  printf 'write to someone@corp-mail.io\n' > "$d/pos-email.txt"
  printf 'key sk-abcdefghijklmnopqrstuvwx ghp_abcdefghijklmnopqrstuvwx github_pat_abcdefghijklmnopqrstuvwx eyJhbGciOiJIUzI1NiJ9.abcdefgh\n' > "$d/pos-token.txt"
  printf 'CLAUDE_CODE_MESSAGING_TOKEN=abc123\n' > "$d/pos-credential-assign.txt"
  printf '{"base_instructions": {"text": "x"}}\n' > "$d/pos-line1-key.txt"
  printf 'run claude -p --model haiku\n' > "$d/pos-model-name.txt"
  printf '{"agent_nickname": "Someone"}\n' > "$d/pos-agent-name.txt"
  # Forms of model-name and agent-name. The values are no alias, so only a form that
  # names the value catches them.
  printf '{"model": "acme-llm-7"}\n' > "$d/pos-model-name-json-model.txt"
  printf 'claude -p --model acme-llm-7\n' > "$d/pos-model-name-opt-model.txt"
  printf 'claude -p --model=acme-llm-7\n' > "$d/pos-model-name-opt-model-eq.txt"
  printf 'codex exec -m acme-llm-7\n' > "$d/pos-model-name-opt-m.txt"
  printf 'claude -p --fallback-model acme-llm-7\n' > "$d/pos-model-name-opt-fallback.txt"
  printf 'codex exec -c model=acme-llm-7\n' > "$d/pos-model-name-opt-c.txt"
  printf 'codex exec --config model=acme-llm-7\n' > "$d/pos-model-name-opt-config.txt"
  printf 'COPILOT_MODEL=acme-llm-7 copilot\n' > "$d/pos-model-name-env-model.txt"
  printf 'claude -p --model "acme llm 7"\n' > "$d/pos-model-name-opt-quoted.txt"
  printf '{"agent_type": "acme-reviewer"}\n' > "$d/pos-agent-name-json-agent-type.txt"
  printf '{"subagent_type": "acme-reviewer"}\n' > "$d/pos-agent-name-json-subagent-type.txt"
  printf 'claude -p --agent acme-reviewer\n' > "$d/pos-agent-name-opt-agent.txt"
  printf 'claude -p --agent=acme-reviewer\n' > "$d/pos-agent-name-opt-agent-eq.txt"
  printf 'use the Agent tool (subagent_type acme-reviewer) now\n' > "$d/pos-agent-name-prose-subagent-type.txt"
  printf 'claude -p --agent "acme reviewer"\n' > "$d/pos-agent-name-opt-quoted.txt"
  # The allow contract is an exact match on the whole value: a value that merely
  # contains an allowed literal is still a hit, and so is a quoted or escaped value whose
  # first word is the allowed literal.
  printf 'write to haiku@private-company.io\n' > "$d/pos-email-contains-allowed.txt"
  printf 'mail a@example.com@private-corp.io now\n' > "$d/pos-email-after-reserved.txt"
  printf 'mail user@example.com.private-corp.io now\n' > "$d/pos-email-reserved-prefix.txt"
  printf '{"agent_type": "general-purpose-private-project"}\n' > "$d/pos-agent-name-contains-allowed.txt"
  printf 'claude -p --model haiku-private\n' > "$d/pos-model-name-opt-contains-allowed.txt"
  printf 'claude -p --agent general-purpose-x\n' > "$d/pos-agent-name-opt-contains-allowed.txt"
  printf 'claude -p --agent "general-purpose private-review"\n' > "$d/pos-agent-name-quoted-contains-allowed.txt"
  printf 'claude -p --agent general-purpose\\ private-review\n' > "$d/pos-agent-name-escaped-contains-allowed.txt"
  printf "claude -p --agent 'general-purpose private-review' done\\n" > "$d/pos-agent-name-squoted-contains-allowed.txt"
  printf 'claude -p --model "haiku private-model"\n' > "$d/pos-model-name-quoted-contains-allowed.txt"
  printf 'codex exec -c "model=haiku private-model"\n' > "$d/pos-model-name-config-quoted-contains-allowed.txt"
  printf 'use (subagent_type "general-purpose private-review") now\n' > "$d/pos-agent-name-prose-quoted-contains-allowed.txt"
  # Candidates are judged one by one: the second of two aliases, and a partial id after a
  # calendar date, are not lost to a boundary the first one used.
  printf 'run haiku opus\n' > "$d/pos-model-name-two-aliases-contains-allowed.txt"
  printf 'run haiku, opus.\n' > "$d/pos-model-name-two-aliases-punct-contains-allowed.txt"
  printf 'dir run-20261113-3cdb9893-1ff6\n' > "$d/pos-partial-id-after-date.txt"
  # Absolute paths: a private root, a ":"-list hiding one, a name that only starts like
  # a public root, a ".." component, and an unknown placeholder.
  printf 'TMPDIR=/srv/private-builds make\n' > "$d/pos-abs-path-private-root.txt"
  printf 'PATH=/usr/bin:/srv/private-tools/bin:/bin\n' > "$d/pos-abs-path-colon-list.txt"
  printf 'cat /usrdata/secret\n' > "$d/pos-abs-path-usrdata.txt"
  printf 'ls /usr/../srv/x\n' > "$d/pos-abs-path-dotdot.txt"
  printf 'ls <HOME>/../x\n' > "$d/pos-abs-path-dotdot-placeholder.txt"
  printf 'cat <unlisted>/x\n' > "$d/pos-abs-path-unknown-placeholder.txt"
  # ... and a path glued to other text: an attached option, a root with a byte above
  # 0x7F, a redirect, an @, a ${X:-default}, an escape; --opt=/srv/x and a,/srv/x were
  # caught before and stay as regression cases.
  printf 'cc -I/srv/x main.c\n' > "$d/pos-abs-path-attached-option.txt"
  printf 'TMPDIR=/%squipe make\n' "$e8" > "$d/pos-abs-path-nonascii-root.txt"
  printf 'run 2>/Volumes/secret/log\n' > "$d/pos-abs-path-redirect.txt"
  printf 'mail x@/srv/private\n' > "$d/pos-abs-path-after-at.txt"
  printf 'echo ${X:-/srv/private}\n' > "$d/pos-abs-path-default-expansion.txt"
  printf 'say a\\n/srv/x\n' > "$d/pos-abs-path-after-escape.txt"
  printf 'run --opt=/srv/x\n' > "$d/pos-abs-path-opt-eq.txt"
  printf 'run a,/srv/x\n' > "$d/pos-abs-path-after-comma.txt"
  # Symbolic links: to a clean file, to a dir, dangling. None is read.
  printf 'clean\n' > "$WORK/link-target.txt"
  printf 'id 3f2b8c1e-5a47-4d9e-8b21-c0ffee123456\n' > "$WORK/leaky-target.txt"
  mkdir -p "$WORK/link-target-dir"
  ln -s "$WORK/link-target.txt" "$d/pos-symlink.txt"
  ln -s "$WORK/link-target-dir" "$d/pos-symlink-dir.txt"
  ln -s "$WORK/no-such-target" "$d/pos-symlink-dangling.txt"
  ln -s "$WORK/leaky-target.txt" "$d/pos-symlink-leaky.txt"
  # A leaking file NAME with clean content.
  printf 'clean\n' > "$d/name-3f2b8c1e-5a47-4d9e-8b21-c0ffee123456.txt"
  # A clean sample: placeholders, dates, empty values, allowed values, public roots.
  mkdir -p "$WORK/cleandir"
  {
    printf '{"session_id": "UUID-1", "agent_type": "", "cwd": "<SCRATCH>/ws", "id": "UUIDV7-1", "agent_id": "AGENT-1"}\n'
    printf 'identity-20261113-v2.1.323 SES-1 <HOME>/x run-20261113-v1\n'
    printf 'env -i PATH=/opt/homebrew/bin:/usr/bin:/bin:/usr/sbin:/sbin HOME=<iso>/home TMPDIR=<TMP>/x CODEX_HOME=<scratch>/codex-home\n'
    printf 'cat /System/Library/x <HOME>/.claude/projects/<PROJECT>/a.jsonl unix://<private>/app.sock https://example.org/a/b\n'
    printf 'read and/or write, Stop / SubagentStop, a/b relative, 12:30:45, x.y/z, 1/2\n'
    printf 'claude -p --model haiku --agent general-purpose --settings <x>\n'
    printf 'claude -p --model=haiku (subagent_type general-purpose) {"agent_type": "general-purpose"}\n'
    printf 'opencode run -m opencode/big-pickle and --model "$MODEL" and --model <redacted>\n'
    printf 'claude --model "haiku" --agent '"'"'general-purpose'"'"'. then --model=haiku, --agent=general-purpose; --model "<redacted>" --model ${MODEL}\n'
    printf '{"model": "<redacted>", "agent_type": "", "agent": "general-purpose"}\n'
    printf 'contact user@example.com, dev@example.org; other@host.example and x@y.test.\n'
    printf 'tool 2>/dev/null; cc -I/usr/include -L/opt/homebrew/lib <HOME>/%s/x <scratch>/%s\n' "$e8" "$e8"
  } > "$WORK/cleandir/clean.txt"

  printf 'haiku\tcommands\ngeneral-purpose\tcommands\nopencode/big-pickle\tcommands\n' > "$WORK/test.allow"
  : > "$WORK/none.allow"

  # Classes and forms, with no allow file: nothing is let through.
  out="$(bash "$sut" --allow "$WORK/none.allow" "$d" 2>/dev/null || true)"
  for cls in home-path temp-path tilde-path notes-path username uuid uuid7 partial-id opencode-ses agent-id object-id long-hex email token credential-assign line1-key model-name agent-name symlink; do
    if has_hit "$out" "pos-$cls.txt" "$cls"; then printf 'PASS  %-18s hit in pos-%s.txt\n' "$cls" "$cls"; else printf 'FAIL  %-18s no hit in pos-%s.txt\n' "$cls" "$cls"; fails=1; fi
  done
  for f in "$d"/pos-*.txt; do
    f="$(basename -- "$f")"
    case "$f" in *-contains-allowed.txt) continue ;; esac
    cls="$(class_of_pos "$f")" || { printf 'FAIL  %-18s no class for %s\n' selftest "$f"; fails=1; continue; }
    # The plain pos-<class>.txt files were checked above.
    case "$f" in "pos-$cls.txt") continue ;; esac
    if has_hit "$out" "$f" "$cls"; then printf 'PASS  %-18s hit in %s\n' "$cls" "$f"; else printf 'FAIL  %-18s no hit in %s\n' "$cls" "$f"; fails=1; fi
  done
  if printf '%s\n' "$out" | grep -qE '^name-[^:]*:name: uuid$'; then printf 'PASS  %-18s file name caught\n' "file-name"; else printf 'FAIL  %-18s file name not caught\n' "file-name"; fails=1; fi
  # A symbolic link is a hit by itself and is not followed: the link to a file that holds a
  # UUID reports the link, never the content.
  if printf '%s\n' "$out" | grep -qE '^pos-symlink-leaky.txt:[0-9]+: uuid$'; then printf 'FAIL  %-18s a link was followed\n' symlink; fails=1; else printf 'PASS  %-18s a link to a leaky file is reported as a link, never read\n' symlink; fi

  # The clean sample, with the allow file that names its allowed values.
  out="$(bash "$sut" --allow "$WORK/test.allow" "$WORK/cleandir" 2>&1 || true)"
  if printf '%s\n' "$out" | grep -q '^leakcheck: clean'; then printf 'PASS  %-18s placeholders, dates, allowed values, quoted values and public roots are clean\n' "clean-sample"
  else printf 'FAIL  %-18s %s\n' "clean-sample" "$(printf '%s' "$out" | head -n 3 | tr '\n' ' ')"; fails=1; fi

  # The allow file is an exact match on the whole value, not a substring or a first word:
  # the same lines that hit without it still hit with it.
  out="$(bash "$sut" --allow "$WORK/test.allow" "$d" 2>/dev/null || true)"
  for f in "$d"/pos-*-contains-allowed.txt; do
    f="$(basename -- "$f")"; cls="$(class_of_pos "$f")" || { printf 'FAIL  %-18s no class for %s\n' selftest "$f"; fails=1; continue; }
    if has_hit "$out" "$f" "$cls"; then printf 'PASS  %-18s still hits with the allow file (%s)\n' "allow-exact" "$f"
    else printf 'FAIL  %-18s %s passed because of an allowed literal\n' "allow-exact" "$f"; fails=1; fi
  done
  # And the allow file does let the exact value through.
  mkdir -p "$WORK/allowdir"
  printf 'claude -p --model haiku\n' > "$WORK/allowdir/cmd.txt"
  out="$(bash "$sut" --allow "$WORK/none.allow" "$WORK/allowdir" 2>/dev/null || true)"
  if has_hit "$out" cmd.txt model-name; then printf 'PASS  %-18s a model alias hits without an allow literal\n' "allow-file"; else printf 'FAIL  %-18s no hit without allow\n' "allow-file"; fails=1; fi
  if bash "$sut" --allow "$WORK/test.allow" "$WORK/allowdir" >/dev/null 2>&1; then printf 'PASS  %-18s the allow literal lets the exact value through\n' "allow-file"; else printf 'FAIL  %-18s still a hit with the literal\n' "allow-file"; fails=1; fi

  # Symbolic links in the other modes: a link named as the file argument, as the dir
  # argument (also with a trailing slash), and an untracked link under a findings/ path
  # (and under a non-findings path) in the default scan of a throwaway repo.
  rc=0; bash "$sut" --allow "$WORK/none.allow" "$d/pos-symlink.txt" >/dev/null 2>&1 || rc=$?
  if [ "$rc" -eq 1 ]; then printf 'PASS  %-18s a link given as a file argument fails\n' symlink; else printf 'FAIL  %-18s a link given as a file argument exited %s\n' symlink "$rc"; fails=1; fi
  rc=0; bash "$sut" --allow "$WORK/none.allow" "$d/pos-symlink-dir.txt" >/dev/null 2>&1 || rc=$?
  if [ "$rc" -eq 1 ]; then printf 'PASS  %-18s a link to a dir given as the dir argument fails\n' symlink; else printf 'FAIL  %-18s a dir link argument exited %s\n' symlink "$rc"; fails=1; fi
  rc=0; bash "$sut" --allow "$WORK/none.allow" "$d/pos-symlink-dir.txt/" >/dev/null 2>&1 || rc=$?
  if [ "$rc" -eq 1 ]; then printf 'PASS  %-18s ... also with a trailing slash\n' symlink; else printf 'FAIL  %-18s a dir link argument with a slash exited %s\n' symlink "$rc"; fails=1; fi
  rc=0; bash "$sut" --allow "$WORK/none.allow" "$d/pos-symlink-dangling.txt" >/dev/null 2>&1 || rc=$?
  if [ "$rc" -eq 1 ]; then printf 'PASS  %-18s a dangling link given as an argument fails (not a usage error)\n' symlink; else printf 'FAIL  %-18s a dangling link argument exited %s\n' symlink "$rc"; fails=1; fi
  t="$WORK/repo"
  mkdir -p "$t/hack/canary/mod/findings/identity-t"
  cp -- "$sut" "$t/hack/canary/leakcheck.sh"
  env -u GIT_DIR -u GIT_WORK_TREE -u GIT_INDEX_FILE -u GIT_COMMON_DIR git init -q -- "$t" || die "selftest needs git"
  printf 'clean\n' > "$t/hack/canary/mod/findings/identity-t/ok.txt"
  rc=0; ( cd -- "$t" && env -u GIT_DIR -u GIT_WORK_TREE -u GIT_INDEX_FILE -u GIT_COMMON_DIR bash hack/canary/leakcheck.sh --allow "$WORK/none.allow" >/dev/null 2>&1 ) || rc=$?
  if [ "$rc" -eq 0 ]; then printf 'PASS  %-18s default mode: a clean untracked evidence file passes\n' symlink; else printf 'FAIL  %-18s default mode failed on a clean tree (exit %s)\n' symlink "$rc"; fails=1; fi
  ln -s ok.txt "$t/hack/canary/mod/findings/identity-t/link.txt"
  rc=0; out="$( cd -- "$t" && env -u GIT_DIR -u GIT_WORK_TREE -u GIT_INDEX_FILE -u GIT_COMMON_DIR bash hack/canary/leakcheck.sh --allow "$WORK/none.allow" 2>/dev/null )" || rc=$?
  if [ "$rc" -eq 1 ] && has_hit "$out" "hack/canary/mod/findings/identity-t/link.txt" symlink; then printf 'PASS  %-18s default mode: an untracked symlink under a findings/ path fails\n' symlink
  else printf 'FAIL  %-18s default mode let an untracked symlink under findings/ pass (exit %s)\n' symlink "$rc"; fails=1; fi
  rm -f -- "$t/hack/canary/mod/findings/identity-t/link.txt"
  printf 'clean\n' > "$t/hack/canary/mod/notes.md"
  ln -s notes.md "$t/hack/canary/mod/alias.md"
  rc=0; out="$( cd -- "$t" && env -u GIT_DIR -u GIT_WORK_TREE -u GIT_INDEX_FILE -u GIT_COMMON_DIR bash hack/canary/leakcheck.sh --allow "$WORK/none.allow" 2>/dev/null )" || rc=$?
  if [ "$rc" -eq 1 ] && has_hit "$out" "hack/canary/mod/alias.md" symlink; then printf 'PASS  %-18s default mode: an untracked symlink outside findings/ fails too\n' symlink
  else printf 'FAIL  %-18s default mode let an untracked symlink outside findings/ pass (exit %s)\n' symlink "$rc"; fails=1; fi

  [ "$fails" -eq 0 ] || die "selftest failed"
  printf 'leakcheck: selftest passed\n'
}

main "$@"
