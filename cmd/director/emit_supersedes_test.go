package main

import (
	"reflect"
	"strings"
	"testing"

	"github.com/colinsurprenant/director/internal/event"
	"github.com/colinsurprenant/director/internal/render"
)

// activeDecisions is the ids of the project's active decisions, oldest first.
func activeDecisions(t *testing.T) []string {
	t.Helper()
	hub, ws, err := resolveContext()
	if err != nil {
		t.Fatalf("resolveContext: %v", err)
	}
	events, err := event.NewStore(hub, ws.RepoKey).ReadAll()
	if err != nil {
		t.Fatalf("read log: %v", err)
	}
	var ids []string
	for _, d := range render.Fold(events).Decisions {
		ids = append(ids, d.ID)
	}
	return ids
}

func emitDecision(t *testing.T, args ...string) (newID, stderr string) {
	t.Helper()
	return emitCapture(t, append([]string{"--type", "decision", "--area", "x"}, args...)...)
}

// TestRunEmitSupersedes: --supersedes retires exactly the decisions it names, on
// any workstream, stores them as refs (the shape the fold has always read), and
// says on stderr what each of them was.
func TestRunEmitSupersedes(t *testing.T) {
	f := newLogFixture(t)
	a, _ := emitDecision(t, "keep the cache in memory")
	b, _ := emitDecision(t, "--workstream", "sibling", "expire the cache hourly")
	kept, _ := emitDecision(t, "log every miss")

	newID, stderr := emitDecision(t, "--refs", f.item+","+f.pos, "--supersedes", b+","+a, "no cache at all")

	if got, want := storedEvent(t, newID).Refs, []string{f.item, f.pos, b, a}; !reflect.DeepEqual(got, want) {
		t.Errorf("stored refs = %v, want %v", got, want)
	}
	if got, want := activeDecisions(t), []string{f.dec, kept, newID}; !reflect.DeepEqual(got, want) {
		t.Errorf("active decisions = %v, want %v", got, want)
	}
	want := "supersedes " + b + " [x] expire the cache hourly\nsupersedes " + a + " [x] keep the cache in memory\n"
	if !strings.HasSuffix(stderr, want) {
		t.Errorf("stderr = %q, want it to end %q", stderr, want)
	}
	if got := resumeStack(t); !reflect.DeepEqual(got, []string{f.pos}) {
		t.Errorf("stack = %v, want the linked position untouched [%s]", got, f.pos)
	}
}

// TestRunEmitSupersedesEchoIsPlainText: a stored body can hold an escape sequence,
// and the line that confirms the replacement must not let it clear the screen.
func TestRunEmitSupersedesEchoIsPlainText(t *testing.T) {
	newLogFixture(t)
	old, _ := emitDecision(t, "before\x1b[2J\x1b[H\tafter")
	_, stderr := emitDecision(t, "--supersedes", old, "replaces it")
	if want := "supersedes " + old + " [x] before [2J [H after\n"; !strings.HasSuffix(stderr, want) {
		t.Errorf("stderr = %q, want it to end %q", stderr, want)
	}

	// A line another tool wrote can carry any kind: reads do not validate it.
	const alien = "01J0000000000000000000000A"
	appendRawLines(t, mustMarshal(t, event.Event{ID: alien, SchemaVersion: event.SchemaV1, Type: "note\x1b[2J", Workstream: "w", Body: "x"}))
	if _, stderr := emitRefused(t, "--type", "decision", "--area", "x", "--supersedes", alien, "replaces it"); !strings.Contains(stderr, "(kind: note [2J)") {
		t.Errorf("stderr = %q, want the kind without its escape sequence", stderr)
	}
}

