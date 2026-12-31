// Package event defines the LOG entry — the durable, append-only unit of record
// (§2, §5.2) — plus its validation and NDJSON line marshaling. The four
// model-emitted semantic kinds and their lifecycle are locked by §17; the file
// I/O that appends these lines lands in Phase 2 (internal/event/store.go).
package event

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"regexp"
	"unicode"

	"github.com/colinsurprenant/director/internal/id"
)

// The event schema versions. An event carries one so a migration can branch on
// it without a flag day (§15.6). Version 1 is the original retirement rules
// (an unqualified handoff sweeps, a conclusion is a high-water mark); version 2
// retires exactly what an event names. Era maps a stamped version to the rules
// the fold applies, and Validate accepts both.
const (
	SchemaV1 = 1
	SchemaV2 = 2
)

// SchemaVersion is the version the writer stamps on every event it appends: 2,
// so a handoff retires exactly the positions its refs name and a conclusion
// exactly the handoffs it names. Events already stored as version 1 keep folding
// by the version-1 rules (Era); only what is appended from here on is stamped 2.
const SchemaVersion = SchemaV2

// MaxBodyBytes caps the model-authored body so a single event's marshaled NDJSON
// line can never exceed the read path's scanner limit (store.maxLineBytes, 1 MiB).
// 64 KiB is generous for prose while leaving ample headroom for JSON escaping
// (worst case ~6×) plus the rest of the event, so the writer can never emit a
// line ReadAll/Tail would reject as too-long — which would otherwise brick every
// projection over that repo's log.
const MaxBodyBytes = 64 * 1024

// MaxPromotedToBytes caps the promote-marker's doc address for the same reason
// MaxBodyBytes caps the body: promoted_to is the only other free-text field
// without a structural bound, and an oversized value would produce a log line
// the scanner rejects. 4 KiB comfortably fits any repo path or URL. Field caps
// alone do NOT bound the line — refs are deliberately unbounded — so
// Store.Append enforces the reader's line limit as the final guard.
const MaxPromotedToBytes = 4 * 1024

// Kind is one of the four canonical model-emitted semantic kinds (§17).
// `blocker` is absorbed into open-item+risk:escalate; `done` is fleet-liveness
// only and never appears here.
type Kind string

const (
	KindDecision Kind = "decision"  // a choice + what it affects
	KindOpenItem Kind = "open-item" // open loop / follow-up / deferred (open→closed)
	KindHandoff  Kind = "handoff"   // current task · next action · hypotheses · dead ends
	KindNote     Kind = "note"      // context to be read on demand; a finished task's outcome
)

// Risk tags decisions and marks the "needs a human" subset of open-items (§17).
type Risk string

const (
	RiskLow      Risk = "low"
	RiskEscalate Risk = "escalate"
)

// Status is the lifecycle field. open/closed is the open-item lifecycle (§17
// close-marker format); promoted marks a promote-marker — a decision whose Refs
// name decisions whose rationale moved into a slow-layer doc (PromotedTo). Both
// lifecycles advance by appending a new marker entry, never an in-place edit.
type Status string

const (
	StatusOpen     Status = "open"
	StatusClosed   Status = "closed"
	StatusPromoted Status = "promoted"
)

// Event is one LOG entry. The JSON tags are the on-disk NDJSON line (§15.2);
// optional fields are omitted when empty so the close-marker and plain notes
// stay minimal and the wire shape is stable.
type Event struct {
	ID            string   `json:"id"`
	SchemaVersion int      `json:"schema_version"`
	Type          Kind     `json:"type"`
	Workstream    string   `json:"workstream"`
	Area          string   `json:"area,omitempty"`
	Risk          Risk     `json:"risk,omitempty"`
	Status        Status   `json:"status,omitempty"`
	AddressedTo   string   `json:"addressed_to,omitempty"` // no writer sets it any more; kept so a line that has it still reads
	PromotedTo    string   `json:"promoted_to,omitempty"`  // promote-markers only: the doc the rationale moved into
	Refs          []string `json:"refs,omitempty"`
	TS            string   `json:"ts,omitempty"` // display-only; ULID is the ordering key (§10)
	Body          string   `json:"body,omitempty"`
}

