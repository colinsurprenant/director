package hook

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/colinsurprenant/director/internal/fleet"
	"github.com/colinsurprenant/director/internal/identity"
)

// stop.go runs at Stop: first end-of-turn bookkeeping (mark the fleet row done —
// sessionend.go is the terminal reaper for whatever an allowed Stop never sees),
// then the emit-guard (§4.4 layer 2) — the load-bearing reinforcement against the
// system's #1 risk, model under-emit.
//
// The emit-guard is CONSERVATIVE by design (low false-positive bar). It reads the
// CURRENT turn (everything since the last human message) and blocks the stop ONLY
// when ALL of:
//   - stop_hook_active == false      (never block on a re-entrant Stop — loop guard)
//   - the last assistant turn LOOKS like it made a decision/open-item/handoff
//     (a simple, tunable keyword signal — see decisionLikeSignals). On Claude
//     Code the text judged is the Stop payload's last_assistant_message, because
//     the transcript lags the turn (see emitGuardVerdict)
//   - no `director emit`/`resolve` actually ran this turn — detected from the
//     tool_use blocks (the real tool call), not the prose, so a real emit is seen
//     even when unnarrated and a prose-only mention isn't mistaken for one
//   - the model didn't explicitly ask to wrap up (the escape hatch)
// Otherwise it allows the stop (writes nothing, exit 0). It NUDGES, never
// flushes — the block feeds a correction back to the model so the model writes
// the missing event; the hook never writes semantic state itself.
//
// v1 heuristic note: the decision-like keyword match is deliberately crude and
// will still over-fire at the margins (one bounded nudge, with the wrap-up escape).
// The durable signal is deriving "a decision happened" from git/PostToolUse
// activity rather than prose. This guard proves the block-with-correction loop.

// decisionLikeSignals are the lowercased phrases that mark a turn as having
// likely produced coordination-worthy state. Kept short and high-signal to hold
// the false-positive bar low; this is the one list to tune as real transcripts
// show what actually precedes an under-emit.
var decisionLikeSignals = []string{
	"i've decided",
	"i have decided",
	"decision:",
	"let's go with",
	"we'll use",
	"going with",
	"the plan is",
	"to do later",
	"handing off",
	"for the next session",
	"picking up where",
	"open question",
	"still need to",
	// "we should" was dropped: it matches ordinary discussion far too often (a
	// false-positive source). Re-add only with real-transcript evidence.
	//
	// "handoff", "next step", "next steps", "follow-up" and "follow up" were
	// dropped on measurement: a 2026-10-26 replay of 2,645 turns with the final
	// text visible had the old list blocking 6.9% of turns and this list about
	// 1.2%, because those phrases matched ordinary summaries. Re-add only with
	// real-transcript evidence.
}

// wrapUpSignals are the explicit escape hatch: if the last turn says the session
// is deliberately wrapping up, the guard stands down even when it would otherwise
// block, so a finished session is never trapped. The block's reason advertises
// this escape ("say wrap up to skip").
var wrapUpSignals = []string{
	"wrap up",
	"wrapping up",
	"wrap-up",
	"done for now",
	"that's all",
	"thats all",
	"nothing to emit",
	"no need to emit",
}

// emitInvocationSignals indicate the model actually ran the sanctioned write path,
// so the guard must NOT block. These are matched against the tool_use blocks of the
// current turn (the Bash command that ran), NOT the assistant prose — so a turn
// that emitted via a tool call is correctly detected even when the model didn't
// narrate it, and a turn that merely *mentions* `director emit` in prose without
// running it is not mistaken for a real emit.
var emitInvocationSignals = []string{
	"director emit",
	"director resolve",
}

// emitGuardReason is the correction fed back to the model when the guard blocks.
// It names the missing action, the handoff's refs contract, and the explicit
// wrap-up escape (§4.4). The refs sentence is load-bearing: this fires at stop
// time, exactly when an ad-hoc handoff is likeliest, and a bare `--type handoff`
// template says nothing of what --refs means: it names exactly the position(s)
// the handoff replaces, each read in full first, and only the first handoff of
// new work omits it. The protocol and the ceremony say the same.
//
// The lag sentence is load-bearing too: the transcript is written
// asynchronously, so a `director emit` this turn can be missing from it at Stop
// (about 0.2% of emit turns, measured). Without that sentence the block invites
// a second copy of the event into the append-only log.
const emitGuardReason = "Director emit-guard: this turn looks like it produced a decision, open loop, or handoff, but no `director emit` shows in the transcript. If you already ran `director emit` or `director resolve` this turn, the transcript can lag behind: do not emit the same event again, just say so and stop. Otherwise emit what is missing via `director emit --type <decision|open-item|handoff|note> ...` so the next session inherits it. A handoff's `--refs` names exactly the position(s) it replaces, each read in full first; only the first handoff of new work omits it, and new work may name its workstream with `--workstream <name>`. If you intentionally have nothing to record, say \"wrap up\" to skip this check."

