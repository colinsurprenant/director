// Package hook is the thin adapter between the Claude Code hook contract and
// Director's coordination core (§5.4, §15.7). ALL knowledge of the hook wire
// shape — the stdin JSON fields, the stdout control protocol, the exit-code
// semantics — is isolated here so a contract change is a one-file edit (§15.7).
// That includes the other harnesses' dialects: Codex and the OpenCode plugin
// speak the CC shapes verbatim, and Copilot differs in exactly one place (a flat
// additionalContext instead of CC's hookSpecificOutput wrapper — see
// copilotContextOutput), which is why the context writers take a flavor.
// Antigravity differs in both directions: its payload has names of its own
// (antigravityInput) and so has its answer (antigravityContextOutput). The
// handlers (sessionstart/preinvocation/posttooluse/stop/sessionend) work against
// the typed Input/control helpers in this file and never touch raw JSON or
// os.Stdin.
//
// The cardinal rule (§13 t5, §5.4): a hook must NEVER block a session on
// internal failure. Dispatch wraps every handler so a panic or an error is
// recovered, logged loudly to health/, and turned into exit 0 with no blocking
// output. The single deliberate non-allow is the Stop emit-guard's
// decision:block, and only on a confident detection.
package hook

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/colinsurprenant/director/internal/fleet"
)

// Hook event names. These are the suffixes the hidden `director _hook <event>`
// verb takes and the names the shims pass. They mirror CC's hook_event_name
// values, lowercased for the CLI surface.
const (
	EventSessionStart = "sessionstart"
	EventPostToolUse  = "posttooluse"
	EventStop         = "stop"
	EventSessionEnd   = "sessionend"

	// EventPreInvocation is Antigravity's alone: it runs before every model call
	// (see preinvocation.go).
	EventPreInvocation = "preinvocation"
)

// maxHookStdinBytes bounds the hook payload read. Real SessionStart/Stop payloads
// are a few KB; only a PostToolUse payload carrying large tool_input/tool_response
// can approach this — and that path needs only tool_name (a best-effort nudge), so
// degrading an over-cap payload to a logged no-op is acceptable. Bounding the read
// keeps a pathological payload from spiking the short-lived hook process's memory,
// matching the codebase's other input caps (event.MaxBodyBytes, store.maxLineBytes,
// adopt.maxFileBytes).
const maxHookStdinBytes = 8 << 20 // 8 MiB

// sessionUUID resolves the fleet-row session id for a hook invocation. The
// harness supplies it in the stdin payload (in.SessionID); if that's absent we
// fall back to the CLAUDE_CODE_SESSION_ID env var, and only then to
// fleet.ManualUUID. This is the single uuid-resolution rule shared by every
// handler; the CLI resolves no session id of its own (its register, heartbeat
// and done verbs are gone).
func sessionUUID(in Input) string {
	if in.SessionID != "" {
		return in.SessionID
	}
	if v := os.Getenv("CLAUDE_CODE_SESSION_ID"); v != "" {
		return v
	}
	return fleet.ManualUUID
}

