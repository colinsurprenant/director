package render

import (
	"fmt"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/colinsurprenant/director/internal/event"
)

// The era fixtures F1-F26 pin the fold's schema-2 rules one shape at a time.
// A fixture names its events by short labels ("A", "R", "N2"); the label's
// position in the fixture's names list fixes its id, so id order is written
// down rather than inferred. A superscript in the shape column becomes the era
// argument: 1 stamps schema_version 1, 2 stamps 2, 3 stamps 3, 0 stamps nothing.

// fev is one event of a fixture.
type fev struct {
	name   string
	kind   event.Kind
	ver    int // the schema_version stamped on the event
	ws     string
	refs   []string // labels
	status event.Status
}

func fH(name string, ver int, refs ...string) fev {
	return fev{name: name, kind: event.KindHandoff, ver: ver, refs: refs}
}

func fN(name string, ver int, refs ...string) fev {
	return fev{name: name, kind: event.KindNote, ver: ver, refs: refs}
}

func (f fev) on(ws string) fev { f.ws = ws; return f }

// fixtureIDs maps each label to a fixed-width synthetic id, ascending in the
// order the labels are listed.
func fixtureIDs(names []string) map[string]string {
	ids := make(map[string]string, len(names))
	for i, n := range names {
		ids[n] = fmt.Sprintf("01K%023d", i+1)
	}
	return ids
}

// build turns a fixture into events. names fixes id order and may list labels no
// event carries (an id a ref points at that the log does not hold yet).
func build(t *testing.T, names []string, evs []fev) []event.Event {
	t.Helper()
	ids := fixtureIDs(names)
	out := make([]event.Event, 0, len(evs))
	for _, e := range evs {
		id, ok := ids[e.name]
		if !ok {
			t.Fatalf("fixture event %q is not in the names list %v", e.name, names)
		}
		ws := e.ws
		if ws == "" {
			ws = "w"
		}
		ev := event.Event{ID: id, SchemaVersion: e.ver, Type: e.kind, Workstream: ws, Status: e.status, Body: e.name}
		for _, r := range e.refs {
			rid, ok := ids[r]
			if !ok {
				t.Fatalf("fixture ref %q of %q is not in the names list %v", r, e.name, names)
			}
			ev.Refs = append(ev.Refs, rid)
		}
		out = append(out, ev)
	}
	return out
}

// labelOf inverts fixtureIDs for readable failures.
func labelOf(names []string, id string) string {
	for n, v := range fixtureIDs(names) {
		if v == id {
			return n
		}
	}
	return "?" + id
}

// permutations calls fn with every ordering of events (Heap's algorithm). The
// fixtures hold at most seven events, so the sweep is at most 5040 folds.
func permutations(events []event.Event, fn func([]event.Event)) {
	a := append([]event.Event(nil), events...)
	var gen func(k int)
	gen = func(k int) {
		if k <= 1 {
			fn(a)
			return
		}
		gen(k - 1)
		for i := 0; i < k-1; i++ {
			if k%2 == 0 {
				a[i], a[k-1] = a[k-1], a[i]
			} else {
				a[0], a[k-1] = a[k-1], a[0]
			}
			gen(k - 1)
		}
	}
	gen(len(a))
}

// wantBy is the expected Retired entry of one handoff: the label that retired
// it and the verb.
type wantBy struct {
	by   string
	verb string
}

// era is one fixture and what the fold must make of it.
type eraCase struct {
	names []string
	evs   []fev
	live  []string // labels of every live handoff, all workstreams
	by    map[string]wantBy
	newer int // expected Projection.NewerSchema
	// extra, when set, asserts what the handoff-centred fields above cannot see
	// (decisions, open-items, the whole Retired map).
	extra func(t *testing.T, proj Projection)
}

