package render

import (
	"fmt"
	"sort"
	"strings"

	"github.com/colinsurprenant/director/internal/event"
	"github.com/colinsurprenant/director/internal/id"
)

// OpenItemsFor renders one workstream's OPEN open-items as `<ULID> <body>` lines
// (escalate-tagged), the read affordance `/complete` consumes to list, recommend,
// and resolve its own loops. It filters the folded open-set to items EMITTED by
// workstream: the repo log is shared across every branch on the repo (§5.3), so
// without the filter `/complete` would surface a peer workstream's loops and might
// resolve them. Deterministic — the open-set is already ULID-ordered. Empty (no open
// items for this workstream) yields a stable "(none)" line so the caller can branch
// on it without special-casing empty output.
func OpenItemsFor(proj Projection, workstream string) string {
	var b strings.Builder
	for _, o := range proj.OpenItems {
		if o.Workstream != workstream {
			continue
		}
		fmt.Fprintf(&b, "%s %s%s\n", NoControl(o.ID), escalateTag(o.Risk), oneLine(o.Body))
	}
	if b.Len() == 0 {
		return "(none)\n"
	}
	return b.String()
}

// OpenItemsAll renders every open item of the project, whatever its workstream,
// in ULID order, one line each: `<ULID> [<tag>] [risk:escalate] <body>`, where
// <tag> is the workstream the item was emitted on and the body is the full
// one-line text. It is the escape hatch behind the closeout's overflow line:
// the one listing that is neither scoped nor capped. Empty yields the same
// stable "(none)" line OpenItemsFor does.
func OpenItemsAll(proj Projection) string {
	var b strings.Builder
	for _, o := range proj.OpenItems {
		fmt.Fprintf(&b, "%s [%s] %s%s\n", NoControl(o.ID), NoControl(o.Workstream), escalateTag(o.Risk), oneLine(o.Body))
	}
	if b.Len() == 0 {
		return "(none)\n"
	}
	return b.String()
}

// The closeout's bounds. Each class of possibly-related item has a quota, and an
// unused quota passes to the other class, so the two together list at most
// twice the quota. The header names at most closeoutMaxNames former names. The
// own section is never bounded.
const (
	closeoutClassQuota  = 10
	closeoutMaxNames    = 5
	closeoutHeadlineLen = 160
)