// Input is the typed projection of CC's hook stdin JSON. Only the fields
// Director's handlers use are modeled; unknown fields are ignored by the JSON
// decoder, so a CC addition can't break parsing. This struct is the ONLY place
// that names CC's wire fields — change it here if the contract moves (§15.7).
type Input struct {
	// Common to every hook event.
	SessionID      string `json:"session_id"`
	TranscriptPath string `json:"transcript_path"`
	CWD            string `json:"cwd"`
	HookEventName  string `json:"hook_event_name"`

	// SessionStart: startup | resume | clear | compact.
	Source string `json:"source"`

	// Stop / SubagentStop: true while a prior Stop hook is still active. We must
	// never block when true, or we create an infinite stop→block→stop loop.
	StopHookActive bool `json:"stop_hook_active"`

	// Stop: the final assistant message of the turn ("" when absent, null, or not
	// a string). The transcript lags the turn, so the emit-guard judges this text
	// instead when it is present (see emitGuardVerdict).
	LastAssistantMessage lenientString `json:"last_assistant_message"`

	// PostToolUse: the name of the tool that just ran. v1 captures only tool_name —
	// it's all the nudge gate needs. CC also sends tool_input/tool_response, but we
	// leave them unmodeled (json.Unmarshal ignores unmapped fields) rather than carry
	// unused fields.
	ToolName string `json:"tool_name"`

	// PreCompact: manual | auto. Unused in v1 beyond presence.
	Trigger string `json:"trigger"`

	// SessionEnd only: clear | logout | prompt_input_exit | other. How the session
	// ended; carried for health-log attribution, never for a branch — every reason
	// reaps the row alike.
	Reason string `json:"reason"`

	// Agent is a Director extension, NOT a CC wire field: an adapter that
	// fabricates payloads (the OpenCode plugin) names itself here so flavor
	// detection doesn't depend on heuristics. CC and the Codex shims never set
	// it; absent means "detect from the payload" (see agentFlavor).
	Agent string `json:"agent"`

	// AgentID is set on every hook payload a subagent sends and on none of the
	// top-level session's (observed on Claude Code, Codex and Copilot, spec §5.1:
	// O-CC6, O-CX9, O-CP1; snake_case on all three); it is the one signal
	// subagent() reads. Lenient: a wrong-shaped value must not
	// fail the whole parse and turn every hook into a no-op. `agent_type` is
	// deliberately unmodeled: a top-level session started with --agent carries it
	// on every payload and is no subagent.
	AgentID lenientString `json:"agent_id"`

	// Invocation is which model call of the turn a PreInvocation precedes, from 0.
	// Only Antigravity sends it (antigravityInput), and nil means it did not: that is
	// never read as 0, see handlePreInvocation.
	Invocation *int `json:"-"`
}

// subagent reports whether this hook fired inside a subagent: its payload
// carries a non-empty agent_id. The check is exact, with no trim, as the
// harnesses deliver the id.
func (in Input) subagent() bool {
	return in.AgentID != ""
}

// lenientString decodes a JSON string and reads any other JSON value (null, an
// object, an array, a number, a bool) as "" with no error. A field Director only
// optionally uses must not be able to fail the whole payload parse, which would
// turn the Stop hook into a no-op and skip its fleet bookkeeping: the wire shape
// is not ours to control (Copilot's Stop payload is not captured).
type lenientString string

func (s *lenientString) UnmarshalJSON(b []byte) error {
	var v string
	if err := json.Unmarshal(b, &v); err != nil {
		v = ""
	}
	*s = lenientString(v)
	return nil
}

// flavorAntigravity is what the Antigravity plugin's hooks.json puts in
// DIRECTOR_HOOK_AGENT, in front of every command it registers.
const flavorAntigravity = "antigravity"

// antigravityInput is Antigravity's hook payload, camelCase throughout, mapped
// onto Input so that no handler learns a second set of names. The payload also
// carries lastUserInput, what the user typed: it is left out on purpose, so
// Director never decodes, logs or stores it.
type antigravityInput struct {
	ConversationID     lenientString `json:"conversationId"`
	RootConversationID lenientString `json:"rootConversationId"`
	TranscriptPath     string        `json:"transcriptPath"`
	CWD                string        `json:"cwd"`
	HookEventName      string        `json:"hookEventName"`
	ContinuationActive bool          `json:"continuationActive"`
	InvocationNum      lenientCount  `json:"invocationNum"`
	ToolCall           struct {
		Name string `json:"name"`
	} `json:"toolCall"`
}

// input maps the payload. A subagent runs the hooks under its own conversationId
// and its parent's rootConversationId, and in a top-level session the two are
// equal, so the pair gives what session_id and agent_id give on Claude Code. A
// payload with no root (agy before 1.5.22) reads as a top-level session.
func (p antigravityInput) input() Input {
	in := Input{
		SessionID:      string(p.RootConversationID),
		TranscriptPath: p.TranscriptPath,
		CWD:            p.CWD,
		HookEventName:  p.HookEventName,
		StopHookActive: p.ContinuationActive,
		ToolName:       p.ToolCall.Name,
		Agent:          flavorAntigravity,
		Invocation:     p.InvocationNum.n,
	}
	switch p.RootConversationID {
	case "":
		in.SessionID = string(p.ConversationID)
	case p.ConversationID:
	default:
		in.AgentID = p.ConversationID
	}
	return in
}

