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
		{"already superseded", func(t *testing.T, f logFixture) []string {
			by, _ := emitDecision(t, "--supersedes", f.dec, "the second version")
			t.Cleanup(func() {
				if got := activeDecisions(t); !reflect.DeepEqual(got, []string{by}) {
					t.Errorf("active decisions = %v, want [%s]", got, by)
				}
			})
			return append(decision, "--supersedes", f.dec, "the third version")
		}, "is no longer active: take it out of --supersedes (keep any other id there) and cite it in the body. 01"},
		{"already promoted", func(t *testing.T, f logFixture) []string {
			if code := runPromote([]string{f.dec, "--to", "docs/adr/0001-x.md"}); code != 0 {
				t.Fatalf("promote exit = %d", code)
			}
			return append(decision, "--supersedes", f.dec, "reverses it")
		}, "it was promoted to docs/adr/0001-x.md, which now carries it. Take it out of --supersedes (keep any other id there)"},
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
	replaceIt := func(want, not string) {
		t.Helper()
		code, stderr := emitRefused(t, "--type", "decision", "--area", "x", "--supersedes", f.dec, "reverses it")
		if code != 2 || !strings.Contains(stderr, want) || strings.Contains(stderr, not) {
			t.Errorf("exit = %d, stderr = %q; want 2, with %q and without %q", code, stderr, want, not)
		}
	}
	// No live marker carries it now, so there is no document to send the author to.
	replaceIt("its promotion was undone", "docs/wrong.md")
	if code := runPromote([]string{f.dec, "--to", "docs/right.md"}); code != 0 {
		t.Errorf("promoting again exits %d, want 0", code)
	}
	replaceIt("it was promoted to docs/right.md", "docs/wrong.md")
}

// TestRunEmitSupersedesNamesTheCurrentSuccessor: the way out of a refusal is the
// decision standing now, not the first link of a chain that would be refused in
// turn, and nothing at all when no decision stands at its end.
func TestRunEmitSupersedesNamesTheCurrentSuccessor(t *testing.T) {
	refusal := func(t *testing.T, target string) string {
		t.Helper()
		code, stderr := emitRefused(t, "--type", "decision", "--area", "x", "--supersedes", target, "replaces it")
		if code != 2 || !strings.Contains(stderr, "take it out of --supersedes") {
			t.Fatalf("exit = %d, stderr = %q; want 2 and the safe remedy", code, stderr)
		}
		return stderr
	}
	t.Run("a chain", func(t *testing.T) {
		f := newLogFixture(t)
		second, _ := emitDecision(t, "--supersedes", f.dec, "the second version")
		third, _ := emitDecision(t, "--supersedes", second, "the third version")
		if got := refusal(t, f.dec); !strings.Contains(got, "director show "+third) || strings.Contains(got, second) {
			t.Errorf("stderr = %q, want it to name %s and not the replaced %s", got, third, second)
		}
	})
	t.Run("a chain that ends in a document", func(t *testing.T) {
		f := newLogFixture(t)
		second, _ := emitDecision(t, "--supersedes", f.dec, "the second version")
		if code := runPromote([]string{second, "--to", "docs/x.md"}); code != 0 {
			t.Fatalf("promote exit = %d", code)
		}
		if got := refusal(t, f.dec); strings.Contains(got, "director show") {
			t.Errorf("stderr = %q, want no decision offered in its place", got)
		}
	})
	t.Run("a cycle in a merged log", func(t *testing.T) {
		newLogFixture(t)
		const a, b = "01J0000000000000000000000A", "01J0000000000000000000000B"
		for _, e := range [][2]string{{a, b}, {b, a}} {
			appendRawLines(t, mustMarshal(t, event.Event{ID: e[0], SchemaVersion: event.SchemaV1, Type: event.KindDecision, Workstream: "w", Body: "names the other", Refs: []string{e[1]}}))
		}
		if got := refusal(t, a); strings.Contains(got, "director show") {
			t.Errorf("stderr = %q, want no decision offered in its place", got)
		}
	})
}

// TestRunEmitSupersedesReportsEverythingRetired: an id a merged log holds twice
// retires both decisions, and a decision two documents carry names both.
func TestRunEmitSupersedesReportsEverythingRetired(t *testing.T) {
	t.Run("a reused id", func(t *testing.T) {
		f := newLogFixture(t)
		appendRawLines(t, mustMarshal(t, event.Event{ID: f.dec, SchemaVersion: event.SchemaV1, Type: event.KindDecision, Workstream: "w", Body: "same id, another decision"}))
		newID, stderr := emitDecision(t, "--supersedes", f.dec, "replaces both")
		if got := activeDecisions(t); !reflect.DeepEqual(got, []string{newID}) {
			t.Fatalf("active decisions = %v, want [%s]", got, newID)
		}
		if n := strings.Count(stderr, "supersedes "+f.dec); n != 2 || !strings.Contains(stderr, "same id, another decision") {
			t.Errorf("stderr = %q, want a line for each of the two", stderr)
		}
	})
	t.Run("two live promotions", func(t *testing.T) {
		f := newLogFixture(t)
		// Two promotes that raced: each was valid when it checked.
		for id, doc := range map[string]string{"01J0000000000000000000000A": "docs/a.md", "01J0000000000000000000000B": "docs/b.md"} {
			appendRawLines(t, mustMarshal(t, event.Event{ID: id, SchemaVersion: event.SchemaV1, Type: event.KindDecision, Status: event.StatusPromoted, PromotedTo: doc, Workstream: "w", Body: "promoted", Refs: []string{f.dec}}))
		}
		_, stderr := emitRefused(t, "--type", "decision", "--area", "x", "--supersedes", f.dec, "reverses it")
		if want := "it was promoted to docs/a.md, docs/b.md,"; !strings.Contains(stderr, want) {
			t.Errorf("stderr = %q, want %q", stderr, want)
		}
	})
}
