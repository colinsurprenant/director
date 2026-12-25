package event

// write.go is the emit + resolve + promote orchestration the CLI calls — the
// sanctioned way new lines reach the LOG (§5.3). PrepareEmit mints the id, stamps
// the schema and timestamp, and builds a validated event; CommitEmit appends it.
// The CLI calls those two halves itself (cmd/director/emit.go), so its report can
// sit between them; Emit, the two in one call, has no caller outside tests.
// Resolve appends a close-marker
// after validating the target is a real, still-open open-item (§15.6); Promote
// appends a promote-marker after validating every target is a known original
// decision not superseded and not already claimed by a live promote-marker.
// All take an already-resolved workstream id: identity derivation lives in the
// CLI, not here.

import (
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"

	"github.com/colinsurprenant/director/internal/id"
)

// Resolve rejection causes, exposed as sentinels so the CLI can map each to a
// specific exit/message and tests can assert the precise failure (§15.6).
var (
	// ErrTargetNotFound is returned when the resolve target is not present in the
	// log as an original open-item — the "unknown/invented id" case.
	ErrTargetNotFound = errors.New("target is not a known open-item")
	// ErrAlreadyResolved is returned when a close-marker for the target already
	// exists — the double-close case.
	ErrAlreadyResolved = errors.New("target is already closed")
	// ErrReasonRequired is returned when nothing says why the item ended.
	ErrReasonRequired = errors.New("a close needs a reason")
	// ErrInvalidReason is returned for a reason that cannot be stored as one.
	ErrInvalidReason = errors.New("invalid reason")
	// ErrInvalidDestination is returned when --to names nothing a reader could
	// follow from the closed item.
	ErrInvalidDestination = errors.New("invalid destination")
)

// Promote rejection causes, same sentinel pattern as Resolve's: each maps to a
// specific CLI exit/message and a precise test assertion.
var (
	// ErrPromoteTargetNotFound is returned when a promote target is not present
	// in the log as an original decision — invented ids, non-decisions, and
	// promote-markers themselves (resolution metadata is never promotable).
	ErrPromoteTargetNotFound = errors.New("promote: target is not a known decision")
	// ErrAlreadyPromoted is returned when a prior promote-marker already names
	// the target — the double-promote case.
	ErrAlreadyPromoted = errors.New("promote: target is already promoted")
	// ErrTargetSuperseded is returned when a later decision's refs already
	// superseded the target: its rationale was replaced, not aged out, so
	// promoting it would plant a pointer to a decision that no longer stands.
	ErrTargetSuperseded = errors.New("promote: target is superseded")
	// ErrInvalidTarget is returned for target ids that fail before history is
	// even consulted (malformed / missing) — a user mistake, not a system fault.
	ErrInvalidTarget = errors.New("promote: invalid target id")
	// ErrInvalidDoc is returned when the destination fails the portable-address
	// shape check — likewise a user mistake.
	ErrInvalidDoc = errors.New("promote: invalid destination")
)

// ErrNewerSchema matches a *NewerSchemaError with errors.Is: the log holds events
// from a newer director, so a write that acts on the log's state is refused.
var ErrNewerSchema = errors.New("log holds events from a newer director")

// NewerSchemaError is what Resolve and Promote return when the log they just read
// holds N events of era "newer" (schema 3 or later). The CLI takes N from it, so
// the message needs no second pass over the log.
type NewerSchemaError struct{ N int }

func (e *NewerSchemaError) Error() string {
	return fmt.Sprintf("this project's log holds %d event(s) from a newer director (schema ≥3); upgrade director", e.N)
}

// Is makes errors.Is(err, ErrNewerSchema) true for every NewerSchemaError.
func (e *NewerSchemaError) Is(target error) bool { return target == ErrNewerSchema }

// EmitParams carries the model-supplied fields of a new event. The id, schema
// version, workstream, timestamp, and (for open-items) the initial open status
// are stamped by Emit, not the caller.
type EmitParams struct {
	Type        Kind
	Area        string
	Risk        Risk
	AddressedTo string
	Refs        []string
	Body        string
}

// Emit mints a ULID, builds the event from p, validates it, and appends it. It
// is PrepareEmit followed by CommitEmit. Open-items are stamped Status=open so
// the renderer's open-set fold and Resolve can find them. The event is appended
// only if it validates, so a bad param (e.g. a risk on a note) surfaces the
// validation error and writes nothing.
//
// Nothing outside tests calls Emit: a caller that has something to say between
// the two halves (the CLI's pre-append report) calls them itself, so what it
// prints is about an event that is known to be valid. The sanctioned creators of
// new log lines (§4.1) are CommitEmit, Resolve and Promote; Store.Append has no
// other non-test caller.
func Emit(store *Store, workstreamID string, p EmitParams) (Event, error) {
	ev, err := PrepareEmit(workstreamID, p)
	if err != nil {
		return Event{}, err
	}
	if err := CommitEmit(store, ev); err != nil {
		return Event{}, err
	}
	return ev, nil
}

