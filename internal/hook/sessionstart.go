package hook

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf16"

	"github.com/colinsurprenant/director/internal/event"
	"github.com/colinsurprenant/director/internal/fleet"
	"github.com/colinsurprenant/director/internal/identity"
	"github.com/colinsurprenant/director/internal/render"
	"github.com/colinsurprenant/director/internal/shellquote"
)

// sessionstart.go is the read-side of Director's central thesis (§4.4): the
// SessionStart hook derives the workstream, registers/heartbeats it in the
// fleet, and injects the project's CHARTER plus the render digest as the
// session's AUTHORITATIVE current state. The framing is load-bearing: handed
// state without the "build on it, don't rebuild it" instruction, a model
// re-derives what it was already given and burns the very budget the injected
// digest was meant to save — "memory-zero behaviour despite perfect injection"
// (§14.2, §4.4). source=compact re-injects the same block after a compaction so
// the resumed model is re-grounded; when that block is over budget it opens with
// afterCompactionSteps.

// groundTruthPreamble is the explicit authoritativeness instruction (§4.4 /
// §14.2). It MUST lead the injected block; the digest and charter below it are
// only useful if the model trusts them instead of re-deriving.
//
// The truncation contract rides in the preamble because the head is the ONLY
// position guaranteed to survive: when this block outgrows the harness's inline
// hook-output budget, Claude Code silently persists it to a file and injects
// just a short head preview (observed live 2026-07-03: a 36KB injection demoted
// to a 2KB preview — push degraded to pull and the session worked memory-zero).
// The contract turns that silent degradation into a loud, self-healing one; it
// is the delivery backstop, while keeping the payload small is the real fix
// (§15.5 bounded digest).
const groundTruthPreamble = groundTruthLead + groundTruthDeliveryCheck

// groundTruthLead is the preamble's first sentence, and groundTruthDeliveryCheck
// the rest. They are split so a log holding events from a newer director can
// swap the first for newerSchemaLead while the delivery check always stays.
const groundTruthLead = "This is your authoritative current state; build on it, do not re-derive or re-read it.\n"

const groundTruthDeliveryCheck = "DELIVERY CHECK (overrides the line above when it applies): if what you received is a truncated or persisted-output rendering of this block (a 'saved to' file path plus a short preview instead of the full text), the state did NOT reach you — Read that full file before doing anything else; the file, not the preview, is the authoritative block."

// sourceCompact is the SessionStart source that follows a compaction.
const sourceCompact = "compact"

// afterCompactionSteps opens the block, right under the preamble, when the start
// follows a compaction AND the block is over budget, so that it probably arrives as
// a preview: the head is what a preview keeps. A session that starts fresh opens the
// saved file the delivery check points to. One that was just compacted holds a
// summary that reads as complete, and may carry on without it (one machine's Claude
// Code sessions, December 2026: 52 of 52 fresh, cleared or resumed starts opened the
// file, 4 of 15 compacted ones, 9 of the 11 misses being one long session). A block
// within budget gets no steps, so they never push one over it.
//
// The steps name only what Director owns, the block and the log: what else a session
// re-checks after a compaction is the human's setup to say. No event records which
// session wrote it, so step 2 trusts the summary for "yours" and never the digest.
// Step 3 names absences because an ended item or position leaves the block without a
// trace, while no budget rung drops a live one. It sends the reader to the lifecycle
// line instead of concluding: the block can be an approximation (newerSchemaLead), and
// the item can belong to another project's log. The condition in the second sentence is
// for OpenCode, whose plugin sends the same block again with later requests and, on
// OpenCode 1, fetches a fresh one at the next user message.
const afterCompactionSteps = "## After a compaction\n" +
	"This conversation was compacted, and its summary does not replace this block. Unless you already did this for this same block since the latest summary, do it before other work (it is not the re-deriving ruled out above):\n" +
	"1. If this block reached you as a saved file with a preview, read that file.\n" +
	"2. If your summary names the handoff you last wrote for this work, or the position you are continuing, read it in full: `director show <ulid>`. If it names none, do not adopt one from the list as yours.\n" +
	"3. Compare this block with your summary. Read in full the entries your summary does not know that touch your work. If your summary holds an open item or handoff this block does not list, check it before acting on it: a `lifecycle:` line in its `director show` output says how it ended. Then carry on where you were.\n"

// newerSchemaLead replaces groundTruthLead when the projection counts n > 0
// events written by a newer director (schema ≥3): the state below was folded by
// the nearest rules this build knows, so it is told plainly that it is not
// authoritative and the human is to upgrade. Only a line that still parses is
// folded; one that does not fails the read before this is reached
// (docs/architecture/08-crosscutting-concepts.md, "Additive-only schema").
func newerSchemaLead(n int) string {
	return fmt.Sprintf("⚠ This log holds %d event(s) written by a newer director (schema ≥3): the state below is an approximation, not authoritative; tell the human to upgrade director.\n", n)
}

