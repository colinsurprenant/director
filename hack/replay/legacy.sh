#!/usr/bin/env bash
# legacy.sh — the legacy replay: does a new director binary read every existing
# log exactly as the old one does?
#
# Usage:
#   hack/replay/legacy.sh <hub> <old-binary> <new-binary>
#
#   <hub>          a Director hub directory (it must hold projects/). It is only
#                  read: its projects/ tree is copied once and never written.
#   <old-binary>   a director binary built from commit b41c438 (extract the
#                  commit with `git archive b41c438` into a temp dir and build
#                  there; not the installed `director`).
#   <new-binary>   the build under test.
#
# Both binaries run, one after the other, against ONE temp hub, so every path
# that appears in an output (the manifest records the log path) is the same.
# Their HOME and DIRECTOR_HUB point into temp dirs; nothing here touches the
# hub you name beyond reading projects/.
#
# Per project (every projects/<key>/ that holds a log.ndjson): `render`,
# `render --json`, `show --json` on every handoff, `brief --project <key>`, and
# the manifest `render` writes. Once per hub: `brief`. Exit code and stderr of
# every command are compared too. The OLD binary is the oracle: if it exits
# non-zero or prints nothing on any command, the replay fails and names that
# command and its project, instead of comparing two identical failures.
#
# `render` writes its manifest under <hub>/health/ and exits 0 even when that
# write fails, so the script gives each pass an empty, writable health/ and moves
# it aside afterwards, fails if a manifest is missing after a pass (no stale file
# can stand in), and fails on any `render: manifest:` line on stderr. A binary
# that writes anywhere else in the temp hub fails the replay.
#
# Exit codes:
#   0  no difference (for this work order's permitted deltas: none)
#   1  a difference, a missing manifest, a write outside health/, or any
#      operational error
#   2  usage
#
# Permitted deltas: after the schema-2 read side (WO1) there are none, and this
# script asserts that. A later work order that changes a rendered line on
# purpose adds its allowed lines here as explicit assertions; it does not
# normalize the diff away.

set -euo pipefail
unset CDPATH

usage() {
	echo "usage: $0 <hub> <old-binary> <new-binary>" >&2
	exit 2
}

die() {
	echo "legacy.sh: $*" >&2
	exit 1
}

[ "$#" -eq 3 ] || usage

# Resolve each operand to an absolute path with symlinks followed: the hub's and
# the binaries' identities are what the replay acts on.
abs_dir() {
	CDPATH='' cd -P -- "$1" 2>/dev/null && pwd -P
}
abs_file() {
	local dir base
	dir=$(CDPATH='' cd -P -- "$(dirname -- "$1")" 2>/dev/null && pwd -P) || return 1
	base=$(basename -- "$1")
	printf '%s/%s\n' "$dir" "$base"
}

hub_in=$(abs_dir "$1") || die "hub '$1' is not a directory"
[ -d "$hub_in/projects" ] || die "hub '$hub_in' has no projects/ directory"
old_bin=$(abs_file "$2") || die "old binary '$2' not found"
new_bin=$(abs_file "$3") || die "new binary '$3' not found"
[ -f "$old_bin" ] && [ -x "$old_bin" ] || die "old binary '$old_bin' is not an executable file"
[ -f "$new_bin" ] && [ -x "$new_bin" ] || die "new binary '$new_bin' is not an executable file"
if cmp -s -- "$old_bin" "$new_bin"; then
	die "the old and new binaries are byte-identical: the replay would prove nothing"
fi

work=$(mktemp -d "${TMPDIR:-/tmp}/director-legacy.XXXXXX") || die "cannot create a temp dir"
# shellcheck disable=SC2329 # runs from the EXIT trap
cleanup() {
	chmod -R -- u+w "$work" 2>/dev/null || true
	rm -rf -- "$work"
}
trap cleanup EXIT
trap 'exit 1' INT TERM HUP PIPE

hub="$work/hub"
out="$work/out"
home="$work/home"
cwd="$work/cwd"
mkdir -- "$hub" "$out" "$home" "$cwd"

# A dangling symlink has no identity to resolve and no content to replay: say so
# instead of letting cp fail halfway or skip it.
dangling=$(find "$hub_in/projects" -type l ! -exec test -e {} \; -print 2>/dev/null | head -n 1 || true)
[ -z "$dangling" ] || die "dangling symlink in the hub's projects/ tree: $dangling"

# Copy once, following symlinks (a binary reads the content behind a link), then
# make the whole tree read-only so no command can alter an input.
cp -R -L -- "$hub_in/projects" "$hub/projects" || die "cannot copy $hub_in/projects"
chmod -R -- a-w "$hub/projects"

keys=()
for d in "$hub/projects"/*/; do
	d=${d%/}
	[ -f "$d/log.ndjson" ] || continue
	keys+=("${d##*/}")
done
[ "${#keys[@]}" -gt 0 ] || die "no project under $hub_in/projects holds a log.ndjson"

# tree_sum fingerprints the copied tree (every path and every byte), so a binary
# that altered an input is caught even where the read-only bit is not enforced
# (running as root).
tree_sum() {
	(cd -- "$hub/projects" && find . -type f | LC_ALL=C sort | while IFS= read -r f; do
		cksum -- "$f"
	done)
}
before_sum=$(tree_sum)

