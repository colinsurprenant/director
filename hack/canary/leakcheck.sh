#!/usr/bin/env bash
# leakcheck.sh: fail when a file under hack/canary (name or content) carries
# something that must not reach the public repo: home and temp paths, session,
# thread and agent ids, emails, credentials, model and agent names, Codex line-1
# account fields. It is the safety net behind hack/canary/sanitize.sh.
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
#   leakcheck.sh --selftest
#       Build one positive per class plus a clean sample in a temp dir (never
#       committed), run the check on it and report each class.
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
#   model-name agent-name              model aliases and ids; agent_type-style keys with a value
#
# Allow file (hack/canary/leakcheck.allow): "<literal><TAB><entry>" lines. A hit
# whose matched text contains the literal is let through; the entry names the
# findings.md entry (an O-label) or "commands" (the sanitized command lines)
# that cites it, and must exist in a committed identity findings.md.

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

# class@@scope@@grep flags@@ERE. Scope "evidence" classes are skipped for non-evidence files in the default scan.
CLASSES='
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
model-name@@evidence@@i@@(^|[^A-Za-z0-9])(haiku|sonnet|opus)([^A-Za-z0-9]|$)|claude-(haiku|sonnet|opus|fable|mythos|[0-9]+[.-][0-9])|(^|[^A-Za-z0-9])gpt[- ][0-9]|big-pickle|"(model|modelID|providerID|model_provider)"[[:space:]]*:[[:space:]]*"[^"<][^"]*"
agent-name@@evidence@@@@"(agent_type|agent_name|agentName|agent_nickname|agent_role|agent)"[[:space:]]*:[[:space:]]*"[^"<][^"]*"
'

UUID_RE='[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}'
DATE_RE='^[^0-9A-Za-z]?20[0-9][0-9](0[1-9]|1[0-2])(0[1-9]|[12][0-9]|3[01])-$'

ALLOW_FILE="${CANARY_LEAK_ALLOW:-$CANARY/leakcheck.allow}"
ALLOW_LITERALS=""

load_allow() {
  local lit entry n=0 ok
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

allowed() { # allowed <matched-text>: true when it contains an allow literal
  local lit
  [ -n "$ALLOW_LITERALS" ] || return 1
  while IFS= read -r lit; do
    [ -n "$lit" ] || continue
    case "$1" in *"$lit"*) return 0 ;; esac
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
}

run_class() { # run_class <file> <name> <class> <flags> <ere>
  local f="$1" name="$2" cls="$3" flags="$4" re="$5" src="$1" out ln m cmd hit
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
    if allowed "$m"; then ALLOWED_COUNT=$((ALLOWED_COUNT + 1)); continue; fi
    printf '%s\t%s\t%s\n' "$cls" "$name" "$ln" >> "$HITS"
  done <<< "$out"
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

selftest_run() {
  local d="$WORK/positives" u fails=0 cls n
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
  # A leaking file NAME with clean content.
  printf 'clean\n' > "$d/name-3f2b8c1e-5a47-4d9e-8b21-c0ffee123456.txt"
  # A clean sample: placeholders, dates, empty values, allowed commands.
  printf '{"session_id": "UUID-1", "agent_type": "", "cwd": "<SCRATCH>/ws", "id": "UUIDV7-1", "agent_id": "AGENT-1"}\nidentity-20261113-v2.1.323 SES-1 <HOME>/x\n' > "$WORK/clean.txt"
  mkdir -p "$WORK/cleandir"; mv "$WORK/clean.txt" "$WORK/cleandir/clean.txt"

  build_user_re
  ALLOW_FILE="$WORK/none.allow"   # no allow file: nothing is let through
  : > "$HITS"
  scan_tree "$d"
  for cls in home-path temp-path tilde-path notes-path username uuid uuid7 partial-id opencode-ses agent-id object-id long-hex email token credential-assign line1-key model-name agent-name; do
    n="$(awk -F'\t' -v c="$cls" -v f="pos-$cls.txt" '$1 == c && $2 == f { n++ } END { print n + 0 }' "$HITS")"
    if [ "$n" -ge 1 ]; then printf 'PASS  %-18s %s hit(s) in pos-%s.txt\n' "$cls" "$n" "$cls"; else printf 'FAIL  %-18s no hit in pos-%s.txt\n' "$cls" "$cls"; fails=1; fi
  done
  n="$(awk -F'\t' '$2 ~ /^name-/ && $3 == "name" { n++ } END { print n + 0 }' "$HITS")"
  if [ "$n" -ge 1 ]; then printf 'PASS  %-18s file name caught (%s hit(s))\n' "file-name" "$n"; else printf 'FAIL  %-18s file name not caught\n' "file-name"; fails=1; fi

  : > "$HITS"; scan_tree "$WORK/cleandir"
  n="$(wc -l < "$HITS" | tr -d ' ')"
  if [ "$n" -eq 0 ]; then printf 'PASS  %-18s placeholders, dates and empty values are clean\n' "clean-sample"; else printf 'FAIL  %-18s %s hit(s)\n' "clean-sample" "$n"; fails=1; fi

  # Allow file: the literal lets the same line through; without it the line hits.
  mkdir -p "$WORK/allowdir" "$WORK/fake/hack/canary/x/findings/identity-t"
  printf 'claude -p --model haiku\n' > "$WORK/allowdir/cmd.txt"
  : > "$HITS"; scan_tree "$WORK/allowdir"
  n="$(wc -l < "$HITS" | tr -d ' ')"
  if [ "$n" -ge 1 ]; then printf 'PASS  %-18s a model alias hits without an allow literal\n' "allow-file"; else printf 'FAIL  %-18s no hit without allow\n' "allow-file"; fails=1; fi
  ALLOW_LITERALS=$'haiku\n'
  : > "$HITS"; scan_tree "$WORK/allowdir"
  n="$(wc -l < "$HITS" | tr -d ' ')"
  if [ "$n" -eq 0 ]; then printf 'PASS  %-18s the allow literal lets it through\n' "allow-file"; else printf 'FAIL  %-18s still %s hit(s)\n' "allow-file" "$n"; fails=1; fi

  [ "$fails" -eq 0 ] || die "selftest failed"
  printf 'leakcheck: selftest passed\n'
}

scan_tree() { # scan_tree <dir>: strict scan, names relative to the dir
  local dir="$1" f
  while IFS= read -r f; do scan_content "$f" "${f#"$dir"/}" 1; done < <(find "$dir" -type f | LC_ALL=C sort)
}

main "$@"