// handleStop runs the emit-guard and, ONLY when the stop is actually allowed,
// marks the fleet row done (bookkeeping). Archival is bound to the allow paths
// because a blocked stop leaves the session RUNNING: archiving there would drop a
// still-live session from its siblings' count and make the next (real) Stop hit
// row-not-found. Bookkeeping failures degrade gracefully (log + continue); the
// guard is the only path that can emit a block, and only on a confident detection.
func handleStop(in Input, out io.Writer, hub string) error {
	// Loop guard FIRST: a re-entrant Stop (one our own block triggered) must
	// always allow, or we trap the session in a stop→block→stop cycle (§4.4).
	// This allow is a genuine turn end, so do the per-turn archive here too.
	if in.StopHookActive {
		markFleetDone(in, EventStop, hub)
		logSuccess(hub, EventStop, in.SessionID, "stop_hook_active=true — allow (loop guard)")
		return nil
	}

	// The guard parses a CLAUDE CODE transcript. Copilot's Stop payload does carry
	// a transcript_path, but it names Copilot's own
	// ~/.copilot/session-state/<uuid>/events.jsonl, a different format entirely
	// (verified live on copilot 1.0.80). Skip the guard there rather than let it
	// read a file it cannot understand: the verdict is a foregone allow, so the
	// read buys nothing, and it is not free — that file grows all session and this
	// runs at EVERY turn end. Enforcing the skip also retires the standing risk
	// that lastAssistantTurn's deliberately loose projection (type +
	// message.content) one day matches a Copilot record shape and blocks a turn
	// on a transcript it was never validated against. Inertness by enforcement,
	// not by assumption.
	//
	// Antigravity is skipped for the same reason: its transcript is a format of its
	// own too.
	//
	// Everything else in this handler still runs on both, per-turn fleet archiving
	// included.
	flavor := agentFlavor(in)
	if flavor == "copilot" || flavor == flavorAntigravity {
		markFleetDone(in, EventStop, hub)
		logSuccess(hub, EventStop, in.SessionID, flavor+" flavor — emit-guard skipped (it needs a Claude Code transcript)")
		return nil
	}

	// last_assistant_message is trusted as the judged text on the Claude Code
	// flavor only: that is where it was verified (CC 2.1.310). Codex sends one too,
	// but its guard stays on the transcript path as before (its rollouts hold no
	// assistant records, so it is inert), and the OpenCode adapter has no
	// transcript at all.
	payloadText := ""
	if flavor == "claude" {
		payloadText = string(in.LastAssistantMessage)
	}
	block, reason, source := emitGuardVerdict(in.TranscriptPath, payloadText)
	if block {
		// Where identity is refused, or there is none, the emit the guard asks for
		// cannot work, so asking only makes the agent look for a way round.
		if _, err := identity.Resolve(in.CWD); err != nil {
			block, source = false, source+", no identity here"
		}
	}
	if !block {
		// The stop is allowed → the turn is over → archive the row. SessionEnd
		// reaps whatever survives this (a session that exits without an allowed
		// Stop), so archiving here is per-turn bookkeeping, not the last word.
		markFleetDone(in, EventStop, hub)
		logSuccess(hub, EventStop, in.SessionID, "emit-guard allow (text: "+source+")")
		return nil
	}

	// Blocking: the session keeps running, so we must NOT archive its fleet row —
	// the live row stays so siblings keep counting the session and the eventual
	// allow path does the bookkeeping.
	if err := writeStopBlock(out, reason); err != nil {
		return fmt.Errorf("write stop block: %w", err)
	}
	logSuccess(hub, EventStop, in.SessionID, "emit-guard block (text: "+source+") — nudging missing emit (row kept live)")
	return nil
}