// lenientCount decodes a JSON integer from 0 up and reads anything else as
// absent (n stays nil) with no error, for the reason lenientString gives.
type lenientCount struct{ n *int }

func (c *lenientCount) UnmarshalJSON(b []byte) error {
	var v *int
	if err := json.Unmarshal(b, &v); err != nil || v == nil || *v < 0 {
		v = nil
	}
	c.n = v
	return nil
}

// parseInput decodes CC's stdin JSON into an Input. A malformed or empty body is
// a real, expected failure mode (a contract drift, a truncated pipe) — it is
// surfaced as an error so the fail-safe boundary logs it, NOT silently treated as
// an empty Input that would then take a wrong branch.
//
// Which names to expect is known before the parse, from the environment: a
// payload in the other dialect would decode without an error into an Input that
// is empty but for its cwd.
func parseInput(r io.Reader) (Input, error) {
	// Read at most the cap + 1 byte: enough to detect an over-cap payload without
	// pulling an unbounded blob into memory.
	data, err := io.ReadAll(io.LimitReader(r, maxHookStdinBytes+1))
	if err != nil {
		return Input{}, fmt.Errorf("hook: read stdin: %w", err)
	}
	if len(data) == 0 {
		return Input{}, fmt.Errorf("hook: empty stdin (no hook payload)")
	}
	if len(data) > maxHookStdinBytes {
		return Input{}, fmt.Errorf("hook: payload exceeds the %d-byte cap", maxHookStdinBytes)
	}
	if hookAgentFromEnv() == flavorAntigravity {
		var p antigravityInput
		if err := json.Unmarshal(data, &p); err != nil {
			return Input{}, fmt.Errorf("hook: parse stdin JSON (antigravity): %w", err)
		}
		return p.input(), nil
	}
	var in Input
	if err := json.Unmarshal(data, &in); err != nil {
		return Input{}, fmt.Errorf("hook: parse stdin JSON: %w", err)
	}
	return in, nil
}

// sessionStartOutput is CC's SessionStart control shape: additionalContext is
// injected verbatim into the starting session (§5.4). We only ever emit this on
// success; an error path emits nothing (exit 0, no injection) so a broken hook
// degrades to "no Ground Truth", never to a blocked start.
type sessionStartOutput struct {
	HookSpecificOutput struct {
		HookEventName     string `json:"hookEventName"`
		AdditionalContext string `json:"additionalContext"`
	} `json:"hookSpecificOutput"`
}

// copilotContextOutput is Copilot's context shape — the ONE place its wire
// contract diverges from Claude Code's. Copilot ignores the hookSpecificOutput
// wrapper entirely and reads a FLAT additionalContext (verified live on copilot
// 1.0.80: the flat form arrives as a prepended user message, the wrapped form
// injects nothing at all). It serves both SessionStart and PostToolUse; the
// event name has no place in the shape, since the flat object carries no
// hookEventName field.
//
// Across several hooks emitting context, the FIRST non-empty additionalContext
// wins (verified live) — Director owns one hooks file with one command per
// event, so it never competes with itself.
type copilotContextOutput struct {
	AdditionalContext string `json:"additionalContext"`
}

// antigravityContextOutput is what Antigravity takes from a PreInvocation hook: a
// list of steps to put in front of the model call. The shape is exact, since agy
// discards an answer that has an unknown key and says nothing about it (verified
// live on agy 1.6.4, where the CC envelope injects nothing).
type antigravityContextOutput struct {
	InjectSteps []antigravityStep `json:"injectSteps"`
}

type antigravityStep struct {
	SystemMessage struct {
		SystemMessage string `json:"systemMessage"`
	} `json:"systemMessage"`
}

