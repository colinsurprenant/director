#!/usr/bin/env bash
# legacy.sh — the legacy replay: does a new director binary read every existing
# log the way the old one does? By default, exactly except for the permitted deltas
# listed below; with --mode zero, with no difference at all.
#
# Usage:
#   hack/replay/legacy.sh [--mode wo2|zero] <hub> <old-binary> <new-binary>
#
#   --mode wo2     (the default) the old and the new output may differ only by the
#                  permitted deltas of the read-side work order (spec 9.5), listed
#                  under "Permitted deltas" below. Each one is asserted explicitly
#                  against the old output; any other difference fails.
#   --mode zero    no difference at all: the two outputs must be byte-identical
#                  (the schema-read-side work order's mode).
#   <hub>          a Director hub directory (it must hold projects/). It is only
#                  read: its projects/ tree is copied once and never written.
#   <old-binary>   a director binary built from commit b41c438 (extract the
#                  commit with `git archive b41c438` into a temp dir and build
#                  there; not the installed `director`). It is the oracle: see
#                  "The old-binary success check" below.
#   <new-binary>   the build under test. It must differ from the old binary, and be
#                  no newer than v1.28: the brief has another layout since then,
#                  and covers every project only with --all-projects.
#
# Both binaries run, one after the other, against ONE temp hub, so every path
# that appears in an output (the manifest records the log path) is the same.
# Each runs with an emptied environment (PATH, TZ=UTC, LC_ALL=C, and HOME and
# DIRECTOR_HUB pointing into temp dirs); nothing here touches the hub you name
# beyond reading projects/.
#
# Per project (EVERY directory under projects/, dot-prefixed ones and ones with
# no log yet included): `render`, `render --json`, `show --json` on every
# handoff, `brief --project <key>`, and the manifest each of the two render
# commands writes. Once per hub: `brief`. Exit code and stderr of every command
# are compared too.
#
# The old-binary success check. The OLD binary is the oracle: if it exits non-zero
# or prints nothing on any command, the replay fails and names that command and
# its project, instead of comparing two identical failures. One command is waived:
# the `show` of a handoff whose id is carried by more than one log line (a REUSED
# id, below), which the old binary may legitimately fail. It still runs and is
# still compared old against new.
#
# What each mode fails on (exit 1, naming the cause). Both modes fail on: the
# old-binary success check; an old binary that is not a pre-v1.24 build (the first
# line of its hub-wide brief is not `# director brief — fleet`, the header only a
# pre-v1.24 binary prints: two builds of the same source would otherwise report
# ZERO diffs); a missing render manifest, or a `render: manifest:` line on stderr; a binary that writes anywhere in the temp hub but health/, or
# alters the copied projects/ tree; a coverage gap (the compared projects are not
# exactly the directories under projects/, or one lacks a command or a manifest; a
# handoff line that is not a reused id has no saved show; the shows compared are
# not the distinct handoff ids); a dangling symlink in projects/; a special file
# in projects/ (a FIFO, a socket, a device: anything that is neither a directory
# nor a regular file once symlinks are followed), refused before anything is
# copied because reading a FIFO with no writer never returns; a log line the
# handoff helper cannot read (not JSON, over the store's length limit, a handoff
# `show` could never address) or a read error on a log; and any other operational
# error. A REUSED id never fails the replay by itself. On top of those:
#   --mode zero  fails on any byte difference between the two passes' files.
#   --mode wo2   fails on a different set of files between the passes; on any file
#                that is not the old output with only the permitted deltas
#                applied (and so on any difference at all in render --json, show
#                --json, the manifests, the stderr files, exit codes and command
#                lines); on a hub the deltas cannot be asserted for (a workstream
#                name holding a newline) or a brief whose frame is not what
#                brief.go writes; and on a count that does not add up (the
#                hub-wide header checked other than once, or a different number
#                of age lines asserted than the projects expected to carry one).
#
# The replay must never check less than it reports, so every input is discovered
# by a method that cannot skip one, and every output is named so that no input
# can alias another:
#   - projects are the directories under projects/, found with find (a glob skips
#     dot-prefixed names); after each pass the number of project directories that
#     were compared must equal the number under projects/, and each must hold its
#     three project commands and its two manifests;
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
#     final line says how many there are. `show` still runs on a reused handoff
#     id and old and new are still compared (exit code, stdout, stderr), but the
#     old binary may fail on one (when the first line with the id is a type the
#     fold does not project, `show --json` exits 1), so it is the one command
#     exempt from the old-binary success check. A reused id never fails the replay
#     (the fold tests cover reused-id folding); it only refuses to claim coverage
#     it lacks;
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
#   0  no difference beyond the permitted deltas of the mode
#   1  a difference, a missing manifest, a write outside health/, or any
#      operational error
#   2  usage
#
# Permitted deltas. --mode zero: none, the two passes' files are identical. The
# default, --mode wo2 (the same list holds after the cutover and on the release
# candidate, spec 9.5), allows these and nothing else; the script ASSERTS each
# one against an expectation built from the OLD pass's file, so it never
# normalizes a diff away:
#   - the digest's stack-marker line, in every p/<key>/render.out:
#       "  (N un-consolidated positions — parallel sessions; the next session's handoff consolidates them)"
#       becomes "  (N parallel positions on this workstream)"
#   - the brief's stack-marker line, in every brief.out (the same two texts
#     without the two-space indent)
#   - the hub-wide brief's header, hub/brief.out line 1:
#       "# director brief — fleet" becomes "# director brief — all projects"
#   - the brief's age line, a NEW line closing a project's "where we are"
#     section, present exactly for the projects where a position is 30 or more
#     days behind the project's newest event. The expectation is computed here,
#     from the OLD pass's `render --json` (the surviving positions) and its
#     manifest (the newest id), by hack/replay/agelines, which decodes ULID times
#     by hand and shares no code with the brief it checks.
# Not permitted, so reported as a difference when it occurs: since 2026-12-25 a list
# line shows a space for a tab or any other control character of a stored body, where
# an older binary printed it.
# Each rewrite is confined to the lines the binary generates: the digest's marker
# only inside "## handoffs", and in a brief only inside a project's "where we are"
# section. A project's CHARTER text sits between "## outlook" and "## where we
# are" and is verbatim user text (it may hold headings and marker-shaped lines);
# hack/replay/briefframe counts its lines from the hub copy's CHARTER.md the way
# brief.go writes it (Go's strings.TrimSpace, not a shell character class), and
# the script passes exactly that many lines through untouched. The same helper
# refuses a hub where an event's workstream name holds a newline (schema 1 allows
# it): the name is printed raw in the digest and the brief and could forge the
# lines the rewrites walk, so WO2 mode fails, naming the project, before either
# binary runs.
# Every other file (render --json, show --json, the manifests, every stderr, exit
# code and command line) must stay byte-identical. An old file transformed by the
# rules above must equal the new file; if it does not, the first differing lines
# are shown and the replay fails. The counts of what was asserted are reported,
# so a hub with no stacked position says so instead of passing vacuously.