// emitProtocol is the write-side habit, injected alongside the read-side Ground
// Truth so it is always in context from turn one. It is PUSHED here rather than
// delivered as a Claude Code skill on purpose: a skill is model-invoked/lazy, so it
// never enters context during normal work and the always-on emit habit never fires
// (dogfood: 0 emits in ~2.5h of real work with the skill installed). It is injected
// only for Director-managed repos (see buildGroundTruth) so it can't nag elsewhere.
const emitProtocol = "## Director protocol\n" +
	"You coordinate with other sessions only through the LOG (digested below), written only via the `director` CLI, never by editing a log file. Emit in the turn a fact arises: state not written during a turn is lost on compaction. An emit records a fact; it commits you to nothing and needs no approval.\n" +
	"- a decision you make: `director emit --type decision --area <area> - <<'DIRECTOR_EOF'` + what + why\n" +
	"- a loop you defer: `director emit --type open-item --area <area> --risk <low|escalate> - <<'DIRECTOR_EOF'` + the loop\n" +
	"- a message for another session: an open-item emitted from that project's repo; for the human: one with `--risk escalate`. Never a note (no digest shows it) or a handoff body (cut short). Resolving it with a reason answers it\n" +
	"- each natural boundary of work that will resume: `director emit --type handoff --area <area> --refs <position-ulid[,...]> - <<'DIRECTOR_EOF'` + task · next · hypotheses · dead ends. `--refs` names exactly the position(s) this handoff replaces, each read in full first (`director show`); your next handoff replaces your own previous one. A position you only started from is not replaced: cite its ULID in the body. Only the first handoff of new work omits `--refs`. Starting a task needs no event.\n" +
	"- `--workstream <name>` puts an event on a named workstream (default: this checkout's). One of several long-running lines in this project? Choose your line's name before your first emit (a short name for what it does) and pass it on every emit: close-out finds a line's items by its name. Continuing another workstream's position repeats that workstream's name.\n" +
	"- an open-item that ended: read it in full (`director show <ulid>`); emit each unfinished point as its own open-item, with the item's area, risk and `--workstream`; only once those printed their ULIDs, `director resolve <ulid> - <<'DIRECTOR_EOF'` + why: done and where, or dropped and by whom. `--to <ulid|address>` before the `-` names what it moved to, was replaced by or was dropped for. A close ends every point and there is no reopen\n" +
	"The body is one line on stdin between the heredoc markers, never a double-quoted argument, never inside $( ), never drafted in a file first: terse, headline plus pointer (ULID, path, PR); a handoff's four parts joined with ` · `. Run an emit beside your next independent tool call rather than in a message of its own, several facts as parallel emits in one message; when no call is left, emit anyway as the turn's last call, since an extra message beats a lost fact. Never run it beside a call that removes the checkout or ends the session.\n" +
	"`--refs` has side effects. On a decision it only links, and may not name a decision or an id this log does not hold: cite one that still holds in the body; `--supersedes <ulid,...>` replaces exactly the active decisions it names, any workstream's, so read each in full first and restate what still holds. On a handoff it retires exactly the named positions (one workstream's) and nothing else: other sessions' positions stay live, so starting your own workstream beside them is safe. A note's `--refs` may not name a handoff or an id this log does not hold (cite it in the body); `--conclude <ulid,...>` on a note retires exactly those: `/director:complete`, or a deliberate move of a position you wrote (ask the human before concluding another session's).\n" +
	"Entries below are capped headlines: `director show <ulid>` prints one in full. `director search <words>` finds entries across the whole log, notes included, each with its current status: search before you decide or conclude nothing is recorded.\n" +
	"At a workstream boundary, suggest `/director:handoff`: it checkpoints work that will resume (context filling up, session ending mid-task, a degraded session to reset). When a workstream is finished, suggest `/director:complete <workstream>`. A finished one-shot task (a PR review, an investigation) takes a note, never a handoff: it plants a phantom resume point.\n"

// codexAddDirNote is the one line only a Codex session's protocol carries. The
// quoted-heredoc emit is a shell redirect, so Codex's execpolicy sees one opaque
// `bash -lc` script that no `director` prefix rule can match, and the hub sits
// outside workspace-write's writable roots: every emit escalates to an approval
// prompt. The one write an emit needs outside the checkout is to the project's
// log dir, so that is the directory to grant (`codex --add-dir`). The identity in .git
// is read-only there, but the session's first hook, which runs outside the sandbox, has
// saved it, and an identity that cannot be saved still gives an answer. When an emit has something to report it may also
// append a line to <hub>/health/hook.log (hook.LogHealthQuietly), which that grant
// does not cover. The line is optional and emit ignores a failure to write it; how
// Codex's sandbox treats that write has not been observed. An execpolicy allow
// rule for director is the wrong fix: a matched
// allow runs the command OUTSIDE the sandbox, which let a read-only dispatched
// agent write the log. %s is the project dir, already
// shell-quoted (shellquote.Single) so a hub path with spaces or an apostrophe
// survives the shell it is pasted into.
const codexAddDirNote = "If `director emit` asks for approval in this project, tell the human to relaunch Codex with `codex --add-dir %s` (a write to the project's log is the only one an emit needs; the health-log line it may also add elsewhere in the hub is optional, and emit ignores its failure); never add an execpolicy allow rule for director.\n"

