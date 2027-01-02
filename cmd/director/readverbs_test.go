package main

import (
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/colinsurprenant/director/internal/event"
	"github.com/colinsurprenant/director/internal/id"
	"github.com/colinsurprenant/director/internal/identity"
)

// readverbs_test.go covers the read-side surface of the identity redesign at the
// CLI seam: the open-items flags (C25, C32, the checkout-dependent parts of
// C19), the verbs removed after it (C18), show's first two lines
// (C29) and the newer-schema surfaces of render (C17(b)).

// roBase is day 0 of the fixtures: ids are minted at roBase+N days.
var roBase = time.Date(2026, 9, 1, 12, 0, 0, 0, time.UTC)

func roID(t *testing.T, day int) string {
	t.Helper()
	s, err := id.NewAt(roBase.Add(time.Duration(day) * 24 * time.Hour))
	if err != nil {
		t.Fatalf("mint id at day %d: %v", day, err)
	}
	return s
}

func roOpen(id, ws, body string) event.Event {
	return event.Event{ID: id, SchemaVersion: event.SchemaV2, Type: event.KindOpenItem, Status: event.StatusOpen, Workstream: ws, Body: body}
}

func roHandoff(id, ws string, refs ...string) event.Event {
	return event.Event{ID: id, SchemaVersion: event.SchemaV2, Type: event.KindHandoff, Workstream: ws, Refs: refs, Body: "position of " + ws}
}

func roNote(id, ws string, refs ...string) event.Event {
	return event.Event{ID: id, SchemaVersion: event.SchemaV2, Type: event.KindNote, Workstream: ws, Refs: refs, Body: "note of " + ws}
}

// roRepo is a temp hub, a git repo with the cwd inside it, and the repo's
// derived identity: the checkout default D is ws.ID and the log is ws.RepoKey's.
type roRepo struct {
	hub  string
	repo string
	ws   identity.Workstream
}

func newRORepo(t *testing.T) roRepo {
	t.Helper()
	hub := t.TempDir()
	t.Setenv("DIRECTOR_HUB", hub)
	repo := filepath.Join(t.TempDir(), "proj")
	gitInitRepo(t, repo)
	ws, err := identity.Resolve(repo)
	if err != nil {
		t.Fatalf("identity.Resolve: %v", err)
	}
	t.Chdir(repo)
	return roRepo{hub: hub, repo: repo, ws: ws}
}

func (r roRepo) seed(t *testing.T, events ...event.Event) {
	t.Helper()
	writeRawLog(t, r.hub, r.ws.RepoKey, events...)
}

func runCLI(t *testing.T, args ...string) (stdout, stderr string, code int) {
	t.Helper()
	stdout, stderr = captureStreams(t, func() { code = run(args) })
	return stdout, stderr, code
}

