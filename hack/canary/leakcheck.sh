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
# Classes (a hit is the class regex matching the file name or a line):
#   home-path temp-path tilde-path     /Users/ /home/; the temp roots; ~/ $HOME/
#   notes-path username                the maintainer's private notes dir; the
#                                      running user's name ($CANARY_LEAK_USERS adds more)
#   uuid uuid7 partial-id              full UUIDs; Codex version-7 thread ids; 8 hex then "-"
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
#   abs-path                           evidence files only. Split every whitespace- or
#                                      quote-delimited token on ":" into elements. An element
#                                      that starts with "/" is a hit unless it starts, at a path
#                                      component boundary, with one of the public system roots
#                                      below; an element that starts with <NAME>/ is a hit unless
#                                      <NAME> is one of the named placeholders below; any ".."
#                                      component in any element is a hit. So an unknown root
#                                      (a private build dir), a ":"-list hiding one, /usrdata/x
#                                      (not under /usr) and /usr/../srv/x all hit.
#
# Allow file (hack/canary/leakcheck.allow): "<literal><TAB><entry>" lines. The entry
# names the findings.md entry (an O-label) or "commands" (the sanitized command lines)
# that cites the literal, and must exist in a committed identity findings.md. The
# contract is exact match, and only for the model-name and agent-name classes: a hit
# is let through only when its value (the whole model or agent name: the option or
# key value, or for a bare alias the whole token around it, never a substring of a
# longer name or of the line) equals the literal. haiku@corp.example still hits the
# email class and general-purpose-private still hits agent-name, because neither
# equals an allowed literal. abs-path has no allow: a path is scrubbed, never allowed.

set -euo pipefail
unset CDPATH
unset -f grep sed awk jq cat sort head cut paste mktemp git 2>/dev/null || true

PROG="leakcheck.sh"
SELF="$(CDPATH='' cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd -P)/$(basename -- "${BASH_SOURCE[0]}")"
CANARY="$(dirname -- "$SELF")"

die() { printf '%s: %s\n' "$PROG" "$*" >&2; exit 2; }
for _t in grep sed awk mktemp sort; do command -v "$_t" >/dev/null 2>&1 || die "missing dependency: $_t"; done

WORK=""
cleanup() { [ -n "$WORK" ] && rm -rf -- "$WORK"; return 0; }
trap cleanup EXIT

# A character of a model or agent name token, and the shapes of a value after an option.
T='A-Za-z0-9_./:@+-'
VAL="[A-Za-z0-9_][$T]*"
Q="[\"']?"