// checkEra folds the fixture in the order given and in every permutation, and
// pins: the exact live set, the exact Retired entry of every handoff (an entry
// for each off-stack handoff, none for a live one, and the named By/verb where
// the fixture states one), and that every permutation yields the same
// Projection (F11).
func checkEra(t *testing.T, c eraCase) {
	t.Helper()
	events := build(t, c.names, c.evs)
	proj := Fold(events)

	live := map[string]bool{}
	var gotLive []string
	for _, stack := range proj.ResumeHandoffs {
		for _, ev := range stack {
			live[ev.ID] = true
			gotLive = append(gotLive, labelOf(c.names, ev.ID))
		}
	}
	sort.Strings(gotLive)
	wantLive := append([]string(nil), c.live...)
	sort.Strings(wantLive)
	if !reflect.DeepEqual(gotLive, wantLive) && !(len(gotLive) == 0 && len(wantLive) == 0) {
		t.Errorf("live handoffs = %v, want %v", gotLive, wantLive)
	}

	for _, ev := range events {
		if ev.Type != event.KindHandoff {
			continue
		}
		label := labelOf(c.names, ev.ID)
		r, retired := proj.Retired[ev.ID]
		switch {
		case live[ev.ID] && retired:
			t.Errorf("%s is live yet has a Retired entry %+v", label, r)
		case !live[ev.ID] && !retired:
			t.Errorf("%s is off the stack with no Retired entry (LifecycleOf would error)", label)
		}
		if lc, err := LifecycleOf(proj, ev); err != nil {
			t.Errorf("LifecycleOf(%s): %v", label, err)
		} else if live[ev.ID] && lc.State != StateResumable {
			t.Errorf("%s lifecycle = %q, want %q", label, lc.State, StateResumable)
		}
	}
	handoffs := map[string]bool{}
	for _, ev := range events {
		if ev.Type == event.KindHandoff {
			handoffs[ev.ID] = true
		}
	}
	for id, r := range proj.Retired {
		if !handoffs[id] || live[id] {
			t.Errorf("Retired holds a stray entry %s -> %+v", labelOf(c.names, id), r)
		}
	}
	for label, want := range c.by {
		id := fixtureIDs(c.names)[label]
		r, ok := proj.Retired[id]
		if !ok {
			t.Errorf("Retired[%s] missing, want by %s %s", label, want.by, want.verb)
			continue
		}
		if got := (wantBy{labelOf(c.names, r.By), r.Verb}); got != want {
			t.Errorf("Retired[%s] = by %s %s, want by %s %s", label, got.by, got.verb, want.by, want.verb)
		}
	}
	if proj.NewerSchema != c.newer {
		t.Errorf("NewerSchema = %d, want %d", proj.NewerSchema, c.newer)
	}
	if c.extra != nil {
		c.extra(t, proj)
	}

	permutations(events, func(p []event.Event) {
		if !reflect.DeepEqual(Fold(p), proj) {
			t.Fatalf("Projection depends on input order; this ordering folds differently:\n%s", dumpEvents(p))
		}
	})
}

func TestFoldEraF1TwoV2RootsStayLive(t *testing.T) {
	checkEra(t, eraCase{
		names: []string{"A", "B"},
		evs:   []fev{fH("A", 2), fH("B", 2)},
		live:  []string{"A", "B"},
	})
}

func TestFoldEraF2TwoV2HandoffsNamingOneParent(t *testing.T) {
	// P retires By the lower of the two namers, in either id order.
	checkEra(t, eraCase{
		names: []string{"P", "A", "B"},
		evs:   []fev{fH("P", 2), fH("A", 2, "P"), fH("B", 2, "P")},
		live:  []string{"A", "B"},
		by:    map[string]wantBy{"P": {"A", VerbSuperseded}},
	})
	checkEra(t, eraCase{
		names: []string{"P", "B", "A"},
		evs:   []fev{fH("P", 2), fH("A", 2, "P"), fH("B", 2, "P")},
		live:  []string{"A", "B"},
		by:    map[string]wantBy{"P": {"B", VerbSuperseded}},
	})
}

func TestFoldEraF3LaterHandoffNamingARetiredParent(t *testing.T) {
	// P was already retired by A; B naming it later retires nothing new, does
	// not replace A as the attribution, and stays live itself.
	checkEra(t, eraCase{
		names: []string{"P", "A", "B"},
		evs:   []fev{fH("P", 2), fH("A", 2, "P"), fH("B", 2, "P")},
		live:  []string{"A", "B"},
		by:    map[string]wantBy{"P": {"A", VerbSuperseded}},
	})
}

