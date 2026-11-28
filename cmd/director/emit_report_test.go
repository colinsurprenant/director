package main

import (
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/colinsurprenant/director/internal/event"
	"github.com/colinsurprenant/director/internal/hook"
	"github.com/colinsurprenant/director/internal/id"
	"github.com/colinsurprenant/director/internal/render"
)

// The cases of this file are what a handoff and a concluding note say once the
// writer stamps schema 2: the second line of the echo, the pre-append report
// (replaced, unresolved), the clock-skew warning, and the health lines that
// record the report. C1, C2, C6, C12, C20 and C31.

// emitOut runs one emit that must succeed and returns stdout and stderr both.
func emitOut(t *testing.T, args ...string) (stdout, stderr string) {
	t.Helper()
	var code int
	stdout, stderr = captureStreams(t, func() { code = runEmit(args) })
	if code != 0 {
		t.Fatalf("emit %v exit = %d, want 0\nstderr: %s", args, code, stderr)
	}
	return stdout, stderr
}

// stderrLines is stderr without its trailing newline, split into lines.
func stderrLines(stderr string) []string {
	return strings.Split(strings.TrimSuffix(stderr, "\n"), "\n")
}

// TestEmitEchoShapes pins exactly what emit prints for each shape the order of
// the cutover names: stdout is the bare ULID and nothing else, line 1 of stderr
// is the route, and a handoff (or a concluding note) adds its second line. A
// handoff with refs, a handoff without, a handoff beside other live positions, a
// handoff on a named workstream, and a concluding note.
func TestEmitEchoShapes(t *testing.T) {
	t.Run("a handoff with refs says what it replaces (C1)", func(t *testing.T) {
		emitRepo(t)
		d, key := currentWS(t), currentKey(t)
		first, _ := emitCapture(t, "--type", "handoff", "--area", "x", "first position")
		stdout, stderr := emitOut(t, "--type", "handoff", "--area", "x", "--refs", first, "the next position")
		newID := strings.TrimSuffix(stdout, "\n")
		if _, err := id.Parse(newID); err != nil || strings.Count(stdout, "\n") != 1 {
			t.Fatalf("stdout = %q, want one bare ULID", stdout)
		}
		want := "→ " + key + " · " + d + "\nhandoff " + newID + ": replaces " + first + "\n"
		if stderr != want {
			t.Errorf("stderr = %q, want %q", stderr, want)
		}
		if got := resumeStack(t); !reflect.DeepEqual(got, []string{newID}) {
			t.Errorf("stack = %v, want exactly [%s]", got, newID)
		}
	})

	t.Run("a handoff with several refs lists them ascending", func(t *testing.T) {
		emitRepo(t)
		d, key := currentWS(t), currentKey(t)
		start, _ := emitCapture(t, "--type", "handoff", "--area", "x", "starting position")
		a, _ := emitCapture(t, "--type", "handoff", "--area", "x", "--refs", start, "session A")
		b, _ := emitCapture(t, "--type", "handoff", "--area", "x", "--refs", start, "session B")
		// Named in descending order: the line lists ascending regardless.
		stdout, stderr := emitOut(t, "--type", "handoff", "--area", "x", "--refs", b+","+a, "both folded")
		newID := strings.TrimSuffix(stdout, "\n")
		want := "→ " + key + " · " + d + "\nhandoff " + newID + ": replaces " + ulidSorted(a, b) + "\n"
		if stderr != want {
			t.Errorf("stderr = %q, want %q", stderr, want)
		}
	})

	t.Run("a handoff without refs is a root, and offers no recipe (C2)", func(t *testing.T) {
		emitRepo(t)
		d, key := currentWS(t), currentKey(t)
		stdout, stderr := emitOut(t, "--type", "handoff", "--area", "x", "the first position here")
		newID := strings.TrimSuffix(stdout, "\n")
		want := "→ " + key + " · " + d + "\nhandoff " + newID + ": root\n"
		if stderr != want {
			t.Errorf("stderr = %q, want %q", stderr, want)
		}
	})

	t.Run("a root beside live positions counts them (C2)", func(t *testing.T) {
		emitRepo(t)
		d, key := currentWS(t), currentKey(t)
		a, _ := emitCapture(t, "--type", "handoff", "--area", "x", "session A")
		b, _ := emitCapture(t, "--type", "handoff", "--area", "x", "session B")
		stdout, stderr := emitOut(t, "--type", "handoff", "--area", "x", "new work beside them")
		newID := strings.TrimSuffix(stdout, "\n")
		want := "→ " + key + " · " + d + "\nhandoff " + newID + ": root; 2 other live position(s) on [" + d + "] stay live\n"
		if stderr != want {
			t.Errorf("stderr = %q, want %q", stderr, want)
		}
		if strings.Contains(stderr, a) || strings.Contains(stderr, b) {
			t.Errorf("the root line must not name a sibling's ULID (a recipe for the next --refs): %q", stderr)
		}
		if got := resumeStack(t); !reflect.DeepEqual(got, []string{a, b, newID}) {
			t.Errorf("stack = %v, want all three live [%s %s %s]", got, a, b, newID)
		}
	})

	t.Run("a root counts the live positions of its own workstream only", func(t *testing.T) {
		emitRepo(t)
		d, key := currentWS(t), currentKey(t)
		emitCapture(t, "--type", "handoff", "--area", "x", "the default's position")
		emitCapture(t, "--type", "handoff", "--area", "x", "--workstream", "alpha", "alpha's position")
		stdout, stderr := emitOut(t, "--type", "handoff", "--area", "x", "--workstream", "alpha", "alpha, second session")
		newID := strings.TrimSuffix(stdout, "\n")
		want := "→ " + key + " · alpha (checkout default: " + d + ")\nhandoff " + newID + ": root; 1 other live position(s) on [alpha] stay live\n"
		if stderr != want {
			t.Errorf("stderr = %q, want %q", stderr, want)
		}
	})

	t.Run("a handoff continuing a named workstream says so on both lines", func(t *testing.T) {
		emitRepo(t)
		d, key := currentWS(t), currentKey(t)
		first, _ := emitCapture(t, "--type", "handoff", "--area", "x", "--workstream", "alpha", "alpha's position")
		stdout, stderr := emitOut(t, "--type", "handoff", "--area", "x", "--workstream", "alpha", "--refs", first, "alpha, continued")
		newID := strings.TrimSuffix(stdout, "\n")
		want := "→ " + key + " · alpha (checkout default: " + d + ")\nhandoff " + newID + ": replaces " + first + "\n"
		if stderr != want {
			t.Errorf("stderr = %q, want %q", stderr, want)
		}
	})

	t.Run("a concluding note says which positions it concludes", func(t *testing.T) {
		emitRepo(t)
		d, key := currentWS(t), currentKey(t)
		a, _ := emitCapture(t, "--type", "handoff", "--area", "x", "session A")
		b, _ := emitCapture(t, "--type", "handoff", "--area", "x", "session B")
		stdout, stderr := emitOut(t, "--type", "note", "--area", "x", "--conclude", b+","+a, "both done")
		if _, err := id.Parse(strings.TrimSuffix(stdout, "\n")); err != nil || strings.Count(stdout, "\n") != 1 {
			t.Fatalf("stdout = %q, want one bare ULID", stdout)
		}
		want := "→ " + key + " · " + d + "\nconcludes " + ulidSorted(a, b) + "\n"
		if stderr != want {
			t.Errorf("stderr = %q, want %q", stderr, want)
		}
		if got := resumeStack(t); len(got) != 0 {
			t.Errorf("stack = %v, want both concluded", got)
		}
	})

	t.Run("a note without --conclude, a decision and an open-item print the route only", func(t *testing.T) {
		emitRepo(t)
		d, key := currentWS(t), currentKey(t)
		h, _ := emitCapture(t, "--type", "handoff", "--area", "x", "a live position")
		want := "→ " + key + " · " + d + "\n"
		for _, args := range [][]string{
			{"--type", "note", "--area", "x", "a plain note"},
			{"--type", "decision", "--area", "x", "--risk", "low", "a decision"},
			{"--type", "open-item", "--area", "x", "--risk", "low", "--refs", h, "an item about the position"},
		} {
			if _, stderr := emitOut(t, args...); stderr != want {
				t.Errorf("%s: stderr = %q, want %q", args[1], stderr, want)
			}
		}
	})
}