# class@@scope@@grep flags@@ERE. Scope "evidence" classes are skipped for non-evidence files
# in the default scan. A class may have several rows (one per form).
CLASSES_STATIC='
home-path@@evidence@@@@/Users/|/home/
temp-path@@evidence@@@@/private/var/folders|/var/folders|/tmp/|/private/tmp
tilde-path@@evidence@@@@(^|[^A-Za-z0-9_.<])~/|[$][{]?HOME[}]?/
notes-path@@all@@@@\.director/notes
uuid@@all@@@@[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}
uuid7@@all@@@@[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-7[0-9a-fA-F]{3}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}
partial-id@@all@@@@(^|[^0-9A-Za-z])[0-9a-f]{8}-
opencode-ses@@all@@@@(^|[^A-Za-z0-9])ses_[A-Za-z0-9]{10,}
agent-id@@all@@@@(^|[^A-Za-z0-9])a[0-9a-f]{16}([^A-Za-z0-9]|$)
object-id@@all@@@@(^|[^A-Za-z0-9])(msg|sh|call|toolu|prt|evt)_[A-Za-z0-9]{10,}
long-hex@@all@@@@(^|[^0-9A-Za-z])[0-9a-f]{32,}([^0-9A-Za-z]|$)
email@@all@@@@[A-Za-z0-9._%+-]+@[A-Za-z0-9-]+(\.[A-Za-z0-9-]+)*\.[A-Za-z]{2,}
token@@all@@@@(^|[^A-Za-z0-9])(sk-[A-Za-z0-9_-]{16,}|ghp_[A-Za-z0-9]{20,}|gho_[A-Za-z0-9]{20,}|github_pat_[A-Za-z0-9_]{20,}|eyJ[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{5,})
credential-assign@@evidence@@@@[A-Za-z0-9_]*(TOKEN|SECRET|PASSWORD|PASSWD|API_?KEY|ACCESS_?KEY|AUTH)[A-Za-z0-9_]*=[^<[:space:]]
line1-key@@all@@@@"(base_instructions|instructions|creator_account_id|creator_user_id|git)"[[:space:]]*:[[:space:]]*([^"[:space:]]|"[^<])
'
# model-name: the bare words (a whole token, so the value is the full name) ...
CLASSES_MODEL="
model-name@@evidence@@i@@(^|[^$T])([$T]*[_./:@+-])?(haiku|sonnet|opus)([_./:@+-][$T]*|[^$T]|\$)
model-name@@evidence@@i@@[$T]*claude-(haiku|sonnet|opus|fable|mythos|[0-9]+[.-][0-9])[$T]*
model-name@@evidence@@i@@(^|[^$T])([$T]*[_./:@+-])?gpt[- ][0-9][$T]*
model-name@@evidence@@i@@[$T]*big-pickle[$T]*
model-name@@evidence@@i@@\"(model|modelID|providerID|model_provider)\"[[:space:]]*:[[:space:]]*\"[^\"<][^\"]*\"
model-name@@evidence@@i@@(^|[^A-Za-z0-9_-])--(fallback-)?model([[:space:]]+|=)${Q}${VAL}
model-name@@evidence@@i@@(^|[[:space:]])-m([[:space:]]+|=)${Q}${VAL}
model-name@@evidence@@i@@(^|[[:space:]])(-c|--config)([[:space:]]+|=)${Q}model(_provider)?[[:space:]]*=[[:space:]]*${Q}${VAL}
model-name@@evidence@@i@@(^|[^A-Za-z0-9_])[A-Za-z0-9_]*MODEL=${Q}${VAL}
"
# ... and agent-name: the keys and options that name an agent.
CLASSES_AGENT="
agent-name@@evidence@@@@\"(agent_type|subagent_type|agent_name|agentName|agent_nickname|agent_role|agent)\"[[:space:]]*:[[:space:]]*\"[^\"<][^\"]*\"
agent-name@@evidence@@@@(^|[^A-Za-z0-9_-])--agent([[:space:]]+|=)${Q}${VAL}
agent-name@@evidence@@@@subagent_type([[:space:]]*[:=][[:space:]]*|[[:space:]]+)${Q}${VAL}
"
CLASSES="$CLASSES_STATIC
$CLASSES_MODEL
$CLASSES_AGENT"

# The abs-path class. Public system roots an absolute path may start with (at a path
# component boundary; each is the same on every machine, so naming it reveals nothing):
#   /opt/homebrew  the Homebrew prefix on Apple silicon
#   /usr           the system tree (/usr/bin, /usr/sbin, /usr/lib ...)
#   /bin /sbin     system binaries
#   /System        the macOS system volume
PUBLIC_ROOTS="/opt/homebrew /usr /bin /sbin /System"
# Named placeholders. The sanitizer (sanitize.sh) emits <HOME> <TMP> <SCRATCH> <PROJECT>;
# the capture-time ones come from command lines the capture scripts and the 2026-11-13
# run scripts wrote: <scratch> (codex/identity, copilot/capture.sh), <private> and <ws>
# (codex/identity/m-service.sh), <sandbox> (the claude-code and codex probes), <iso>
# (the OpenCode isolated recipe).
PLACEHOLDERS="<HOME> <TMP> <SCRATCH> <PROJECT> <scratch> <private> <ws> <sandbox> <iso>"

# One awk program, run per file: prints the number of every line with an abs-path hit.
# Tokens are split on anything outside the path alphabet, then on ":"; "scheme://" is
# dropped first so a URL is not a path (file:///x leaves /x, which is one).
read -r -d '' ABS_AWK <<'EOF' || true
BEGIN {
  nr = split(roots, ra, " "); for (i = 1; i <= nr; i++) root[i] = ra[i]
  np = split(phs, pa, " "); for (i = 1; i <= np; i++) ph[pa[i]] = 1
}
function pathbad(e,   i, h) {
  if (e ~ "^/+$") return 0
  if (e ~ "(^|/)[.][.](/|$)") return 1
  if (substr(e, 1, 1) == "/") {
    for (i = 1; i <= nr; i++)
      if (e == root[i] || index(e, root[i] "/") == 1) return 0
    return 1
  }
  if (match(e, "^<[^<>/ ]+>/")) { h = substr(e, 1, RLENGTH - 1); return (h in ph) ? 0 : 1 }
  return 0
}
{
  line = $0
  gsub("[A-Za-z][A-Za-z0-9+.-]*://", " ", line)
  gsub("[^-A-Za-z0-9_./<>:+@%~$]", " ", line)
  nt = split(line, tok, " ")
  for (t = 1; t <= nt; t++) {
    ne = split(tok[t], el, ":")
    for (k = 1; k <= ne; k++) if (el[k] != "" && pathbad(el[k])) { print NR; next }
  }
}
EOF

UUID_RE='[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}'
DATE_RE='^[^0-9A-Za-z]?20[0-9][0-9](0[1-9]|1[0-2])(0[1-9]|[12][0-9]|3[01])-$'

ALLOW_FILE="${CANARY_LEAK_ALLOW:-$CANARY/leakcheck.allow}"
ALLOW_LITERALS=""

load_allow() {
  local lit entry n=0 ok
  ALLOW_LITERALS=""
  [ -f "$ALLOW_FILE" ] || return 0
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
}

# value_of <match>: the whole model or agent name a model-name or agent-name match
# carries: the last quoted string of a JSON key form, else the trailing token (a run of
# name characters) without trailing sentence punctuation.
value_of() {
  printf '%s\n' "$1" | sed -E \
    -e 's#^.*"[[:space:]]*:[[:space:]]*"([^"]*)"$#\1#' -e t \
    -e "s#[^$T]+\$##" \
    -e "s#^.*[^$T]##" \
    -e 's#[.:]+$##'
}

# allowed <class> <value>: true when the class takes an allow and the value equals a
# literal exactly.
allowed() {
  local lit
  case "$1" in model-name|agent-name) ;; *) return 1 ;; esac
  [ -n "$ALLOW_LITERALS" ] || return 1
  while IFS= read -r lit; do
    [ -n "$lit" ] || continue
    [ "$2" = "$lit" ] && return 0
  done <<< "$ALLOW_LITERALS"
  return 1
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
  local f="$1" name="$2" strict="$3" spec rest cls scope flags re
  while IFS= read -r spec; do
    [ -n "$spec" ] || continue
    cls="${spec%%@@*}"; rest="${spec#*@@}"
    scope="${rest%%@@*}"; rest="${rest#*@@}"
    flags="${rest%%@@*}"; re="${rest#*@@}"
    [ "$scope" = evidence ] && [ "$strict" -eq 0 ] && continue
    run_class "$f" "$name" "$cls" "$flags" "$re"
  done <<< "$CLASSES"
  [ -z "$USER_RE" ] || run_class "$f" "$name" username "" "$USER_RE"
  [ "$strict" -eq 0 ] || run_abs_path "$f" "$name"
}