// TestC32OpenItemsFlagRules: any two of --workstream, --all and --closeout exit 2
// with nothing on stdout; an empty --closeout or --workstream exits 2 with its
// own message; --workstream "." is a literal name that lists (none); a stray
// positional is refused rather than hiding a flag behind it.
func TestC32OpenItemsFlagRules(t *testing.T) {
	r := newRORepo(t)
	r.seed(t, roOpen(roID(t, 1), r.ws.ID, "an item on the default"))

	combos := [][]string{
		{"--workstream", "a", "--all"},
		{"--workstream", "a", "--closeout", "b"},
		{"--all", "--closeout", "b"},
		{"--workstream", "a", "--all", "--closeout", "b"},
		{"--workstream", "", "--all"},
		{"--closeout", "", "--all"},
		// A flag supplied with its default value is still supplied: presence, not
		// value, makes a conflict.
		{"--all=false", "--closeout", "b"},
		{"--all=false", "--workstream", "a"},
		{"--workstream", "a", "--all=false"},
		{"--all=false", "--workstream", "a", "--closeout", "b"},
		{"--all=false", "--closeout", ""},
		{"--all=true", "--closeout", "b"},
	}
	for _, args := range combos {
		out, errOut, code := runCLI(t, append([]string{"open-items"}, args...)...)
		if code != 2 || out != "" || !strings.Contains(errOut, "open-items: --workstream, --all and --closeout cannot be combined\n") {
			t.Errorf("open-items %v: exit %d stdout %q stderr %q, want exit 2, no stdout, the combination message", args, code, out, errOut)
		}
	}

	out, errOut, code := runCLI(t, "open-items", "--closeout", "")
	if code != 2 || out != "" || errOut != "open-items: --closeout needs a workstream name (\".\" means this checkout's default)\n" {
		t.Errorf("--closeout \"\": exit %d stdout %q stderr %q", code, out, errOut)
	}
	out, errOut, code = runCLI(t, "open-items", "--workstream", "")
	if code != 2 || out != "" || errOut != "open-items: --workstream needs a name\n" {
		t.Errorf("--workstream \"\": exit %d stdout %q stderr %q", code, out, errOut)
	}
	for _, empty := range []string{"--closeout=", "--workstream="} {
		if _, _, code := runCLI(t, "open-items", empty); code != 2 {
			t.Errorf("%s: exit %d, want 2", empty, code)
		}
	}

	out, errOut, code = runCLI(t, "open-items", "--workstream", ".")
	if code != 0 || out != "(none)\n" || errOut != "" {
		t.Errorf("--workstream .: exit %d stdout %q stderr %q, want a literal name listing (none)", code, out, errOut)
	}
	if _, errOut, code := runCLI(t, "open-items", "--all", "stray"); code != 2 || !strings.Contains(errOut, "usage: director open-items") {
		t.Errorf("a positional after the flags: exit %d stderr %q, want exit 2 and the usage line", code, errOut)
	}
	// The bare form keeps its meaning, and so does --all=false on its own: it is
	// the default scope, not a mode.
	for _, args := range [][]string{{"open-items"}, {"open-items", "--all=false"}} {
		if out, errOut, code := runCLI(t, args...); code != 0 || errOut != "" || !strings.Contains(out, "an item on the default") {
			t.Errorf("%v: exit %d stdout %q stderr %q, want the default scope's listing", args, code, out, errOut)
		}
	}
}

// TestC25OpenItemsAllListsEveryTag: --all lists every open item of the project
// whatever its workstream, `<ULID> [<tag>] [risk:escalate] <body>`, in ULID order,
// and skips what is resolved.
func TestC25OpenItemsAllListsEveryTag(t *testing.T) {
	r := newRORepo(t)
	a, b, c, resolved, marker := roID(t, 1), roID(t, 2), roID(t, 3), roID(t, 4), roID(t, 5)
	esc := roOpen(b, "wsb", "needs a human")
	esc.Risk = event.RiskEscalate
	r.seed(t,
		roOpen(c, r.ws.ID, "on the default"),
		roOpen(a, "wsa", "first"),
		esc,
		roOpen(resolved, "wsd", "already handled"),
		event.Event{ID: marker, SchemaVersion: event.SchemaV2, Type: event.KindOpenItem, Status: event.StatusClosed, Workstream: "wsd", Refs: []string{resolved}},
	)
	out, errOut, code := runCLI(t, "open-items", "--all")
	want := a + " [wsa] first\n" + b + " [wsb] [risk:escalate] needs a human\n" + c + " [" + r.ws.ID + "] on the default\n"
	if code != 0 || out != want || errOut != "" {
		t.Errorf("open-items --all: exit %d stderr %q stdout\n%s\nwant\n%s", code, errOut, out, want)
	}
}