// TestEmitHandoffReport covers the pre-append report: the lines a handoff with
// refs prints BEFORE it appends, for the named handoffs that are no longer live
// (C12) and the named ids the log does not hold (C6). A live parent, and a known
// non-handoff, print nothing. The report never blocks the write.
func TestEmitHandoffReport(t *testing.T) {
	t.Run("a parent already replaced by a live handoff (C12)", func(t *testing.T) {
		emitRepo(t)
		d, key := currentWS(t), currentKey(t)
		p, _ := emitCapture(t, "--type", "handoff", "--area", "x", "the shared position")
		q, _ := emitCapture(t, "--type", "handoff", "--area", "x", "--refs", p, "another session's replacement")

		stdout, stderr := emitOut(t, "--type", "handoff", "--area", "x", "--refs", p, "I started from the same position")
		newID := strings.TrimSuffix(stdout, "\n")
		want := "ℹ " + p + " was already replaced by " + q + ", which stays live beside this handoff.\n" +
			"→ " + key + " · " + d + "\n" +
			"handoff " + newID + ": replaces " + p + "\n"
		if stderr != want {
			t.Errorf("stderr = %q, want %q", stderr, want)
		}
		if strings.Contains(stderr, "unread") {
			t.Errorf("no read receipt exists in this release, so no unread line: %q", stderr)
		}
		if got := resumeStack(t); !reflect.DeepEqual(got, []string{q, newID}) {
			t.Errorf("stack = %v, want the replacement and the new handoff live side by side [%s %s]", got, q, newID)
		}
	})

	t.Run("a parent concluded by a note", func(t *testing.T) {
		emitRepo(t)
		p, _ := emitCapture(t, "--type", "handoff", "--area", "x", "the position")
		n, _ := emitCapture(t, "--type", "note", "--area", "x", "--conclude", p, "closed out")

		_, stderr := emitOut(t, "--type", "handoff", "--area", "x", "--refs", p, "work reopened from it")
		want := "ℹ " + p + " is no longer live (concluded by " + n + "); naming it retires nothing more."
		if lines := stderrLines(stderr); lines[0] != want {
			t.Errorf("first stderr line = %q, want %q", lines[0], want)
		}
	})

	t.Run("a parent replaced by a handoff that is itself no longer live", func(t *testing.T) {
		emitRepo(t)
		p, _ := emitCapture(t, "--type", "handoff", "--area", "x", "p")
		q, _ := emitCapture(t, "--type", "handoff", "--area", "x", "--refs", p, "q")
		emitCapture(t, "--type", "handoff", "--area", "x", "--refs", q, "r")

		_, stderr := emitOut(t, "--type", "handoff", "--area", "x", "--refs", p, "from the oldest")
		want := "ℹ " + p + " is no longer live (superseded by " + q + "); naming it retires nothing more."
		if lines := stderrLines(stderr); lines[0] != want {
			t.Errorf("first stderr line = %q, want %q", lines[0], want)
		}
	})

	t.Run("a live parent and a known non-handoff print nothing", func(t *testing.T) {
		emitRepo(t)
		d, key := currentWS(t), currentKey(t)
		p, _ := emitCapture(t, "--type", "handoff", "--area", "x", "the position")
		note, _ := emitCapture(t, "--type", "note", "--area", "x", "an earlier note")
		item, _ := emitCapture(t, "--type", "open-item", "--area", "x", "--risk", "low", "a loose end")

		stdout, stderr := emitOut(t, "--type", "handoff", "--area", "x", "--refs", p+","+note+","+item, "continuing, cross-linking")
		newID := strings.TrimSuffix(stdout, "\n")
		want := "→ " + key + " · " + d + "\nhandoff " + newID + ": replaces " + p + "\n"
		if stderr != want {
			t.Errorf("stderr = %q, want %q", stderr, want)
		}
		if got := storedEvent(t, newID).Refs; !reflect.DeepEqual(got, []string{p, note, item}) {
			t.Errorf("stored refs = %v, want the cross-links kept [%s %s %s]", got, p, note, item)
		}
	})

	t.Run("an id the log does not hold is kept as an unresolved cross-link (C6)", func(t *testing.T) {
		emitRepo(t)
		d, key := currentWS(t), currentKey(t)
		p, _ := emitCapture(t, "--type", "handoff", "--area", "x", "the position")
		unknown := mintID(t)

		stdout, stderr := emitOut(t, "--type", "handoff", "--area", "x", "--refs", p+","+unknown, "continuing, one ref stale")
		newID := strings.TrimSuffix(stdout, "\n")
		want := "ℹ " + unknown + " is not in this project's log; kept in refs as an unresolved cross-link.\n" +
			"→ " + key + " · " + d + "\n" +
			"handoff " + newID + ": replaces " + p + "\n"
		if stderr != want {
			t.Errorf("stderr = %q, want %q", stderr, want)
		}
		if got := storedEvent(t, newID).Refs; !reflect.DeepEqual(got, []string{p, unknown}) {
			t.Errorf("stored refs = %v, want both kept [%s %s]", got, p, unknown)
		}
		if got := resumeStack(t); !reflect.DeepEqual(got, []string{newID}) {
			t.Errorf("stack = %v, want [%s]", got, newID)
		}
	})

	t.Run("replaced lines come first, then unresolved, each ascending", func(t *testing.T) {
		emitRepo(t)
		p1, _ := emitCapture(t, "--type", "handoff", "--area", "x", "p1")
		p2, _ := emitCapture(t, "--type", "handoff", "--area", "x", "p2")
		emitCapture(t, "--type", "note", "--area", "x", "--conclude", p1+","+p2, "both closed")
		lo, hi := mintID(t), mintID(t)
		if lo > hi {
			lo, hi = hi, lo
		}
		// A live handoff that supplies the one valid, live parent.
		live, _ := emitCapture(t, "--type", "handoff", "--area", "x", "the live one")

		_, stderr := emitOut(t, "--type", "handoff", "--area", "x", "--refs", hi+","+p2+","+live+","+lo+","+p1, "everything at once")
		lines := stderrLines(stderr)
		var got []string
		for _, l := range lines {
			if strings.HasPrefix(l, "ℹ ") {
				got = append(got, strings.Fields(l)[1])
			}
		}
		if want := []string{p1, p2, lo, hi}; !reflect.DeepEqual(got, want) {
			t.Errorf("ℹ lines name %v in order, want %v (replaced ascending, then unresolved ascending):\n%s", got, want, stderr)
		}
	})
}

