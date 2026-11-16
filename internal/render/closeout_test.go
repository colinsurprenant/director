package render

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/colinsurprenant/director/internal/event"
	"github.com/colinsurprenant/director/internal/id"
)

// closeoutBase is day 0 of the fixtures below: ids are minted at base+N days, so
// a test states the age it needs and the ULID order follows.
var closeoutBase = time.Date(2026, 9, 1, 12, 0, 0, 0, time.UTC)

func idDay(t *testing.T, day int) string {
	t.Helper()
	s, err := id.NewAt(closeoutBase.Add(time.Duration(day) * 24 * time.Hour))
	if err != nil {
		t.Fatalf("mint id at day %d: %v", day, err)
	}
	return s
}

// dateOf is the date the header prints for the id's day.
func dateOf(t *testing.T, day int) string {
	t.Helper()
	return closeoutBase.Add(time.Duration(day) * 24 * time.Hour).Format("2006-01-02")
}

func v2Handoff(id, ws string, refs ...string) event.Event {
	return event.Event{ID: id, SchemaVersion: event.SchemaV2, Type: event.KindHandoff, Workstream: ws, Refs: refs, Body: "position of " + ws}
}

func v2Note(id, ws string, refs ...string) event.Event {
	return event.Event{ID: id, SchemaVersion: event.SchemaV2, Type: event.KindNote, Workstream: ws, Refs: refs, Body: "note of " + ws}
}

func openOn(id, ws, body string) event.Event {
	return event.Event{ID: id, SchemaVersion: event.SchemaV2, Type: event.KindOpenItem, Status: event.StatusOpen, Workstream: ws, Body: body}
}

// closeout runs the view the way the CLI does: one fold of the raw events.
func closeout(events []event.Event, target, def string) string {
	return OpenItemsCloseout(events, Fold(events), target, def)
}

func lines(out string) []string { return strings.Split(strings.TrimSuffix(out, "\n"), "\n") }

// TestCloseoutOwnItemsInFullThenWindow: the own section lists every open item of
// the target with its full one-line body (never the 160-rune headline), and the
// related section opens a window at the target's earliest event.
func TestCloseoutOwnItemsInFullThenWindow(t *testing.T) {
	long := strings.Repeat("a long body that must survive whole ", 12) // ~430 runes
	h, own, ownEsc, other := idDay(t, 0), idDay(t, 1), idDay(t, 2), idDay(t, 3)
	older := idDay(t, -3) // before the window opens
	events := []event.Event{
		openOn(older, "older-ws", "item from before the window"),
		v2Handoff(h, "line"),
		openOn(own, "line", long),
		{ID: ownEsc, SchemaVersion: event.SchemaV2, Type: event.KindOpenItem, Status: event.StatusOpen, Workstream: "line", Risk: event.RiskEscalate, Body: "needs\na human"},
		openOn(other, "other-ws", "item in the window"),
	}
	got := closeout(events, "line", "main-d")
	want := "## open items on [line]\n" +
		own + " " + strings.TrimSpace(long) + "\n" +
		ownEsc + " [risk:escalate] needs a human\n" +
		"## possibly related (not on [line]): former names none; other workstreams' items since " + dateOf(t, 0) + "\n" +
		other + " [other-ws] item in the window\n"
	if got != want {
		t.Fatalf("closeout =\n%s\nwant\n%s", got, want)
	}
}

// TestCloseoutRelatedHeadlineIsCapped: a related line carries the 160-rune
// headline, cut with an ellipsis, while the same item in --all is whole.
func TestCloseoutRelatedHeadlineIsCapped(t *testing.T) {
	h, other := idDay(t, 0), idDay(t, 1)
	body := strings.Repeat("x", 200)
	events := []event.Event{v2Handoff(h, "line"), openOn(other, "other-ws", body)}
	got := closeout(events, "line", "main-d")
	if want := other + " [other-ws] " + strings.Repeat("x", 160) + "…\n"; !strings.Contains(got, want) {
		t.Errorf("related line must be a 160-rune headline:\n%s", got)
	}
	if all := OpenItemsAll(Fold(events)); !strings.Contains(all, other+" [other-ws] "+body+"\n") {
		t.Errorf("--all must carry the whole body:\n%s", all)
	}
}