// protocolFor is the write-side protocol as the starting agent sees it: the
// command names rewritten to its namespace (commandNamesFor), plus on Codex the
// add-dir line naming this project's absolute log dir. Every other flavor's text
// is exactly the namespaced emitProtocol, unchanged.
func protocolFor(hub, repoKey, flavor string) string {
	p := commandNamesFor(emitProtocol, flavor)
	if flavor != "codex" {
		return p
	}
	dir := filepath.Join(hub, "projects", repoKey)
	if abs, err := filepath.Abs(dir); err == nil {
		dir = abs // DIRECTOR_HUB may be relative; the flag needs a path that holds from any cwd
	}
	return p + fmt.Sprintf(codexAddDirNote, shellquote.Single(dir))
}

// unsettledText is all a session gets in a checkout whose stored repo key Director cannot
// explain. Without it the session would only start without a block, and nobody reads the
// health log for that. It names no key and no command that settles the matter, because
// the agent would act on it, and the choice is the user's.
const unsettledText = "Director does nothing in this checkout until the user has made a choice: it cannot tell which project the checkout belongs to. Say so in your next reply, and change nothing yourself. `director render` names the file concerned, and \"When Director refuses a checkout\" in Director's README gives the choices."

// handleSessionStart derives identity, refreshes the fleet row, and writes the
// Ground-Truth injection. It degrades gracefully at every step: a fleet write
// failure still injects context; an identity failure means there is nothing to
// ground, so it logs and injects nothing, or unsettledText where the user has to
// choose (the session still starts — never blocked). A muted session (a subagent, a Claude Code print-mode run) never
// reaches it: Dispatch decides that first (muteReason). A session with no id is
// filtered here so it doesn't pollute fleet/.
func handleSessionStart(in Input, out io.Writer, hub string) error {
	// Filter id-less sessions BEFORE any fleet write; see isThrowawaySession for
	// what the verdict does and does not gate.
	throwaway := isThrowawaySession(in)

	ws, err := identity.Resolve(in.CWD)
	if err != nil {
		// No identity means no project to ground against (cwd isn't a git repo,
		// or git is unavailable). Log it: the session starts without Director state
		// rather than failing (§5.4 graceful degrade).
		logFailure(hub, EventSessionStart, in.SessionID, fmt.Sprintf("resolve workstream from %q: %v", in.CWD, err))
		if errors.Is(err, identity.ErrUnsettled) {
			return writeSessionStartContext(out, unsettledText, agentFlavor(in))
		}
		return nil
	}

	if !throwaway {
		if err := refreshFleet(hub, ws, sessionUUID(in), in.CWD); err != nil {
			// A fleet write failure must not stop the injection — visibility of
			// current state is more valuable than the heartbeat. Log loudly and
			// continue to build the Ground-Truth block.
			logFailure(hub, EventSessionStart, in.SessionID, fmt.Sprintf("fleet refresh: %v", err))
		}
	}

	return injectGroundTruth(in, out, hub, EventSessionStart, ws, fmt.Sprintf("throwaway=%t", throwaway))
}

// injectGroundTruth builds the block for ws and writes it in the session's own
// dialect. It is the one delivery path, shared by the two events that deliver:
// SessionStart, and PreInvocation on Antigravity. in.Source says what the delivery
// follows, event is the name its health lines carry, and note ends the line of a
// delivery that worked. A block that cannot be built is logged and nothing is
// written, so the session goes on without it.
func injectGroundTruth(in Input, out io.Writer, hub, event string, ws identity.Workstream, note string) error {
	// One resolution for both uses: the flavor picks the command namespace INSIDE
	// the block and the wire shape the block travels in.
	flavor := agentFlavor(in)
	ctx, err := buildGroundTruth(in, hub, event, ws, flavor)
	if err != nil {
		logFailure(hub, event, in.SessionID, fmt.Sprintf("build ground truth: %v", err))
		return nil
	}
	if err := writeSessionStartContext(out, ctx, flavor); err != nil {
		return fmt.Errorf("write ground truth: %w", err)
	}
	logSuccess(hub, event, in.SessionID, fmt.Sprintf("injected ground truth for %s (source=%s, %s)", ws.RepoKey, in.Source, note))
	return nil
}