run_class() { # run_class <file> <name> <class> <flags> <ere>
  local f="$1" name="$2" cls="$3" flags="$4" re="$5" src="$1" out ln m cmd hit v
  if [ "$cls" = partial-id ]; then
    # Full UUIDs are their own class; only a bare 8-hex-then-dash counts here.
    sed -E "s/$UUID_RE/UUID_STRIPPED/g" "$f" > "$WORK/stripped.tmp"; src="$WORK/stripped.tmp"
  fi
  if [ -n "$flags" ]; then cmd=(grep -anoE "-$flags"); else cmd=(grep -anoE); fi
  out="$("${cmd[@]}" -e "$re" "$src" 2>/dev/null || true)"
  [ -n "$out" ] || return 0
  while IFS= read -r hit; do
    ln="${hit%%:*}"; m="${hit#*:}"
    case "$cls" in
      uuid) [ "${m:14:1}" = 7 ] && continue ;;
      partial-id) printf '%s' "$m" | grep -qE "$DATE_RE" && continue ;;
      email) printf '%s' "$m" | grep -qiE '@example\.(com|org|net)$|\.(invalid|test|example|localhost)$' && continue ;;
    esac
    v="$m"
    case "$cls" in model-name|agent-name) v="$(value_of "$m")" ;; esac
    if allowed "$cls" "$v"; then ALLOWED_COUNT=$((ALLOWED_COUNT + 1)); continue; fi
    printf '%s\t%s\t%s\n' "$cls" "$name" "$ln" >> "$HITS"
  done <<< "$out"
}

