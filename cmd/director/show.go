package main

import (
	"flag"
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/colinsurprenant/director/internal/event"
	"github.com/colinsurprenant/director/internal/id"
	"github.com/colinsurprenant/director/internal/render"
)

const showUsage = `usage: director show [--project <repo-key>] [--json] <ulid or unique prefix>
Prints one event in full, and how it ended if it did. The first 6 or more characters of a
ULID are enough when only one event starts with them.
  --project   the project to read (default: this checkout's)
  --json      the event and its lifecycle in the versioned JSON envelope
`

// runShow prints one event's full record by ULID — the read affordance the
// line-capped digest points at (§15.5): digest entries are headlines, `show` is
// the full body one deterministic hop away. Read-only; it adds no event kind
// and writes nothing, so the locked write surface (4 kinds + boundary
// commands) is untouched.
func runShow(args []string) int {
	fs := flag.NewFlagSet("show", flag.ContinueOnError)
	fs.Usage = func() { fmt.Fprint(fs.Output(), showUsage) }
	var project string
	var jsonOutput bool
	fs.StringVar(&project, "project", "", "")
	fs.BoolVar(&jsonOutput, "json", false, "")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if err := flagAsValue(fs, args); err != nil {
		fmt.Fprintf(os.Stderr, "show: %v\n", err)
		return 2
	}
	if err := checkProjectFlag(fs, project); err != nil {
		fmt.Fprintf(os.Stderr, "show: %v\n", err)
		return 2
	}
	if fs.NArg() != 1 {
		fmt.Fprint(os.Stderr, showUsage)
		return 2
	}
	// A whole ULID is strict-parsed and canonicalized as resolve does it
	// (internal/event/write.go), so a lowercase id matches and a malformed one is
	// a usage error (exit 2) — not a misleading "no event" miss. Unlike resolve,
	// show also takes a prefix: log entries cite ids that way, and a read that
	// finds the wrong event does no harm.
	parse, isPrefix := id.Parse, len(fs.Arg(0)) < ulidLen
	if isPrefix {
		parse = id.ParsePrefix
	}
	target, err := parse(fs.Arg(0))
	if err != nil {
		fmt.Fprintf(os.Stderr, "show: invalid ulid %q: %v\n", fs.Arg(0), err)
		return 2
	}

	hub, repoKey, err := projectTarget(project)
	if err != nil {
		fmt.Fprintf(os.Stderr, "show: %v\n", err)
		return 1
	}

	store := event.NewStore(hub, repoKey)
	events, err := store.ReadAll()
	if err != nil {
		fmt.Fprintf(os.Stderr, "show: %v\n", err)
		return 1
	}
	if isPrefix {
		matches := eventsWithPrefix(events, target)
		if len(matches) > 1 {
			fmt.Fprintf(os.Stderr, "show: %s matches %d events in %s, newest first:\n", target, len(matches), repoKey)
			for _, ev := range matches[:min(len(matches), maxPrefixCandidates)] {
				fmt.Fprintf(os.Stderr, "  %s\n", render.EventLine(ev, prefixCandidateRunes))
			}
			return 1
		}
		if len(matches) == 1 {
			target = matches[0].ID
		}
	}
	// The fold is what knows whether the record is still live, so it runs over
	// the same set the lookup scans. The text form prints the fold's Retired
	// entry for the event as it always has, and touches nothing else: text
	// output is unchanged by --json. The JSON form goes through
	// render.LifecycleOf, which adds the per-kind guard, and on every valid log
	// the two agree (pinned by TestLifecycleAgreement).
	proj := render.Fold(events)
	for _, ev := range events {
		if ev.ID == target {
			if jsonOutput {
				out, err := render.ShowJSON(proj, events, repoKey, ev)
				if err != nil {
					fmt.Fprintf(os.Stderr, "show: %v\n", err)
					return 1
				}
				fmt.Print(string(out))
				return 0
			}
			fmt.Print(formatEvent(ev, proj.Retired[ev.ID], render.ClosingOf(proj, events, ev)))
			return 0
		}
	}
	fmt.Fprintf(os.Stderr, "show: no event %s in %s — ULIDs come from the digest, `director render`, or an emit; another project's event needs --project\n", target, repoKey)
	return 1
}

// ulidLen is the length of a whole ULID; a shorter argument to show is a prefix.
const ulidLen = 26

// What an ambiguous prefix lists: how many of the events it matches, and how
// much of each body.
const (
	maxPrefixCandidates  = 10
	prefixCandidateRunes = 80
)

// eventsWithPrefix returns the events whose id starts with prefix, newest first,
// one per id.
func eventsWithPrefix(events []event.Event, prefix string) []event.Event {
	var matches []event.Event
	for _, ev := range events {
		if strings.HasPrefix(ev.ID, prefix) {
			matches = append(matches, ev)
		}
	}
	slices.SortStableFunc(matches, func(a, b event.Event) int { return strings.Compare(b.ID, a.ID) })
	return slices.CompactFunc(matches, func(a, b event.Event) bool { return a.ID == b.ID })
}

// formatEvent renders one event in full: a headline line mirroring the digest
// grammar (so the two are visually relatable), the remaining metadata, then the
// untruncated body verbatim. Every field is printed AS RECORDED, with two
// exceptions: a control character in a header line becomes a space, and a closed
// open-item shows [status:closed], not the open it was written with, because many
// readers stop at the first line. The JSON form keeps the recorded status. The
// derived additions are the trailing `lifecycle:` line, which the fold (not
// this function) decides, and the `reason:` line a close adds to it: they tell a
// reader who followed a pointer here how the event ended,
// and are absent for an active event, whose
// output is byte-for-byte the as-recorded record. On a valid log its verb is the
// lifecycle string `show --json` carries for the same event.
func formatEvent(ev event.Event, retirement render.Retirement, closing render.Closing) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s %s", render.NoControl(ev.ID), render.NoControl(string(ev.Type)))
	status := ev.Status
	if ev.Type == event.KindOpenItem && retirement.Verb == render.VerbClosed {
		status = event.StatusClosed
	}
	if status != "" {
		fmt.Fprintf(&b, " [status:%s]", render.NoControl(string(status)))
	}
	if ev.Area != "" {
		fmt.Fprintf(&b, " [%s]", render.NoControl(ev.Area))
	}
	if ev.Risk != "" {
		fmt.Fprintf(&b, " [risk:%s]", render.NoControl(string(ev.Risk)))
	}
	b.WriteString("\n")
	fmt.Fprintf(&b, "workstream: %s\n", render.NoControl(ev.Workstream))
	if ev.TS != "" {
		fmt.Fprintf(&b, "ts: %s\n", render.NoControl(ev.TS))
	}
	if ev.PromotedTo != "" {
		fmt.Fprintf(&b, "promoted_to: %s\n", render.NoControl(ev.PromotedTo))
	}
	if len(ev.Refs) > 0 {
		fmt.Fprintf(&b, "refs: %s\n", render.NoControl(strings.Join(ev.Refs, " ")))
	}
	// Last of the header lines.
	if retirement.By != "" {
		fmt.Fprintf(&b, "lifecycle: %s\n", render.RetirementLabel(retirement, closing))
		// On one line, whatever the close holds: a line break in it could forge the
		// header lines around it.
		if closing.Reason != "" {
			fmt.Fprintf(&b, "reason: %s\n", render.NoControl(closing.Reason))
		}
	}
	b.WriteString("\n")
	b.WriteString(ev.Body)
	if !strings.HasSuffix(ev.Body, "\n") {
		b.WriteString("\n")
	}
	return b.String()
}
