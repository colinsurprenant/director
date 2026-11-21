#!/usr/bin/env bash
# lib.sh — shared helpers for the live-contract canary harness.
#
# Sourced by per-harness probe scripts (cursor-cli, and future claude-code,
# codex, opencode modules). Keep this dependency-light: bash + coreutils, with
# jq used only where present and a graceful fallback otherwise.
#
# All functions are prefixed `canary_` to avoid colliding with a caller's names.

# ISO 8601 UTC timestamp, e.g. 2026-07-21T18:04:12Z. Used in fired.log lines.
canary_timestamp() {
  date -u +%Y-%m-%dT%H:%M:%SZ
}

# Compact UTC stamp for run-dir names, e.g. 20260721-180412.
canary_run_stamp() {
  date -u +%Y%m%d-%H%M%S
}

# canary_make_results_dir <module-findings-dir> <version>
# Creates and echoes an absolute results dir:
#   <findings-dir>/run-<UTC yyyymmdd-HHMMSS>-v<version>
# Version is sanitised so it is safe as a path component.
canary_make_results_dir() {
  local findings_dir="$1"
  local version="$2"
  local safe_version
  safe_version="$(printf '%s' "$version" | tr -c 'A-Za-z0-9._-' '_')"
  local dir
  dir="${findings_dir%/}/run-$(canary_run_stamp)-v${safe_version}"
  mkdir -p "$dir"
  printf '%s' "$dir"
}

# canary_have <cmd> — true if command is on PATH.
canary_have() {
  command -v "$1" >/dev/null 2>&1
}

# canary_fired_summary <fired-log>
# Prints "event count" lines (space separated), one per unique event, sorted.
# Prints nothing if the log is missing or empty (caller treats as "none").
canary_fired_summary() {
  local log="$1"
  [ -f "$log" ] || return 0
  # Second field of each line is the event name.
  awk '{print $2}' "$log" 2>/dev/null | sort | uniq -c \
    | awk '{print $2" "$1}'
}

# canary_unique_events <fired-log>
# Space-joined list of unique event names, or "none".
canary_unique_events() {
  local log="$1"
  local events
  events="$(canary_fired_summary "$log" | awk '{print $1}' | paste -sd' ' -)"
  if [ -z "$events" ]; then
    printf 'none'
  else
    printf '%s' "$events"
  fi
}

# canary_payload_keys <json-file>
# Prints top-level JSON key names as a comma-joined list. Uses jq when present;
# falls back to a best-effort grep and finally to "(unparsed)".
canary_payload_keys() {
  local file="$1"
  [ -f "$file" ] || { printf '(missing)'; return 0; }
  if canary_have jq; then
    local keys
    # The empty object gets its own label: joined keys of {} are "", which
    # would fall through to the grep fallback and read as a parse failure —
    # indistinguishable from "our parser choked" in a shape-diff.
    keys="$(jq -r 'if type=="object" then (if (keys_unsorted | length) == 0 then "(empty object)" else (keys_unsorted | join(", ")) end) else "(not-an-object: "+type+")" end' "$file" 2>/dev/null)"
    if [ -n "$keys" ]; then
      printf '%s' "$keys"
      return 0
    fi
  fi
  # jq-free fallback: pull "key": occurrences at a shallow level. Best effort.
  local grep_keys
  grep_keys="$(grep -oE '"[A-Za-z0-9_]+"[[:space:]]*:' "$file" 2>/dev/null \
    | sed -E 's/"([A-Za-z0-9_]+)".*/\1/' | sort -u | paste -sd', ' -)"
  if [ -n "$grep_keys" ]; then
    printf '%s (grep-approx)' "$grep_keys"
  else
    printf '(unparsed)'
  fi
}

# canary_mask_user_email <results-dir>
# Masks the VALUE of any "user_email" field in captured payload.*.json files.
# Runs post-capture, pre-commit — never in the capture hooks themselves: the
# loggers must stay raw verbatim recorders (and never-fail), so the account-
# linked value is stripped only from what gets committed as a baseline. The
# field itself is kept, so payload-key shape diffing is unaffected. Values
# only; no structural rewrite, and unparseable files are processed as text.
canary_mask_user_email() {
  local dir="$1" f tmp
  for f in "$dir"/payload.*.json; do
    [ -f "$f" ] || continue
    grep -q '"user_email"' "$f" 2>/dev/null || continue
    tmp="$f.tmp.$$"
    if sed -E 's/("user_email"[[:space:]]*:[[:space:]]*)"[^"]*"/\1"REDACTED"/g' "$f" >"$tmp"; then
      mv "$tmp" "$f"
    else
      rm -f "$tmp"
    fi
  done
}

