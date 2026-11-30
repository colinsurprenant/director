package main

import (
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/colinsurprenant/director/internal/event"
	"github.com/colinsurprenant/director/internal/render"
)

// emit_route.go decides which workstream an emitted event belongs to and refuses
// the handoffs whose --refs would replace a position they do not belong with.
// Everything here runs BEFORE the append, over the one read of the log runEmit
// already made, so a refusal leaves the log byte-identical. The refusals are true
// under either schema stamp: a handoff's refs are only ever meant to replace
// positions of its own workstream.

// workstreamNameRule is the charset sentence every message about a workstream
// name repeats, so the wording cannot drift between emit, resolve and promote.
const workstreamNameRule = `only [A-Za-z0-9._-], and not "." or ".."`

// invalidWorkstreamFlagMessage is the exit-2 refusal of a --workstream value that
// is not a valid name.
func invalidWorkstreamFlagMessage(name string) string {
	return fmt.Sprintf(`invalid --workstream %q: a workstream name uses only [A-Za-z0-9._-] and is not "." or ".."`, name)
}

// invalidDefaultMessage is the exit-1 refusal when the event (or marker) would
// carry this checkout's default workstream id and that id is not a valid name,
// which only a hand-edited .director/workstream-id can cause. emit has a way
// out (--workstream); resolve and promote write a marker on the default and
// have none, so their text only says to fix the file.
func invalidDefaultMessage(verb, d string) string {
	base := fmt.Sprintf("this checkout's default workstream id %q (from .director/workstream-id) is not a valid workstream name (%s); ", d, workstreamNameRule)
	if verb == "emit" {
		return base + "pass --workstream <name>, or fix that file"
	}
	return base + "fix that file"
}

// newerSchemaRefusal is the one sentence resolve and promote print (after their
// own "<verb>: ") when the log holds events from a newer director.
func newerSchemaRefusal(n int) string {
	return fmt.Sprintf("refused, nothing written: this project's log holds %d event(s) from a newer director (schema ≥3); upgrade director.", n)
}

// ulidList renders ids ascending and joined with ", ", the one list format of
// every message here. It sorts a copy.
func ulidList(ids []string) string {
	sorted := append([]string(nil), ids...)
	sort.Strings(sorted)
	return strings.Join(sorted, ", ")
}

