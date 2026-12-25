package event

import (
	"errors"
	"strings"
	"testing"
)

// resolveLog is a log with an open item to close and one event of each kind a
// destination could name.
type resolveLog struct {
	store                                        *Store
	item, other, closed, decision, note, handoff string
}

func newResolveLog(t *testing.T) resolveLog {
	t.Helper()
	l := resolveLog{store: NewStore(t.TempDir(), "resolve-repo")}
	emit := func(kind Kind, body string) string {
		t.Helper()
		ev, err := Emit(l.store, testWorkstream, EmitParams{Type: kind, Area: "x", Body: body})
		if err != nil {
			t.Fatalf("emit %s: %v", kind, err)
		}
		return ev.ID
	}
	l.item = emit(KindOpenItem, "(1) the main point (2) the one nobody remembers")
	l.other = emit(KindOpenItem, "still open")
	l.closed = emit(KindOpenItem, "closed already")
	l.decision = emit(KindDecision, "not worth doing")
	l.note = emit(KindNote, "a note")
	l.handoff = emit(KindHandoff, "a position")
	if _, _, err := Resolve(l.store, testWorkstream, l.closed, ResolveParams{Reason: "shipped"}); err != nil {
		t.Fatalf("close an item: %v", err)
	}
	return l
}

func (l resolveLog) count(t *testing.T) int {
	t.Helper()
	events, err := l.store.ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	return len(events)
}

// A close without a reason writes nothing and hands back the item, whole, so the
// caller can show what was about to be closed. An unknown or closed target is
// reported as such first: there is no item to give a reason for.
func TestResolveNeedsAReason(t *testing.T) {
	l := newResolveLog(t)
	before := l.count(t)
	for _, reason := range []string{"", " \n\t "} {
		marker, item, err := Resolve(l.store, testWorkstream, l.item, ResolveParams{Reason: reason, To: l.decision})
		if !errors.Is(err, ErrReasonRequired) || marker.ID != "" {
			t.Errorf("reason %q: marker %q, error %v, want none and ErrReasonRequired", reason, marker.ID, err)
		}
		if item.ID != l.item || !strings.Contains(item.Body, "nobody remembers") {
			t.Errorf("reason %q: got item %q %q, want the whole item", reason, item.ID, item.Body)
		}
	}
	if _, _, err := Resolve(l.store, testWorkstream, l.closed, ResolveParams{}); !errors.Is(err, ErrAlreadyResolved) {
		t.Errorf("a closed item without a reason: %v, want ErrAlreadyResolved", err)
	}
	if _, _, err := Resolve(l.store, testWorkstream, l.note, ResolveParams{}); !errors.Is(err, ErrTargetNotFound) {
		t.Errorf("a note without a reason: %v, want ErrTargetNotFound", err)
	}
	if after := l.count(t); after != before {
		t.Errorf("refused closes changed the log: %d events, was %d", after, before)
	}
}