set -euo pipefail
unset CDPATH

usage() {
	cat >&2 <<EOF
usage: $0 [--mode wo2|zero] <hub> <old-binary> <new-binary>

  --mode wo2    (default) old and new output may differ only by the permitted
                deltas listed in this script's header; each is asserted against
                the old output, and any other difference fails
  --mode zero   old and new output must be byte-identical
  <hub>         a Director hub directory holding projects/ (only read)
  <old-binary>  a director built from b41c438; it is the oracle, so it must exit
                0 and print something on every command, except the show of a
                handoff id carried by more than one log line (a reused id)
  <new-binary>  the build under test; it must differ from the old binary

both modes also fail on: an old binary that is not a pre-v1.24 build, a missing
render manifest, a write outside health/ in the temp hub, a coverage gap (a project, a command or a handoff show left
unchecked), an unreadable log, a special file (a FIFO and the like) in the hub's
projects/ tree, and any other operational error. A reused id alone never fails
the replay.
exit: 0 as asked, 1 a failure, 2 usage
EOF
	exit 2
}

die() {
	echo "legacy.sh: $*" >&2
	exit 1
}

mode=wo2
while [ "$#" -gt 0 ]; do
	case $1 in
	--mode)
		[ "$#" -ge 2 ] || usage
		mode=$2
		shift 2
		;;
	--mode=*)
		mode=${1#--mode=}
		shift
		;;
	--)
		shift
		break
		;;
	-*) usage ;;
	*) break ;;
	esac
done
case $mode in
wo2 | zero) ;;
*) usage ;;
esac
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
[ -f "$script_dir/agelines/main.go" ] || die "the helper source $script_dir/agelines/main.go is missing"
[ -f "$script_dir/briefframe/main.go" ] || die "the helper source $script_dir/briefframe/main.go is missing"
command -v go >/dev/null 2>&1 || die "the go toolchain is needed to build the JSON helpers in $script_dir"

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
(cd -- "$script_dir/agelines" && go build -o "$work/bin/agelines" .) ||
	die "cannot build the age-line helper $script_dir/agelines"