// probeID and probeWorkstream stand in for the two fields CheckEmitParams does
// not have yet: the all-zero ULID parses, and "probe" is a valid workstream name.
const (
	probeID         = "00000000000000000000000000"
	probeWorkstream = "probe"
)

// newEmitEvent builds the event an emit of p stamps with newID on workstreamID:
// every field that depends on the params and on nothing else, shared by the probe
// and the real build so the two cannot disagree. An open-item starts open so the
// fold can track its lifecycle and Resolve can later close it (§17); other kinds
// leave status empty.
func newEmitEvent(newID, workstreamID string, p EmitParams) Event {
	ev := Event{
		ID:            newID,
		SchemaVersion: SchemaVersion,
		Type:          p.Type,
		Workstream:    workstreamID,
		Area:          p.Area,
		Risk:          p.Risk,
		AddressedTo:   p.AddressedTo,
		Refs:          p.Refs,
		TS:            time.Now().UTC().Format(time.RFC3339),
		Body:          p.Body,
	}
	if p.Type == KindOpenItem {
		ev.Status = StatusOpen
	}
	return ev
}

// CheckEmitParams reports whether p would build a valid event: it runs Validate
// on the event p would make, with a placeholder id and workstream that are valid,
// so it fails only for what the caller supplied (an unknown type, a risk where
// none is allowed or a value that is not one, an oversize body, a malformed ref).
// A caller that has the params before it has the log uses it to tell that misuse
// from the failures PrepareEmit and CommitEmit can still report, which are the
// system's: no id could be minted, or the log could not be written. It touches
// nothing and mints nothing.
func CheckEmitParams(p EmitParams) error {
	return newEmitEvent(probeID, probeWorkstream, p).Validate()
}

// PrepareEmit is the first half of Emit: it mints the id and builds the event,
// validated, without touching the log. A failure writes nothing and says nothing
// else about the event, which does not exist. Its errors carry no verb prefix:
// the caller that prints them names the verb once.
func PrepareEmit(workstreamID string, p EmitParams) (Event, error) {
	newID, err := id.New()
	if err != nil {
		return Event{}, fmt.Errorf("mint id: %w", err)
	}

	ev := newEmitEvent(newID, workstreamID, p)
	if err := ev.Validate(); err != nil {
		return Event{}, err
	}
	return ev, nil
}

// CommitEmit is the second half of Emit: it appends an event PrepareEmit built.
// The store re-validates and refuses a reused id or an oversized line, so this
// can still fail; only a nil return means the event is in the log. The store's
// error is returned as it is, with no verb prefix of its own.
func CommitEmit(store *Store, ev Event) error {
	return store.Append(ev)
}

// ResolveParams says how an open-item ended (docs/adr/0007).
type ResolveParams struct {
	// Reason is why the item is no longer an open loop. Required.
	Reason string
	// To is where the work went, when it moved, was replaced or was dropped: the
	// ULID of a decision or of an open open-item in the same log, a URL, or a
	// repo-relative path. Empty when the item simply ended.
	To string
}

// resolvedToPrefix starts the line of a close-marker's body that carries
// ResolveParams.To. The reason follows on the next line.
const resolvedToPrefix = "resolved-to: "