run_abs_path() { # run_abs_path <file> <name>
  local f="$1" name="$2" ln
  while IFS= read -r ln; do
    [ -n "$ln" ] || continue
    printf '%s\t%s\t%s\n' abs-path "$name" "$ln" >> "$HITS"
  done < <(awk -v roots="$PUBLIC_ROOTS" -v phs="$PLACEHOLDERS" "$ABS_AWK" "$f")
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

main() {
  local summary=0 selftest=0 repo status path f arg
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
      [ -e "$arg" ] || die "no such path: $arg"
      if [ -d "$arg" ]; then
        while IFS= read -r f; do
          [ "$(CDPATH='' cd -- "$(dirname -- "$f")" && pwd -P)/$(basename -- "$f")" = "$SELF" ] && continue
          scan_content "$f" "${f#"${arg%/}"/}" 1
        done < <(find "$arg" -type f ! -path '*/.git/*' | LC_ALL=C sort)
      else
        [ "$(CDPATH='' cd -- "$(dirname -- "$arg")" && pwd -P)/$(basename -- "$arg")" = "$SELF" ] && continue
        scan_content "$arg" "$(basename -- "$arg")" 1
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
      [ -f "$repo/$path" ] || continue
      [ "$(CDPATH='' cd -- "$(dirname -- "$repo/$path")" && pwd -P)/$(basename -- "$path")" = "$SELF" ] && continue
      case "$path" in */findings/*) scan_content "$repo/$path" "$path" 1 ;; *) scan_content "$repo/$path" "$path" 0 ;; esac
    done < <(git -C "$repo" status --porcelain -uall -- hack/canary)
  fi
  report "$summary"
}

# scan_content <file> <display-name> <strict>: content, then the name.
scan_content() {
  local f="$1" name="$2" strict="$3" before after
  scan_file "$f" "$name" "$strict"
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

selftest_run() {
  local d="$WORK/positives" u fails=0 cls n out sut="${CANARY_SELFTEST_SUT:-$SELF}" f
  [ -f "$sut" ] || die "no such script under test: $sut"
  mkdir -p "$d"
  u="$(id -un)"
  [ "${#u}" -ge 3 ] || die "selftest needs a user name of 3+ characters (set CANARY_LEAK_USERS)"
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
  printf '{"agent_type": "acme-reviewer"}\n' > "$d/pos-agent-name-json-agent-type.txt"
  printf '{"subagent_type": "acme-reviewer"}\n' > "$d/pos-agent-name-json-subagent-type.txt"
  printf 'claude -p --agent acme-reviewer\n' > "$d/pos-agent-name-opt-agent.txt"
  printf 'claude -p --agent=acme-reviewer\n' > "$d/pos-agent-name-opt-agent-eq.txt"
  printf 'use the Agent tool (subagent_type acme-reviewer) now\n' > "$d/pos-agent-name-prose-subagent-type.txt"
  # The allow contract is an exact match: a value that merely contains an allowed
  # literal is still a hit.
  printf 'write to haiku@private-company.io\n' > "$d/pos-email-contains-allowed.txt"
  printf '{"agent_type": "general-purpose-private-project"}\n' > "$d/pos-agent-name-contains-allowed.txt"
  printf 'claude -p --model haiku-private\n' > "$d/pos-model-name-contains-allowed.txt"
  printf 'claude -p --agent general-purpose-x\n' > "$d/pos-agent-name-opt-contains-allowed.txt"
  # Absolute paths: a private root, a ":"-list hiding one, a name that only starts like
  # a public root, a ".." component, and an unknown placeholder.
  printf 'TMPDIR=/srv/private-builds make\n' > "$d/pos-abs-path-private-root.txt"
  printf 'PATH=/usr/bin:/srv/private-tools/bin:/bin\n' > "$d/pos-abs-path-colon-list.txt"
  printf 'cat /usrdata/secret\n' > "$d/pos-abs-path-usrdata.txt"
  printf 'ls /usr/../srv/x\n' > "$d/pos-abs-path-dotdot.txt"
  printf 'ls <HOME>/../x\n' > "$d/pos-abs-path-dotdot-placeholder.txt"
  printf 'cat <unlisted>/x\n' > "$d/pos-abs-path-unknown-placeholder.txt"
  # A leaking file NAME with clean content.
  printf 'clean\n' > "$d/name-3f2b8c1e-5a47-4d9e-8b21-c0ffee123456.txt"
  # A clean sample: placeholders, dates, empty values, allowed values, public roots.
  mkdir -p "$WORK/cleandir"
  {
    printf '{"session_id": "UUID-1", "agent_type": "", "cwd": "<SCRATCH>/ws", "id": "UUIDV7-1", "agent_id": "AGENT-1"}\n'
    printf 'identity-20261113-v2.1.323 SES-1 <HOME>/x\n'
    printf 'env -i PATH=/opt/homebrew/bin:/usr/bin:/bin:/usr/sbin:/sbin HOME=<iso>/home TMPDIR=<TMP>/x CODEX_HOME=<scratch>/codex-home\n'
    printf 'cat /System/Library/x <HOME>/.claude/projects/<PROJECT>/a.jsonl unix://<private>/app.sock https://example.org/a/b\n'
    printf 'read and/or write, Stop / SubagentStop, a/b relative, 12:30:45\n'
    printf 'claude -p --model haiku --agent general-purpose --settings <x>\n'
    printf 'claude -p --model=haiku (subagent_type general-purpose) {"agent_type": "general-purpose"}\n'
    printf 'opencode run -m opencode/big-pickle and --model "$MODEL" and --model <redacted>\n'
  } > "$WORK/cleandir/clean.txt"

  printf 'haiku\tcommands\ngeneral-purpose\tcommands\nopencode/big-pickle\tcommands\n' > "$WORK/test.allow"
  : > "$WORK/none.allow"

  # Classes and forms, with no allow file: nothing is let through.
  out="$(bash "$sut" --allow "$WORK/none.allow" "$d" 2>/dev/null || true)"
  for cls in home-path temp-path tilde-path notes-path username uuid uuid7 partial-id opencode-ses agent-id object-id long-hex email token credential-assign line1-key model-name agent-name; do
    if has_hit "$out" "pos-$cls.txt" "$cls"; then printf 'PASS  %-18s hit in pos-%s.txt\n' "$cls" "$cls"; else printf 'FAIL  %-18s no hit in pos-%s.txt\n' "$cls" "$cls"; fails=1; fi
  done
  for f in "$d"/pos-model-name-*.txt "$d"/pos-agent-name-*.txt "$d"/pos-abs-path-*.txt; do
    f="$(basename -- "$f")"
    case "$f" in pos-model-name-*) cls=model-name ;; pos-agent-name-*) cls=agent-name ;; *) cls=abs-path ;; esac
    case "$f" in *-contains-allowed.txt) continue ;; esac
    if has_hit "$out" "$f" "$cls"; then printf 'PASS  %-18s hit in %s\n' "$cls" "$f"; else printf 'FAIL  %-18s no hit in %s\n' "$cls" "$f"; fails=1; fi
  done
  if printf '%s\n' "$out" | grep -qE '^name-[^:]*:name: uuid$'; then printf 'PASS  %-18s file name caught\n' "file-name"; else printf 'FAIL  %-18s file name not caught\n' "file-name"; fails=1; fi

  # The clean sample, with the allow file that names its allowed values.
  out="$(bash "$sut" --allow "$WORK/test.allow" "$WORK/cleandir" 2>&1 || true)"
  if printf '%s\n' "$out" | grep -q '^leakcheck: clean'; then printf 'PASS  %-18s placeholders, dates, allowed values and public roots are clean\n' "clean-sample"
  else printf 'FAIL  %-18s %s\n' "clean-sample" "$(printf '%s' "$out" | head -n 3 | tr '\n' ' ')"; fails=1; fi

  # The allow file is an exact match, not a substring: the same lines that hit without
  # it still hit when the allowed literal is only a part of the value.
  out="$(bash "$sut" --allow "$WORK/test.allow" "$d" 2>/dev/null || true)"
  for f in pos-email-contains-allowed.txt:email pos-agent-name-contains-allowed.txt:agent-name pos-model-name-contains-allowed.txt:model-name pos-agent-name-opt-contains-allowed.txt:agent-name; do
    if has_hit "$out" "${f%%:*}" "${f##*:}"; then printf 'PASS  %-18s a value that contains an allowed literal still hits (%s)\n' "allow-exact" "${f%%:*}"
    else printf 'FAIL  %-18s %s passed because it contains an allowed literal\n' "allow-exact" "${f%%:*}"; fails=1; fi
  done
  # And the allow file does let the exact value through.
  mkdir -p "$WORK/allowdir"
  printf 'claude -p --model haiku\n' > "$WORK/allowdir/cmd.txt"
  out="$(bash "$sut" --allow "$WORK/none.allow" "$WORK/allowdir" 2>/dev/null || true)"
  if has_hit "$out" cmd.txt model-name; then printf 'PASS  %-18s a model alias hits without an allow literal\n' "allow-file"; else printf 'FAIL  %-18s no hit without allow\n' "allow-file"; fails=1; fi
  if bash "$sut" --allow "$WORK/test.allow" "$WORK/allowdir" >/dev/null 2>&1; then printf 'PASS  %-18s the allow literal lets the exact value through\n' "allow-file"; else printf 'FAIL  %-18s still a hit with the literal\n' "allow-file"; fails=1; fi

  [ "$fails" -eq 0 ] || die "selftest failed"
  printf 'leakcheck: selftest passed\n'
}

main "$@"