// refreshFleet registers + heartbeats the workstream's row so a freshly-started
// (or resumed/compacted) session counts as live for its siblings. Register is
// create-or-refresh, so calling it on every start — first run or resume — keeps
// one row current rather than spawning duplicates. The caller resolves uuid via
// sessionUUID so every surface keys the same row. The branch and cwd (the session's
// working dir) say whose row it is; no code reads them back.
func refreshFleet(hub string, ws identity.Workstream, uuid, cwd string) error {
	now := time.Now()
	row := fleet.Row{
		Workstream: ws.ID,
		UUID:       uuid,
		RepoKey:    ws.RepoKey,
		Handle:     ws.ID,
		Branch:     ws.Branch,
		Dir:        cwd,
	}
	// Register stamps the heartbeat from now itself, so no separate Heartbeat
	// call is needed — one atomic row write covers registration and liveness.
	if err := fleet.Register(hub, row, now); err != nil {
		return fmt.Errorf("register: %w", err)
	}
	return nil
}

// injectionBudgetUnits is the target size for the whole Ground-Truth injection,
// in UTF-16 code units — the unit Claude Code's inline hook-output cap actually
// counts, measured empirically at 10,000 units INCLUSIVE (10,000 arrives
// inline, 10,001 is demoted to a persisted-file preview; probe on claude-code
// #84021, comment 5431713505, 2026-08-26). Earlier revisions budgeted 16KB of
// bytes on context-economy grounds with the delivery check as the working
// backstop; that deliberately over-cap stance meant real sessions started on
// the degraded preview path. Budgeting at the measured cap makes the normal
// case an inline delivery. The cap is still an undocumented, driftable harness
// behavior, so it must never be load-bearing: over budget, the digest degrades
// deterministically down the ladder documented on buildGroundTruth (older
// decisions collapse to a count+pointer line, then open-item headlines
// shorten, then the unseen decisions collapse too; no open loop or resume
// position is ever dropped) and the overflow is health-logged so growth is
// loud before the threshold bites. The preamble's DELIVERY CHECK contract
// remains the backstop of last resort.
//
// Measured on the DECODED payload — the string the harness counts against its
// cap. The JSON envelope on the wire runs larger (escaping of <>, quotes, and
// newlines); that layer is the harness's to strip and does not count.
//
// One budget serves all five delivery flavors: Claude Code's cap is the only
// one MEASURED, so it sizes the constant; for codex/opencode/copilot/antigravity
// (whose inline caps are unknown and presumably different; Antigravity took a
// 16,000-character injection whole) the same figure stands in
// as the context-economy bound. A future measurement of another flavor's cap
// belongs in this comment, not in a reflexive per-flavor split.
const injectionBudgetUnits = 10_000

// utf16Units counts the UTF-16 code units of the decoded string s — the unit
// the harness cap measures: one per BMP rune, two per supplementary rune
// (utf16.RuneLen); an invalid byte decodes to U+FFFD, one unit, matching what
// any decoder would deliver.
func utf16Units(s string) int {
	n := 0
	for _, r := range s {
		if utf16.RuneLen(r) == 2 {
			n += 2
		} else {
			n++
		}
	}
	return n
}

