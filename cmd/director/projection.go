package main

import (
	"bytes"
	"flag"
	"fmt"
	"os"
	"path/filepath"

	"github.com/colinsurprenant/director/internal/event"
	"github.com/colinsurprenant/director/internal/render"
)

// runRender folds one project's LOG into a deterministic projection, prints its
// text digest (the SessionStart input) or versioned JSON, and writes the §9
// manifest. With --verify it re-folds the same events in a different order and
// asserts the selected output is byte-identical — the §13 t4 gate, surfaced as
// a non-zero exit on drift.
func runRender(args []string) int {
	fs := flag.NewFlagSet("render", flag.ContinueOnError)
	var project string
	var verify bool
	var jsonOutput bool
	fs.StringVar(&project, "project", "", "repo-key to render (default: current workstream)")
	fs.BoolVar(&verify, "verify", false, "re-fold and assert the output (digest, or the JSON with --json) is byte-identical (§13 t4)")
	fs.BoolVar(&jsonOutput, "json", false, "print the versioned machine-readable projection")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if err := flagAsValue(fs, args); err != nil {
		fmt.Fprintf(os.Stderr, "render: %v\n", err)
		return 2
	}
	if err := checkProjectFlag(fs, project); err != nil {
		fmt.Fprintf(os.Stderr, "render: %v\n", err)
		return 2
	}
	// Go's flag package stops at the first positional, so a flag after one
	// (`render extra --json`) would be silently ignored and the text digest
	// printed to a machine consumer that asked for JSON.
	if fs.NArg() != 0 {
		fmt.Fprintln(os.Stderr, "usage: director render [--project <repo-key>] [--json] [--verify]")
		return 2
	}

	hub, repoKey, err := projectTarget(project)
	if err != nil {
		fmt.Fprintf(os.Stderr, "render: %v\n", err)
		return 1
	}

	store := event.NewStore(hub, repoKey)
	events, err := store.ReadAll()
	if err != nil {
		fmt.Fprintf(os.Stderr, "render: %v\n", err)
		return 1
	}
	proj := render.Fold(events)
	// One encoder serves the printed output and the --verify re-fold, so the
	// JSON-or-text choice is made once.
	encode := func(p render.Projection) ([]byte, error) {
		if !jsonOutput {
			return []byte(render.Digest(p, repoKey)), nil
		}
		out, err := render.ProjectionJSON(p, repoKey)
		if err != nil {
			return nil, fmt.Errorf("encode JSON: %w", err)
		}
		return out, nil
	}
	output, err := encode(proj)
	if err != nil {
		fmt.Fprintf(os.Stderr, "render: %v\n", err)
		return 1
	}

	if verify {
		// Determinism is a property of the fold over the event SET, not of a second
		// disk read. Re-reading the log would also pick up any concurrent emit and
		// mislabel ordinary log growth as a "non-deterministic render". Instead
		// re-fold a REORDERED copy of the same events: Fold is order-independent
		// (§13 t4), so a reversed input must yield the identical digest — the real
		// property --verify asserts, and one that can't be tripped by a concurrent write.
		reordered := make([]event.Event, len(events))
		for i, ev := range events {
			reordered[len(events)-1-i] = ev
		}
		got, err := encode(render.Fold(reordered))
		if err != nil {
			fmt.Fprintf(os.Stderr, "render: --verify: %v\n", err)
			return 1
		}
		if !bytes.Equal(got, output) {
			fmt.Fprintln(os.Stderr, "render: --verify FAILED — re-folding the same events in a different order produced different output (non-deterministic render)")
			return 1
		}
	}

	manifest := render.BuildManifest(proj, repoKey, store.Path(), events)
	if err := render.WriteManifest(hub, manifest); err != nil {
		// The manifest is self-observability, not the product — log loudly but
		// still emit the digest the hook is waiting on.
		fmt.Fprintf(os.Stderr, "render: manifest: %v\n", err)
	}

	fmt.Print(string(output))
	return 0
}