(cd -- "$script_dir/briefframe" && go build -o "$work/bin/briefframe" .) ||
	die "cannot build the brief-frame helper $script_dir/briefframe"

# A dangling symlink has no identity to resolve and no content to replay: say so
# instead of letting cp fail halfway or skip it.
dangling=$(find "$hub_in/projects" -type l ! -exec test -e {} \; -print 2>/dev/null | head -n 1 || true)
[ -z "$dangling" ] || die "dangling symlink in the hub's projects/ tree: $dangling"

# A FIFO with no writer hangs whatever opens it for reading: the copy below, and
# the cksum fingerprint further down, would never return. Nothing in a hub holds a
# special file, so refuse one here, before anything is copied. find -L follows
# symlinks, so a link to a FIFO is found too, and a directory behind a link is
# searched; the dangling links are already refused above. find only stats, it
# never opens, so it cannot block on what it reports.
special=$(find -L "$hub_in/projects" ! -type d ! -type f -print 2>/dev/null | head -n 1 || true)
[ -z "$special" ] || die "special file (neither a directory nor a regular file) in the hub's projects/ tree: $special"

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
# or a handoff `show` could never address, and on a read error (naming the last
# complete line); any of those ends the replay. A project with no log has no lines.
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
	# stdin is /dev/null: a binary that read it would drain the ids file the show
	# loop is reading.
	(cd -- "$cwd" && env -i PATH="$PATH" HOME="$home" DIRECTOR_HUB="$hub" TZ=UTC LC_ALL=C \
		"$bin" "$@") </dev/null >"$dir/$name.out" 2>"$dir/$name.err" || rc=$?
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

# WO2 mode rewrites lines of the digest and the brief, so before any of that it
# needs the frame of every brief (how many lines each project's CHARTER text
# holds, counted as brief.go counts them) and a hub whose workstream names cannot
# forge lines of it. briefframe refuses a hub with a newline in a workstream name,
# naming the project: the permitted deltas cannot be asserted for it.
if [ "$mode" = wo2 ]; then
	"$work/bin/briefframe" "$hub/projects" >"$work/charterlines.tsv" ||
		die "--mode wo2 cannot assert the permitted deltas for this hub (see above); --mode zero asserts no difference at all"
	[ "$(wc -l <"$work/charterlines.tsv" | tr -d ' ')" = "${#keys[@]}" ] ||
		die "briefframe listed a different number of projects than the replay discovered"
fi

# The first line of the hub-wide brief of a pre-v1.24 binary (b41c438
# internal/render/brief.go:55). A `brief --project` starts with "# project:" and a
# v1.24 binary prints "# director brief — all projects", so only a pre-v1.24 build
# prints this line.
old_brief_header="# director brief — fleet"

echo "hub copy: ${#keys[@]} projects from $hub_in"
pass old "$old_bin"
# Both modes: the oracle must be a pre-v1.24 build. Without this, two builds of the
# same source (or the wrong commit) read as an old binary that agrees with itself.
old_first_line=$(head -n 1 -- "$out/old/hub/brief.out") ||
	die "cannot read the old binary's hub-wide brief"
[ "$old_first_line" = "$old_brief_header" ] ||
	die "the old binary '$old_bin' is not a pre-v1.24 build: the first line of its hub-wide brief is '$old_first_line', not '$old_brief_header' (build it from b41c438)"
pass new "$new_bin"

# The replay's verdict.
files=$(find "$out/old" -type f | wc -l | tr -d ' ')

verdict_zero() {
	# The two passes' files are identical, byte for byte.
	if diff -r -- "$out/old" "$out/new" >"$work/diff.txt"; then
		echo "legacy replay: ZERO diffs ($pass_projects projects, $pass_handoffs handoffs shown, $pass_reused reused handoff ids not counted as shown, $files files compared per binary)"
		exit 0
	fi
	echo "legacy replay: DIFFERENCES between the old and the new binary" >&2
	head -n 60 -- "$work/diff.txt" >&2
	local total
	total=$(wc -l <"$work/diff.txt" | tr -d ' ')
	[ "$total" -le 60 ] || echo "... ($total diff lines in all; the first 60 shown)" >&2
	exit 1
}

# The texts of the permitted deltas, written out here (the replay's statement of
# them, not read from the binary under test).
old_marker_suffix=" un-consolidated positions — parallel sessions; the next session's handoff consolidates them)"
new_marker_suffix=" parallel positions on this workstream)"
# old_brief_header is defined above, before the passes (the release check uses it).
new_brief_header="# director brief — all projects"