// writeSessionStartContext writes the control JSON that injects ctx as the
// session's authoritative current state. An empty ctx writes nothing
// (some sessions have no Ground Truth to inject), keeping the output minimal.
// flavor selects the wire dialect: "copilot" gets the flat shape, "antigravity"
// an injected step (from PreInvocation, its only delivery event), and every other
// agent the CC control envelope (Codex and the OpenCode plugin both consume the
// CC one).
func writeSessionStartContext(out io.Writer, ctx, flavor string) error {
	if ctx == "" {
		return nil
	}
	if flavor == "copilot" {
		return writeJSON(out, copilotContextOutput{AdditionalContext: ctx})
	}
	if flavor == flavorAntigravity {
		var step antigravityStep
		step.SystemMessage.SystemMessage = ctx
		return writeJSON(out, antigravityContextOutput{InjectSteps: []antigravityStep{step}})
	}
	var o sessionStartOutput
	o.HookSpecificOutput.HookEventName = "SessionStart"
	o.HookSpecificOutput.AdditionalContext = ctx
	return writeJSON(out, o)
}

// postToolUseOutput is CC's PostToolUse control shape: additionalContext is
// surfaced to the model as a reminder after a tool runs (§5.4 layer 2). Director
// uses it only for the best-effort "flush now while healthy" nudge.
type postToolUseOutput struct {
	HookSpecificOutput struct {
		HookEventName     string `json:"hookEventName"`
		AdditionalContext string `json:"additionalContext"`
	} `json:"hookSpecificOutput"`
}

// writePostToolUseContext emits the flush nudge as PostToolUse additionalContext.
// An empty ctx writes nothing — the common case, since the nudge is gated to fire
// rarely (see posttooluse.go). flavor selects the dialect on the same rule as
// writeSessionStartContext: Copilot reads the flat shape here too, everyone else
// the CC envelope. It has no Antigravity form, because a PostToolUse hook cannot
// add context there: handlePostToolUse returns before either nudge.
func writePostToolUseContext(out io.Writer, ctx, flavor string) error {
	if ctx == "" {
		return nil
	}
	if flavor == "copilot" {
		return writeJSON(out, copilotContextOutput{AdditionalContext: ctx})
	}
	var o postToolUseOutput
	o.HookSpecificOutput.HookEventName = "PostToolUse"
	o.HookSpecificOutput.AdditionalContext = ctx
	return writeJSON(out, o)
}

// stopBlockOutput is CC's Stop control shape for blocking the stop: decision
// "block" feeds reason back to the model. This is the ONE intentional non-allow
// in the whole hook layer (the emit-guard), emitted only on a confident
// detection by stop.go. It needs no flavor branch: Copilot's agentStop contract
// takes the same {"decision":"block","reason":...} object (it caps runaway
// blocks at 8 of its own accord), and the Codex/OpenCode paths already speak it.
type stopBlockOutput struct {
	Decision string `json:"decision"`
	Reason   string `json:"reason"`
}

// writeStopBlock emits the emit-guard's block-with-correction. Allowing the stop
// is the absence of this output (write nothing / "{}"), so there is deliberately
// no "writeStopAllow": the allow path is silence.
func writeStopBlock(out io.Writer, reason string) error {
	return writeJSON(out, stopBlockOutput{Decision: "block", Reason: reason})
}

// writeJSON marshals v and writes it as a single line to out, the one place hook
// control output is serialized.
func writeJSON(out io.Writer, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return fmt.Errorf("hook: marshal control output: %w", err)
	}
	if _, err := out.Write(append(b, '\n')); err != nil {
		return fmt.Errorf("hook: write control output: %w", err)
	}
	return nil
}

// handler is the internal signature every event handler implements. It returns
// the process exit code; in practice a handler returns 0 on success AND on its
// own handled errors (the fail-safe contract), and Dispatch's recover() catches
// anything that escapes as a panic. Only stop.go's emit-guard ever returns a
// non-allow, and it does so by writing a block and still returning 0 — CC reads
// the block from stdout, not the exit code, on Stop.
type handler func(in Input, out io.Writer, hub string) error