// TestC19CloseoutDefaultAndCheckouts: --closeout . resolves this checkout's
// default and prints its name, the default-count line appears for another
// target, and the same log read from a linked worktree (a different default)
// treats the main checkout's default as an ordinary former name under the class-F
// quota. The classes, quotas and window arithmetic are pinned in internal/render;
// this is the part that depends on the checkout.
func TestC19CloseoutDefaultAndCheckouts(t *testing.T) {
	r := newRORepo(t)
	d := r.ws.ID
	dh := roID(t, 1)
	moved := roID(t, 10)
	ownItem := roID(t, 11)
	mainItem := roID(t, 12)
	r.seed(t,
		roHandoff(dh, d),
		roOpen(mainItem, d, "left on the main default"),
		roNote(moved, "feature-x", dh),
		roHandoff(roID(t, 10), "feature-x"),
		roOpen(ownItem, "feature-x", "own item of the line"),
	)

	// From the main checkout (D = d): the line's former name is D, which is not
	// shown, the window starts at D's first event, and D's items are only counted.
	out, errOut, code := runCLI(t, "open-items", "--closeout", "feature-x")
	if code != 0 || errOut != "" {
		t.Fatalf("exit %d stderr %q", code, errOut)
	}
	wantTail := "(1 open item(s) on this checkout's default [" + d + "], not listed: director open-items --workstream " + d + ")\n"
	if !strings.HasPrefix(out, "## open items on [feature-x]\n"+ownItem+" own item of the line\n") ||
		!strings.Contains(out, "former names none; other workstreams' items since "+roBase.Add(24*time.Hour).Format("2006-01-02")+"\n") ||
		!strings.HasSuffix(out, wantTail) || strings.Contains(out, "left on the main default\n") {
		t.Errorf("closeout from the main checkout:\n%s", out)
	}

	// --closeout . is D: the header carries the resolved name, no default-count
	// line (D is the target), and the window comes from D's first event.
	out, _, code = runCLI(t, "open-items", "--closeout", ".")
	if code != 0 || !strings.HasPrefix(out, "## open items on ["+d+"]\n"+mainItem+" left on the main default\n") ||
		strings.Contains(out, "open item(s) on this checkout's default") ||
		!strings.Contains(out, ownItem+" [feature-x] own item of the line\n") {
		t.Errorf("closeout .: exit %d\n%s", code, out)
	}

	// From a linked worktree the default is another name, and the main default is
	// an ordinary former name: its item is class F.
	wt := filepath.Join(t.TempDir(), "proj-feature")
	gitRun(t, r.repo, "worktree", "add", "-q", "-b", "feature", wt)
	other, err := identity.Resolve(wt)
	if err != nil {
		t.Fatal(err)
	}
	if other.RepoKey != r.ws.RepoKey || other.ID == d {
		t.Fatalf("setup: the worktree must share the repo key and differ in default (%q vs %q)", other.ID, d)
	}
	t.Chdir(wt)
	out, errOut, code = runCLI(t, "open-items", "--closeout", "feature-x")
	if code != 0 || errOut != "" {
		t.Fatalf("exit %d stderr %q", code, errOut)
	}
	if !strings.Contains(out, "former names ["+d+"];") || !strings.Contains(out, mainItem+" ["+d+"] left on the main default\n") {
		t.Errorf("from another checkout the main default is a plain former name with its items in class F:\n%s", out)
	}
	if out, _, _ := runCLI(t, "open-items", "--closeout", "."); !strings.HasPrefix(out, "## open items on ["+other.ID+"]\n") {
		t.Errorf("--closeout . from the worktree must resolve ITS default %s:\n%s", other.ID, out)
	}
}

// TestC18RemovedVerbs: register, heartbeat, done and status, stubs and an alias in
// v1.24.0, are unknown commands: exit 2, nothing on stdout, and nothing written to
// the hub or the checkout's stored identity. The usage text names none of them.
func TestC18RemovedVerbs(t *testing.T) {
	r := newRORepo(t)
	stateBefore := dirNames(t, filepath.Join(r.repo, ".git", "director")) // what identity resolution left at setup
	for _, args := range [][]string{
		{"register"},
		{"heartbeat"},
		{"done"},
		{"done", "--workstream", "some-sibling"},
		{"status"},
		{"status", "--project", r.ws.RepoKey},
	} {
		out, errOut, code := runCLI(t, args...)
		want := "director: unknown command \"" + args[0] + "\"\n\n"
		if code != 2 || out != "" || !strings.HasPrefix(errOut, want) {
			t.Errorf("director %v: exit %d stdout %q stderr %q, want exit 2, no stdout, stderr starting %q", args, code, out, errOut, want)
		}
		if strings.Contains(errOut, "\n  "+args[0]+" ") {
			t.Errorf("the usage text still lists %s:\n%s", args[0], errOut)
		}
	}
	if got := dirNames(t, r.hub); len(got) != 0 { // dirNames fails the test on a ReadDir error
		t.Errorf("a removed verb wrote into the hub: %v", got)
	}
	if got := dirNames(t, filepath.Join(r.repo, ".git", "director")); !reflect.DeepEqual(got, stateBefore) {
		t.Errorf("a removed verb changed the checkout's stored identity: %v, was %v", got, stateBefore)
	}
}

