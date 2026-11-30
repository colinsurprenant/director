package render

import (
	"fmt"
	"math/rand"
	"reflect"
	"sort"
	"testing"

	"github.com/colinsurprenant/director/internal/event"
)

// TestFoldMixedEraProperty (P1) is the seeded property test of the fold's two
// eras. Every real log is schema 1, so the legacy replay cannot say anything
// about mixed eras, and the F fixtures are hand-picked. P1 has three parts:
//
//   - foldV1Reference, a frozen copy of the fold that shipped before schema 2
//     (fold_v1_reference_test.go): the v1 oracle;
//   - bruteForceFold below, a direct transcription of the rules in terms of
//     literal sets and nested loops that shares no helper with fold.go;
//   - mixedEraLog, a generator whose coverage of every shape is counted and
//     required, so a later change to it cannot quietly empty the property.
//
// Both seeds and sizes are fixed so a failure reproduces: the report names the
// seed and the trial.
func TestFoldMixedEraProperty(t *testing.T) {
	var shapes shapeCounts
	for _, seed := range []int64{1, 42, 2026} {
		r := rand.New(rand.NewSource(seed))
		for trial := 0; trial < 2000; trial++ {
			events := mixedEraLog(r)
			shapes.add(events)
			checkMixedEraLog(t, seed, trial, events)
		}
	}
	shapes.report(t)
}

// checkMixedEraLog runs the five assertions on one log. Each log is folded from
// a shuffle, so order-independence rides along on every trial.
func checkMixedEraLog(t *testing.T, seed int64, trial int, events []event.Event) {
	t.Helper()
	fail := func(format string, args ...any) {
		t.Helper()
		t.Fatalf("seed %d trial %d: %s\n%s", seed, trial, fmt.Sprintf(format, args...), dumpMixed(events))
	}
	proj := Fold(shuffled(events, seed*100003+int64(trial)))

	// 1. v1 identity: the era-1 events alone fold exactly as the frozen fold does.
	var era1 []event.Event
	for _, ev := range events {
		if event.Era(ev) == 1 {
			era1 = append(era1, ev)
		}
	}
	if got, want := Fold(shuffled(era1, seed+int64(trial))), foldV1Reference(era1); !reflect.DeepEqual(got, want) {
		fail("v1 identity: Fold of the era-1 events =\n%+v\nfoldV1Reference =\n%+v", got, want)
	}

	// 2. Mixed-era correctness against the brute-force transcription of the rules.
	want := bruteForceFold(events)
	gotStacks := map[string][]string{}
	for ws, stack := range proj.ResumeHandoffs {
		for _, ev := range stack {
			gotStacks[ws] = append(gotStacks[ws], ev.ID)
		}
	}
	if !reflect.DeepEqual(gotStacks, want.stacks) {
		fail("resume stacks = %v, brute force = %v", gotStacks, want.stacks)
	}
	if !equalIDs(proj.ConcludedHandoffs, want.concluded) {
		fail("ConcludedHandoffs = %v, brute force = %v", proj.ConcludedHandoffs, want.concluded)
	}
	if !equalIDs(proj.SupersededHandoffs, want.superseded) {
		fail("SupersededHandoffs = %v, brute force = %v", proj.SupersededHandoffs, want.superseded)
	}
	gotHandoffRetired := map[string]Retirement{}
	for id, r := range proj.Retired {
		if _, isHandoff := want.handoffWS[id]; isHandoff {
			gotHandoffRetired[id] = r
		}
	}
	if !reflect.DeepEqual(gotHandoffRetired, want.retired) {
		fail("handoff Retired = %+v, brute force = %+v", gotHandoffRetired, want.retired)
	}
	// The rules with no era: decisions, open-items, notes, the handoff list and
	// every non-handoff retirement equal the frozen fold's reading of the whole log.
	ref := foldV1Reference(events)
	if !reflect.DeepEqual(proj.Decisions, ref.Decisions) || !reflect.DeepEqual(proj.OpenItems, ref.OpenItems) ||
		!reflect.DeepEqual(proj.Notes, ref.Notes) || !reflect.DeepEqual(proj.Handoffs, ref.Handoffs) {
		fail("decisions, open-items, notes or handoffs differ from the frozen fold")
	}
	for id, r := range ref.Retired {
		if _, isHandoff := want.handoffWS[id]; isHandoff {
			continue
		}
		if got, ok := proj.Retired[id]; !ok || got != r {
			fail("Retired[%s] = %+v (present %v), frozen fold = %+v", id, got, ok, r)
		}
	}
	for id, r := range proj.Retired {
		if _, isHandoff := want.handoffWS[id]; isHandoff {
			continue
		}
		if _, ok := ref.Retired[id]; !ok {
			fail("Retired[%s] = %+v has no counterpart in the frozen fold", id, r)
		}
	}
	newer := 0
	for _, ev := range events {
		if ev.SchemaVersion == 3 {
			newer++
		}
	}
	if proj.NewerSchema != newer {
		fail("NewerSchema = %d, want %d", proj.NewerSchema, newer)
	}

	// 3. Named retirement: every off-stack handoff that is not era 1 was retired
	// by an event that has it in its refs. An era-1 mark leaking onto a v2
	// position names a mark, not an event that named it, and fails here.
	byID := map[string]event.Event{}
	for _, ev := range events {
		byID[ev.ID] = ev
	}
	live := map[string]bool{}
	for _, stack := range proj.ResumeHandoffs {
		for _, ev := range stack {
			live[ev.ID] = true
		}
	}
	for _, ev := range events {
		if ev.Type != event.KindHandoff {
			continue
		}
		// 4. Every off-stack handoff of either era has a Retired entry, so
		// LifecycleOf never errors.
		if _, err := LifecycleOf(proj, ev); err != nil {
			fail("LifecycleOf(%s): %v", ev.ID, err)
		}
		if live[ev.ID] || event.Era(ev) == 1 {
			continue
		}
		r, ok := proj.Retired[ev.ID]
		if !ok {
			fail("off-stack %s handoff %s has no Retired entry", "era-2", ev.ID)
		}
		namer, ok := byID[r.By]
		if !ok || !containsString(namer.Refs, ev.ID) {
			fail("era-2 handoff %s is retired By %s, which does not name it in its refs", ev.ID, r.By)
		}
	}

	// 5. A second, different shuffle folds to the same Projection.
	if again := Fold(shuffled(events, seed*7919+int64(trial)+1)); !reflect.DeepEqual(again, proj) {
		fail("a second shuffle folds differently")
	}
}