// Dispatch is THE entry point the hidden `director _hook <event>` verb calls. It
// routes by event name to the matching handler and wraps the whole thing
// fail-safe: a panic or an error in parsing or in any handler is recovered,
// logged loudly to health/, and yields exit 0 with NO blocking output. The only
// path that blocks is the Stop emit-guard, which writes its block from inside the
// handler before returning nil. When DIRECTOR_DISABLE is truthy it does none of
// that: it returns 0 at once and writes nothing anywhere. A muted event (see
// muteReason) returns 0 before its handler runs; only a muted SessionStart, and on
// Antigravity the first PreInvocation of a muted turn, leaves a health line. The
// one thing a muted event still does is a subagent's
// PostToolUse refreshing its parent's fleet row (subagentRefreshesRow), with no
// output, no nudge, no counter and no health line.
//
// It always returns 0 in v1: §13 t5 requires that a broken hook never blocks a
// session, and the only "control" Director exerts (SessionStart injection, the
// Stop block) travels over stdout, not the exit code. Returning int (not void)
// keeps room for an intentional non-zero later without touching the CLI seam.
func Dispatch(event string, in io.Reader, out io.Writer, hub string) (code int) {
	// The outermost fail-safe: ANY panic that escapes parsing or a handler is
	// recovered here, logged, and swallowed. This is the last line of defense
	// behind §13 t5 — even a nil-deref deep in a handler can't block a session.
	defer func() {
		if r := recover(); r != nil {
			logFailure(hub, event, "", fmt.Sprintf("panic recovered: %v", r))
			code = 0
		}
	}()

	if Disabled() {
		return 0
	}

	if hub == "" {
		// An unresolved hub has nowhere to coordinate — and every handler path
		// (health log, projection read/write) would otherwise resolve against
		// CWD-relative paths, creating Director state inside whatever repo the hook
		// fired in. We can't even log this (the health log itself needs the hub), so
		// surface it on stderr and no-op. Exit 0: a hook must never block a session.
		fmt.Fprintln(os.Stderr, "director hook: no hub resolved, skipping")
		return 0
	}

	parsed, err := parseInput(in)
	if hookAgentFromEnv() == flavorAntigravity && !filepath.IsAbs(hub) {
		// agy runs a hook in the plugin's folder and names the session's directory in
		// the payload. The commands a session runs take a relative DIRECTOR_HUB from
		// there, so the hook has to as well, before anything is read or logged.
		if parsed.CWD == "" {
			fmt.Fprintf(os.Stderr, "director hook: the hub %q is relative and the payload names no directory to take it from, skipping\n", hub)
			return 0
		}
		hub = filepath.Join(parsed.CWD, hub)
	}
	if err != nil {
		// Malformed/empty stdin: log loudly, inject/return nothing, exit 0. A
		// contract drift must degrade to a no-op, never to a blocked start.
		logFailure(hub, event, parsed.SessionID, fmt.Sprintf("parse input: %v", err))
		return 0
	}

	h, ok := route(event)
	if !ok {
		// An unknown event reaching a Director shim is a wiring bug, not a model
		// problem — log it and allow. Never block on our own misconfiguration.
		logFailure(hub, event, parsed.SessionID, fmt.Sprintf("unknown hook event %q", event))
		return 0
	}

	// The mutes run once, here, before any handler: a muted event reaches no
	// counter, nudge marker or guard, and no fleet row except in the one case
	// below. Only a start leaves a trace, so a mute that should not have happened
	// can be found: a SessionStart, or a turn's first call where that is the event.
	if reason := muteReason(parsed); reason != "" {
		switch {
		case event == EventSessionStart, event == EventPreInvocation && parsed.firstCall():
			logSuccess(hub, event, parsed.SessionID, MutedPrefix+reason)
		case event == EventPostToolUse && reason == muteSubagent && subagentRefreshesRow(parsed):
			// A subagent's tool call refreshes a row under its parent's session id on
			// the workstream of the subagent's own cwd. In the parent's checkout that is
			// the parent's row, which every Stop archives and this call may be the first
			// heartbeat after. In another checkout it is a row on that checkout's
			// workstream, which the parent's Stop (it archives the row for its own cwd)
			// does not archive. Only the refresh; its error is dropped, so a failing one
			// leaves no health line.
			_, _, _ = refreshFleetRow(parsed, hub)
		}
		return 0
	}

	if err := h(parsed, out, hub); err != nil {
		logFailure(hub, event, parsed.SessionID, fmt.Sprintf("handler error: %v", err))
		return 0
	}
	return 0
}