func TestFoldEraF4NoteConcludesExactlyTheNamedHandoff(t *testing.T) {
	// The middle handoff goes, the older and the newer stay: no high-water mark.
	checkEra(t, eraCase{
		names: []string{"X", "Y", "Z", "N"},
		evs:   []fev{fH("X", 2), fH("Y", 2), fH("Z", 2), fN("N", 2, "Y")},
		live:  []string{"X", "Z"},
		by:    map[string]wantBy{"Y": {"N", VerbConcluded}},
	})
	// The same with the note below every handoff: the note's id is irrelevant.
	checkEra(t, eraCase{
		names: []string{"N", "X", "Y", "Z"},
		evs:   []fev{fH("X", 2), fH("Y", 2), fH("Z", 2), fN("N", 2, "Y")},
		live:  []string{"X", "Z"},
		by:    map[string]wantBy{"Y": {"N", VerbConcluded}},
	})
}

func TestFoldEraF5NoteRefsToDecisionAndOpenItemRetireNothing(t *testing.T) {
	checkEra(t, eraCase{
		names: []string{"A", "B", "D", "O", "N"},
		evs: []fev{
			fH("A", 2), fH("B", 2),
			{name: "D", kind: event.KindDecision, ver: 2},
			{name: "O", kind: event.KindOpenItem, ver: 2, status: event.StatusOpen},
			fN("N", 2, "D", "O"),
		},
		live: []string{"A", "B"},
		extra: func(t *testing.T, proj Projection) {
			if len(proj.Retired) != 0 {
				t.Errorf("a note linking a decision and an open-item retired %+v", proj.Retired)
			}
			if len(proj.Decisions) != 1 || len(proj.OpenItems) != 1 {
				t.Errorf("decisions %d, open-items %d, want both to stay active", len(proj.Decisions), len(proj.OpenItems))
			}
		},
	})
}

func TestFoldEraF6RefAcrossWorkstreamsRetiresNothing(t *testing.T) {
	// K on w2 names H on w1: a cross-workstream cross-link. H stays live and K
	// is a root.
	checkEra(t, eraCase{
		names: []string{"H", "K"},
		evs:   []fev{fH("H", 2).on("w1"), fH("K", 2, "H").on("w2")},
		live:  []string{"H", "K"},
	})
}

func TestFoldEraF7ImplicitSweepSpansV1ButNotV2Roots(t *testing.T) {
	checkEra(t, eraCase{
		names: []string{"A", "B", "C"},
		evs:   []fev{fH("A", 1), fH("B", 2), fH("C", 1)},
		live:  []string{"B", "C"},
		by:    map[string]wantBy{"A": {"C", VerbSuperseded}},
	})
}

func TestFoldEraF8HighWaterMarkNeverReachesV2(t *testing.T) {
	// N¹ names H²: the v1 mark is H, so the v1 handoff below it goes, the v2
	// handoff below it stays, and H itself goes by the direct conclusion.
	checkEra(t, eraCase{
		names: []string{"A", "G", "H", "N"},
		evs:   []fev{fH("A", 1), fH("G", 2), fH("H", 2), fN("N", 1, "H")},
		live:  []string{"G"},
		by: map[string]wantBy{
			"A": {"N", VerbConcluded},
			"H": {"N", VerbConcluded},
		},
	})
}

func TestFoldEraF9ExplicitRefSuppressesTheImplicitMark(t *testing.T) {
	checkEra(t, eraCase{
		names: []string{"A", "H", "K"},
		evs:   []fev{fH("A", 1), fH("H", 2), fH("K", 1, "H")},
		live:  []string{"A", "K"},
		by:    map[string]wantBy{"H": {"K", VerbSuperseded}},
	})
}

func TestFoldEraF10RefAboveTheHandoffIsInert(t *testing.T) {
	// C names P but P's id is above C's: nothing is retired and C is a root.
	checkEra(t, eraCase{
		names: []string{"C", "P"},
		evs:   []fev{fH("P", 2), fH("C", 2, "P")},
		live:  []string{"C", "P"},
	})
}

