package render

import (
	"encoding/json"
	"fmt"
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

// TestBriefDates locks the staleness signal of the brief's entries: each carries the
// event's stamped emission date after its id (never the clock: the brief's
// byte-identical determinism must hold), a ts-less event renders untagged, and the
// date sits before the escalate marker exactly as in the digest.
func TestBriefDates(t *testing.T) {
	hub := t.TempDir()
	escalated, undated, position, decided := mint(t), mint(t), mint(t), mint(t)
	seedProject(t, hub, "widget", []event.Event{
		{ID: escalated, SchemaVersion: event.SchemaV1, Type: event.KindOpenItem, Workstream: "ws1", Status: event.StatusOpen, Risk: event.RiskEscalate, Body: "dated escalation", TS: "2026-07-08T09:00:00Z"},
		{ID: undated, SchemaVersion: event.SchemaV1, Type: event.KindOpenItem, Workstream: "ws1", Status: event.StatusOpen, Body: "undated loop"},
		{ID: position, SchemaVersion: event.SchemaV1, Type: event.KindHandoff, Workstream: "ws1", Body: "dated position", TS: "2026-07-15T01:02:03Z"},
		{ID: decided, SchemaVersion: event.SchemaV1, Type: event.KindDecision, Workstream: "ws1", Area: "api", Body: "dated decision", TS: "2026-07-16T01:02:03Z"},
	})

	out, err := BriefProject(hub, "widget")
	if err != nil {
		t.Fatalf("BriefProject: %v", err)
	}
	for _, want := range []string{
		"- " + position + " (2026-07-15) [ws1] dated position\n",
		"- " + escalated + " (2026-07-08) [risk:escalate] dated escalation\n",
		"- " + decided + " (2026-07-16) [api] dated decision\n",
		"- " + undated + " undated loop\n", // no ts, no tag
	} {
		if !strings.Contains(out, want) {
			t.Errorf("brief lacks %q:\n%s", want, out)
		}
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

// briefLog is a project with something in every section, and more decisions than the
// brief lists. Its bodies are long enough for every cap to show. It returns the ids
// by name.
func briefLog(t *testing.T, hub, repoKey string) (ids map[string]string, decisions []string) {
	t.Helper()
	ids = map[string]string{}
	long := strings.Repeat("0123456789", 60)
	var events []event.Event
	add := func(name string, ev event.Event) {
		ev.ID, ev.SchemaVersion, ev.Workstream, ev.TS = mint(t), event.SchemaV2, "main", "2026-12-01T00:00:00Z"
		ids[name] = ev.ID
		events = append(events, ev)
	}
	for i := 1; i <= 12; i++ {
		add("", event.Event{Type: event.KindDecision, Area: "api", Body: fmt.Sprintf("decision %02d %s", i, long)})
		decisions = append(decisions, ids[""])
	}
	add("first", event.Event{Type: event.KindOpenItem, Status: event.StatusOpen, Body: "first loop " + long})
	add("need", event.Event{Type: event.KindOpenItem, Status: event.StatusOpen, Risk: event.RiskEscalate, Body: "your call " + long})
	add("last", event.Event{Type: event.KindOpenItem, Status: event.StatusOpen, Risk: event.RiskLow, Body: "last loop"})
	add("position", event.Event{Type: event.KindHandoff, Body: "done " + long + "\nnext: the end of it"})
	seedProject(t, hub, repoKey, events)
	return ids, decisions
}

// TestBriefProjectLayout pins the whole brief of one project: the counts, the charter
// whole, what needs the human before anything else, each position whole (its next step
// stands at the end), every other open item, and the newest decisions first with the
// command that lists them all.
func TestBriefProjectLayout(t *testing.T) {
	hub := t.TempDir()
	ids, decisions := briefLog(t, hub, "widget")
	writeCharter(t, hub, "widget", "# Widget\n\n- **Goal:** ship it.\n- **Risk line:** none.\n")
	out, err := BriefProject(hub, "widget")
	if err != nil {
		t.Fatal(err)
	}
	long := strings.Repeat("0123456789", 60)
	cut := func(s string, n int) string { return s[:n] + "…" }
	const day = " (2026-12-01) "
	var b strings.Builder
	b.WriteString("# project: widget\n1 resume point(s) · 3 open item(s), 1 need(s) you · 12 decision(s)\n" +
		"\n## outlook\n# Widget\n\n- **Goal:** ship it.\n- **Risk line:** none.\n" +
		"\n## needs you\n- " + ids["need"] + day + "[risk:escalate] " + cut("your call "+long, 300) + "\n" +
		"\n## where we are\n- " + ids["position"] + day + "[main] done " + long + " next: the end of it\n" +
		"\n## carried forward\n- " + ids["first"] + day + cut("first loop "+long, 160) + "\n- " + ids["last"] + day + "last loop\n" +
		"\n## decisions\n")
	for i := 12; i > 2; i-- {
		b.WriteString("- " + decisions[i-1] + day + "[api] " + cut(fmt.Sprintf("decision %02d %s", i, long), 160) + "\n")
	}
	b.WriteString("(2 older: `director search --project widget --kind decision --live --limit 12` lists all 12, newest first)\n" +
		"\n`director show --project widget <ulid>` prints one in full.\n")
	if out != b.String() {
		t.Errorf("brief:\n%s\nwant:\n%s", out, b.String())
	}
}

// TestGoalOf: the board reads a goal from a "Goal:" line only, marks one that goes on
// below it as cut, and takes no other text of the CHARTER for it.
func TestGoalOf(t *testing.T) {
	for name, tt := range map[string]struct{ charter, want string }{
		"the adopt stub's shape":     {"# CHARTER: w\n\n- **Goal:** ship it.\n- **Non-goals:** none.\n", "ship it."},
		"colon outside the bold":     {"Some prose.\n\n+ **Goal**: ship it\n", "ship it"},
		"plain, before other lines":  {"Goal: ship it\nNon-goals: selling it\nRisk line: none\n", "ship it"},
		"bold in the text":           {"- **Goal:** ship it **on time**\n", "ship it on time"},
		"wrapped":                    {"- **Goal:** ship the API\n  behind a flag,\n  by spring.\n- **Non-goals:** none\n", "ship the API…"},
		"with sub-bullets":           {"- **Goal:** ship it\n  - fast\n  1. cheap\n", "ship it…"},
		"left empty":                 {"- **Goal:**\n- **Non-goals:** selling it\n", ""},
		"left empty, with a space":   {"- **Goal:** \n- **Non-goals:** selling it\n", ""},
		"left empty, field indented": {"- **Goal:**\n  **Non-goals:** selling it\n", ""},
		"a heading indented below":   {"Goal: ship it\n  ## Non-goals\n", "ship it…"},
		"only a no-break space":      {"- **Goal:** \u00a0\n  - **Non-goals:** selling it\n", ""},
		"a blank line of them":       {"Goal: ship it\n  \u00a0\n", "ship it"},
		"left empty, plain":          {"Goal:\nNon-goals: selling it\n", ""},
		"only non-goals":             {"- **Non-goals:** selling it\n", ""},
		"under a heading":            {"## Goal\n\nship it\n", ""},
		"prose":                      {"A tool with one goal: to ship.\n", ""},
	} {
		if got := goalOf(tt.charter); got != tt.want {
			t.Errorf("%s: goalOf(%q) = %q, want %q", name, tt.charter, got, tt.want)
		}
	}
}

// TestBriefSaysWhenTheLogIsNewer: the digest's line about events this build may not
// fold right stands under the counts, which are no longer exact then.
func TestBriefSaysWhenTheLogIsNewer(t *testing.T) {
	hub := t.TempDir()
	seedRawLog(t, hub, "newer", []event.Event{{ID: mint(t), SchemaVersion: 3, Type: event.KindDecision, Workstream: "w", Body: "from a newer director"}})
	seedProject(t, hub, "plain", []event.Event{handoffEvent(mint(t), "w", "a position")})
	const line = "decision(s)\n⚠ 1 event(s) from a newer director (schema ≥3): this view is approximate; upgrade director.\n"
	one, err := BriefProject(hub, "newer")
	if err != nil {
		t.Fatal(err)
	}
	all, err := BriefFleet(hub)
	if err != nil {
		t.Fatal(err)
	}
	for view, out := range map[string]string{"brief": one, "board": all} {
		if strings.Count(out, line) != 1 || strings.Count(out, "newer director (schema") != 1 {
			t.Errorf("%s: want the line once, under the counts of the project it is about:\n%s", view, out)
		}
	}
}

// TestBriefListsEveryOpenItemOnce: however long the list, no open item is left out and
// none is printed twice: those that need the human stand in their own section only.
func TestBriefListsEveryOpenItemOnce(t *testing.T) {
	hub := t.TempDir()
	var events []event.Event
	for i := 0; i < 120; i++ {
		ev := event.Event{ID: mint(t), SchemaVersion: event.SchemaV2, Type: event.KindOpenItem, Workstream: "w", Status: event.StatusOpen, Body: "a loop"}
		if i%3 == 0 {
			ev.Risk = event.RiskEscalate
		}
		events = append(events, ev)
	}
	seedProject(t, hub, "widget", events)
	out, err := BriefProject(hub, "widget")
	if err != nil {
		t.Fatal(err)
	}
	needs, rest := strings.Index(out, "\n## needs you\n"), strings.Index(out, "\n## carried forward\n")
	for _, ev := range events {
		at := strings.Index(out, ev.ID)
		if strings.Count(out, ev.ID) != 1 || (at > needs && at < rest) != (ev.Risk == event.RiskEscalate) {
			t.Errorf("open item %s (risk %q) printed %d time(s), at %d; needs you starts at %d, carried forward at %d", ev.ID, ev.Risk, strings.Count(out, ev.ID), at, needs, rest)
		}
	}
}

// TestBriefEmptySections: a section with nothing in it says so, and the line under
// carried forward does not say that nothing is open when something needs the human.
func TestBriefEmptySections(t *testing.T) {
	hub := t.TempDir()
	if err := os.MkdirAll(filepath.Join(hub, "projects", "empty"), 0o755); err != nil {
		t.Fatal(err)
	}
	out, err := BriefProject(hub, "empty")
	if err != nil {
		t.Fatal(err)
	}
	if want := "# project: empty\n0 resume point(s) · 0 open item(s), 0 need(s) you · 0 decision(s)\n" +
		"\n## outlook\n(no charter yet — run `director adopt` to add one)\n\n## needs you\n(nothing)\n\n## where we are\n(no handoffs yet)\n" +
		"\n## carried forward\n(none open)\n\n## decisions\n(none)\n"; out != want {
		t.Errorf("empty brief:\n%s\nwant:\n%s", out, want)
	}

	seedProject(t, hub, "asked", []event.Event{{ID: mint(t), SchemaVersion: event.SchemaV2, Type: event.KindOpenItem, Workstream: "w", Status: event.StatusOpen, Risk: event.RiskEscalate, Body: "your call"}})
	if out, err = BriefProject(hub, "asked"); err != nil || !strings.Contains(out, "\n## carried forward\n(nothing else open)\n") {
		t.Errorf("err %v, brief:\n%s", err, out)
	}
}

// TestBriefFleetIsAShortBoard pins the all-projects brief: per project the counts, the
// goal, the positions and what needs the human, each on one short line, and nothing of
// the other open items or the decisions but their number.
func TestBriefFleetIsAShortBoard(t *testing.T) {
	hub := t.TempDir()
	ids, _ := briefLog(t, hub, "widget")
	ids["second"] = mint(t)
	seedProject(t, hub, "widget", []event.Event{{ID: ids["second"], SchemaVersion: event.SchemaV2, Type: event.KindHandoff, Workstream: "main", Body: "a parallel position"}})
	writeCharter(t, hub, "widget", "# Widget\n\n- **Goal:** ship "+strings.Repeat("g", 300)+"\n- **Risk line:** none.\n")
	writeCharter(t, hub, "prose", "# Prose\n\nA charter with no goal line.\nMore of it.\n")
	if err := os.MkdirAll(filepath.Join(hub, "projects", "bare"), 0o755); err != nil {
		t.Fatal(err)
	}
	out, err := BriefFleet(hub)
	if err != nil {
		t.Fatal(err)
	}
	long := strings.Repeat("0123456789", 60)
	const none = "0 resume point(s) · 0 open item(s), 0 need(s) you · 0 decision(s)\n"
	want := "# director brief — all projects\n" +
		"\n# project: bare\n" + none + "(no charter yet — run `director adopt` to add one)\n" +
		"\n# project: prose\n" + none + "(no `Goal:` line in the charter)\n" +
		"\n# project: widget\n2 resume point(s) · 3 open item(s), 1 need(s) you · 12 decision(s)\n" +
		"goal: ship " + strings.Repeat("g", 235) + "…\n" +
		"- " + ids["position"] + " (2026-12-01) [main] " + ("done " + long)[:240] + "…\n" +
		"- " + ids["second"] + " [main] a parallel position\n(2 parallel positions on this workstream)\n" +
		"- " + ids["need"] + " (2026-12-01) [risk:escalate] " + ("your call " + long)[:160] + "…\n" +
		"\n`director brief --project <repo-key>` prints one project, `director show --project <repo-key> <ulid>` one entry in full.\n"
	if out != want {
		t.Errorf("board:\n%s\nwant:\n%s", out, want)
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
	// With its counts: a link that could not be read gets a heading too.
	if !strings.Contains(out, "# project: linked\n2 resume point(s)") {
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
		"# project: zulu\n2 resume point(s)",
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
	if !strings.Contains(out, "# project: linked\n2 resume point(s)") {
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
	charter := "- **Goal:** ship\x1b]0;title\x07 it\u009b31m\r\n\tnow\n\n- one\n"
	if err := os.WriteFile(filepath.Join(dir, "CHARTER.md"), []byte(charter), 0o644); err != nil {
		t.Fatal(err)
	}
	out, err := BriefFleet(hub)
	if err != nil {
		t.Fatal(err)
	}
	want := "# project: evil ## decisions [31m\n0 resume point(s) · 0 open item(s), 0 need(s) you · 0 decision(s)\ngoal: ship ]0;title  it 31m…\n"
	if !strings.Contains(out, want) {
		t.Errorf("board =\n%q\nwant it to hold\n%q", out, want)
	}
	seedRawLog(t, hub, name, []event.Event{handoffEvent(mint(t), "w", "a position")})
	if out, err = BriefProject(hub, name); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"# project: evil ## decisions [31m\n",
		"\n## outlook\n- **Goal:** ship ]0;title  it 31m\n\tnow\n\n- one\n",
		"\n`director show --project evil ## decisions [31m <ulid>` prints one in full.\n",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("brief =\n%q\nwant it to hold\n%q", out, want)
		}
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
