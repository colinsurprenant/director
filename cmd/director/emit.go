package main

import (
	"flag"
	"fmt"
	"io"
	"os"
	"regexp"
	"sort"
	"strings"

	"github.com/colinsurprenant/director/internal/event"
	"github.com/colinsurprenant/director/internal/hook"
	"github.com/colinsurprenant/director/internal/id"
	"github.com/colinsurprenant/director/internal/render"
)

// stdinWhitespaceRoom is how much whitespace a stdin body may carry around its
// text beyond the store's cap (a heredoc's newline, indentation, blank lines);
// stdinReadLimit is the read bound: the cap, that room, and one byte whose
// presence says the input did not end inside the room.
const (
	stdinWhitespaceRoom = 4096
	stdinReadLimit      = event.MaxBodyBytes + stdinWhitespaceRoom + 1
)

// flagShaped matches one argument written like a flag, with or without an =value.
var flagShaped = regexp.MustCompile(`^(--?[A-Za-z][\w.-]*)(=|$)`)

// runEmit is the model-facing write path: it derives the workstream, builds the
// event from flags + body, and appends it (§5.3). It prints the new event's ULID
// to stdout so the model can copy it into a later resolve (§15.6), and echoes the
// resolved route to stderr. This is the only sanctioned way a semantic event
// reaches the log.
//
// The order is the contract, because every line printed or logged around the
// append is only as true as the point it is written at:
//  1. parse the flags and refuse malformed input (exit 2): a flag value that is
//     itself a flag, and an event the flags and body could never make, checked on
//     a probe with a placeholder id and workstream. Misuse exits 2 and a fault of
//     the system (the log cannot be read or written, no id can be minted) exits
//     1, each with one `emit:` prefix; they are told apart by where they happen,
//     never by reading an error string;
//  2. read the log where the write needs it, derive the workstream, apply the
//     guards and refusals (exit 2 or 1): nothing is written, printed or logged;
//  3. build the event and validate it: a failure prints its error and nothing else,
//     as no event exists to report on;
//  4. print the pre-append report to stderr: each line a fact about the log as
//     read, or what naming a ref does or does not retire, so it is true whether or
//     not the append lands (nothing kept, written or live-afterwards, emit_report.go
//     has the rule);
//  5. append;
//  6. only then print the ULID, the echo and the notices that claim the append
//     happened, and write the health-log records, each carrying the project and
//     the new event's ULID. A claim there that a position is live is read from
//     the fold including the new event. A failed append leaves nothing in the
//     health log about the event.
func runEmit(args []string) int {
	fs := flag.NewFlagSet("emit", flag.ContinueOnError)
	var typ, area, risk, refs, supersedes, conclude, workstream string
	fs.StringVar(&typ, "type", "", "event kind: decision|open-item|handoff|note")
	fs.StringVar(&area, "area", "", "subsystem/path tag")
	fs.StringVar(&risk, "risk", "", "low|escalate (decisions and open-items)")
	// The id lists are once-only: the stdlib string flag keeps the LAST value, so a
	// repeated --conclude would silently drop the first handoff.
	fs.Var(&onceValue{name: "refs", dst: &refs, list: true}, "refs", "comma-separated ULIDs this event references. On a handoff: the position(s) it replaces, all of one workstream. On a decision or a note it is a link and retires nothing: a decision's refs may not name a decision (see --supersedes), a note's may not name a handoff (see --conclude), and neither may name an id this log does not hold.")
	fs.Var(&onceValue{name: "supersedes", dst: &supersedes, list: true}, "supersedes", "decision only: ULIDs of the active decisions this one replaces whole; it retires exactly those.")
	fs.Var(&onceValue{name: "conclude", dst: &conclude, list: true}, "conclude", "note only: handoff ULIDs this note concludes (each a live position); it retires exactly those.")
	fs.Var(&onceValue{name: "workstream", dst: &workstream}, "workstream", "the workstream this event belongs to (default: this checkout's). Required on a handoff whose --refs belong to another workstream.")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if err := flagAsValue(fs, args); err != nil {
		failf("emit: %v\n", err)
		return 2
	}
	// A flag emit does not have is body text after a positional body, and nothing is
	// lost. Right after the stdin "-" it is refused: "- --to x" would be stored in place of
	// the text waiting on stdin.
	if next := fs.Arg(1); fs.Arg(0) == "-" && flagShaped.MatchString(next) && misplacedFlag(fs, next) == "" {
		failf("emit: %s after the stdin `-` is not a flag of emit; nothing was written\n", flagShaped.FindStringSubmatch(next)[1])
		return 2
	}
	// Words before a final "-" are not a body either: the "-" says the text is on
	// stdin. They get there when a flag's value is empty and unquoted, as in
	// `--area $A --to x -`: --area takes "--to", and "x -" would be stored.
	if n := fs.NArg(); n > 1 && fs.Arg(n-1) == "-" {
		failf("emit: %q stands before the stdin `-`, so nothing was written: the body is on stdin or in the arguments, not both (an empty flag value shifts the words after it)\n", strings.Join(fs.Args()[:n-1], " "))
		return 2
	}
	// Go's flag parsing stops at the first non-flag, so a flag written after the
	// body ("emit --type note - --conclude H") lands in fs.Args() and would be
	// swallowed into the body (or, after a "-", leave stdin unread), with exit 0
	// and the flag's effect silently lost. Only a token that IS one of this
	// FlagSet's flags is refused: a quoted body that merely contains "--refs" is
	// one token and passes.
	for _, tok := range fs.Args() {
		if name := misplacedFlag(fs, tok); name != "" {
			failf("emit: flag %s comes after the body; flags must come before the body (or the stdin `-`)\n", name)
			return 2
		}
	}
	body, code := bodyArg("emit", fs.Args())
	if code != 0 {
		return code
	}
	if typ == "" || body == "" {
		failf("emit: --type and a body are required\n")
		return 2
	}

	// passed reports whether a flag was PASSED, not whether it has a value: a flag
	// that came out empty (an unset shell variable) must fail loudly, not degrade to
	// the default it would have without it.
	passed := func(name string) bool {
		set := false
		fs.Visit(func(f *flag.Flag) { set = set || f.Name == name })
		return set
	}

	// A --conclude that came out empty must not degrade to a plain note that
	// silently concludes nothing.
	concludeSet := passed("conclude")
	if concludeSet && event.Kind(typ) != event.KindNote {
		failf("emit: --conclude is valid only with --type note (it concludes a handoff's resume point), not --type %s\n", typ)
		return 2
	}

	refList, err := canonicalIDs("--refs", refs)
	if err != nil {
		failf("emit: %v\n", err)
		return 2
	}
	// The same rule for --refs, on every event type: `--refs "$POS"` with POS unset
	// would otherwise store a root and exit 0, the intent to continue a position lost
	// without a word.
	if passed("refs") && len(refList) == 0 {
		failf("emit: --refs needs at least one ULID\n")
		return 2
	}
	// The same two rules for --supersedes: decisions only, and never empty.
	supersedesSet := passed("supersedes")
	if supersedesSet && event.Kind(typ) != event.KindDecision {
		failf("emit: --supersedes is valid only with --type decision (it replaces a decision), not --type %s\n", typ)
		return 2
	}
	supersedesList, err := canonicalIDs("--supersedes", supersedes)
	if err != nil {
		failf("emit: %v\n", err)
		return 2
	}
	if supersedesSet && len(supersedesList) == 0 {
		failf("emit: --supersedes needs at least one decision ULID\n")
		return 2
	}
	concludeList, err := canonicalIDs("--conclude", conclude)
	if err != nil {
		failf("emit: %v\n", err)
		return 2
	}
	if concludeSet && len(concludeList) == 0 {
		failf("emit: --conclude needs at least one handoff ULID\n")
		return 2
	}

	// A --workstream that came out empty must fail loudly, not degrade to the
	// checkout's default and put the event on the wrong line of work.
	if passed("workstream") {
		switch {
		case workstream == "":
			failf("emit: --workstream needs a name\n")
			return 2
		case !event.ValidWorkstreamName(workstream):
			failf("emit: %s\n", invalidWorkstreamFlagMessage(workstream))
			return 2
		}
	}

	// What the flags and the body would make must be a valid event, checked on a
	// probe with a placeholder id and workstream: an unknown --type, a --risk
	// where none is allowed or a value that is not one, an oversize positional
	// body are misuse (exit 2). The failures PrepareEmit and CommitEmit can still
	// report are the system's (exit 1), so the two are told apart by where they
	// occur, never by reading an error string. The stored refs are --refs followed
	// by --supersedes or --conclude, as below.
	kind := event.Kind(typ)
	params := event.EmitParams{Type: kind, Area: area, Risk: event.Risk(risk), Body: body}
	probe := params
	storedRefs := append(append(append([]string(nil), refList...), supersedesList...), concludeList...)
	probe.Refs = storedRefs
	if err := event.CheckEmitParams(probe); err != nil {
		failf("emit: %v\n", err)
		return 2
	}

	hub, ws, err := resolveContext()
	if err != nil {
		failf("emit: %v\n", err)
		return 1
	}
	store := event.NewStore(hub, ws.RepoKey)
	d := ws.ID // this checkout's default workstream

	// Which workstream the event lands on, and what the log must say first. Reads
	// follow the matrix of the design: a write whose effect depends on what the log
	// holds (a handoff with refs, a note with refs or --conclude, a decision with
	// refs or --supersedes) reads it and fails CLOSED, on an unreadable log and on one holding
	// events from a newer director; a handoff without refs reads it best effort and
	// appends either way; every other write does not read it. The newer-schema
	// check comes right after the read.
	target := workstream
	if target == "" {
		target = d
	}
	var report []string // step 4: true of the log as read, whether or not the append lands
	// afterNotices describe the append itself, so they are printed only once it has
	// succeeded: a failed append must not leave a line claiming the handoff was
	// written.
	var afterNotices []string
	var parents []string           // P: the handoffs a handoff's --refs names (none without refs)
	var liveBefore map[string]bool // the live positions of the log as read, for the echo (nil without refs)
	var replaced []event.Event     // the decisions --supersedes names, for the echo
	switch {
	case kind == event.KindNote && len(refList)+len(concludeList) > 0:
		if code, err := vetNoteRefs(store, refList, concludeList); err != nil {
			failf("emit: %v\n", err)
			return code
		}
	case kind == event.KindHandoff && len(refList) > 0:
		events, err := store.ReadAll()
		if err != nil {
			failf("emit: refused, nothing written: cannot read this project's log to check --refs (%v). If this is the first handoff of new work, drop --refs and cite those ULIDs in the body; to replace a position, your own earlier handoff on this line included, fix what the read error reports first.\n", err)
			return 1
		}
		if n := event.NewerCount(events); n > 0 {
			failf("emit: %v\n", emitNewerSchemaRefusal(n))
			return 1
		}
		routed, code, err := routeHandoff(events, refList, workstream, d)
		if err != nil {
			failf("emit: %v\n", err)
			return code
		}
		target = routed
		var unresolved []string
		parents, unresolved = splitHandoffRefs(events, refList)
		report, liveBefore = handoffReport(events, parents, unresolved)
	case kind == event.KindHandoff:
		if events, err := store.ReadAll(); err != nil {
			afterNotices = append(afterNotices, fmt.Sprintf("ℹ this project's log could not be read (%v); the handoff was appended without checks.", err))
		} else if n := event.NewerCount(events); n > 0 {
			report = append(report, fmt.Sprintf("⚠ this project's log holds %d event(s) from a newer director (schema ≥3); upgrade director.", n))
		}
	case kind == event.KindDecision && len(refList)+len(supersedesList) > 0:
		found, code, err := vetDecisionRefs(store, refList, supersedesList)
		if err != nil {
			failf("emit: %v\n", err)
			return code
		}
		replaced = found
	}

	// The default is checked last, and only when the event would carry it: an
	// event with --workstream, or a handoff continuing another workstream's
	// position, never carries the checkout default, so a bad default there does
	// not matter.
	if target == d && !event.ValidWorkstreamName(d) {
		failf("emit: %s\n", invalidDefaultMessage("emit", d))
		return 1
	}

	// The stored shape is the fold's own: a concluding note is a note whose refs
	// name the handoff, exactly as before --conclude existed, and a superseding
	// decision is one whose refs name the decision. The flags only move the intent
	// to the write site, where it can be checked. The lists are disjoint here
	// (vetNoteRefs refused a handoff in --refs and requires --conclude to name
	// handoffs; vetDecisionRefs does the same for decisions), so appending is the
	// whole merge.
	params.Refs = storedRefs
	ev, err := event.PrepareEmit(target, params)
	if err != nil {
		failf("emit: %v\n", err)
		return 1
	}

	// Validated, so the event is real: now the report. It goes to stderr before
	// the append and to the health log only after it (below).
	for _, n := range report {
		fmt.Fprintln(os.Stderr, n)
	}
	if err := event.CommitEmit(store, ev); err != nil {
		failf("emit: %v\n", err)
		return 1
	}

	// The append succeeded: everything below may speak of it. logged collects the
	// lines the health log records, in the order they were printed.
	logged := append([]string(nil), report...)
	for _, n := range afterNotices {
		fmt.Fprintln(os.Stderr, n)
		logged = append(logged, n)
	}
	// stdout stays the bare ULID and nothing else: callers read it from the
	// command output (the protocol forbids wrapping the call in command
	// substitution, which bash 3.2 breaks on a heredoc body with an odd
	// apostrophe count). The routing echo therefore goes to stderr, naming the
	// project and the workstream the event actually landed on, with the checkout
	// default when the two differ, so a session whose cwd drifted, or that named
	// another workstream, sees where its event went in its own transcript.
	fmt.Println(ev.ID)
	echo := fmt.Sprintf("→ %s · %s", ws.RepoKey, target)
	if target != d {
		echo += fmt.Sprintf(" (checkout default: %s)", render.NoControl(d))
	}
	fmt.Fprintln(os.Stderr, echo)
	switch {
	case kind == event.KindHandoff:
		line, skew := handoffEcho(store, ev, parents, liveBefore)
		fmt.Fprintln(os.Stderr, line)
		for _, w := range skew {
			fmt.Fprintln(os.Stderr, w)
			logged = append(logged, w)
		}
	case kind == event.KindNote && len(concludeList) > 0:
		fmt.Fprintf(os.Stderr, "concludes %s\n", ulidList(concludeList))
	case kind == event.KindDecision:
		// One line each, with what the retired decision says: the author sees in
		// the same turn that it is the one they meant, and what to restate if part
		// of it still holds. The body is stored as written, so an escape sequence in
		// it must not reach the terminal and hide this very line.
		for _, d := range replaced {
			fmt.Fprintf(os.Stderr, "supersedes %s\n", render.NoControl(render.DecisionLine(d)))
		}
	}
	for _, l := range logged {
		hook.LogHealthQuietly(hub, healthEventEmit, healthDetail(l, ws.RepoKey, ev.ID))
	}
	return 0
}