// TestEmitHandoffClockSkew is C20: a parent whose id sorts above the minted one
// cannot be retired (the fold retires only what sorts below the handoff that
// names it). It gets the skew warning, the `replaces` line lists only the parents
// that were retired, and when every parent is above the line is the root form,
// never `replaces` with an empty list.
func TestEmitHandoffClockSkew(t *testing.T) {
	future := func(t *testing.T) string {
		t.Helper()
		s, err := id.NewAt(time.Now().Add(2 * time.Hour))
		if err != nil {
			t.Fatalf("NewAt: %v", err)
		}
		return s
	}
	seedFuture := func(t *testing.T, fut string) {
		t.Helper()
		// A note first, so the project's directory exists for the raw append.
		emitCapture(t, "--type", "note", "--area", "x", "seed the log")
		appendRawLines(t, mustMarshal(t, event.Event{
			ID: fut, SchemaVersion: event.SchemaV2, Type: event.KindHandoff, Workstream: currentWS(t),
			Area: "x", TS: time.Now().UTC().Format(time.RFC3339), Body: "a position written by a clock that ran ahead",
		}))
	}
	skew := func(fut string) string {
		return "⚠ " + fut + " sorts after this handoff (clock moved back?), so it is not retired and stays live."
	}

	t.Run("every parent above: the root form, the warning, and the parent stays live", func(t *testing.T) {
		emitRepo(t)
		d, key := currentWS(t), currentKey(t)
		fut := future(t)
		seedFuture(t, fut)

		stdout, stderr := emitOut(t, "--type", "handoff", "--area", "x", "--refs", fut, "continuing a position from the future")
		newID := strings.TrimSuffix(stdout, "\n")
		want := "→ " + key + " · " + d + "\n" +
			"handoff " + newID + ": root; 1 other live position(s) on [" + d + "] stay live\n" +
			skew(fut) + "\n"
		if stderr != want {
			t.Errorf("stderr = %q, want %q", stderr, want)
		}
		if strings.Contains(stderr, "replaces") {
			t.Errorf("never `replaces` with an empty list: %q", stderr)
		}
		if got := resumeStack(t); !reflect.DeepEqual(got, []string{newID, fut}) {
			t.Errorf("stack = %v, want both live [%s %s]", got, newID, fut)
		}
	})

	t.Run("one parent below and one above: replaces lists only the retired one", func(t *testing.T) {
		emitRepo(t)
		d, key := currentWS(t), currentKey(t)
		p, _ := emitCapture(t, "--type", "handoff", "--area", "x", "the position")
		fut := future(t)
		seedFuture(t, fut)

		stdout, stderr := emitOut(t, "--type", "handoff", "--area", "x", "--refs", p+","+fut, "both named")
		newID := strings.TrimSuffix(stdout, "\n")
		want := "→ " + key + " · " + d + "\n" +
			"handoff " + newID + ": replaces " + p + "\n" +
			skew(fut) + "\n"
		if stderr != want {
			t.Errorf("stderr = %q, want %q", stderr, want)
		}
		if got := resumeStack(t); !reflect.DeepEqual(got, []string{newID, fut}) {
			t.Errorf("stack = %v, want the new handoff and the future one [%s %s]", got, newID, fut)
		}
	})

	// The report line for a position replaced by a handoff that is itself named must
	// be true whichever way the clock went: it says what superseded the position and
	// nothing about whether that handoff stays live, which only the minted id decides.
	t.Run("a parent replaced by a named parent that sorts above: the report claims neither fate", func(t *testing.T) {
		emitRepo(t)
		d, key := currentWS(t), currentKey(t)
		p, _ := emitCapture(t, "--type", "handoff", "--area", "x", "the position")
		fut := future(t)
		appendRawLines(t, mustMarshal(t, event.Event{
			ID: fut, SchemaVersion: event.SchemaV2, Type: event.KindHandoff, Workstream: d, Area: "x", Refs: []string{p},
			TS: time.Now().UTC().Format(time.RFC3339), Body: "replaces the position, written by a clock that ran ahead",
		}))

		hub, ws, err := resolveContext()
		if err != nil {
			t.Fatalf("resolveContext: %v", err)
		}
		before, err := event.NewStore(hub, ws.RepoKey).ReadAll()
		if err != nil {
			t.Fatal(err)
		}
		stdout, stderr := emitOut(t, "--type", "handoff", "--area", "x", "--refs", p+","+fut, "both named")
		newID := strings.TrimSuffix(stdout, "\n")
		want := "ℹ " + p + " is no longer live (superseded by " + fut + "); naming it retires nothing more.\n" +
			"→ " + key + " · " + d + "\n" +
			"handoff " + newID + ": replaces " + p + "\n" +
			skew(fut) + "\n"
		if stderr != want {
			t.Errorf("stderr = %q, want %q", stderr, want)
		}
		after, err := event.NewStore(hub, ws.RepoKey).ReadAll()
		if err != nil {
			t.Fatal(err)
		}
		if n := assertStderrAgreesWithFold(t, stderr, before, after); n != 2 {
			t.Errorf("checked %d claims against the fold, want 2", n)
		}
		if got := resumeStack(t); !reflect.DeepEqual(got, []string{newID, fut}) {
			t.Errorf("stack = %v, want the new handoff and the future one [%s %s]", got, newID, fut)
		}
	})
}