func TestFoldEraF11PermutationInvarianceOnADenseMixedSet(t *testing.T) {
	// Seven events of mixed eras, every ordering folds to the same Projection
	// (checkEra sweeps all 5040).
	checkEra(t, eraCase{
		names: []string{"R", "S", "T", "U", "N", "M", "V"},
		evs: []fev{
			fH("R", 1), fH("S", 1, "R"), fH("T", 2, "S"), fH("U", 2),
			fN("N", 1, "S"), fN("M", 2, "U"), fH("V", 1),
		},
		live: []string{"T", "V"},
		by: map[string]wantBy{
			"R": {"S", VerbSuperseded},
			"S": {"T", VerbSuperseded},
			"U": {"M", VerbConcluded},
		},
	})
}

func TestFoldEraF12UnknownSchemaVersions(t *testing.T) {
	names := []string{"A", "B"}
	t.Run("absent and 0 fold as v1", func(t *testing.T) {
		// An absent schema_version decodes to 0; both read as era 1, so the
		// later ref-less handoff sweeps the earlier one.
		ids := fixtureIDs(names)
		line := fmt.Sprintf(`{"id":%q,"type":"handoff","workstream":"w","body":"A"}`, ids["A"])
		absent, err := event.Unmarshal([]byte(line))
		if err != nil {
			t.Fatalf("Unmarshal: %v", err)
		}
		if absent.SchemaVersion != 0 {
			t.Fatalf("an absent schema_version decoded to %d, want 0", absent.SchemaVersion)
		}
		b := build(t, names, []fev{fH("B", 0)})[0]
		proj := Fold([]event.Event{absent, b})
		if got := stackIDs(proj, "w"); !reflect.DeepEqual(got, []string{ids["B"]}) {
			t.Errorf("resume stack = %v, want only B (absent and 0 are era 1)", got)
		}
		if proj.NewerSchema != 0 {
			t.Errorf("NewerSchema = %d, want 0", proj.NewerSchema)
		}
		checkEra(t, eraCase{names: names, evs: []fev{fH("A", 0), fH("B", 0)}, live: []string{"B"}, by: map[string]wantBy{"A": {"B", VerbSuperseded}}})
	})
	t.Run("3 folds as v2 and is counted", func(t *testing.T) {
		// B³ is ref-less and retires nothing, exactly as a v2 root.
		checkEra(t, eraCase{
			names: names,
			evs:   []fev{fH("A", 2), fH("B", 3)},
			live:  []string{"A", "B"},
			newer: 1,
		})
		// And a v3 note concludes exactly the handoff it names.
		checkEra(t, eraCase{
			names: []string{"X", "Y", "N"},
			evs:   []fev{fH("X", 2), fH("Y", 2), fN("N", 3, "X")},
			live:  []string{"Y"},
			by:    map[string]wantBy{"X": {"N", VerbConcluded}},
			newer: 1,
		})
	})
}

func TestFoldEraF14NoteMapsStayPerEra(t *testing.T) {
	// A lower v2 note naming t must not hide the higher v1 note's pair from the
	// high-water mark: the mark is t through N1, so s goes by N1.
	checkEra(t, eraCase{
		names: []string{"R", "s", "t", "N2", "N1"},
		evs: []fev{
			fH("R", 1), fH("s", 1, "R"), fH("t", 1, "R"),
			fN("N2", 2, "t"), fN("N1", 1, "t"),
		},
		live: nil,
		by: map[string]wantBy{
			"t": {"N2", VerbConcluded},
			"s": {"N1", VerbConcluded},
			"R": {"s", VerbSuperseded},
		},
	})
}

func TestFoldEraF15ImplicitMarkSetBySupersededHandoff(t *testing.T) {
	checkEra(t, eraCase{
		names: []string{"A", "B", "C"},
		evs:   []fev{fH("A", 1), fH("B", 1), fH("C", 1, "B")},
		live:  []string{"C"},
		by: map[string]wantBy{
			"A": {"B", VerbSuperseded},
			"B": {"C", VerbSuperseded},
		},
	})
}