// Resolve closes an open-item by appending a close-marker that refs target. Per
// §15.6 the model copies a CLI-surfaced ULID and never invents one, so Resolve
// validates hard: target must parse, must already exist as an original open
// open-item, and must not already be closed. On success it appends a marker of
// the locked shape (type: open-item, status: closed, refs: [target] — §17) whose
// body says how the item ended, and returns the marker with the item it closed.
// Rejections come back as ErrTargetNotFound / ErrAlreadyResolved, then
// ErrReasonRequired / ErrInvalidReason / ErrInvalidDestination, these with the item,
// so that the caller can show what was about to be closed. A log that holds an event from a
// newer director is refused before the target is looked at (*NewerSchemaError):
// this build cannot tell what the newer events did to the item. As in PrepareEmit,
// the errors carry no verb prefix: the caller that prints them names the verb once.
func Resolve(store *Store, workstreamID, target string, p ResolveParams) (marker, item Event, err error) {
	canonical, err := id.Parse(target)
	if err != nil {
		return Event{}, Event{}, fmt.Errorf("invalid target id %q: %w", target, err)
	}

	events, err := store.ReadAll()
	if err != nil {
		return Event{}, Event{}, fmt.Errorf("read log: %w", err)
	}
	if n := NewerCount(events); n > 0 {
		return Event{}, Event{}, &NewerSchemaError{N: n}
	}

	// id.Parse already canonicalized the target, so the comparison is exact (a
	// lowercase/typo'd ref cannot slip through — §15.6).
	item, open, found := findOpenItem(events, canonical)
	if !found {
		return Event{}, Event{}, fmt.Errorf("%w: %s", ErrTargetNotFound, canonical)
	}
	if !open {
		return Event{}, Event{}, fmt.Errorf("%w: %s", ErrAlreadyResolved, canonical)
	}

	reason := strings.TrimSpace(p.Reason)
	if reason == "" {
		return Event{}, item, ErrReasonRequired
	}
	if strings.HasPrefix(reason, resolvedToPrefix) {
		return Event{}, item, fmt.Errorf("%w: it starts with %q, which is how a destination is stored; pass that with --to", ErrInvalidReason, resolvedToPrefix)
	}
	body := reason
	if to := strings.TrimSpace(p.To); to != "" {
		if to, err = checkDestination(events, canonical, to); err != nil {
			return Event{}, item, err
		}
		body = resolvedToPrefix + to + "\n" + reason
	}
	if len(body) > MaxBodyBytes {
		return Event{}, item, fmt.Errorf("%w: with its destination it is %d bytes, exceeds the %d-byte cap", ErrInvalidReason, len(body), MaxBodyBytes)
	}

	markerID, err := id.New()
	if err != nil {
		return Event{}, item, fmt.Errorf("mint marker id: %w", err)
	}
	marker = Event{
		ID:            markerID,
		SchemaVersion: SchemaVersion,
		Type:          KindOpenItem,
		Workstream:    workstreamID,
		Status:        StatusClosed,
		Refs:          []string{canonical},
		TS:            time.Now().UTC().Format(time.RFC3339),
		Body:          body,
	}
	if err := marker.Validate(); err != nil {
		return Event{}, item, err
	}
	if err := store.Append(marker); err != nil {
		return Event{}, item, err
	}
	return marker, item, nil
}

// findOpenItem looks an original open-item up by its canonical id: the open-item
// line itself (status open or empty), never a close-marker, which carries status
// closed. open is false once a close-marker refs it.
func findOpenItem(events []Event, canonical string) (item Event, open, found bool) {
	open = true
	for _, ev := range events {
		if ev.Type != KindOpenItem {
			continue
		}
		if ev.Status == StatusClosed {
			if refsContain(ev.Refs, canonical) {
				open = false
			}
		} else if ev.ID == canonical && !found { // the first line of a reused id, as show takes it
			item, found = ev, true
		}
	}
	return item, open && found, found
}

// checkDestination vets where an item's work went and returns it as it is stored,
// an id in canonical form. An id has to name something a reader can follow in
// this log: a decision (the item was answered or dropped by it) or another
// open-item that is still open (the item was replaced by it). Anything else is an
// address, held to destinationProblem.
func checkDestination(events []Event, target, to string) (string, error) {
	canonical, err := id.Parse(to)
	if err != nil {
		// A list of ids, a mistyped one or the start of one is a legal file name, so
		// it would be stored as a path and lead nowhere.
		for _, piece := range strings.FieldsFunc(to, func(r rune) bool { return r == ',' || r == ';' || unicode.IsSpace(r) }) {
			if meantAsID(piece) {
				return "", fmt.Errorf("%w: %q is not one whole ULID; pass one, copied in full, and name any other in the reason", ErrInvalidDestination, to)
			}
		}
		if problem := destinationProblem(to); problem != "" {
			return "", fmt.Errorf("%w: %s", ErrInvalidDestination, problem)
		}
		return to, nil
	}
	if canonical == target {
		return "", fmt.Errorf("%w: %s is the item being closed", ErrInvalidDestination, canonical)
	}
	for _, ev := range events {
		if ev.ID == canonical && ev.Type == KindDecision {
			return canonical, nil
		}
	}
	if _, open, found := findOpenItem(events, canonical); found {
		if !open {
			return "", fmt.Errorf("%w: %s is a closed open-item; name the one that carries the work now", ErrInvalidDestination, canonical)
		}
		return canonical, nil
	}
	return "", fmt.Errorf("%w: this log holds no decision or open-item %s", ErrInvalidDestination, canonical)
}