// TestCloseoutNothingRelatedPrintsNone: with no item lines and no count lines the
// section says (none); a name that holds no event is not an error, and the header
// reports no window.
func TestCloseoutNothingRelatedPrintsNone(t *testing.T) {
	got := closeout(nil, "ghost", "main-d")
	want := "## open items on [ghost]\n(none)\n" +
		"## possibly related (not on [ghost]): former names none; other workstreams' items since (no window: [ghost] has no dated event)\n" +
		"(none)\n"
	if got != want {
		t.Fatalf("closeout of an unknown name =\n%s\nwant\n%s", got, want)
	}
}

// formerChain builds the log of a line that moved off `from` onto `to`: a handoff
// on `from` and a v2 note on `to` that refs it, minted at the given days.
func formerChain(t *testing.T, from, to string, handoffDay, noteDay int) []event.Event {
	t.Helper()
	h := idDay(t, handoffDay)
	return []event.Event{v2Handoff(h, from), v2Note(idDay(t, noteDay), to, h)}
}

// TestCloseoutQuotasAndOrder: class F (former names, any age) and class W (the
// window) each hold a quota of 10, the unused quota of one passes to the other,
// the total stays at 20, class F prints first, and inside a class the highest
// ULID comes first. K counts the candidates left unlisted.
func TestCloseoutQuotasAndOrder(t *testing.T) {
	cases := []struct {
		name         string
		nF, nW       int
		wantF, wantW int
	}{
		{"F over quota, W under", 25, 3, 17, 3},
		{"both over quota", 15, 15, 10, 10},
		{"F under, W over", 2, 30, 2, 18},
		{"both under", 4, 5, 4, 5},
		{"F exactly at quota", 10, 10, 10, 10},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// The line moved off old-line at day 40, and old-line began at day 0:
			// the window opens at day 0. Class F is old-line's items (days 1-30);
			// class W is other workstreams' items from day 50 on.
			events := formerChain(t, "old-line", "line", 0, 40)
			for i := 0; i < tc.nF; i++ {
				o := idDay(t, 1+i%30)
				events = append(events, openOn(o, "old-line", fmt.Sprintf("former item %d", i)))
			}
			for i := 0; i < tc.nW; i++ {
				o := idDay(t, 50+i)
				events = append(events, openOn(o, fmt.Sprintf("w%02d", i), fmt.Sprintf("window item %d", i)))
			}
			got := closeout(events, "line", "main-d")
			ls := lines(got)

			// Expected selection: the highest ULIDs of each class.
			sorted := func(ws func(event.Event) bool) []string {
				var ids []string
				for _, ev := range events {
					if ev.Type == event.KindOpenItem && ws(ev) {
						ids = append(ids, ev.ID)
					}
				}
				for i := 0; i < len(ids); i++ {
					for j := i + 1; j < len(ids); j++ {
						if ids[j] > ids[i] {
							ids[i], ids[j] = ids[j], ids[i]
						}
					}
				}
				return ids
			}
			allF := sorted(func(e event.Event) bool { return e.Workstream == "old-line" })
			allW := sorted(func(e event.Event) bool { return e.Workstream != "old-line" })
			wantF, wantW := allF[:tc.wantF], allW[:tc.wantW]

			// ls: own header, (none), related header, then F lines, W lines, overflow.
			if ls[0] != "## open items on [line]" || ls[1] != "(none)" || !strings.HasPrefix(ls[2], "## possibly related (not on [line]): former names [old-line]; other workstreams' items since "+dateOf(t, 0)) {
				t.Fatalf("unexpected head:\n%s", got)
			}
			body := ls[3:]
			unlisted := tc.nF + tc.nW - tc.wantF - tc.wantW
			wantLines := tc.wantF + tc.wantW
			if unlisted > 0 {
				wantLines++
			}
			if len(body) != wantLines {
				t.Fatalf("related section holds %d lines, want %d:\n%s", len(body), wantLines, got)
			}
			for i, wantID := range append(append([]string{}, wantF...), wantW...) {
				if !strings.HasPrefix(body[i], wantID+" [") {
					t.Fatalf("line %d = %q, want id %s (class F first, highest ULID first in each class)", i, body[i], wantID)
				}
			}
			if unlisted > 0 {
				if want := fmt.Sprintf("(+%d more possibly related item(s): director open-items --all)", unlisted); body[len(body)-1] != want {
					t.Errorf("overflow line = %q, want %q", body[len(body)-1], want)
				}
			}
			// The related section is the output minus the own section's two lines
			// (heading and "(none)"): at most 23 lines.
			if related := len(ls) - 2; related > 23 {
				t.Errorf("the related section is bounded at 23 lines, got %d", related)
			}
		})
	}
}