// bodyArg is the text a write verb was given: its trailing arguments joined with
// spaces, or stdin when the only one is "-". It is trimmed, and empty when there is
// none. A failure is reported under the verb's name and comes back as the exit code.
func bodyArg(verb string, pos []string) (body string, code int) {
	if len(pos) != 1 || pos[0] != "-" {
		return strings.TrimSpace(strings.Join(pos, " ")), 0
	}
	// A lone "-" is the reserved stdin sentinel, matched structurally so
	// "- foo" stays a literal positional body. Stdin is the protocol's
	// transport: a quoted heredoc reaches here verbatim, where a
	// double-quoted argument has already had $VAR, backticks and $( )
	// expanded by the shell. The cap is judged on the trimmed body,
	// exactly as the positional path is, so a heredoc's trailing newline
	// does not shrink it; the read therefore goes stdinWhitespaceRoom
	// bytes past the cap, so that trimming runs on the whole input and
	// nothing is cut before it. It stops one byte beyond that, so an
	// endless producer is never buffered whole, and an input that
	// reaches that byte is refused: a cut body is never stored.
	raw, err := io.ReadAll(io.LimitReader(os.Stdin, stdinReadLimit))
	if err != nil {
		failf("%s: read body from stdin: %v\n", verb, err)
		return "", 2
	}
	if len(raw) >= stdinReadLimit {
		failf("%s: stdin exceeds %d bytes: a body is capped at %d bytes, with at most %d bytes of whitespace around it\n", verb, stdinReadLimit-1, event.MaxBodyBytes, stdinWhitespaceRoom)
		return "", 2
	}
	body = strings.TrimSpace(string(raw))
	if len(body) > event.MaxBodyBytes {
		failf("%s: stdin body exceeds %d bytes\n", verb, event.MaxBodyBytes)
		return "", 2
	}
	return body, 0
}

