package hook

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/colinsurprenant/director/internal/fleet"
	"github.com/colinsurprenant/director/internal/identity"
)

// preinvocation.go delivers the Ground Truth on Antigravity
// (docs/specs/2026-12-25-antigravity-adapter-design.md, section 3). agy fires
// SessionStart once per conversation, never on a resume, and tells no hook that it
// compacted, so one event that runs before EVERY model call does the whole job:
// deliver at the start of a conversation, and again whenever the block is gone from
// the context or stale.
//
// Nothing about a delivery is stored. agy records what a hook injected in the
// conversation's transcript, so the transcript is what says whether the block is
// there: a delivery that was lost left no record and repairs itself, and a fork
// starts a transcript of its own, with no block in it. The price is a transcript
// format agy does not document; the spec's section 5 says what each change to it
// would cost.

// deliveryCalls is how many model calls may carry a due block: the first ones of a
// turn, and the first ones a hook sees after a compaction inside a turn. The second
// is the retry of the first. It is the bound that keeps a fault from flooding a
// session: if agy stopped recording injected text every call would look due, and
// this many blocks per turn and per compaction is then the most it can cost.
const deliveryCalls = 2

// The Source of a delivery, in SessionStart's words. sourceCompact is the third.
const (
	sourceStartup = "startup"
	sourceResume  = "resume"
)

// firstCall reports whether this is a turn's first model call. A payload without
// the number is no first call: see handlePreInvocation.
func (in Input) firstCall() bool {
	return in.Invocation != nil && *in.Invocation == 0
}

// handlePreInvocation sends the Ground Truth when it is due and this call may carry
// it, and stays silent otherwise, in the health log too: a line per model call
// would drown the others. A turn's first call also registers the session's row,
// due or not, because agy has no event for a resume.
//
// Without an invocationNum the call counts as past the window, so only a compaction
// inside the turn is still answered. Working the number out from the transcript was
// tried and dropped: every version of it could send without bound. The health line
// each such call writes is what shows the fault.
func handlePreInvocation(in Input, out io.Writer, hub string) error {
	opening := in.Invocation != nil && *in.Invocation < deliveryCalls

	var ws identity.Workstream
	if opening {
		var err error
		if ws, err = identity.Resolve(in.CWD); err != nil {
			// Nothing to ground against, as in handleSessionStart. Said once a turn.
			if in.firstCall() {
				logFailure(hub, EventPreInvocation, in.SessionID, fmt.Sprintf("resolve workstream from %q: %v", in.CWD, err))
			}
			if errors.Is(err, identity.ErrUnsettled) {
				return tellUnsettled(in, out, hub)
			}
			return nil
		}
		if in.firstCall() && !isThrowawaySession(in) {
			if err := refreshFleet(hub, ws, sessionUUID(in), in.CWD); err != nil {
				logFailure(hub, EventPreInvocation, in.SessionID, fmt.Sprintf("fleet refresh: %v", err))
			}
		}
	}

	last, readErr := lastDelivery(in.TranscriptPath, groundTruthMarker(hub, ws), opening)
	if in.Invocation == nil {
		detail := "no invocationNum in the payload: this call counts as past the turn's first two, so only a compaction inside the turn is answered"
		if readErr != nil {
			detail += fmt.Sprintf("; read transcript: %v", readErr)
		}
		logFailure(hub, EventPreInvocation, in.SessionID, detail)
	}
	in.Source = last.due(opening)
	if in.Source == "" {
		return nil
	}

	if !opening {
		// Resolved only now: this branch is one call in a compaction, not every call of a
		// long turn.
		var err error
		if ws, err = identity.Resolve(in.CWD); err != nil {
			if errors.Is(err, identity.ErrUnsettled) {
				return writeUnsettled(out, hub)
			}
			return nil
		}
	} else if readErr != nil {
		logFailure(hub, EventPreInvocation, in.SessionID, fmt.Sprintf("read transcript: %v; it counts as holding no block", readErr))
	}
	note := "invocation missing"
	if in.Invocation != nil {
		note = fmt.Sprintf("invocation=%d", *in.Invocation)
	}
	return injectGroundTruth(in, out, hub, EventPreInvocation, ws, note)
}

