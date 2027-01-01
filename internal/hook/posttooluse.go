package hook

import (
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

// posttooluse.go is §4.4 layer 2: a best-effort "flush now while healthy" nudge.
// The intent is to remind the model to emit accumulated decisions/open-items/
// handoffs BEFORE the context fills enough to force a lossy compaction.
//
// The hook PAYLOAD carries no context-fill signal, and this nudge predates the
// discovery that one is derivable from the transcript's usage fields — that
// signal now powers the handoff-threshold nudge (handoffnudge.go), which runs
// first and preempts this one. This blind cadence nudge remains as the simpler
// opt-in, gated two ways and OFF by default:
//
//  1. Opt-in: it is a no-op unless DIRECTOR_FLUSH_NUDGE_EVERY is set to a
//     positive integer N.
//  2. Debounced: even when enabled it fires at most once per N tool calls per
//     session (a tool-call counter persisted under health/), so it can't nag on
//     every single tool use and accelerate the compaction it's trying to prevent.
//
// When it does fire it injects a short reminder via PostToolUse additionalContext
// — it nudges, it never writes semantic state itself.

// flushNudgeText is the short reminder injected when the nudge fires. It points
// at the sanctioned write path, never flushing on the model's behalf.
const flushNudgeText = "Director: context is accumulating. If you've made a decision, opened a loop, or reached a boundary, emit it now with `director emit` while context is healthy — don't wait for a compaction."

// handlePostToolUse refreshes the workstream's heartbeat, then runs the gated,
// debounced flush nudge. It is best-effort throughout: any bookkeeping failure
// logs and degrades, never an error to CC.
func handlePostToolUse(in Input, out io.Writer, hub string) error {
	// Identity is resolved ONCE for the whole hot path — it can start git
	// (at first sight, and where .git is not the user's), and both the heartbeat and the handoff nudge need the same workstream.
	// A session with no session_id (throwaway) skips both: it must not
	// materialize a liveness row (H3). A muted subagent never gets here: Dispatch
	// returns before this handler, so its calls reach neither the nudges nor the
	// flush counter nor the nudge marker; the one thing a subagent's call does
	// is the heartbeat below, which Dispatch runs for it on its own
	// (subagentRefreshesRow) and whose failure it never logs.
	ws, resolved, err := refreshFleetRow(in, hub)
	if err != nil {
		logFailure(hub, EventPostToolUse, in.SessionID, err.Error())
	}
	flavor := agentFlavor(in)
	if flavor == flavorAntigravity {
		// Neither nudge can reach the model: a PostToolUse hook may replace a tool's
		// result there and cannot add context, and agy discards an answer it does not
		// know. So the heartbeat is all this event does, whatever the nudge variables
		// say, and stdout stays empty.
		logSuccess(hub, EventPostToolUse, in.SessionID, "antigravity flavor — nudges skipped (its PostToolUse takes no added context)")
		return nil
	}
	if err != nil && !resolved {
		// Identity is refused here, or there is none: the emit a nudge asks for
		// cannot work. The failure is logged above.
		return nil
	}
	if resolved {
		// Handoff-threshold nudge (handoffnudge.go): it has the real context-fill
		// signal, so when it fires this call carries ITS nudge alone — never
		// stacked with the blind flush nudge below on the same tool call.
		// The nudge text names /director:handoff — rewrite it for the starting
		// agent's command namespace, same rule as the session-start protocol.
		// (Inert off Claude Code today — the nudge needs a CC transcript — but
		// the rewrite must not be the thing that breaks when that changes.)
		//
		// Copilot is skipped EXPLICITLY, the same enforcement handleStop applies
		// to the emit-guard: its PostToolUse payload carries no transcript_path
		// at all, and the path on its Stop payload names an events.jsonl in
		// Copilot's own format (verified live on copilot 1.0.80). A tail-read
		// there could only mis-measure a foreign file, once per tool call.
		if flavor != "copilot" {
			if text, usage := runHandoffNudge(in, hub, ws); text != "" {
				if err := writePostToolUseContext(out, commandNamesFor(text, flavor), flavor); err != nil {
					return fmt.Errorf("write handoff nudge: %w", err)
				}
				logSuccess(hub, EventPostToolUse, in.SessionID, fmt.Sprintf("handoff nudge fired at ~%d context tokens", usage))
				return nil
			}
		}
	}

	every, on := nudgeInterval()
	if !on {
		// Disabled (the v1 default): nothing to do. Record success quietly so the
		// health log still shows the hook ran and chose not to nudge.
		logSuccess(hub, EventPostToolUse, in.SessionID, "flush nudge disabled (set DIRECTOR_FLUSH_NUDGE_EVERY=N to enable)")
		return nil
	}

	count, err := bumpToolCounter(hub, in.SessionID)
	if err != nil {
		// Can't debounce reliably without the counter; rather than risk nagging
		// every call, skip the nudge and log. Visibility over noise.
		logFailure(hub, EventPostToolUse, in.SessionID, fmt.Sprintf("tool counter: %v", err))
		return nil
	}

	if count%every != 0 {
		return nil // between nudge points — stay silent
	}
	if !resolved {
		// A payload without a session id has not been resolved yet, and the nudge
		// makes no more sense there where identity is refused.
		if _, err := identity.Resolve(in.CWD); err != nil {
			return nil
		}
	}

	if err := writePostToolUseContext(out, flushNudgeText, flavor); err != nil {
		return fmt.Errorf("write flush nudge: %w", err)
	}
	logSuccess(hub, EventPostToolUse, in.SessionID, fmt.Sprintf("flush nudge fired at tool #%d", count))
	return nil
}

// refreshFleetRow resolves the session's workstream and creates or refreshes
// its fleet row (the heartbeat): liveness is derived from heartbeat age (§5.5),
// and PostToolUse, firing on every tool call, is what keeps a long-running
// session counted as live past fleet.IdleAfter. fleet.Heartbeat is
// create-or-update, so it also recreates the row a Stop archived. It is the
// whole of what a muted subagent's call does (Dispatch, subagentRefreshesRow).
//
// A session with no session_id (throwaway) refreshes nothing and reports no
// error: it must not materialize a liveness row (H3). resolved is true once the
// workstream resolved, whatever the heartbeat then did: the handoff nudge needs
// the workstream, not the row. err is the failure to report, from either step,
// already worded for the health log; the caller decides whether to log it.
func refreshFleetRow(in Input, hub string) (ws identity.Workstream, resolved bool, err error) {
	if isThrowawaySession(in) {
		return identity.Workstream{}, false, nil
	}
	ws, err = identity.Resolve(in.CWD)
	if err != nil {
		return identity.Workstream{}, false, fmt.Errorf("resolve workstream from %q: %w", in.CWD, err)
	}
	if err := fleet.Heartbeat(hub, ws.ID, sessionUUID(in), time.Now()); err != nil {
		return ws, true, fmt.Errorf("heartbeat: %w", err)
	}
	return ws, true, nil
}

// nudgeInterval reads the opt-in cadence from DIRECTOR_FLUSH_NUDGE_EVERY. A
// missing/zero/invalid value disables the nudge (on=false) — the conservative
// v1 default.
func nudgeInterval() (every int, on bool) {
	v := strings.TrimSpace(os.Getenv("DIRECTOR_FLUSH_NUDGE_EVERY"))
	if v == "" {
		return 0, false
	}
	n, err := strconv.Atoi(v)
	if err != nil || n <= 0 {
		return 0, false
	}
	return n, true
}

// bumpToolCounter increments and returns this session's PostToolUse counter,
// persisted at <hub>/health/posttooluse.<session>.count so the debounce survives
// across the short-lived hook processes (each tool call is its own `director
// _hook` invocation). The count is the FILE SIZE: each bump appends exactly one
// byte with O_APPEND (the same single-write property as the event store and
// health log), so concurrent hook processes never lose increments, and the
// post-write offset (my byte's unique end position) is this call's count.
// Stat-ing the size instead would let two racers both observe the same cadence
// point and double-fire.
func bumpToolCounter(hub, session string) (int, error) {
	if session == "" {
		session = "manual"
	}
	dir := filepath.Join(hub, "health")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return 0, fmt.Errorf("create health dir: %w", err)
	}
	path := filepath.Join(dir, "posttooluse."+sanitizeSession(session)+".count")

	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return 0, fmt.Errorf("open counter: %w", err)
	}
	defer f.Close()
	if _, err := f.Write([]byte{'.'}); err != nil {
		return 0, fmt.Errorf("append counter: %w", err)
	}
	pos, err := f.Seek(0, io.SeekCurrent)
	if err != nil {
		return 0, fmt.Errorf("read counter offset: %w", err)
	}
	return int(pos), nil
}

// sanitizeSession keeps a session id safe to embed in a filename: only
// [A-Za-z0-9._-] survive, everything else collapses to '_'. Prevents a path
// separator or odd uuid from escaping the health dir.
func sanitizeSession(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '.', r == '_', r == '-':
			b.WriteRune(r)
		default:
			b.WriteByte('_')
		}
	}
	out := b.String()
	if out == "" {
		return "manual"
	}
	return out
}
