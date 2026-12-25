package render

import (
	"fmt"
	"slices"

	"github.com/colinsurprenant/director/internal/event"
)

// Closing is what the close of an open-item says about it (docs/adr/0007). The fold
// decides only THAT an item is closed and by which marker; the words are read from
// that marker when an item is shown, so nothing in them can change what is open.
type Closing struct {
	Reason string // why the item ended; empty on a close from before resolve asked
	To     string // where its work went, when the close names a place
}

// closings maps the id of every close-marker that says something to what it says.
// Of two markers that share an id, a pathological log, the first in it stands.
type closings map[string]closingMarker

type closingMarker struct {
	Closing
	refs []string
}

func closingsOf(events []event.Event) closings {
	m := make(closings)
	for _, ev := range events {
		if !isCloseMarker(ev) || ev.Body == "" {
			continue
		}
		if _, seen := m[ev.ID]; !seen {
			reason, to := ev.CloseReason()
			m[ev.ID] = closingMarker{Closing{Reason: reason, To: to}, ev.Refs}
		}
	}
	return m
}

// of is what r, the retirement of ev, says about it. Only an open-item is closed,
// and only by a marker that names it: an id reused across kinds must not lend one
// event the words of another.
func (m closings) of(ev event.Event, r Retirement) Closing {
	marker := m[r.By]
	if ev.Type != event.KindOpenItem || r.Verb != VerbClosed || !slices.Contains(marker.refs, ev.ID) {
		return Closing{}
	}
	return marker.Closing
}

// ClosingOf is what the close of ev says about it: nothing when ev is not a closed
// open-item. events is the log proj was folded from.
func ClosingOf(proj Projection, events []event.Event, ev event.Event) Closing {
	return closingsOf(events).of(ev, proj.Retired[ev.ID])
}

// RetirementLabel is a retirement in one line, in the words of show's lifecycle
// line and of search's label: the verb, the event that did it, and where the content
// or the work went when that event names a place.
func RetirementLabel(r Retirement, c Closing) string {
	label := fmt.Sprintf("%s by %s", r.Verb, NoControl(r.By))
	switch {
	case r.Verb == VerbPromoted && r.PromotedTo != "":
		label += " to " + NoControl(r.PromotedTo)
	case r.Verb == VerbClosed && c.To != "":
		label += " to " + NoControl(c.To)
	}
	return label
}