// runBrief prints the human re-orientation view (§16) of one project: this
// checkout's, or the one --project names. --all-projects prints a short board of every
// project instead, and like --project needs no repository. Deterministic —
// --synthesize (model prose) is deferred (§11).
func runBrief(args []string) int {
	fs := flag.NewFlagSet("brief", flag.ContinueOnError)
	var project string
	var all bool
	fs.StringVar(&project, "project", "", "repo-key to brief (default: this checkout's project)")
	fs.BoolVar(&all, "all-projects", false, "a short view of every project: goal, resume points, what needs you, and counts")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if err := flagAsValue(fs, args); err != nil {
		fmt.Fprintf(os.Stderr, "brief: %v\n", err)
		return 2
	}
	if err := checkProjectFlag(fs, project); err != nil {
		fmt.Fprintf(os.Stderr, "brief: %v\n", err)
		return 2
	}
	// Go's flag package stops at the first positional, so `brief my-repo-key` or
	// `brief x --project k` would print this checkout's brief and exit 0.
	if fs.NArg() != 0 {
		fmt.Fprintln(os.Stderr, "usage: director brief [--project <repo-key> | --all-projects]")
		return 2
	}
	if project != "" && flagPassed(fs, "all-projects") { // given at all, as in open-items
		fmt.Fprintln(os.Stderr, "brief: --project and --all-projects cannot be combined")
		return 2
	}

	hub, err := hubRoot()
	if err == nil && !all {
		named := project != ""
		_, project, err = projectTarget(project)
		if err != nil && !named { // no repository here, or one identity refuses
			err = fmt.Errorf("%w\n--project <repo-key> names a project, --all-projects prints a short view of every one", err)
		}
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "brief: %v\n", err)
		return 1
	}

	var out string
	if all {
		out, err = render.BriefFleet(hub)
	} else {
		out, err = render.BriefProject(hub, project)
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "brief: %s\n", render.NoControl(err.Error()))
		return 1
	}
	fmt.Print(out)
	return 0
}

// runOpenItems lists open-items in one of three shapes, chosen by at most one of
// three flags (§4.4):
//
//   - no flag, or --workstream <ws>: that workstream's OPEN open-items
//     (`<ULID> <body>` per line), the read affordance `/complete` consumes to
//     present, recommend, and resolve them. The default scope is the CURRENT
//     workstream because the repo log is shared across every branch on the repo
//     (§5.3); --workstream retargets the filter to a sibling, and its value is a
//     literal name.
//   - --all: every open item of the project, whatever its workstream.
//   - --closeout <ws>: the close-out view of <ws> (`.` is this checkout's
//     default): its own items, then possibly related items of other workstreams.
//
// In every shape the log read is cwd-derived, so run it from inside the repo
// (any checkout of it).
func runOpenItems(args []string) int {
	fs := flag.NewFlagSet("open-items", flag.ContinueOnError)
	var workstream, closeout string
	var all bool
	fs.StringVar(&workstream, "workstream", "", "list this workstream's open-items instead of the current workstream's (a literal name)")
	fs.BoolVar(&all, "all", false, "list every open item in the project, whatever its workstream")
	fs.StringVar(&closeout, "closeout", "", "close-out view of this workstream: its open items, then possibly related ones (\".\" = this checkout's default)")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if err := flagAsValue(fs, args); err != nil {
		fmt.Fprintf(os.Stderr, "open-items: %v\n", err)
		return 2
	}
	// Go's flag package stops at the first positional, so a flag after one
	// (`open-items x --all`) would be silently ignored, and with it the
	// exclusivity rule below.
	if fs.NArg() != 0 {
		fmt.Fprintln(os.Stderr, "usage: director open-items [--workstream <ws> | --all | --closeout <ws>]")
		return 2
	}
	// What was supplied is told apart from what was left out by visiting the flags
	// that were set, not by their values: an unset shell variable
	// (`--closeout "$WS"`) must not silently fall back to a different scope, and
	// any two flags in one command line, `--all=false` included, are a conflict.
	// (`--all=false` on its own is just the default scope.)
	given := map[string]bool{}
	fs.Visit(func(f *flag.Flag) { given[f.Name] = true })
	modes := 0
	for _, name := range []string{"workstream", "all", "closeout"} {
		if given[name] {
			modes++
		}
	}
	if modes > 1 {
		fmt.Fprintln(os.Stderr, "open-items: --workstream, --all and --closeout cannot be combined")
		return 2
	}
	if given["closeout"] && closeout == "" {
		fmt.Fprintln(os.Stderr, "open-items: --closeout needs a workstream name (\".\" means this checkout's default)")
		return 2
	}
	if given["workstream"] && workstream == "" {
		fmt.Fprintln(os.Stderr, "open-items: --workstream needs a name")
		return 2
	}

	hub, ws, err := resolveContext()
	if err != nil {
		fmt.Fprintf(os.Stderr, "open-items: %v\n", err)
		return 1
	}
	store := event.NewStore(hub, ws.RepoKey)
	events, err := store.ReadAll()
	if err != nil {
		fmt.Fprintf(os.Stderr, "open-items: %v\n", err)
		return 1
	}
	proj := render.Fold(events)
	switch {
	case all:
		fmt.Print(render.OpenItemsAll(proj))
	case given["closeout"]:
		target := closeout
		if target == "." {
			target = ws.ID
		}
		fmt.Print(render.OpenItemsCloseout(events, proj, target, ws.ID))
	default:
		target := ws.ID
		if given["workstream"] {
			target = workstream
		}
		fmt.Print(render.OpenItemsFor(proj, target))
	}
	return 0
}