// healthDetail is a health-log record's detail: the printed line, then the
// project and the new event's ULID, so a count of the records can be split by
// project and each traced to the event it came from. The tail is plain text
// after the line, which ParseHealthLine returns whole and doctor, reading only
// SessionStart records, never sees.
func healthDetail(line, project, eventID string) string {
	return fmt.Sprintf("%s [project=%s id=%s]", line, project, eventID)
}

// vetNoteRefs is the write-site gate for a note's refs, run BEFORE the append so
// a refusal leaves the log byte-identical. A note whose refs name a handoff
// CONCLUDES it, and a conclusion retires exactly the handoff it names. Which
// events are handoffs is only knowable from the log, and the shape (a ULID in
// --refs) is identical for a harmless cross-link and for that retirement, so
// concluding is explicit: --conclude names the handoffs to conclude (any
// workstream: /director:complete concludes dead siblings' too) and each must be
// a CURRENTLY LIVE position. A --refs that names a handoff is refused outright,
// even when --conclude also names it: --conclude alone is the way. --refs naming
// open-items, decisions or notes stays the ordinary cross-link it always was; one
// naming a ULID the log does not hold is refused as well, because a merged log
// could later deliver that id as a handoff and the note would then conclude it.
//
// It fails CLOSED when the log cannot be read (exit 1), and when it holds events
// from a newer director (exit 1): a wrong guess silently destroys positions, and
// the cost of refusing is a retried emit. A missing or empty log reads as no
// events, so there every id a note names is unknown: a --refs id is refused and a
// --conclude id cannot name a handoff, so the note passes only with neither.
//
// The returned code follows runEmit's convention: 2 for misuse, 1 for the
// unreadable log.
func vetNoteRefs(store *event.Store, refs, conclude []string) (int, error) {
	events, err := store.ReadAll()
	if err != nil {
		var flags []string
		if len(refs) > 0 {
			flags = append(flags, "--refs")
		}
		if len(conclude) > 0 {
			flags = append(flags, "--conclude")
		}
		list := strings.Join(flags, " and ")
		return 1, fmt.Errorf("cannot read this project's log to vet the note's %s (%v); refusing to append, since a handoff ULID there silently retires resume points. To record the note now, drop %s and cite the ULIDs in its body; to conclude, fix what the read error reports first", list, err, list)
	}
	if n := event.NewerCount(events); n > 0 {
		return 1, emitNewerSchemaRefusal(n)
	}

	named := make(map[string]bool, len(refs)+len(conclude))
	for _, r := range refs {
		named[r] = true
	}
	for _, c := range conclude {
		named[c] = true
	}
	// An id is a handoff if ANY line carrying it is one: the fold's rule
	// (fold.go:268 sets handoffWS on every handoff line; :288 reads it for a note
	// ref), and a log can hold a reused id (the fold documents it), so the last
	// line's kind is not the fold's answer. kind is only for naming a non-handoff.
	isHandoff := make(map[string]bool, len(named))
	kind := make(map[string]event.Kind, len(named))
	for _, e := range events {
		if !named[e.ID] {
			continue
		}
		if _, seen := kind[e.ID]; !seen {
			kind[e.ID] = e.Type
		}
		isHandoff[e.ID] = isHandoff[e.ID] || e.Type == event.KindHandoff
	}

	// The live positions of EVERY workstream, from the same snapshot (no second
	// read). A conclusion retires exactly the handoff it names, so naming one that
	// is no longer live retires nothing: the listing the author worked from is
	// stale, or the id was mis-copied. Refusing says so before the append, where
	// recording the note would claim a close-out that closed nothing.
	var live map[string]bool
	if len(conclude) > 0 {
		live = make(map[string]bool)
		for _, stack := range render.Fold(events).ResumeHandoffs {
			for _, h := range stack {
				live[h.ID] = true
			}
		}
	}

	for _, c := range conclude {
		switch k, found := kind[c]; {
		case !found:
			return 2, fmt.Errorf("--conclude id %s is not in this project's log; it must name a handoff (copy it from the digest's handoffs, or director render)", c)
		case !isHandoff[c]:
			return 2, fmt.Errorf("--conclude id %s is not a handoff (kind: %s); --conclude takes handoff ULIDs only (cross-link anything else with --refs)", c, k)
		case !live[c]:
			return 2, fmt.Errorf("--conclude id %s is not a live position (already concluded or replaced); list live positions with director render, or emit the note without --conclude if this close-out already ran", c)
		}
	}

	var offending []string
	for _, r := range refs {
		if isHandoff[r] {
			offending = append(offending, r)
		}
	}
	if len(offending) > 0 {
		// The cross-link remedy leads on purpose: an agent that only wants the
		// write to go through will take the first remedy offered, and swapping in
		// --conclude is the destructive one.
		return 2, fmt.Errorf("a note's --refs cannot name a handoff (%s): on a note, naming a handoff concludes it. To cross-link, drop it from --refs and cite its ULID in the note's body. To conclude it on purpose (a close-out, or a deliberate move), use --conclude <ULID>: it retires exactly the positions it names; conclude only a position you wrote, and ask the human before concluding one another session wrote", ulidList(offending))
	}

	// After the handoff check: an id the log does not hold is not yet a handoff,
	// but a merged log can deliver it as one later, and the note would conclude it.
	var unknown []string
	for _, r := range refs {
		if _, found := kind[r]; !found {
			unknown = append(unknown, r)
		}
	}
	if len(unknown) > 0 {
		sort.Strings(unknown)
		return 2, fmt.Errorf("a note's --refs names id(s) this project's log does not hold (%s): if such an id later arrives as a handoff (a merged log), this note would conclude it. Cite them in the note's body instead", strings.Join(unknown, ", "))
	}
	return 0, nil
}

