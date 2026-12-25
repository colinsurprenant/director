package render

import (
	"slices"
	"strings"
	"testing"

	"github.com/colinsurprenant/director/internal/event"
)

// closedLog is searchLog with one more item, closed with a reason and a
// destination, and one closed twice.
func closedLog() []event.Event {
	return append(searchLog(),
		event.Event{ID: sid(20), SchemaVersion: event.SchemaV2, Type: event.KindOpenItem, Status: event.StatusOpen, Workstream: "api-main", Area: "ci", TS: "2026-09-20T12:00:00Z", Body: "rotate the signing key"},
		event.Event{ID: sid(21), SchemaVersion: event.SchemaV2, Type: event.KindOpenItem, Status: event.StatusClosed, Workstream: "billing", Refs: []string{sid(20)}, Body: "resolved-to: https://example.com/issues/7\nvendor handles\nthat now"},
		event.Event{ID: sid(22), SchemaVersion: event.SchemaV2, Type: event.KindOpenItem, Status: event.StatusOpen, Workstream: "api-main", Area: "ci", TS: "2026-09-22T12:00:00Z", Body: "trim the image"},
		event.Event{ID: sid(23), SchemaVersion: event.SchemaV2, Type: event.KindOpenItem, Status: event.StatusClosed, Workstream: "api-main", Refs: []string{sid(22)}, Body: "first word"},
		event.Event{ID: sid(24), SchemaVersion: event.SchemaV2, Type: event.KindOpenItem, Status: event.StatusClosed, Workstream: "api-main", Refs: []string{sid(22)}, Body: "second word"},
	)
}

// A closed item is found by what its close says, by the id of the close-marker and
// by where the work went. The marker is never a hit of its own, and the workstream
// the close was written from does not become the item's.
func TestSearchFindsAClosedItemByItsClose(t *testing.T) {
	for word, want := range map[string][]string{
		"vendor":         {sid(20)},
		"example.com":    {sid(20)},
		sid(21):          {sid(20)},
		"resolved-to:":   {},
		"first":          {sid(22)},
		"second":         {},
		"signing vendor": {sid(20)},
	} {
		if got := hitIDs(search(closedLog(), SearchQuery{}, word)); !slices.Equal(got, want) {
			t.Errorf("%q: hits %v, want %v", word, got, want)
		}
	}
	if got := hitIDs(search(closedLog(), SearchQuery{Workstream: "billing"}, "vendor")); len(got) != 0 {
		t.Errorf("the closing session's workstream found %v", got)
	}
	if got := hitIDs(search(closedLog(), SearchQuery{Live: true}, "vendor")); len(got) != 0 {
		t.Errorf("--live found the closed item: %v", got)
	}

	got := SearchText(search(closedLog(), SearchQuery{}, "vendor"))
	want := sid(20) + " open-item closed by " + sid(21) + " to https://example.com/issues/7 (2026-09-20) [ci] api-main\n" +
		"  rotate the signing key\n  reason: vendor handles that now\n"
	if !strings.Contains(got, want) {
		t.Errorf("text search:\n%s\nwant it to hold:\n%s", got, want)
	}
}

// A destination that is an id is matched like every other id, by its beginning: its
// letters are random, and a short word would turn up inside them by chance.
func TestSearchMatchesADestinationIDByItsBeginning(t *testing.T) {
	to := "01KQAZWSX0EDCRFVTGBYHNVJMK"
	events := append(searchLog(),
		event.Event{ID: sid(20), SchemaVersion: event.SchemaV2, Type: event.KindOpenItem, Status: event.StatusOpen, Workstream: "api-main", Body: "rotate the signing key"},
		event.Event{ID: sid(21), SchemaVersion: event.SchemaV2, Type: event.KindOpenItem, Status: event.StatusClosed, Workstream: "api-main", Refs: []string{sid(20)}, Body: "resolved-to: " + to + "\nmoved"},
	)
	for word, want := range map[string][]string{to: {sid(20)}, to[:10]: {sid(20)}, "qazw": {}, "crfvtg": {}} {
		if got := hitIDs(search(events, SearchQuery{}, word)); !slices.Equal(got, want) {
			t.Errorf("%q: hits %v, want %v", word, got, want)
		}
	}
}

// The fold decides that an item is closed, and by which marker; what the marker
// says is looked up. An id reused across kinds, or a marker that does not name the
// item, must not lend one event another's words.
func TestClosingOf(t *testing.T) {
	events := closedLog()
	proj := Fold(events)
	byID := make(map[string]event.Event)
	for _, ev := range events {
		byID[ev.ID] = ev
	}
	for id, want := range map[string]Closing{
		sid(20): {Reason: "vendor handles\nthat now", To: "https://example.com/issues/7"},
		sid(22): {Reason: "first word"},
		sid(4):  {}, // closed before resolve asked for a reason
		sid(5):  {}, // open
		sid(21): {}, // a close-marker is not itself closed
		sid(1):  {}, // a superseded decision
		sid(9):  {}, // a concluded handoff
	} {
		if got := ClosingOf(proj, events, byID[id]); got != want {
			t.Errorf("%s: closing %+v, want %+v", id, got, want)
		}
	}

	// Two markers share an id: the first stands, even when only the second speaks.
	reused := append(searchLog(), event.Event{ID: sid(12), Type: event.KindOpenItem, Status: event.StatusClosed, Workstream: "api-main", Refs: []string{sid(4)}, Body: "a later line"})
	if got := ClosingOf(Fold(reused), reused, byID[sid(4)]); got != (Closing{}) {
		t.Errorf("a reused marker id lent a closing from its second line: %+v", got)
	}

	decision := event.Event{ID: sid(20), Type: event.KindDecision}
	if got := closingsOf(events).of(decision, proj.Retired[sid(20)]); got != (Closing{}) {
		t.Errorf("a decision that shares the id of a closed item got its closing: %+v", got)
	}
	if got := closingsOf(events).of(byID[sid(4)], Retirement{By: sid(21), Verb: VerbClosed}); got != (Closing{}) {
		t.Errorf("a marker that does not name the item lent it a closing: %+v", got)
	}
}
