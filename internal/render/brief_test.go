package render

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/colinsurprenant/director/internal/event"
	"github.com/colinsurprenant/director/internal/id"
)

// seedProject appends events into the project's real store under hub.
func seedProject(t *testing.T, hub, repoKey string, events []event.Event) {
	t.Helper()
	store := event.NewStore(hub, repoKey)
	for _, ev := range events {
		if err := store.Append(ev); err != nil {
			t.Fatalf("seed append %s: %v", ev.ID, err)
		}
	}
}

// TestBriefProjectByteIdentical is the §13 t4 gate at the brief layer: composing
// the same project twice yields byte-identical output (no time.Now(), sorted maps).
func TestBriefProjectByteIdentical(t *testing.T) {
	hub := t.TempDir()
	events, _ := richSet(t)
	seedProject(t, hub, "widget", events)
	writeCharter(t, hub, "widget", "# Widget\nGoal: ship the widget.\n")

	first, err := BriefProject(hub, "widget")
	if err != nil {
		t.Fatalf("BriefProject 1: %v", err)
	}
	for i := 0; i < 5; i++ {
		got, err := BriefProject(hub, "widget")
		if err != nil {
			t.Fatalf("BriefProject %d: %v", i, err)
		}
		if got != first {
			t.Fatalf("brief not byte-identical on repeat %d:\n%s", i, got)
		}
	}

	// The charter outlook and the escalate marker must both surface.
	if !strings.Contains(first, "ship the widget") {
		t.Errorf("brief missing charter outlook:\n%s", first)
	}
	if !strings.Contains(first, "[risk:escalate]") {
		t.Errorf("brief missing needs-you marker:\n%s", first)
	}
}

// TestBriefCharterAbsentStable confirms the graceful no-charter path produces
// stable output rather than crashing — the pre-adoption state (§6).
func TestBriefCharterAbsentStable(t *testing.T) {
	hub := t.TempDir()
	events, _ := richSet(t)
	seedProject(t, hub, "widget", events)
	// No charter written.

	first, err := BriefProject(hub, "widget")
	if err != nil {
		t.Fatalf("BriefProject: %v", err)
	}
	if !strings.Contains(first, "no charter yet") {
		t.Errorf("absent-charter brief missing the graceful line:\n%s", first)
	}
	second, err := BriefProject(hub, "widget")
	if err != nil {
		t.Fatalf("BriefProject again: %v", err)
	}
	if first != second {
		t.Errorf("absent-charter brief not stable across calls")
	}
}

// TestBriefFleetDeterministicOrdering confirms the all-projects brief iterates
// projects in a fixed (sorted) order and is byte-identical across calls.
func TestBriefFleetDeterministicOrdering(t *testing.T) {
	hub := t.TempDir()
	events, _ := richSet(t)
	// Seed projects out of alphabetical order to prove the output sorts them.
	seedProject(t, hub, "zebra", events)
	seedProject(t, hub, "alpha", events)

	out, err := BriefFleet(hub)
	if err != nil {
		t.Fatalf("BriefFleet: %v", err)
	}
	ai := strings.Index(out, "project: alpha")
	zi := strings.Index(out, "project: zebra")
	if ai < 0 || zi < 0 {
		t.Fatalf("all-projects brief missing a project section:\n%s", out)
	}
	if ai > zi {
		t.Errorf("all-projects brief not in sorted order (alpha after zebra):\n%s", out)
	}

	again, err := BriefFleet(hub)
	if err != nil {
		t.Fatalf("BriefFleet again: %v", err)
	}
	if out != again {
		t.Errorf("all-projects brief not byte-identical across calls")
	}
}

// TestBriefFleetEmpty confirms a hub with no projects yields a stable line.
func TestBriefFleetEmpty(t *testing.T) {
	hub := t.TempDir()
	out, err := BriefFleet(hub)
	if err != nil {
		t.Fatalf("BriefFleet: %v", err)
	}
	if !strings.Contains(out, "no projects yet") {
		t.Errorf("empty all-projects brief missing the no-projects line:\n%s", out)
	}
}