# Handoff ids per project, computed once into $work/ids/<key>. The writer's field
# order puts id first and type third; the strict pattern is cross-checked against
# a loose count of handoff lines, so a hand-edited line the strict pattern misses
# is an error rather than a silent gap in the replay.
mkdir -- "$work/ids"
for key in "${keys[@]}"; do
	log="$hub/projects/$key/log.ndjson"
	strict_lines=$(grep -c -E '^\{"id":"[0-9A-Za-z]{26}","schema_version":[0-9]+,"type":"handoff"' "$log" || true)
	loose_lines=$(grep -c '"type":"handoff"' "$log" || true)
	[ "$strict_lines" = "$loose_lines" ] ||
		die "$log: $((loose_lines - strict_lines)) handoff line(s) lack the writer's field order; the replay would skip them"
	sed -n -E 's/^\{"id":"([0-9A-Za-z]{26})","schema_version":[0-9]+,"type":"handoff".*/\1/p' "$log" |
		LC_ALL=C sort -u >"$work/ids/$key"
done

# run_cmd <pass-dir> <name> <binary> args... — one command, its stdout, stderr and
# exit code saved under <name>. The environment is cleared down to what the read
# verbs need, so nothing exported in the caller's shell reaches the binary.
run_cmd() {
	local dir=$1 name=$2 bin=$3 rc=0
	shift 3
	(cd -- "$cwd" && env -i PATH="$PATH" HOME="$home" DIRECTOR_HUB="$hub" TZ=UTC LC_ALL=C \
		"$bin" "$@") >"$dir/$name.out" 2>"$dir/$name.err" || rc=$?
	printf '%s\n' "$rc" >"$dir/$name.rc"
	printf '%s\n' "$*" >"$dir/$name.cmd"
}

# oracle_check <pass-dir> — the OLD binary is the oracle, so it must succeed on
# every command and print something. Without this, two binaries that fail the same
# command the same way (a wrapper, a broken build, a missing project) compare as
# identical and the replay reports zero diffs over nothing. The failing command
# and its project are named.
oracle_check() {
	local dir=$1 rcfile name rc cmd
	for rcfile in "$dir"/*.rc; do
		name=${rcfile##*/}
		name=${name%.rc}
		rc=$(cat -- "$rcfile")
		cmd=$(cat -- "$dir/$name.cmd")
		if [ "$rc" != 0 ]; then
			die "old binary: \`director $cmd\` exited $rc (stderr: $(head -c 200 -- "$dir/$name.err" | tr '\n' ' '))"
		fi
		if [ ! -s "$dir/$name.out" ]; then
			die "old binary: \`director $cmd\` printed empty stdout"
		fi
	done
}

pass() {
	local which=$1 bin=$2
	local dir="$out/$which"
	mkdir -- "$dir"
	mkdir -- "$hub/health"

	local key id n=0
	for key in "${keys[@]}"; do
		case $key in
		-*) die "project key '$key' starts with '-'" ;;
		esac
		run_cmd "$dir" "render.$key" "$bin" render --project="$key"
		run_cmd "$dir" "render-json.$key" "$bin" render --json --project="$key"
		run_cmd "$dir" "brief.$key" "$bin" brief --project="$key"
		while IFS= read -r id; do
			[ -n "$id" ] || continue
			run_cmd "$dir" "show-json.$key.$id" "$bin" show --json --project="$key" -- "$id"
			n=$((n + 1))
		done <"$work/ids/$key"
	done
	run_cmd "$dir" "brief.fleet" "$bin" brief
	[ "$which" != old ] || oracle_check "$dir"

	# No manifest may be missing, and none may have failed to write.
	for key in "${keys[@]}"; do
		[ -f "$hub/health/render-manifest.$key.json" ] ||
			die "$which binary: no manifest for project '$key' after the pass"
	done
	if grep -l -- 'render: manifest:' "$dir"/*.err >/dev/null 2>&1; then
		die "$which binary: a 'render: manifest:' line on stderr: $(grep -l -- 'render: manifest:' "$dir"/*.err | head -n 1)"
	fi

	# The temp hub may hold projects/ and this pass's health/, and nothing else.
	local entry
	for entry in "$hub"/* "$hub"/.[!.]* "$hub"/..?*; do
		[ -e "$entry" ] || [ -L "$entry" ] || continue
		case ${entry##*/} in
		projects | health) ;;
		*) die "$which binary wrote outside health/ in the temp hub: ${entry##*/}" ;;
		esac
	done

	[ "$(tree_sum)" = "$before_sum" ] || die "$which binary altered the copied projects/ tree"

	mv -- "$hub/health" "$dir/health"
	echo "$which: ${#keys[@]} projects, $n handoffs shown"
}

echo "hub copy: ${#keys[@]} projects from $hub_in"
pass old "$old_bin"
pass new "$new_bin"

# The replay's verdict: the two passes' files are identical, byte for byte.
if diff -r -- "$out/old" "$out/new" >"$work/diff.txt"; then
	files=$(find "$out/old" -type f | wc -l | tr -d ' ')
	echo "legacy replay: ZERO diffs ($files files compared per binary)"
	exit 0
fi
echo "legacy replay: DIFFERENCES between the old and the new binary" >&2
head -n 60 -- "$work/diff.txt" >&2
total=$(wc -l <"$work/diff.txt" | tr -d ' ')
[ "$total" -le 60 ] || echo "... ($total diff lines in all; the first 60 shown)" >&2
exit 1