// vetDecisionRefs is the same gate for a decision. A decision whose refs name a
// decision SUPERSEDES it, and the shape is again identical for a harmless "see
// also", which silently retired decisions that still held. So replacing is
// explicit: --supersedes names the decisions to replace, each currently active (a
// live promote-marker is one: superseding it is how a mispointed promotion is
// undone), and a --refs that names a decision, active or not, is refused. Links to
// open-items, notes and handoffs stay ordinary. An id the log does not hold is
// refused in both flags, because a merged log could later deliver it as a decision.
//
// It fails closed as vetNoteRefs does, with the same exit codes, and returns the
// decisions --supersedes names, in the order given.
func vetDecisionRefs(store *event.Store, refs, supersedes []string) ([]event.Event, int, error) {
	events, err := store.ReadAll()
	if err != nil {
		if len(supersedes) > 0 {
			return nil, 1, fmt.Errorf("refused, nothing written: cannot read this project's log to check a decision's --supersedes (%v); fix what the read error reports first: without --supersedes the old decision stays active beside this one.", err)
		}
		return nil, 1, fmt.Errorf("refused, nothing written: cannot read this project's log to check a decision's --refs (%v); fix what the read error reports, or drop --refs and cite the ULIDs in the body.", err)
	}
	if n := event.NewerCount(events); n > 0 {
		return nil, 1, emitNewerSchemaRefusal(n)
	}

	// As in vetNoteRefs, an id is a decision if ANY line carrying it is one: the
	// fold's rule, and a merged log can hold a reused id.
	kind := make(map[string]event.Kind)
	for _, e := range events {
		if _, seen := kind[e.ID]; !seen || e.Type == event.KindDecision {
			kind[e.ID] = e.Type
		}
	}

	var offending, unknown []string
	for _, r := range refs {
		switch k, found := kind[r]; {
		case !found:
			unknown = append(unknown, r)
		case k == event.KindDecision:
			offending = append(offending, r)
		}
	}
	if len(offending) > 0 {
		// The link remedy leads, as in vetNoteRefs: the first one offered is the
		// one taken, and --supersedes is the destructive one.
		return nil, 2, fmt.Errorf("a decision's --refs cannot name a decision (%s). Drop it from --refs and cite its ULID in the body, which retires nothing: that is right whenever the earlier decision still holds, in whole or in part. Only if it is still active and this one replaces it whole, use --supersedes <ULID>: it leaves the active decisions, so restate in this body anything of it that still holds", ulidList(offending))
	}
	if len(unknown) > 0 {
		sort.Strings(unknown)
		return nil, 2, fmt.Errorf("a decision's --refs names id(s) this project's log does not hold (%s): if such an id later arrives as a decision (a merged log), this one would supersede it. Cite them in the body instead", strings.Join(unknown, ", "))
	}
	if len(supersedes) == 0 {
		return nil, 0, nil
	}

	// A list per id: a merged log can hold one id on two decisions, and the ref
	// retires both.
	active := make(map[string][]event.Event)
	for _, d := range render.Fold(events).Decisions {
		active[d.ID] = append(active[d.ID], d)
	}
	var found []event.Event
	for _, s := range supersedes {
		if ds := active[s]; len(ds) > 0 {
			found = append(found, ds...)
			continue
		}
		switch k, held := kind[s]; {
		case !held:
			return nil, 2, fmt.Errorf("--supersedes id %s is not in this project's log; it must name a decision (copy it from director render)", s)
		case k != event.KindDecision:
			return nil, 2, fmt.Errorf("--supersedes id %s is not a decision (kind: %s); --supersedes takes decision ULIDs only (link anything else with --refs)", s, render.NoControl(string(k)))
		default:
			// It names no successor and no document. The log cannot tell a decision
			// that replaced this one from one that only linked to it before this gate
			// existed, and a chain can branch, so any single answer can send the author
			// to retire a decision that still holds. The search shows the candidates.
			return nil, 2, fmt.Errorf("--supersedes id %s is no longer active: remove it (and the flag itself, if it was the only id) and cite it in this decision's body. First see what became of it: director search --kind decision --limit 100 %s shows the decisions that name it and their current status. Some may only have linked to it; if one was itself replaced, search that one too, until nothing new turns up. If yours replaces an active one whole, read that one in full (director show), name it in --supersedes, and restate what still holds. If an active one promoted it to a document, change that document too", s, s)
		}
	}
	return found, 0, nil
}