// TestBriefFleetProjectsPathAsFileErrors: a <hub>/projects that exists as a
// regular FILE is a broken hub, not an empty one — BriefFleet must error rather
// than render "no projects yet" over it (portable classification: unix ENOTDIR
// vs Windows ERROR_PATH_NOT_FOUND both propagate; only genuine absence is empty).
func TestBriefFleetProjectsPathAsFileErrors(t *testing.T) {
	hub := t.TempDir()
	if err := os.WriteFile(filepath.Join(hub, "projects"), []byte("not a dir"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := BriefFleet(hub); err == nil {
		t.Fatal("BriefFleet on a projects path that is a regular file must error, not render an empty fleet")
	}
}

// TestBriefFleetBrokenHubErrors: a hub that is a link to nothing is a broken hub,
// not a fresh one.
func TestBriefFleetBrokenHubErrors(t *testing.T) {
	root := t.TempDir()
	hub := filepath.Join(root, "hub")
	if err := os.Symlink(filepath.Join(root, "gone"), hub); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	if out, err := BriefFleet(hub); err == nil {
		t.Fatalf("BriefFleet under a dangling hub link must error, got:\n%s", out)
	}
}

// TestBriefDates locks the staleness signal on the brief's two ground-truth
// sections, mirroring the digest's date tags: where-we-are and carried-forward
// lines carry the event's stamped emission date (never the clock — the brief's
// byte-identical determinism must hold), a ts-less event renders untagged, and
// the date sits before the escalate marker exactly as in the digest.
func TestBriefDates(t *testing.T) {
	hub := t.TempDir()
	seedProject(t, hub, "widget", []event.Event{
		{ID: mint(t), SchemaVersion: event.SchemaV1, Type: event.KindOpenItem, Workstream: "ws1", Status: event.StatusOpen, Risk: event.RiskEscalate, Body: "dated escalation", TS: "2026-07-08T09:00:00Z"},
		{ID: mint(t), SchemaVersion: event.SchemaV1, Type: event.KindOpenItem, Workstream: "ws1", Status: event.StatusOpen, Body: "undated loop"},
		{ID: mint(t), SchemaVersion: event.SchemaV1, Type: event.KindHandoff, Workstream: "ws1", Body: "dated position", TS: "2026-07-15T01:02:03Z"},
	})

	out, err := BriefProject(hub, "widget")
	if err != nil {
		t.Fatalf("BriefProject: %v", err)
	}
	if !strings.Contains(out, "- (2026-07-15) [ws1] dated position") {
		t.Errorf("where-we-are line missing its date tag:\n%s", out)
	}
	if !strings.Contains(out, "- (2026-07-08) [risk:escalate] dated escalation") {
		t.Errorf("carried-forward line must render date-then-risk-then-body:\n%s", out)
	}
	if !strings.Contains(out, "- undated loop") || strings.Contains(out, ") undated loop") {
		t.Errorf("ts-less open-item must render without a date tag:\n%s", out)
	}
}

// TestBriefParallelPositions: where-we-are renders EVERY surviving position of a
// workstream (oldest first), and a stack deeper than one carries the marker line
// telling the human these are parallel positions rather than a duplicated render.
func TestBriefParallelPositions(t *testing.T) {
	hub := t.TempDir()
	shared, hA, hB, hSolo := mint(t), mint(t), mint(t), mint(t)
	seedProject(t, hub, "widget", []event.Event{
		handoffEvent(shared, "ws1", "position both sessions read"),
		handoffEvent(hA, "ws1", "session A position", shared),
		handoffEvent(hB, "ws1", "session B position", shared),
		handoffEvent(hSolo, "ws2", "sibling lone position"),
	})

	out, err := BriefProject(hub, "widget")
	if err != nil {
		t.Fatalf("BriefProject: %v", err)
	}
	atA, atB := strings.Index(out, "[ws1] session A position"), strings.Index(out, "[ws1] session B position")
	if atA < 0 || atB < 0 {
		t.Fatalf("both parallel positions must render:\n%s", out)
	}
	if atA > atB {
		t.Errorf("positions must render oldest→newest:\n%s", out)
	}
	// Same sentence as the digest's marker (see TestDigestParallelPositionsStack,
	// which indents it): one state, one sentence, whichever surface the reader is
	// on. It reports the state and prescribes nothing.
	marker := "\n(2 parallel positions on this workstream)\n"
	if at := strings.Index(out, marker); at < atB {
		t.Errorf("the marker line must follow the workstream's stack:\n%s", out)
	}
	// A workstream with one position gets no marker — the line is a signal, not
	// decoration.
	if strings.Count(out, "parallel positions on this workstream") != 1 {
		t.Errorf("only the stacked workstream earns the marker:\n%s", out)
	}
	if strings.Contains(out, "un-consolidated") || strings.Contains(out, "consolidates") {
		t.Errorf("the retired marker wording must be gone:\n%s", out)
	}
	if strings.Contains(out, "position both sessions read") {
		t.Errorf("the superseded position must leave the brief:\n%s", out)
	}
}

func writeCharter(t *testing.T, hub, repoKey, body string) {
	t.Helper()
	dir := filepath.Join(hub, "projects", repoKey)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir charter dir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "CHARTER.md"), []byte(body), 0o644); err != nil {
		t.Fatalf("write charter: %v", err)
	}
}

