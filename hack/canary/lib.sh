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
# component and NOTHING exists at <out-dir>/<name>: not a directory (empty or not,
# readable or not: an unreadable one reads as empty, so it cannot be told apart from
# a fresh one), not a file, not a symlink (dangling or not). The loggers append, so a
# reused dir would mix this run with an earlier one. <out-dir> itself may hold any
# number of other captures. Creates nothing; canary_make_capture_dir is what
# reserves the name.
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
    else
      printf 'canary: %s %s already exists; a capture dir must be created by the run that uses it, empty or not (the logger appends, so a reused dir mixes runs). Pick another name or another --out\n' "$what" "$d" >&2
    fi
    return 1
  fi
  return 0
}

# canary_make_capture_dir <out-dir> <name> <what> — reserve <out-dir>/<name> as a
# capture dir (canary_check_capture_dir first) with ONE atomic mkdir, private (0700):
# of two runs that pass the check at the same moment, exactly one creates it and the
# other is refused. <out-dir> must exist (the scripts make it, and check it outside
# git, first). The created path is then rechecked: it must resolve to itself (no
# symlink anywhere on it) and lie outside every git work tree; on a failed recheck
# the dir this call created is removed again. Prints the path on stdout (nothing
# else), so call it as d="$(canary_make_capture_dir ...)" || exit 1 when the path is
# wanted.
canary_make_capture_dir() {
  local out="$1" name="$2" what="$3" d real
  canary_check_capture_dir "$out" "$name" "$what" || return 1
  d="$out/$name"
  if ! mkdir -m 700 -- "$d" 2>/dev/null; then
    if [ -e "$d" ] || [ -L "$d" ]; then
      printf 'canary: %s %s already exists (another run reserved it first); pick another name or another --out\n' "$what" "$d" >&2
    else
      printf 'canary: cannot create %s\n' "$d" >&2
    fi
    return 1
  fi
  real="$(CDPATH= cd -- "$d" 2>/dev/null && pwd -P)"
  if [ "$real" != "$d" ]; then
    printf 'canary: %s %s resolves to %s; a capture dir must not be reached through a symlink\n' "$what" "$d" "${real:-nowhere}" >&2
    rmdir -- "$d" 2>/dev/null
    return 1
  fi
  if ! canary_require_outside_git "$real" "$what"; then
    rmdir -- "$d" 2>/dev/null
    return 1
  fi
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


# --- fired.log attachment ------------------------------------------------------
# The claude-code and codex loggers append one line per firing BEFORE they write its
# payload:
#   fired.log                         "<ISO-UTC-seconds> <Event> <pid>"  (line order is firing order)
#   payload.<Event>.<n>.<pid>.json    the payload of that firing
# <pid> is the logger process: the third field of the line and the last number in the
# payload's name, so a line is attached to its payload BY NAME (event and pid), never
# by counting: concurrent firings of one event can take the file counter in the
# opposite order to their log lines, and the <n> of a payload says nothing about
# which line is its own. A line with only two fields (a capture from before the pid
# was added) falls back to counting: the k-th such line of an event takes the k-th
# payload file of that event that no line names, sorted by <n> and then pid, with a
# warning. Only identity captures are read this way; the probes read just the second
# field (canary_fired_summary) and are the same for both line forms.
#
# canary__attach <capture-dir> rows|warn: the attachment table, or its warnings.
# rows: one line per fired.log line, in log order, tab-separated:
#   <seq> <ts> <Event> <k> <payload path, empty when the line has none>
# (<k>: this is the k-th line of its event). The path is last so an empty one does
# not disturb the tab splitting of `IFS=<tab> read`.
CANARY_ATTACH_AWK='
BEGIN { FS = "\t" }
$1 == "X" { nx++; xname[nx] = $2; next }
$1 == "P" {
  ev = $2; np[ev]++; k = np[ev]
  ppath[ev, k] = $5; pn[ev, k] = $3; ppid[ev, k] = $4
  key = ev SUBSEP $4; gc[key]++; gp[key, gc[key]] = $5
  if (!(ev in pseen)) { pseen[ev] = 1; pev[++npev] = ev }
  next
}
$1 == "L" { nl++; lseq[nl] = $2; lts[nl] = $3; lev[nl] = $4; lpid[nl] = $5; next }
function base(p) { sub(/^.*\//, "", p); return p }
END {
  for (i = 1; i <= nl; i++) if (!(lev[i] in oseen)) { oseen[lev[i]] = 1; order[++no] = lev[i] }
  for (i = 1; i <= npev; i++) if (!(pev[i] in oseen)) { oseen[pev[i]] = 1; order[++no] = pev[i] }
  for (i = 1; i <= nl; i++) {
    e = lev[i]; kfire[i] = ++fc[e]
    if (lpid[i] != "-") {
      key = e SUBSEP lpid[i]; lc[key]++
      if (lc[key] <= gc[key]) { att[i] = gp[key, lc[key]]; used[att[i]] = 1 }
      else att[i] = ""
    } else {
      nof[e]++; fbl[e, nof[e]] = i
    }
  }
  for (oi = 1; oi <= no; oi++) {
    e = order[oi]
    if (nof[e] > 0) {
      m = 0
      for (k = 1; k <= np[e]; k++) if (lc[e SUBSEP ppid[e, k]] == 0) { m++; elig[e, m] = ppath[e, k]; en[e, m] = pn[e, k] }
      for (j = 1; j <= nof[e]; j++) {
        i = fbl[e, j]
        if (j <= m) { att[i] = elig[e, j]; used[att[i]] = 1 } else att[i] = ""
      }
      fbm[e] = m
    }
  }
  if (mode == "rows") {
    for (i = 1; i <= nl; i++) printf "%d\t%s\t%s\t%d\t%s\n", lseq[i], lts[i], lev[i], kfire[i], att[i]
    exit
  }
  for (i = 1; i <= nx; i++)
    printf "  !! WARNING payload file %s does not have the <Event>.<n>.<pid> name the logger writes; it cannot be attached\n", xname[i]
  for (oi = 1; oi <= no; oi++) {
    e = order[oi]
    # a pid repeated within one event: two lines, or two payload files, of one pid
    for (k = 1; k <= np[e]; k++) {
      p = ppid[e, k]; key = e SUBSEP p
      if (!(key in rep) && (lc[key] > 1 || gc[key] > 1)) {
        rep[key] = 1
        printf "  !! WARNING %s: pid %s is repeated within this event (%d fired.log line(s), %d payload file(s)); the lines of that pid attach to its payload files in <n> order, so the pairing is unsure\n", e, p, lc[key], gc[key]
      }
    }
    for (i = 1; i <= nl; i++) if (lev[i] == e && lpid[i] != "-") {
      key = e SUBSEP lpid[i]
      if (lc[key] > 1 && !(key in rep)) {
        rep[key] = 1
        printf "  !! WARNING %s: pid %s is repeated within this event (%d fired.log line(s), %d payload file(s)); the lines of that pid attach to its payload files in <n> order, so the pairing is unsure\n", e, lpid[i], lc[key], gc[key]
      }
      if (lc[key] > gc[key] && !(key in missw)) {
        missw[key] = 1
        printf "  !! WARNING %s: fired.log names pid %s %d time(s) but %d payload file(s) carry that pid (the payload was not written, or the name was changed)\n", e, lpid[i], lc[key], gc[key]
      }
    }
    if (nof[e] > 0) {
      printf "  !! WARNING %s: %d fired.log line(s) carry no pid (a capture from before the logger wrote one, or a malformed line); attachment for them is by count over the payload files no line names, by <n> then pid, so the pairing is a best reading\n", e, nof[e]
      if (nof[e] != fbm[e])
        printf "  !! WARNING %s: fired.log has %d line(s) without a pid but %d payload file(s) no line names; attachment is by count, so the pairing is incomplete or unsure\n", e, nof[e], fbm[e]
      dups = ""
      for (j = 1; j <= fbm[e]; j++) cn[e, en[e, j]]++
      for (j = 1; j <= fbm[e]; j++) if (cn[e, en[e, j]] > 1 && !((e, en[e, j]) in cnw)) { cnw[e, en[e, j]] = 1; dups = dups (dups == "" ? "" : " ") en[e, j] }
      if (dups != "")
        printf "  !! WARNING %s: the counter value(s) %s appear in more than one payload file (concurrent firings); attachment is by order of <n> then pid, not by name\n", e, dups
    }
    for (k = 1; k <= np[e]; k++) if (!(ppath[e, k] in used))
      printf "  !! WARNING %s: payload file %s is named by no fired.log line (an orphan: a firing whose line is missing, or a payload from another run)\n", e, base(ppath[e, k])
  }
}'

canary__attach() {
  local dir="$1" mode="$2" tab f b ev n pid rest
  [ -f "$dir/fired.log" ] || return 0
  tab="$(printf '\t')"
  {
    for f in "$dir"/payload.*.json; do
      [ -f "$f" ] || continue
      b="${f##*/payload.}"; b="${b%.json}"
      case "$b" in
        *.*.*) : ;;
        *) printf 'X\t%s\n' "${f##*/}"; continue ;;
      esac
      pid="${b##*.}"; rest="${b%.*}"; n="${rest##*.}"; ev="${rest%.*}"
      case "$n$pid" in
        ''|*[!0-9]*) printf 'X\t%s\n' "${f##*/}"; continue ;;
      esac
      case "$n" in '') printf 'X\t%s\n' "${f##*/}"; continue ;; esac
      case "$ev" in ''|*[!A-Za-z0-9._-]*) printf 'X\t%s\n' "${f##*/}"; continue ;; esac
      printf 'P\t%s\t%s\t%s\t%s\n' "$ev" "$n" "$pid" "$f"
    done | LC_ALL=C sort -t "$tab" -k1,1 -k2,2 -k3,3n -k4,4n
    awk 'NF >= 2 { n++; p = ($3 ~ /^[0-9]+$/) ? $3 : "-"; printf "L\t%d\t%s\t%s\t%s\n", n, $1, $2, p }' "$dir/fired.log"
  } | awk -v mode="$mode" "$CANARY_ATTACH_AWK"
}