# canary_check_hooks_path <hooks-dir>
# Fails (return 1, message on stderr) when the hooks dir path contains
# characters that would break the rendered shell-form hook commands (space, &,
# #, double quote, backslash). The alternative — escaping into the sed
# replacement and quoting the command strings — can still half-work silently;
# a canary must fail loudly instead: a checkout under a hostile path would
# otherwise render valid-JSON configs whose hooks never fire, burning live
# turns to report a false contract breakage.
canary_check_hooks_path() {
  local dir="$1"
  case "$dir" in
    *[\ \&\#\"\\]*)
      printf 'canary: hooks dir path %s contains characters unsafe for shell-form hook commands (space, &, #, ", \\); move the checkout to a plain path\n' "$dir" >&2
      return 1
      ;;
  esac
  return 0
}

# canary_findings_header <out-file> <harness> <version> <date>
# Writes the standard findings.md header (truncating the file).
canary_findings_header() {
  local out="$1" harness="$2" version="$3" date="$4"
  {
    printf '# Canary findings: %s\n\n' "$harness"
    printf -- '- Harness: `%s`\n' "$harness"
    printf -- '- Version: `%s`\n' "$version"
    printf -- '- Run (UTC): %s\n' "$date"
    printf '\n'
  } >"$out"
}

# canary_record_version <last-tested-json> <harness> <version> <last-run> <results-rel>
# Merge-updates hack/canary/last-tested.json with this harness's latest run.
# Uses jq when present; otherwise writes a single-harness file (best effort).
canary_record_version() {
  local file="$1" harness="$2" version="$3" last_run="$4" results_rel="$5"
  if canary_have jq; then
    local tmp
    tmp="$(mktemp "${TMPDIR:-/tmp}/canary-last-tested.XXXXXX")"
    local base='{}'
    [ -f "$file" ] && base="$(cat "$file")"
    if printf '%s' "$base" | jq \
      --arg h "$harness" \
      --arg v "$version" \
      --arg r "$last_run" \
      --arg p "$results_rel" \
      '. + {($h): {version: $v, last_run: $r, results: $p}}' \
      >"$tmp" 2>/dev/null; then
      mv "$tmp" "$file"
    else
      # A silent no-op here would let a corrupted file go permanently stale
      # while every probe still exits 0 — the version-change trigger the
      # README describes would quietly stop working.
      rm -f "$tmp"
      printf 'warning: could not merge into %s (existing content unparseable?); file left untouched\n' "$file" >&2
    fi
  else
    # No jq: write just this harness. Loses other harnesses if present, so warn.
    if [ -f "$file" ]; then
      printf 'warning: jq missing; not merging existing %s\n' "$file" >&2
    fi
    cat >"$file" <<EOF
{
  "$harness": {
    "version": "$version",
    "last_run": "$last_run",
    "results": "$results_rel"
  }
}
EOF
  fi
}

# canary_scratch_git <git args...> — run git against a SCRATCH repo (pass -C <dir>)
# under a controlled environment. A maintainer may run a canary from inside a git
# hook or with GIT_DIR, GIT_WORK_TREE, GIT_INDEX_FILE, GIT_CONFIG_* or
# GIT_CEILING_DIRECTORIES exported, and plain `git init` / `git commit` there would
# route to (or be configured by) a REAL repository. Here the environment is cleared
# down to a minimal PATH, no HOME, no system or global config, a fixed identity,
# and hooks, signing and the default branch are pinned.
canary_scratch_git() {
  local git_bin
  git_bin="$(command -v git)" || { printf 'canary: git not found\n' >&2; return 1; }
  env -i \
    "PATH=$(dirname -- "$git_bin"):/usr/bin:/bin:/usr/sbin:/sbin" \
    HOME=/nonexistent \
    GIT_CONFIG_NOSYSTEM=1 \
    GIT_CONFIG_GLOBAL=/dev/null \
    GIT_AUTHOR_NAME="Canary Scratch" GIT_AUTHOR_EMAIL="canary@example.invalid" \
    GIT_COMMITTER_NAME="Canary Scratch" GIT_COMMITTER_EMAIL="canary@example.invalid" \
    "$git_bin" -c core.hooksPath=/dev/null -c commit.gpgsign=false -c init.defaultBranch=main "$@"
}

# canary_without_git_env <command...> — run a command with every GIT_* variable of
# the caller's environment removed (for tools that shell out to git themselves,
# such as `go build` stamping version control, where a full env -i would also drop
# HOME and the toolchain's own variables).
canary_without_git_env() {
  local args=() v
  while IFS= read -r v; do
    args+=(-u "$v")
  done < <(compgen -e | grep '^GIT_' || true)
  env ${args[@]+"${args[@]}"} "$@"
}

# canary_in_git_worktree <dir> — true (0) when <dir>, symlinks resolved, is inside
# a git work tree, or when that cannot be told; false (1) only when it provably is
# not. <dir> need not exist yet: the nearest existing ancestor is checked. Two
# independent tests, either one is enough: a `.git` entry (directory or gitfile)
# in the dir or any ancestor, and git's own answer under a controlled environment
# (canary_scratch_git, so a caller's GIT_DIR cannot steer it). Used by the
# identity scripts to keep raw captures (hook payloads, rollout line 1) out of
# anything that can be committed.
canary_in_git_worktree() {
  local probe="$1" dir out rc
  while [ ! -d "$probe" ]; do
    case "$probe" in
      /|.|'') return 0 ;;
    esac
    probe="$(dirname -- "$probe")"
  done
  dir="$(CDPATH= cd -- "$probe" 2>/dev/null && pwd -P)" || return 0
  probe="$dir"
  while :; do
    [ -e "$probe/.git" ] && return 0
    [ "$probe" = / ] && break
    probe="$(dirname -- "$probe")"
  done
  if canary_have git; then
    out="$(canary_scratch_git -C "$dir" rev-parse --is-inside-work-tree 2>&1)"
    rc=$?
    if [ "$rc" -eq 0 ]; then
      [ "$out" = "false" ] && return 1
      return 0
    fi
    # Exit 128 with git's "not a git repository" is the clean answer "outside";
    # any other failure (dubious ownership, unreadable) fails closed.
    case "$out" in
      *"not a git repository"*) return 1 ;;
      *) return 0 ;;
    esac
  fi
  return 1
}

