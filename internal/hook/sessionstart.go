package hook

import (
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
)

// sessionstart.go is the read-side of Director's central thesis (§4.4): the
// SessionStart hook derives the workstream, registers/heartbeats it in the
// fleet, and injects the project's CHARTER plus the render digest as the
// session's AUTHORITATIVE current state. The framing is load-bearing: handed
// state without the "build on it, don't rebuild it" instruction, a model
// re-derives what it was already given and burns the very budget the injected
// digest was meant to save — "memory-zero behaviour despite perfect injection"
// (§14.2, §4.4). source=compact is handled identically: re-inject after an
// autocompaction so the resumed model is re-grounded.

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

// newerSchemaLead replaces groundTruthLead when the projection counts n > 0
// events written by a newer director (schema ≥3): the state below was folded by
// the nearest rules this build knows, so it is told plainly that it is not
// authoritative and the human is to upgrade.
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
	"- each natural boundary of work that will resume (sub-task done, switching focus, wrapping up mid-workstream): `director emit --type handoff --area <area> --refs <your-resume-point-ulid[,...]> - <<'DIRECTOR_EOF'` + task · next · hypotheses · dead ends (omit `--refs` when the ground truth shows no resume point for your workstream). Starting a task needs no event.\n" +
	"- an open-item you finished: `director resolve <ulid>` (there is no reopen)\n" +
	"The body is one line on stdin between the heredoc markers, never a double-quoted argument, never inside $( ), never drafted in a file first: terse, headline plus pointer (ULID, path, PR); a handoff's four parts joined with ` · `. Run an emit beside your next independent tool call rather than in a message of its own, several facts as parallel emits in one message; when no call is left, emit anyway as the turn's last call, since an extra message beats a lost fact. Never run it beside a call that removes the checkout or ends the session.\n" +
	"`--refs` has side effects. On a decision it supersedes the named decisions, any workstream's: ref the one you replace, amend or withdraw. On a handoff it supersedes the named same-workstream handoffs; a handoff without refs retires every older position of its workstream, a parallel session's included. On a note, `--refs` naming a handoff is refused (cite its ULID in the body instead); `--conclude <ulid>` concludes it and every older position of its workstream, which only `/director:complete` may do, and only on a live resume point; a note's refs on a decision retire nothing.\n" +
	"Entries below are capped headlines: `director show <ulid>` prints one in full. Pull an area's decisions before touching it.\n" +
	"At a workstream boundary, suggest `/director:handoff`: it checkpoints work that will resume (context filling up, session ending mid-task, a degraded session to reset); on a merged, clean worktree branch it runs `/director:complete` itself (also valid to run directly), before the branch or worktree is deleted. A finished one-shot task (a PR review, an investigation) takes a note, never a handoff: it plants a phantom resume point.\n"

// codexAddDirNote is the one line only a Codex session's protocol carries. The
// quoted-heredoc emit is a shell redirect, so Codex's execpolicy sees one opaque
// `bash -lc` script that no `director` prefix rule can match, and the hub sits
// outside workspace-write's writable roots: every emit escalates to an approval
// prompt. Outside the checkout an emit writes only the project's log dir (inside
// it, a checkout with no persisted identity also gets a .director/, writable under
// workspace-write anyway), so that is the one directory to grant (`codex
// --add-dir`). An execpolicy allow rule for director is the wrong fix: a matched
// allow runs the command OUTSIDE the sandbox, which let a read-only dispatched
// agent write the log. %s is the project dir, already
// shell-quoted (ShellSingleQuote) so a hub path with spaces or an apostrophe
// survives the shell it is pasted into.
const codexAddDirNote = "If `director emit` asks for approval, tell the human to relaunch Codex with `codex --add-dir %s` (the only dir outside the checkout an emit writes); never add an execpolicy allow rule for director.\n"

// ShellSingleQuote returns s as one POSIX shell word: wrapped in single quotes,
// with each embedded single quote written as close-quote, backslash-quote,
// reopen-quote. It is the one quoting rule for any path Director prints for a
// human to paste into a shell (the Codex --add-dir line here and in doctor).
func ShellSingleQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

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
	return p + fmt.Sprintf(codexAddDirNote, ShellSingleQuote(dir))
}