// The fixed reasons a hook is muted, as the health line names them and as
// `director doctor` groups them.
const (
	muteSubagent    = "subagent"
	muteClaudePrint = "claude print mode"
)

// The two variables Claude Code sets in a print-mode run (`claude -p`). Neither
// is documented; both were observed together only there, and the interactive
// CLI, the desktop app and the VS Code extension each report attendance 1
// (spec §5.4: O-CC3, O-CC16).
const (
	envClaudeAttended   = "CLAUDE_CODE_SESSION_ATTENDED"
	envClaudeEntrypoint = "CLAUDE_CODE_ENTRYPOINT"
)

// muteReason says why Director stays out of this hook invocation, "" when it
// does not. Two positive signals, in this order:
//  1. a subagent (agent_id), on every harness;
//  2. on Claude Code, this process's own environment holding BOTH
//     CLAUDE_CODE_SESSION_ATTENDED exactly "0" and CLAUDE_CODE_ENTRYPOINT
//     exactly "sdk-cli".
//
// Nothing is stored: each hook decides from its own payload and environment, so
// one session id shared by an attended session and a `claude -p --resume` of it
// is decided per process. The pair fails open: either variable absent, empty or
// different (no trim, no case fold, unlike DisabledBy) leaves the hook unmuted,
// so a surface that reports only one of them, or another value, is never muted.
func muteReason(in Input) string {
	if in.subagent() {
		return muteSubagent
	}
	if inClaudePrintEnv() && agentFlavor(in) == "claude" {
		return muteClaudePrint
	}
	return ""
}

// inClaudePrintEnv reports whether this process's environment holds the
// print-mode pair (both variables, exactly).
func inClaudePrintEnv() bool {
	return os.Getenv(envClaudeAttended) == "0" && os.Getenv(envClaudeEntrypoint) == "sdk-cli"
}

// subagentRefreshesRow reports whether a PostToolUse muted as a subagent still
// refreshes the fleet row of the session it carries. On Claude Code, Codex and
// Antigravity a subagent's payload holds its parent's id beside its own, and
// every Stop archives the parent's row, so without this the row would be missing
// while a subagent edits the tree (a turn that begins by dispatching one, a
// background one that outlives its parent's turn) and a session opening the same
// checkout would get no "Other sessions" note. All three must hold:
//  1. the flavor is claude, codex or antigravity, the harnesses that carry the
//     parent's id (an OpenCode child never reaches a hook; Copilot's does not);
//  2. session_id differs from agent_id: a Copilot child carries one value in
//     both, and its row would be a phantom;
//  3. the print-mode pair is not exported: muteReason answers subagent before it
//     checks the pair, so it is checked here, and a subagent inside a
//     `claude -p` run keeps no row.
//
// Known and accepted: identity.Resolve saves an identity in the git dir of the
// subagent's checkout, as an attended call does; and a row counts as live for
// fleet.IdleAfter (4 hours) after its last heartbeat, so a subagent's last call
// can keep the parent counted that long unless the parent's next Stop or
// SessionEnd archives it.
func subagentRefreshesRow(in Input) bool {
	switch agentFlavor(in) {
	case "claude", "codex", flavorAntigravity:
	default:
		return false
	}
	if in.SessionID == string(in.AgentID) {
		return false
	}
	return !inClaudePrintEnv()
}

// route maps a hook event name to its handler. Unknown events return ok=false so
// Dispatch can log and allow rather than guess.
func route(event string) (handler, bool) {
	switch event {
	case EventSessionStart:
		return handleSessionStart, true
	case EventPreInvocation:
		return handlePreInvocation, true
	case EventPostToolUse:
		return handlePostToolUse, true
	case EventStop:
		return handleStop, true
	case EventSessionEnd:
		return handleSessionEnd, true
	default:
		return nil, false
	}
}

// DispatchStdin is the convenience the CLI's `_hook` verb wires to: it runs
// Dispatch against the process's real stdin/stdout. Kept here so the os-level
// wiring stays inside the adapter (the CLI just calls this with the event name
// and resolved hub).
func DispatchStdin(event, hub string) int {
	return Dispatch(event, os.Stdin, os.Stdout, hub)
}