# canary_require_outside_git <dir> <label> — die-style guard: print an error on
# stderr and return 1 when <dir> is (or may be) inside a git work tree.
canary_require_outside_git() {
  if canary_in_git_worktree "$1"; then
    printf 'canary: %s %s is inside a git work tree (or cannot be shown to be outside one); raw captures never go there. Pick a plain directory.\n' "$2" "$1" >&2
    return 1
  fi
  return 0
}

# canary_safe_component <value> <what> — return 1 (message on stderr) unless <value>
# is ONE path component from a conservative charset: A-Za-z0-9._- only (no "/",
# no ".." anywhere), not starting with "." (so never "." or ".." or a hidden dir)
# or "-" (never an option). Labels, arms and surfaces become dir names under
# --out: this keeps every one of them inside it. The charset is spelled out, not
# a range, so a locale's collation cannot widen it.
canary_safe_component() {
  case "$1" in
    ''|.*|-*|*..*|*[!abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789._-]*)
      printf 'canary: %s %s must be one path component of A-Za-z0-9._- (no "/", no "..", not starting with "." or "-")\n' "$2" "$1" >&2
      return 1
      ;;
  esac
  return 0
}

# canary_no_dotdot <path> <what> — return 1 (message on stderr) when <path> has a
# ".." component anywhere: --out and --project must not climb out of where they
# claim to be.
canary_no_dotdot() {
  case "/$1/" in
    */../*)
      printf 'canary: %s %s has a ".." component; give the path without it\n' "$2" "$1" >&2
      return 1
      ;;
  esac
  return 0
}

# canary_check_capture_dir <out-dir> <name> <what> — return 1 (message on stderr)
# unless <out-dir>/<name> may become a capture dir: <name> is one safe path
# component, the path is not a symlink, and it does not exist or is an EMPTY
# directory. The loggers append, so a non-empty dir would mix this run with an
# earlier one. <out-dir> itself may hold any number of other captures. Creates
# nothing.
canary_check_capture_dir() {
  local out="$1" name="$2" what="$3" d
  canary_safe_component "$name" "$what" || return 1
  d="$out/$name"
  if [ -L "$d" ]; then
    printf 'canary: %s %s is a symbolic link; a capture dir is a real directory\n' "$what" "$d" >&2
    return 1
  fi
  if [ -e "$d" ]; then
    if [ ! -d "$d" ]; then
      printf 'canary: %s %s exists and is not a directory\n' "$what" "$d" >&2
      return 1
    fi
    if [ -n "$(ls -A -- "$d" 2>/dev/null)" ]; then
      printf 'canary: %s %s already holds files; a capture dir must be new or empty (the logger appends, so a reused dir mixes runs). Pick another name or another --out\n' "$what" "$d" >&2
      return 1
    fi
  fi
  return 0
}

# canary_make_capture_dir <out-dir> <name> <what> — create <out-dir>/<name> as a
# capture dir (canary_check_capture_dir first), private (0700), and recheck the
# created path: it must resolve to itself (no symlink anywhere on it) and lie
# outside every git work tree. On a failed recheck a dir this call created is
# removed again. Prints the path on stdout (nothing else), so call it as
# d="$(canary_make_capture_dir ...)" || exit 1.
canary_make_capture_dir() {
  local out="$1" name="$2" what="$3" d real created=0
  canary_check_capture_dir "$out" "$name" "$what" || return 1
  d="$out/$name"
  [ -e "$d" ] || created=1
  mkdir -p -- "$d" || { printf 'canary: cannot create %s\n' "$d" >&2; return 1; }
  real="$(CDPATH= cd -- "$d" 2>/dev/null && pwd -P)"
  if [ "$real" != "$d" ]; then
    printf 'canary: %s %s resolves to %s; a capture dir must not be reached through a symlink\n' "$what" "$d" "${real:-nowhere}" >&2
    [ "$created" = 1 ] && rmdir -- "$d" 2>/dev/null
    return 1
  fi
  if ! canary_require_outside_git "$real" "$what"; then
    [ "$created" = 1 ] && rmdir -- "$d" 2>/dev/null
    return 1
  fi
  chmod 700 "$d" 2>/dev/null || true
  printf '%s' "$d"
}

# canary_plain_target <path> <what> — return 1 (message on stderr) when <path> is
# a symlink or exists and is not a regular file: a summary file the scripts are
# about to write must not lead anywhere else (a link into a checkout).
canary_plain_target() {
  if [ -L "$1" ] || { [ -e "$1" ] && [ ! -f "$1" ]; }; then
    printf 'canary: %s %s is a symlink or not a regular file; refusing to write through it\n' "$2" "$1" >&2
    return 1
  fi
  return 0
}

# canary_payload_files <capture-dir> <Event> — the payload.<Event>.<n>.<pid>.json
# files of one event, one path per line, sorted numerically by <n> and then pid.
# Only names of exactly that shape count. The logger numbers a firing by counting
# the files already there, so concurrent firings can share an <n>, and a plain
# glob (lexicographic: 10 before 2) is not firing order either.
canary_payload_files() {
  local dir="$1" ev="$2" f b tab
  tab="$(printf '\t')"
  for f in "$dir"/payload."$ev".*.json; do
    [ -f "$f" ] || continue
    b="${f##*/}"; b="${b#payload."$ev".}"; b="${b%.json}"
    case "$b" in
      ''|*[!0-9.]*|.*|*.|*.*.*) continue ;;
      *.*) : ;;
      *) continue ;;
    esac
    printf '%s\t%s\t%s\n' "${b%%.*}" "${b#*.}" "$f"
  done | LC_ALL=C sort -t "$tab" -k1,1n -k2,2n | cut -f3-
}

