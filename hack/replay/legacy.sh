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
# Per project (EVERY directory under projects/, dot-prefixed ones and ones with
# no log yet included): `render`, `render --json`, `show --json` on every
# handoff, `brief --project <key>`, and the manifest `render` writes. Once per
# hub: `brief`. Exit code and stderr of every command are compared too. The OLD
# binary is the oracle: if it exits non-zero or prints nothing on any command,
# the replay fails and names that command and its project, instead of comparing
# two identical failures.
#
# The replay must never check less than it reports, so every input is discovered
# by a method that cannot skip one, and every output is named so that no input
# can alias another:
#   - projects are the directories under projects/, found with find (a glob skips
#     dot-prefixed names); after each pass the number of project directories that
#     were compared must equal the number under projects/, and each must hold its
#     three project commands;
#   - handoffs come from a JSON parse of every log line (hack/replay/handoffids,
#     built from source with the Go toolchain), not from a text match, so
#     `"type": "handoff"`, reordered keys and the like are found; ids are
#     canonicalized the way `show` does (a handoff `show` could never reach fails
#     the replay); after each project, every log line that parses as a handoff
#     must have a saved show, and no show may exist for an id the log does not
#     hold;
#   - `show <id>` prints only the FIRST log line that carries an id, so an id on
#     more than one line (a note X, then a handoff X) cannot be covered by it:
#     every such id, of any type, is named in a REUSED IDS list, its handoffs are
#     not counted as shown and are left out of the coverage assertion, and the
#     final line says how many there are. `show` still runs on them and old and
#     new are still compared (exit code, stdout, stderr), but the old binary may
#     fail on one (when the first line with the id is a type the fold does not
#     project, `show --json` exits 1), so a reused id is exempt from the old-binary
#     success check. A reused id never fails the replay (the fold tests cover
#     reused-id folding); it only refuses to claim coverage it lacks;
#   - outputs live under p/<key>/ for a project and hub/ for the hub-wide brief,
#     so a project named like a hub-wide command (`fleet`) keeps its own files.
#
# `render` and `render --json` write the SAME manifest path,
# <hub>/health/render-manifest.<key>.json, and exit 0 even when that write fails.
# So each pass starts with an empty, writable health/, and each of the two render
# commands has its manifest checked and moved into the project's output
# (manifest.render.json, manifest.render-json.json) before the next command runs:
# a missing write in either mode fails the replay (no stale file can stand in),
# and old and new are compared per command. The script also fails on any
# `render: manifest:` line on stderr, and on a binary that writes anywhere else in
# the temp hub.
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

# The script's own directory, symlinks resolved, where the helper's source is.
self=${BASH_SOURCE[0]}
while [ -L "$self" ]; do
	target=$(readlink -- "$self")
	case $target in
	/*) self=$target ;;
	*) self=$(dirname -- "$self")/$target ;;
	esac
done
script_dir=$(abs_dir "$(dirname -- "$self")") || die "cannot resolve the script's directory"
[ -f "$script_dir/handoffids/main.go" ] || die "the helper source $script_dir/handoffids/main.go is missing"
command -v go >/dev/null 2>&1 || die "the go toolchain is needed to build the JSON helper $script_dir/handoffids"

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
mkdir -- "$hub" "$out" "$home" "$cwd" "$work/bin" "$work/ids"

# Built once, here, from source: a parse of every log line, not a text match.
(cd -- "$script_dir/handoffids" && go build -o "$work/bin/handoffids" .) ||
	die "cannot build the JSON helper $script_dir/handoffids"

# A dangling symlink has no identity to resolve and no content to replay: say so
# instead of letting cp fail halfway or skip it.
dangling=$(find "$hub_in/projects" -type l ! -exec test -e {} \; -print 2>/dev/null | head -n 1 || true)
[ -z "$dangling" ] || die "dangling symlink in the hub's projects/ tree: $dangling"

# Copy once, following symlinks (a binary reads the content behind a link), then
# make the whole tree read-only so no command can alter an input.
cp -R -L -- "$hub_in/projects" "$hub/projects" || die "cannot copy $hub_in/projects"
chmod -R -- a-w "$hub/projects"

# Every directory under projects/ is a project, dot-prefixed names included (a
# glob would skip them) and ones with no log.ndjson yet (a missing log is an empty
# log to every verb, and the hub-wide brief lists the directory). find, not a glob;
# NUL-delimited, so no name can split.
find "$hub/projects" -mindepth 1 -maxdepth 1 -type d -print0 | LC_ALL=C sort -z >"$work/projects.0" ||
	die "cannot list the project directories under $hub_in/projects"
keys=()
while IFS= read -r -d '' d; do
	keys+=("${d##*/}")