// TestCloseoutFormerNameChainAndHeaderBound: a former-name chain across several
// moves is followed to the end, and the header names at most five of them in
// ascending byte order, then (+K more).
func TestCloseoutFormerNameChainAndHeaderBound(t *testing.T) {
	// line <- g <- c <- f <- a <- e <- b: each move leaves a v2 note on the new
	// name that refs a handoff of the old one.
	chain := []string{"line", "g", "c", "f", "a", "e", "b"}
	var events []event.Event
	day := 0
	for i := 0; i+1 < len(chain); i++ {
		events = append(events, formerChain(t, chain[i+1], chain[i], day, day+1)...)
		day += 2
	}
	got := closeout(events, "line", "main-d")
	head := "## possibly related (not on [line]): former names [a], [b], [c], [e], [f] (+1 more); other workstreams' items since " + dateOf(t, 0) + "\n"
	if !strings.Contains(got, head) {
		t.Fatalf("header = %q\nwant it to contain %q", got, head)
	}
}

// TestCloseoutWindowReachesBackThroughFormerNames: t0 ranges over the target and
// every former name, so a line that moved off D still lists an older item on a
// third tag, though D is not shown as a former name and its own items are only
// counted.
func TestCloseoutWindowReachesBackThroughFormerNames(t *testing.T) {
	const d = "main-d"
	dh := idDay(t, 5)     // D's start
	third := idDay(t, 10) // an older item on a third tag, after D's start
	tooOld := idDay(t, 2) // before any name of the line existed
	events := []event.Event{
		openOn(tooOld, "ancient", "before the line began"),
		v2Handoff(dh, d),
		openOn(third, "third", "an item on a tag that never held a handoff"),
		openOn(idDay(t, 11), d, "an item left on the checkout default"),
		v2Note(idDay(t, 20), "line", dh),
		v2Handoff(idDay(t, 21), "line"),
	}
	got := closeout(events, "line", d)
	if !strings.Contains(got, "former names none; other workstreams' items since "+dateOf(t, 5)+"\n") {
		t.Errorf("D must not be shown as a former name yet must start the window:\n%s", got)
	}
	if !strings.Contains(got, third+" [third] ") {
		t.Errorf("the older item on a third tag must be listed:\n%s", got)
	}
	if strings.Contains(got, tooOld) {
		t.Errorf("an item from before the window must not be listed:\n%s", got)
	}
	if strings.Contains(got, "an item left on the checkout default\n") {
		t.Errorf("D's items are never candidates:\n%s", got)
	}
	if !strings.HasSuffix(got, "(1 open item(s) on this checkout's default ["+d+"], not listed: director open-items --workstream "+d+")\n") {
		t.Errorf("the default-count line must close the section:\n%s", got)
	}
}

// TestCloseoutDNotesAreNotFollowed: a v2 note tagged D that concludes a handoff
// of an unrelated workstream does not make that workstream a former name of a
// line that moved off D (D is shared, which is what an older close-out copy
// writes). The unrelated workstream's old item stays out.
func TestCloseoutDNotesAreNotFollowed(t *testing.T) {
	const d = "main-d"
	xh := idDay(t, 1)
	dh := idDay(t, 30)
	events := []event.Event{
		v2Handoff(xh, "unrelated"),
		openOn(idDay(t, 2), "unrelated", "an old item of an unrelated workstream"),
		v2Handoff(dh, d),
		v2Note(idDay(t, 31), d, xh), // D-tagged conclusion of X's position
		v2Note(idDay(t, 40), "line", dh),
		v2Handoff(idDay(t, 41), "line"),
	}
	got := closeout(events, "line", d)
	if strings.Contains(got, "unrelated") {
		t.Errorf("D's notes must not be followed to a workstream they merely concluded:\n%s", got)
	}
	if !strings.Contains(got, "former names none;") {
		t.Errorf("only D is a former name, and D is not shown:\n%s", got)
	}
}