// routeHandoff derives the workstream of a handoff that carries refs, and refuses
// the shapes that would silently replace a position of another workstream. events
// is the project's log as read once; refs are canonical ULIDs; w is the
// --workstream value ("" when not given) and d the checkout default.
//
// P is the part of refs that are handoffs in this log (by the fold's rule, an id
// is a handoff if ANY line carrying it is one), and X the rest. The refusals come
// back as (2, error); the error text is everything after "emit: ". Remedy order is
// the no-receipt order: no harness has evidence the session read the positions it
// names, so the remedy that retires nothing leads, except where the session named
// the workstream itself (guard 3), where the likelier slip is the ref.
func routeHandoff(events []event.Event, refs []string, w, d string) (target string, code int, err error) {
	// workstreams[id] is the set of workstreams whose handoff lines carry id. A log
	// holds one per id unless a merged or hand-edited log reuses an id, in which
	// case the id counts under each, so such a ref reads as spanning.
	workstreams := make(map[string]map[string]bool, len(refs))
	named := make(map[string]bool, len(refs))
	for _, r := range refs {
		named[r] = true
	}
	for _, e := range events {
		if e.Type != event.KindHandoff || !named[e.ID] {
			continue
		}
		if workstreams[e.ID] == nil {
			workstreams[e.ID] = make(map[string]bool)
		}
		workstreams[e.ID][e.Workstream] = true
	}

	byWorkstream := make(map[string][]string) // workstream -> P's ids on it
	for _, r := range refs {
		for ws := range workstreams[r] {
			byWorkstream[ws] = append(byWorkstream[ws], r)
		}
	}
	if len(byWorkstream) == 0 {
		return "", 2, fmt.Errorf("refused, nothing written: --refs names no handoff in this project's log (%s). If you meant a position, fix --refs; only the first handoff of new work omits --refs, citing those ULIDs in the body.", ulidList(refs))
	}

	names := make([]string, 0, len(byWorkstream))
	for ws := range byWorkstream {
		names = append(names, ws)
	}
	sort.Strings(names)

	if len(names) > 1 {
		groups := make([]string, 0, len(names))
		for _, ws := range names {
			groups = append(groups, fmt.Sprintf("[%s] %s", render.NoControl(ws), ulidList(byWorkstream[ws])))
		}
		return "", 2, fmt.Errorf("refused, nothing written: --refs names positions of several workstreams (%s); a handoff replaces positions of one workstream only.\n"+
			"- A position you only started from is not replaced: drop it from --refs and cite its ULID in the body. Keep the refs of the workstream this handoff continues, with --workstream <that name> unless it is [%s].\n"+
			"- Only if this body carries the whole content of every listed position: emit it with --workstream <name>, naming in --refs your own earlier handoff there, if you have one (otherwise no --refs), then retire the listed positions you wrote (ask the human before concluding one another session wrote) with: director emit --type note --workstream <name> --conclude <their live ULIDs> -",
			strings.Join(groups, "; "), render.NoControl(d))
	}

	l := names[0]
	positions := ulidList(byWorkstream[l])
	// lp is l as the messages print it: a schema-1 name from the log is unchecked,
	// and a line break in it must not forge a line of emit's output.
	lp := render.NoControl(l)
	dp := render.NoControl(d) // the checkout default is read from a hand-editable file, so it is flattened the same way
	switch {
	case w != "" && w != l:
		live := "none"
		var ids []string
		for _, h := range render.Fold(events).ResumeHandoffs[w] {
			ids = append(ids, render.NoControl(h.ID)) // from the log: a line break in it must not forge a line
		}
		if len(ids) > 0 {
			live = ulidList(ids)
		}
		return "", 2, fmt.Errorf("refused, nothing written: --refs names position(s) of [%s] (%s), but --workstream is [%s]; a handoff replaces positions only on their own workstream.\n"+
			"- If you meant a position of [%s], fix --refs. Live on [%s]: %s.\n"+
			"- To move this work to [%s]: read each position in full (director show <ULID>), emit this body with --workstream %s, naming in --refs your own earlier handoff there, if you have one (otherwise no --refs), then conclude the moved positions you wrote (ask the human before concluding one another session wrote): director emit --type note --workstream %s --conclude <their live ULIDs> -",
			lp, positions, w, w, w, live, w, w, w)
	case w == "" && l != d:
		return "", 2, fmt.Errorf("refused, nothing written: --refs names position(s) of [%s] (%s), not this checkout's default [%s].\n"+
			"- If you only started from them: drop them from --refs and cite their ULIDs in the body; the handoff then lands on [%s] (or --workstream <name>), naming in --refs only your own earlier handoff there, if any.\n"+
			"- If this handoff replaces them: read each in full first (director show <ULID>), then re-run with --workstream %s.",
			lp, positions, dp, dp, lp)
	}
	return l, 0, nil
}

// emitNewerSchemaRefusal is emit's refusal for n > 0 events of era "newer" in the
// log it just read. The sentence names every write kind that acts on state this
// build cannot fold, which is why one text serves handoffs, notes and decisions.
func emitNewerSchemaRefusal(n int) error {
	return fmt.Errorf("refused, nothing written: this project's log holds %d event(s) from a newer director (schema ≥3); upgrade director before any write that replaces, concludes, supersedes, resolves or promotes.", n)
}

// newerSchemaN returns N when err is (or wraps) an *event.NewerSchemaError.
func newerSchemaN(err error) (int, bool) {
	var ns *event.NewerSchemaError
	if errors.As(err, &ns) {
		return ns.N, true
	}
	return 0, false
}