// TestRunEmitDecisionRefsAreLinks: a decision's --refs retire nothing. One that
// names a decision used to supersede it without a word, so it is refused, with the
// link remedy ahead of the destructive one; the other kinds are ordinary links.
func TestRunEmitDecisionRefsAreLinks(t *testing.T) {
	const unknown = "01J0000000000000000000000Z"

	t.Run("links to other kinds are stored and retire nothing", func(t *testing.T) {
		f := newLogFixture(t)
		note, _ := emitCapture(t, "--type", "note", "--area", "x", "a finding")
		newID, stderr := emitDecision(t, "--refs", strings.Join([]string{f.item, note, f.pos}, ","), "follows from these")
		if got, want := activeDecisions(t), []string{f.dec, newID}; !reflect.DeepEqual(got, want) {
			t.Errorf("active decisions = %v, want %v", got, want)
		}
		if strings.Contains(stderr, "supersedes") {
			t.Errorf("stderr claims a supersession: %q", stderr)
		}
	})

	refused := func(t *testing.T, wantParts []string, args ...string) {
		t.Helper()
		before := activeDecisions(t)
		code, stderr := emitRefused(t, append([]string{"--type", "decision", "--area", "x"}, args...)...)
		if code != 2 {
			t.Errorf("exit = %d, want 2", code)
		}
		at := 0
		for _, part := range wantParts {
			i := strings.Index(stderr[at:], part)
			if i < 0 {
				t.Fatalf("stderr = %q, want %q after byte %d", stderr, part, at)
			}
			at += i
		}
		if got := activeDecisions(t); !reflect.DeepEqual(got, before) {
			t.Errorf("active decisions = %v, want %v unchanged", got, before)
		}
	}

	t.Run("an active decision", func(t *testing.T) {
		f := newLogFixture(t)
		refused(t, []string{"--refs cannot name a decision (" + f.dec + ")", "cite its ULID in the body, which retires nothing", "still active", "--supersedes"},
			"--refs", f.item+","+f.dec, "related to it")
	})
	t.Run("a decision already superseded", func(t *testing.T) {
		f := newLogFixture(t)
		emitDecision(t, "--supersedes", f.dec, "replaces it")
		refused(t, []string{"--refs cannot name a decision (" + f.dec + ")"}, "--refs", f.dec, "mentions it")
	})
	t.Run("the same id in both flags", func(t *testing.T) {
		f := newLogFixture(t)
		refused(t, []string{"--refs cannot name a decision (" + f.dec + ")"}, "--refs", f.dec, "--supersedes", f.dec, "replaces it")
	})
	t.Run("an id the log does not hold", func(t *testing.T) {
		newLogFixture(t)
		refused(t, []string{"does not hold (" + unknown + ")", "Cite them in the body"}, "--refs", unknown, "a typo")
	})
	t.Run("an id one line of which is a decision", func(t *testing.T) {
		f := newLogFixture(t)
		// Only a merged log holds a reused id. The fold reads either line.
		appendRawLines(t, mustMarshal(t, event.Event{ID: f.item, SchemaVersion: event.SchemaV1, Type: event.KindDecision, Workstream: "w", Body: "same id, a decision"}))
		refused(t, []string{"--refs cannot name a decision (" + f.item + ")"}, "--refs", f.item, "a link")
	})
}

// TestRunEmitSupersedesRefusals: every target must be an active decision, and the
// flag belongs to decisions, once, with an id.
func TestRunEmitSupersedesRefusals(t *testing.T) {
	const unknown = "01J0000000000000000000000Z"
	decision := []string{"--type", "decision", "--area", "x"}
	cases := []struct {
		name string
		args func(t *testing.T, f logFixture) []string
		want string
	}{
		{"an id the log does not hold", func(t *testing.T, f logFixture) []string {
			return append(decision, "--supersedes", unknown, "replaces it")
		}, "--supersedes id " + unknown + " is not in this project's log"},
		{"an open-item", func(t *testing.T, f logFixture) []string {
			return append(decision, "--supersedes", f.item, "replaces it")
		}, "is not a decision (kind: open-item)"},
		{"a handoff", func(t *testing.T, f logFixture) []string {
			return append(decision, "--supersedes", f.pos, "replaces it")
		}, "is not a decision (kind: handoff)"},
		{"one good target does not carry a bad one", func(t *testing.T, f logFixture) []string {
			return append(decision, "--supersedes", f.dec+","+f.item, "replaces both")
		}, "is not a decision (kind: open-item)"},
		{"on a note", func(t *testing.T, f logFixture) []string {
			return []string{"--type", "note", "--area", "x", "--supersedes", f.dec, "not a decision"}
		}, "--supersedes is valid only with --type decision"},
		{"on a handoff", func(t *testing.T, f logFixture) []string {
			return []string{"--type", "handoff", "--area", "x", "--supersedes", f.pos, "not a decision"}
		}, "--supersedes is valid only with --type decision"},
		{"empty", func(t *testing.T, f logFixture) []string {
			return append(decision, "--supersedes", "", "an unset variable")
		}, "emit: --supersedes needs at least one decision ULID"},
		{"given twice", func(t *testing.T, f logFixture) []string {
			return append(decision, "--supersedes", f.dec, "--supersedes", f.dec, "twice")
		}, "--supersedes given twice; pass one comma-separated list"},
		{"malformed", func(t *testing.T, f logFixture) []string {
			return append(decision, "--supersedes", f.dec[:10], "a short id")
		}, "invalid --supersedes id"},
		{"after the body", func(t *testing.T, f logFixture) []string {
			return append(decision, "the body", "--supersedes", f.dec)
		}, "flag --supersedes comes after the body"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newLogFixture(t)
			args := append([]string(nil), tc.args(t, f)...)
			code, stderr := emitRefused(t, args...)
			if code != 2 || !strings.Contains(stderr, tc.want) {
				t.Errorf("exit = %d, stderr = %q; want 2 and %q", code, stderr, tc.want)
			}
		})
	}
}

