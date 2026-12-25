package event

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// seedWithNewer appends one open-item, one decision and n schema-3 notes to a fresh
// store. The writer refuses a version it does not know, so the newer lines are
// written to the file directly. It returns the store and the two targets.
func seedWithNewer(t *testing.T, n int) (store *Store, item, dec string) {
	t.Helper()
	store = NewStore(t.TempDir(), "newer-repo")
	i, err := Emit(store, testWorkstream, EmitParams{Type: KindOpenItem, Area: "x", Risk: RiskLow, Body: "a loose end"})
	if err != nil {
		t.Fatalf("seed open-item: %v", err)
	}
	d, err := Emit(store, testWorkstream, EmitParams{Type: KindDecision, Area: "x", Risk: RiskLow, Body: "a decision"})
	if err != nil {
		t.Fatalf("seed decision: %v", err)
	}
	var b strings.Builder
	for k := 0; k < n; k++ {
		line, err := Marshal(Event{ID: mustID(t), SchemaVersion: 3, Type: KindNote, Workstream: testWorkstream, Body: "from a newer director"})
		if err != nil {
			t.Fatal(err)
		}
		b.Write(line)
		b.WriteString("\n")
	}
	f, err := os.OpenFile(store.Path(), os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, err := f.WriteString(b.String()); err != nil {
		t.Fatal(err)
	}
	return store, i.ID, d.ID
}

func readLog(t *testing.T, store *Store) []byte {
	t.Helper()
	b, err := os.ReadFile(store.Path())
	if err != nil {
		t.Fatalf("read %s: %v", filepath.Base(store.Path()), err)
	}
	return b
}

// TestResolveAndPromoteRefuseANewerLog: a log that holds an event of era "newer"
// is refused with a typed error carrying the count, before the target is looked
// at, and the log is untouched. Without the newer events the same calls succeed.
func TestResolveAndPromoteRefuseANewerLog(t *testing.T) {
	store, item, dec := seedWithNewer(t, 2)
	before := readLog(t, store)

	for name, call := range map[string]func() (Event, error){
		"Resolve": func() (Event, error) {
			m, _, err := Resolve(store, testWorkstream, item, ResolveParams{})
			return m, err
		},
		"Resolve, bad target": func() (Event, error) {
			m, _, err := Resolve(store, testWorkstream, mustID(t), ResolveParams{})
			return m, err
		},
		"Promote":             func() (Event, error) { return Promote(store, testWorkstream, []string{dec}, "docs/x.md") },
		"Promote, bad target": func() (Event, error) { return Promote(store, testWorkstream, []string{mustID(t)}, "docs/x.md") },
	} {
		_, err := call()
		if !errors.Is(err, ErrNewerSchema) {
			t.Errorf("%s: err = %v, want one matching ErrNewerSchema", name, err)
			continue
		}
		var ns *NewerSchemaError
		if !errors.As(err, &ns) || ns.N != 2 {
			t.Errorf("%s: err = %v, want a *NewerSchemaError with N = 2", name, err)
		}
		if !strings.Contains(err.Error(), "2 event(s) from a newer director (schema ≥3)") {
			t.Errorf("%s: message = %q, want it to carry the count and the schema", name, err)
		}
	}
	if after := readLog(t, store); string(after) != string(before) {
		t.Errorf("a refused write changed the log:\nbefore: %q\nafter:  %q", before, after)
	}

	// A different error is not a newer-schema one.
	if errors.Is(ErrTargetNotFound, ErrNewerSchema) {
		t.Error("ErrTargetNotFound must not match ErrNewerSchema")
	}

	current, citem, cdec := seedWithNewer(t, 0)
	if _, _, err := Resolve(current, testWorkstream, citem, ResolveParams{Reason: "shipped"}); err != nil {
		t.Errorf("Resolve on a current log: %v", err)
	}
	if _, err := Promote(current, testWorkstream, []string{cdec}, "docs/x.md"); err != nil {
		t.Errorf("Promote on a current log: %v", err)
	}
}

func TestNewerCount(t *testing.T) {
	events := []Event{
		{SchemaVersion: 0}, {SchemaVersion: 1}, {SchemaVersion: 2},
		{SchemaVersion: 3}, {SchemaVersion: 4}, {SchemaVersion: 99},
	}
	if got := NewerCount(events); got != 3 {
		t.Errorf("NewerCount = %d, want 3 (versions 3, 4 and 99)", got)
	}
	if got := NewerCount(events[:3]); got != 0 {
		t.Errorf("NewerCount over versions 0, 1 and 2 = %d, want 0", got)
	}
	if got := NewerCount(nil); got != 0 {
		t.Errorf("NewerCount(nil) = %d, want 0", got)
	}
}

// TestValidWorkstreamName pins the one definition Validate and the CLI share.
func TestValidWorkstreamName(t *testing.T) {
	for name, want := range map[string]bool{
		"director-main-7f3a2b":        true,
		"a.b_c-d":                     true,
		".hidden":                     true,
		"...":                         true,
		strings.Repeat("a", 200):      true,
		"":                            false,
		".":                           false,
		"..":                          false,
		"a b":                         false,
		"a/b":                         false,
		"a\nb":                        false,
		"café":                        false,
		"trailing-newline\n":          false,
		"[bracket]":                   false,
		strings.Repeat("a", 5) + "\t": false,
	} {
		if got := ValidWorkstreamName(name); got != want {
			t.Errorf("ValidWorkstreamName(%q) = %t, want %t", name, got, want)
		}
	}
}