# expect_marker <old file> <expected file> <indent> — the old digest with every
# stack-marker line rewritten to its new text, nothing else touched. The rewrite
# is confined to the "## handoffs" section, the only place the digest writes the
# marker (every other line of the digest is a section heading or begins "- ").
# The number of lines rewritten is written to <expected file>.n.
expect_marker() {
	LC_ALL=C awk -v indent="$3" -v oldsfx="$old_marker_suffix" -v newsfx="$new_marker_suffix" -v countfile="$2.n" '
		BEGIN { n = 0; pre = indent "("; handoffs = 0 }
		{
			line = $0
			if (line == "## handoffs") handoffs = 1
			else if (line == "") handoffs = 0
			else if (handoffs && index(line, pre) == 1 && length(line) > length(pre) + length(oldsfx) &&
			    substr(line, length(line) - length(oldsfx) + 1) == oldsfx) {
				num = substr(line, length(pre) + 1, length(line) - length(pre) - length(oldsfx))
				if (num ~ /^[0-9]+$/) {
					line = pre num newsfx
					n++
				}
			}
			print line
		}
		END { print n > countfile }
	' "$1" >"$2"
}

# expect_brief <old file> <expected file> <1 for the hub-wide brief> <age lines
# file: "<key><TAB><line>" per project that must carry one> <charter lines file:
# "<key><TAB><n>" per project> — the old brief with the marker lines rewritten, the
# header rewritten (hub-wide brief only), and each listed project's age line
# inserted at the end of its "where we are" section. Writes the counts
# "<markers> <header> <age lines>" to <expected file>.n.
#
# Only what brief.go generates is rewritten. A project's section is, in order:
#   "# project: <key>", "", "## outlook", the CHARTER text (n lines, verbatim and
#   free to hold anything, headings and marker-shaped lines included), "",
#   "## where we are", the positions, "", "## carried forward", ...
# The awk below walks that frame, skips exactly n lines of CHARTER text without
# applying any rule to them, rewrites markers and inserts the age line only inside
# "## where we are", and exits 3 naming the line when the frame is not what
# brief.go writes (a wrong n, a changed layout) instead of guessing.
expect_brief() {
	LC_ALL=C awk -F '\t' -v oldsfx="$old_marker_suffix" -v newsfx="$new_marker_suffix" \
		-v oldhdr="$old_brief_header" -v newhdr="$new_brief_header" -v hub="$3" -v countfile="$2.n" '
		function frame_error(want) {
			print "legacy replay: brief frame not as brief.go writes it at line " FNR " of the old output (" want "): " $0 > "/dev/stderr"
			bad = 1
			exit 3
		}
		FILENAME == agefile { key = $1; age[key] = substr($0, length(key) + 2); next }
		FILENAME == cfile { nl[$1] = $2 + 0; next }
		BEGIN { markers = 0; header = 0; ages = 0; project = ""; st = "top"; pre = "(" }
		{
			line = $0
			if (FNR == 1 && hub == 1 && line == oldhdr) {
				header++
				print newhdr
				next
			}
			if ((st == "top" || st == "gen") && index(line, "# project: ") == 1) {
				project = substr(line, 12)
				if (!(project in nl)) frame_error("no CHARTER line count for project " project)
				st = "blank1"
				print line
				next
			}
			if (st == "blank1") { if (line != "") frame_error("blank line after the project heading"); st = "outlook"; print line; next }
			if (st == "outlook") { if (line != "## outlook") frame_error("## outlook"); st = "charter"; skip = nl[project]; print line; next }
			if (st == "charter") { print line; skip--; if (skip == 0) st = "blank2"; next }
			if (st == "blank2") { if (line != "") frame_error("blank line after the CHARTER text"); st = "wherehdr"; print line; next }
			if (st == "wherehdr") { if (line != "## where we are") frame_error("## where we are"); st = "where"; print line; next }
			if (st == "where") {
				if (line == "") {
					if (project in age) { print age[project]; ages++ }
					st = "gen"
				} else if (index(line, pre) == 1 && length(line) > length(pre) + length(oldsfx) &&
				    substr(line, length(line) - length(oldsfx) + 1) == oldsfx) {
					num = substr(line, length(pre) + 1, length(line) - length(pre) - length(oldsfx))
					if (num ~ /^[0-9]+$/) { line = pre num newsfx; markers++ }
				}
			}
			print line
		}
		END { if (bad) exit 3; print markers, header, ages > countfile }
	' agefile="$4" cfile="$5" "$4" "$5" "$1" >"$2"
}