// onceValue is a string flag that refuses a second occurrence. The stdlib
// string flag keeps the last value, which for --conclude means a repeated flag
// silently concludes only the final handoff; failing at parse makes the
// one-comma-separated-list rule loud (exit 2). list marks the flags that
// take a comma-separated list, whose error says to pass one; a single-valued
// flag (--workstream) has no list to point to.
type onceValue struct {
	name string
	dst  *string
	list bool
	set  bool
}

func (o *onceValue) String() string {
	if o == nil || o.dst == nil {
		return ""
	}
	return *o.dst
}

func (o *onceValue) Set(v string) error {
	if o.set {
		if !o.list {
			return fmt.Errorf("--%s given twice", o.name)
		}
		return fmt.Errorf("--%s given twice; pass one comma-separated list", o.name)
	}
	o.set = true
	*o.dst = v
	return nil
}

// misplacedFlag returns the flag part (-name or --name, without any =value) of
// a positional token that is exactly one of fs's flags, and "" for any other
// token.
func misplacedFlag(fs *flag.FlagSet, tok string) string {
	bare := strings.TrimPrefix(strings.TrimPrefix(tok, "-"), "-")
	if bare == tok { // no leading dash
		return ""
	}
	name, _, _ := strings.Cut(bare, "=")
	if fs.Lookup(name) == nil {
		return ""
	}
	flagPart, _, _ := strings.Cut(tok, "=")
	return flagPart
}