func TestFoldEraF16V2NoteConcludesAV1Handoff(t *testing.T) {
	checkEra(t, eraCase{
		names: []string{"R", "A", "B", "N"},
		evs:   []fev{fH("R", 1), fH("A", 1, "R"), fH("B", 1, "R"), fN("N", 2, "A")},
		live:  []string{"B"},
		by: map[string]wantBy{
			"A": {"N", VerbConcluded},
			"R": {"A", VerbSuperseded},
		},
	})
}

func TestFoldEraF17V1MarkNeverReachesALowerV2Handoff(t *testing.T) {
	checkEra(t, eraCase{
		names: []string{"G", "A", "N"},
		evs:   []fev{fH("G", 2), fH("A", 1), fN("N", 1, "A")},
		live:  []string{"G"},
		by:    map[string]wantBy{"A": {"N", VerbConcluded}},
	})
}

func TestFoldEraF18V1ImplicitSweepStaysOnItsWorkstreamAndEra(t *testing.T) {
	// The row as stated: K¹ on w1 names H² on w2, which is cross-linking, so K
	// is implicit on w1 and H is untouched.
	checkEra(t, eraCase{
		names: []string{"H", "K"},
		evs:   []fev{fH("H", 2).on("w2"), fH("K", 1, "H").on("w1")},
		live:  []string{"H", "K"},
	})
	// Added: below K on w1 sit a v1 and a v2 handoff. The implicit mark sweeps
	// only the v1 one, and the v2 handoff on w2 is never touched.
	checkEra(t, eraCase{
		names: []string{"P", "Q", "H", "K"},
		evs:   []fev{fH("P", 1).on("w1"), fH("Q", 2).on("w1"), fH("H", 2).on("w2"), fH("K", 1, "H").on("w1")},
		live:  []string{"Q", "H", "K"},
		by:    map[string]wantBy{"P": {"K", VerbSuperseded}},
	})
}

func TestFoldEraF19AttributionIsTheLowestOfThreePaths(t *testing.T) {
	// X¹ is retired by a supersession (B names it), a conclusion (N names it)
	// and the implicit mark (I is a ref-less handoff above it) at once. In each
	// of the six id orders of B, N and I above X, the By is whichever has the
	// lowest id, with its own verb.
	paths := map[string]struct {
		ev   fev
		verb string
	}{
		"B": {fH("B", 1, "X"), VerbSuperseded},
		"N": {fN("N", 1, "X"), VerbConcluded},
		"I": {fH("I", 1), VerbSuperseded},
	}
	for _, order := range []string{"BNI", "BIN", "NBI", "NIB", "IBN", "INB"} {
		t.Run(order, func(t *testing.T) {
			names := []string{"X"}
			evs := []fev{fH("X", 1)}
			for _, l := range order {
				names = append(names, string(l))
				evs = append(evs, paths[string(l)].ev)
			}
			first := string(order[0])
			c := eraCase{
				names: names, evs: evs,
				by: map[string]wantBy{"X": {first, paths[first].verb}},
			}
			// B names X and nothing names B, so it is live unless the implicit
			// mark of I sweeps it: that happens exactly when I is above B.
			if strings.Index(order, "I") > strings.Index(order, "B") {
				c.live = []string{"I"}
				c.by["B"] = wantBy{"I", VerbSuperseded}
			} else {
				c.live = []string{"B", "I"}
			}
			checkEra(t, c)
		})
	}
}

func TestFoldEraF20SelfRefAndHigherRefRetireNothing(t *testing.T) {
	checkEra(t, eraCase{
		names: []string{"H", "K", "L", "N"},
		evs: []fev{
			fH("H", 2, "H"),      // names itself
			fH("K", 2, "L"),      // names a higher id
			fH("L", 2),           //
			fN("N", 2, "N", "N"), // a note naming itself is not a handoff ref
		},
		live: []string{"H", "K", "L"},
	})
}

func TestFoldEraF21NoteNamingAnUnknownIDResolvesWhenItArrives(t *testing.T) {
	// A merged or hand-written log only: emit refuses to write this note.
	for _, names := range [][]string{{"U", "N"}, {"N", "U"}} {
		checkEra(t, eraCase{
			names: names,
			evs:   []fev{fN("N", 2, "U")},
		})
		checkEra(t, eraCase{
			names: names,
			evs:   []fev{fH("U", 2), fN("N", 2, "U")},
			by:    map[string]wantBy{"U": {"N", VerbConcluded}},
		})
	}
}