# canary_nth_payload <capture-dir> <Event> <k> — the k-th (1-based) file of
# canary_payload_files, or nothing. The summarizers attach the k-th fired.log line
# of an event to the k-th payload file of that event: by count, not by <n>.
canary_nth_payload() {
  canary_payload_files "$1" "$2" | sed -n "${3}p"
}

# canary_attach_warnings <capture-dir> — print a WARNING line for each event whose
# fired.log line count differs from its payload file count, and for each repeated
# <Event>.<n> (two firings that shared a counter value: attachment by count still
# pairs them, but not by name). Prints nothing when every event pairs cleanly.
canary_attach_warnings() {
  local dir="$1" log ev fired files dup f b
  log="$dir/fired.log"
  [ -f "$log" ] || return 0
  {
    awk 'NF >= 2 { print $2 }' "$log"
    for f in "$dir"/payload.*.json; do
      [ -f "$f" ] || continue
      b="${f##*/payload.}"; b="${b%.json}"
      case "$b" in
        *.*.*) b="${b%.*}"; printf '%s\n' "${b%.*}" ;;
      esac
    done
  } | sort -u | while read -r ev; do
    fired="$(awk -v e="$ev" 'NF >= 2 && $2 == e { c++ } END { print c + 0 }' "$log")"
    files="$(canary_payload_files "$dir" "$ev" | wc -l | tr -d ' ')"
    if [ "$fired" != "$files" ]; then
      printf '  !! WARNING %s: fired.log has %s line(s) but %s payload file(s); attachment is by count, so the pairing is incomplete or unsure\n' "$ev" "$fired" "$files"
    fi
    dup="$(canary_payload_files "$dir" "$ev" | sed -E 's#^.*\.([0-9]+)\.[0-9]+\.json$#\1#' | sort -n | uniq -d | tr '\n' ' ' | sed 's/ $//')"
    if [ -n "$dup" ]; then
      printf '  !! WARNING %s: the counter value(s) %s appear in more than one payload file (concurrent firings); attachment is by order of <n> then pid, not by name\n' "$ev" "$dup"
    fi
  done
}