// TestCloseoutFromANonDefaultCheckout: the same log read from a checkout whose
// default is something else treats the main default as an ordinary former name:
// its items enter class F and its notes ARE followed (the over-expansion the
// quota and the five-name header bound).
func TestCloseoutFromANonDefaultCheckout(t *testing.T) {
	const mainD, here = "main-d", "this-checkout"
	xh := idDay(t, 1)
	mh := idDay(t, 30)
	events := []event.Event{
		v2Handoff(xh, "unrelated"),
		openOn(idDay(t, 2), "unrelated", "an old item of an unrelated workstream"),
		v2Handoff(mh, mainD),
		openOn(idDay(t, 31), mainD, "an item left on the main default"),
		v2Note(idDay(t, 32), mainD, xh), // a main-default conclusion of X's position
		v2Note(idDay(t, 40), "line", mh),
		v2Handoff(idDay(t, 41), "line"),
	}
	got := closeout(events, "line", here)
	if !strings.Contains(got, "former names [main-d], [unrelated];") {
		t.Errorf("from another checkout the main default is a plain former name, and its notes are followed:\n%s", got)
	}
	if !strings.Contains(got, " [main-d] an item left on the main default\n") {
		t.Errorf("the main default's item is class F:\n%s", got)
	}
	if !strings.Contains(got, " [unrelated] an old item of an unrelated workstream\n") {
		t.Errorf("the over-expansion lists the unrelated workstream's item (bounded by the quota):\n%s", got)
	}
}

// TestCloseoutTargetIsTheDefault: with T = D the former set is empty (D's notes
// are never followed) and the window does the work, from D's first event.
func TestCloseoutTargetIsTheDefault(t *testing.T) {
	const d = "main-d"
	events := []event.Event{
		openOn(idDay(t, 1), "before", "an item from before D began"),
		v2Handoff(idDay(t, 5), d),
		openOn(idDay(t, 6), "after", "an item after D began"),
		openOn(idDay(t, 7), d, "an own item of D"),
	}
	got := closeout(events, d, d)
	if !strings.Contains(got, "## open items on [main-d]\n") || !strings.Contains(got, " an own item of D\n") {
		t.Errorf("D's own items belong to the own section:\n%s", got)
	}
	if !strings.Contains(got, "former names none; other workstreams' items since "+dateOf(t, 5)+"\n") {
		t.Errorf("T = D has no former names and a window from D's first event:\n%s", got)
	}
	if !strings.Contains(got, " [after] an item after D began\n") || strings.Contains(got, "before D began") {
		t.Errorf("only the other workstreams' items since D began are related:\n%s", got)
	}
	if strings.Contains(got, "open item(s) on this checkout's default") {
		t.Errorf("no default-count line when T is D:\n%s", got)
	}
}

// TestCloseoutItemOnlyTarget: a target whose only event is an open-item (no
// handoff ever) still opens the window at that item.
func TestCloseoutItemOnlyTarget(t *testing.T) {
	mine, later, earlier := idDay(t, 10), idDay(t, 12), idDay(t, 9)
	events := []event.Event{
		openOn(earlier, "elsewhere", "older than the target's only event"),
		openOn(mine, "line", "the target's only event"),
		openOn(later, "elsewhere", "newer than the target's only event"),
	}
	got := closeout(events, "line", "main-d")
	if !strings.Contains(got, "since "+dateOf(t, 10)+"\n") ||
		!strings.Contains(got, later+" [elsewhere] ") || strings.Contains(got, earlier) {
		t.Errorf("an item-only target opens the window at its item:\n%s", got)
	}
}

