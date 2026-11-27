package integration

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/colinsurprenant/director/internal/event"
	"github.com/colinsurprenant/director/internal/id"
)

// The acceptance scenarios A1 to A3 of the workstream-identity design (A4 is a
// text pin in internal/install). They drive the BUILT binary against a temp hub,
// the way sessions do: every position is emitted by a process of its own, and a
// new session's start goes through `_hook sessionstart`.

// emitAs runs one emit as the given session and returns the ULID it printed and
// its stderr. It fails the test on a non-zero exit.
func (h *harness) emitAs(t *testing.T, session string, args ...string) (newID, stderr string) {
	t.Helper()
	out, errOut, code, err := execBinStreams(h, "", session, append([]string{"emit"}, args...)...)
	if err != nil {
		t.Fatalf("exec emit %v: %v", args, err)
	}
	if code != 0 {
		t.Fatalf("emit %v exit = %d, want 0\nstderr: %s", args, code, errOut)
	}
	return strings.TrimSpace(out), errOut
}

// emitRefusedAs runs one emit that must be refused: it returns the exit code and
// stderr, and fails when the emit printed a ULID or changed the log.
func (h *harness) emitRefusedAs(t *testing.T, session string, args ...string) (code int, stderr string) {
	t.Helper()
	before := h.logBytes(t)
	out, errOut, code, err := execBinStreams(h, "", session, append([]string{"emit"}, args...)...)
	if err != nil {
		t.Fatalf("exec emit %v: %v", args, err)
	}
	if code == 0 {
		t.Fatalf("emit %v exit = 0, want a refusal\nstderr: %s", args, errOut)
	}
	if out != "" {
		t.Errorf("a refused emit must print no ULID, stdout = %q", out)
	}
	if after := h.logBytes(t); string(after) != string(before) {
		t.Errorf("a refused emit changed the log:\nbefore: %q\nafter:  %q", before, after)
	}
	return code, errOut
}

// logPath is the project's log file, which exists once an event has been written.
func (h *harness) logPath(t *testing.T) string {
	t.Helper()
	matches, _ := filepath.Glob(filepath.Join(h.hub, "projects", "*", "log.ndjson"))
	if len(matches) != 1 {
		t.Fatalf("expected exactly one log.ndjson, found %v", matches)
	}
	return matches[0]
}