// meantAsID reports whether s, which is not a ULID, was probably meant as one: six or
// more letters and digits and nothing else, the first a 0, as in every ULID minted
// before the year 3084. A word such as README does not start with 0, and a file name
// such as 0007-why.md holds more than letters and digits.
func meantAsID(s string) bool {
	s = strings.Trim(s, "\"'`.,;:()[]<>")
	if len(s) < id.MinPrefix || s[0] != '0' {
		return false
	}
	for _, r := range s {
		if r > unicode.MaxASCII || !(unicode.IsLetter(r) || unicode.IsDigit(r)) {
			return false
		}
	}
	return true
}

// destinationProblem says what keeps to from being one address, or "". It is
// addressProblem plus one rule: an address holds no space, so a sentence is never
// taken for one.
func destinationProblem(to string) string {
	if strings.IndexFunc(to, func(r rune) bool { return unicode.IsSpace(r) || IsControlRune(r) }) >= 0 {
		return fmt.Sprintf("%q holds a space or a control character; pass one ULID, URL or repo-relative path, and put the rest in the reason", to)
	}
	return addressProblem(to)
}

// CloseReason splits a close-marker's body into why the item ended and where its
// work went. The first line is a destination only when it has the prefix and the
// shape of an address (destinationProblem); any other body is all reason. The shape
// is all it can check: a marker written by hand can name an id this log does not
// hold, which Resolve refuses to write.
func (e Event) CloseReason() (reason, to string) {
	first, rest, _ := strings.Cut(e.Body, "\n")
	if addr, ok := strings.CutPrefix(first, resolvedToPrefix); ok {
		if addr = strings.TrimSpace(addr); addr != "" && destinationProblem(addr) == "" {
			return strings.TrimSpace(rest), addr
		}
	}
	return strings.TrimSpace(e.Body), ""
}

// Promote folds aged-but-durable decision rationale out of the fast read model
// by appending one promote-marker: a decision with status=promoted whose Refs
// name the promoted decisions and whose PromotedTo names the doc the rationale
// now lives in. The fold's existing supersession rule drops the targets from
// the active set; the marker itself stays active as the doc pointer. Validation
// is Resolve-parity: every target must be a known original decision, not
// superseded by an ordinary decision, and not already claimed by a LIVE
// promote-marker (a target whose marker was itself superseded is deliberately
// re-promotable — the recovery path). The whole batch is validated before
// anything is appended (one bad target rejects the marker, writes nothing). A log
// that holds an event from a newer director is refused first, as in Resolve.
// Like Resolve, the validate-then-append window is single-process: a concurrent
// writer can land a duplicate or superseding event in between. That is accepted
// by design — the fold is a monotone set union, so duplicate markers coexist
// harmlessly and nothing is lost; a lock could only ever cover one machine anyway.
func Promote(store *Store, workstreamID string, targets []string, doc string) (Event, error) {
	if len(targets) == 0 {
		return Event{}, fmt.Errorf("%w: at least one target is required", ErrInvalidTarget)
	}
	doc = strings.TrimSpace(doc)
	if doc == "" {
		return Event{}, fmt.Errorf("%w: a destination doc is required", ErrInvalidDoc)
	}
	if err := checkPortableAddress(doc); err != nil {
		return Event{}, err
	}

	// Canonicalize and de-duplicate the batch up front (set semantics, like refs).
	var canonical []string
	seen := make(map[string]bool)
	for _, t := range targets {
		c, err := id.Parse(t)
		if err != nil {
			return Event{}, fmt.Errorf("%w %q: %v", ErrInvalidTarget, t, err)
		}
		if seen[c] {
			continue
		}
		seen[c] = true
		canonical = append(canonical, c)
	}

	events, err := store.ReadAll()
	if err != nil {
		return Event{}, fmt.Errorf("promote: read log: %w", err)
	}
	if n := NewerCount(events); n > 0 {
		return Event{}, &NewerSchemaError{N: n}
	}

	// Pass 1: every id named by any decision's refs. Supersession is monotone,
	// so this set also tells us which promote-markers are themselves dead.
	allRefs := make(map[string]bool)
	for _, ev := range events {
		if ev.Type != KindDecision {
			continue
		}
		for _, ref := range ev.Refs {
			allRefs[ref] = true
		}
	}

	// Pass 2: index original decisions, and split the ids named by decisions'
	// refs into promoted (named by a LIVE promote-marker) vs superseded (named
	// by an ordinary decision) — the two are rejected with different messages
	// because the remedies differ. Only live markers hold a "promoted" claim:
	// a superseded marker releases it, which is the typo-recovery path — a
	// mispointed promotion is undone by superseding the bad marker, then
	// re-promoting to the correct address. The FOLD is untouched by this
	// distinction (its supersession stays monotone; promoted decisions never
	// resurface); this is write-side validation only.
	decisions := make(map[string]bool)
	promoted := make(map[string]bool)
	superseded := make(map[string]bool)
	for _, ev := range events {
		if ev.Type != KindDecision {
			continue
		}
		if ev.Status != StatusPromoted {
			decisions[ev.ID] = true
		}
		for _, ref := range ev.Refs {
			if ev.Status == StatusPromoted {
				if !allRefs[ev.ID] {
					promoted[ref] = true
				}
			} else {
				superseded[ref] = true
			}
		}
	}

	for _, c := range canonical {
		if !decisions[c] {
			return Event{}, fmt.Errorf("%w: %s", ErrPromoteTargetNotFound, c)
		}
		if promoted[c] {
			return Event{}, fmt.Errorf("%w: %s", ErrAlreadyPromoted, c)
		}
		if superseded[c] {
			return Event{}, fmt.Errorf("%w: %s", ErrTargetSuperseded, c)
		}
	}

	markerID, err := id.New()
	if err != nil {
		return Event{}, fmt.Errorf("promote: mint marker id: %w", err)
	}
	noun := "decision"
	if len(canonical) > 1 {
		noun = "decisions"
	}
	marker := Event{
		ID:            markerID,
		SchemaVersion: SchemaVersion,
		Type:          KindDecision,
		Workstream:    workstreamID,
		Status:        StatusPromoted,
		PromotedTo:    doc,
		Refs:          canonical,
		TS:            time.Now().UTC().Format(time.RFC3339),
		Body:          fmt.Sprintf("promoted → %s (%d %s)", doc, len(canonical), noun),
	}
	if err := marker.Validate(); err != nil {
		return Event{}, fmt.Errorf("promote: %w", err)
	}
	if err := store.Append(marker); err != nil {
		return Event{}, fmt.Errorf("promote: %w", err)
	}
	return marker, nil
}