// seedRawLog writes events as log lines without validating them, so a fixture
// can hold an id that does not parse (reads never validate ids).
func seedRawLog(t *testing.T, hub, repoKey string, events []event.Event) {
	t.Helper()
	path := event.NewStore(hub, repoKey).Path()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	for _, ev := range events {
		line, err := json.Marshal(ev)
		if err != nil {
			t.Fatal(err)
		}
		b.Write(line)
		b.WriteString("\n")
	}
	if err := os.WriteFile(path, []byte(b.String()), 0o644); err != nil {
		t.Fatal(err)
	}
}

// TestBriefAllProjectsHeader pins the hub-wide brief's first line.
func TestBriefAllProjectsHeader(t *testing.T) {
	hub := t.TempDir()
	seedProject(t, hub, "widget", []event.Event{handoffEvent(mint(t), "ws1", "a position")})
	out, err := BriefFleet(hub)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(out, "# director brief — all projects\n\n# project: widget\n") {
		t.Errorf("hub-wide brief header:\n%s", out)
	}
	empty, err := BriefFleet(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if empty != "# director brief — all projects\n\n(no projects yet)\n" {
		t.Errorf("empty hub brief = %q", empty)
	}
}

const ageLineTail = " have not moved for 30+ days while this project kept working; if finished, close each with the director close-out command, naming the workstream; the command's spelling depends on the harness)\n"

// TestBriefAgeLine: positions 30 or more days behind the project's newest event
// are named after the project's positions, workstreams once each in ascending
// byte order, K counting positions; with none stale there is no line. The
// boundary is inclusive (exactly 30 days counts, a millisecond short does not).
func TestBriefAgeLine(t *testing.T) {
	at := func(d time.Duration) string {
		s, err := id.NewAt(closeoutBase.Add(d))
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	const day = 24 * time.Hour
	newest := 100 * day
	t.Run("names the stale workstreams once each, ascending", func(t *testing.T) {
		hub := t.TempDir()
		seedProject(t, hub, "widget", []event.Event{
			handoffEvent(at(1*day), "zeta", "old zeta"),
			v2Handoff(at(2*day), "alpha"),
			v2Handoff(at(3*day), "alpha"),                          // schema-2 roots: both stay live, both stale
			handoffEvent(at(newest-30*day), "edge", "exactly 30d"), // counts
			handoffEvent(at(newest-30*day+time.Millisecond), "near", "a millisecond short"),
			handoffEvent(at(newest-1*day), "fresh", "fresh"),
			{ID: at(newest), SchemaVersion: event.SchemaV1, Type: event.KindNote, Workstream: "fresh", Body: "the newest event"},
		})
		out, err := BriefProject(hub, "widget")
		if err != nil {
			t.Fatal(err)
		}
		want := "(4 position(s) on [alpha], [edge], [zeta]" + ageLineTail
		if !strings.Contains(out, want) {
			t.Fatalf("age line missing or wrong, want %q in:\n%s", want, out)
		}
		// It closes the where-we-are section: after the last position line,
		// before the next section.
		if at, next := strings.Index(out, want), strings.Index(out, "\n## carried forward"); at < strings.Index(out, "fresh") || at > next {
			t.Errorf("the age line must follow the project's positions and precede the next section:\n%s", out)
		}
		if strings.Count(out, "position(s) on") != 1 {
			t.Errorf("one age line per project:\n%s", out)
		}
	})
	t.Run("absent when nothing is stale", func(t *testing.T) {
		hub := t.TempDir()
		seedProject(t, hub, "widget", []event.Event{
			handoffEvent(at(71*day), "a", "recent enough"),
			handoffEvent(at(newest), "b", "newest"),
		})
		out, err := BriefProject(hub, "widget")
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(out, "position(s) on") || strings.Contains(out, "30+ days") {
			t.Errorf("no stale position, no age line:\n%s", out)
		}
	})
	t.Run("the hub-wide brief carries each project's own line", func(t *testing.T) {
		hub := t.TempDir()
		seedProject(t, hub, "aaa", []event.Event{handoffEvent(at(1*day), "old", "stale"), handoffEvent(at(newest), "new", "newest")})
		seedProject(t, hub, "bbb", []event.Event{handoffEvent(at(newest), "only", "alone")})
		out, err := BriefFleet(hub)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Count(out, "position(s) on") != 1 || !strings.Contains(out, "(1 position(s) on [old]"+ageLineTail) {
			t.Errorf("only aaa has a stale position:\n%s", out)
		}
	})
}

// TestBriefAgeLineSkipsUnparseableIds is C30: a position whose id does not parse
// is skipped without a warning, and when the newest id itself does not parse
// there is no age line at all.
func TestBriefAgeLineSkipsUnparseableIds(t *testing.T) {
	const day = 24 * time.Hour
	at := func(d time.Duration) string {
		s, err := id.NewAt(closeoutBase.Add(d))
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	t.Run("a position that does not parse is skipped", func(t *testing.T) {
		hub := t.TempDir()
		seedRawLog(t, hub, "widget", []event.Event{
			{ID: "!bad-position-id", SchemaVersion: event.SchemaV1, Type: event.KindHandoff, Workstream: "garbled", Body: "unparseable"},
			handoffEvent(at(1*day), "old", "stale"),
			handoffEvent(at(100*day), "new", "newest"),
		})
		out, err := BriefProject(hub, "widget")
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(out, "(1 position(s) on [old]"+ageLineTail) {
			t.Errorf("the parseable stale position must still be named, and the garbled one skipped:\n%s", out)
		}
		if strings.Contains(out, "[garbled]\n") || strings.Contains(strings.ToLower(out), "warn") {
			t.Errorf("the skip is silent:\n%s", out)
		}
	})
	t.Run("a newest id that does not parse removes the line", func(t *testing.T) {
		hub := t.TempDir()
		// "~" sorts above every ULID character, so this id is the newest by the
		// fold's own string order.
		seedRawLog(t, hub, "widget", []event.Event{
			handoffEvent(at(1*day), "old", "stale"),
			handoffEvent(at(100*day), "new", "fresh"),
			{ID: "~not-a-ulid", SchemaVersion: event.SchemaV1, Type: event.KindNote, Workstream: "new", Body: "newest, unparseable"},
		})
		out, err := BriefProject(hub, "widget")
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(out, "position(s) on") {
			t.Errorf("no age line when the newest id does not parse:\n%s", out)
		}
	})
}

// TestBriefFleetIncludesSymlinkedProject checks that the all-projects brief
// lists a project directory reached through a symlink under <hub>/projects/,
// the same way the event store and doctor follow it (issue #120). A symlink to
// a regular file is still not a project.
func TestBriefFleetIncludesSymlinkedProject(t *testing.T) {
	hub := t.TempDir()
	events, _ := richSet(t)
	seedProject(t, hub, "alpha", events)

	projects := filepath.Join(hub, "projects")
	if err := os.Symlink(filepath.Join(projects, "alpha"), filepath.Join(projects, "linked")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	if err := os.WriteFile(filepath.Join(hub, "stray.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(hub, "stray.txt"), filepath.Join(projects, "filelink")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}

	out, err := BriefFleet(hub)
	if err != nil {
		t.Fatalf("BriefFleet: %v", err)
	}
	// With its outlook: a link that could not be read gets a heading too.
	if !strings.Contains(out, "# project: linked\n\n## outlook\n") {
		t.Errorf("all-projects brief leaves out the symlinked project:\n%s", out)
	}
	if !strings.Contains(out, "project: alpha") {
		t.Errorf("all-projects brief missing the real project:\n%s", out)
	}
	if strings.Contains(out, "project: filelink") {
		t.Errorf("all-projects brief lists a symlink to a regular file:\n%s", out)
	}
}

// TestBriefFleetNamesUnreadableProjectLinks: a project link that leads nowhere may
// be a project on a disk that is not mounted. The brief says so under its name and
// still prints the projects after it.
func TestBriefFleetNamesUnreadableProjectLinks(t *testing.T) {
	hub := t.TempDir()
	events, _ := richSet(t)
	seedProject(t, hub, "zulu", events)
	projects := filepath.Join(hub, "projects")
	for name, target := range map[string]string{
		"gone": filepath.Join(hub, "nowhere"),
		"loop": filepath.Join(projects, "loop"),
	} {
		if err := os.Symlink(target, filepath.Join(projects, name)); err != nil {
			t.Skipf("symlinks unavailable: %v", err)
		}
	}

	out, err := BriefFleet(hub)
	if err != nil {
		t.Fatalf("BriefFleet: %v", err)
	}
	reason := func(name string) string {
		_, err := os.Stat(filepath.Join(projects, name))
		if err == nil {
			t.Fatalf("the link %q resolves", name)
		}
		return err.Error()
	}
	at := -1
	for _, want := range []string{
		"# project: gone\n\n(cannot read this project: link to " + filepath.Join(hub, "nowhere") + ": " + reason("gone") + ")\n",
		"# project: loop\n\n(cannot read this project: link to " + filepath.Join(projects, "loop") + ": " + reason("loop") + ")\n",
		"# project: zulu\n\n## outlook\n",
	} {
		i := strings.Index(out, want)
		if i <= at {
			t.Errorf("missing or out of order: %q in\n%s", want, out)
		}
		at = i
	}
}

// TestBriefFleetFollowsWindowsJunction: a junction links a directory without the
// rights a symlink needs on Windows, and Go does not report it as a symlink.
func TestBriefFleetFollowsWindowsJunction(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("junctions exist on Windows only")
	}
	hub := t.TempDir()
	events, _ := richSet(t)
	seedProject(t, hub, "alpha", events)
	projects := filepath.Join(hub, "projects")
	if out, err := exec.Command("cmd", "/c", "mklink", "/J", filepath.Join(projects, "linked"), filepath.Join(projects, "alpha")).CombinedOutput(); err != nil {
		t.Fatalf("mklink /J: %v: %s", err, out)
	}

	out, err := BriefFleet(hub)
	if err != nil {
		t.Fatalf("BriefFleet: %v", err)
	}
	if !strings.Contains(out, "# project: linked\n\n## outlook\n") {
		t.Errorf("all-projects brief leaves out the project behind a junction:\n%s", out)
	}
}

// TestBriefNeutralizesNamesAndCharters: a folder name and a CHARTER come from the
// hub, which can be synced from elsewhere. Neither may forge a line of the brief or
// send an escape sequence to the terminal, and a CHARTER keeps its own lines.
func TestBriefNeutralizesNamesAndCharters(t *testing.T) {
	hub := t.TempDir()
	const name = "evil\n## decisions\x1b[31m"
	dir := filepath.Join(hub, "projects", name)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Skipf("this filesystem refuses such a name: %v", err)
	}
	charter := "# Goal\r\n\tship\x1b]0;title\x07 it\u009b31m\n\n- one\n"
	if err := os.WriteFile(filepath.Join(dir, "CHARTER.md"), []byte(charter), 0o644); err != nil {
		t.Fatal(err)
	}
	out, err := BriefFleet(hub)
	if err != nil {
		t.Fatal(err)
	}
	want := "# project: evil ## decisions [31m\n\n## outlook\n# Goal\n\tship ]0;title  it 31m\n\n- one\n"
	if !strings.Contains(out, want) {
		t.Errorf("brief =\n%q\nwant it to hold\n%q", out, want)
	}

	if err := os.WriteFile(filepath.Join(dir, "log.ndjson"), []byte("not json\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := BriefFleet(hub); err == nil || strings.ContainsAny(err.Error(), "\n\x1b") {
		t.Errorf("the error for an unreadable log should be one plain line: %q", err)
	}
}

// TestBriefProjectRefusesAKeyThatLeavesTheHub: the CHARTER beside the hub is not
// read, not even to be thrown away when the store refuses the log.
func TestBriefProjectRefusesAKeyThatLeavesTheHub(t *testing.T) {
	root := t.TempDir()
	hub := filepath.Join(root, "hub")
	_, err := BriefProject(hub, "../../outside")
	if err == nil || strings.Contains(err.Error(), "store:") {
		t.Errorf("want a refusal before the store is asked, got %v", err)
	}
}