# canary_firings <capture-dir> — the rows of canary__attach, for the summarizers:
#   while IFS="$(printf '\t')" read -r seq ts ev k p; do ... done < <(canary_firings "$d")
canary_firings() { canary__attach "$1" rows; }

# canary_attach_warnings <capture-dir> — a WARNING line for: a pid repeated within one
# event, a fired.log line whose pid has no payload file, a payload file no line names
# (an orphan), a payload name the logger does not write, and, for two-field lines
# (older captures), the fallback to counting and what is unsure about it. Prints
# nothing when every line is attached by name.
canary_attach_warnings() { canary__attach "$1" warn; }

# canary_firing_payload <capture-dir> <Event> <k> — the payload file attached to the
# k-th (1-based) fired.log line of <Event>, or nothing: the first SessionStart is the
# payload of the first SessionStart LINE, not of the lowest-numbered file.
canary_firing_payload() {
  canary_firings "$1" | awk -F'\t' -v e="$2" -v k="$3" '$3 == e && $4 == k && !done { print $5; done = 1 }'
}

# --- a portable cap ----------------------------------------------------------------
# canary_run_capped <seconds> <cmd...> — run <cmd> under a hard cap without timeout or
# gtimeout (stock macOS has neither). <cmd> runs in its own process group (job control
# in a subshell); a background watchdog sends TERM to the whole group at the cap (KILL
# 2 s later if anything is left) and the function returns 124. Otherwise it returns
# <cmd>'s own status. stdin, stdout and stderr are the caller's; the watchdog's own are
# closed, so a sleep it leaves behind cannot hold a pipe (a $(...) capture) open. A
# signal to the caller (INT, TERM, HUP) takes the group down too. <cmd> may be a shell
# function. The cap is a count of whole seconds.
canary_run_capped() {
  local secs="$1"
  shift
  case "$secs" in ''|*[!0-9]*) printf 'canary: cap %s is not a number of seconds\n' "$secs" >&2; return 2 ;; esac
  (
    set -m
    "$@" &
    cpid=$!
    (
      fired=0 sp=""
      trap 'kill "$sp" 2>/dev/null; [ "$fired" = 1 ] && exit 124; exit 0' USR1
      sleep "$secs" &
      sp=$!
      wait "$sp"
      fired=1
      kill -s TERM -- "-$cpid" 2>/dev/null
      sleep 2 &
      sp=$!
      wait "$sp"
      kill -s KILL -- "-$cpid" 2>/dev/null
      exit 124
    ) >/dev/null 2>&1 </dev/null &
    wdpid=$!
    trap 'kill -s TERM -- "-$cpid" 2>/dev/null; kill -s USR1 "$wdpid" 2>/dev/null; exit 130' INT TERM HUP
    wait "$cpid" 2>/dev/null
    crc=$?
    kill -s USR1 "$wdpid" 2>/dev/null
    wait "$wdpid" 2>/dev/null
    wrc=$?
    [ "$wrc" = 124 ] && exit 124
    exit "$crc"
  )
}