func TestFoldEraF22V2PositionIsNotRetiredByV1Marks(t *testing.T) {
	// P² is retired by Q²'s ref. The unguarded Pass 2 would have named X (the
	// v1 implicit mark) or N (the v1 conclusion) as P's retirer instead.
	checkEra(t, eraCase{
		names: []string{"P", "X", "N", "Q"},
		evs:   []fev{fH("P", 2), fH("X", 1), fN("N", 1, "X"), fH("Q", 2, "P")},
		live:  []string{"Q"},
		by: map[string]wantBy{
			"P": {"Q", VerbSuperseded},
			"X": {"N", VerbConcluded},
		},
	})
	// And the variant where X carries a qualifying ref (to W), so it is not
	// implicit: the unguarded Pass 2 would have named N, the concluding note, as
	// the one who retired P.
	checkEra(t, eraCase{
		names: []string{"W", "P", "X", "N", "Q"},
		evs:   []fev{fH("W", 1), fH("P", 2), fH("X", 1, "W"), fN("N", 1, "X"), fH("Q", 2, "P")},
		live:  []string{"Q"},
		by: map[string]wantBy{
			"P": {"Q", VerbSuperseded},
			"X": {"N", VerbConcluded},
			"W": {"X", VerbSuperseded},
		},
	})
}

func TestFoldEraF23V2HandoffNamesOneOfTwoV1Positions(t *testing.T) {
	checkEra(t, eraCase{
		names: []string{"R", "A", "A'", "B"},
		evs:   []fev{fH("R", 1), fH("A", 1, "R"), fH("A'", 1, "R"), fH("B", 2, "A")},
		live:  []string{"A'", "B"},
		by: map[string]wantBy{
			"A": {"B", VerbSuperseded},
			"R": {"A", VerbSuperseded},
		},
	})
}

func TestFoldEraF24RootNextToAV1Stack(t *testing.T) {
	checkEra(t, eraCase{
		names: []string{"R", "A", "A'", "B"},
		evs:   []fev{fH("R", 1), fH("A", 1, "R"), fH("A'", 1, "R"), fH("B", 2)},
		live:  []string{"A", "A'", "B"},
		by:    map[string]wantBy{"R": {"A", VerbSuperseded}},
	})
}

func TestFoldEraF25ExplicitV1StackBesideAV2Line(t *testing.T) {
	// D holds an explicit v1 stack (R replaced by A and B, each naming it); the
	// v2 line lineC is a root and its successor.
	checkEra(t, eraCase{
		names: []string{"R", "A", "B", "C", "C'"},
		evs: []fev{
			fH("R", 1).on("D"), fH("A", 1, "R").on("D"), fH("B", 1, "R").on("D"),
			fH("C", 2).on("lineC"), fH("C'", 2, "C").on("lineC"),
		},
		live: []string{"A", "B", "C'"},
		by: map[string]wantBy{
			"R": {"A", VerbSuperseded},
			"C": {"C'", VerbSuperseded},
		},
	})
}

func TestFoldEraF26NewerSchemaIsCountedAndLive(t *testing.T) {
	checkEra(t, eraCase{
		names: []string{"A", "X"},
		evs:   []fev{fH("A", 2), fH("X", 3)},
		live:  []string{"A", "X"},
		newer: 1,
	})
}

// TestFoldEraC17aNewerSchemaCountsEveryKind is C17(a): a schema-3 (or later) event of
// any kind is counted, and an event of an era the build knows is not.
func TestFoldEraC17aNewerSchemaCountsEveryKind(t *testing.T) {
	names := []string{"D", "O", "H", "N", "K", "L", "M"}
	events := build(t, names, []fev{
		{name: "D", kind: event.KindDecision, ver: 3},
		{name: "O", kind: event.KindOpenItem, ver: 4, status: event.StatusOpen},
		fH("H", 3),
		fN("N", 99),
		fH("K", 2),
		fN("L", 1),
		fN("M", 0),
	})
	if got := Fold(events).NewerSchema; got != 4 {
		t.Errorf("NewerSchema = %d, want 4 (decision, open-item, handoff and note of version 3 or later)", got)
	}
	if got := Fold(events[4:]).NewerSchema; got != 0 {
		t.Errorf("NewerSchema over versions 2, 1 and 0 = %d, want 0", got)
	}
}