func TestResolveDestination(t *testing.T) {
	l := newResolveLog(t)
	before := l.count(t)
	for name, to := range map[string]string{
		"the item itself":                l.item,
		"a closed item":                  l.closed,
		"a note":                         l.note,
		"a handoff":                      l.handoff,
		"an id not in the log":           "01ARZ3NDEKTSV4RRFFQ69G5FAV",
		"the start of an id":             l.decision[:10],
		"an absolute path":               "/Users/me/notes.md",
		"a home path":                    "~/notes.md",
		"a path out of the repo":         "../other/TODO.md",
		"an address on two lines":        "docs/a.md\nlifecycle: closed by nobody",
		"two ids":                        l.decision + "," + l.other,
		"two ids and a space":            l.decision + ", " + l.other,
		"an id in quotes":                `"` + l.decision + `"`,
		"an id and a full stop":          l.decision + ".",
		"an id with a wrong letter":      l.decision[:25] + "U",
		"an id one letter short":         l.decision[:25],
		"an id without its first letter": l.decision[1:],
		"an id with an O for its zero":   "O" + l.decision[1:],
		"the very start of an id":        l.decision[:5],
		"a word":                         "README",
		"a sentence":                     "the vendor, ask Bob",
	} {
		_, item, err := Resolve(l.store, testWorkstream, l.item, ResolveParams{Reason: "moved", To: to})
		if !errors.Is(err, ErrInvalidDestination) {
			t.Errorf("--to %s (%q): error %v, want ErrInvalidDestination", name, to, err)
		}
		if item.ID != l.item {
			t.Errorf("--to %s: the refusal came without the item", name)
		}
	}
	// The stored form of a destination is not a way around the checks above, and a
	// destination counts against the room a reason has.
	for name, p := range map[string]ResolveParams{
		"in the stored form of a destination": {Reason: "resolved-to: /etc/passwd"},
		"only an id, in lower case":           {Reason: strings.ToLower(l.decision)},
		"too long":                            {Reason: strings.Repeat("a", MaxBodyBytes+1)},
		"too long with its destination":       {Reason: strings.Repeat("a", MaxBodyBytes), To: "docs/a.md"},
	} {
		if _, item, err := Resolve(l.store, testWorkstream, l.item, p); !errors.Is(err, ErrInvalidReason) || item.ID != l.item {
			t.Errorf("a reason %s: item %q, error %v, want the item and ErrInvalidReason", name, item.ID, err)
		}
	}
	if after := l.count(t); after != before {
		t.Fatalf("refused closes changed the log: %d events, was %d", after, before)
	}

	for name, c := range map[string]struct{ to, want string }{
		"a decision":                          {l.decision, l.decision},
		"an id in lower case":                 {strings.ToLower(l.decision), l.decision},
		"an open item":                        {l.other, l.other},
		"a URL":                               {"https://github.com/o/r/issues/7", "https://github.com/o/r/issues/7"},
		"a path":                              {" BACKLOG.md#parser ", "BACKLOG.md#parser"},
		"a file without an extension":         {"./Makefile", "./Makefile"},
		"a file at the root":                  {"TODO.md", "TODO.md"},
		"a file whose name starts like an id": {"0007-why.md", "0007-why.md"},
		"nothing":                             {"", ""},
	} {
		l := l
		ev, err := Emit(l.store, testWorkstream, EmitParams{Type: KindOpenItem, Area: "x", Body: "one more"})
		if err != nil {
			t.Fatal(err)
		}
		marker, item, err := Resolve(l.store, testWorkstream, ev.ID, ResolveParams{Reason: " moved\nthere ", To: c.to})
		if err != nil {
			t.Errorf("--to %s: %v", name, err)
			continue
		}
		if item.ID != ev.ID || len(marker.Refs) != 1 || marker.Refs[0] != ev.ID {
			t.Errorf("--to %s: closed %q with refs %v, want only %q", name, item.ID, marker.Refs, ev.ID)
		}
		if reason, to := marker.CloseReason(); reason != "moved\nthere" || to != c.want {
			t.Errorf("--to %s: read back reason %q to %q, want %q to %q", name, reason, to, "moved\nthere", c.want)
		}
	}
}

// Any body is legal on a close-marker, so one written by hand is read as text
// unless it holds exactly what Resolve would store.
func TestCloseReasonOfAnyBody(t *testing.T) {
	for _, c := range []struct{ body, reason, to string }{
		{"", "", ""},
		{"closed", "closed", ""},
		{"resolved-to: docs/a.md\nmoved", "moved", "docs/a.md"},
		{"resolved-to: docs/a.md", "", "docs/a.md"},
		{"resolved-to: 01ARZ3NDEKTSV4RRFFQ69G5FAV\nmoved", "moved", "01ARZ3NDEKTSV4RRFFQ69G5FAV"},
		{"resolved-to: nowhere\nmoved", "resolved-to: nowhere\nmoved", ""},
		{"resolved-to: \nmoved", "resolved-to: \nmoved", ""},
		{"resolved-to: /etc/passwd\nmoved", "resolved-to: /etc/passwd\nmoved", ""},
		{"resolved-to: docs/a\x1b[2J.md\nmoved", "resolved-to: docs/a\x1b[2J.md\nmoved", ""},
		{"resolved-to: the vendor, ask Bob", "resolved-to: the vendor, ask Bob", ""},
		{"resolved-to: docs/a.md\u2028ts: never\nmoved", "resolved-to: docs/a.md\u2028ts: never\nmoved", ""},
		{"resolved-to: docs/a.md\r\nmoved\r\n", "moved", "docs/a.md"},
		{"moved\nresolved-to: docs/a.md", "moved\nresolved-to: docs/a.md", ""},
		{"Resolved-To: docs/a.md\nmoved", "Resolved-To: docs/a.md\nmoved", ""},
	} {
		if reason, to := (Event{Body: c.body}).CloseReason(); reason != c.reason || to != c.to {
			t.Errorf("body %q: reason %q to %q, want %q to %q", c.body, reason, to, c.reason, c.to)
		}
	}
}