// OpenItemsCloseout renders what a close-out of `target` needs to see: the
// target's own open items in full, then the open items of other workstreams that
// may belong to the same line of work.
//
// events is the raw log and proj its fold (the caller reads and folds once):
// former names and the window start range over every event, while the fold has
// already dropped resolved items. checkoutDefault is the workstream name this
// checkout derives (D).
//
// A workstream that held the line's earlier positions is a former name of
// target: a v2 note of target (or of a former name) refs a handoff of that
// workstream. Notes tagged D are never followed, because D is shared by every
// line that ever moved off the checkout default, and following a D-tagged
// conclusion of some unrelated workstream would make that workstream a former
// name of all of them; D itself joins the former names and is not expanded.
// Items of target and of D are never candidates (D's are only counted). A
// candidate is class F when its workstream is a former name other than D (at
// any age), class W when it is on another workstream and its id is at or above
// t0, the lowest parseable id among the events of target and its former names
// (no parseable id: no window, and class W is empty).
func OpenItemsCloseout(events []event.Event, proj Projection, target, checkoutDefault string) string {
	former := closeoutFormerNames(events, target, checkoutDefault)
	t0 := closeoutWindowStart(events, target, former)

	fo := make([]string, 0, len(former))
	inFo := make(map[string]bool, len(former))
	for ws := range former {
		if ws != checkoutDefault {
			fo = append(fo, ws)
			inFo[ws] = true
		}
	}
	sort.Strings(fo)

	// proj.OpenItems is ULID-ascending; walking it backwards fills each class
	// highest-ULID first, which is the selection order.
	var classF, classW []event.Event
	onDefault := 0
	for i := len(proj.OpenItems) - 1; i >= 0; i-- {
		o := proj.OpenItems[i]
		if o.Workstream == checkoutDefault && checkoutDefault != target {
			onDefault++
		}
		if o.Workstream == target || o.Workstream == checkoutDefault {
			continue
		}
		switch {
		case inFo[o.Workstream]:
			classF = append(classF, o)
		case t0 != "" && o.ID >= t0:
			classW = append(classW, o)
		}
	}
	selF := min(len(classF), closeoutClassQuota+max(0, closeoutClassQuota-len(classW)))
	selW := min(len(classW), closeoutClassQuota+max(0, closeoutClassQuota-len(classF)))
	unlisted := len(classF) + len(classW) - selF - selW

	var b strings.Builder
	fmt.Fprintf(&b, "## open items on [%s]\n", NoControl(target))
	b.WriteString(OpenItemsFor(proj, target))

	names := "none"
	if len(fo) > 0 {
		shown := fo[:min(len(fo), closeoutMaxNames)]
		bracketed := make([]string, len(shown))
		for i, ws := range shown {
			bracketed[i] = "[" + NoControl(ws) + "]"
		}
		names = strings.Join(bracketed, ", ")
		if more := len(fo) - len(shown); more > 0 {
			names += fmt.Sprintf(" (+%d more)", more)
		}
	}
	since := fmt.Sprintf("(no window: [%s] has no dated event)", NoControl(target))
	if t0 != "" {
		// t0 was chosen among ids id.Time accepts, so the decode cannot fail.
		if at, err := id.Time(t0); err == nil {
			since = at.Format("2006-01-02")
		}
	}
	fmt.Fprintf(&b, "## possibly related (not on [%s]): former names %s; other workstreams' items since %s\n", NoControl(target), names, since)

	lines := 0
	for _, class := range [][]event.Event{classF[:selF], classW[:selW]} {
		for _, o := range class {
			fmt.Fprintf(&b, "%s [%s] %s%s\n", NoControl(o.ID), NoControl(o.Workstream), escalateTag(o.Risk), headline(o.Body, closeoutHeadlineLen))
			lines++
		}
	}
	if unlisted > 0 {
		fmt.Fprintf(&b, "(+%d more possibly related item(s): director open-items --all)\n", unlisted)
		lines++
	}
	if onDefault > 0 {
		fmt.Fprintf(&b, "(%d open item(s) on this checkout's default [%s], not listed: director open-items --workstream %s)\n", onDefault, NoControl(checkoutDefault), NoControl(checkoutDefault))
		lines++
	}
	if lines == 0 {
		b.WriteString("(none)\n")
	}
	return b.String()
}

// closeoutFormerNames is former(T) plus T: the closure of {target} under "a v2
// note of a name in the set (other than D) refs a handoff of another workstream",
// returned with target removed. A ref counts only when it names a handoff, and
// the handoff's workstream is the one the log gives for that id (the last line
// carrying a reused id wins, as in the fold).
func closeoutFormerNames(events []event.Event, target, checkoutDefault string) map[string]bool {
	sorted := make([]event.Event, len(events))
	copy(sorted, events)
	sort.SliceStable(sorted, func(i, j int) bool { return sorted[i].ID < sorted[j].ID })

	handoffWS := make(map[string]string)
	refsOf := make(map[string][]string) // workstream -> refs of its notes of era 2 or newer
	for _, ev := range sorted {
		switch ev.Type {
		case event.KindHandoff:
			handoffWS[ev.ID] = ev.Workstream
		case event.KindNote:
			if event.Era(ev) != 1 {
				refsOf[ev.Workstream] = append(refsOf[ev.Workstream], ev.Refs...)
			}
		}
	}

	seen := map[string]bool{target: true}
	queue := []string{target}
	for len(queue) > 0 {
		ws := queue[0]
		queue = queue[1:]
		if ws == checkoutDefault {
			continue // D joins the set and is not expanded
		}
		for _, ref := range refsOf[ws] {
			if w, ok := handoffWS[ref]; ok && !seen[w] {
				seen[w] = true
				queue = append(queue, w)
			}
		}
	}
	delete(seen, target)
	return seen
}

// closeoutWindowStart is t0: the lowest id, by plain string comparison as the
// fold compares ids, among the events of target or a former name that id.Time
// accepts. "" means no window. It ranges over every event, so a resolved item
// that sorts lowest still sets it.
func closeoutWindowStart(events []event.Event, target string, former map[string]bool) string {
	t0 := ""
	for _, ev := range events {
		if ev.Workstream != target && !former[ev.Workstream] {
			continue
		}
		if t0 != "" && ev.ID >= t0 {
			continue
		}
		if _, err := id.Time(ev.ID); err != nil {
			continue
		}
		t0 = ev.ID
	}
	return t0
}