// buildGroundTruth assembles the injected block: the Ground-Truth preamble
// (with the truncation contract), the write-side protocol (managed repos only),
// the project CHARTER (graceful when absent), and the deterministic digest
// folded from the LOG. Under budget — the normal case — the digest is
// byte-for-byte the `director render` / `--verify` output. Over injectionBudgetUnits it
// degrades down a deterministic ladder: first DigestCompact (older decisions
// collapse to a count+pointer line, the newest — anchored to the oldest live
// position of the checkout default's workstream, a size heuristic for the ones a
// resuming session has likely not seen — survive), then DigestCompactShort (every open-item headline also
// shortens, the same band still shown), then DigestCollapsedShort (the unseen
// band collapses too). A rung that would not change the digest is skipped.
// Open-items and handoff positions are never dropped, and a shortened
// open-item's full text is one `director show` away. Every rung is
// deliberately NOT the render output: the divergence is announced in the
// digest itself and health-logged, under the name of the event that delivers it.
// The session's fleet-row key (sessionUUID) keeps its own row out of the
// concurrent-session count. flavor switches the protocol command names
// to the starting agent's namespace (see commandNamesFor), adds the protocol's
// add-dir line on Codex (see protocolFor) and the marker line on Antigravity (see
// groundTruthMarker). When in.Source says the delivery follows a compaction, a
// block still over budget after the ladder gets afterCompactionSteps.
func buildGroundTruth(in Input, hub, hookEvent string, ws identity.Workstream, flavor string) (string, error) {
	repoKey, workstreamID, compacted := ws.RepoKey, ws.ID, in.Source == sourceCompact
	store := event.NewStore(hub, repoKey)
	events, err := store.ReadAll()
	if err != nil {
		return "", fmt.Errorf("read log: %w", err)
	}
	proj := render.Fold(events)

	// Managed = a CHARTER exists or the LOG already has events. The write-side
	// protocol is injected only then, so it never nags in an unrelated repo when
	// the hooks are installed user-level.
	managed := charterExists(hub, repoKey) || len(events) > 0

	// Compute the managed-only blocks once, outside the assembler: the concurrency
	// check reads the fleet and health-logs its own failure, so a budget
	// re-assembly must not run it twice.
	var protocol, banner, concurrent, resume string
	if managed {
		protocol = protocolFor(hub, repoKey, flavor)
		// Sibling sessions live on this same workstream (same checkout). "Live"
		// is a row with a heartbeat younger than the idle TTL — but note what a
		// row's lifetime actually is: PostToolUse heartbeats materialize it,
		// every allowed Stop archives it per turn (stop.go), and SessionEnd reaps
		// it when the session exits (sessionend.go), including an /exit with zero
		// turns. A subagent's tool call (Claude Code, Codex, Antigravity) refreshes its
		// parent's row too (subagentRefreshesRow). So a live row means a sibling is
		// MID-TURN right now, had a subagent make a tool call within the TTL (the
		// row outlives the parent's turn until its next Stop or SessionEnd), or was
		// killed ungracefully within the TTL. A sibling sitting at its prompt
		// between turns has no row and is NOT detected — the signal is honest but
		// narrow. Fail open: a fleet read problem costs the hint, never the Ground
		// Truth.
		siblings := 0
		if uuids, err := fleet.LiveSessions(hub, workstreamID, time.Now().UTC(), fleet.IdleAfter); err != nil {
			logFailure(hub, hookEvent, in.SessionID, fmt.Sprintf("concurrent-session check: %v", err))
		} else {
			own := sessionUUID(in)
			for _, u := range uuids {
				if u != own {
					siblings++
				}
			}
		}
		banner = startupBanner(workstreamID, proj, siblings)
		if siblings > 0 {
			concurrent = concurrencyNote(siblings)
		}
		resume = resumeChoice(workstreamID, proj)
	}

	// Assembly order is survival order: any truncation (harness demotion, a
	// human skimming) eats the tail first, so the blocks a session cannot
	// work without ride highest — preamble+contract, then the after-compaction
	// steps when they apply, then the acknowledgment banner (needed for the
	// FIRST LINE of the first reply, so it must sit in
	// the head a persisted-output preview keeps — tail placement made the
	// banner conditional on the model completing the file read, observed live
	// 2026-07-04), then the write-side protocol, then identity (CHARTER), then
	// the digest, whose own sections put deferrable decision rationale last.
	// The resume choice rides after the digest because it points INTO it: the
	// positions it counts are the digest's `## handoffs` lines.
	preamble := groundTruthPreamble
	if proj.NewerSchema > 0 {
		preamble = newerSchemaLead(proj.NewerSchema) + groundTruthDeliveryCheck
	}
	if flavor == flavorAntigravity {
		// First of all, and inside the budget: it is how a later hook finds this
		// block again.
		preamble = groundTruthMarker(hub, ws) + "\n" + preamble
	}
	// Read once: the block is assembled again on every rung, and an edit between two
	// reads would leave the budget check and the health line describing another block.
	charter := charterText(hub, repoKey)
	compactionSteps := "" // set only below, once the block is known to stay over budget
	assemble := func(digest string) string {
		var b strings.Builder
		b.WriteString(preamble)
		b.WriteString("\n\n")
		if managed {
			if compactionSteps != "" {
				b.WriteString(compactionSteps)
				b.WriteString("\n")
			}
			b.WriteString(banner)
			b.WriteString("\n")
			// The concurrency note rides high (right after the banner) because it
			// changes how the model must read the working tree under everything
			// below it — uncommitted changes there may be a sibling's.
			if concurrent != "" {
				b.WriteString(concurrent)
				b.WriteString("\n")
			}
			b.WriteString(protocol)
			b.WriteString("\n")
		}
		b.WriteString("## CHARTER\n")
		b.WriteString(charter)
		b.WriteString("\n")
		// The digest already carries its own "# director render — <key>" heading
		// and fixed-order sections, so it is appended verbatim under the
		// Ground-Truth frame — in the normal (under-budget) case, byte-for-byte
		// the render output.
		b.WriteString(digest)
		if managed && resume != "" {
			b.WriteString("\n")
			b.WriteString(resume)
		}
		return b.String()
	}

	ctx := assemble(render.Digest(proj, repoKey))
	if utf16Units(ctx) > injectionBudgetUnits {
		// Deterministic degradation ladder, loud in health/ at every rung —
		// over-budget growth is a grooming signal (§15.5 / L2 promotion), not a
		// silent state. The order is the order of sacrifice, cheapest first:
		//   1. older decisions collapse; the band a rehydrating session has not
		//      seen stays (a sibling's course correction lives there)
		//   2. open-item headlines shorten, the same band still shown
		//   3. only then does the unseen band collapse too
		// Open-items and handoff positions are never dropped on any rung; the
		// open-item headline text is the only actionable content that shrinks,
		// and its full text is one `director show` away.
		full := utf16Units(ctx)
		anchor := ""
		// The oldest live position of the checkout default's workstream anchors
		// the band. It is a size heuristic, not ownership: the digest cannot know
		// which position is the reader's own, and the resume choice names none.
		// Anchoring on the oldest keeps the widest band of decisions made after a
		// position the session may be continuing, instead of eliding what the
		// author of an older live position never saw.
		if stack := proj.ResumeHandoffs[workstreamID]; len(stack) > 0 {
			anchor = stack[0].ID
		}
		// With no unseen band (kept == 0) DigestCompact is byte-identical to
		// the all-collapsed digest, so rung 1 is then the all-collapse and
		// rung 3 has nothing left to do.
		groom, steps := "resolve/supersede/promote", []string(nil)
		if len(proj.Decisions) == 0 {
			// Nothing to collapse: the full digest already is the collapsed one,
			// so never claim a collapse or send the human to promote when the
			// open-set or the resume stack is the whole problem.
			groom, steps = "resolve/supersede", append(steps, "no decisions to collapse")
		}
		band := "ALL decisions collapsed to count+pointer"
		if kept := render.KeptDecisions(proj, anchor); kept > 0 {
			band = fmt.Sprintf("older decisions collapsed to count+pointer, newest %d kept", kept)
		}
		current := render.Digest(proj, repoKey)
		for _, r := range []struct {
			step   string
			digest func() string
		}{
			{band, func() string { return render.DigestCompact(proj, repoKey, anchor) }},
			{"open-item headlines shortened (full text via `director show <ulid>`)", func() string { return render.DigestCompactShort(proj, repoKey, anchor) }},
			{"unseen decisions collapsed too", func() string { return render.DigestCollapsedShort(proj, repoKey) }},
		} {
			if utf16Units(ctx) <= injectionBudgetUnits {
				break
			}
			// A rung that would not change the digest is skipped, so the health
			// line never names a rung that did nothing.
			d := r.digest()
			if d == current {
				continue
			}
			before := utf16Units(ctx)
			ctx, current = assemble(d), d
			steps = append(steps, fmt.Sprintf("%s (%d → %d units)", r.step, before, utf16Units(ctx)))
		}
		if len(steps) == 0 {
			steps = append(steps, "nothing left to collapse or shorten")
		}
		detail := fmt.Sprintf("injection budget: full payload %d units > %d — %s", full, injectionBudgetUnits, strings.Join(steps, "; then "))
		if utf16Units(ctx) > injectionBudgetUnits {
			// Still over after every rung: never drop the actionable sections —
			// inject as-is and make the overflow visible. The split is reported,
			// not guessed, and it picks the remedy: the digest (an ungroomed
			// open-set, or many live positions) overflows as readily as the fixed
			// blocks (an oversized CHARTER), and misattributing it sends the
			// human to the wrong place.
			digestUnits := utf16Units(current)
			detail += fmt.Sprintf(" — STILL over budget after every rung: the digest (open-items, handoffs) is %d units, the rest of the payload (CHARTER, protocol, banner, resume choice) %d; if the digest dominates groom the log (%s), otherwise trim the CHARTER (open-items and handoff positions are never dropped)", digestUnits, utf16Units(ctx)-digestUnits, groom)
			if compacted {
				// After the split, which says what to groom or trim: the steps are
				// neither, so they are reported on their own.
				compactionSteps = afterCompactionSteps
				ctx = assemble(current)
				detail += fmt.Sprintf("; with the after-compaction steps, %d units injected", utf16Units(ctx))
			}
		} else {
			detail += fmt.Sprintf("; groom the log (%s)", groom)
		}
		logFailure(hub, hookEvent, in.SessionID, detail)
	}

	return ctx, nil
}