// TestCloseoutUnparseableIds: reads never validate ids. An id that does not
// parse is skipped when t0 is chosen, however low it sorts; with no parseable id
// there is no window and class W is empty; and a resolved item of the target
// that sorts lowest still sets t0 though the projection no longer holds it.
func TestCloseoutUnparseableIds(t *testing.T) {
	t.Run("skipped when it sorts lowest", func(t *testing.T) {
		h, other := idDay(t, 5), idDay(t, 6)
		events := []event.Event{
			{ID: "!not-a-ulid", SchemaVersion: event.SchemaV2, Type: event.KindNote, Workstream: "line", Body: "garbled"},
			v2Handoff(h, "line"),
			openOn(other, "elsewhere", "inside the window"),
			openOn(idDay(t, 1), "elsewhere", "before the first parseable event of the target"),
		}
		got := closeout(events, "line", "main-d")
		if !strings.Contains(got, "since "+dateOf(t, 5)+"\n") || !strings.Contains(got, other+" [elsewhere] ") || strings.Contains(got, "before the first parseable") {
			t.Errorf("t0 must be the lowest PARSEABLE id of the target:\n%s", got)
		}
	})
	t.Run("no parseable id means no window", func(t *testing.T) {
		events := []event.Event{
			{ID: "!not-a-ulid", SchemaVersion: event.SchemaV2, Type: event.KindNote, Workstream: "line", Body: "garbled"},
			openOn(idDay(t, 6), "elsewhere", "would be in a window if there were one"),
		}
		got := closeout(events, "line", "main-d")
		if !strings.Contains(got, "since (no window: [line] has no dated event)\n") || strings.Contains(got, "would be in a window") {
			t.Errorf("with no parseable id the header says no window and class W is empty:\n%s", got)
		}
	})
	t.Run("a resolved item still sets t0", func(t *testing.T) {
		// Minted back to back at one instant so mid sorts above resolved.
		resolved := idDay(t, 3)
		mid := idDay(t, 3)
		marker := idDay(t, 4)
		events := []event.Event{
			openOn(resolved, "line", "resolved long ago"),
			{ID: marker, SchemaVersion: event.SchemaV2, Type: event.KindOpenItem, Status: event.StatusClosed, Workstream: "line", Refs: []string{resolved}},
			openOn(mid, "elsewhere", "created the same day"),
			v2Handoff(idDay(t, 20), "line"),
		}
		got := closeout(events, "line", "main-d")
		if !strings.Contains(got, "since "+dateOf(t, 3)+"\n") || !strings.Contains(got, " [elsewhere] created the same day\n") {
			t.Errorf("the resolved item's id must still set t0:\n%s", got)
		}
		if strings.Contains(got, "resolved long ago") {
			t.Errorf("a resolved item is not listed:\n%s", got)
		}
	})
}

// TestOpenItemsAllListsEveryTag is C25 at the render seam: every open item of
// every workstream, in ULID order, tagged, escalations marked, empty as (none).
func TestOpenItemsAllListsEveryTag(t *testing.T) {
	a, b, c := idDay(t, 1), idDay(t, 2), idDay(t, 3)
	events := []event.Event{
		openOn(c, "wsc", "third"),
		openOn(a, "wsa", "first"),
		{ID: b, SchemaVersion: event.SchemaV1, Type: event.KindOpenItem, Status: event.StatusOpen, Workstream: "wsb", Risk: event.RiskEscalate, Body: "second\nline"},
	}
	want := a + " [wsa] first\n" + b + " [wsb] [risk:escalate] second line\n" + c + " [wsc] third\n"
	if got := OpenItemsAll(Fold(events)); got != want {
		t.Errorf("OpenItemsAll =\n%s\nwant\n%s", got, want)
	}
	if got := OpenItemsAll(Projection{}); got != "(none)\n" {
		t.Errorf("empty = %q, want (none)", got)
	}
}

// TestCloseoutRelatedSectionIsAtMost23Lines: the worst case is a header, twenty
// items, the overflow line and the default-count line.
func TestCloseoutRelatedSectionIsAtMost23Lines(t *testing.T) {
	const d = "main-d"
	events := formerChain(t, "old-line", "line", 0, 40)
	for i := 0; i < 30; i++ {
		events = append(events,
			openOn(idDay(t, 1+i), "old-line", fmt.Sprintf("former %d", i)),
			openOn(idDay(t, 50+i), fmt.Sprintf("w%02d", i), fmt.Sprintf("window %d", i)),
		)
	}
	events = append(events, openOn(idDay(t, 90), d, "left on the default"))
	ls := lines(closeout(events, "line", d))
	if got := len(ls) - 2; got != 23 { // minus the own section's heading and (none)
		t.Fatalf("related section = %d lines, want exactly 23 (header, 20 items, overflow, default count):\n%s", got, strings.Join(ls, "\n"))
	}
	if !strings.HasPrefix(ls[len(ls)-2], "(+40 more possibly related item(s)") || !strings.HasPrefix(ls[len(ls)-1], "(1 open item(s) on this checkout's default") {
		t.Errorf("the overflow line precedes the default-count line, which is last:\n%s", strings.Join(ls, "\n"))
	}
}