// markFleetDone is the best-effort row bookkeeping both archivers share — Stop at
// each allowed turn end, SessionEnd when the session actually exits: resolve the
// workstream and archive its fleet row. event is the caller's hook event, so every
// health line is attributed to the hook that ran. Every failure degrades to a log
// line — neither hook may error out and risk interfering with the session ending,
// and a row that wasn't found (already done, or never registered) is normal, not a
// fault.
func markFleetDone(in Input, event, hub string) {
	ws, err := identity.Resolve(in.CWD)
	if err != nil {
		logFailure(hub, event, in.SessionID, fmt.Sprintf("resolve workstream from %q: %v", in.CWD, err))
		return
	}
	if err := fleet.Done(hub, ws.ID, sessionUUID(in), time.Now()); err != nil {
		// An already-gone row (archived by a previous Stop with no tool call
		// since, or never registered) is the steady state for repeated stops and
		// for the SessionEnd that follows an allowed Stop — log it as quiet success
		// so ok=false lines in health/ stay meaningful.
		if errors.Is(err, fleet.ErrRowNotFound) {
			logSuccess(hub, event, in.SessionID, "fleet done: no live row (already archived or never registered)")
			return
		}
		logFailure(hub, event, in.SessionID, fmt.Sprintf("fleet done: %v", err))
	}
}

// Where the judged text came from, for the hook.log line only (forensics: which
// path produced a verdict).
const (
	textSourcePayload    = "payload"    // the Stop payload's last_assistant_message
	textSourceTranscript = "transcript" // the transcript's last assistant text in the turn
	textSourceNone       = "none"       // the guard never reached a verdict on any text
)

// emitGuardVerdict applies the conservative heuristic and returns whether to
// block, the correction reason, and where the judged text came from. It is
// fail-OPEN: any trouble reading or parsing the transcript yields a plain
// allow, a transcript with no parseable record at all included (a payload trigger
// cannot arm the guard when no emit could be detected). A guard that can't read
// confidently must not block (§13 t5 spirit: never trap a session on our own
// uncertainty).
//
// Claude Code writes the transcript asynchronously, so at Stop the turn's final
// assistant record is usually not on disk yet and the transcript's last text is
// the PREVIOUS message. When payloadText (the Stop payload's
// last_assistant_message) is non-empty it is the text checked for decision-like
// and wrap-up signals instead; empty falls back to the transcript's text. Emit
// detection always reads the transcript: a `director emit` tool_use lands in it
// before the turn's final text does, and the payload carries no tool calls. The
// caller passes payloadText only for the flavor where the field was verified.
//
// The Copilot flavor never reaches here at all: handleStop skips the guard
// before this point rather than relying on the parser to conclude nothing from
// Copilot's events.jsonl (see the comment on that gate).
func emitGuardVerdict(transcriptPath, payloadText string) (block bool, reason, source string) {
	if strings.TrimSpace(transcriptPath) == "" {
		return false, "", textSourceNone
	}
	turn, emitInvoked, sawRecord, err := lastAssistantTurn(transcriptPath)
	if err != nil || !sawRecord {
		// Unreadable, or readable but holding no parseable record: either way emit
		// detection is impossible, so a payload trigger must not arm the guard.
		return false, "", textSourceNone
	}
	source = textSourceTranscript
	if strings.TrimSpace(payloadText) != "" {
		turn, source = payloadText, textSourcePayload
	}
	if turn == "" {
		return false, "", source
	}
	lower := strings.ToLower(turn)

	// Escape hatch: an explicit wrap-up stands the guard down unconditionally.
	if containsAny(lower, wrapUpSignals) {
		return false, "", source
	}
	// An actual `director emit`/`resolve` ran in this turn (detected from the
	// tool_use blocks, not prose) → the model already wrote → allow.
	if emitInvoked {
		return false, "", source
	}
	// Looks like coordination-worthy state was produced but not written → block.
	if containsAny(lower, decisionLikeSignals) {
		return true, emitGuardReason, source
	}
	return false, "", source
}