// projectTarget resolves the (hub, repoKey) a read targets. An explicit
// --project skips identity resolution (so render works from anywhere, e.g. a
// hook outside a repo) and has to name a project of the hub; otherwise it falls
// back to the current workstream's repo-key (§5.3), whose project may not be there
// yet.
func projectTarget(project string) (hub, repoKey string, err error) {
	if project != "" {
		hub, err = hubRoot()
		if err != nil {
			return "", "", err
		}
		// Only when nothing is there: a folder that cannot be read is for the read
		// that follows to report.
		dir := filepath.Join(hub, "projects", project)
		if _, err := os.Stat(dir); err != nil && event.PathTrulyAbsent(dir, err) {
			return "", "", fmt.Errorf("no project %s in %s", project, filepath.Dir(dir))
		}
		return hub, project, nil
	}
	hub, ws, err := resolveContext()
	if err != nil {
		return "", "", err
	}
	return hub, ws.RepoKey, nil
}

// checkProjectFlag validates --project when it was given. An empty value (an unset
// shell variable) is refused rather than read as no flag at all: that would answer
// for this checkout as if it were the one asked about.
func checkProjectFlag(fs *flag.FlagSet, project string) error {
	if !flagPassed(fs, "project") {
		return nil
	}
	return validProjectKey(project)
}

// validProjectKey rejects a --project value that is not a canonical repo-key.
// Derived keys are always slugged to [A-Za-z0-9._-] (internal/identity), but
// --project takes a raw user string that flows straight into event.NewStore and
// render.WriteManifest as a path segment — an unvalidated "../../tmp/evil" would
// read/write OUTSIDE the hub. Constraining it to the canonical charset (and
// rejecting the bare . / .. the charset alone would permit) keeps every path the
// CLI builds inside the hub.
func validProjectKey(project string) error {
	if project == "" {
		return fmt.Errorf("empty project key")
	}
	if project == "." || project == ".." {
		return fmt.Errorf("invalid project key %q", project)
	}
	if !event.ValidWorkstreamName(project) {
		return fmt.Errorf("invalid project key %q: only [A-Za-z0-9._-] allowed", project)
	}
	if err := event.CheckKeySegment(project); err != nil {
		return fmt.Errorf("invalid project key: %w", err)
	}
	return nil
}