// flagAsValue refuses a non-bool flag whose value is the next argument shifted
// into its place: `--workstream "$W" --refs P -` with W empty and unquoted hands
// "--refs" to --workstream as its value, and the rest of the line is read as a
// body that never reaches stdin. A value is refused when it is one of fs's own
// flags (with or without an =value), or one of the bare tokens a caller
// cannot mean as a value: "-", "--", "-h", "-help" and "--help". Any other
// leading dash is a value: a workstream or project name derived from a
// repository whose name holds no letter or digit begins with one, and the
// remedy lines tell the user to pass it. Boolean flags take no value and are
// skipped. The error names the flag; the caller prefixes the command and exits 2.
//
// Every value a flag was given is checked, not only the last one fs kept
// (fs.Visit sees that alone, so `--area --risk --area api` looked clean). args is
// the list fs.Parse was given, and the walk consumes it as Go's flag package does
// (parseOne in go/src/flag/flag.go): a token that does not begin with a dash, or
// is exactly "-", or is "--" in flag position, ends the walk, as it ends parsing;
// otherwise one or two dashes are stripped and the name is cut at the first "=". A
// bool flag takes that one token. A non-bool flag written name=value has the text
// after the "=" checked and takes one token; written alone it has the NEXT token
// checked and takes two, whatever that token is, so in `--area -- body` the "--" is
// the value of --area and is refused. A shape the walk cannot classify (an
// undefined flag, a flag with no value left, bad syntax) has already failed
// fs.Parse, which runs first, so it ends the walk.
func flagAsValue(fs *flag.FlagSet, args []string) error {
	for i := 0; i < len(args); {
		tok := args[i]
		if len(tok) < 2 || tok[0] != '-' {
			return nil
		}
		dashes := 1
		if tok[1] == '-' {
			dashes = 2
			if len(tok) == 2 {
				return nil
			}
		}
		name, value, hasValue := strings.Cut(tok[dashes:], "=")
		if name == "" || name[0] == '-' {
			return nil
		}
		f := fs.Lookup(name)
		if f == nil {
			return nil
		}
		if b, ok := f.Value.(interface{ IsBoolFlag() bool }); ok && b.IsBoolFlag() {
			i++
			continue
		}
		used := 1
		if !hasValue {
			if i+1 >= len(args) {
				return nil
			}
			value, used = args[i+1], 2
		}
		if flagLikeValue(fs, value) {
			return fmt.Errorf("--%s is missing its value: found %q, which is a flag, not a value (an empty shell variable lets the next argument take its place)", f.Name, value)
		}
		i += used
	}
	return nil
}

// flagLikeValue reports whether v is a token flagAsValue refuses as the value of
// a flag: one of fs's own flags, or a bare dash or help spelling.
func flagLikeValue(fs *flag.FlagSet, v string) bool {
	switch v {
	case "-", "--", "-h", "-help", "--help":
		return true
	}
	return misplacedFlag(fs, v) != ""
}

// canonicalIDs splits a comma-separated flag value (--refs, --supersedes or
// --conclude, named for the error), canonicalizes each ULID, rejects malformed ones at the boundary,
// and de-duplicates (a repeated ref carries no extra meaning — the fold uses set
// membership — so only distinct, well-formed refs are stored).
func canonicalIDs(flagName, list string) ([]string, error) {
	if strings.TrimSpace(list) == "" {
		return nil, nil
	}
	var out []string
	seen := make(map[string]bool)
	for _, r := range strings.Split(list, ",") {
		r = strings.TrimSpace(r)
		if r == "" {
			continue
		}
		c, err := id.Parse(r)
		if err != nil {
			return nil, fmt.Errorf("invalid %s id %q: %w", flagName, r, err)
		}
		if seen[c] {
			continue
		}
		seen[c] = true
		out = append(out, c)
	}
	return out, nil
}