done <"$work/projects.0"
[ "${#keys[@]}" -gt 0 ] || die "no project directory under $hub_in/projects"
# A key may begin with '-' (the CLI accepts it), and that is safe here: the key
# reaches the binaries only inside one argument (--project=<key>), and reaches
# every other command only inside an absolute path ($hub, $work or $out prefix),
# never as a bare word.
# Anything else in projects/ is not a project: say so rather than skip it unseen.
find "$hub/projects" -mindepth 1 -maxdepth 1 ! -type d -print0 | while IFS= read -r -d '' skipped; do
	echo "not a project directory, not compared: projects/${skipped##*/}"
done

# tree_sum fingerprints the copied tree (every path, directories included, and
# every byte), so a binary that altered an input is caught even where the
# read-only bit is not enforced (running as root).
tree_sum() {
	(cd -- "$hub/projects" && find . -mindepth 1 -print0 | LC_ALL=C sort -z | while IFS= read -r -d '' f; do
		if [ -d "$f" ]; then
			printf 'dir %s\n' "$f"
		else
			cksum -- "$f"
		fi
	done)
}
before_sum=$(tree_sum)

# Handoff lines per project, from a JSON parse of every line of the log, into
# $work/ids/<key>/lines (one "<line number><TAB><canonical id>" per log line that
# parses as a handoff) and, deduped, $work/ids/<key>/ids; the ids carried by more
# than one line, of any type, go to $work/ids/<key>/reused. The helper fails,
# naming the line, on a line that is not JSON, one over the store's length limit,
# or a handoff `show` could never address; any of those ends the replay. A project
# with no log has no lines.
total_lines=0
total_reused=0
total_reused_handoffs=0
reuse_header=0
for key in "${keys[@]}"; do
	mkdir -- "$work/ids/$key"
	log="$hub/projects/$key/log.ndjson"
	if [ -e "$log" ] || [ -L "$log" ]; then
		"$work/bin/handoffids" "$log" "$work/ids/$key" ||
			die "project '$key': the handoff lines of its log cannot be listed (see above)"
	else
		: >"$work/ids/$key/lines"
		: >"$work/ids/$key/reused"
	fi
	cut -f 2 -- "$work/ids/$key/lines" | LC_ALL=C sort -u >"$work/ids/$key/ids"
	total_lines=$((total_lines + $(wc -l <"$work/ids/$key/lines")))
	: >"$work/ids/$key/reused-handoffs" # the reused ids a handoff is among, one per line

	# `show <id>` prints the FIRST line carrying the id. Name every id that is
	# carried by more than one line; its handoffs are not counted as shown.
	while IFS=$'\t' read -r mark reused_id detail; do
		[ -n "$mark" ] || continue
		if [ "$reuse_header" = 0 ]; then
			reuse_header=1
			echo "REUSED IDS: \`director show <id>\` prints only the FIRST log line that carries an id, so a later line with the same id is never shown, and a handoff that shares its id with another line is NOT counted as shown (the fold tests cover reused-id folding):"
		fi
		total_reused=$((total_reused + 1))
		extra=""
		if [ "$mark" = H ]; then
			total_reused_handoffs=$((total_reused_handoffs + 1))
			printf '%s\n' "$reused_id" >>"$work/ids/$key/reused-handoffs"
			extra=" [a handoff is among them: not counted as shown]"
		fi
		printf '  project %s: id %s is carried by %s%s\n' "'$key'" "$reused_id" "$detail" "$extra"
	done <"$work/ids/$key/reused"
done