// EraNewer is what Era reports for an event stamped with a schema version this
// build does not know (3 or more).
const EraNewer = 3

// Era reports which retirement rules govern e, as a pure function of the one
// event: 1 when schema_version is at most 1 (an absent field decodes to 0),
// 2 when it is exactly 2, and EraNewer for 3 or more. Newer events fold by the
// era-2 rules and are counted, so a log written by a future binary degrades to
// the nearest rules this one knows instead of being misread as schema 1. That
// holds only for a line that still parses: a later schema may add fields but
// must never change the type of an existing one, and schema_version stays a JSON
// integer. Any value but a JSON integer or null fails the read of the whole log
// (scan in store.go) and is not skipped; a null reads as an absent field does
// (Go's decoder leaves the field untouched), as schema 1. See "Additive-only
// schema" in docs/architecture/08-crosscutting-concepts.md.
func Era(e Event) int {
	switch {
	case e.SchemaVersion <= SchemaV1:
		return 1
	case e.SchemaVersion == SchemaV2:
		return 2
	default:
		return EraNewer
	}
}

// NewerCount is how many of events carry a schema version this build does not
// know (era "newer"). The write path refuses what would replace, conclude,
// supersede, resolve or promote on a log that holds any, because this build
// cannot fold those events by their own rules.
func NewerCount(events []Event) int {
	n := 0
	for _, e := range events {
		if Era(e) == EraNewer {
			n++
		}
	}
	return n
}

// workstreamName is the charset a schema-2 workstream must use. v1 workstreams
// are not checked: they are whatever the old writer derived.
var workstreamName = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)

// ValidWorkstreamName reports whether name is a workstream name the schema-2
// rules accept: one token of letters, digits, '.', '_' and '-', and not "." or
// "..". There is no length bound, because derived names are unbounded. The CLI
// checks a name with it before the write, so a bad one is refused with a message
// that names the cause instead of surfacing as a Validate error.
func ValidWorkstreamName(name string) bool {
	return workstreamName.MatchString(name) && name != "." && name != ".."
}

// ValidRepoKey reports whether key is a canonical repo key: one token of the
// characters identity's slug keeps, and not "." or "..". The rule is the one for
// workstream names. A key becomes a path segment under the hub, and not every key
// is derived here: --project takes one, and a repository can ship its own
// .director/repo-key. CheckKeySegment adds the names that are no folder on
// Windows, such as NUL.
func ValidRepoKey(key string) bool {
	return ValidWorkstreamName(key) && CheckKeySegment(key) == nil
}

// CheckKeySegment refuses a repo key that is not exactly one path segment, so a
// path built from it stays in the hub folder it was meant for. It is the last line
// behind ValidRepoKey, for the code that builds those paths, and it is looser on
// purpose: the all-projects brief reads whatever folders the hub holds, and a
// folder with an unusual name is still inside the hub.
func CheckKeySegment(key string) error {
	if key == "." || !filepath.IsLocal(key) || filepath.Base(key) != key {
		return fmt.Errorf("repo key %q is not a single path segment, or is a name Windows reserves", key)
	}
	return nil
}

// IsControlRune reports whether r is a control or line-breaking character: any
// rune unicode.IsControl accepts (tab, the C0 and C1 ranges, DEL) plus the
// Unicode line and paragraph separators U+2028 and U+2029. Validate refuses an
// area holding one; the renderers turn one into a space, by the same definition.
func IsControlRune(r rune) bool {
	return unicode.IsControl(r) || r == '\u2028' || r == '\u2029'
}