// isCodexTranscript reports whether a hook payload's transcript_path identifies
// a Codex session: Codex rollouts live under a .codex directory with a
// `rollout-` basename, neither of which a Claude Code transcript carries.
// Best-effort by design: a wrong guess writes nothing wrong to the log, but it
// costs more than a command name (see agentFlavor). An empty path (payload
// without one) reads as Claude Code. The path is normalized to
// forward slashes so a '/'-separated payload examined on a '\'-separated host
// (or vice versa) can't dodge the .codex segment check.
func isCodexTranscript(path string) bool {
	if path == "" {
		return false
	}
	if strings.HasPrefix(filepath.Base(path), "rollout-") {
		return true
	}
	return strings.Contains(filepath.ToSlash(path), "/.codex/")
}

// hookAgentEnv is the flavor channel for a harness whose payload carries no
// usable fingerprint. Copilot is that case: its SessionStart payload has NO
// transcript_path at all (verified live on copilot 1.0.80), so
// isCodexTranscript-style detection has nothing to read — and the flavor is not
// cosmetic there, since Copilot needs a different OUTPUT shape (see
// writeSessionStartContext). The Copilot hooks file therefore states it
// outright: every command string it registers is prefixed
// DIRECTOR_HOOK_AGENT=copilot, which the shim's exec passes into this process
// (see internal/install/copilot.go). The Antigravity plugin does the same, and
// there the variable also says which payload to expect (parseInput).
const hookAgentEnv = "DIRECTOR_HOOK_AGENT"