# run_cmd <pass> <dir> <name> <binary> args... — one command, its stdout, stderr,
# exit code and command line saved as <dir>/<name>.{out,err,rc,cmd}. The
# environment is cleared down to what the read verbs need, so nothing exported in
# the caller's shell reaches the binary. In the old pass the command is checked
# on the spot (oracle_check), unless oracle_exempt is 1 (the `show` of a reused
# id, which the old binary may legitimately fail).
oracle_exempt=0
run_cmd() {
	local which=$1 dir=$2 name=$3 bin=$4 rc=0
	shift 4
	(cd -- "$cwd" && env -i PATH="$PATH" HOME="$home" DIRECTOR_HUB="$hub" TZ=UTC LC_ALL=C \
		"$bin" "$@") >"$dir/$name.out" 2>"$dir/$name.err" || rc=$?
	printf '%s\n' "$rc" >"$dir/$name.rc"
	printf '%s\n' "$*" >"$dir/$name.cmd"
	[ "$which" != old ] || [ "$oracle_exempt" = 1 ] || oracle_check "$dir" "$name"
}

# oracle_check <dir> <name> — the OLD binary is the oracle, so it must succeed on
# every command and print something. Without this, two binaries that fail the same
# command the same way (a wrapper, a broken build, a missing project) compare as
# identical and the replay reports zero diffs over nothing. The failing command
# and its project are named.
oracle_check() {
	local dir=$1 name=$2 rc cmd
	rc=$(cat -- "$dir/$name.rc")
	cmd=$(cat -- "$dir/$name.cmd")
	if [ "$rc" != 0 ]; then
		die "old binary: \`director $cmd\` exited $rc (stderr: $(head -c 200 -- "$dir/$name.err" | tr '\n' ' '))"
	fi
	if [ ! -s "$dir/$name.out" ]; then
		die "old binary: \`director $cmd\` printed empty stdout"
	fi
}

# capture_manifest <pass> <key> <dir> <name> <command line> — render and render
# --json write the same manifest path, so the manifest a render command wrote is
# checked and moved into the project's output right after that command, before the
# next one runs: a command that wrote none fails the replay (nothing stale can
# stand in for it), and the two modes' manifests are compared separately.
capture_manifest() {
	local which=$1 key=$2 dir=$3 name=$4 desc=$5
	local manifest="$hub/health/render-manifest.$key.json"
	[ -f "$manifest" ] || die "$which binary: \`director $desc\` wrote no manifest for project '$key'"
	mv -- "$manifest" "$dir/manifest.$name.json"
}

# Set by pass: what the last pass compared.
pass_projects=0
pass_handoffs=0
pass_reused=0