// TestRunEmitSupersedesAPromoteMarker: a mispointed promotion is undone by
// superseding its marker, which releases the decision for another promote.
func TestRunEmitSupersedesAPromoteMarker(t *testing.T) {
	f := newLogFixture(t)
	if code := runPromote([]string{f.dec, "--to", "docs/wrong.md"}); code != 0 {
		t.Fatalf("promote exit = %d", code)
	}
	markers := activeDecisions(t)
	if len(markers) != 1 {
		t.Fatalf("active decisions = %v, want the marker alone", markers)
	}
	undo, _ := emitDecision(t, "--supersedes", markers[0], "promoted to the wrong document")
	if got := activeDecisions(t); !reflect.DeepEqual(got, []string{undo}) {
		t.Errorf("active decisions = %v, want [%s]", got, undo)
	}
	if code := runPromote([]string{f.dec, "--to", "docs/right.md"}); code != 0 {
		t.Errorf("promoting again exits %d, want 0", code)
	}
}

// TestRunEmitSupersedesARetiredDecision: however the target left the active list,
// the refusal says the same: take it out, and search for what names it. It offers
// no other id and no document, because a wrong one costs a decision that holds.
func TestRunEmitSupersedesARetiredDecision(t *testing.T) {
	promote := func(t *testing.T, id, doc string) {
		t.Helper()
		if code := runPromote([]string{id, "--to", doc}); code != 0 {
			t.Fatalf("promote exit = %d", code)
		}
	}
	const a, b = "01J0000000000000000000000A", "01J0000000000000000000000B"
	cases := []struct {
		name   string
		retire func(t *testing.T, f logFixture) (target string)
	}{
		{"replaced, and its replacement too", func(t *testing.T, f logFixture) string {
			second, _ := emitDecision(t, "--supersedes", f.dec, "the second version")
			emitDecision(t, "--supersedes", second, "the third version")
			return f.dec
		}},
		{"promoted", func(t *testing.T, f logFixture) string {
			promote(t, f.dec, "docs/x.md")
			return f.dec
		}},
		{"retired by a link in an old log", func(t *testing.T, f logFixture) string {
			appendRawLines(t, mustMarshal(t, event.Event{ID: a, SchemaVersion: event.SchemaV1, Type: event.KindDecision, Workstream: "w", Body: "see also", Refs: []string{f.dec}}))
			return f.dec
		}},
		{"a circle in a merged log", func(t *testing.T, f logFixture) string {
			for _, e := range [][2]string{{a, b}, {b, a}} {
				appendRawLines(t, mustMarshal(t, event.Event{ID: e[0], SchemaVersion: event.SchemaV1, Type: event.KindDecision, Workstream: "w", Body: "names the other", Refs: []string{e[1]}}))
			}
			return a
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newLogFixture(t)
			kept, _ := emitDecision(t, "a decision that is still active")
			target := tc.retire(t, f)
			code, stderr := emitRefused(t, "--type", "decision", "--area", "x", "--supersedes", kept+","+target, "replaces both")
			want := "emit: --supersedes id " + target + " is no longer active: remove it (and the flag itself, if it was the only id) and cite it in this decision's body. " +
				"First see what became of it: director search --kind decision --limit 100 " + target + " shows the decisions that name it and their current status. " +
				"Some may only have linked to it; if one was itself replaced, search that one too, until nothing new turns up. " +
				"If yours replaces an active one whole, read that one in full (director show), name it in --supersedes, and restate what still holds. " +
				"If an active one promoted it to a document, change that document too\n"
			if code != 2 || stderr != want {
				t.Errorf("exit = %d, stderr = %q; want 2 and %q", code, stderr, want)
			}
		})
	}
}

// TestRunEmitSupersedesAReusedID: an id a merged log holds on two decisions
// retires both, so emit prints both.
func TestRunEmitSupersedesAReusedID(t *testing.T) {
	f := newLogFixture(t)
	appendRawLines(t, mustMarshal(t, event.Event{ID: f.dec, SchemaVersion: event.SchemaV1, Type: event.KindDecision, Workstream: "w", Body: "same id, another decision"}))
	newID, stderr := emitDecision(t, "--supersedes", f.dec, "replaces both")
	if got := activeDecisions(t); !reflect.DeepEqual(got, []string{newID}) {
		t.Fatalf("active decisions = %v, want [%s]", got, newID)
	}
	if n := strings.Count(stderr, "supersedes "+f.dec); n != 2 || !strings.Contains(stderr, "same id, another decision") {
		t.Errorf("stderr = %q, want a line for each of the two", stderr)
	}
}