// hookAgentFromEnv is what that channel says, "" when it says nothing.
func hookAgentFromEnv() string {
	return strings.TrimSpace(os.Getenv(hookAgentEnv))
}

// agentFlavor resolves which agent this hook is running under — the namespace
// for the injected protocol block AND the output dialect. Priority: an
// adapter that fabricates its own payloads (the OpenCode plugin) names itself in
// the `agent` field; then the DIRECTOR_HOOK_AGENT env channel the install writes
// into the command string; then Codex, detected from the transcript path; and
// everything else reads as Claude Code. A wrong guess names commands the human
// has to map (/director:complete vs $director-complete), and it costs more than
// that, because the flavor also decides the --add-dir line of the protocol
// (protocolFor), whether a print-mode run is muted (muteReason), what the Stop
// guard judges (handleStop) and the output shape: a Copilot hook that lost its
// tag reads as Claude Code, and Copilot ignores what it injects.
func agentFlavor(in Input) string {
	if in.Agent != "" {
		return in.Agent
	}
	if v := hookAgentFromEnv(); v != "" {
		return v
	}
	if isCodexTranscript(in.TranscriptPath) {
		return "codex"
	}
	return "claude"
}

// commandNamesFor rewrites CC-namespaced command references
// (/director:complete) to the starting agent's namespace: skill mentions
// ($director-complete — the boundary commands install as agent skills on both
// Codex and Copilot, which share the same ~/.agents/skills dir and list them
// under those names) or OpenCode's flat custom commands (/director-complete).
// Applied ONLY to the protocol block Director authors — never to the digest,
// which must stay byte-for-byte the render output.
func commandNamesFor(s, flavor string) string {
	switch flavor {
	case "codex", "copilot":
		return strings.ReplaceAll(s, "/director:", "$director-")
	case "opencode":
		return strings.ReplaceAll(s, "/director:", "/director-")
	default:
		return s
	}
}

// startupBanner tells the model to surface a one-line Director acknowledgment as
// the first line of its first reply — a visible signal that the session rehydrated,
// since the injection is otherwise silent. The line is pre-computed here (workstream
// + open-item counts) so the model relays it rather than re-deriving the counts.
// It is placed right after the preamble (and the after-compaction steps, when
// present) so a harness persisted-output preview (head-anchored, ~2KB observed)
// still carries it: the banner must be printable BEFORE the full-file read the
// DELIVERY CHECK may demand.
//
// siblings > 0 appends the concurrent-session marker to the relayed line — the
// banner is the one line the HUMAN is guaranteed to see, so the checkout
// collision surfaces to them at the exact moment it becomes true.
func startupBanner(workstreamID string, proj render.Projection, siblings int) string {
	needYou := 0
	for _, o := range proj.OpenItems {
		if o.Risk == event.RiskEscalate {
			needYou++
		}
	}
	// workstreamID is the checkout default, read from a hand-editable file that is
	// only trimmed: a line break in it must not forge a line of the injection.
	banner := fmt.Sprintf("▸ Director: %s · %d open-item(s), %d need-you", render.NoControl(workstreamID), len(proj.OpenItems), needYou)
	// "other" is load-bearing: the banner counts SIBLINGS, self excluded.
	if siblings > 0 {
		banner += fmt.Sprintf(" · ⚠ %d other live session(s) on this checkout", siblings)
	}
	return "## Acknowledge on entry\nBegin your VERY FIRST reply to the human with this line verbatim (then answer normally), so they can see Director rehydrated:\n" + banner + "\n"
}