// lastAssistantTurn streams the transcript JSONL and returns, for the CURRENT turn
// (everything since the last genuine human message), the concatenated assistant
// TEXT and whether an emit/resolve was actually invoked via a tool_use block.
//
// Scoping to the current turn matters in both directions: an emit from an EARLIER
// turn must not suppress a nudge now (so emitInvoked resets on each human message),
// and the decision/wrap-up signals are read from the latest assistant text. The
// scan stays O(1) in memory — it carries only the current turn's accumulated state.
//
// The CC transcript is one JSON object per line: an assistant record has
// type=="assistant"; a human message is a type=="user" record whose content is not
// a tool_result. We tolerate unknown shapes (a line that doesn't parse is skipped)
// — fail-open. sawRecord is false when no line parsed into a typed record at all
// (an empty or all-garbage file): the caller cannot then tell whether an emit ran,
// which is no basis for a verdict.
func lastAssistantTurn(path string) (text string, emitInvoked, sawRecord bool, err error) {
	f, err := os.Open(path)
	if err != nil {
		return "", false, false, fmt.Errorf("open transcript: %w", err)
	}
	defer f.Close()

	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), maxTranscriptLineBytes)

	for sc.Scan() {
		raw := sc.Bytes()
		if len(raw) == 0 {
			continue
		}
		var rec transcriptRecord
		if err := json.Unmarshal(raw, &rec); err != nil {
			continue // tolerate a non-JSON / partial line
		}
		if rec.Type != "" {
			sawRecord = true
		}
		switch rec.Type {
		case "user":
			if rec.Message.isHumanMessage() {
				// A new human turn begins: reset the per-turn accumulators so an
				// emit (or text) from a prior turn can't leak into this verdict.
				text, emitInvoked = "", false
			}
		case "assistant":
			t, emit := rec.Message.assistantSignals()
			if strings.TrimSpace(t) != "" {
				text = t // last non-empty assistant text in the turn wins
			}
			if emit {
				emitInvoked = true
			}
		}
	}
	if err := sc.Err(); err != nil {
		return "", false, false, fmt.Errorf("scan transcript: %w", err)
	}
	return text, emitInvoked, sawRecord, nil
}

// maxTranscriptLineBytes bounds one transcript line for the scanner. A single
// assistant turn can be large (long answers, embedded tool payloads), so the
// default 64 KiB is too tight; 4 MiB is generous headroom without unbounded read.
const maxTranscriptLineBytes = 4 << 20

// transcriptRecord is the minimal projection of one CC transcript line the guard
// needs. Unknown fields are ignored; the content blocks are decoded as raw JSON
// and pulled apart in text() so a shape change in a block type can't break the
// whole parse.
type transcriptRecord struct {
	Type    string            `json:"type"`
	Message transcriptMessage `json:"message"`
}

type transcriptMessage struct {
	// Content is either a plain string (older shape) or an array of typed blocks.
	// Decoded as RawMessage and resolved by the methods below to handle both without
	// two incompatible struct definitions.
	Content json.RawMessage `json:"content"`
}

// contentBlock is the minimal projection of one content block. Input is kept raw
// so an emit invocation can be detected from a tool_use block's payload (e.g. a
// Bash command) without modeling every tool's input shape.
type contentBlock struct {
	Type  string          `json:"type"`
	Text  string          `json:"text"`
	Input json.RawMessage `json:"input"`
}

// assistantSignals extracts, from an assistant message, the concatenated text (for
// the decision/wrap-up keyword signals) and whether any tool_use block actually
// invoked `director emit`/`resolve`. Detecting the emit from the tool_use payload
// (not prose) is what makes the guard precise: a real emit is seen even when
// unnarrated, and a prose-only mention is not mistaken for one. Anything it can't
// interpret yields ("", false) — skipped upstream (fail-open).
func (m transcriptMessage) assistantSignals() (text string, emitInvoked bool) {
	if len(m.Content) == 0 {
		return "", false
	}
	// String form: "content": "..." — no tool blocks, so emit can't be detected.
	var asString string
	if err := json.Unmarshal(m.Content, &asString); err == nil {
		return asString, false
	}
	var blocks []contentBlock
	if err := json.Unmarshal(m.Content, &blocks); err != nil {
		return "", false
	}
	var b strings.Builder
	for _, blk := range blocks {
		switch blk.Type {
		case "text":
			if blk.Text != "" {
				if b.Len() > 0 {
					b.WriteByte('\n')
				}
				b.WriteString(blk.Text)
			}
		case "tool_use":
			if containsAny(strings.ToLower(string(blk.Input)), emitInvocationSignals) {
				emitInvoked = true
			}
		}
	}
	return b.String(), emitInvoked
}

// isHumanMessage reports whether a user record is a genuine human turn (the turn
// boundary the guard resets on) rather than a tool_result the model is consuming.
// String content is always human; block content is human only if it carries no
// tool_result block.
func (m transcriptMessage) isHumanMessage() bool {
	if len(m.Content) == 0 {
		return false
	}
	var asString string
	if err := json.Unmarshal(m.Content, &asString); err == nil {
		return true
	}
	var blocks []contentBlock
	if err := json.Unmarshal(m.Content, &blocks); err != nil {
		return false
	}
	for _, blk := range blocks {
		if blk.Type == "tool_result" {
			return false
		}
	}
	return true
}

// containsAny reports whether haystack (already lowercased) contains any of the
// needles.
func containsAny(haystack string, needles []string) bool {
	for _, n := range needles {
		if strings.Contains(haystack, n) {
			return true
		}
	}
	return false
}