// handleSessionStart derives identity, refreshes the fleet row, and writes the
// Ground-Truth injection. It degrades gracefully at every step: a fleet write
// failure still injects context; an identity failure means there is nothing to
// ground, so it logs and injects nothing (the session still starts — never
// blocked). A muted session (a subagent, a Claude Code print-mode run) never
// reaches it: Dispatch decides that first (muteReason). A session with no id is
// filtered here so it doesn't pollute fleet/.
func handleSessionStart(in Input, out io.Writer, hub string) error {
	// Filter id-less sessions BEFORE any fleet write; see isThrowawaySession for
	// what the verdict does and does not gate.
	throwaway := isThrowawaySession(in)

	ws, err := identity.Resolve(in.CWD)
	if err != nil {
		// No identity means no project to ground against (cwd isn't a git repo,
		// or git is unavailable). Log and inject nothing: the session starts
		// without Director state rather than failing (§5.4 graceful degrade).
		logFailure(hub, EventSessionStart, in.SessionID, fmt.Sprintf("resolve workstream from %q: %v", in.CWD, err))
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

	// One resolution for both uses: the flavor picks the command namespace INSIDE
	// the block and the wire shape the block travels in.
	flavor := agentFlavor(in)
	ctx, err := buildGroundTruth(hub, ws.RepoKey, ws.ID, in.SessionID, sessionUUID(in), flavor)
	if err != nil {
		logFailure(hub, EventSessionStart, in.SessionID, fmt.Sprintf("build ground truth: %v", err))
		return nil
	}

	if err := writeSessionStartContext(out, ctx, flavor); err != nil {
		return fmt.Errorf("write session-start context: %w", err)
	}

	logSuccess(hub, EventSessionStart, in.SessionID,
		fmt.Sprintf("injected ground truth for %s (source=%s, throwaway=%t)", ws.RepoKey, in.Source, throwaway))
	return nil
}

// refreshFleet registers + heartbeats the workstream's row so a freshly-started
// (or resumed/compacted) session shows up live in the cockpit. Register is
// create-or-refresh, so calling it on every start — first run or resume — keeps
// one row current rather than spawning duplicates. The caller resolves uuid via
// sessionUUID so every surface keys the same row. cwd (the session's working dir)
// is stamped alongside the branch so liveness can check the branch still exists
// and self-clean a merged-away worktree (§5.5).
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
// One budget serves all four delivery flavors: Claude Code's cap is the only
// one MEASURED, so it sizes the constant; for codex/opencode/copilot (whose
// inline caps are unknown and presumably different) the same figure stands in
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
// byte-for-byte the `director render` / `--verify` output, so what the session
// is handed is exactly what the cockpit shows. Over injectionBudgetUnits it
// degrades down a deterministic ladder: first DigestCompact (older decisions
// collapse to a count+pointer line, the newest — anchored to this workstream's
// OLDEST surviving position, i.e. the ones no prior session of this workstream
// has seen — survive), then DigestCompactShort (every open-item headline also
// shortens, the same band still shown), then DigestCollapsedShort (the unseen
// band collapses too). A rung that would not change the digest is skipped.
// Open-items and handoff positions are never dropped, and a shortened
// open-item's full text is one `director show` away. Every rung is
// deliberately NOT the render output: the divergence is announced in the
// digest itself and health-logged. sessionID is only for health-logging a
// nudge/concurrency failure (both fail-open, never blocking the injection);
// uuid is this session's fleet-row key, used to exclude its own row from the
// concurrent-session count. flavor switches the protocol/nudge command names
// to the starting agent's namespace (see commandNamesFor) and, on Codex, adds
// the protocol's add-dir line (see protocolFor).
func buildGroundTruth(hub, repoKey, workstreamID, sessionID, uuid, flavor string) (string, error) {
	store := event.NewStore(hub, repoKey)
	events, err := store.ReadAll()
	if err != nil {
		return "", fmt.Errorf("read log: %w", err)
	}
	proj := render.Fold(events)

	// Managed = a CHARTER exists or the LOG already has events. The write-side
	// protocol and nudges are injected only then, so they never nag in an
	// unrelated repo when the hooks are installed user-level.
	managed := charterExists(hub, repoKey) || len(events) > 0

	// Compute the managed-only blocks once, outside the assembler: closeOutNudge
	// reads the fleet and health-logs its own failure, so a budget re-assembly
	// must not run it twice.
	var protocol, nudge, banner, concurrent, resume string
	if managed {
		protocol = protocolFor(hub, repoKey, flavor)
		n, err := closeOutNudge(hub, repoKey, workstreamID, proj, time.Now().UTC())
		if err != nil {
			// Fail open: the nudge is advisory — a fleet read problem must never
			// cost the session its Ground Truth. Log it and inject without.
			logFailure(hub, EventSessionStart, sessionID, fmt.Sprintf("close-out nudge: %v", err))
		} else if n != "" {
			nudge = commandNamesFor(n, flavor)
		}
		// Sibling sessions live on this same workstream (same checkout). "Live"
		// is a row with a heartbeat younger than the idle TTL — but note what a
		// row's lifetime actually is: PostToolUse heartbeats materialize it,
		// every allowed Stop archives it per turn (stop.go), and SessionEnd reaps
		// it when the session exits (sessionend.go), including an /exit with zero
		// turns. So a live row means a sibling is MID-TURN right now, or was
		// killed ungracefully within the TTL. A sibling sitting at its prompt
		// between turns has no row and is NOT detected — the signal is honest but
		// narrow. Fail open like the nudge: a fleet read problem costs the hint,
		// never the Ground Truth.
		siblings := 0
		if uuids, err := fleet.LiveSessions(hub, workstreamID, time.Now().UTC(), render.IdleAfter); err != nil {
			logFailure(hub, EventSessionStart, sessionID, fmt.Sprintf("concurrent-session check: %v", err))
		} else {
			for _, u := range uuids {
				if u != uuid {
					siblings++
				}
			}
		}
		banner = startupBanner(workstreamID, proj, siblings)
		if siblings > 0 {
			concurrent = concurrencyNote(siblings, workstreamID)
		}
		resume = resumePoint(workstreamID, proj)
	}

	// Assembly order is survival order: any truncation (harness demotion, a
	// human skimming) eats the tail first, so the blocks a session cannot
	// work without ride highest — preamble+contract, then the acknowledgment
	// banner (needed for the FIRST LINE of the first reply, so it must sit in
	// the head a persisted-output preview keeps — tail placement made the
	// banner conditional on the model completing the file read, observed live
	// 2026-07-04), then the write-side protocol, then identity (CHARTER), then
	// the digest, whose own sections put deferrable decision rationale last.
	// The resume-point anchor rides after the digest because it points INTO it
	// ("the handoff labeled [...] above").
	preamble := groundTruthPreamble
	if proj.NewerSchema > 0 {
		preamble = newerSchemaLead(proj.NewerSchema) + groundTruthDeliveryCheck
	}
	assemble := func(digest string) string {
		var b strings.Builder
		b.WriteString(preamble)
		b.WriteString("\n\n")
		if managed {
			b.WriteString(banner)
			b.WriteString("\n")
			// The concurrency note rides high (right after the banner) because it
			// changes how the model must read everything below it — the resume
			// point and this checkout's uncommitted state may be a sibling's.
			if concurrent != "" {
				b.WriteString(concurrent)
				b.WriteString("\n")
			}
			b.WriteString(protocol)
			b.WriteString("\n")
		}
		b.WriteString("## CHARTER\n")
		b.WriteString(charterText(hub, repoKey))
		b.WriteString("\n")
		// The digest already carries its own "# director render — <key>" heading
		// and fixed-order sections, so it is appended verbatim under the
		// Ground-Truth frame — in the normal (under-budget) case, byte-for-byte
		// the render output.
		b.WriteString(digest)
		if managed {
			// Resume before nudge: within the tail, survival order still applies —
			// the resume anchor is session-critical while the close-out nudge is
			// advisory and grows a line per gone sibling.
			if resume != "" {
				b.WriteString("\n")
				b.WriteString(resume)
			}
			if nudge != "" {
				b.WriteString("\n")
				b.WriteString(nudge)
			}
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
		// The OLDEST surviving position anchors the band: with parallel
		// sessions the stack holds several un-consolidated positions, and the
		// decisions unseen by THIS session are the ones after the earliest of
		// them — anchoring on the newest would elide what the author of an
		// older position never saw.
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
			// open-set, or a deep resume stack of un-consolidated parallel
			// positions) overflows as readily as the fixed blocks (an oversized
			// CHARTER), and misattributing it sends the human to the wrong place.
			digestUnits := utf16Units(current)
			detail += fmt.Sprintf(" — STILL over budget after every rung: the digest (open-items, handoffs) is %d units, the rest of the payload (CHARTER, protocol, banner, resume point, nudge) %d; if the digest dominates groom the log (%s), otherwise trim the CHARTER (open-items and handoff positions are never dropped)", digestUnits, utf16Units(ctx)-digestUnits, groom)
		} else {
			detail += fmt.Sprintf("; groom the log (%s)", groom)
		}
		logFailure(hub, EventSessionStart, sessionID, detail)
	}

	return ctx, nil
}

// isCodexTranscript reports whether a hook payload's transcript_path identifies
// a Codex session: Codex rollouts live under a .codex directory with a
// `rollout-` basename, neither of which a Claude Code transcript carries.
// Best-effort by design — a wrong guess costs only a command name the human can
// map (/director:complete vs $director-complete), never state — and an empty
// path (payload without one) reads as Claude Code. The path is normalized to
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
// (see internal/install/copilot.go).
const hookAgentEnv = "DIRECTOR_HOOK_AGENT"

// agentFlavor resolves which agent this hook is running under — the namespace
// for the injected protocol/nudge blocks AND the output dialect. Priority: an
// adapter that fabricates its own payloads (the OpenCode plugin) names itself in
// the `agent` field; then the DIRECTOR_HOOK_AGENT env channel the install writes
// into the command string; then Codex, detected from the transcript path; and
// everything else reads as Claude Code — the same best-effort stance as
// isCodexTranscript (a wrong guess on the namespace costs only a command name
// the human can map, never state).
func agentFlavor(in Input) string {
	if in.Agent != "" {
		return in.Agent
	}
	if v := strings.TrimSpace(os.Getenv(hookAgentEnv)); v != "" {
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
// Applied ONLY to the protocol and nudge blocks Director authors — never to the
// digest, which must stay byte-for-byte the render output.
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

// closeOutNudge surfaces dead SIBLING workstreams of this repo — branch gone,
// open-items still attached — as a pre-computed /director:complete suggestion.
// This is the "later session" surface for the branch-gone signal: a session's
// own branch ref survives while its worktree lives (git refuses to delete a
// checked-out branch), so gone always identifies a sibling, never the current
// workstream. Gating, all required: state gone, same repo (another project's
// corpses are noise here), not the current workstream, and ≥1 open item owned
// by it (a zero-loop gone row keeps its status remedy but earns no model nudge
// — nudge signal-to-noise is the scarce resource). No once-marker: the
// condition self-clears when /director:complete archives the rows. proj is the
// repo fold the caller already performed — counting from it avoids a second
// log read.
func closeOutNudge(hub, repoKey, currentWS string, proj render.Projection, now time.Time) (string, error) {
	// The branch check spawns a git subprocess per row; short-circuit it for
	// other repos' rows (the RepoKey gate below discards them regardless of
	// derived state) so SessionStart latency scales with THIS repo's rows, not
	// the whole fleet's.
	branchAlive := func(r fleet.Row) bool {
		if r.RepoKey != repoKey {
			return true
		}
		return fleet.BranchAlive(r)
	}
	live, _, err := fleet.List(hub, now, render.IdleAfter, render.DormantAfter, branchAlive)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	for _, l := range live {
		if l.State != fleet.StateGone || l.RepoKey != repoKey || l.Workstream == currentWS {
			continue
		}
		open := 0
		for _, o := range proj.OpenItems {
			if o.Workstream == l.Workstream {
				open++
			}
		}
		if open == 0 {
			continue
		}
		if b.Len() == 0 {
			b.WriteString("## Close-out pending\n")
		}
		fmt.Fprintf(&b, "Sibling workstream %s looks complete — its branch is gone and it still owns %d open item(s). Suggest `/director:complete %s` to the human; do not resolve its items outside that flow.\n",
			l.Workstream, open, l.Workstream)
	}
	return b.String(), nil
}

// startupBanner tells the model to surface a one-line Director acknowledgment as
// the first line of its first reply — a visible signal that the session rehydrated,
// since the injection is otherwise silent. The line is pre-computed here (workstream
// + open-item counts) so the model relays it rather than re-deriving the counts.
// It is placed immediately after the preamble so a harness persisted-output
// preview (head-anchored, ~2KB observed) still carries it: the banner must be
// printable BEFORE the full-file read the DELIVERY CHECK may demand.
//
// siblings > 0 appends the concurrent-session marker to the relayed line — the
// banner is the one line the HUMAN is guaranteed to see, so the checkout
// collision surfaces to them at the exact moment it becomes true, not only in
// the cockpit.
func startupBanner(workstreamID string, proj render.Projection, siblings int) string {
	needYou := 0
	for _, o := range proj.OpenItems {
		if o.Risk == event.RiskEscalate {
			needYou++
		}
	}
	banner := fmt.Sprintf("▸ Director: %s · %d open-item(s), %d need-you", workstreamID, len(proj.OpenItems), needYou)
	// "other" is load-bearing: the banner counts SIBLINGS (self excluded), while
	// the cockpit's ×N counts every fresh row — the same collision reads "1
	// other" here and "×2" there, and the wording must make both frames legible.
	if siblings > 0 {
		banner += fmt.Sprintf(" · ⚠ %d other live session(s) on this checkout", siblings)
	}
	return "## Acknowledge on entry\nBegin your VERY FIRST reply to the human with this line verbatim (then answer normally), so they can see Director rehydrated:\n" + banner + "\n"
}

// concurrencyNote is the model-facing counterpart of the banner's ⚠ marker: it
// spells out what sharing a checkout with a live sibling session means for how
// the rest of the injected block must be read. Awareness only — Director nudges
// toward the worktree convention, it never gates (§ non-goals: not a methodology).
func concurrencyNote(siblings int, workstreamID string) string {
	return fmt.Sprintf("## Concurrent sessions on this checkout\n"+
		"%d other live session(s) are working this same checkout right now, under the same workstream id [%s]. "+
		"Their handoffs interleave with yours — the resume point below may be a sibling's position, not yours — and uncommitted changes in this tree may be theirs; verify before building on either. "+
		"If the parallel work is more than a quick exchange, suggest a separate worktree to the human.\n", siblings, workstreamID)
}

// resumePoint names THIS workstream's own surviving handoff(s) as the resume
// anchor. Several workstreams can share one repo log, so the digest's handoffs
// section lists each one's positions — without this, the model must guess which
// are its continuation. Kept separate from startupBanner (which rides the
// payload head) because it references the digest above it and so must follow it.
//
// A stack deeper than one means parallel sessions of this workstream handed off
// without seeing each other (§16): neither position supersedes the other, so the
// resuming session is told to take their UNION and to consolidate them with an
// explicit --refs on its own next handoff — otherwise a ref-less handoff would
// retire a position it never read. Other workstreams' positions keep the
// single-survivor wording's "for awareness only" framing.
func resumePoint(workstreamID string, proj render.Projection) string {
	stack := proj.ResumeHandoffs[workstreamID]
	if len(stack) == 0 {
		return ""
	}
	if len(stack) > 1 {
		return fmt.Sprintf("## Resume point\nYOUR workstream [%s] has %d un-consolidated positions in the digest above — parallel sessions ended without seeing each other. Read ALL of them, treat their union as your last position, and consolidate: your next handoff must pass --refs naming each of their ULIDs. The other handoffs in the digest are sibling workstreams' positions, for awareness only.\n", workstreamID, len(stack))
	}
	return "## Resume point\nThe handoff labeled [" + workstreamID + "] in the digest above is YOUR last position — resume from it; the other handoffs are sibling workstreams' positions, for awareness only.\n"
}

// charterExists reports whether the repo has been adopted — a non-empty CHARTER.md
// under its project dir. One of the two signals (with a non-empty LOG) that gate
// the emit-protocol injection to Director-managed repos.
func charterExists(hub, repoKey string) bool {
	info, err := os.Stat(filepath.Join(hub, "projects", repoKey, "CHARTER.md"))
	return err == nil && info.Size() > 0
}

// charterText returns the project's CHARTER.md verbatim (trimmed), or a stable
// pre-adoption line when it is absent. Mirrors render.charterOutlook's graceful
// degrade (§5.4, §6): a project without a charter is the pre-adoption state, not
// an error.
func charterText(hub, repoKey string) string {
	path := filepath.Join(hub, "projects", repoKey, "CHARTER.md")
	data, err := os.ReadFile(path)
	if err != nil {
		return "(no charter yet — run `director adopt` to add one)\n"
	}
	text := strings.TrimRight(string(data), "\n")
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
// (muteReason), before any handler runs, so none reaches this. The complete
// opt-outs are those mutes and DIRECTOR_DISABLE.
func isThrowawaySession(in Input) bool {
	return strings.TrimSpace(in.SessionID) == ""
}