// concurrencyNote is the model-facing counterpart of the banner's ⚠ marker: it
// says what sharing a checkout with a live sibling session means for the working
// tree, the one thing a mid-turn sibling shares with this session for certain. It
// makes no claim about whose handoff is whose. Awareness only — Director never
// gates (§ non-goals: not a methodology).
func concurrencyNote(siblings int) string {
	return fmt.Sprintf("## Other sessions\n"+
		"%d other session(s) were active in this checkout in the last 4 hours (mid-turn, or a subagent of theirs): uncommitted changes here may be theirs.\n", siblings)
}

// resumeChoice is the routing block under the digest. It counts the project's
// live positions on EVERY workstream (not only the checkout default's) and names
// none of them as the reader's own: whether a session continues a position or
// starts new work is the session's call, made from its request, and the choice
// is only where to look and what to pass. It points INTO the digest (the
// positions are its `## handoffs` lines), so it must follow it, and it is empty
// when no workstream has a live position. D, the checkout default, appears only
// as the name that needs no --workstream flag.
//
// With one live position the block names it and the exact flags that continue
// it (--workstream only when its workstream is not D). With several it names the
// rule instead, since which one the reader continues cannot be told from here.
func resumeChoice(defaultWS string, proj render.Projection) string {
	positions, workstreams := 0, 0
	var onlyWS, onlyID string
	for ws, stack := range proj.ResumeHandoffs {
		if len(stack) == 0 {
			continue
		}
		workstreams++
		positions += len(stack)
		onlyWS, onlyID = ws, stack[0].ID
	}
	switch positions {
	case 0:
		return ""
	case 1:
		// The names come from the log (a schema-1 name is unchecked) and from a
		// hand-editable file: a line break in either must not forge a line of the
		// injection (render.NoControl). The raw names are compared, and only what is
		// printed is flattened, so a stored name equal to the default is still
		// recognized as it.
		flag := ""
		if onlyWS != defaultWS {
			flag = " `--workstream " + render.NoControl(onlyWS) + "`"
		}
		// The id comes from the log too, and is printed three times.
		id := render.NoControl(onlyID)
		return fmt.Sprintf("## Resume choice\nOne live position: [%s] %s. To continue it, read it in full (`director show %s`) and pass `--refs %s`%s. Other work starts its own workstream (`--workstream <name>` on every emit; default [%s]); a handoff retires only what `--refs` names, so this position stays live.\n",
			render.NoControl(onlyWS), id, id, id, flag, render.NoControl(defaultWS))
	}
	return fmt.Sprintf("## Resume choice\n%d live positions on %d workstream(s) under ## handoffs. Continue the workstream the request belongs to (ask the human if unclear): read its position in full, name it in `--refs`, and pass `--workstream <its name>` unless it is [%s]. Several under one name are parallel sessions, or an older one a later handoff left unnamed: replace only what you continue; if one looks covered by a later one, tell the human. Other work: its own `--workstream <name>` on every emit. A handoff retires only what `--refs` names; other positions stay live.\n",
		positions, workstreams, render.NoControl(defaultWS))
}

// charterExists reports whether the repo has been adopted — a non-empty CHARTER.md
// under its project dir. One of the two signals (with a non-empty LOG) that gate
// the emit-protocol injection to Director-managed repos.
func charterExists(hub, repoKey string) bool {
	info, err := os.Stat(filepath.Join(hub, "projects", repoKey, "CHARTER.md"))
	return err == nil && info.Size() > 0
}

// charterText returns the project's CHARTER.md (trimmed, and with control
// characters neutralised by render.NoControlLines), or a stable pre-adoption line when it is absent. Mirrors render.charterOutlook's graceful
// degrade (§5.4, §6): a project without a charter is the pre-adoption state, not
// an error.
func charterText(hub, repoKey string) string {
	path := filepath.Join(hub, "projects", repoKey, "CHARTER.md")
	data, err := os.ReadFile(path)
	if err != nil {
		return "(no charter yet — run `director adopt` to add one)\n"
	}
	text := strings.TrimRight(render.NoControlLines(string(data)), "\n")
	if strings.TrimSpace(text) == "" {
		return "(no charter yet — run `director adopt` to add one)\n"
	}
	return text + "\n"
}

// isThrowawaySession reports a session with no session_id (a real interactive
// session always carries one), so it doesn't register a fleet row for work that
// isn't a real workstream. The verdict keeps such a session out of fleet/
// (register and heartbeat) and skips the handoff nudge (posttooluse.go); it does
// NOT stop the SessionStart injection or the Stop guard. It is not the subagent
// test: a subagent is recognised by its agent_id and muted whole in Dispatch
// (muteReason), before any handler runs, so none reaches a handler. The one
// thing a subagent's PostToolUse does is the fleet-row refresh Dispatch runs for
// it (subagentRefreshesRow), which applies this check too. The complete opt-outs
// are those mutes and DIRECTOR_DISABLE.
func isThrowawaySession(in Input) bool {
	return strings.TrimSpace(in.SessionID) == ""
}