func (h *harness) logBytes(t *testing.T) []byte {
	t.Helper()
	b, err := os.ReadFile(h.logPath(t))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// liveByWorkstream is the live positions of the project per workstream, from
// `render --json`, ULID-ascending within each.
func (h *harness) liveByWorkstream(t *testing.T) map[string][]string {
	t.Helper()
	out, code := h.run(t, "render", "--json")
	if code != 0 {
		t.Fatalf("render --json exited %d:\n%s", code, out)
	}
	var env struct {
		ResumeHandoffs []struct {
			Workstream string `json:"workstream"`
			Handoffs   []struct {
				Event struct {
					ID string `json:"id"`
				} `json:"event"`
			} `json:"handoffs"`
		} `json:"resume_handoffs"`
	}
	if err := json.Unmarshal([]byte(out), &env); err != nil {
		t.Fatalf("render --json is not JSON: %v\n%s", err, out)
	}
	live := make(map[string][]string)
	for _, s := range env.ResumeHandoffs {
		for _, h := range s.Handoffs {
			live[s.Workstream] = append(live[s.Workstream], h.Event.ID)
		}
	}
	return live
}

// routeWorkstream is the workstream the first line of an emit's stderr names:
// `→ <repo-key> · <workstream>`, without a `(checkout default: ...)` suffix.
func routeWorkstream(t *testing.T, stderr string) string {
	t.Helper()
	first, _, _ := strings.Cut(stderr, "\n")
	_, ws, ok := strings.Cut(first, " · ")
	if !ok {
		t.Fatalf("stderr %q has no route line", stderr)
	}
	ws, _, _ = strings.Cut(ws, " (checkout default: ")
	return ws
}

// secondLine is the second line of an emit's stderr, the handoff or concludes line.
func secondLine(stderr string) string {
	lines := strings.Split(strings.TrimSuffix(stderr, "\n"), "\n")
	if len(lines) < 2 {
		return ""
	}
	return lines[1]
}

// startSession runs a SessionStart hook for a new session in the repo and returns
// the context it injects.
func (h *harness) startSession(t *testing.T, session string) string {
	t.Helper()
	payload, err := json.Marshal(map[string]string{
		"session_id": session, "cwd": h.repo, "hook_event_name": "SessionStart", "source": "startup",
	})
	if err != nil {
		t.Fatal(err)
	}
	out, code := h.runFull(t, string(payload), session, "_hook", "sessionstart")
	if code != 0 {
		t.Fatalf("_hook sessionstart exited %d:\n%s", code, out)
	}
	var env struct {
		HookSpecificOutput struct {
			AdditionalContext string `json:"additionalContext"`
		} `json:"hookSpecificOutput"`
	}
	if err := json.Unmarshal([]byte(out), &env); err != nil {
		t.Fatalf("hook output is not the control envelope: %v\n%s", err, out)
	}
	return env.HookSpecificOutput.AdditionalContext
}

// TestA1ThreeLinesOnOneCheckout: two sessions hold positions on the checkout
// default; a third starts its own line beside them and retires nothing; a new
// session sees a choice among all three; continuing the third line needs its
// workstream named, and naming it retires only that position.
func TestA1ThreeLinesOnOneCheckout(t *testing.T) {
	h := setup(t)

	// 1. Sessions S1 and S2 hold positions A and B on D.
	a, errA := h.emitAs(t, "S1", "--type", "handoff", "--area", "x", "S1's position")
	b, _ := h.emitAs(t, "S2", "--type", "handoff", "--area", "x", "S2's position")
	d := routeWorkstream(t, errA)
	renderBefore, _ := h.run(t, "render")
	liveBefore := h.liveByWorkstream(t)
	if want := map[string][]string{d: {a, b}}; !reflect.DeepEqual(liveBefore, want) {
		t.Fatalf("setup: live positions = %v, want %v", liveBefore, want)
	}

	// 2. S3 emits a root --workstream lineC: A and B stay live and untouched, and
	// the echo says root.
	c, errC := h.emitAs(t, "S3", "--type", "handoff", "--area", "x", "--workstream", "lineC", "S3's own line")
	if got, want := secondLine(errC), "handoff "+c+": root"; got != want {
		t.Errorf("S3's echo line 2 = %q, want %q", got, want)
	}
	if got, want := h.liveByWorkstream(t), map[string][]string{d: {a, b}, "lineC": {c}}; !reflect.DeepEqual(got, want) {
		t.Fatalf("after S3's root: live = %v, want %v", got, want)
	}
	renderAfter, _ := h.run(t, "render")
	for _, line := range strings.Split(renderBefore, "\n") {
		if (strings.Contains(line, a) || strings.Contains(line, b)) && !strings.Contains(renderAfter, line+"\n") {
			t.Errorf("render lost or changed the line %q after S3's root:\n%s", line, renderAfter)
		}
	}

	// 3. A new session with S3's request starts: its choice lists 3 positions on
	// 2 workstreams.
	ctx := h.startSession(t, "S4")
	if want := "## Resume choice\n3 live positions on 2 workstream(s) under ## handoffs."; !strings.Contains(ctx, want) {
		t.Errorf("the new session's payload lacks %q:\n%s", want, ctx)
	}
	for _, id := range []string{a, b, c} {
		if !strings.Contains(ctx, id) {
			t.Errorf("the digest in the payload lacks the live position %s", id)
		}
	}

	// 4. It reads C in full and continues it: C is replaced, A and B stay.
	if out, code := h.runUUID(t, "S4", "show", c); code != 0 || !strings.Contains(out, "workstream: lineC") {
		t.Fatalf("show %s exit = %d:\n%s", c, code, out)
	}
	c2, errC2 := h.emitAs(t, "S4", "--type", "handoff", "--area", "x", "--refs", c, "--workstream", "lineC", "S3's line, continued")
	if got, want := secondLine(errC2), "handoff "+c2+": replaces "+c; got != want {
		t.Errorf("echo line 2 = %q, want %q", got, want)
	}
	if got, want := h.liveByWorkstream(t), map[string][]string{d: {a, b}, "lineC": {c2}}; !reflect.DeepEqual(got, want) {
		t.Fatalf("after continuing C: live = %v, want %v", got, want)
	}

	// 5. Without --workstream the same emit is refused by the foreign-workstream
	// guard, and the log is unchanged.
	code, stderr := h.emitRefusedAs(t, "S4", "--type", "handoff", "--area", "x", "--refs", c2, "S3's line, continued again")
	if want := "--refs names position(s) of [lineC] (" + c2 + "), not this checkout's default [" + d + "]"; code != 2 || !strings.Contains(stderr, want) {
		t.Errorf("exit = %d, stderr = %q; want 2 and %q", code, stderr, want)
	}
}

// TestA2LegacyStackContinuesPerSession (F23 at CLI level): a project written by an
// older director holds two schema-1 positions on the checkout default. Each
// session continues its own with --refs, and both stay correct: the new handoff
// replaces the position it names, and the other session's stays live.
func TestA2LegacyStackContinuesPerSession(t *testing.T) {
	h := setup(t)
	_, errSeed := h.emitAs(t, "S0", "--type", "note", "--area", "x", "seed the project")
	d := routeWorkstream(t, errSeed)

	// Two schema-1 positions of one workstream, both continuing the same start, as
	// an older director's two parallel sessions left them.
	mint := func() string {
		s, err := id.New()
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	start, a, b := mint(), mint(), mint()
	ts := time.Now().UTC().Format(time.RFC3339)
	var raw strings.Builder
	for _, ev := range []event.Event{
		{ID: start, SchemaVersion: event.SchemaV1, Type: event.KindHandoff, Workstream: d, Area: "x", TS: ts, Body: "the shared start"},
		{ID: a, SchemaVersion: event.SchemaV1, Type: event.KindHandoff, Workstream: d, Area: "x", TS: ts, Refs: []string{start}, Body: "session A's position"},
		{ID: b, SchemaVersion: event.SchemaV1, Type: event.KindHandoff, Workstream: d, Area: "x", TS: ts, Refs: []string{start}, Body: "session B's position"},
	} {
		line, err := event.Marshal(ev)
		if err != nil {
			t.Fatal(err)
		}
		raw.Write(line)
		raw.WriteString("\n")
	}
	f, err := os.OpenFile(h.logPath(t), os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString(raw.String()); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	sorted := func(ids ...string) []string { sort.Strings(ids); return ids }
	if got, want := h.liveByWorkstream(t), map[string][]string{d: sorted(a, b)}; !reflect.DeepEqual(got, want) {
		t.Fatalf("setup: live = %v, want the two schema-1 positions %v", got, want)
	}

	// Session A continues its own position.
	a2, errA := h.emitAs(t, "S1", "--type", "handoff", "--area", "x", "--refs", a, "session A, continued")
	if got, want := secondLine(errA), "handoff "+a2+": replaces "+a; got != want {
		t.Errorf("A's echo line 2 = %q, want %q", got, want)
	}
	if got, want := h.liveByWorkstream(t), map[string][]string{d: sorted(b, a2)}; !reflect.DeepEqual(got, want) {
		t.Fatalf("after A continues: live = %v, want B's untouched and A's new %v", got, want)
	}

	// Session B continues its own.
	b2, errB := h.emitAs(t, "S2", "--type", "handoff", "--area", "x", "--refs", b, "session B, continued")
	if got, want := secondLine(errB), "handoff "+b2+": replaces "+b; got != want {
		t.Errorf("B's echo line 2 = %q, want %q", got, want)
	}
	if got, want := h.liveByWorkstream(t), map[string][]string{d: sorted(a2, b2)}; !reflect.DeepEqual(got, want) {
		t.Fatalf("after B continues: live = %v, want both sessions' new positions %v", got, want)
	}
}

// TestA3MovedWorkstreamCloseOut: a line that moved from one name to another (a
// root on the new name, and a note tagged with the new name that concludes the
// old name's position) closes out under its new name with the old name's open
// items listed first, and a count line for the items on the checkout default.
func TestA3MovedWorkstreamCloseOut(t *testing.T) {
	h := setup(t)

	// The line starts as [alpha]: one open item and one position.
	itemAlpha, _ := h.emitAs(t, "S1", "--type", "open-item", "--area", "x", "--risk", "low", "--workstream", "alpha", "alpha's open item")
	posAlpha, _ := h.emitAs(t, "S1", "--type", "handoff", "--area", "x", "--workstream", "alpha", "alpha's position")
	// An item on the checkout default, which a close-out only counts.
	itemD, errD := h.emitAs(t, "S2", "--type", "open-item", "--area", "x", "--risk", "low", "an item on the checkout default")
	d := routeWorkstream(t, errD)

	// It moves to [beta]: a root, then a beta-tagged note concluding alpha's position.
	h.emitAs(t, "S1", "--type", "handoff", "--area", "x", "--workstream", "beta", "the same work under its new name")
	_, errMove := h.emitAs(t, "S1", "--type", "note", "--area", "x", "--workstream", "beta", "--conclude", posAlpha, "alpha moved to beta")
	if got, want := secondLine(errMove), "concludes "+posAlpha; got != want {
		t.Errorf("the moving note's echo line 2 = %q, want %q", got, want)
	}
	itemBeta, _ := h.emitAs(t, "S1", "--type", "open-item", "--area", "x", "--risk", "low", "--workstream", "beta", "beta's own open item")

	out, code := h.run(t, "open-items", "--closeout", "beta")
	if code != 0 {
		t.Fatalf("open-items --closeout beta exited %d:\n%s", code, out)
	}
	own := strings.Index(out, "## open items on [beta]\n")
	related := strings.Index(out, "## possibly related (not on [beta]): former names [alpha]; ")
	if own != 0 || related < 0 {
		t.Fatalf("the close-out view lacks its two headings (own first, then the possibly related, naming [alpha]):\n%s", out)
	}
	ownSection, relatedSection := out[own:related], out[related:]
	if !strings.Contains(ownSection, itemBeta) || !strings.Contains(ownSection, "beta's own open item") {
		t.Errorf("the target's own item %s must be listed first, in full:\n%s", itemBeta, out)
	}
	if !strings.Contains(relatedSection, itemAlpha+" [alpha] alpha's open item") {
		t.Errorf("the former name's item %s must be listed under the possibly related items:\n%s", itemAlpha, out)
	}
	if want := "(1 open item(s) on this checkout's default [" + d + "], not listed: director open-items --workstream " + d + ")\n"; !strings.Contains(relatedSection, want) {
		t.Errorf("the default-workstream count line %q is missing:\n%s", want, out)
	}
	if strings.Contains(out, itemD) {
		t.Errorf("an item of the checkout default is only counted, never listed:\n%s", out)
	}
}