// tellUnsettled delivers unsettledText as the block is delivered, once and again after a
// compaction, under the marker of a checkout without names.
func tellUnsettled(in Input, out io.Writer, hub string) error {
	if last, _ := lastDelivery(in.TranscriptPath, groundTruthMarker(hub, identity.Workstream{}), true); last.due(true) == "" {
		return nil
	}
	return writeUnsettled(out, hub)
}

func writeUnsettled(out io.Writer, hub string) error {
	return writeSessionStartContext(out, groundTruthMarker(hub, identity.Workstream{})+"\n"+unsettledText, flavorAntigravity)
}

// markerLead starts every marker, whatever the names after it.
const markerLead = `[Director ground truth: "`

// groundTruthMarker is the first line of the block on Antigravity: how a later
// hook finds the block in the transcript, and tells one that says what this session
// has to know from one made from another log or for another workstream. The hub is
// part of it because DIRECTOR_HUB can differ from one resume to the next, and a
// relative one from checkout to checkout. strconv.Quote keeps it on one line and
// never writes two different names alike, which render.NoControl, made for text
// people read, can.
func groundTruthMarker(hub string, ws identity.Workstream) string {
	return "[Director ground truth: " + strconv.Quote(ws.ID) + " @ " + strconv.Quote(ws.RepoKey) + " in " + strconv.Quote(filepath.Clean(hub)) + "]"
}

// delivery is what the end of a transcript says about the block: the newest record
// that is a block or a compaction, and what follows it.
type delivery struct {
	block      bool // that record is a block
	compaction bool // that record is a CHECKPOINT; neither set: no such record
	current    bool // the block carries the marker looked for
	paused     bool // from the record on, two neighbouring records are over fleet.IdleAfter apart
	responses  int  // model responses after it, a line that does not parse counted as one
}

// due says why a block must be sent now, as the Source to build it with, or "" when
// none must. opening is whether this is one of the turn's first deliveryCalls calls.
//
// After a compaction inside the turn the window is counted in model responses. agy
// compacts between the hook and the model call, so the first response follows the
// CHECKPOINT before any hook has run, and the first call that can deliver sees one.
// A compaction before the turn is not in d then: lastDelivery stopped at the turn's
// USER_INPUT.
func (d delivery) due(opening bool) string {
	switch {
	case d.compaction && (opening || d.responses >= 1 && d.responses <= deliveryCalls):
		return sourceCompact
	case d.compaction || !opening:
		return ""
	case !d.block:
		return sourceStartup
	case !d.current || d.paused:
		return sourceResume
	}
	return ""
}

// antigravityRecord is one line of agy's transcript, as far as Director reads it.
// Every field is lenient, so only a line that is no JSON object fails to parse.
type antigravityRecord struct {
	Step      lenientCount    `json:"step_index"`
	Type      lenientString   `json:"type"`
	Source    lenientString   `json:"source"`
	CreatedAt lenientString   `json:"created_at"`
	Content   json.RawMessage `json:"content"` // decoded only where it can be a block
}

// marker returns the content of a record from its first marker on, when the record
// is a Director block. The type and the source are what separate it from the same
// words in a prompt or a tool result, and the marker is not at the start because agy
// puts a sentence of its own first. The block's own body may quote another marker,
// so only the first one speaks for it.
func (r antigravityRecord) marker() (string, bool) {
	if r.Type != "SYSTEM_MESSAGE" || r.Source != "SYSTEM_SDK" {
		return "", false
	}
	var content lenientString
	if err := json.Unmarshal(r.Content, &content); err != nil {
		return "", false
	}
	i := strings.Index(string(content), markerLead)
	if i < 0 {
		return "", false
	}
	return string(content[i:]), true
}