func equalIDs(a, b []string) bool {
	return len(a) == len(b) && (len(a) == 0 || reflect.DeepEqual(a, b))
}

func containsString(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

// bruteResult is what bruteForceFold decides.
type bruteResult struct {
	handoffWS  map[string]string
	stacks     map[string][]string
	concluded  []string
	superseded []string
	retired    map[string]Retirement // handoffs only, by id
}

// bruteForceFold transcribes the retirement rules directly: H, S, C1, C2, M1
// and I1 as literal sets built with nested loops, live(h) by its formula, and
// each attribution as "the lowest id among the candidates". It shares no helper
// with fold.go (not retire, not nextImplicit, not the note maps) and keeps no
// first-seen map. era(e) is 1 for a schema_version of at most 1, 2 for 2, and
// "newer" for more; every era but 1 follows the era-2 rules.
//
// It works line by line, so a reused id (the same handoff id on two lines, as a
// hand-edited log can hold) has a defined answer too. The one fact a reused id
// needs is ws(id): the workstream of the LAST handoff line carrying the id in
// the slice, which is the fold's own convention (its stable sort keeps input
// order among equal ids, so the input order is part of the input).
//
// The survival rule it transcribes, per handoff line h:
//
//	S-targeted(h)                       -> not live
//	era(h) = 1: live iff no era-2 note names h, and h > M1[ws] and h >= I1[ws]
//	            (a schema-1 note reaches a schema-1 handoff only through M1)
//	era(h) != 1: live iff no note of any era names h
func bruteForceFold(events []event.Event) bruteResult {
	return bruteForceFoldWithQuirk(events, nil)
}

// wsID names a handoff id within one workstream.
type wsID struct{ ws, id string }

// bruteForceFoldWithQuirk is bruteForceFold with the one legacy behavior schema-1
// identity keeps on purpose (see the quirk note in TestFoldReusedIDProperty): for
// a handoff line whose (workstream, id) is in quirk, the I1 candidate, "the lowest
// schema-1 implicit handoff above h", is h's own id, because nextImplicit steps
// past one equal id and lands on the second line that carries it. That is the
// only place the quirk reaches; every other candidate of that handoff, and every
// path of every other handoff, is decided as bruteForceFold decides it, so a
// retirement By that is not the quirk's self-retirement is a difference.
func bruteForceFoldWithQuirk(events []event.Event, quirk map[wsID]bool) bruteResult {
	era1 := func(e event.Event) bool { return e.SchemaVersion <= 1 }

	isH := map[string]bool{}
	wsOf := map[string]string{}
	for _, e := range events {
		if e.Type == event.KindHandoff {
			isH[e.ID] = true
			wsOf[e.ID] = e.Workstream
		}
	}

	type pair struct{ target, by string }
	var S, C1, C2 []pair
	// qualifies: ref r of handoff line b is a supersession ref.
	qualifies := func(b event.Event, r string) bool {
		return isH[r] && wsOf[r] == b.Workstream && r < b.ID
	}
	for _, b := range events {
		if b.Type != event.KindHandoff {
			continue
		}
		for _, r := range b.Refs {
			if qualifies(b, r) {
				S = append(S, pair{r, b.ID})
			}
		}
	}
	for _, n := range events {
		if n.Type != event.KindNote {
			continue
		}
		for _, r := range n.Refs {
			if !isH[r] {
				continue
			}
			if era1(n) {
				C1 = append(C1, pair{r, n.ID})
			} else {
				C2 = append(C2, pair{r, n.ID})
			}
		}
	}

	// M1[w]: the highest handoff a schema-1 note names, by the TARGET's workstream.
	M1 := map[string]string{}
	for _, c := range C1 {
		if w := wsOf[c.target]; c.target > M1[w] {
			M1[w] = c.target
		}
	}
	// lineHasSRef: this handoff line names a qualifying position.
	lineHasSRef := func(b event.Event) bool {
		for _, r := range b.Refs {
			if qualifies(b, r) {
				return true
			}
		}
		return false
	}
	// I1[w]: the highest schema-1 handoff line of w that names no qualifying position.
	I1 := map[string]string{}
	for _, b := range events {
		if b.Type == event.KindHandoff && era1(b) && !lineHasSRef(b) && b.ID > I1[b.Workstream] {
			I1[b.Workstream] = b.ID
		}
	}

	inSet := func(set []pair, h string) bool {
		for _, p := range set {
			if p.target == h {
				return true
			}
		}
		return false
	}
	live := func(h event.Event) bool {
		if inSet(S, h.ID) {
			return false
		}
		if era1(h) {
			return !inSet(C2, h.ID) && h.ID > M1[h.Workstream] && h.ID >= I1[h.Workstream]
		}
		return !inSet(C1, h.ID) && !inSet(C2, h.ID)
	}

	res := bruteResult{
		handoffWS: wsOf,
		stacks:    map[string][]string{},
		retired:   map[string]Retirement{},
	}
	for _, h := range events {
		if h.Type != event.KindHandoff {
			continue
		}
		if inSet(C1, h.ID) || inSet(C2, h.ID) {
			res.concluded = append(res.concluded, h.ID)
		}
		if inSet(S, h.ID) {
			res.superseded = append(res.superseded, h.ID)
		}
		if live(h) {
			res.stacks[h.Workstream] = append(res.stacks[h.Workstream], h.ID)
			continue
		}
		var cands []Retirement
		// S-by: the lowest handoff naming it, superseded.
		for _, s := range S {
			if s.target == h.ID {
				cands = append(cands, Retirement{By: s.by, Verb: VerbSuperseded})
			}
		}
		// Note-by: the lowest note naming it, concluded. For a schema-2 handoff a
		// note of either era counts; for a schema-1 handoff only a schema-2 note
		// (a schema-1 note's reach is the M1 note below).
		for _, c := range C2 {
			if c.target == h.ID {
				cands = append(cands, Retirement{By: c.by, Verb: VerbConcluded})
			}
		}
		if !era1(h) {
			for _, c := range C1 {
				if c.target == h.ID {
					cands = append(cands, Retirement{By: c.by, Verb: VerbConcluded})
				}
			}
		}
		if era1(h) {
			// The M1 note: any schema-1 note naming a handoff of this workstream at
			// or above h, when h is at or below the mark.
			if h.ID <= M1[h.Workstream] {
				for _, c := range C1 {
					if wsOf[c.target] == h.Workstream && c.target >= h.ID {
						cands = append(cands, Retirement{By: c.by, Verb: VerbConcluded})
					}
				}
			}
			// The I1 handoff: the lowest schema-1 implicit handoff above h, when h
			// is below the mark.
			if h.ID < I1[h.Workstream] {
				if quirk[wsID{h.Workstream, h.ID}] {
					cands = append(cands, Retirement{By: h.ID, Verb: VerbSuperseded})
				} else {
					for _, o := range events {
						if o.Type == event.KindHandoff && era1(o) && !lineHasSRef(o) && o.Workstream == h.Workstream && o.ID > h.ID {
							cands = append(cands, Retirement{By: o.ID, Verb: VerbSuperseded})
						}
					}
				}
			}
		}
		best := cands[0]
		for _, c := range cands[1:] {
			if c.By < best.By {
				best = c
			}
		}
		// A reused id retires once, by the lowest of every line's candidates.
		if cur, ok := res.retired[h.ID]; !ok || best.By < cur.By {
			res.retired[h.ID] = best
		}
	}
	// The lists and stacks are built line by line; sort them for comparison.
	sort.Strings(res.concluded)
	sort.Strings(res.superseded)
	for _, ids := range res.stacks {
		sort.Strings(ids)
	}
	return res
}

// mixedEraLog builds one randomized log of one to three workstreams and one to
// fourteen events with synthetic ascending ids, as fold_test.go's legacyLog
// does. Each event is stamped schema 0, 1, 2 or, rarely, 3. The kinds, the
// stamps and the workstreams are decided first so a ref can name any event of
// the log, including a higher id, which is what the inert shapes need.
func mixedEraLog(r *rand.Rand) []event.Event {
	workstreams := 1 + r.Intn(3)
	n := 1 + r.Intn(14)
	events := make([]event.Event, n)
	for i := range events {
		ev := event.Event{
			ID:         fmt.Sprintf("01K%023d", i+1),
			Workstream: fmt.Sprintf("ws%d", r.Intn(workstreams)),
			Body:       fmt.Sprintf("event %d", i),
		}
		switch roll := r.Intn(100); {
		case roll < 20:
			ev.SchemaVersion = 0
		case roll < 55:
			ev.SchemaVersion = 1
		case roll < 97:
			ev.SchemaVersion = 2
		default:
			ev.SchemaVersion = 3
		}
		switch roll := r.Intn(100); {
		case roll < 52:
			ev.Type = event.KindHandoff
		case roll < 78:
			ev.Type = event.KindNote
		case roll < 88:
			ev.Type = event.KindDecision
		default:
			ev.Type = event.KindOpenItem
			ev.Status = event.StatusOpen
			if r.Intn(3) == 0 {
				ev.Status = event.StatusClosed
			}
		}
		events[i] = ev
	}

	idOf := func(i int) string { return events[i].ID }
	unknown := func() string { return fmt.Sprintf("01K%023d", 9000+r.Intn(50)) }
	pick := func(match func(int) bool) (string, bool) {
		var cands []int
		for j := range events {
			if match(j) {
				cands = append(cands, j)
			}
		}
		if len(cands) == 0 {
			return "", false
		}
		return idOf(cands[r.Intn(len(cands))]), true
	}

	for i := range events {
		ev := &events[i]
		switch ev.Type {
		case event.KindHandoff:
			if r.Intn(100) < 40 {
				continue
			}
			for k := 1 + r.Intn(2); k > 0; k-- {
				var ref string
				ok := false
				switch roll := r.Intn(100); {
				case roll < 60: // a handoff of its own workstream below its id
					ref, ok = pick(func(j int) bool {
						return j < i && events[j].Type == event.KindHandoff && events[j].Workstream == ev.Workstream
					})
				case roll < 70: // a handoff of another workstream
					ref, ok = pick(func(j int) bool {
						return events[j].Type == event.KindHandoff && events[j].Workstream != ev.Workstream
					})
				case roll < 75: // itself
					ref, ok = ev.ID, true
				case roll < 80: // a higher id
					ref, ok = pick(func(j int) bool { return j > i })
				case roll < 90: // a non-handoff
					ref, ok = pick(func(j int) bool { return events[j].Type != event.KindHandoff })
				}
				if !ok {
					ref = unknown()
				}
				ev.Refs = append(ev.Refs, ref)
			}
		case event.KindNote:
			if r.Intn(100) < 30 {
				continue
			}
			for k := 1 + r.Intn(2); k > 0; k-- {
				var ref string
				ok := false
				switch roll := r.Intn(100); {
				case roll < 58: // any handoff, any workstream, any id order
					ref, ok = pick(func(j int) bool { return events[j].Type == event.KindHandoff })
				case roll < 78: // a non-handoff
					ref, ok = pick(func(j int) bool { return events[j].Type != event.KindHandoff })
				case roll < 88: // itself
					ref, ok = ev.ID, true
				}
				if !ok {
					ref = unknown()
				}
				ev.Refs = append(ev.Refs, ref)
			}
		case event.KindDecision:
			if r.Intn(100) < 45 {
				ref, ok := pick(func(j int) bool { return events[j].Type == event.KindDecision && j != i })
				if !ok {
					ref = unknown()
				}
				ev.Refs = []string{ref}
				if r.Intn(4) == 0 {
					ev.Status = event.StatusPromoted
					ev.PromotedTo = "docs/x.md"
				}
			}
		case event.KindOpenItem:
			if ev.Status == event.StatusClosed {
				ref, ok := pick(func(j int) bool { return events[j].Type == event.KindOpenItem && j != i })
				if !ok {
					ref = unknown()
				}
				ev.Refs = []string{ref}
			}
		}
	}
	return events
}

func dumpMixed(events []event.Event) string {
	var out string
	for _, ev := range events {
		st := ""
		if ev.Status != "" {
			st = " " + string(ev.Status)
		}
		out += fmt.Sprintf("  %s v%d %-9s %s%s refs=%v\n", ev.ID[len(ev.ID)-3:], ev.SchemaVersion, ev.Type, ev.Workstream, st, shortRefs(ev.Refs))
	}
	return out
}

func shortRefs(refs []string) []string {
	out := make([]string, len(refs))
	for i, r := range refs {
		out[i] = r[len(r)-3:]
	}
	return out
}

// shapeCounts tallies, over the whole sweep, how often each shape the property
// must cover occurred. It classifies from the finished log, not from the
// generator's choices, so it measures what the fold actually saw.
type shapeCounts map[string]int

func (c *shapeCounts) add(events []event.Event) {
	if *c == nil {
		*c = shapeCounts{}
	}
	m := *c
	era := func(e event.Event) string {
		switch event.Era(e) {
		case 1:
			return "v1"
		case 2:
			return "v2"
		}
		return "v3"
	}
	byID := map[string]event.Event{}
	for _, e := range events {
		byID[e.ID] = e
	}
	// Every counter below counts DISTINCT events or (event, target) pairs, never ref
	// occurrences: an event whose refs list one id twice names it once. Without
	// that, the shapes that need two of something (two handoffs naming a parent,
	// two qualifying parents) could be "seen" in one event's repeated ref.
	parentNamers := map[string]map[string]bool{} // parent -> ids of the distinct handoffs naming it as a qualifying parent
	noteEras := map[string]map[string][]string{}
	for _, e := range events {
		if e.SchemaVersion == 3 {
			m["version-3 event"]++
		}
		switch e.Type {
		case event.KindHandoff:
			if len(e.Refs) == 0 {
				m["handoff, no refs, "+era(e)]++
			}
			qualifying := 0 // distinct qualifying parents
			for _, ref := range distinctRefs(e.Refs) {
				t, ok := byID[ref]
				switch {
				case ref == e.ID:
					m["handoff names itself"]++
				case !ok:
					m["handoff names an unknown id"]++
				case t.Type != event.KindHandoff:
					m["handoff names a non-handoff"]++
				case t.Workstream != e.Workstream:
					m["handoff names another workstream's handoff"]++
				case ref > e.ID:
					m["handoff names a higher handoff"]++
				default:
					qualifying++
					if parentNamers[ref] == nil {
						parentNamers[ref] = map[string]bool{}
					}
					parentNamers[ref][e.ID] = true
					if era(e) != "v3" && era(t) != "v3" {
						m["handoff "+era(e)+" names "+era(t)]++
					}
				}
			}
			if qualifying == 1 {
				m["handoff with one qualifying ref"]++
			}
			if qualifying >= 2 {
				m["handoff with two qualifying refs"]++
			}
		case event.KindNote:
			for _, ref := range distinctRefs(e.Refs) {
				t, ok := byID[ref]
				switch {
				case !ok:
					m["note names an unknown id"]++
				case t.Type != event.KindHandoff:
					m["note names a non-handoff"]++
				default:
					if era(e) != "v3" && era(t) != "v3" {
						m["note "+era(e)+" names a handoff "+era(t)]++
					}
					if t.Workstream != e.Workstream {
						m["note names a handoff of another workstream"]++
					}
					if noteEras[ref] == nil {
						noteEras[ref] = map[string][]string{}
					}
					noteEras[ref][era(e)] = append(noteEras[ref][era(e)], e.ID)
				}
			}
		case event.KindDecision:
			if len(e.Refs) > 0 {
				m["decision with refs"]++
			}
		case event.KindOpenItem:
			if e.Status == event.StatusClosed && len(e.Refs) > 0 {
				m["open-item close-marker"]++
			}
		}
	}
	for _, namers := range parentNamers {
		if len(namers) >= 2 {
			m["two handoffs name the same parent"]++
		}
	}
	// Two notes of different eras naming one handoff, in either id order.
	for _, byEra := range noteEras {
		v1s, v2s := byEra["v1"], byEra["v2"]
		for _, a := range v1s {
			for _, b := range v2s {
				if a < b {
					m["v1 note below a v2 note on one handoff"]++
				} else {
					m["v2 note below a v1 note on one handoff"]++
				}
			}
		}
	}
}

// required lists every shape the property must have seen. It is the guard
// against a generator change that quietly stops producing one.
var requiredShapes = []string{
	"handoff, no refs, v1",
	"handoff, no refs, v2",
	"handoff v1 names v1",
	"handoff v1 names v2",
	"handoff v2 names v1",
	"handoff v2 names v2",
	"handoff with one qualifying ref",
	"handoff with two qualifying refs",
	"two handoffs name the same parent",
	"handoff names another workstream's handoff",
	"handoff names itself",
	"handoff names a higher handoff",
	"handoff names a non-handoff",
	"handoff names an unknown id",
	"note v1 names a handoff v1",
	"note v1 names a handoff v2",
	"note v2 names a handoff v1",
	"note v2 names a handoff v2",
	"note names a handoff of another workstream",
	"v1 note below a v2 note on one handoff",
	"v2 note below a v1 note on one handoff",
	"note names a non-handoff",
	"note names an unknown id",
	"decision with refs",
	"open-item close-marker",
	"version-3 event",
}

func (c shapeCounts) report(t *testing.T) {
	t.Helper()
	for _, name := range requiredShapes {
		t.Logf("shape %-46s %6d", name, c[name])
	}
	for _, name := range requiredShapes {
		if c[name] == 0 {
			t.Errorf("the generator never produced the shape %q", name)
		}
	}
}

// TestFoldReusedIDProperty covers the one input P1's unique-id logs cannot: a
// handoff id carried by two lines (a hand-edited log, or one written before the
// duplicate guard). A reused id has no ULID order to give, so the Projection is
// a function of the input order here, and both sides of each comparison are
// handed the very same slice. Two assertions, over mixedEraLog logs with one to
// three handoffs cloned onto another workstream under the same id:
//
//  1. v1 identity: Fold of the era-1 lines alone deep-equals foldV1Reference,
//     reused ids included. This is the property the per-id survival test broke.
//  2. the whole log agrees with bruteForceFold, which works line by line.
//
// The sweep counts LOGS (a log counts once however many of its notes or ids
// qualify): the logs it checked, and among them the logs that put a reused
// schema-1 id under a schema-1 note's conclusion. It fails if none did.
func TestFoldReusedIDProperty(t *testing.T) {
	logsChecked, logsReusedNamedByV1Note, logsWithQuirk := 0, 0, 0
	for _, seed := range []int64{1, 42, 2026} {
		r := rand.New(rand.NewSource(seed))
		for trial := 0; trial < 2000; trial++ {
			events := mixedEraLog(r)
			var handoffs []int
			for i, ev := range events {
				if ev.Type == event.KindHandoff {
					handoffs = append(handoffs, i)
				}
			}
			if len(handoffs) == 0 {
				continue
			}
			for k := 1 + r.Intn(3); k > 0; k-- {
				clone := events[handoffs[r.Intn(len(handoffs))]]
				clone.Workstream = fmt.Sprintf("ws%d", r.Intn(3))
				clone.SchemaVersion = r.Intn(4)
				clone.Refs = nil
				events = append(events, clone)
			}
			events = shuffled(events, seed*31337+int64(trial))

			var era1 []event.Event
			for _, ev := range events {
				if event.Era(ev) == 1 {
					era1 = append(era1, ev)
				}
			}
			if got, want := Fold(era1), foldV1Reference(era1); !reflect.DeepEqual(got, want) {
				t.Fatalf("seed %d trial %d: Fold of the era-1 lines differs from the frozen fold\n got %+v\nwant %+v\n%s",
					seed, trial, got, want, dumpMixed(era1))
			}

			proj := Fold(events)
			if diff := reusedIDFoldDiff(events, proj); diff != "" {
				t.Fatalf("seed %d trial %d: %s\n%s", seed, trial, diff, dumpMixed(events))
			}
			for id, ret := range proj.Retired {
				if ret.By == id {
					logsWithQuirk++ // a handoff retired by itself: the quirk was exercised
					break
				}
			}

			// Count this log: it is checked, and it is one of the logs that put a
			// schema-1 handoff id carried by two lines under a schema-1 note.
			logsChecked++
			named := false
			lines := map[string]int{}
			for _, ev := range era1 {
				if ev.Type == event.KindHandoff {
					lines[ev.ID]++
				}
			}
			for _, ev := range era1 {
				if ev.Type != event.KindNote {
					continue
				}
				for _, ref := range distinctRefs(ev.Refs) {
					if lines[ref] >= 2 {
						named = true
					}
				}
			}
			if named {
				logsReusedNamedByV1Note++
			}
		}
	}
	t.Logf("logs checked: %d; of them, logs with a reused schema-1 id named by a schema-1 note: %d; logs where the fold retires a handoff by itself (the legacy quirk): %d", logsChecked, logsReusedNamedByV1Note, logsWithQuirk)
	if logsReusedNamedByV1Note == 0 {
		t.Error("the generator never put a reused schema-1 id under a schema-1 note's conclusion")
	}
	if logsWithQuirk == 0 {
		t.Error("the generator never produced the legacy quirk the oracle models, so its narrowing was not exercised")
	}
}

// reusedIDFoldDiff compares proj, the fold of events, with the brute force on a
// log that may carry a handoff id on two lines, and describes the first
// difference, or returns "" when they agree. One legacy quirk is kept on purpose,
// because schema-1 identity requires it: nextImplicit steps past a single equal
// id, so a handoff id that two implicit schema-1 lines of one workstream both
// carry is "retired by" itself (b41c438 did the same). The brute force is told
// exactly those (workstream, id) pairs and models that self-retirement and nothing
// else, so every other retirement, By and verb included, is compared in full.
func reusedIDFoldDiff(events []event.Event, proj Projection) string {
	implicitLines := map[wsID]int{}
	for _, ev := range events {
		if ev.Type == event.KindHandoff && event.Era(ev) == 1 && !bruteQualifies(events, ev) {
			implicitLines[wsID{ev.Workstream, ev.ID}]++
		}
	}
	quirk := map[wsID]bool{}
	for k, n := range implicitLines {
		if n >= 2 {
			quirk[k] = true
		}
	}
	want := bruteForceFoldWithQuirk(events, quirk)
	gotRetired := map[string]Retirement{}
	for id, r := range proj.Retired {
		if _, ok := want.handoffWS[id]; ok {
			gotRetired[id] = r
		}
	}
	if !reflect.DeepEqual(stacksOf(proj), want.stacks) || !equalIDs(proj.ConcludedHandoffs, want.concluded) ||
		!equalIDs(proj.SupersededHandoffs, want.superseded) || !reflect.DeepEqual(gotRetired, want.retired) {
		return fmt.Sprintf("Fold differs from brute force on a log with reused ids\nstacks %v vs %v\nconcluded %v vs %v\nsuperseded %v vs %v\nretired %+v vs %+v",
			stacksOf(proj), want.stacks, proj.ConcludedHandoffs, want.concluded,
			proj.SupersededHandoffs, want.superseded, gotRetired, want.retired)
	}
	return ""
}

// TestReusedIDQuirkIsPermittedAndNothingElse holds the property's exception to
// the one quirk it names. Handoff N is carried by two implicit schema-1 lines of
// one workstream, with another implicit handoff above it, so the fold retires N by
// N itself. That, and only that, agrees with the oracle; the same log with N
// retired by anything else (the handoff above it, a note, a different verb) is a
// difference, and so is a wrong By on any other handoff of the log.
func TestReusedIDQuirkIsPermittedAndNothingElse(t *testing.T) {
	id := func(i int) string { return fmt.Sprintf("01K%023d", i) }
	h := func(i int) event.Event {
		return event.Event{ID: id(i), SchemaVersion: 1, Type: event.KindHandoff, Workstream: "w", Body: fmt.Sprintf("h%d", i)}
	}
	// 1 is below N and retired by the next implicit handoff, N (2); N (carried by
	// two lines) is retired by itself under the quirk; 3 is the top and stays live.
	events := []event.Event{h(1), h(2), h(2), h(3)}
	proj := Fold(events)
	const n, c = 2, 3
	if got := proj.Retired[id(n)]; got.By != id(n) || got.Verb != VerbSuperseded {
		t.Fatalf("setup: the fold retires %s by %+v, want it retired by itself (the quirk this log is built to hold)", id(n), got)
	}
	if diff := reusedIDFoldDiff(events, proj); diff != "" {
		t.Fatalf("the quirk must be permitted, but: %s", diff)
	}

	tamper := func(mutate func(Retirement) Retirement, of int) Projection {
		out := proj
		out.Retired = map[string]Retirement{}
		for k, v := range proj.Retired {
			out.Retired[k] = v
		}
		out.Retired[id(of)] = mutate(proj.Retired[id(of)])
		return out
	}
	for name, bad := range map[string]Projection{
		"N retired by the handoff above it, not by itself": tamper(func(r Retirement) Retirement { r.By = id(c); return r }, n),
		"N retired by an unrelated id":                     tamper(func(r Retirement) Retirement { r.By = id(9); return r }, n),
		"N retired with another verb":                      tamper(func(r Retirement) Retirement { r.Verb = VerbConcluded; return r }, n),
		"N not retired at all":                             tamper(func(r Retirement) Retirement { return Retirement{} }, n),
		"a wrong By on another handoff":                    tamper(func(r Retirement) Retirement { r.By = id(c); return r }, 1),
	} {
		if reusedIDFoldDiff(events, bad) == "" {
			t.Errorf("%s: the oracle accepted it", name)
		}
	}

	// A log with the same shape but no reused id has no quirk: the same By is then a
	// difference even though it is what the quirk would have said.
	unique := []event.Event{h(1), h(2), h(3)}
	selfRetired := Fold(unique)
	selfRetired.Retired = map[string]Retirement{id(1): {By: id(2), Verb: VerbSuperseded}, id(2): {By: id(2), Verb: VerbSuperseded}}
	if reusedIDFoldDiff(unique, selfRetired) == "" {
		t.Error("a self-retirement was permitted on an id carried by one line")
	}
}

// bruteQualifies reports whether handoff line b names a qualifying position: a
// handoff of its own workstream (by the last line's workstream, as bruteForceFold
// does) with a lower id.
func bruteQualifies(events []event.Event, b event.Event) bool {
	wsOf := map[string]string{}
	for _, e := range events {
		if e.Type == event.KindHandoff {
			wsOf[e.ID] = e.Workstream
		}
	}
	for _, r := range b.Refs {
		if ws, ok := wsOf[r]; ok && ws == b.Workstream && r < b.ID {
			return true
		}
	}
	return false
}

// distinctRefs returns refs without repeats, in first-seen order.
func distinctRefs(refs []string) []string {
	seen := make(map[string]bool, len(refs))
	var out []string
	for _, r := range refs {
		if !seen[r] {
			seen[r] = true
			out = append(out, r)
		}
	}
	return out
}

// TestShapeCountersCountDistinctNamers pins the counters' own arithmetic: a ref
// listed twice by one handoff is one name, not two, so a single repeated ref
// cannot make "two handoffs name the same parent" or "two qualifying refs" look
// seen. The non-zero guard in P1 is only as good as these counters.
func TestShapeCountersCountDistinctNamers(t *testing.T) {
	h := func(i int, refs ...string) event.Event {
		return event.Event{ID: fmt.Sprintf("01K%023d", i), SchemaVersion: 2, Type: event.KindHandoff, Workstream: "w", Refs: refs}
	}
	p, q := h(1), h(2)
	repeated := h(3, p.ID, p.ID, q.ID, q.ID) // one namer, two distinct parents, each listed twice
	var c shapeCounts
	c.add([]event.Event{p, q, repeated})
	if got := c["two handoffs name the same parent"]; got != 0 {
		t.Errorf("one handoff naming a parent twice counted as two namers: %d", got)
	}
	if got := c["handoff with one qualifying ref"]; got != 0 {
		t.Errorf("a handoff naming two distinct parents counted as one-ref: %d", got)
	}
	if got := c["handoff with two qualifying refs"]; got != 1 {
		t.Errorf("two distinct qualifying parents counted %d times, want 1", got)
	}

	onlyP := h(4, p.ID, p.ID) // one parent, listed twice
	c = nil
	c.add([]event.Event{p, onlyP})
	if got := c["handoff with two qualifying refs"]; got != 0 {
		t.Errorf("a ref listed twice counted as two qualifying refs: %d", got)
	}
	if got := c["handoff with one qualifying ref"]; got != 1 {
		t.Errorf("one distinct qualifying parent counted %d times, want 1", got)
	}

	other := h(5, p.ID)
	c = nil
	c.add([]event.Event{p, onlyP, other}) // two distinct handoffs now name p
	if got := c["two handoffs name the same parent"]; got != 1 {
		t.Errorf("two distinct namers of one parent counted %d times, want 1", got)
	}
}