// Validate enforces the structural invariants of an event. It rejects unknown
// kinds, tags applied to the wrong kind, and malformed ULIDs — the contract the
// only-sanctioned writer (§4.1) upholds before any line reaches the log. Only
// Append validates; reads never do, so a log may hold versions Validate refuses.
func (e Event) Validate() error {
	if e.SchemaVersion != SchemaV1 && e.SchemaVersion != SchemaV2 {
		return fmt.Errorf("event: unsupported schema_version %d (want %d or %d)", e.SchemaVersion, SchemaV1, SchemaV2)
	}
	if _, err := id.Parse(e.ID); err != nil {
		return fmt.Errorf("event: invalid id %q: %w", e.ID, err)
	}
	if e.Workstream == "" {
		return fmt.Errorf("event: workstream is required")
	}
	// A schema-2 name is one path-safe token. There is no length bound: derived
	// names are unbounded.
	if e.SchemaVersion == SchemaV2 {
		if !ValidWorkstreamName(e.Workstream) {
			return fmt.Errorf("event: invalid workstream %q (schema 2 allows letters, digits, '.', '_' and '-', and not '.' or '..')", e.Workstream)
		}
	}
	if len(e.Body) > MaxBodyBytes {
		return fmt.Errorf("event: body is %d bytes, exceeds the %d-byte cap", len(e.Body), MaxBodyBytes)
	}
	// The area is printed in brackets on the digest's decision lines, which every
	// later session is handed; a line break or control character would let it
	// forge whole lines there.
	for _, r := range e.Area {
		if IsControlRune(r) {
			return fmt.Errorf("event: area contains control or line-break characters")
		}
	}

	switch e.Type {
	case KindDecision, KindOpenItem, KindHandoff, KindNote:
	default:
		return fmt.Errorf("event: unknown type %q", e.Type)
	}

	// risk applies only to decisions and open-items (§5.2, §17).
	if e.Risk != "" {
		if e.Type != KindDecision && e.Type != KindOpenItem {
			return fmt.Errorf("event: risk not allowed on type %q", e.Type)
		}
		switch e.Risk {
		case RiskLow, RiskEscalate:
		default:
			return fmt.Errorf("event: invalid risk %q", e.Risk)
		}
	}

	// open/closed is the open-item lifecycle; promoted marks a decision as a
	// promote-marker. Any other kind/status pairing is rejected.
	if e.Status != "" {
		switch e.Status {
		case StatusOpen, StatusClosed:
			if e.Type != KindOpenItem {
				return fmt.Errorf("event: status %q not allowed on type %q", e.Status, e.Type)
			}
		case StatusPromoted:
			if e.Type != KindDecision {
				return fmt.Errorf("event: status %q not allowed on type %q", e.Status, e.Type)
			}
		default:
			return fmt.Errorf("event: invalid status %q", e.Status)
		}
	}

	for _, r := range e.Refs {
		if _, err := id.Parse(r); err != nil {
			return fmt.Errorf("event: invalid ref %q: %w", r, err)
		}
	}

	// A close-marker must point at the open-item it closes (§17).
	if e.Type == KindOpenItem && e.Status == StatusClosed && len(e.Refs) == 0 {
		return fmt.Errorf("event: closed open-item marker requires refs to the target")
	}

	// A promote-marker must point at the decisions it promotes and name the doc
	// their rationale moved into; promoted_to means nothing anywhere else.
	isPromoteMarker := e.Type == KindDecision && e.Status == StatusPromoted
	if isPromoteMarker {
		if len(e.Refs) == 0 {
			return fmt.Errorf("event: promote-marker requires refs to the promoted decisions")
		}
		if e.PromotedTo == "" {
			return fmt.Errorf("event: promote-marker requires promoted_to")
		}
		if len(e.PromotedTo) > MaxPromotedToBytes {
			return fmt.Errorf("event: promoted_to is %d bytes, exceeds the %d-byte cap", len(e.PromotedTo), MaxPromotedToBytes)
		}
		// promoted_to is rendered as a metadata line by `show` and promised
		// machine-legible; a control character would let the field spoof
		// adjacent output lines.
		for _, r := range e.PromotedTo {
			if r < 0x20 || r == 0x7f {
				return fmt.Errorf("event: promoted_to contains control characters")
			}
		}
	} else if e.PromotedTo != "" {
		return fmt.Errorf("event: promoted_to only allowed on a promote-marker (decision + status promoted)")
	}

	return nil
}

// Marshal renders an event as a single NDJSON line (no trailing newline; the
// store adds the line terminator on append).
func Marshal(e Event) ([]byte, error) {
	return json.Marshal(e)
}

// Unmarshal parses one NDJSON line into an Event. It does not validate; callers
// that need structural guarantees call Validate.
func Unmarshal(line []byte) (Event, error) {
	var e Event
	if err := json.Unmarshal(line, &e); err != nil {
		return Event{}, err
	}
	return e, nil
}