pass() {
	local which=$1 bin=$2
	local dir="$out/$which"
	# p/<key>/ holds a project's outputs, hub/ the hub-wide brief's: no project key
	# can take the name of a hub-wide output, because every key lives under p/.
	mkdir -- "$dir" "$dir/p" "$dir/hub"
	mkdir -- "$hub/health"

	local key id kdir lineno n=0 shown unique reused_k
	for key in "${keys[@]}"; do
		kdir="$dir/p/$key"
		mkdir -- "$kdir"
		run_cmd "$which" "$kdir" render "$bin" render --project="$key"
		capture_manifest "$which" "$key" "$kdir" render "render --project=$key"
		run_cmd "$which" "$kdir" render-json "$bin" render --json --project="$key"
		capture_manifest "$which" "$key" "$kdir" render-json "render --json --project=$key"
		run_cmd "$which" "$kdir" brief "$bin" brief --project="$key"
		while IFS= read -r id; do
			[ -n "$id" ] || continue
			# `show` still runs on a reused id and is still compared old against new,
			# but the old binary need not succeed on it (see oracle_exempt).
			oracle_exempt=0
			if grep -q -x -F -- "$id" "$work/ids/$key/reused-handoffs"; then
				oracle_exempt=1
			fi
			run_cmd "$which" "$kdir" "show-json.$id" "$bin" show --json --project="$key" -- "$id"
			oracle_exempt=0
		done <"$work/ids/$key/ids"

		# Coverage: every log line that parses as a handoff, except those whose id
		# is reused (show cannot be asked for them), has a saved show; and shows ran
		# for exactly the distinct handoff ids, none for an id the log does not hold.
		while IFS=$'\t' read -r lineno id; do
			if grep -q -x -F -- "$id" "$work/ids/$key/reused-handoffs"; then
				continue
			fi
			[ -f "$kdir/show-json.$id.rc" ] ||
				die "$which pass, project '$key': log line $lineno parses as a handoff ($id) but no show was compared"
		done <"$work/ids/$key/lines"
		shown=$(find "$kdir" -mindepth 1 -maxdepth 1 -name 'show-json.*.rc' | wc -l | tr -d ' ')
		unique=$(wc -l <"$work/ids/$key/ids" | tr -d ' ')
		[ "$shown" = "$unique" ] ||
			die "$which pass, project '$key': $shown shows were compared for $unique distinct handoff ids"
		# Only the unambiguous ones count as shown.
		reused_k=$(wc -l <"$work/ids/$key/reused-handoffs" | tr -d ' ')
		n=$((n + shown - reused_k))
	done
	run_cmd "$which" "$dir/hub" brief "$bin" brief

	# Coverage: the compared projects are exactly the project directories, and each
	# was compared in full. Counted from the hub copy and from this pass's outputs,
	# not from the loop above.
	local dirs compared name cmd
	find "$hub/projects" -mindepth 1 -maxdepth 1 -type d -print0 >"$work/listing.0" ||
		die "$which pass: cannot list the project directories"
	dirs=$(tr -cd '\0' <"$work/listing.0" | wc -c | tr -d ' ')
	compared=$(find "$dir/p" -mindepth 1 -maxdepth 1 -type d -print0 | tr -cd '\0' | wc -c | tr -d ' ')
	[ "$compared" = "$dirs" ] ||
		die "$which pass: $compared projects were compared but projects/ holds $dirs directories"
	[ "${#keys[@]}" = "$dirs" ] ||
		die "$which pass: ${#keys[@]} projects were discovered but projects/ holds $dirs directories"
	while IFS= read -r -d '' name; do
		name=${name##*/}
		for cmd in render render-json brief; do
			[ -f "$dir/p/$name/$cmd.rc" ] || die "$which pass: project '$name' has no compared $cmd"
		done
		for cmd in render render-json; do
			[ -f "$dir/p/$name/manifest.$cmd.json" ] || die "$which pass: project '$name' has no manifest from $cmd"
		done
	done <"$work/listing.0"
	[ -f "$dir/hub/brief.rc" ] || die "$which pass: the hub-wide brief was not compared"

	# No manifest write may have failed (each command's manifest was captured above).
	local bad rc=0
	bad=$(grep -rl --include='*.err' -- 'render: manifest:' "$dir") || rc=$?
	case $rc in
	0) die "$which binary: a 'render: manifest:' line on stderr: ${bad%%$'\n'*}" ;;
	1) ;;
	*) die "cannot scan the $which pass's stderr files" ;;
	esac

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
	pass_projects=$dirs
	pass_handoffs=$n
	pass_reused=$total_reused_handoffs
	echo "$which: $dirs projects, $pass_handoffs handoffs shown, $pass_reused reused handoff ids not counted as shown ($total_lines handoff lines in the logs, $total_reused reused ids of any type)"
}

echo "hub copy: ${#keys[@]} projects from $hub_in"
pass old "$old_bin"
pass new "$new_bin"

# The replay's verdict: the two passes' files are identical, byte for byte.
if diff -r -- "$out/old" "$out/new" >"$work/diff.txt"; then
	files=$(find "$out/old" -type f | wc -l | tr -d ' ')
	echo "legacy replay: ZERO diffs ($pass_projects projects, $pass_handoffs handoffs shown, $pass_reused reused handoff ids not counted as shown, $files files compared per binary)"
	exit 0
fi
echo "legacy replay: DIFFERENCES between the old and the new binary" >&2
head -n 60 -- "$work/diff.txt" >&2
total=$(wc -l <"$work/diff.txt" | tr -d ' ')
[ "$total" -le 60 ] || echo "... ($total diff lines in all; the first 60 shown)" >&2
exit 1