// checkPortableAddress is addressProblem as Promote reports it.
func checkPortableAddress(doc string) error {
	if problem := addressProblem(doc); problem != "" {
		return fmt.Errorf("%w: %s", ErrInvalidDoc, problem)
	}
	return nil
}

// addressProblem enforces the one shape rule on an address a marker stores
// (promoted_to, a close's destination) and says what breaks it, or "": the address
// must travel with the log (multi-machine sync, succession). Checks are
// host-independent — a log written on macOS is read on Linux and vice versa —
// so Unix roots, Windows drive letters, and UNC paths are all rejected
// regardless of the OS running the binary. What the doc contains is the
// human's business, not Director's.
func addressProblem(doc string) string {
	reject := func(why string) string {
		return fmt.Sprintf("%q is %s; use a portable address (repo-relative path or URL)", doc, why)
	}
	for _, r := range doc {
		if r < 0x20 || r == 0x7f {
			return reject("not a single-line address (control character)")
		}
	}
	if len(doc) > MaxPromotedToBytes {
		return fmt.Sprintf("destination is %d bytes, exceeds the %d-byte cap", len(doc), MaxPromotedToBytes)
	}
	switch {
	case strings.HasPrefix(doc, "/"):
		return reject("an absolute path")
	case strings.HasPrefix(doc, "~"):
		return reject("a home-relative path")
	case strings.HasPrefix(doc, `\`):
		return reject("a rooted or UNC path")
	// Any single letter + colon is treated as a Windows drive reference (rooted
	// C:\x or drive-relative C:foo — both machine-specific). RFC 3986 does
	// permit single-letter URL schemes, but none is registered in practice, and
	// a drive letter is indistinguishable from one — so single-letter schemes
	// are deliberately sacrificed. Real schemes (https:, mailto:) are ≥2
	// letters and unaffected.
	case len(doc) >= 2 && isASCIILetter(doc[0]) && doc[1] == ':':
		return reject("a drive-letter path")
	case strings.HasPrefix(strings.ToLower(doc), "file:"):
		return reject("a machine-local URL")
	}
	for _, seg := range strings.FieldsFunc(doc, func(r rune) bool { return r == '/' || r == '\\' }) {
		if seg == ".." {
			return reject("a repo-escaping path")
		}
	}
	return ""
}

func isASCIILetter(b byte) bool { return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') }

// refsContain reports whether refs holds target (already-canonical ids).
func refsContain(refs []string, target string) bool {
	for _, r := range refs {
		if r == target {
			return true
		}
	}
	return false
}