// TestC29ShowFirstTwoLinesForAHandoff pins the contract the read-receipt hook
// matches: whatever else `show` prints, a handoff's first line starts with its
// ULID and `handoff`, and its second line is `workstream: <name>`.
func TestC29ShowFirstTwoLinesForAHandoff(t *testing.T) {
	r := newRORepo(t)
	root, tagged, child := roID(t, 1), roID(t, 2), roID(t, 3)
	tag := roHandoff(tagged, "ws-alpha", root)
	tag.Area = "area-x"
	tag.TS = "2026-09-02T12:00:00Z"
	r.seed(t, roHandoff(root, "ws-alpha"), tag, roHandoff(child, "ws-alpha", tagged))
	for _, h := range []struct{ id, ws, first string }{
		{root, "ws-alpha", root + " handoff"},
		{tagged, "ws-alpha", tagged + " handoff"},
		{child, "ws-alpha", child + " handoff"},
	} {
		out, errOut, code := runCLI(t, "show", h.id)
		if code != 0 || errOut != "" {
			t.Fatalf("show %s: exit %d stderr %q", h.id, code, errOut)
		}
		ls := strings.Split(out, "\n")
		if !strings.HasPrefix(ls[0], h.first) || ls[1] != "workstream: "+h.ws {
			t.Errorf("show %s: first two lines = %q, %q; want %q… then %q", h.id, ls[0], ls[1], h.first, "workstream: "+h.ws)
		}
	}
}

// TestC17bRenderSurfacesNewerSchema: with a schema-3 event in the log, the
// digest carries the line right after the heading and the JSON carries
// newer_schema_events, through the CLI; the manifest is unchanged.
func TestC17bRenderSurfacesNewerSchema(t *testing.T) {
	hub := t.TempDir()
	t.Setenv("DIRECTOR_HUB", hub)
	const project = "widget"
	writeRawLog(t, hub, project,
		event.Event{ID: roID(t, 1), SchemaVersion: event.SchemaV1, Type: event.KindHandoff, Workstream: "ws", Body: "ordinary"},
		event.Event{ID: roID(t, 2), SchemaVersion: 3, Type: event.KindDecision, Workstream: "ws", Body: "from a newer binary"},
	)
	out, errOut, code := runCLI(t, "render", "--project", project)
	if code != 0 || errOut != "" {
		t.Fatalf("render: exit %d stderr %q", code, errOut)
	}
	if !strings.HasPrefix(out, "# director render — widget\n⚠ 1 event(s) from a newer director (schema ≥3): this view is approximate; upgrade director.\n\n## open-items\n") {
		t.Errorf("digest:\n%s", out)
	}
	jsonOut, _, code := runCLI(t, "render", "--json", "--project", project)
	if code != 0 || !strings.Contains(jsonOut, "\"newer_schema_events\": 1") || !strings.Contains(jsonOut, "\"schema_version\": 1,") {
		t.Errorf("render --json: exit %d\n%s", code, jsonOut)
	}
	if _, _, code := runCLI(t, "render", "--verify", "--project", project); code != 0 {
		t.Errorf("render --verify over a newer-schema log: exit %d", code)
	}
	// A log with no newer event has neither.
	writeRawLog(t, hub, "plain", event.Event{ID: roID(t, 1), SchemaVersion: event.SchemaV1, Type: event.KindHandoff, Workstream: "ws", Body: "ordinary"})
	plain, _, _ := runCLI(t, "render", "--project", "plain")
	plainJSON, _, _ := runCLI(t, "render", "--json", "--project", "plain")
	if strings.Contains(plain, "newer director") || strings.Contains(plainJSON, "newer_schema_events") {
		t.Errorf("a log with no newer event must show neither:\n%s\n%s", plain, plainJSON)
	}
}