// TestEmitReportIsHealthLogged: each line of the report, and the skew warning, is
// also written to the hook health log under the event `emit`, as an ok=true record
// whose detail is the line. The record is in the form ParseHealthLine reads, and
// doctor's mutes count (which reads only SessionStart lines) ignores it.
func TestEmitReportIsHealthLogged(t *testing.T) {
	emitRepo(t)
	p, _ := emitCapture(t, "--type", "handoff", "--area", "x", "the position")
	q, _ := emitCapture(t, "--type", "handoff", "--area", "x", "--refs", p, "a replacement")
	unknown := mintID(t)
	emitOut(t, "--type", "handoff", "--area", "x", "--refs", p+","+unknown, "stale parent, unknown id")

	hub, _, err := resolveContext()
	if err != nil {
		t.Fatalf("resolveContext: %v", err)
	}
	path := hook.HealthLogPath(hub)
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read health log %s: %v", path, err)
	}
	var details []string
	for _, line := range strings.Split(strings.TrimSuffix(string(raw), "\n"), "\n") {
		ts, ev, detail, ok := hook.ParseHealthLine(line)
		if !ok {
			t.Fatalf("ParseHealthLine rejects the record %q", line)
		}
		if ev != "emit" || ts.IsZero() || !strings.Contains(line, "\tok=true\t") {
			t.Errorf("record %q: event %q, want an ok=true `emit` record", line, ev)
		}
		details = append(details, detail)
	}
	want := []string{
		"ℹ " + p + " was already replaced by " + q + ", which stays live beside this handoff.",
		"ℹ " + unknown + " is not in this project's log; kept in refs as an unresolved cross-link.",
	}
	if !reflect.DeepEqual(details, want) {
		t.Errorf("health details = %q, want %q", details, want)
	}

	// Doctor counts muted SessionStart lines only: an `emit` record is no mute.
	if _, byReason, total, err := countMutes(path, time.Now()); err != nil || total != 0 || len(byReason) != 0 {
		t.Errorf("countMutes over the emit records = %v, %d, %v; want none", byReason, total, err)
	}

	// The notice of a ref-less handoff over a log that cannot be read is a report
	// line too.
	appendRawLines(t, "this line is not an event\n")
	_, stderr := emitOut(t, "--type", "handoff", "--area", "x", "a ref-less handoff")
	notice := stderrLines(stderr)[0]
	if !strings.HasPrefix(notice, "ℹ this project's log could not be read (") {
		t.Fatalf("first stderr line = %q, want the unreadable-log notice", notice)
	}
	raw, _ = os.ReadFile(path)
	lines := strings.Split(strings.TrimSuffix(string(raw), "\n"), "\n")
	if _, _, detail, ok := hook.ParseHealthLine(lines[len(lines)-1]); !ok || detail != notice {
		t.Errorf("the last health record = %q, want the notice %q", lines[len(lines)-1], notice)
	}
}