// reusedIDLog is the pathological schema-1 log of the legacy-identity fixtures:
// one id X is a handoff on workstream a and again on workstream b (a reused id,
// which a hand-edited log or one written before the duplicate guard can hold),
// and a v1 note N names X. The fold keys a handoff's workstream by id, so only
// one of the two lines is the one the note's high-water mark lands on; which one
// follows the input order, and the old fold's answer is the oracle either way.
func reusedIDLog(t *testing.T, withV2Note bool) (events []event.Event, x string) {
	t.Helper()
	names := []string{"X", "N", "M"}
	evs := []fev{fH("X", 1).on("a"), fH("X", 1).on("b"), fN("N", 1, "X")}
	if withV2Note {
		evs = append(evs, fN("M", 2, "X"))
	}
	return build(t, names, evs), fixtureIDs(names)["X"]
}

// TestFoldEraReusedIDLegacyIdentity (fixture (a)): with a v1 note naming the
// reused id, the fold must keep exactly what the schema-1 fold keeps, in every
// input order. A v1 conclusion reaches a v1 handoff through the per-workstream
// high-water mark only, never through a per-id test, so the line on the
// workstream the mark did not land on stays live.
func TestFoldEraReusedIDLegacyIdentity(t *testing.T) {
	events, x := reusedIDLog(t, false)
	permutations(events, func(p []event.Event) {
		got, want := Fold(p), foldV1Reference(p)
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("Fold differs from the frozen schema-1 fold on a reused id:\n got %+v\nwant %+v\n%s", got, want, dumpEvents(p))
		}
		if bf := bruteForceFold(p); !reflect.DeepEqual(stacksOf(got), bf.stacks) {
			t.Fatalf("Fold stacks %v, brute force %v\n%s", stacksOf(got), bf.stacks, dumpEvents(p))
		}
		live := 0
		for _, stack := range got.ResumeHandoffs {
			for _, ev := range stack {
				if ev.ID == x {
					live++
				}
			}
		}
		if live != 1 {
			t.Fatalf("%d of the two lines of the reused id are live, want exactly one (the other carries the mark)\n%s", live, dumpEvents(p))
		}
	})
}

// TestFoldEraReusedIDNamedByV2Note (fixture (b)): the same log plus a schema-2
// note naming X. A v2 note concludes the id directly, so neither line of it is
// live in any input order, and the Projection still agrees with the brute-force
// transcription.
func TestFoldEraReusedIDNamedByV2Note(t *testing.T) {
	events, x := reusedIDLog(t, true)
	permutations(events, func(p []event.Event) {
		got := Fold(p)
		for ws, stack := range got.ResumeHandoffs {
			for _, ev := range stack {
				if ev.ID == x {
					t.Fatalf("the reused id is live on %s although a v2 note names it\n%s", ws, dumpEvents(p))
				}
			}
		}
		if _, ok := got.Retired[x]; !ok {
			t.Fatalf("the reused id has no Retired entry\n%s", dumpEvents(p))
		}
		want := bruteForceFold(p)
		if !reflect.DeepEqual(stacksOf(got), want.stacks) {
			t.Fatalf("Fold stacks %v, brute force %v\n%s", stacksOf(got), want.stacks, dumpEvents(p))
		}
		if got.Retired[x] != want.retired[x] {
			t.Fatalf("Retired[X] = %+v, brute force %+v\n%s", got.Retired[x], want.retired[x], dumpEvents(p))
		}
	})
}

// stacksOf flattens a Projection's resume stacks to ws -> ids.
func stacksOf(proj Projection) map[string][]string {
	out := map[string][]string{}
	for ws, stack := range proj.ResumeHandoffs {
		for _, ev := range stack {
			out[ws] = append(out[ws], ev.ID)
		}
	}
	return out
}