// dirNames lists a directory's entry names, sorted.
func dirNames(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}

// TestARepoKeyCannotOverwriteAFile: a stored key once picked where `director render`
// wrote its manifest, so one with a path in it could replace any .json file of the
// user's. Every command that works on the checkout's own project refuses such a key and
// changes nothing.
func TestARepoKeyCannotOverwriteAFile(t *testing.T) {
	r := newRORepo(t)
	settings := filepath.Join(filepath.Dir(r.hub), "victim", "settings.json")
	if err := os.MkdirAll(filepath.Dir(settings), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(settings, []byte("mine"), 0o644); err != nil {
		t.Fatal(err)
	}
	key := "x/../../../victim/settings"
	if err := os.WriteFile(filepath.Join(r.repo, ".git", "director", "repo-key"), []byte(key+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{
		{"render"},
		{"render", "--json"},
		{"open-items"},
		{"search", "x"},
		{"adopt"},
		{"emit", "--type", "note", "--area", "x", "a body"},
	} {
		stdout, stderr, code := runCLI(t, args...)
		if code != 1 || stdout != "" || !strings.Contains(stderr, filepath.Join("director", "repo-key")) {
			t.Errorf("%v: code %d, stdout %q, stderr %q; want 1, nothing, and the file named", args, code, stdout, stderr)
		}
	}
	if b, err := os.ReadFile(settings); err != nil || string(b) != "mine" {
		t.Errorf("a file outside the hub changed: %q (%v)", b, err)
	}
	if entries, err := os.ReadDir(filepath.Dir(settings)); err != nil || len(entries) != 1 {
		t.Errorf("something was written beside it: %v (%v)", entries, err)
	}
}

// TestAnUnsavedIdentityIsSaid: where the git dir cannot be written the commands work, and
// say on stderr that the identity is not saved.
func TestAnUnsavedIdentityIsSaid(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("permissions do not stop this user")
	}
	r := newRORepo(t)
	gitDir := filepath.Join(r.repo, ".git")
	for _, args := range [][]string{{"render"}, {"adopt"}} {
		if _, stderr, code := runCLI(t, args...); code != 0 || strings.Contains(stderr, "not saved") {
			t.Errorf("%v with a saved identity: exit %d, stderr %q", args, code, stderr)
		}
	}
	if err := os.RemoveAll(filepath.Join(gitDir, "director")); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(gitDir, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(gitDir, 0o755) })
	for _, args := range [][]string{{"render"}, {"adopt"}} {
		if _, stderr, code := runCLI(t, args...); code != 0 || strings.Count(stderr, "not saved") != 1 {
			t.Errorf("%v: exit %d, stderr %q; want it said once", args, code, stderr)
		}
	}
	_, stderr, code := runCLI(t, "emit", "--type", "note", "--area", "t", "x")
	if code != 0 || !strings.HasPrefix(stderr, "→ ") || strings.Count(stderr, "not saved") != 1 {
		t.Errorf("emit: exit %d, stderr %q; want the route first and it said once", code, stderr)
	}
}

// TestAStoredWorkstreamIDCannotForgeAdoptOutput: adopt names the workstream it read from
// a file that can be edited by hand.
func TestAStoredWorkstreamIDCannotForgeAdoptOutput(t *testing.T) {
	r := newRORepo(t)
	setDefaultWorkstream(t, r.repo, "ws\x1b[31m\nforged line")
	stdout, _, code := runCLI(t, "adopt")
	if code != 0 || !strings.HasPrefix(stdout, "adopted ws [31m forged line\n") {
		t.Errorf("code %d, stdout %q; want the id flattened to one line", code, stdout)
	}
}