// TestEmitHealthWriteFailureIsSilent is C31: a health line that cannot be written
// prints nothing. The health directory is made a regular file, so the write fails
// on every platform and for root, and emit's whole stderr is exactly what it is
// when the write works.
func TestEmitHealthWriteFailureIsSilent(t *testing.T) {
	emitRepo(t)
	d, key := currentWS(t), currentKey(t)
	hub, _, err := resolveContext()
	if err != nil {
		t.Fatalf("resolveContext: %v", err)
	}
	if err := os.WriteFile(filepath.Join(hub, "health"), []byte("not a directory\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	p, _ := emitCapture(t, "--type", "handoff", "--area", "x", "the position")
	unknown := mintID(t)
	stdout, stderr := emitOut(t, "--type", "handoff", "--area", "x", "--refs", p+","+unknown, "one ref stale")
	newID := strings.TrimSuffix(stdout, "\n")
	want := "ℹ " + unknown + " is not in this project's log; kept in refs as an unresolved cross-link.\n" +
		"→ " + key + " · " + d + "\n" +
		"handoff " + newID + ": replaces " + p + "\n"
	if stderr != want {
		t.Errorf("stderr = %q, want exactly %q (the failed health write must print nothing)", stderr, want)
	}
	if info, err := os.Stat(filepath.Join(hub, "health")); err != nil || info.IsDir() {
		t.Errorf("the health path must be left as it was: %v, %v", info, err)
	}
}

// TestEmitReadFailureLeavesOnlyTheSpecsLines: on a log that cannot be read, a
// ref-less handoff appends with the one notice and the bare root line. The old
// "handoff without --refs" warning is gone with the sweep it described.
func TestEmitReadFailureLeavesOnlyTheSpecsLines(t *testing.T) {
	emitRepo(t)
	d, key := currentWS(t), currentKey(t)
	emitCapture(t, "--type", "note", "--area", "x", "seed the log")
	appendRawLines(t, "this line is not an event\n")

	stdout, stderr := emitOut(t, "--type", "handoff", "--area", "x", "a ref-less handoff, log unreadable")
	newID := strings.TrimSuffix(stdout, "\n")
	lines := stderrLines(stderr)
	if len(lines) != 3 ||
		!strings.HasPrefix(lines[0], "ℹ this project's log could not be read (") ||
		!strings.HasSuffix(lines[0], "); the handoff was appended without checks.") ||
		lines[1] != "→ "+key+" · "+d ||
		lines[2] != "handoff "+newID+": root" {
		t.Errorf("stderr = %q, want the notice, the route and the bare root line only", stderr)
	}
	for _, gone := range []string{"supersedes ALL", "Retired by this handoff", "To recover", "Next time"} {
		if strings.Contains(stderr, gone) {
			t.Errorf("stderr still carries the old warning %q:\n%s", gone, stderr)
		}
	}
}

// TestEmitAppendedNoticeFollowsTheAppend: the notice that a ref-less handoff "was
// appended without checks" describes the append, so it is printed and health-
// logged only once the append has succeeded. With the log unreadable and the
// append failing too (no permission bit at all on the log file), nothing may
// claim the handoff was written; with the append succeeding (write-only), the
// notice is on stderr and in the health log exactly once.
func TestEmitAppendedNoticeFollowsTheAppend(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("chmod permission bits do not gate reads on Windows")
	}
	if os.Geteuid() == 0 {
		t.Skip("root bypasses the permission bits this case needs")
	}
	const claim = "was appended without checks"

	// healthLog is the hook health log's text ("" when none was written).
	healthLog := func(t *testing.T) string {
		t.Helper()
		hub, _, err := resolveContext()
		if err != nil {
			t.Fatalf("resolveContext: %v", err)
		}
		raw, err := os.ReadFile(hook.HealthLogPath(hub))
		if err != nil && !os.IsNotExist(err) {
			t.Fatalf("read health log: %v", err)
		}
		return string(raw)
	}
	// setup seeds the log file, then sets its permission bits.
	setup := func(t *testing.T, mode os.FileMode) {
		t.Helper()
		emitRepo(t)
		emitCapture(t, "--type", "note", "--area", "x", "seed the log file")
		hub, ws, err := resolveContext()
		if err != nil {
			t.Fatalf("resolveContext: %v", err)
		}
		logPath := event.NewStore(hub, ws.RepoKey).Path()
		if err := os.Chmod(logPath, mode); err != nil {
			t.Fatalf("chmod log: %v", err)
		}
		t.Cleanup(func() { os.Chmod(logPath, 0o644) })
	}

	t.Run("a failed append claims nothing", func(t *testing.T) {
		setup(t, 0o000)
		var code int
		stdout, stderr := captureStreams(t, func() {
			code = runEmit([]string{"--type", "handoff", "--area", "x", "a ref-less handoff, nothing writable"})
		})
		if code != 1 || stdout != "" {
			t.Fatalf("exit = %d, stdout = %q; want 1 and no ULID\nstderr: %s", code, stdout, stderr)
		}
		if !strings.HasPrefix(stderr, "emit: ") || strings.Contains(stderr, claim) || strings.Contains(stderr, "appended") {
			t.Errorf("stderr = %q; want the emit error and no claim that the handoff was appended", stderr)
		}
		if h := healthLog(t); strings.Contains(h, "appended") {
			t.Errorf("the health log claims an append that failed:\n%s", h)
		}
	})

	t.Run("a successful append says so, once, in both places", func(t *testing.T) {
		setup(t, 0o200)
		_, stderr := emitCapture(t, "--type", "handoff", "--area", "x", "a ref-less handoff, log unreadable")
		if got := strings.Count(stderr, claim); got != 1 {
			t.Errorf("stderr carries the notice %d times, want 1:\n%s", got, stderr)
		}
		if got := strings.Count(healthLog(t), claim); got != 1 {
			t.Errorf("the health log carries the notice %d times, want 1:\n%s", got, healthLog(t))
		}
	})
}

// TestReportHelpersAgreeWithTheFold: P and X split the way the fold reads refs,
// and the retirement the echo states is the fold's own answer.
func TestReportHelpersAgreeWithTheFold(t *testing.T) {
	emitRepo(t)
	start, _ := emitCapture(t, "--type", "handoff", "--area", "x", "start")
	a, _ := emitCapture(t, "--type", "handoff", "--area", "x", "--refs", start, "A")
	note, _ := emitCapture(t, "--type", "note", "--area", "x", "a note")
	unknown := mintID(t)

	hub, ws, err := resolveContext()
	if err != nil {
		t.Fatal(err)
	}
	events, err := event.NewStore(hub, ws.RepoKey).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	p, x := splitHandoffRefs(events, []string{unknown, note, a, start})
	if want := ulidSorted(a, start); strings.Join(p, ", ") != want {
		t.Errorf("P = %v, want the handoffs among the refs, ascending: %s", p, want)
	}
	if want := ulidSorted(note, unknown); strings.Join(x, ", ") != want {
		t.Errorf("X = %v, want the rest, ascending: %s", x, want)
	}

	// The echo's `replaces` is what the fold retires: after emitting, every
	// element of P below the new id is retired by it, and nothing else is.
	stdout, stderr := emitOut(t, "--type", "handoff", "--area", "x", "--refs", a+","+start, "folds both")
	newID := strings.TrimSuffix(stdout, "\n")
	// A is live and named, so it is retired by this handoff and not "beside" it:
	// START's report line must not claim that A stays live.
	wantStderr := "ℹ " + start + " is no longer live (superseded by " + a + "); naming it retires nothing more.\n" +
		"→ " + ws.RepoKey + " · " + ws.ID + "\n" +
		"handoff " + newID + ": replaces " + ulidSorted(a, start) + "\n"
	if stderr != wantStderr {
		t.Fatalf("stderr = %q, want %q", stderr, wantStderr)
	}
	after, err := event.NewStore(hub, ws.RepoKey).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	if n := assertStderrAgreesWithFold(t, stderr, events, after); n != 2 {
		t.Errorf("checked %d claims against the fold, want 2 (one report line, one echo)", n)
	}
	proj := render.Fold(after)
	// A was live: the new handoff is what retired it. START was already retired by
	// A, and the lowest retiring event stands, so naming it again changes nothing.
	if got := proj.Retired[a]; got.By != newID || got.Verb != render.VerbSuperseded {
		t.Errorf("Retired[%s] = %+v, want superseded by %s (the fold retires what the echo says)", a, got, newID)
	}
	if got := proj.Retired[start]; got.By != a {
		t.Errorf("Retired[%s].By = %q, want %s (the lowest retiring event stands)", start, got.By, a)
	}
	if got := proj.ResumeHandoffs[ws.ID]; len(got) != 1 || got[0].ID != newID {
		t.Errorf("live positions = %v, want only the new handoff", got)
	}
}

// The claims a handoff's stderr makes about liveness, in the three forms that say
// anything the fold can confirm. assertStderrAgreesWithFold checks each one.
var (
	reportReplacedBeside = regexp.MustCompile(`^ℹ ([0-9A-Z]{26}) was already replaced by ([0-9A-Z]{26}), which stays live beside this handoff\.$`)
	reportNoLongerLive   = regexp.MustCompile(`^ℹ ([0-9A-Z]{26}) is no longer live \((\w+) by ([0-9A-Z]{26})\); naming it retires nothing more\.$`)
	echoReplaces         = regexp.MustCompile(`^handoff ([0-9A-Z]{26}): replaces ([0-9A-Z, ]+)$`)
)

// assertStderrAgreesWithFold confirms every liveness claim in an emit's stderr
// against the fold of the log before the emit (what the report may speak of) and
// after it (what the echo may speak of). It returns how many claims it checked, so
// a caller can tell the helper was not vacuous.
func assertStderrAgreesWithFold(t *testing.T, stderr string, before, after []event.Event) (checked int) {
	t.Helper()
	pre, post := render.Fold(before), render.Fold(after)
	live := func(p render.Projection, id string) bool {
		for _, stack := range p.ResumeHandoffs {
			for _, h := range stack {
				if h.ID == id {
					return true
				}
			}
		}
		return false
	}
	for _, line := range stderrLines(stderr) {
		if m := reportReplacedBeside.FindStringSubmatch(line); m != nil {
			checked++
			id, by := m[1], m[2]
			if r := pre.Retired[id]; r.By != by || r.Verb != render.VerbSuperseded {
				t.Errorf("%q: the fold read before the append has Retired[%s] = %+v", line, id, r)
			}
			if !live(post, by) {
				t.Errorf("%q: %s is not live after the append, so it does not stay live beside the handoff", line, by)
			}
		} else if m := reportNoLongerLive.FindStringSubmatch(line); m != nil {
			checked++
			id, verb, by := m[1], m[2], m[3]
			if live(pre, id) {
				t.Errorf("%q: %s is live in the log as read", line, id)
			}
			if r := pre.Retired[id]; r.By != by || r.Verb != verb {
				t.Errorf("%q: the fold read before the append has Retired[%s] = %+v", line, id, r)
			}
		} else if m := echoReplaces.FindStringSubmatch(line); m != nil {
			checked++
			if !live(post, m[1]) {
				t.Errorf("%q: the new handoff is not live after the append", line)
			}
			for _, id := range strings.Split(m[2], ", ") {
				if live(post, id) {
					t.Errorf("%q: %s is still live after the append", line, id)
				}
				if _, gone := post.Retired[id]; !gone {
					t.Errorf("%q: the fold does not retire %s", line, id)
				}
			}
		}
	}
	return checked
}

// TestEmitReportAlongARefsChain is the session that does what the handoff command
// tells it: each checkpoint names the previous position AND every handoff it
// emitted earlier on the line. P, then Q refs P, then R refs P,Q, then S refs
// P,Q,R. At each step the whole stderr is pinned, and the fold must agree with
// every claim in it. The report must never say a position "stays live beside this
// handoff" when this handoff is the one retiring it.
func TestEmitReportAlongARefsChain(t *testing.T) {
	emitRepo(t)
	hub, ws, err := resolveContext()
	if err != nil {
		t.Fatalf("resolveContext: %v", err)
	}
	route := "→ " + ws.RepoKey + " · " + ws.ID + "\n"
	readLog := func() []event.Event {
		t.Helper()
		events, err := event.NewStore(hub, ws.RepoKey).ReadAll()
		if err != nil {
			t.Fatalf("read log: %v", err)
		}
		return events
	}
	superseded := func(id, by string) string {
		return "ℹ " + id + " is no longer live (superseded by " + by + "); naming it retires nothing more.\n"
	}
	step := func(body string, refs []string, report string, claims int) string {
		t.Helper()
		before := readLog()
		stdout, stderr := emitOut(t, "--type", "handoff", "--area", "x", "--refs", strings.Join(refs, ","), body)
		newID := strings.TrimSuffix(stdout, "\n")
		want := report + route + "handoff " + newID + ": replaces " + ulidSorted(refs...) + "\n"
		if stderr != want {
			t.Errorf("%s: stderr = %q, want %q", body, stderr, want)
		}
		if n := assertStderrAgreesWithFold(t, stderr, before, readLog()); n != claims {
			t.Errorf("%s: checked %d claims against the fold, want %d", body, n, claims)
		}
		if got := resumeStack(t); !reflect.DeepEqual(got, []string{newID}) {
			t.Errorf("%s: stack = %v, want only the new handoff [%s]", body, got, newID)
		}
		return newID
	}

	p, _ := emitCapture(t, "--type", "handoff", "--area", "x", "P")
	q := step("Q", []string{p}, "", 1)
	r := step("R", []string{p, q}, superseded(p, q), 2)
	step("S", []string{p, q, r}, superseded(p, q)+superseded(q, r), 3)
}

// healthLogText is the hook health log of the test's hub ("" when none has been
// written), for a case that must show a record was, or was not, added.
func healthLogText(t *testing.T) string {
	t.Helper()
	hub, _, err := resolveContext()
	if err != nil {
		t.Fatalf("resolveContext: %v", err)
	}
	raw, err := os.ReadFile(hook.HealthLogPath(hub))
	if err != nil && !os.IsNotExist(err) {
		t.Fatalf("read health log: %v", err)
	}
	return string(raw)
}

// TestEmitReportsNothingAboutAnEventThatIsNotWritten: the order of emit is read,
// guard, build and validate, report, append, then print the ULID and the echo and
// write the health records. A failure before the append must leave no health
// record about the event, and a failure of the validation must leave no report
// line either: the event never existed.
func TestEmitReportsNothingAboutAnEventThatIsNotWritten(t *testing.T) {
	// seed leaves a live position and one health record already in the hub, so
	// "unchanged" is a comparison with known content and not with absence.
	seed := func(t *testing.T) (pos string) {
		t.Helper()
		emitRepo(t)
		p, _ := emitCapture(t, "--type", "handoff", "--area", "x", "the position")
		pos, _ = emitCapture(t, "--type", "handoff", "--area", "x", "--refs", p+","+mintID(t), "continuing, one ref stale")
		if got := healthLogText(t); strings.Count(got, "\n") != 1 {
			t.Fatalf("setup: want exactly one health record, got %q", got)
		}
		return pos
	}

	t.Run("a validation failure prints only its error and logs nothing", func(t *testing.T) {
		pos := seed(t)
		healthBefore, logBefore := healthLogText(t), projectLog(t)

		var code int
		stdout, stderr := captureStreams(t, func() {
			code = runEmit([]string{"--type", "handoff", "--area", "x", "--risk", "low", "--refs", pos + "," + mintID(t), "a risk is not allowed on a handoff"})
		})
		if code != 1 || stdout != "" {
			t.Fatalf("exit = %d, stdout = %q; want 1 and no ULID\nstderr: %s", code, stdout, stderr)
		}
		if lines := stderrLines(stderr); len(lines) != 1 || !strings.HasPrefix(lines[0], "emit: ") || !strings.Contains(lines[0], "risk not allowed on type") {
			t.Errorf("stderr = %q, want the validation error and nothing else (no report line for an event that does not exist)", stderr)
		}
		if got := healthLogText(t); got != healthBefore {
			t.Errorf("the health log changed on a validation failure:\nbefore: %q\nafter:  %q", healthBefore, got)
		}
		if got := projectLog(t); string(got) != string(logBefore) {
			t.Errorf("the log changed on a validation failure")
		}
	})

	t.Run("an append failure leaves the health log unchanged", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("chmod permission bits do not gate writes on Windows")
		}
		if os.Geteuid() == 0 {
			t.Skip("root bypasses the permission bits this case needs")
		}
		pos := seed(t)
		hub, ws, err := resolveContext()
		if err != nil {
			t.Fatalf("resolveContext: %v", err)
		}
		logPath := event.NewStore(hub, ws.RepoKey).Path()
		// Readable but not writable: the read that checks --refs succeeds, the append fails.
		if err := os.Chmod(logPath, 0o400); err != nil {
			t.Fatalf("chmod log: %v", err)
		}
		t.Cleanup(func() { os.Chmod(logPath, 0o644) })
		healthBefore, logBefore := healthLogText(t), projectLog(t)
		unknown := mintID(t)

		var code int
		stdout, stderr := captureStreams(t, func() {
			code = runEmit([]string{"--type", "handoff", "--area", "x", "--refs", pos + "," + unknown, "continuing, one ref stale, log not writable"})
		})
		if code != 1 || stdout != "" {
			t.Fatalf("exit = %d, stdout = %q; want 1 and no ULID\nstderr: %s", code, stdout, stderr)
		}
		// The report is true of the log as read whether or not the append lands, so
		// it is printed; the echo is not, and neither is any health record.
		lines := stderrLines(stderr)
		wantReport := "ℹ " + unknown + " is not in this project's log; kept in refs as an unresolved cross-link."
		if len(lines) != 2 || lines[0] != wantReport || !strings.HasPrefix(lines[1], "emit: ") {
			t.Errorf("stderr = %q, want the report line and then the append error", stderr)
		}
		if got := healthLogText(t); got != healthBefore {
			t.Errorf("the health log changed on an append failure:\nbefore: %q\nafter:  %q", healthBefore, got)
		}
		if got := projectLog(t); string(got) != string(logBefore) {
			t.Errorf("the log changed on an append failure")
		}
	})
}