// lastDelivery reads the transcript at path backwards to the newest record that is
// a block or a CHECKPOINT. marker is the one Director would write now. Past the
// turn's opening calls only a compaction inside the turn matters, and only while few
// responses follow it, so the read then ends at the turn's own USER_INPUT at the
// latest, and at once after more responses than that. On an error the result is the
// zero delivery, which reads as "neither is there".
//
// What a rewind undid is not in the context any more, but agy leaves it in the
// file and goes on from the step it went back to. Steps only ever count up
// otherwise, so a record whose step is not below that of every later record was
// undone, and is passed over as if it were not there.
func lastDelivery(path, marker string, opening bool) (delivery, error) {
	var d delivery
	var newer time.Time // created_at of the nearest later record that has a valid one
	var step *int       // the lowest step among the later records
	err := readLinesBackward(path, func(line []byte) bool {
		var rec antigravityRecord
		if json.Unmarshal(line, &rec) != nil {
			// It may have been a response, and counting it as none could leave the window
			// after a compaction open for good.
			d.responses++
			return opening || d.responses <= deliveryCalls
		}
		if n := rec.Step.n; n != nil {
			if step != nil && *n >= *step {
				return true
			}
			step = n
		}
		if at, err := time.Parse(time.RFC3339, string(rec.CreatedAt)); err == nil {
			if !newer.IsZero() && newer.Sub(at) > fleet.IdleAfter {
				d.paused = true
			}
			newer = at
		}
		switch rec.Type {
		case "CHECKPOINT":
			d.compaction = true
			return false
		case "PLANNER_RESPONSE":
			d.responses++
			return opening || d.responses <= deliveryCalls
		case "USER_INPUT":
			return opening
		default:
			if m, ok := rec.marker(); ok {
				d.block, d.current = true, strings.HasPrefix(m, marker)
				return false
			}
		}
		return true
	})
	if err != nil {
		return delivery{}, err
	}
	return d, nil
}

const (
	// maxTranscriptBack bounds how far back a transcript is read. A block further
	// back than this counts as not there.
	maxTranscriptBack = 64 << 20
	// transcriptPiece is how much is read at a time: enough that the usual answer,
	// near the end, takes one read.
	transcriptPiece = 256 << 10
)

// readLinesBackward calls visit with each non-blank line of the file at path, last
// line first, until visit returns false or maxTranscriptBack bytes were read. The
// line that bound cuts is not visited. A line has no length limit of its own. A path
// that is no regular file is refused before it is opened, because a pipe would hold
// the hook until its timeout.
func readLinesBackward(path string, visit func(line []byte) bool) error {
	if path == "" {
		return errors.New("the payload names none")
	}
	if fi, err := os.Stat(path); err != nil {
		return err
	} else if !fi.Mode().IsRegular() {
		return fmt.Errorf("%s is not a regular file (%s)", path, fi.Mode())
	}
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return err
	}

	// The pieces of the line being put together, last piece first. They are joined
	// once, when its start is found, so a very long line costs no repeated copying.
	var pieces [][]byte
	flush := func(head []byte) bool {
		line := head
		if len(pieces) > 0 {
			line = append([]byte(nil), head...)
			for i := len(pieces) - 1; i >= 0; i-- {
				line = append(line, pieces[i]...)
			}
			pieces = nil
		}
		line = bytes.TrimSpace(line)
		return len(line) == 0 || visit(line)
	}

	floor := max(0, fi.Size()-maxTranscriptBack)
	for end := fi.Size(); end > floor; {
		start := max(floor, end-transcriptPiece)
		buf := make([]byte, end-start)
		if n, err := f.ReadAt(buf, start); n < len(buf) {
			return fmt.Errorf("read %s: %w", path, err)
		}
		end = start
		for {
			i := bytes.LastIndexByte(buf, '\n')
			if i < 0 {
				break
			}
			if !flush(buf[i+1:]) {
				return nil
			}
			buf = buf[:i]
		}
		pieces = append(pieces, buf)
	}
	if floor == 0 {
		flush(nil)
	}
	return nil
}