# show_diff <expected> <actual> — the first lines on which they differ.
show_diff() {
	diff -- "$1" "$2" | head -n 20 >&2 || true
}

verdict_wo2() {
	local relpath f key line digest_markers=0 brief_markers=0 headers=0 ages=0 age_projects=0 n a b c is_hub
	# The age lines each project must carry, one "<key><TAB><line>" per project,
	# from the OLD pass only (see agelines). A command substitution drops the
	# line's trailing newline, so the record's is written here.
	local age_file="$work/agelines.tsv"
	: >"$age_file"
	for key in "${keys[@]}"; do
		line=$("$work/bin/agelines" "$out/old/p/$key/render-json.out" "$out/old/p/$key/manifest.render.json") ||
			die "project '$key': cannot compute its expected age line from the old pass"
		if [ -n "$line" ]; then
			printf '%s\t%s\n' "$key" "$line" >>"$age_file"
			age_projects=$((age_projects + 1))
		fi
	done

	# The number of CHARTER lines in each project's brief came from briefframe,
	# before the passes ran, so the brief's frame can be walked without reading
	# CHARTER text as structure.
	local charter_file="$work/charterlines.tsv"

	# Both passes must hold the same relative paths. (File names are built from
	# project keys, which the CLI restricts to [A-Za-z0-9._-], and ULIDs, so a
	# newline-separated listing cannot be split by a name.)
	(cd -- "$out/old" && find . -type f | sed 's|^\./||' | LC_ALL=C sort) >"$work/files.old.txt"
	(cd -- "$out/new" && find . -type f | sed 's|^\./||' | LC_ALL=C sort) >"$work/files.new.txt"
	if ! cmp -s -- "$work/files.old.txt" "$work/files.new.txt"; then
		echo "legacy replay: the two passes produced different sets of files" >&2
		diff -- "$work/files.old.txt" "$work/files.new.txt" | head -n 20 >&2 || true
		exit 1
	fi
	local failed=0
	while IFS= read -r relpath; do
		[ -n "$relpath" ] || continue
		f=$relpath
		case $f in
		p/*/render.out)
			expect_marker "$out/old/$f" "$work/expected" "  " ||
				die "cannot build the expected $f from the old pass"
			n=$(cat -- "$work/expected.n")
			digest_markers=$((digest_markers + n))
			;;
		p/*/brief.out | hub/brief.out)
			if [ "$f" = hub/brief.out ]; then is_hub=1; else is_hub=0; fi
			expect_brief "$out/old/$f" "$work/expected" "$is_hub" "$age_file" "$charter_file" || {
				echo "legacy replay: cannot build the expected $f from the old pass" >&2
				exit 1
			}
			read -r a b c <"$work/expected.n"
			brief_markers=$((brief_markers + a))
			headers=$((headers + b))
			ages=$((ages + c))
			;;
		*)
			cmp -s -- "$out/old/$f" "$out/new/$f" || {
				echo "legacy replay: $f differs, and no permitted delta covers it" >&2
				diff -- "$out/old/$f" "$out/new/$f" | head -n 20 >&2 || true
				failed=1
			}
			continue
			;;
		esac
		if ! cmp -s -- "$work/expected" "$out/new/$f"; then
			echo "legacy replay: $f is not the old output with only the permitted deltas applied; first differences (expected < > actual):" >&2
			show_diff "$work/expected" "$out/new/$f"
			failed=1
		fi
	done <"$work/files.old.txt"
	[ "$failed" = 0 ] || exit 1
	# Coverage of what was asserted: the age lines expected (from the old pass)
	# and found (in the new pass's briefs) must agree on the count, and the
	# hub-wide header must have been checked exactly once.
	[ "$headers" = 1 ] || { echo "legacy replay: the hub-wide brief header was checked $headers times, want 1" >&2; exit 1; }
	[ "$ages" = $((age_projects * 2)) ] || {
		echo "legacy replay: $ages age lines were asserted but $age_projects projects must carry one in each of the project and hub-wide briefs" >&2
		exit 1
	}
	echo "legacy replay (WO2 permitted deltas): only those: digest stack-marker lines rewritten: $digest_markers; brief stack-marker lines rewritten: $brief_markers (project and hub-wide briefs); hub-wide header rewritten: $headers; age lines added: $ages (in $age_projects projects, each in its project brief and in the hub-wide brief); everything else byte-identical ($pass_projects projects, $pass_handoffs handoffs shown, $pass_reused reused handoff ids not counted as shown, $files files compared per binary)"
	exit 0
}

case $mode in
zero) verdict_zero ;;
wo2) verdict_wo2 ;;
esac
