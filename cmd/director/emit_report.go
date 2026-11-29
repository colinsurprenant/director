package main

import (
	"fmt"
	"sort"

	"github.com/colinsurprenant/director/internal/event"
	"github.com/colinsurprenant/director/internal/render"
)

// emit_report.go is what a handoff tells its writer around the append: the lines
// printed before it (what the refs name that is no longer live, or not in the
// log at all) and the second line of the echo after it (what the handoff
// retired). Nothing here blocks a write: the refusals live in emit_route.go and
// run first. A handoff's refs are P, the ids in them that are handoffs of this
// log, and X, the rest; the fold retires exactly the elements of P below the new
// handoff's own id, so the echo can state the retirement without folding.
//
// Every line emit prints about a handoff belongs to one of two classes, and its
// wording must fit its class:
//   - Before the append (the pre-append report) a line states only a fact about
//     the log as it was read, and what naming that ref does or does not retire. It
//     says nothing was kept, stored, written or appended, and nothing about what
//     will be live afterwards: it must be true whether the append then succeeds or
//     fails.
//   - After the append succeeded (the echo, the notices, the skew warning) a line
//     states what was written. It claims that a position is live, or stays live,
//     only when the fold of the log including the new event shows it, never by
//     assumption.

// healthEventEmit is the event name of the health-log lines `director emit`
// writes: the pre-append report, the notices and the clock-skew warning, each once
// and only after the append succeeded, through hook.LogHealthQuietly. Each record's
// detail is the line plus the project and the new event's ULID (healthDetail).
const healthEventEmit = "emit"

// splitHandoffRefs splits refs (canonical ULIDs) into P, the ones that are
// handoffs in events, and X, the rest, X sorted ascending like P. An id is a
// handoff if ANY line carrying it is one, the fold's own rule (a merged or
// hand-edited log can reuse an id).
func splitHandoffRefs(events []event.Event, refs []string) (p, x []string) {
	isHandoff := make(map[string]bool, len(refs))
	named := make(map[string]bool, len(refs))
	for _, r := range refs {
		named[r] = true
	}
	for _, e := range events {
		if named[e.ID] && e.Type == event.KindHandoff {
			isHandoff[e.ID] = true
		}
	}
	for _, r := range refs {
		if isHandoff[r] {
			p = append(p, r)
		} else {
			x = append(x, r)
		}
	}
	sort.Strings(p)
	sort.Strings(x)
	return p, x
}

// handoffReport is the pre-append report of a handoff that carries refs, one
// line per element worth saying anything about, replaced lines first and each
// group ascending. events is the log as read before the append, p is the
// handoff's P and x its X.
//
// It is printed before the append, so each line is a fact about events as read
// plus what naming the ref does; none says what is live afterwards. An element of
// p may sit below the new id (this handoff then retires it) or above it (the
// clock-skew case the echo warns about), so a live position is never reported as
// staying live or as retired: the one line that mentions a live handoff says only
// that the log as read shows it live.
//   - An element of P that is no longer live: either a live handoff outside this
//     handoff's refs already replaced it (the line says that handoff is live in
//     the log as read), or something else retired it, a handoff this one also
//     names included. Either way naming it retires nothing more.
//   - An element of X that is not in the log at all: in --refs it is an unresolved
//     cross-link and retires nothing. An element of X that is a known non-handoff
//     (a note, a decision, an open-item) is an ordinary cross-link and prints
//     nothing.
func handoffReport(events []event.Event, p, x []string) []string {
	proj := render.Fold(events)
	live := make(map[string]bool)
	for _, stack := range proj.ResumeHandoffs {
		for _, h := range stack {
			live[h.ID] = true
		}
	}
	named := make(map[string]bool, len(p)) // retired by this handoff once it lands
	for _, id := range p {
		named[id] = true
	}
	var lines []string
	for _, id := range p {
		if live[id] {
			continue
		}
		r, retired := proj.Retired[id]
		switch {
		case !retired:
			// Not live and not retired by any rule the fold records: nothing to
			// attribute, so the line says only what is true.
			lines = append(lines, fmt.Sprintf("ℹ %s is no longer live; naming it retires nothing more.", id))
		case live[r.By] && !named[r.By]:
			// r.By is live in the log as read and no ref of this handoff names it: the
			// line states that fact and says nothing of what the handoff does to it.
			lines = append(lines, fmt.Sprintf("ℹ %s was already replaced by %s, which is live in the log as read; naming it retires nothing more.", id, r.By))
		default:
			// Says what retired the position and nothing about whether that stays
			// live: true when r.By is retired too, by this handoff or already.
			lines = append(lines, fmt.Sprintf("ℹ %s is no longer live (%s by %s); naming it retires nothing more.", id, r.Verb, r.By))
		}
	}

	held := make(map[string]bool, len(x))
	for _, id := range x {
		held[id] = false
	}
	for _, e := range events {
		if _, asked := held[e.ID]; asked {
			held[e.ID] = true
		}
	}
	for _, id := range x {
		if !held[id] {
			lines = append(lines, fmt.Sprintf("ℹ %s is not in this project's log; in --refs it is an unresolved cross-link and retires nothing.", id))
		}
	}
	return lines
}

// handoffEcho is the second line of a handoff's echo, plus a warning per parent
// that sorts above the minted id. p is the handoff's P. It runs after the append
// succeeded, so a claim that a position is live is read from the fold of the log
// including the new event (best effort: an unreadable log drops every such claim,
// and the root line keeps its bare form).
//
// The elements of P below the new id are what the fold retires (P↓): when there
// are any the line names them. Otherwise the handoff is a root, a fact the line
// states without a recipe, together with how many other positions that fold shows
// live on its workstream. A parent above the new id cannot be retired (the fold
// only retires what sorts below the handoff that names it), and a clock that moved
// back is the usual cause: each gets a warning that this handoff does not retire
// it, which adds that it is live only when that fold shows it so (it may already
// have been concluded or superseded). When every parent is above, the line is the
// root form, never "replaces" with an empty list.
func handoffEcho(store *event.Store, ev event.Event, p []string) (line string, skew []string) {
	var below, above []string
	for _, id := range p {
		if id < ev.ID {
			below = append(below, id)
		} else {
			above = append(above, id)
		}
	}
	root := len(below) == 0
	// One read serves both the root line's count and the skew warnings' liveness.
	var proj *render.Projection
	if root || len(above) > 0 {
		if events, err := store.ReadAll(); err == nil {
			f := render.Fold(events)
			proj = &f
		}
	}
	for _, id := range above {
		w := fmt.Sprintf("⚠ %s sorts after this handoff (clock moved back?), so this handoff does not retire it", id)
		if proj != nil && isLive(*proj, id) {
			w += "; it is live in the log now"
		}
		skew = append(skew, w+".")
	}
	if !root {
		return fmt.Sprintf("handoff %s: replaces %s", ev.ID, ulidList(below)), skew
	}
	line = fmt.Sprintf("handoff %s: root", ev.ID)
	if proj == nil {
		return line, skew
	}
	others := 0
	for _, h := range proj.ResumeHandoffs[ev.Workstream] {
		if h.ID != ev.ID {
			others++
		}
	}
	if others > 0 {
		line += fmt.Sprintf("; %d other live position(s) on [%s] stay live", others, ev.Workstream)
	}
	return line, skew
}

// isLive reports whether id is a live position, on any workstream, in proj.
func isLive(proj render.Projection, id string) bool {
	for _, stack := range proj.ResumeHandoffs {
		for _, h := range stack {
			if h.ID == id {
				return true
			}
		}
	}
	return false
}
