# Director workstream identity: implementation spec

Status: shipped in v1.24.0 (`f9a6519`, 2026-11-30). Sections marked (Deferred, §0.1) are the design for a later release; §10 is the build record; line references are to `colinsurprenant/director` main `b41c438`, the commit the design started from. Written 2026-11-13; every harness question was settled and folded in on 2026-11-24 (§9.7). This document stands alone: a reader needs only it and the repository. Evidence drawn from the maintainer's own logs, hook logs and transcripts is described generically; the raw sources are not published. Harness observations made for this design are stated once, in §9.7.1, with the date, the harness version and how they were obtained; the captures stay private (§10, WO3, item 1). The scope of v1.24.0 was cut to the core of the design on 2026-11-26: §0.1 states what is built, what is deferred and what is dropped, and overrides the sections below it.

Tags: **R** read (file:line, URL, command, or a dated harness observation), **D** derived (the inference is stated), **U** unverified (a canary or a check is named). A bare `file:line` cite is R: it was opened at `b41c438`. Confidence is high unless marked.

## 0. Summary

The design in one paragraph:
- A **workstream** is the existing `workstream` field, decided once at write time.
- A handoff continues the workstream of the positions its `--refs` names. A root handoff, and every other event, takes `--workstream <name>`, or else the checkout default.
- From `schema_version: 2`, retirement is exact:
  - a handoff retires exactly the same-workstream positions it names;
  - a note retires exactly the handoffs its refs name (only `--conclude` can produce that shape);
  - nothing sweeps.
- v1 events fold as they do today, and their sweep marks never reach v2 positions.
- (Deferred, §0.1) Sessions exist only in machine-local files that the fold never reads. They hold presence, the receipt generation and, on Codex only, a mute marker. Read receipts feed a pre-append warning.
- Forced consolidation, "YOUR position" wording, the close-out nudge and the handoff auto-route are all removed. The fleet verbs are retired but still answer: `register`, `heartbeat` and `done` are stubs and `status` is an alias of `brief` (§4.7). The stubs, the alias and the fleet rows stay until the deferred removals (§0.1). (Amended 2026-12-24: v1.25.0 removed the stubs and the alias; the fleet rows stay.)

**Design decisions and their reasons** (each is settled):
1. **No `concludes` field.** An era-2 note ref that names a handoff is an exact conclusion, because the CLI refuses every other note-ref-to-handoff shape (emit.go:439-450) and a note ref to an id the log does not hold (§4.1). The schema change is the version bump alone.
   - **One trap survives the missing field:** the era split now lives inside one refs list. A single lowest-note map would still let a lower v2 note hide a higher v1 note's pair from the high-water mark. F14 pins this (§3.3, D).
   - **One cost of the missing field** is stated in §2 ("What the missing field costs").
2. (Deferred, §0.1) **The receipt reset uses a session-wide generation, not truncation.** A receipt counts only if it was written at or after the session's latest context generation, in every project at once. This removes the cross-project leak and the truncate races. The generation lives in an append-only file whose value is a maximum, so it cannot move backwards. A context reset that could not be recorded makes the generation unknown, and an unknown generation is never positive evidence (§5.2).
3. (Deferred, §0.1) **Liveness is the record file's mtime, refreshed with `os.Chtimes`.** Only a non-Codex cwd change rewrites the record, behind a re-check. The re-check narrows the window in which a delayed touch can overwrite a newer start's record; it does not close it. What is left is a stale location that the next cwd change repairs (§5.2).
4. **Mutes are positive signals only** (§5.4):
   - A Claude Code print-mode run (`claude -p`) is muted. Two variables in the hook process's own environment decide, at every hook, and nothing is stored: `CLAUDE_CODE_SESSION_ATTENDED=0` and `CLAUDE_CODE_ENTRYPOINT=sdk-cli`. Either one absent or different means unmuted.
   - (Deferred, §0.1) A Codex headless `startup`, and a Codex `fork` whose own rollout says exec, are muted and write a positive `<sid>.muted` marker. Only Codex writes or reads that marker.
   - (Deferred, §0.1) At a Codex `compact` the marker decides. "Neither file" means unmuted, and an unreadable rollout never erases an established marker.
   - (Deferred, §0.1) A Codex `resume` or `clear` never creates a mute. With an established marker it unmutes only when the rollout proves the id is the session's own; otherwise the marker stands.
   - (Deferred, §0.1) Codex subagent starts are recognized from two positive rollout signals and write nothing. A marker keyed by the parent's id would mute the parent.
   - A Codex child's tool hooks carry `agent_id`, so `subagent()` mutes them like every other harness's (§5.4).
   - There is no force-on override.
5. **A root handoff gets no pre-append warning.** The echo states, after the append, how many other positions stay live. A v2 root loses nothing, and a warning or a correction recipe on every root would contradict "starting your own workstream is safe".
6. **No per-consumer newer-schema labels in `show`, `open-items` and `brief`.** Kept: the fold count, the SessionStart preamble, the render line, the JSON field, doctor, and the fail-closed writes. Reason: schema 3 does not exist, and those surfaces are the ones that present state as authoritative.
7. (Deferred, §0.1) **Touch cwd tracking is kept,** because presence must report the checkout a session is really working in. It is simplified per item 3.
8. **No length cap on names;** only the charset.
9. **Writes that can retire also include decisions with `--refs`, `resolve` and `promote`.** All of them read the log and fail closed when it is unreadable or holds a newer schema.
10. **No text names a downstream tool.** Launcher muting is generic. Nothing here depends on any change outside this repo.
11. (Deferred, §0.1) **The session-name hint** marks the live workstream whose name equals the session's own name (§5.5). It never suggests creating one. It is designed for Claude Code only.
12. **Harness questions are answered before the code that depends on them is written.** The canary work order (§10, WO3) runs every open harness question that needs no new Director binary, and folds each answer into this document before the work order that depends on it is dispatched: the hooks work order, or the docs work order for a row that only changes documentation. All of them were answered and folded in on 2026-11-24 (§9.7.1, §10 step 3).

## 0.1 Scope of v1.24.0 (amended 2026-11-26)

The maintainer cut this release to the core of the design on 2026-11-26. **This section overrides everything below it.** The full design as it stood before the cut is this document at commit `ed4c069`. The deferred parts keep their sections here, marked, as the design for a later release.

**Built in v1.24.0:**
- The schema read side and the era-gated fold (§2, §3), and the read verbs and doctor checks that go with them (§4.3 to §4.8), except what those sections mark as deferred.
- The emit write path and the stamp flip (§4.1, §4.2), with the newer-schema and note-ref refusals.
- Every text that states write semantics (§6.1 to §6.7).
- Two stateless hook mutes: a subagent, and a Claude Code print-mode run (§5.4). Nothing is stored. A subagent's PostToolUse on Claude Code and Codex still refreshes its parent's fleet row, and does nothing else (§5.4).
- Three changes to the SessionStart payload (§5.5): the resume-point block becomes the choice block; the newer-schema preamble; and the close-out nudge is removed, with the concurrency note reworded (see "What the cut forces").
- Docs, the upgrade guide and the release notes (§6.8, §8).

**Deferred to a later release.** Each of these is machine-local and never folded, so adding it later needs no schema change and no second upgrade ceremony:
- Session files (§5.2), with the touch, the ended marker and the presence counts.
- Read receipts (§5.3), the pre-append unread line and the receipt-ordered remedies.
- The Codex mute marker and its rules (§5.4). Every headless Codex run is muted only by its launcher.
- The rest of the SessionStart payload: the banner suffix and the other-sessions note built from session files, the session-name hint, the size line.
- The OpenCode plugin changes (§5.9).
- The removals (§7). The fleet package stays, and the hooks keep writing and archiving fleet rows as they do at `b41c438`, except that a muted hook (§5.4) writes and archives no row (a subagent's PostToolUse on Claude Code and Codex alone refreshes its parent's row), and `adopt` writes none (WO2). `register`, `heartbeat` and `done` are already stubs, and `status` is already an alias of `brief` (WO2). (Amended 2026-12-24: v1.25.0 removed these four verbs. The rest of §7 is still deferred.)

**Dropped:**
- The `DIRECTOR_DISABLE` refusals in the CLI. `DIRECTOR_DISABLE` stays hooks-only, as at `b41c438`.
- `TestNoRetiredVocabulary`. One search for the retired phrases at the release candidate replaces it (§10, ship sequence).
- `hack/replay/payload.sh` and gate G1 (§9.6). One by-hand comparison at the release candidate replaces them (§10, ship sequence).

**Why:** the deferred mechanisms support the design without being it. None answers a measured loss (R5 says "detect before preventing"), and together they held most of the per-harness code and all of the new on-disk state.

**What the cut forces.** Two places where a kept part depended on a deferred one:
1. **The close-out nudge goes now, and the concurrency note is reworded.** `done` is a stub since WO2 and the close-out text of §6.5 has no archive step, so nothing archives the fleet row of a sibling session that died mid-turn and whose worktree was then removed. Its row reads "gone" at any age, and `closeOutNudge` (sessionstart.go:500-536) would repeat at every session start for as long as that checkout default owns one open item. The nudge also counts only items on the row's checkout default, so it misses a named workstream. The concurrency note's "may be a sibling's position, not yours" contradicts the choice block, which names no workstream as the reader's own. The note becomes: `## Other sessions\nN other session(s) were active in this checkout in the last 4 hours (mid-turn, or a subagent of theirs): uncommitted changes here may be theirs.\n`
2. **The guards' remedy order is the no-receipt order** (§4.1 rule 4: drop-and-cite first), because no harness has read evidence in this release.

**What the release gives up, stated once:**
- R5's detection half is carried by the ceremony alone (read in full, the echo). The warning comes with §5.3.
- Presence stays today's mid-turn note.
- R7's "Director also mutes on positive dispatch signals" covers two signals: a subagent and a Claude Code print-mode run.
- A subagent is not silent to the fleet: on Claude Code and Codex its tool calls still mark the parent session as active in that checkout, for up to 4 hours after the last one (§5.4). Director injects nothing into a subagent and runs no guard or nudge for it.
- I7's DISABLE clause does not reach the CLI.
- I9 applies when §5.3 ships.

**How to read the rest.** A section, bullet, test case or table entry marked `(Deferred, §0.1)` is not built in v1.24.0. Where a kept section depended on a deferred or dropped mechanism, its text was edited in place on 2026-11-26.

## 1. Scope

### 1.1 Requirements (generic)
- **R1. Serve these workflows now:**
  - solo work in the main checkout;
  - parallel worktree bursts;
  - task worktrees driven by a build tool;
  - several long-running sessions sharing one checkout;
  - quick main-checkout sessions alongside them;
  - Claude Code (CC), Codex, OpenCode and Copilot CLI;
  - dispatched or headless agents.

  The design must not rule out more machines later: a git-synced hub where the fold is the merge.
- **R2.** Director models no roles, assignment or routing. It models only the fact that several sessions work on one project at once. A session's line of work is identity, never dispatch.
- **R3.** Several resume points can be live in one project, even in one checkout. Each is named by its session, and Director stores the name without interpreting it. When several are live, a new session is offered the choice.
- **R4.** Two sessions on one workstream both remain visible to the next session. There is no forced merge.
- **R5.** A handoff replaces a position whole. Policy: detect before preventing. This release detects through the ceremony (read in full, the echo); read receipts (§5.3, deferred) add a warning later; a gate comes only if measured loss persists.
- **R6.** Close-out is explicit: the finishing session, or a later close-out by name.
- **R7.** Launchers mute the agents they dispatch with `DIRECTOR_DISABLE`. Director also mutes on positive dispatch signals. Everything else is best effort.
  - **Accepted exception:** interactive OpenCode 2 sessions and interactive Codex sessions attached to a shared service cannot be muted per session: each service runs its hooks in its own environment, never the client's (O-CX11). Revisit when either harness exposes per-session control.
  - **Not recognized, so muted only by the launcher:** Claude Code background, daemon and separate-process teammate sessions, sessions hosted by an Agent SDK application, every headless Codex run (`codex exec`, `exec fork`, `exec resume`), and Codex threads another tool starts through the Codex app-server (§5.4).

### 1.2 Non-goals
- No shipped workstream names, role taxonomy or role migration plan.
- No session routing state, and no forced consolidation.
- No new event kind and no new event field.
- No dependency on any downstream tool. The spec stands alone.
- Out of scope, with pointers only (§11(b)): the open-items injection collapse, the Codex `additionalContextLimit`, the main-checkout repo-key lookup, read receipts and the session-name hint (deferred).

### 1.3 Invariants
- **I1 Exact retirement:** a v2 event retires exactly the handoffs it names: a handoff, same-workstream refs below its own id; a note, its handoff refs on any workstream.
- **I2 Legacy identity:** a v1-only log produces a byte-identical Projection, JSON and manifest. The digest changes in one line (the stack marker, §4.6). The brief changes in three (header, stack marker, age line, §4.5). §9.5 lists these as the only permitted deltas.
- **I3 Era isolation:** the v1 implicit and high-water marks never retire a v2 position. No unnamed v2 position is ever retired.
- **I4 Fold purity:** stored fields only. Session files are never folded.
- **I5 Place-independence:** cwd supplies the project and the fallback name, and decides only whether `--workstream` must be stated.
- **I6 Names:** the charset is enforced at the CLI and in Validate.
- **I7 Muted means silent, by kind:**
  - **DISABLE:** every hook no-ops (no injection, no fleet row, no emit guard). The CLI is unaffected.
  - **Hook-inferred** (a subagent, a Claude Code print-mode run; OpenCode children are skipped by the plugin): no injection, no fleet row written, heartbeated or archived, and no PostToolUse, Stop or SessionEnd effect. The one write is the `muted:` health line. One exception: a subagent's PostToolUse on Claude Code and Codex refreshes its parent's fleet row (§5.4), so the parent counts as active in that checkout for up to 4 hours after the subagent's last tool call; it injects, guards and nudges nothing. The CLI cannot see these mutes, so a muted session can still run every `director` command.
  - **Stated limit:** Codex subagent tool hooks carry the parent's session id and an `agent_id` (O-CX9), so `subagent()` mutes them. On a Codex version whose subagent payloads carry no `agent_id` (not observed, §5.4), they would count as the parent's; they would heartbeat the parent's fleet row, as a subagent's calls with an `agent_id` do, and also run the parent's nudges and counter.
- **I8 No forced merge.**
- **I9 Receipts are advisory:** losing them costs a warning, never a write (applies when §5.3 ships).

## 2. Event model and schema (internal/event)

**Constants** (event.go:14-16):
- New `const SchemaV1 = 1` and `const SchemaV2 = 2`.
- `SchemaVersion` stays the writer's stamp (write.go:79, :146 and :272). It equals `SchemaV1` until the cutover commit (§10, the cutover step), which sets it to `SchemaV2`. Nothing else in that line of code changes.
- Every hand-built test fixture that stamps `event.SchemaVersion` (bare `SchemaVersion` inside package event) moves to `SchemaV1`. R grep, 13 files: fold_test 52, render_test 33, json_test 26, show_test 9, status_test 7, openitems_test 5, brief_test 3, store_test 3, emit_test 2 (its third, :983, is the expectation for an event the writer stamped and stays on `SchemaVersion`), projection_json_test 2, event_test 1 (:27), lifecycle_agreement_test 1. The thirteenth, write_test.go:44-45, asserts the writer's own stamp and stays on `SchemaVersion`.
- event_test.go:95 expects version 2 to be refused. It becomes 3, with a case for 0.

**Era** (pure function of one event, new `event.Era(e) int`):
- era 1 when `schema_version ≤ 1` (absent decodes to 0);
- era 2 when it equals 2;
- "newer" when it is 3 or more. Newer events fold by era-2 rules and are counted (§3.4). That holds only for a line that still parses: a later schema may add fields, it must never change the type of an existing field, and `schema_version` stays a JSON integer. Any value but a JSON integer or null fails the read of the whole log loudly and is not skipped, and a null reads as an absent field does, as schema 1 ("Additive-only schema", docs/architecture/08-crosscutting-concepts.md).

**Validate** (event.go:87-173):
- The `:88-90` check becomes: the version must be 1 or 2. Append only ever validates (store.go:63-65), and reads never validate (event.go:181-189, store.go:226).
- New: when the version is 2, `Workstream` must match `^[A-Za-z0-9._-]+$` and must not be `.` or `..`. There is no length bound, because derived names are unbounded (repokey.go:137-156, workstream.go:93-97).
- v1 workstreams are not charset-checked.
- New, on every version: an `Area` that holds a control or line-breaking character is refused (§4.1, the details fixed after the text).
- No other change: the `Event` struct (event.go:69-82) and `EmitParams` (write.go:57-64) are unchanged.

**New helper:** `id.Time(ulid) (time.Time, error)` in internal/id (the package has only `New` and `Parse` today, id.go:26, :42). It returns an error for an id that does not parse. Reads never validate ids, so every caller states what it does with the error: the brief age line skips that position (§4.5), the close-out window skips that id when it picks its start (§4.4), and doctor's late-write check skips that event (§4.8).

**What the missing field costs.** A note's ref is typed by what the log holds, not by what the writer meant. Three consequences:
- The CLI closes the write-time hole on notes: a note's `--refs` naming an id this project's log does not hold is refused (§4.1). Without that, a cross-link written today would become a conclusion the day a merged log delivers that id as a handoff. Cross-project note links therefore move to the note's body.
- A merged or hand-written log can still hold the shape. The fold then treats it as a named conclusion (§3.1, F21). That is exact retirement by I1, and it is the accepted price of a schema change that is the version number alone.
- The same late-arrival effect exists on handoffs and is kept there on purpose: a handoff may carry a ref to an id the log does not hold (an unresolved cross-link, §4.1), and if that id later arrives as a same-workstream handoff below it, the handoff retires it. That is named retirement too; the pre-append report flags the unresolved ref when it is written (§4.1).

**Version skew (docs state this verbatim, §8):**
- **Guaranteed:** a v2 position leaves the canonical view only when an event names it.
- **Not guaranteed:**
  - Unmigrated v1 positions keep today's exposure to stale writers.
  - An old binary's own view is wrong. It folds v2 roots as implicit sweeps and v2 conclusions as high-water marks, and its own schema-1 sweeps reach v2 positions (fold.go:313-335, :373). It injects that view as authoritative (sessionstart.go:40), which breaks the promise that sentence makes.
- **Remedy:** upgrade every binary `director doctor` lists. On a synced hub, run one version everywhere.

## 3. Fold (internal/render/fold.go)

### 3.1 Rules
```
H = handoff ids (an id is a handoff if any line with it is one, as today: fold.go:267-268)
ws(h) = h.workstream;  era(e) as in §2;  "v2-like" = era ≠ 1
S  = {(r,b): b handoff, r ∈ b.refs, r ∈ H, ws(r)=ws(b), r < b.id}        both eras (fold.go:317-326, unchanged)
C1 = {(r,n): n note, era(n)=1,  r ∈ n.refs, r ∈ H}                        v1 conclusions (fold.go:269-297)
C2 = {(r,n): n note, era(n)≠1,  r ∈ n.refs, r ∈ H}                        exact conclusions
M1[w] = max{t : (t,n) ∈ C1, ws(t)=w}                                      v1 high-water, any-era target
I1[w] = max{b.id : b handoff, era(b)=1, ws(b)=w, b has no S-qualifying ref}   v1 implicit mark
live(h) ⇔ h ∉ targets(S) ∧ ( era(h)≠1 ? h ∉ targets(C1 ∪ C2)
                                         : ( h ∉ targets(C2) ∧ h > M1[ws(h)] ∧ h ≥ I1[ws(h)] ) )
```
- An era-1 handoff has no per-id C1 term: a v1 note reaches it only through M1, which is per workstream, as at fold.go:373. When ids are distinct, a v1 note naming an era-1 h already puts h ≤ M1[ws(h)], so the two forms agree. They differ only when one id is reused across workstreams: a per-id C1 term would retire the line on the workstream the note did not conclude, which today's fold keeps live (§3.5). Decided 2026-11-15 in the WO1 review.
- An era-2 handoff is never implicit. One with no S-qualifying ref is a **root** and retires nothing.
- A predecessor need not be live. `r < b.id` holds in both eras, so a ref above the handoff is inert.
- **Currently unresolved:** refs naming an unknown id or a non-handoff retire nothing for now. S and C are recomputed over the whole set, so an id that later arrives (a merged log) and qualifies is retired then. That is named retirement, so I3 holds. The CLI writes this shape only on handoffs (an unresolved cross-link in `--refs`, §4.1); on notes it refuses it.
- **Unsupported:** one handoff id on two lines of the same workstream with different eras. The fold can then keep one line live while `Retired` names the id, and `LifecycleOf` (lifecycle.go:67-71), which looks a line up by id, reports the retired line as resumable. The CLI never writes this shape (every emit mints a fresh ULID, and a duplicate line from a merged log is identical, so it has one era). Decided 2026-11-15 in the WO1 review; no code handles it.

### 3.2 Attribution (`Retired[h]`, lowest ULID wins via `retire`, fold.go:82-90)
- **Every handoff:**
  - S-by(h), the lowest b with (h,b) ∈ S, verb `superseded`;
  - Note-by(h), verb `concluded`: when era(h)≠1, the lowest note of any era naming h; when era(h)=1, the lowest era-≠1 note naming h (a v1 note acts on an era-1 handoff only through the M1 path below, never lower in a distinct-id log; see §3.5).
- **Only when era(h) = 1:**
  - the M1 note, when h ≤ M1[ws(h)]: the lowest n with (t,n) ∈ C1, ws(t) = ws(h), t ≥ h, verb `concluded`;
  - the I1 handoff, when h < I1[ws(h)]: the lowest era-1 implicit id above h (`nextImplicit`, fold.go:126-137), verb `superseded`.
- `ConcludedHandoffs` is the C1 ∪ C2 targets and `SupersededHandoffs` is the S targets. Both meanings are unchanged (fold.go:33-48).

### 3.3 Implementation notes (both are real traps)
1. **Two first-seen note maps, one per era.** Keep the lowest era-1 note per ref (for the M1 pairs and `concludedBy`) and, separately, the lowest era-≠1 note per ref (Note-by of an era-1 handoff). The lowest note of any era, Note-by of an era-≠1 handoff, is the smaller of the two. Today's single `noteRefs` (fold.go:243, :269-275) feeding `concluded`, `maxConcluded` and `conclusions` (:281-297) would let a lower v2 note hide a higher v1 note's pair. F14 pins this.
2. **Era-gated Pass 2** (fold.go:372-386):
   - Today the survival test at :373 is `ev.ID > maxConcluded[ws] && supersededHandoff[ev.ID] == "" && ev.ID >= maxImplicit[ws]`. A direct conclusion has no term of its own there: it rides on the high-water term.
   - The new test has three parts, and all three are needed: `h` is in no note's direct target set (C1 ∪ C2 when era(h)≠1, C2 when era(h)=1, per §3.1); `h` is in no S pair; and `era(h)≠1 ||` (`h > M1[ws]` and `h ≥ I1[ws]`). Gating only the M1 and I1 terms by era, without the first part, would leave a v2 handoff that a note concluded live (F4, F8 and F16 catch it).
   - The `retire` calls at :378-380 (M1) and :384-386 (I1) are guarded by era(h)=1.
   - New: a `retire(..., Note-by, concluded)` call for any handoff in its direct target set (as above). Today that attribution rides on the M1 path. LifecycleOf errors on an off-stack event with no entry (lifecycle.go:81-85), so every off-stack v2 handoff must get one.
   - `implicit[ws]` and `maxImplicit` (:311-336) collect era-1 handoffs only.

### 3.4 Projection additions
- `NewerSchema int`: the count of events whose era is "newer".

It does not appear in the manifest. JSON gets `newer_schema_events` with `omitempty` (§4.6). There is no `Newest` field: the brief age line takes its reference time from `render.LastID(events)` (fold.go:398-406), which it already has in hand (brief.go:79-83).

### 3.5 Legacy identity (D)
With era-1 events only, S, C1, M1 and I1 are exactly fold.go:245-336, survival is exactly :373, including for an id reused across workstreams (which is why §3.1 gives an era-1 handoff no per-id C1 term), and attribution is unchanged (an era-1 handoff has no Note-by candidate without an era-≠1 note, so only the S, M1 and I1 paths attribute, as today). Today's `nextImplicit` steps past one equal id, so an id carried by two implicit era-1 lines on one workstream is retired By itself; legacy identity keeps that. Independent re-derivations with script mirrors of the fold agreed on every available real log (all schema 1) and on generated mixed-era sets. None of them ran the Go fold. §9.1 (P1) and §9.5 gate the implementation.

### 3.6 Fold fixtures
Notation: `x²` is v2 and `x¹` is v1; every fixture is on workstream `w` unless stated. Every fixture is also run over all permutations (F11), except F27 and F28: a reused id keeps its input order through the stable sort, as today, so each permutation is compared with the oracle for that same order.

| # | Shape | Expected |
|---|---|---|
| F1 | A², B² roots | live {A,B} |
| F2 | P²; A² refs P; B² refs P | live {A,B}; By(P)=min(A,B), superseded |
| F3 | P²; A² refs P; later B² refs P | A, B live (P was already retired); By(P)=A |
| F4 | X²<Y²<Z²; note N² refs Y | live {X,Z}; By(Y)=N, concluded |
| F5 | note N² refs a decision and an open-item | nothing retired |
| F6 | H² on w1; K² on w2 refs H | H live; K is a root |
| F7 | A¹, B² root, then C¹ ref-less | A retired (By C, superseded); B, C live |
| F8 | A¹<G²<H²; note N¹ refs H | H and A retired (By N, concluded); G live |
| F9 | A¹<H²; K¹ refs H | H retired By K; A live (explicit ref suppresses implicit) |
| F10 | P² with id above C², C² refs P | P live; C a root |
| F11 | permutation invariance, distinct ids | identical Projection |
| F12 | `schema_version` absent / 0 / 3 | absent and 0 fold as v1; 3 folds as v2, NewerSchema=1 |
| F13 | Validate | 1 and 2 accepted, 0 and 3 refused; v2 `.`, `..`, `a b` refused; 200-char valid name accepted; v1 not charset-checked |
| F14 | R¹<s¹<t¹<N2²<N1¹; s refs R; t refs R; N2 refs t; N1 refs t | By(t)=N2, concluded; M1=t through N1, so s retires By N1, concluded; By(R)=s, superseded; nothing live. A single-note-map fold loses the (t,N1) pair and leaves s live |
| F15 | A¹; B¹ ref-less; C¹ refs B | A By B (implicit mark set by a superseded B); live {C} |
| F16 | R¹; A¹ refs R; B¹ refs R; N² refs A | A retired; B live |
| F17 | G²<A¹; N¹ refs A | A retired; G live (M1 never reaches v2) |
| F18 | H² on w2; K¹ on w1 refs H | H live; K implicit on w1, sweeps v1 only |
| F19 | v1 position retired by S, by a note and by implicit at once | By = lowest of the three |
| F20 | self ref; ref to a higher id | nothing retired |
| F21 | N² refs unknown U; later handoff U arrives (U<N irrelevant) | before: nothing retired; after: U retired, By N. A merged or hand-written log only: emit refuses to write this note (§4.1) |
| F22 | P² on w; X¹ on w ref-less, P<X, concluded by note N¹; Q² refs P; N<Q | P retired By Q, superseded. Unguarded Pass 2 would say X, superseded (the era-1 implicit mark), or N if X carried a qualifying ref |
| F23 | R¹; A¹ and A′¹ refs R; B² refs A | live {A′,B}; By(A)=B |
| F24 | F23's setup, except that B² is ref-less (a root) | live {A,A′,B} |
| F25 | A¹, B¹ live on D (explicit stack); C² root on `lineC`; C′² on `lineC` refs C | live {A,B,C′}; By(C)=C′ |
| F26 | A²; X³ ref-less | both live; NewerSchema=1 |
| F27 | X¹ on `a`; X¹ again (same id) on `b`; N¹ refs X | Fold deep-equals the b41c438 fold: X on `a` stays live (a per-id C1 term would retire it) |
| F28 | F27's setup plus M² refs X | X live on neither workstream, with a Retired entry |

A property test beside P1 clones one to three handoffs onto another workstream under the same id; on the era-1 lines it asserts identity with the b41c438 fold, and on the whole log agreement with `bruteForceFold`.

F14 check (D, from §3.1-3.2): S = {(R,s),(R,t)}; C1 = {(t,N1)}; C2 = {(t,N2)}; M1[w] = t; I1[w] = R. s is era 1 and s < M1, so it is off the stack, and its only attribution is the M1 note N1. With one first-seen map, t maps to N2 (era 2), no C1 pair exists, M1 is unset, and s survives.

## 4. CLI

### 4.1 emit (cmd/director/emit.go)

**New flag:** `--workstream <name>` (a `onceValue`, like `--refs`; its repeat error is `--workstream given twice`, without the "pass one comma-separated list" remedy that `onceValue` prints today, emit.go:471-474). The flag help at :30-31 is rewritten:
- `--refs`: "comma-separated ULIDs this event references. On a handoff: the position(s) it replaces, all of one workstream. On a decision: the decisions it supersedes. A note's refs may not name a handoff, or an id this log does not hold."
- `--conclude`: "note only: handoff ULIDs this note concludes (each a live position); it retires exactly those."
- `--workstream`: "the workstream this event belongs to (default: this checkout's). Required on a handoff whose --refs belong to another workstream."

**Order of operations:**
1. Parse flags (existing code, :21-96).
   - `--workstream` must match the charset; otherwise exit 2: `emit: invalid --workstream "<W>": a workstream name uses only [A-Za-z0-9._-] and is not "." or ".."`.
   - `--workstream` passed but empty (an unset shell variable) exits 2: `emit: --workstream needs a name`. Detection is by `fs.Visit`, as `--conclude` does today (:73-77).
   - `--refs` passed but yielding no id (empty, or only commas and spaces) exits 2 on every event type: `emit: --refs needs at least one ULID`.
   - A non-bool flag whose value (any of its occurrences, not only the last) is one of the command's own flags (`--refs`, `-refs`, `--refs=x`), or `-`, `--`, `-h`, `-help` or `--help`, exits 2 with nothing written or printed beyond the error: `emit: --<flag> is missing its value: found "<value>", which is a flag, not a value (an empty shell variable lets the next argument take its place)`. `--workstream $W --refs P -` with W empty and unquoted used to make `--refs` the workstream. No other leading dash is refused, because a derived default can begin with one. The same check runs in `open-items` (`--workstream`, `--closeout`), `render --project`, `show --project`, `brief --project` and `install`/`uninstall --settings`, with their own command name as the prefix.
   - A stdin body is read up to the cap plus 4096 bytes plus one. An input that reaches that limit exits 2 (`emit: stdin exceeds <N> bytes: a body is capped at <cap> bytes, with at most 4096 bytes of whitespace around it`). Otherwise it is trimmed, and a trimmed body above the cap exits 2 (`emit: stdin body exceeds <cap> bytes`). A body is never cut: one at the cap after trimming is accepted whole, whatever whitespace surrounds it within the room.
   - The event the flags and body would make is validated on a probe with a placeholder id and workstream (`event.CheckEmitParams`, which runs `Validate`). A failure is misuse and exits 2 with one prefix, `emit: event: ...`: an unknown `--type`, `--risk` on a note or a handoff, a bad `--risk` value, an `--area` with a control or line-breaking character, an oversize positional body. The failures `event.PrepareEmit` and `event.CommitEmit` can still report are the system's and exit 1, each under the prefix of the layer that failed: `emit: mint id: ...` when no id could be minted, `emit: event: ...` when a routed workstream name does not validate (for example `emit: event: invalid workstream ...`), and `emit: store: ...` when the log cannot be written. Neither function adds a verb prefix of its own.
2. `resolveContext()` gives the hub, D (`ws.ID`) and the project.
3. Read the log per the matrix below.
4. **Newer-schema fail-closed** (exit 1, log unchanged) for the fail-closed rows: `emit: refused, nothing written: this project's log holds N event(s) from a newer director (schema ≥3); upgrade director before any write that replaces, concludes, supersedes, resolves or promotes.`
5. Derive the workstream and run the handoff guards (below). A note runs `vetNoteRefs` with the two changes listed under "Other text and removals".
   - When the event would carry D and D is not a valid name (a character outside the charset, or `.` or `..`), exit 1: `emit: this checkout's default workstream id "<D>" (from .director/workstream-id) is not a valid workstream name (only [A-Za-z0-9._-], and not "." or ".."); pass --workstream <name>, or fix that file`. The check sits here because only the derivation says whether the event carries D.
6. Build and validate the event (`event.PrepareEmit`); a failure prints only its error, exit 1 (what the probe in step 1 could not catch).
7. Pre-append report (stderr).
8. Append (`event.CommitEmit`).
9. stdout ULID, the echo, then the health-log records: the report lines, the notices and the skew warning. Each record's detail is the line followed by ` [project=<repo-key> id=<ULID of the new event>]`, so a count of the records splits by project and traces to the event; `ParseHealthLine` returns it whole and doctor, which reads only SessionStart records, never sees it.

**Log-read matrix:**

| Write | Reads the log | Unreadable log | Newer schema present |
|---|---|---|---|
| handoff with `--refs` | yes | exit 1, nothing written | exit 1 |
| handoff without `--refs` | best effort | append; `ℹ this project's log could not be read (<err>); the handoff was appended without checks.` | append; `⚠ this project's log holds N event(s) from a newer director (schema ≥3); upgrade director.` |
| note with `--refs` or `--conclude` | yes (vetNoteRefs) | exit 1 (existing text, :386) | exit 1 |
| decision with `--refs` | yes (new) | exit 1: `emit: refused, nothing written: cannot read this project's log to check a decision's --refs (<err>); fix what the read error reports, or drop --refs and cite the ULIDs in the body.` | exit 1 |
| decision, open-item, or note without refs | no | n/a | n/a |

Handoff with refs, unreadable log: `emit: refused, nothing written: cannot read this project's log to check --refs (<err>). If this is the first handoff of new work, drop --refs and cite those ULIDs in the body; to replace a position, your own earlier handoff on this line included, fix what the read error reports first.`

A decision with refs fails closed on an unreadable log for the same reason `resolve` and `promote` already do (write.go:116-119, :203-206): the write supersedes, and nothing can check what it names. The comment at store.go:75-79, which promises emission on a read-broken log "except for a note carrying refs", is updated to list all three exceptions (§7).

**Workstream derivation:**
- **Handoff with R = ∅:** a root on W, else D.
- **Decision, open-item, note:** W, else D; refs play no part.
- **Resolve and promote markers:** D, as today (write.go:110, :176).
- **Handoff with R ≠ ∅:**
  - P = the elements of R that are handoffs in this log, and X = R \ P.
  - Exit 2 on each refusal; the log stays byte-identical.
  - `<L>`, `<D>` and `<W>` are printed at any length, through `render.NoControl` (a control or line-breaking character becomes a space).

1. **P = ∅:**
   `emit: refused, nothing written: --refs names no handoff in this project's log (<ids>). If you meant a position, fix --refs; only the first handoff of new work omits --refs, citing those ULIDs in the body.`
2. **P spans more than one workstream:**
   ```
   emit: refused, nothing written: --refs names positions of several workstreams ([<A>] <ULIDs>; [<B>] <ULIDs>); a handoff replaces positions of one workstream only.
   - A position you only started from is not replaced: drop it from --refs and cite its ULID in the body. Keep the refs of the workstream this handoff continues, with --workstream <that name> unless it is [<D>].
   - Only if this body carries the whole content of every listed position: emit it with --workstream <name>, naming in --refs your own earlier handoff there, if you have one (otherwise no --refs), then retire the listed positions you wrote (ask the human before concluding one another session wrote) with: director emit --type note --workstream <name> --conclude <their live ULIDs> -
   ```
3. **L = P's workstream. W given and W ≠ L.**
   ```
   emit: refused, nothing written: --refs names position(s) of [<L>] (<ULIDs>), but --workstream is [<W>]; a handoff replaces positions only on their own workstream.
   - If you meant a position of [<W>], fix --refs. Live on [<W>]: <ULIDs, or "none">.
   - To move this work to [<W>]: read each position in full (director show <ULID>), emit this body with --workstream <W>, naming in --refs your own earlier handoff there, if you have one (otherwise no --refs), then conclude the moved positions you wrote (ask the human before concluding one another session wrote): director emit --type note --workstream <W> --conclude <their live ULIDs> -
   ```
4. **W absent and L ≠ D (the foreign-workstream guard).** First line: `emit: refused, nothing written: --refs names position(s) of [<L>] (<ULIDs>), not this checkout's default [<D>].`
   - The remedies:
     ```
     - If you only started from them: drop them from --refs and cite their ULIDs in the body; the handoff then lands on [<D>] (or --workstream <name>), naming in --refs only your own earlier handoff there, if any.
     - If this handoff replaces them: read each in full first (director show <ULID>), then re-run with --workstream <L>.
     ```
5. **Otherwise** (W = L, or W absent and L = D): stored on L. X stays in refs.

**Why the guard is a gate, and its remedy order:**
- A lone foreign ref silently retires another workstream's position. That breaks an invariant, and Director's stated stance is to be fierce about invariants while nudging rather than gating the path (README.md:114, docs/why-director.md:44-55). Refusing a write that would break one is on the invariant side of that line.
- vetNoteRefs is the precedent (emit.go:375-451).
- Agents take the first remedy offered (emit.go:446-448). Without evidence of a read, the remedy that retires nothing leads.

**Pre-append report** (stderr; never blocks; printed before the append, and health-logged (best effort) only after the append succeeded, with event `emit`, the CLI health-line rule below). Every line `emit` prints about a handoff or a concluding note is in one of two classes, and its wording fits its class. A line printed before the append states only a fact about the log as it was read and what naming that ref does or does not retire; it never says that anything was kept, stored, written or appended, nor what will be live afterwards, so it is true whether the append then succeeds or fails. A line printed after the append succeeded (the echo, the notices, the skew warning) states what was written, and claims that a position is live, or stays live, only when it reads that from the fold of the log including the new event, never by assumption. A new line is put in its class before it is worded.
- **replaced**, per element of P that is no longer live:
  - if Retired[p].By is a live handoff Q that is not itself in P: `ℹ <ULID> was already replaced by <Q>, which is live in the log as read; naming it retires nothing more.` The line states that Q is live in the log as read and what naming the ref does, and nothing about what this handoff does to Q. A Q that is in P is retired by this handoff, or sits above it under clock skew, so the next form is used for it, which claims neither fate.
  - otherwise: `ℹ <ULID> is no longer live (<verb> by <By>); naming it retires nothing more.`
- **unresolved**, per element of X that is not in the log: `ℹ <ULID> is not in this project's log; in --refs it is an unresolved cross-link and retires nothing in this log as read.` X elements that are known non-handoffs print nothing (ordinary cross-links).

**Echo** (stderr, after the stdout ULID):
- Line 1: `→ <repo-key> · <ws>`, plus ` (checkout default: <D>)` when ws ≠ D. This replaces :135.
- Line 2, handoffs only. It carries the new handoff's own ULID; its presence is how the ceremony tells that a schema-2 binary wrote the handoff (§6.4). Let P↓ be the elements of P below the minted id, and R the elements of P↓ that were live in the fold of the log as read before the append (the fold the pre-append report reads). R is what this handoff retired. R is not derived from the fold of the log including the new event: that fold credits a retirement to the lowest id that names a position, so under clock skew (a note or handoff that sorts above the new id already retired the position) it credits the position to the new id, and the line would claim a retirement that had already happened.
  - R is not empty: `handoff <ULID>: replaces <ULIDs of R>`;
  - R is empty and P↓ is not (every parent below the minted id was no longer live in the log as read): `handoff <ULID>: replaces nothing live`, followed by `; N other live position(s) on [<ws>] stay live` when N > 0, N read as for the root line from the fold including the new event, and without that tail when the best-effort fold failed;
  - P↓ is empty and no other position is live on its workstream, or the best-effort fold failed: `handoff <ULID>: root`;
  - P↓ is empty beside N > 0 live positions on its workstream: `handoff <ULID>: root; N other live position(s) on [<ws>] stay live`.

  P↓ is empty for a handoff without `--refs`, and also when every parent sorts above the minted id (the clock-skew case below). The fold treats both the same way: a v2 handoff with no qualifying ref is a root (§3.1). So the line is never `replaces` followed by an empty list. The second form is the stale session: it named a position that another handoff (or a note) had already retired, so it retired nothing, and the line says so instead of claiming a replacement. The line carries the count of the other live positions on the workstream when there are any (a handoff that replaced the parent is usually one, so the line of work then holds more than one live position); when a note had concluded the parent and nothing else is live, the new handoff stands alone and the line is the bare `replaces nothing live`.
- Line 2, note with `--conclude`: `concludes <ULIDs>`.
- Clock skew, per element of P above the minted id: `⚠ <ULID> sorts after this handoff (clock moved back?), so this handoff does not retire it.` It adds `; it is live in the log now` before the full stop only when the fold of the log including the new event (read after the append) shows the position live. A parent that was already concluded or superseded gets no liveness claim, and neither does any parent when that log cannot be read.

The root line and the `replaces nothing live` line state a fact and offer no recipe. A recipe there would put a sibling's ULID into the next `--refs` of exactly the session that just did the safe thing. The correction path for a root, or a `replaces nothing live`, that should have been a continuation lives in the ceremony text (§6.4), where it is conditional.

**Other text and removals:**
- **`vetNoteRefs`:**
  - :435 becomes `--conclude id %s is not a live position (already concluded or replaced); list live positions with director render, or emit the note without --conclude if this close-out already ran`.
  - :449 becomes `a note's --refs cannot name a handoff (%s): on a note, naming a handoff concludes it. To cross-link, drop it from --refs and cite its ULID in the note's body. To conclude it on purpose (a close-out, or a deliberate move), use --conclude <ULID>: it retires exactly the positions it names; conclude only a position you wrote, and ask the human before concluding one another session wrote`. Today's sentence that `--conclude` is "solely the /director:complete close-out" and "retires every older position" goes: the guard texts above prescribe `--conclude` for a move.
  - **New refusal** (exit 2, log byte-identical), after the handoff check: `a note's --refs names id(s) this project's log does not hold (%s): if such an id later arrives as a handoff (a merged log), this note would conclude it. Cite them in the note's body instead`. Today such a ref passes as an ordinary cross-link (:365-366, :439-444).
  - The comments at :355-374 and :412-417 stop teaching the high-water mark.
- **Kept:** the `--conclude` merge into refs (:110-115). It is the stored shape of a conclusion.
- **Removed:** :147-272 (`warnHandoff*`, `handoffRecovery`, `warnHandoffRefs`) and :274-353 (`confirmNoteConcluded`).
- **CLI health lines are silent on failure.** The hook helpers print to stderr when the health log cannot be written (health.go:76-86). The CLI must not: it uses a best-effort append that never prints. No health line is written before the append succeeds.

**Details fixed on 2026-11-26** (the text above left them open): ULIDs in a message are listed ascending, joined with `, `; the workstreams of guard 2 are listed by name; `emit` runs the invalid-default check after the guards, and `resolve` and `promote` run it right after `resolveContext`; the newer-schema check comes right after the log is read. In the remedy lines, `<their live ULIDs>` is printed as that literal placeholder and never filled in: a filled-in list would put a destructive command one paste away. **Accepted limit:** a schema-1 workstream whose name is outside the charset (possible only through a hand-edited `.director/workstream-id`) cannot be named with `--workstream`, so its positions cannot be continued by name; a note on another workstream can still conclude them (I1). **Fixed on 2026-11-28:** the matrix's "appended without checks" notice prints, and is health-logged, only after the append succeeds, so it is never shown for an append that failed. `event.Emit` is `event.PrepareEmit` followed by `event.CommitEmit`, so that the report can sit between validation and the append. **Added in the release-candidate review of 2026-11-29:** on every event type, `Validate` refuses an `--area` that holds a control or line-breaking character (`event.IsControlRune`: whatever `unicode.IsControl` accepts, plus U+2028 and U+2029). `emit` then exits 2 and writes nothing. The area is printed in brackets on the digest's decision lines, so a line break in it could forge a whole line of what later sessions are handed. A log can still hold such an area, written by another tool, so the renderers turn each of these characters into a space (`render.NoControl`).

### 4.2 resolve, promote (resolve.go, promote.go, event/write.go)
- `event.Resolve` and `event.Promote` already read the log (write.go:116-119, :203-206). Each adds a check: if any event has era "newer", return a typed error, `*event.NewerSchemaError{N int}`, whose `Is` method matches the sentinel `event.ErrNewerSchema`. The CLI takes N from the error (one read, no second pass) and exits 1 with `<verb>: refused, nothing written: this project's log holds N event(s) from a newer director (schema ≥3); upgrade director.`
- Both markers carry D (write.go:110, :176). When D is not a valid name (a character outside the charset, or `.` or `..`), the CLI exits 1 before the write with `<verb>: this checkout's default workstream id "<D>" (from .director/workstream-id) is not a valid workstream name (only [A-Za-z0-9._-], and not "." or ".."); fix that file`, not a raw Validate error.

### 4.3 show (show.go)
- **JSON:** unchanged. There is no new field, because there is no new Event field.
- The header line (`<ULID> <type>`, :96) and the `workstream:` line that always follows it (:107) are a contract for the deferred receipt hook (§5.3); C29 pins both (built).

### 4.4 open-items (projection.go:166-196, render/openitems.go)
The verb has one flag today, `--workstream` (projection.go:175). It gains two, and the three are mutually exclusive.

- **`--workstream <ws>`** is kept, and with no flag at all the default stays D. The value is a literal name: `.` has no special meaning here.
- **New `--all`** (boolean): every open item in the project, `<ULID> [<tag>] [risk:escalate] <body>`, in ULID order.
- **New `--closeout <T>`** (below). **`--closeout .` means D:** it resolves to this checkout's default. `.` can never be a v2 workstream name (§2), and a derived name always has the form `<repo>-<branch>-<shortid>` (workstream.go:93-97). The `--closeout` header prints the resolved name, so this is also how a human reads the checkout default by name: the banner prints it too.
- **Combinations and empty values** (exit 2, nothing printed on stdout):
  - more than one of the three flags: `open-items: --workstream, --all and --closeout cannot be combined`;
  - `--closeout` passed with an empty value (an unset shell variable; detected with `fs.Visit`, as emit does for `--conclude`, emit.go:73-77): `open-items: --closeout needs a workstream name ("." means this checkout's default)`;
  - `--workstream` passed with an empty value: `open-items: --workstream needs a name`. Today an empty value silently falls back to D (projection.go:184-187).
- A name that holds no event is not an error on either flag: the listing is `(none)`, and `--closeout` reports no window.

**`--closeout <T>`:** one read of the raw events and one fold (`former(T)` and t0 range over every event, and the Projection drops resolved items and superseded decisions: fold.go:341-357), then:
  ```
  former(T): F := {T}; repeat until no change:
               for each note n with era(n)≠1, n.workstream ∈ F and n.workstream ≠ D,
                 for each r ∈ n.refs with r ∈ H: F := F ∪ {ws(r)}.
             former(T) := F \ {T}
  t0 := lowest ULID that id.Time accepts, among events whose workstream is T or any name in former(T);
        none ⇒ no window
  Fo := former(T) \ {D}        (D = cwd's checkout default. D is excluded from the display classes only:
                                it still counts for t0)
  candidates (open items o, o.workstream ∉ {T, D}):
    class F: o.workstream ∈ Fo (any age)
    class W: o.workstream ∉ Fo and o.ID ≥ t0        (plain string comparison, as the fold compares ids)
  quotas: F up to 10, W up to 10; unused quota of one class passes to the other; total ≤ 20
  selection within a class: highest ULID first
  ```
  Output:
  ```
  ## open items on [<T>]
  <OpenItemsFor(T) lines: full one-line bodies, ULID order>   or (none)
  ## possibly related (not on [<T>]): former names <[F1], [F2] … | none>; other workstreams' items since <t0 YYYY-MM-DD | (no window: [<T>] has no dated event)>
  <ULID> [<tag>] [risk:escalate] <headline ≤160 runes>
  (+K more possibly related item(s): director open-items --all)           when K candidates were not listed
  (N open item(s) on this checkout's default [<D>], not listed: director open-items --workstream <D>)   when D≠T and N>0
  ```
  - **Print order and tie-breaks:**
    - the header lists the names in Fo in ascending byte order, at most five, then ` (+K more)`;
    - item lines: every selected class-F line first, then every selected class-W line; inside a class, highest ULID first (ULIDs are unique, so there is no tie);
    - the default-count line is last.
  - The related section prints `(none)` when it has no item lines and no count lines.
  - **Bound:** the own section is unbounded (the target's own backlog, as today). The related section is at most 23 lines: 1 header, 20 items, 1 overflow line, 1 default-count line. There is no character bound, because names are unbounded (§2).
  - **A note tagged D is never followed.** A line that moved off the checkout default has D among its former names, which is what brings D's start into t0. But D is shared: a D-tagged conclusion of some unrelated workstream (a close-out run from the main checkout without `--workstream`, which is what an older installed copy of the close-out command writes, internal/install/commands/complete.md:29) would otherwise make that workstream a former name of every line that ever moved off D. So D joins F and is not expanded. With T = D the set is empty and the window does the work: D's first event is old, so class W already covers the other workstreams' items, under its quota.
  - **An id that does not parse is skipped when t0 is chosen.** Reads never validate ids (§2), and a malformed id that happened to sort lowest would otherwise open the window at the beginning of time. When no event of T or its former names has a parseable id there is no window: class W is empty and the header says so.
  - **Depends on the checkout:** D is the cwd's default (I5). Run from another checkout, a shared main default is an ordinary former name: it enters class F under its quota and its notes are followed, so the over-expansion described above can appear there. It is bounded by the class quota and the five-name header, and the items are only "possibly related". C19 has that case.
  - **Why the window is kept:** it is what reaches open items left on tags that never held a handoff, by listing other workstreams' items since the line's earliest name began. With D removed before t0 is computed, a line moved off the checkout default would lose exactly those items (D, simulated on a real multi-line log: 0 related items listed instead of 2).

### 4.5 brief (render/brief.go)
- **Header** (:55): `# director brief — all projects`.
- **Stack marker** (:101-103): `(N parallel positions on this workstream)`.
- **Age line**, after a project's positions when K > 0:
  `(K position(s) on [<ws>], [<ws>] … have not moved for 30+ days while this project kept working; if finished, close each with the director close-out command, naming the workstream; the command's spelling depends on the harness)`
  - The command is named without a spelling because the harnesses install it under different ones: `/director:complete` in Claude Code, `$director-complete` in Codex and Copilot, `/director-complete` in OpenCode (internal/install/render.go:58, :71), and the brief's text is never rewritten per harness (sessionstart.go `commandNamesFor` rewrites only the protocol block). The `done` stub below uses the same wording.
  - A position is counted when `id.Time(render.LastID(events)) − id.Time(position) ≥ 30 days`. It is a pure function of the log, keeping brief's determinism (brief.go:27-29).
  - A position whose id does not parse is skipped, without a warning. When the newest id itself does not parse, there is no age line. A fixture pins both.
  - The workstream names print in ascending byte order.
  - The constant is `render.StaleAfter = 30 * 24h`.
- `--project` exists already (projection.go:135). handoff.md switches to it (§6.4). Its flag help says "default: whole fleet" and becomes "default: every project"; the comment at projection.go:129-131 loses "fleet altitude".

### 4.6 render (render/render.go, render/json.go)
- **Digest:** when `proj.NewerSchema > 0`, the line after the heading (:118) is `⚠ N event(s) from a newer director (schema ≥3): this view is approximate; upgrade director.` With N = 0 the digest is unchanged.
- **Stack marker** (:147-149): `  (N parallel positions on this workstream)`.
- **JSON:** `JSONProjection` (json.go:42-48) gains `NewerSchemaEvents int \`json:"newer_schema_events,omitempty"\``. The envelope `schema_version` is not bumped (an additive field).
- The manifest is unchanged.

### 4.7 status and deprecated verbs (main.go, projection.go, fleetcmd.go, adopt)
- **`status`** (main.go:81-82; body projection.go:108-127) is an alias of `brief`. It prints one line to stderr, `director status is deprecated and now runs director brief (per project: director render)`, then behaves exactly as `director brief` with the same arguments: same stdout, same exit code, `--project` included. The cockpit body (`runStatus`) is gone. `render.Status` stays in status.go, called by no verb, until the deferred removals (§0.1).
- **`register` and `heartbeat`** (main.go:71-74): stderr `director <verb> is retired: session presence is automatic now; nothing to do`, exit 0, nothing written.
- **`done`** (main.go:75-76): stderr `director done is retired: close out a finished workstream with the director close-out command, naming the workstream; the command's spelling depends on the harness`, exit 0.
- All four are removed one release later.
- **Usage text** (main.go:109-148): drop the `status` line (:123) and the fleet-lifecycle block (:129-133). The other projection lines (:120-122, :124-127) stay. `open-items` gains `--all` and `--closeout <ws>`; `emit` gains `--workstream`; `adopt` loses "+ fleet row" (:135).
- **`adopt`:** internal/adopt/adopt.go:90-98 stops writing a fleet row. Comments to update: :2-4, :55, :62-63 and cmd/director/adopt.go:15.

### 4.8 doctor (doctorcmd.go:218 `diagnose`)
New checks, appended before `hubCheck` (:258). Doctor has three levels, OK, warn and fail (:32-34); only a fail makes the report unhealthy (:260-262).
**Reading rules** (amended in the WO2 review): doctor stats every file before opening it and refuses a non-regular one with a warn row naming the path; every read is bounded (the plugin 1 MiB, an installed copy its expected length plus one byte, the health log a 4 MiB tail); project logs go through `event.Store.ScanTolerant`, which uses the store's scanner, keeps no events, counts unparseable lines and keeps the evidence read before an over-limit line or a read error; absence is decided by the store's ancestor-walking rule (`event.PathTrulyAbsent`), never by the leaf alone; a directory or stat error makes the affected check report itself incomplete, never empty. Install and uninstall keep their own full-read plugin presence check, unchanged from b41c438.
1. **binaries.** Candidates: every `director` executable on each PATH dir, the shim fallback (`binPath`, :89), and `DIRECTOR_BIN` from the environment and from settings.json (:172-187). Each runs `<bin> version` with a 2 s timeout, and `director vX.Y.Z` is parsed. A candidate reached through the working directory (a relative or empty PATH entry, a `~` entry bash would not expand to an absolute directory, or a relative `DIRECTOR_BIN`) is never run: warn `<path> was not run: it is reached through <via>, resolved against doctor's working directory <wd>, so its version is unknown`. A leading `~` expands as bash does, from `$HOME` or the user database. An absolute spelling of the same file is probed. The version probe and the PATH directory list are fields of `doctorInputs`, injected as `opencodeVersion` is (:94; nil skips the check). `doctorInputsFromEnv` (:139-213) fills both from package-level function variables, and the two fixtures whose tests reach it, directly or through `runDoctor`, replace those variables with stubs for the test (`doctorEnvFixture`, doctorcmd_test.go:1300-1318, and the inline setup at :1175-1189), the way `installGOOS` is swapped today (:1010-1012). Both fixtures point the shim fallback at the Go test binary (doctorcmd_test.go:28-33) and inherit the developer's PATH: no test may execute either.
   - `dev` (main.go:20), a Go pseudo-version (`vX.Y.Z-0.<timestamp>-<hash>`), a build carrying `+dirty` or other VCS-derived build metadata (a plain `go build` in a checkout reports one, main.go:39-52), unparseable output or a timeout: warn `<path> reports "<out>": compatibility unverified (dev build, unparseable, or no answer in 2 s)`. An explicit prerelease (`v1.24.0-rc.N`) compares by its X.Y.Z, so a release candidate of `firstSchemaV2Release` counts as current. (Amended in the WO2 review: an unstamped branch build otherwise compared as v1.23.0 and failed against itself.)
   - Older than `firstSchemaV2Release` (the constant `"v1.24.0"`) and the hub holds any v2 event: **fail** `<path> is <v>, older than <first>, and this hub holds schema-2 events: that binary misreads them (see "What an old binary sees"); upgrade or remove it`.
   - Older, no v2 event seen, and the scan of the logs incomplete (`projects/` could not be listed, a project could not be statted, or a log could not be opened or read; a log with unparseable lines was still read, so it does not count): **fail** `<path> is <v>, older than <first>, and this hub may hold schema-2 events doctor could not read: that binary misreads them (see "What an old binary sees"); upgrade or remove it, and fix what the log lines rows below name so doctor can read every log`. The affected check reports itself incomplete, never empty (the reading rule above): an unread log may hold schema-2 events, so it is not evidence that none exist. Upgrading or removing the binary clears this row even when the unreadable log is out of the user's hands; the log lines rows print after the binaries rows and name what to fix.
   - Older, no v2 event, and every log read: warn `... it will misread schema-2 events once they are written; upgrade it`.
2. **late schema-1 writes, recent ones only.** Per project log, v1 events whose ULID sorts above that log's first v2 event **and** whose `id.Time` is within the last 14 days of the wall clock (the window is [now−14 d, now]; a future-dated id is not recent): warn `late schema-1 write(s) in <project> in the last 14 days: <up to 5 ids>[ (+K more)]: a stale director binary or an old copy of the protocol wrote here after this project's first schema-2 event; check the binaries above and run director install again with the targets you wired (--all only if you wired all four)`.
   - The log is append-only, so without the recency bound one stale write would warn forever. With it the warning clears 14 days after the last stale write.
   - An event whose id does not parse is skipped.
   - Doctor may read the clock: it is a diagnostic, not a projection.
3. **copies.** Every installed command, skill, plugin and shim present on disk is compared byte-for-byte with what this binary's install writer renders. The writers are refactored to render bytes:
   - CC commands as-is;
   - Codex skills via the `$director-` rewrite (codex.go:235) and `withSkillName` (codex.go:236);
   - OpenCode commands via the `/director-` rewrite (opencode.go:255);
   - the plugin via the bin placeholder (opencode.go:225);
   - every shim.

   A mismatch warns `stale copy: <path> differs from what this binary installs; run director install again with the targets you wired (--all only if you wired all four)`. The check is kept because a stale installed command is the one upgrade failure the binary cannot see from the log: the session follows old ceremony text through a new binary. An unreadable plugin path is not reported here; the opencode hooks row reports it once, with the remedy `remove or repair that path, then run director install --opencode again`.
4. **newer schema.** Any log with an era-"newer" event fails: `<project> holds N event(s) from a newer director (schema ≥3): upgrade director`.
5. **mutes** (level OK, shown only when N > 0). Doctor reads at most the last 4 MiB of `<hub>/health/hook.log` and counts SessionStart lines whose detail starts with `muted: ` (§5.4), by reason, from the later of 7 days ago and the oldest line it read. The message names that date, so a tail shorter than 7 days does not claim the week: `mutes: since <YYYY-MM-DD> Director stayed out of N session start(s) (<reason> K, …). If a session you were driving is among them, see "Sessions Director stays out of" in the README.` A hook-inferred mute leaves no other trace, so this line is how a human finds one that should not have happened.
7. **Closing line** (:665) and :119: replace `director status` with `director brief`. When every failing check is `binaries` or `newer schema` and `DIRECTOR_DISABLE` is not switching the hooks off (no `hooks disabled` row), the verdict is `✗ Director is NOT healthy: the hooks fire, but fix the ✗ items above.`; with `DIRECTOR_DISABLE` on, the unhealthy report gets `✗ Director is NOT healthy: coordination will not fire. Fix the ✗ items above.`, as it does for any other failing check.

## 5. Hooks

Harness behaviour is tagged by where it comes from:
- **obs**: observed on 2026-11-13, 2026-11-20 and 2026-11-24 in isolated runs that saved every hook's payload and environment. Each observation a mechanism relies on is stated once, as a row of §9.7.1 (with the harness versions and how the runs were made), and cited here by its row id (O-…). A bare "obs" marks a side observation stated only where it stands.
- **doc**: stated by the harness's public documentation and not observed.
- **U**: neither.

Every doc or U claim the design leans on has a row in §9.7.1 (settled by 2026-11-24) or an open row in §9.7.3, except two that have none and are stated residue: in-process teammates' `agent_id` (§5.3) and generated titles (§5.5). Director registers four hook events on Claude Code and Copilot (SessionStart, PostToolUse, Stop, SessionEnd: install.go:101-107, copilot.go:66-71) and three on Codex today (codex.go:40-44); `route` knows no other event (adapter.go:320-333).

### 5.1 Adapter (internal/hook/adapter.go)
- **`Input`** (:66-104) gains:
  - `AgentID lenientString \`json:"agent_id"\``;
  - (Deferred, §0.1) `SessionTitle lenientString \`json:"session_title"\``;
  - (Deferred, §0.1) `ToolInput json.RawMessage \`json:"tool_input"\``;
  - (Deferred, §0.1) `ToolResponse json.RawMessage \`json:"tool_response"\``.

  `AgentID` (and the deferred `SessionTitle`) use `lenientString` (:106-120): that type exists so that an optional field of the wrong shape cannot fail the whole payload parse and turn every hook into a no-op (:140-141). (Deferred, §0.1) A `json.RawMessage` accepts any JSON value, so it cannot fail the parse either. That matters: on Claude Code `tool_response` is an object, and on Codex it is a plain string (R, the captured payloads in hack/canary/claude-code/findings/run-20260722-192359-v2.1.217/payload.PostToolUse.1.37173.json and hack/canary/codex/findings/run-20260722-192412-v0.144.6/payload.PostToolUse.1.38105.json).
- (Deferred, §0.1) The raw fields are decoded only when the flavor is `claude` and `tool_name == "Bash"`, into `struct{Command string}` and `struct{Stdout, Stderr string}`. A decode failure skips receipts only.
  - (Deferred, §0.1) Shape (R): the Claude Code 2.1.217 payload above has `tool_input.{command, description}` and `tool_response.{stdout, stderr, interrupted, isImage, noOutputExpected}`.
  - (Deferred, §0.1) A command's stderr arrives merged into `stdout`: `tool_response.stderr` is empty (O-CC18). The receipt matcher reads both (§5.3), so the emit self-receipt, which matches the echo that `emit` prints on stderr, lands from `stdout`.
- `session()` returns `session_id`. `subagent()` is true when `agent_id` is non-empty. It never looks at `agent_type`: a top-level Claude Code session started with `--agent` carries `agent_type` on every payload and no `agent_id` (O-CC7, headless). An interactive `--agent` session carries `agent_type` and no `agent_id` on every payload of the four registered events (O-CC19). The only payload with an `agent_id` is the `SubagentStop` that every interactive run fires after `Stop` (O-CC10), and Director does not register it, so such a session is not muted as a subagent.
- **`agent_id` is delivered on subagent hooks** (O-CC6, O-CP1, O-CX9), and no SessionStart fires for a subagent. On Copilot a subagent's `session_id` is its own `agent_id`, not the parent session's: §5.4 states what that means for files keyed by session id.
- **No camelCase fields.** Director registers Copilot's events under PascalCase names (copilot.go:66-71), which selects snake_case payload fields (docs/specs/2026-08-17-copilot-adapter-design.md:21-25; obs: every payload of the four registered events has `session_id`). Copilot's `SubagentStart` payload does use `sessionId` (O-CP2), and Director does not register that event.
- **Events Director does not register never reach it** (the `SubagentStop` of O-CC10, for one). If one ever reached the adapter it would be an unknown event (logged and allowed, adapter.go:303-309).
- (Deferred, §0.1) **Removed:** `sessionUUID` (:47-60) and the fleet import (:25), together with their last caller, the old payload (sessionstart.go:130; §10, WO6). The 8 MiB cap (:45) is unchanged. The comment at :85-88 ("we leave them unmodeled") is updated.

### 5.2 Session files (new package internal/session)
> **Deferred (§0.1): not built in v1.24.0.** This section is the design for a later release.

Files live under `<hub>/sessions/`. `<sid>` is sanitized with today's rule (posttooluse.go:164-179), which moves here. Hooks write them; the CLI only reads `<sid>.gen`.

**An empty session id writes no session file at all.** Today's sanitizer maps an empty id to `manual` (posttooluse.go:175-177), so every id-less session would share one record. SessionStart, the touch and SessionEnd all skip session files when `session()` is empty (the existing throwaway test, sessionstart.go:637-639). Injection is unaffected, as today (sessionstart.go:626-636).

- **`<sid>.json`:** `{"harness","id","project","cwd","checkout","started"}`.
  - `checkout` is the git toplevel: `identity.Workstream` gains a `Toplevel` field, set at workstream.go:36.
  - `started` is the time of the latest SessionStart that wrote the record.
  - Every write is a whole record to a temp file plus rename.
  - **last_seen is the file's mtime.**
- **`<sid>.gen`:** the context generation. Append-only: one line `<RFC3339Nano UTC>\n` per generation, each a single O_APPEND write (the property the event store and the health log already rely on, posttooluse.go:130-133).
  - **gen(sid) is the greatest valid timestamp in the file.** A missing or unreadable file, or one with no valid line, is an **unknown** generation.
  - Only SessionStart appends, nothing rewrites, and the value is a maximum. So the generation cannot move backwards: there is no read-then-rename for another writer to race.
- **`<sid>.ended`:** empty. SessionEnd creates it only when `.json` exists. An unmuted SessionStart that writes the record, and every touch, remove it.
- **`<sid>.muted`:** empty, **Codex only**. Written only by a Codex mute that is keyed to the session's own id (§5.4, rule 2). Removed only by an unmuted Codex SessionStart that proves the id is the session's own. Claude Code, OpenCode and Copilot hooks neither write nor read it.
- **Active** ⇔ `.json` exists ∧ `now − mtime ≤ 4h` (`session.ActiveTTL`, the old `render.IdleAfter`, status.go:19) ∧ no `.ended`.

**The generation rule.** A SessionStart source is a **reset source** when the context it starts is not the one the session's receipts were earned in:
- Claude Code, Codex, Copilot: every source except `resume` (O-CC2 and O-CC13 for Claude Code, O-CX10 for a Codex `clear`);
- OpenCode: `compact` only. The plugin sends `startup` again after a server restart or a new plugin epoch, which is not a context reset, and `compact-handover` for the second call of one compaction (§5.9).

At a SessionStart, for a non-empty session id that is not a subagent's (`subagent()` false, and on Codex not rule 1 of §5.4):
1. **An unmuted start that writes the record** creates `<sid>.gen` with one line when the file does not exist, whatever the source.
2. **A reset source appends one line whenever `<sid>.gen` already exists,** whether or not the start is muted, and before `identity.Resolve` (§5.5): the append needs only the session id, and a session can compact while its cwd is outside any repository. A context reset invalidates earlier receipts even when Director stays out of the session that follows. A muted start never creates the file. On Codex an id the rollout did not prove (§5.4) neither creates nor advances it: Codex writes no receipts in this release (§11(b)).
3. **If the append fails, the hook removes `<sid>.gen`** (best effort) and health-logs the failure. A missing file is an unknown generation, so later lookups are untrusted until a start writes the record. That can be this same start: when it is unmuted and writes the record, rule 1 creates the file anew with the current time.

**What stays unrecorded (stated residue):**
- A hub that refuses both the append and the removal (read-only, or `sessions/` alone unwritable): the old maximum stands. When the whole hub is read-only the emit's own append fails too, so nothing is retired on stale evidence; the exposed case is a `sessions/` directory that alone became unwritable.
- After a removal, a SessionStart hook process that was delayed across it can append its own, older timestamp into the new file. Receipts between that timestamp and the failed reset then count. This needs a delayed hook and a storage failure together.
- A run under `DIRECTOR_DISABLE` writes nothing (adapter.go:281-283). If such a run resumes an attended session's id and compacts it, that id's generation is not advanced.
- A clock that moves backwards across a context reset can leave the old maximum in place, so pre-reset receipts stay valid until the clock passes it.
- A SessionStart hook that never ran, was killed, could not parse its payload or carried an empty session id appends nothing: the old maximum stands. On OpenCode 1, whether another compaction can arrive while a bridge call is awaiting its control is unverified. If it can, the earlier completion may restore `bridged` and `compactCtx` after they were cleared, leaving the later reset unrecorded.
- OpenCode 2 loses the events of a subscription gap (director.js:860-866), so a compaction inside one reaches the hook as `startup` (:725), which is not a reset source.

**Writers:**
- **SessionStart (unmuted; on Codex only when the rollout proves the id is the session's own, §5.4):**
  - It writes the record.
  - It applies rule 1 of the generation rule above; rule 2 has already run, before `identity.Resolve` (§5.5).
  - It removes `.ended` and, on Codex, `.muted`.
  - It runs GC:
    - `<hub>/sessions/<id>.*` groups whose newest mtime is over 14 days, **except a group that holds `<id>.muted`**. A muted start writes no record and no generation, so a marker-only group would otherwise age out from the day it was written and a long-running headless session would silently become unmuted at its next compaction. A marker goes only when an attended start proves the id (§5.4, rule 3). The cost is one empty file per headless Codex run that Director recognized; `director doctor` reports the count (§4.8);
    - receipt files over 14 days in its own project's `reads/`.
- **The touch (PostToolUse, unmuted, record exists):** `os.Chtimes(.json, now)`, then remove `.ended`.
  - On harnesses other than Codex, when the payload cwd differs from the stored cwd, it calls `identity.Resolve(cwd)` once and rewrites `project`, `cwd` and `checkout`. Before the rename it re-reads the record; if `started` changed, it abandons the write (a newer start won). On Claude Code the hook `cwd` follows a Bash `cd`, headless and interactive (O-CC8, O-CC12). When that Resolve fails (the new cwd is outside any repository), the record is left as it is and the next call tries again: no more git work than today's Resolve on every call (posttooluse.go:48).
  - On Codex the touch never changes location, because a Codex subagent's PostToolUse carries the parent's session id (O-CX9), and a version whose subagent payloads carry no `agent_id` would not be muted by `subagent()` (§5.4).
  - The touch never creates a record.
- **Ordering:**
  - A SessionEnd that lands after a newer start of the same id reads as ended until that session's next tool call.
  - A Chtimes racing a rename lands on one of the two files; either way presence is current.
  - The touch's re-read is not atomic with its rename. A start that lands between the two can have its record replaced by the touch's older copy: `started` and the location go stale. The next touch whose cwd differs repairs the location. The generation is not in that file, so receipts are unaffected.
  - Presence is advisory.

### 5.3 Receipts (R5 detection; advisory)
> **Deferred (§0.1): not built in v1.24.0.** This section is the design for a later release.

**Storage:** `<hub>/projects/<repo-key>/reads/<sid>`, one line per receipt, `<RFC3339Nano UTC> <ULID>\n`, each line a single O_APPEND write.
- It lives inside the project dir that the Codex add-dir note already grants (sessionstart.go:60-72).
- It is already git-ignored on a repo-as-hub (.gitignore:9-11).

**Validity:** a line counts iff its time ≥ gen(sid). Because the generation is session-wide, a compaction invalidates the session's receipts in every project at once. Nothing is ever truncated. **An unknown generation is never positive evidence:** no line counts, and receipts are untrusted for that emit (below). This is the state of a session that started before the upgrade, and of one whose reset could not be recorded (§5.2).

**What a receipt means:**
- **On Claude Code:** "this session's main thread ran a Bash command containing `director show` (or `director emit`), and the harness returned output containing that handoff's `show` header (or that handoff's emit echo)". It does not say a top-level `director show` ran: a wrapped or nested command whose output came back counts, which matches what reached the model's context. It is not proof the model read the whole body: the hook sees tool output, not what the model kept.
- **On OpenCode:** "a `director show` (or a handoff `emit`) of that ULID ran to success in a process carrying this session's key".

**Writers:**
- **Claude Code (PostToolUse hook), by output match.** Conditions: `flavor == "claude"`, `agent_id` empty, `tool_name == "Bash"`, the hook is not muted, a record exists. There is no shell lexer: nothing parses the command beyond two substring tests.
  - **`show`, text form.** Prefilter: `tool_input.command` contains the substring `director show`. Match, in `stdout` and then in `stderr`: a line that is `<ULID> handoff` followed by a space or the end of the line, **and** whose next line starts with `workstream: `. These are the first two lines `director show` prints for a handoff (show.go:96, :107). `<ULID>` is 26 characters that `id.Parse` accepts unchanged. Every such pair in the output records one receipt.
  - **`show`, JSON form.** Same prefilter. When no text pair matched and the whole of `stdout`, trimmed, parses as one JSON object with a numeric `schema_version`, a string `project`, a `record.event.id` that is a ULID and `record.event.type == "handoff"` (the `show --json` envelope, json.go:52-56), record that id.
  - **`emit` self-receipt.** Prefilter: the command contains the substring `director emit`. Match, in `stdout` and then in `stderr`: a line that starts with `→ ` immediately followed by a line that starts with `handoff <ULID>: replaces ` or `handoff <ULID>: root` (the handoff echo, §4.1; all three forms follow the ULID with `: ` and one of those two words, and `replaces nothing live` begins with the first). Record that ULID. A decision, open-item or note prints no such line, so it records nothing.
  - **Project: always the session record's `project`.** The hook derives no project from the command, the envelope or the echo. Where a receipt is filed does not change the answer, because lookup spans every project (below), and a derived project would be a path segment taken from tool output. When that project has no directory under `projects/`, no receipt is written: the hook never creates one, because `brief` lists every directory there (brief.go:150-173).
  - **Key:** the payload session id.
  - Failures are health-logged.
- **OpenCode (CLI):** `show` and `emit --type handoff` (§4.1, §4.3), filed under the project the command read or wrote.
  - The key is `OPENCODE_SESSION_ID`, and only when `CODEX_THREAD_ID` is not set as well. The CLI never writes under `CODEX_THREAD_ID` or `CLAUDE_CODE_SESSION_ID`.
  - A failure is silent. This covers read-only runs.
- **Codex and Copilot:** none. **Under DISABLE:** none.

**Lookup at emit** (`session.Receipts(hub) (ids, trusted, reason)`, in internal/session so that its validity cases are tested with the files it reads): collect which of `CODEX_THREAD_ID`, `OPENCODE_SESSION_ID` and `CLAUDE_CODE_SESSION_ID` are set (non-empty).
- Exactly one: that key, and the harness it names.
- None: no key.
- Two or more: ambiguous. A Codex child of a CC shell carries both; nothing says which harness is current.
- **The receipt set is the union of `<hub>/projects/*/reads/<sid>`,** filtered by the generation. ULIDs are unique across logs, so a receipt filed under another project still names the same handoff. This closes the cross-project case: `(cd ../other && director show X)` on Claude Code files its receipt under the session record's project, and the later emit in the other project still finds it. A project dir that cannot be read is skipped.
- Receipts are **trusted** iff exactly one key is set, the generation is known, and `case1Enabled[harness]`.
- **`case1Enabled` is a package-level map in internal/session,** `var case1Enabled = map[string]bool{"claude": true, "opencode": true, "codex": false}`, with a test helper that overrides one entry for the duration of a test. A harness not in the map is false. Every case that needs trusted receipts (C12, C14, C28, K2 and K9) sets its entry through that helper, so no test depends on a shipped value that a canary outcome can flip.
  - **`claude: true`** rests on the shell's `CLAUDE_CODE_SESSION_ID` equalling the hook payload's `session_id` (O-CC1), which also holds across `/clear` and `/compact` (O-CC12). Equality matters most at those two resets: the hook files receipts under the payload id while the emit looks up under the shell's, so a shell that kept an old id across a reset would read the old id's receipts against a generation nobody advanced. None was observed to.
  - **`opencode: true`** rests on the tool shell's `OPENCODE_SESSION_ID` equalling the plugin's `sessionID` (O-OC1, OpenCode 2). OpenCode 1 was not run (O-OC3), so that equality is verified on OpenCode 2 only. A shell key with no generation file is untrusted. A child carrying its parent's key would not fail safe that way: the parent's generation can be known. On OpenCode 2 a child's shell carries its own id (O-OC2); nothing is known for OpenCode 1.
  - **`codex: false` in this release,** and the CLI writes no Codex receipts (§11(b)).
- Untrusted means the unread line is skipped and guards use the no-receipt order. The reason is health-logged (best effort: under a Codex sandbox the health dir is outside the grant, sessionstart.go:64-67, so those lines do not land).

**Permanent gaps (stated in the docs):**
- **Read and replace in one step.** The Claude Code receipt is written when the `show` call returns (PostToolUse). A `director show X` and the `director emit --refs X` that replaces X in the same Bash command, or as parallel tool calls in one message, always warn unread: the emit looked before the receipt existed. The ceremony tells the session to read first, in a call of its own (§6.4). K9 pins the behaviour.
- Codex and Copilot write no receipts in this release (§11(b)). Copilot's agent shell does carry a session key (O-CP3).
- Inherited and separate keys:
  - a CC subagent's shell carries the parent's `CLAUDE_CODE_SESSION_ID` (O-CC6), so its emit sees the parent's receipts (a false negative), while its own `show` records nothing (`agent_id`);
  - an OpenCode child's shell carries its own id (O-OC2);
  - a keyless child of a keyed parent reads the parent's file.
- Piped or truncated output still earns a receipt: the two header lines survive `| head`.
- Raw output versus what the model saw.
- **Embedded headers (the mixed-output case).** A shown event whose body reproduces, verbatim and at line start, another handoff's two header lines earns a receipt for the embedded ULID. So does a body that reproduces an emit echo pair. Requiring the `workstream: ` line (and, for emit, the `→ ` line) narrows this to bodies that paste real output; it does not close it. K9 pins the behaviour.
- **Nested output.** A command that prints another agent's output (a nested harness run that echoes a `show`) earns a receipt, because the hook matches output, not command structure.
- **No substring, no receipt.** A `show` run through an alias or a wrapper script whose command text lacks `director show` earns none. The cost is an unread warning.
- Nested harnesses of different kinds are ambiguous (two keys). A nested `claude -p` gets its own session id and its own `CLAUDE_CODE_SESSION_ID` (O-CC5), is muted, and so has an unknown generation.
- **Shared services pass their own environment.** An OpenCode 2 server started from a Claude Code shell hands that shell's `CLAUDE_CODE_SESSION_ID` to a session's tool shell (O-OC4). A shared Codex service runs its hooks in the service's environment, never the client's, so one started from a shell that exports `CLAUDE_CODE_SESSION_ID` or `DIRECTOR_DISABLE` hands them to the hooks of every session it serves (O-CX11). Keys are ambiguous in such sessions, on Codex as on OpenCode 2 (D: on Codex the service's tool shells are expected to inherit as its hooks do; not captured), and receipts are untrusted there (Codex receipts are untrusted in this release in any case).
- CC in-process teammates carry `agent_id` (doc), so they write no receipts.
- A CC `--fork-session` fork starts a new session id (O-CC2) that holds the parent's context and none of its receipts: its first replacing handoff warns unread.
- **The interactive `/fork` command makes a side copy instead (O-CC15).** It fires SessionStart `source: fork` with a new id, and the hook environment's id equals it. The terminal stays in the original session. The side copy starts with attendance `0` and entrypoint `cli`, carries no `session_title`, and no SessionEnd fires for it. Under the two-signal rule it is unmuted (§5.4), so Director records it as a live session: it counts among a project's other sessions for up to 4h (§5.5), and nothing ends it earlier. This is accepted with no code change (maintainer decision, 2026-11-24): the cost is one overcounted session for up to 4h.
- Context dropped with no SessionStart (a conversation rewind, or a harness clearing old tool results) leaves its receipts valid (U: neither was observed).

### 5.4 Mutes, per harness
A muted SessionStart injects nothing, registers no fleet row, and health-logs one line, `muted: <reason>`, with a reason from this fixed list: `subagent`, `claude print mode`. A muted PostToolUse, Stop or SessionEnd does nothing at all: no heartbeat, no nudge of either kind, no emit guard, no fleet archive, no health line. The one exception is a subagent's PostToolUse, which refreshes the parent's fleet row and does nothing else (below). A muted session can still run the CLI: hook-inferred mutes are invisible to it (I7).

**The test order is the same in every handler,** and it runs before any file keyed by the session id is read or written (the fleet row (sessionstart.go:139, posttooluse.go:128, stop.go:190), and the tool counter and nudge marker under `health/`, posttooluse.go:168, handoffnudge.go:98), with the one exception of the subagent refresh below:
1. `subagent()` (a non-empty `agent_id`), on every harness;
2. on Claude Code, the environment rule below.

**A subagent's PostToolUse refreshes the parent's fleet row.** On Claude Code and Codex a subagent's payload carries the parent's `session_id` beside its own `agent_id` (O-CC6, O-CX9), and every Stop archives the parent's row, so a turn that begins by dispatching a subagent, or a background subagent that outlives its parent's turn, would leave no row while the subagent edits the tree: a session opening the same checkout would get no "Other sessions" note (§5.5 item 8). `Dispatch` therefore runs the heartbeat of `handlePostToolUse` (`refreshFleetRow`, posttooluse.go:120) for a PostToolUse muted as a subagent when all three hold (`subagentRefreshesRow`, adapter.go):
1. the flavor is `claude` or `codex`;
2. its `session_id` differs from its `agent_id` (a Copilot child carries one value in both, and its row would be a phantom);
3. the hook process's environment does not hold the print-mode pair below. `subagent()` is answered before the pair is read, so the pair is checked here on its own: a subagent inside a `claude -p` run creates no row. The check does not look at the flavor, so a Codex subagent under an inherited pair also creates none.

It does nothing else: no output, no handoff or flush nudge, no tool counter, no nudge marker, and no health line, on failure either (the error is dropped). Every other muted case is unchanged: a Copilot subagent, a print-mode run, and a subagent's SessionStart, Stop and SessionEnd. OpenCode is unaffected, since its plugin never forwards a child. Known and accepted: `identity.Resolve` writes `.director/` into the subagent's checkout, as an attended call does; and a row counts as live while its heartbeat is under 4 hours old (`render.IdleAfter`, passed to `fleet.LiveSessions`, §5.5), so a subagent's last tool call can keep the parent counted for up to 4 hours unless the parent's next Stop or SessionEnd archives the row. A heartbeat that arrives just after the parent's Stop recreates the row, as it did before this release.

**Claude Code: a print-mode run (`claude -p`).** When `flavor == "claude"` and the hook process's own environment has **both** `CLAUDE_CODE_SESSION_ATTENDED` set to exactly `0` **and** `CLAUDE_CODE_ENTRYPOINT` set to exactly `sdk-cli`, that hook invocation is muted. The rule fails open: either variable absent, empty or holding any other value means unmuted.
- **Each hook decides from its own environment.** Nothing is stored, so the rule is safe when one id is used by two kinds of process (O-CC4): a muted `claude -p --resume <id>` neither re-registers nor archives the attended session's row.
- **Evidence:** O-CC3, O-CC4, O-CC5 and O-CC16 (§9.7.1). `clear` and `compact` were not produced headlessly.
- **What the rule does not mute.** It mutes exactly the `sdk-cli` entrypoint with attendance `0`. Other sessions nobody is watching are left unmuted by it; launchers mute the first two kinds with `DIRECTOR_DISABLE` (R7):
  - background and daemon sessions, and team teammates that run as their own process;
  - sessions hosted by an Agent SDK application (expected entrypoints `sdk-ts` and `sdk-py`);
  - the side copy that the interactive `/fork` command creates: attendance `0` with entrypoint `cli` (O-CC15). No launcher starts it, so none can mute it, and its SessionStart registers a fleet row.

  That the first two kinds report attendance `0` with another entrypoint is unverified (U): no live run of them was made. The `/fork` side copy is the one verified case of attendance `0` with another entrypoint. The two-signal rule is chosen so that being wrong about them costs an injection into an automated run, never the silent loss of one in a session a human is driving.
- **Limits (U):** both variables are undocumented as far as checked. The interactive CLI, the desktop app and the VS Code extension each report attendance `1` (O-CC16), so none shows the pair, and RC-4 (§9.7.3) repeats the check on every release. A surface that reported the exact pair for a session a human is driving would lose injection with only a health line and the doctor count to show for it (§4.8).
- The rule applies only when `flavor == "claude"`. Another harness started from a `claude -p` shell may inherit the variables; it is not Claude Code's hook, so it is not muted by them.

(Deferred, §0.1) **Codex only** (`isCodexTranscript`, sessionstart.go:428-436). Let L be line 1 of `transcript_path` (read bounded to 4 MiB), parsed as `{"type":"session_meta","payload":{"id","session_id","source","thread_source"}}`. L is **unknown** when the file or the line cannot be read or has another shape. The rules run in order:
1. (Deferred, §0.1) **Subagent, two positive signals only.** L is known and `thread_source == "subagent"`, or `source` is an object with a `subagent` key. Mute (`codex subagent`). Touch no file, the generation included: the payload id may be the parent's, and a child's start is not a reset of the parent's context.
   - (Deferred, §0.1) No SessionStart fires for a Codex subagent (O-CX6), so at SessionStart this rule is a defence, and K7 keeps its fixture.
2. (Deferred, §0.1) **Headless exec.** L is known, `payload.id == session()`, `source == "exec"`, and the hook's `source` is `startup` or `fork`. Mute (`codex exec`) and write `<sid>.muted`.
   - (Deferred, §0.1) A `fork` is muted only when the fork's **own** rollout says exec. `codex exec fork` exists and its fork's own line 1 says exec (O-CX1), so a fork is not always a human's. Such a fork reports hook `source` `fork` with its own id (O-CX8), so it is muted. An interactive fork of an exec thread also reports `fork` with its own id, but its own line 1 says `cli`, not `exec` (O-CX8), so it is not.
3. (Deferred, §0.1) **An established marker stands.** `<sid>.muted` exists. Mute (`codex marker`), and remove nothing. The one exception: L proves `payload.id == session()` and the hook's `source` is `resume` or `clear`. Those are human restarts of this very thread, and they fall through to rule 4.
   - (Deferred, §0.1) So at `compact` the marker alone decides, and an unreadable rollout never erases an established mute.
   - (Deferred, §0.1) A `resume` or `clear` whose rollout cannot be read therefore stays muted. That is the conservative side of an unreadable file, and it is what "never creates a mute" in §0 leaves room for.
4. (Deferred, §0.1) **Otherwise unmuted.** Inject.
   - (Deferred, §0.1) When L proves `payload.id == session()`: write or replace the record, apply the generation rule, remove `.ended` and `.muted`.
   - (Deferred, §0.1) When it does not (L unknown, no id, or a different id): inject only. Write no record and remove nothing. The session then has no presence. The generation is neither created nor advanced (§5.2).

(Deferred, §0.1) A different id alone never mutes. Muting on it would be inference, the class of rule the positive marker replaces, and the ids that a fork and a resume report to the hook were each equal to line 1's `id` (O-CX7, O-CX8).

**OpenCode:** children are skipped by the plugin (director.js:312-333; O-OC2).

**Copilot:** `agent_id` (O-CP1). No other signal; launchers mute with DISABLE.
- **A Copilot subagent's `session_id` is its own `agent_id`, not the parent's session id (O-CP1).** With the test order above, `subagent()` returns before anything is keyed by that id, so no fleet row, tool counter or nudge marker is ever created under a child's id, and a child's tool calls cannot refresh the parent's presence (the refresh above needs the flavor to be `claude` or `codex` and `session_id` to differ from `agent_id`). The child's end fires a plain `Stop` carrying `agent_id`, which is muted the same way, and no SessionEnd.
- Nothing in Director reads `parent_agent_id`.

**Codex child tool hooks: `subagent()` mutes them.** Every hook payload of a Codex subagent carries a non-empty `agent_id` (with `agent_type: default`), and no parent payload does (O-CX9). So `subagent()` (test 1, on every harness) mutes a Codex child's tool hooks like every other harness's, and the maintainer chose on 2026-11-24 to add no second test. The child's `session_id` is the parent's, so the muted call touches nothing keyed by it except the parent's fleet row, which it refreshes (above). Stated limit: on a Codex version whose subagent payloads carry no `agent_id` (not observed; the 0.144.6 payload in the repo is a top-level one), a subagent's tool calls count as its parent's. The heartbeat refreshes a parent that is active anyway, the flush nudge is off unless the user set `DIRECTOR_FLUSH_NUDGE_EVERY`, and the Stop guard is inert on Codex (stop.go:147-151).

**Codex runs Director does not recognize (§0.1):** every headless Codex run is muted only by its launcher (R7), including these two cases:
- `codex exec resume` reports `resume` (O-CX7) and is then unmuted; launchers cover it.
- **Threads started through the Codex app-server by another tool carry no exec signal;** they depend on the launcher's DISABLE. Locally this is the largest group: most of the Codex sessions the hooks injected in the maintainer's hook log are app-server threads started by another tool, ahead of terminal sessions and exec runs. Where such a tool does not set DISABLE, they count among the other sessions in the concurrency note (§5.5 item 8) when mid-turn in the same checkout.

(Deferred, §0.1) **Evidence and gaps (Codex):**
- (Deferred, §0.1) **Rollout line-1 shapes, 0.161.0:** O-CX1 to O-CX4.
- (Deferred, §0.1) **Rollout line-1 shapes, older versions (R, the maintainer's local rollouts, several hundred, scanned by script):**
  - (Deferred, §0.1) a headless exec thread has `source:"exec"`, `thread_source:"user"` and `id == session_id`;
  - (Deferred, §0.1) every subagent rollout carried `source.subagent`. Most also carried `thread_source:"subagent"`; a few (4 of 55 at the last scan) did not. Rule 1 is an OR, so either one is enough;
  - (Deferred, §0.1) no top-level thread had `id ≠ session_id`, and the largest line 1 was about 23 KB.

  (Deferred, §0.1) So `originator` alone is not the exec signal.
- (Deferred, §0.1) **Hook observations, 0.161.0:** O-CX5 to O-CX11. What a Codex hook receives (its `source`, its `session_id`, its `transcript_path`, and whether line 1 is readable when it runs) was observed on 2026-11-20 and 2026-11-24.
- (Deferred, §0.1) **Read:** on an earlier version an exec thread fired SessionStart at `startup` and again at `resume` when a human resumed it (the maintainer's hook log). On 0.144.6 a `codex exec` SessionStart carried `source:"startup"` and a `session_id` equal to the id in its rollout's file name (hack/canary/codex/findings/run-20260722-192412-v0.144.6/payload.SessionStart.1.37690.json).
- (Deferred, §0.1) **Gaps:**
  - (Deferred, §0.1) Whether a headless compaction fires SessionStart at all is U. Nothing depends on it: if it does, rule 3 applies.
- (Deferred, §0.1) **Read:** in the maintainer's hook logs, interactive Codex parents with subagents logged no SessionStart at any spawn. The Codex doc's event table says SessionStart fires "when a session or subagent starts"; on 0.161.0 none fired for a subagent, under an exec parent or an interactive one (O-CX6).
- (Deferred, §0.1) The Codex doc states that the rollout format is not a stable interface. When the shape changes L becomes unknown: that creates no new mute and stops record writes, and an established marker stands (rule 3).

### 5.5 SessionStart (sessionstart.go:104-143, buildGroundTruth :235-418)
Flow:
1. Apply the two mutes (§5.4); a muted start logs its `muted:` line and returns.
2. `identity.Resolve`. When it fails the handler logs and returns, as today (sessionstart.go:109-116): nothing is injected.
3. `refreshFleet` (sessionstart.go:118-125), unless muted or throwaway, as today.
4. Build and inject. (Deferred, §0.1) The success health line (:140-141) carries sizes:
   `units=<final> full=<full> rung=<0-3> inline=<true|false>`
   - (Deferred, §0.1) `final` is the size of the delivered payload and `full` the size before the ladder, both in UTF-16 units (:198-212, :352). `full` is diagnostic; delivery cost is computed from `final` (§9.6).
   - (Deferred, §0.1) `inline` is `final ≤ 10000` (the measured cap, :170-196). `rung` is the number of ladder rungs applied, counting only the three that exist today (:381-383).
   - (Deferred, §0.1) The four fields ship with the payload work order (§10, WO6). No test matches the line they extend (R grep for "injected ground truth for" in the Go, shell and plugin test files: only sessionstart.go:141 itself).

Payload, in order (managed repos for the blocks marked M, as today :246):
1. **Preamble** (:40). When `proj.NewerSchema > 0` its first sentence becomes `⚠ This log holds N event(s) written by a newer director (schema ≥3): the state below is an approximation, not authoritative; tell the human to upgrade director.` The DELIVERY CHECK sentence stays.
2. (Deferred, §0.1) **Banner** (M; replaces the line built at :557-563; the `## Acknowledge on entry` wrapper at :564 stays): `▸ Director: <repo-key> · P live position(s) · N open-item(s), E need-you`, plus ` · ⚠ M other session(s) active` when M > 0.
   - (Deferred, §0.1) M counts other active records with the same `project`. This suffix is the project-wide signal, and the one line the human is sure to see.
   - (Deferred, §0.1) The banner no longer prints the checkout default. `director open-items --closeout .` prints it (§4.4), and the emit echo prints it whenever an event lands elsewhere (§4.1).
3. (Deferred, §0.1) **Other-sessions note** (M, **only when J > 0**; replaces concurrencyNote :567-576, same placement :309-312):
   `## Other sessions\nM other session(s) active on this project in the last 4h; J in this checkout: uncommitted changes here may be theirs.\n`
   - (Deferred, §0.1) J counts the other active records whose `checkout` equals this session's.
   - (Deferred, §0.1) With J = 0 there is no note. "None in this checkout" tells the session nothing it can act on, and the banner already carries M.
4. **Protocol** (M; §6.1). 5. **CHARTER.** 6. **Digest**, with the ladder (:340-415) unchanged.
   - The compaction anchor stays the oldest live position of D (:359-361). Its comment is relabeled as a size heuristic, not ownership.
   - **Age rung: designed here, not built in this release.** It is built only if the payload measurement that ends the post-release trial shows growth the maintainer judges too large (§9.8), and it helps only when the excess comes from positions 30+ days behind. The design, for that day:
     - Positions whose ULID is ≥ `render.StaleAfter` behind the log's newest event print as `- <ULID> (<date>) [<ws>] (30+ days behind this project; director show <ULID>)`. The position stays listed: the ladder still drops nothing.
     - **It is not a ladder rung in the size line.** It applies before the ladder, on every payload that has such positions, and is reported in a field of its own, `stale=<n>` (the number of shortened positions). `rung` keeps counting the three ladder rungs only: counting this one would make `rung` rise on a payload that got smaller.
     - **It must compose cumulatively with every later rung.** Today's rungs each re-render the whole digest from the projection (:376-396; render.go:62-106), so a stale-shortening step that ran first as a separate digest function would be undone by the next rung. The shortening has to be a parameter of `digest` (render.go:115) that every later rung keeps.
     - **It needs a multi-rung fixture when built:** a payload that is still over budget after stale shortening, asserting that the shortened positions stay shortened at each later rung.
     - Nothing of it exists in this release: no switch, no function, no field, no test.
7. **Choice block** (M, when P ≥ 1, P being the project's live positions on every workstream (all of `proj.ResumeHandoffs`), not only D's; replaces resumePoint :578-599; placement :328-331). It is routing-only and names no workstream as the reader's own.
   - **One position** (` --workstream W` prints without the brackets, and only when W ≠ D; `[W]` always prints; with no live position there is no block):
     `## Resume choice\nOne live position: [W] <ULID>. To continue it, read it in full (`director show <ULID>`) and pass `--refs <ULID>`[ `--workstream W`]. Other work starts its own workstream (`--workstream <name>` on every emit; default [D]); a handoff retires only what `--refs` names, so this position stays live.\n`
   - **Several positions:**
     `## Resume choice\nN live positions on K workstream(s) under ## handoffs. Continue the workstream the request belongs to (ask the human if unclear): read its position in full, name it in `--refs`, and pass `--workstream <its name>` unless it is [D]. Several under one name are parallel sessions, or an older one a later handoff left unnamed: replace only what you continue; if one looks covered by a later one, tell the human. Other work: its own `--workstream <name>` on every emit. A handoff retires only what `--refs` names; other positions stay live.\n`
   - (Deferred, §0.1) **Session-name hint (Claude Code only)**, when `session_title` is non-empty, matched as a plain exact string comparison with no normalization:
     - (Deferred, §0.1) one position and title == W: the first sentence becomes `One live position: [W] <ULID> ← matches this session's name.`;
     - (Deferred, §0.1) several positions and title equals a live workstream: insert ` [<title>] matches this session's name.` after the first sentence;
     - (Deferred, §0.1) otherwise nothing. The hint only ever marks an existing live workstream. A title that matches none adds no text: suggesting a new workstream per named session would fork one for every user who names sessions after tasks, and the protocol line already covers naming (§6.1).
   - (Deferred, §0.1) **Name source:** Claude Code's `session_title` (O-CC9). Generated titles never appear (doc). A name set later with `/rename` reaches the resume SessionStart as `session_title` too (O-CC14).
   - (Deferred, §0.1) No other harness passes a name: Codex's SessionStart input and rollout line 1 carry none (doc), a Copilot session name reached no hook payload (O-CP4), and the OpenCode plugin is not changed for it. §11(b).
   - (Deferred, §0.1) **Cost:** 30 chars, or 30 plus the title's length, only when a name is set and matches (D).
8. **Close-out nudge** (:488-536): removed. **The concurrency note** (:567-576) stays in this release, built from fleet rows as today and reworded (§0.1): `## Other sessions\nN other session(s) were active in this checkout in the last 4 hours (mid-turn, or a subagent of theirs): uncommitted changes here may be theirs.\n`

(Deferred, §0.1) `buildGroundTruth` takes `(hub, repoKey, defaultWS, sessionID, sessionTitle, flavor string, others session.Others)`. It stays unexported: the payload replay drives the hook binary, not the function (§9.6).

### 5.6 PostToolUse (posttooluse.go:42-110)
1. Muted (§5.4, in its test order): return. This is the first statement of the handler, ahead of `isThrowawaySession` and of the tool counter (:93).
2. `isThrowawaySession` (empty id, sessionstart.go:637-639): skip steps 3-5.
3. (Deferred, §0.1) The touch (§5.2) replaces the heartbeat and per-call `identity.Resolve` (:47-57).
4. (Deferred, §0.1) CC receipts (§5.3).
5. (Deferred, §0.1) **Handoff nudge** (:72-81): check the threshold first (handoffnudge.go:53-63). Only when the nudge is on, take the project from the record, else from `identity.Resolve(cwd)`. The nudge needs only the repo key (handoffnudge.go:80). Copilot stays skipped.
6. **Flush nudge** (:85-109): unchanged, now behind step 1.

### 5.7 Stop (stop.go)
- (Deferred, §0.1) `markFleetDone` and its calls are removed (:121, :142, :161, :176-200).
- New first check: muted means allow silently, with no health line.
- The guard is unchanged apart from the reason text (§6.2).

### 5.8 SessionEnd (sessionend.go:21-28)
Muted: return. Otherwise as today (markFleetDone, health line).

The mute check matters here: a `claude -p --resume <id>` of an attended session's id ends with a SessionEnd for that same id (O-CC4, O-CC11), and without the check it would archive the attended session's fleet row until its next tool call.

### 5.9 OpenCode plugin (internal/install/opencode/director.js)
> **Deferred (§0.1): not built in v1.24.0.** This section is the design for a later release.

- **The second `compact` of one compaction no longer says `compact`.** On OpenCode 1 a compaction reaches the hook twice: the system-prompt bridge calls SessionStart with `source: "compact"` (:389-405, the call at :395), and the next user message hands over to the durable injection and calls it again with the same source (:422-424). The second call would advance the generation a second time and invalidate receipts earned after the compaction (a false unread).
  - The plugin keeps a set `bridged`. The bridge adds the session id only after its `runHook` call returned a control. A call that returns null (a failed spawn, a timeout or unparseable output: :141-143) leaves it out. On `session.compacted` (:351-362), remove every non-empty session id from `bridged` and delete its `compactCtx` entry, outside the `injected.has` test (:357); keep the existing `injected`/`compacted` transition. This makes the next system-prompt bridge call `runHook` again when a second compaction occurs before hand-over. `session.deleted` (:363-369) clears both entries.
  - The hand-over picks its source as: not in `compacted` → `startup` (as today); in `compacted` and in `bridged` → `compact-handover`; in `compacted` and not in `bridged` → `compact`. The last case is the compaction whose bridge never ran (:303-305) or returned no control, where the hand-over may be the only signal the hook gets: anything uncertain sends `compact`, and a doubled `compact` costs one false unread.
  - On the hook side `compact-handover` is not a reset source (§5.2): it injects as any start does and appends no generation.
  - OpenCode 2 sends one `compact` per compaction (:725). A fetch cut short re-arms and sends it again (:744); nothing can be earned between those two calls (D), so it is left as it is.
- Stop forwarding exists only for fleet bookkeeping (:370-376 OpenCode 1; :753-815 `stops`, `stop`, `afterStop`; the waits at :716-720 and :912-914; `stopsCap` :610-615). It is removed, along with the comments at :28-30 and :520-526.
- PostToolUse forwarding is unchanged, and so is SessionStart forwarding apart from the source above.
- There is no SessionEnd; the 4h TTL covers it.

### 5.10 Install and .gitignore
**This release makes no change to the hook settings merge.** No hook entry is added, removed or rewritten on any harness (install.go:101-107; codex.go:40-44; copilot.go:66-71), and the merge functions (install.go:254-362 and :595-649, and their helpers at :1167-1297) are not edited. So no work order stops for review on a merge diff. A later change to the merge is reviewed as what it is: an edit to files that other tools and the user also write.

- Codex keeps its three hook events (codex.go:40-44) and gets no SessionEnd entry (a pointer in §11(b)). Only a turn end archives a Codex session's fleet row, so a row that is live when the session exits, or when `/clear` starts a new thread id (O-CX10), counts among other sessions for up to 4h.
- (Deferred, §0.1) For the same reason a Codex session record never gets `.ended`, and its presence ends with the 4h TTL (§5.2), the previous thread id after a `/clear` included.
- (Deferred, §0.1) Stale comments, fixed with those of §7 in WO8: install.go:96-100 and :182-183, copilot.go:59-65 (the "fleet-row reaper") and the shim header internal/install/shims/sessionend.sh:2-4.
- (Deferred, §0.1) **.gitignore:** add `/sessions/` beside `/fleet/` and `/health/` (:7-8).

## 6. Protocol and ceremony text (exact)

### 6.1 sessionstart.go `emitProtocol` (:49-58)
Lines not listed stay as they are. Lengths are string measurements of the drafts, trailing newline included (D).
- **:53 → (498 chars):**
  ```
  - each natural boundary of work that will resume: `director emit --type handoff --area <area> --refs <position-ulid[,...]> - <<'DIRECTOR_EOF'` + task · next · hypotheses · dead ends. `--refs` names exactly the position(s) this handoff replaces, each read in full first (`director show`); your next handoff replaces your own previous one. A position you only started from is not replaced: cite its ULID in the body. Only the first handoff of new work omits `--refs`. Starting a task needs no event.
  ```
- **New line after :53 (362 chars).** A line's name is chosen before its first event, not at its first handoff: the ceremony flushes decisions and open items before it writes the handoff, and an item emitted before the name exists lands on the checkout default, where the line's close-out only counts it.
  ```
  - `--workstream <name>` puts an event on a named workstream (default: this checkout's). One of several long-running lines in this project? Choose your line's name before your first emit (a short name for what it does) and pass it on every emit: close-out finds a line's items by its name. Continuing another workstream's position repeats that workstream's name.
  ```
- **:56 → (546 chars):**
  ```
  `--refs` has side effects. On a decision it supersedes the named decisions, any workstream's. On a handoff it retires exactly the named positions (one workstream's) and nothing else: other sessions' positions stay live, so starting your own workstream beside them is safe. A note's `--refs` may not name a handoff or an id this log does not hold (cite it in the body); `--conclude <ulid,...>` on a note retires exactly those: `/director:complete`, or a deliberate move of a position you wrote (ask the human before concluding another session's).
  ```
- **:58 → (364 chars):**
  ```
  At a workstream boundary, suggest `/director:handoff`: it checkpoints work that will resume (context filling up, session ending mid-task, a degraded session to reset). When a workstream is finished, suggest `/director:complete <workstream>`. A finished one-shot task (a PR review, an investigation) takes a note, never a handoff: it plants a phantom resume point.
  ```

### 6.2 stop.go:108 `emitGuardReason`
Replace the sentence `A handoff needs \`--refs <your-resume-point-ulid[,...]>\` (from your injected ground truth; omit only if it showed none for your workstream).` with:
`A handoff's \`--refs\` names exactly the position(s) it replaces, each read in full first; only the first handoff of new work omits it, and new work may name its workstream with \`--workstream <name>\`.`
The comment at :97-102 drops the implicit-sweep rationale.

### 6.3 fold.go docstrings
- :2-7: "render/status/brief" becomes "render/brief", and the doc adds that status.go keeps the retired cockpit renderer, which no verb calls, until its removal (deferred, §0.1).
- The rules at :160-204 are rewritten to §3.1. "rehydrated from" at :164 becomes "replaces".
- The high-water and implicit rules are described as schema-1 only.

### 6.4 handoff.md (replaces the whole file)
````
---
description: Checkpoint this session into Director — flush pending decisions/open-items and emit a self-sufficient handoff so a fresh session can fully rehydrate. Use when PAUSING work you will resume, or FIRST when a degraded session is about to be reset with /clear. A finished workstream takes /director:complete instead.
---

You are checkpointing THIS session into Director (the coordination LOG) so a fresh session — you after a compaction, or a peer — can pick up exactly where you left off. The next session rehydrates from Director's injected Ground Truth (CHARTER + open-items + every workstream's live positions + a decision index); anything not in the LOG is lost. This checkpoint is also the right move when THIS session has degraded (the human is repeating a correction, or the context has visibly rotted): hand off first, then let the human `/clear` — a fresh session resuming from distilled state beats pushing a rotten context forward. Regenerate, don't recover. If this workstream is FINISHED rather than paused, stop and suggest `/director:complete <workstream>` instead: a finished workstream needs a close-out, not a resume point. Do this now, in order:

1. **Name the line first.** Before you emit anything, decide which workstream this checkpoint belongs to:
   - this session continued a live position, its own earlier handoff on this line included: that position's workstream (the `[name]` on its line under `## handoffs`);
   - this session started new work and is one of several long-running lines of work in this project: choose a short name for what the line does, now;
   - otherwise: this checkout's default, which needs no flag.

   A name that is not this checkout's default goes on EVERY emit below as `--workstream <name>`: the items in step 2 as well as the handoff in step 3. An item emitted without it lands on the checkout default, and this line's close-out will not list it as its own.

2. **Flush this session's durable items** — emit each as its own event, capturing everything not already in the LOG (do not assume earlier turns emitted them):
   - every decision made → `director emit --type decision --area <area> [--workstream <name>] -` with `<what + the why>` on stdin
   - every open loop / deferred follow-up → `director emit --type open-item --area <area> --risk <low|escalate> [--workstream <name>] -` with `<the loop>` on stdin (use `escalate` ONLY when it needs the human)

   Every body goes on stdin as a quoted heredoc (the `-`), never in a double-quoted argument and never drafted in a file first: inside the heredoc nothing expands, so the apostrophes, quotes, `$` and backticks a dead-ends section is full of stay literal. Several events go out as parallel calls in one message.

3. **Emit a SELF-SUFFICIENT handoff** — complete enough that a fresh session can continue from it ALONE:
   ```bash
   director emit --type handoff --area <area> [--workstream <name>] [--refs <position-ulid[,...]>] - <<'DIRECTOR_EOF'
   <current position> · <the next 3–5 concrete steps, in order> · <every gotcha / constraint / in-flight state> · <dead ends: tried X, failed because Y>
   DIRECTOR_EOF
   ```
   Be thorough: PR / build / deploy state, branches, local-only commits, what's verified vs pending, any trap a fresh session must avoid — and the dead ends: paths already tried and abandoned, with why. Negative results are what stop the next session from re-walking them.
   **Which workstream.** The one you chose in step 1. If this session continued a live position, name the position in `--refs`, and add `--workstream <its name>` unless it is this checkout's default (`director emit` refuses otherwise and says which). If this session started new work and has not handed off on this line yet, the handoff is a root: omit `--refs`. A root retires nothing: every other session's position stays live. If this session already handed off on this line, this checkpoint continues that handoff: name it in `--refs` (with the same `--workstream`, if it had one).
   **Which refs.** Before writing, re-read the CURRENT positions: the injected Ground Truth is a snapshot from when this session started, and a parallel session may have handed off since. Run `director render` and read the `## handoffs` section (on a POSIX shell, `director render | sed -n '/^## handoffs/,/^## decisions/p'` prints just that section). That heading is always printed, with `(none)` under it when no position exists: if it is missing or render prints an error, the re-read failed, so STOP and tell me before emitting anything. `--refs` names exactly the position(s) this handoff replaces, plus any handoff YOU emitted earlier in this session on this same line; it retires exactly those and nothing else. A handoff you emitted for a different line of work is not this checkpoint's to replace: leave it out. Read every position you name in full with `director show <ulid>` (the digest truncates bodies), in a call that returns before you run the emit (not in the same command and not beside it in one parallel batch: you must see its output before you write the body), and carry over everything in it that is still true; if you cannot read one in full, STOP and tell me. A position on your workstream that appeared since your snapshot belongs to a parallel session: name it only if your body carries its whole content; otherwise leave it out and it stays live beside yours. A position you only started from but do not replace is cited by ULID in the body, never in `--refs`.
   **If the emit refuses** (exit 1 or 2, nothing written), read its lines and take the first remedy unless you know a later one fits. An error that says `append to log` or `fsync log` is not a refusal: the event may have been written, so run `director render` before any retry. **Its stderr:** `ℹ` lines are informational. The echo `→ <project> · <workstream>` (it ends with ` (checkout default: <name>)` when the handoff landed off the checkout default) followed by `handoff <ULID>: replaces …`, `handoff <ULID>: replaces nothing live …` or `handoff <ULID>: root …` confirms where the handoff landed and what it retired (`replaces` names only the positions that were live when you wrote). If that second line is missing, an older `director` binary wrote this handoff and its rules differ (there, a handoff without `--refs` sweeps every older position of its workstream): STOP and tell me. `root; N other live position(s) … stay live` is a fact, not an error. So is `replaces nothing live`, with or without the same tail: the position you named was already replaced or concluded, so this handoff retired nothing, and when another session replaced it both positions are live, by design. Only if this handoff was meant to continue one of those live positions, and this body carries that position's whole content, emit a corrected handoff whose `--refs` names that position and the new ULID (again with the same `--workstream <name>`, if you passed one).

4. **Confirm:** report the new handoff ULID and its workstream, run `director brief --project <repo-key>` (the repo-key the emit echo printed), and tell me plainly if anything important from this session could NOT be reliably reconstructed from the LOG — so I can fill the gap before the context is lost.
````

### 6.5 complete.md (replaces the whole file)
Four protections matter in this text. Each closes a way the ceremony could retire or resolve what belongs to another session: the target is never guessed; a workstream's backlog is not triaged wholesale; no position this session did not write is concluded without confirmation; and a retry re-confirms. The ceremony is prose a model follows, so what a test can pin is that those sentences survive into what each harness installs (§9.4, A4).
```
---
description: Close out a finished workstream by name — resolve what it completed, keep genuine follow-ups open, and conclude its positions. Targets the workstream you name, else the one workstream this session worked on. To pause work you will resume, use /director:handoff instead.
---

You are running the TERMINAL close-out for a workstream whose work is finished. Run it when a workstream is finished, never for one that will resume (that is `/director:handoff`). A finished workstream has no next action, so you must NOT write a handoff: it would leave a phantom resume point. Work through these steps in order.

**Target.** The workstream I named. If I named none: the workstream of the handoff(s) THIS session emitted or continued (the workstream name right after `·` on the echo of your own handoff, without any trailing `(checkout default: …)`, or the `[name]` of the position you continued), and only when that is exactly ONE workstream. If that is more than one workstream, or none, STOP and ask me which workstream to close. Never fall back to this checkout's default on your own: several sessions can share it, and closing it closes their positions too. If I say "this checkout's default", `director open-items --closeout .` prints its name in its first line. Run every `director` command from inside this repo.

1. **Confirm the target is finished; ask me if unsure.** A merged PR or a removed worktree is evidence, never a requirement: a planning or investigation workstream finishes in the main checkout. The name must match a `[<name>]` label under `## handoffs` in `director render`, or own items in step 2; if neither, STOP and ask me (a typo, or a close-out that already ran).

2. **List the candidates:** `director open-items --closeout <target>`. It prints the target's own open items in full (`<ULID> [risk:escalate] <body>`, or `(none)`), then at most 20 possibly related items from the target's former names and from other workstreams since it began (`<ULID> [<tag>] …`), then, only when more than 20 qualify, one overflow line naming the command that lists the rest, and, only when this checkout's default workstream is not the target and holds open items, a line counting them.

3. **Triage and recommend — resolve nothing yet.** Other sessions may share the target, and most of its own items may be theirs: triage only the items THIS session emitted or knows it finished, leave every other item untouched, and tell me how many you left. Triage them all only if I say so explicitly: naming the target, or confirming in step 1 that it is finished, does not say that every item on it is this close-out's. For each item you triage, decide from the diff / PR / branch / this session's context whether the work resolved it, one recommendation each:
   - resolved → *"<body> — resolved by this work (rec: close)"*
   - genuine follow-up → *"<body> — deferred follow-up (rec: keep)"*
   Present the possibly related items as a separate list: recommend closing only what this work demonstrably completed; when unsure, keep it open. If an overflow line shows, ask me before listing more.

4. **Wait for my confirmation**, then resolve ONLY the items I confirm as done: `director resolve <ULID>` (copy the exact ULID from step 2 — never invent or reconstruct one; `resolve` rejects any id it did not surface, and works across workstreams). Leave every genuine follow-up OPEN: the log is shared, so later sessions inherit it.

5. **Show me the target's positions and apply this confirmation rule.** List to me every live position of the target (its `[<target>]` lines under `## handoffs` in `director render`), and say for each whether THIS session wrote it. A position this session did not write may be another session's resume point, even if this session continued it. If there is more than one position, or any that this session did not write, WAIT for me to confirm which to conclude. With exactly one position, and this session wrote it, go on.
   Then emit ONE summary note tagged with the target, its body on stdin as a quoted heredoc (`- <<'DIRECTOR_EOF'` … `DIRECTOR_EOF`):
   - with the single position this session wrote, or positions I confirmed: `director emit --type note --area <subsystem> --workstream <target> --conclude <those live ULIDs> -` with `<target> complete — <what shipped or was decided>`; `--conclude` retires exactly those positions and nothing else;
   - with none (a workstream that emitted only items): the same note without `--conclude`.
   Give `--conclude` once (one comma-separated list) and put every flag before the body `-`.
   **If `director emit` refuses a ULID as not a live position,** another session replaced it after your listing. Re-run `director render`. Positions I confirmed that are still live stay confirmed. Any position that was not in the list I confirmed, including the one that replaced the refused ULID, is NEW to me: show it to me and wait before you name it. Never put a ULID in `--conclude` that I have not seen.
   After the note is written, run `director render` once more: a `[<target>]` position that appeared since your listing means a session is still working on it, so tell me and do not conclude it.

6. **Confirm to me plainly:** which items you resolved, which stay open, which positions the note concluded, which live positions of the target you left alone, and the note's ULID. Do NOT emit a handoff event.
```

**The pinned sentences** (exact substrings; none contains a command name, so the per-harness command rewrite at codex.go:235 and opencode.go:255 leaves them intact):
1. `If that is more than one workstream, or none, STOP and ask me which workstream to close.`
2. `Never fall back to this checkout's default on your own`
3. `triage only the items THIS session emitted or knows it finished`
4. `WAIT for me to confirm which to conclude`
5. `Never put a ULID in \`--conclude\` that I have not seen.`

### 6.6 adopt.md:7
Replace "Then run `director open-items` (from that directory) and keep the list" with "Then run `director open-items --all` (from that directory) and keep the list".

### 6.7 skills/director/SKILL.md (exact replacements)
- **:64-67** → `  \`/director:handoff\` is the command a person runs at a boundary of work that will resume; \`/director:complete <workstream>\` closes out a finished one.`
- **:71-75** → `- A finished **self-contained task** (a PR review, a one-shot investigation) records its **outcome as a \`note\`** — a handoff is only for work that *resumes*, and starting a task needs no event at all.`
- **:92**: the handoff example's refs become `--refs <the position(s) this replaces>`.
- **:95-113** (the heading line and the first two bullets; today's heading counts "two reserved ref meanings and one explicit flag") →
  ```
  Three reserved meanings, all load-bearing:

  - A `handoff` whose `--refs` names handoff(s) REPLACES exactly those positions and nothing else; all named positions must belong to one workstream, and when that is not this checkout's default the handoff states it with `--workstream <name>` (`emit` refuses otherwise, writing nothing). Name the position(s) you continued plus any handoff you emitted earlier this session on the same line; read each in full first. A position you only started from is cited in the body. Only the first handoff of new work omits `--refs`: a root retires nothing, so other sessions' positions always stay live.
  - `director emit --type note --conclude <handoff-ulid,...>` CONCLUDES exactly those live positions (they leave the digest, staying in the log): `/director:complete`, or a deliberate move of a position you wrote; ask the human before concluding one another session wrote. A note's `--refs` may not name a handoff, or an id the log does not hold: `emit` refuses it and writes nothing, so cite the ULID in the body. Put every flag before the body (or the stdin `-`) and give `--refs`, `--conclude` and `--workstream` once each.
  ```
  The third bullet, :114-118 (decisions), is unchanged.
- **New subsection** before "Routing rule" (:126):
  ```
  ### Workstreams
  A workstream is the name a line of work carries. By default it is this checkout's. When several long-running lines of work share a project, each chooses its own name before its first event (`--workstream <short name for what it does>`) and passes it on every emit, items and decisions included. At session start, Director lists the live positions under `## handoffs` and a `## Resume choice` block: continue the workstream your request belongs to by naming its position in `--refs`; ask the human if it is unclear. Several positions under one name are parallel sessions, or an older one a later handoff left unnamed: replace only what you continued; if one looks covered by a later one, tell the human.
  ```
- **:122-124**: only the sentence that begins mid-line at :122 with "When your injected state shows **several** resume points" and ends at :124. The start of :122 ("do not supersede it.") stays. The sentence becomes `When your injected state shows several positions under one workstream, they are parallel sessions' positions, or an older one a later handoff left unnamed: replace only the one(s) you continued; if one looks covered by a later one, tell the human.`
- **:141**: "surfaces in the cockpit's **Needs-you** band" → "is marked `[risk:escalate]` in the digest and counted as need-you in the session banner".
- **:144-146** → `There is no \`done\` kind. "What's done" belongs in the \`handoff\` body when the work resumes, or in the task-outcome \`note\` when it doesn't.`
- **:150-153**: the echo is now `→ <repo-key> · <workstream>` (it ends with ` (checkout default: <name>)` when the event landed off this checkout's default), and for a handoff a second line, `handoff <ULID>: replaces …`, `handoff <ULID>: replaces nothing live …` or `handoff <ULID>: root …` (a concluding note prints `concludes …`). `replaces` names only the positions that were live when the handoff was written; `replaces nothing live` means the positions it named were already replaced or concluded, so it retired nothing. If the project is not the one you expect, your cwd drifted and the event landed in the wrong log.
- **:166**: "`render`, `status`, and `brief` list open-items" → "`render` and `open-items --all` list open-items" (`brief` prints no ids: brief.go:112).
- **:170**: "run `director status` (or `render`/`brief`)" → "run `director open-items --all` (or `render`)".

### 6.8 Docs (old → new pointers, from a grep at b41c438)

**Corrections made when the docs step was ordered (2026-11-28), which override the entries below:**
- docs/dogfood.md is a frozen record (docs/README.md says so) and is not edited.
- The "Sessions Director stays out of" paragraph also lists headless Copilot CLI and `opencode run` runs among the sessions Director does not recognize, and says doctor counts only the starts Director muted itself: a `DIRECTOR_DISABLE` start leaves no trace.
- docs/getting-started.md:562 and its Codex section do change: they name the shared Codex service beside OpenCode 2.
- In the json-projection spec, the high-water mark is "a schema-1 note's high-water mark".
- Line pointers that were off: README :85-93 and :414-416; getting-started :113-116, :138-146 and :471-496. Also in scope, though not listed: README :141, :286 and :338; getting-started :156-157, :342 and :480-481.
- Section 8 becomes one README section, `## Upgrading to v1.24.0`, with `### What an old binary sees` and `### Rolling back`: doctor's messages point at those names.
**README.md:**
- **:211 DISABLE row** → keep today's row (README.md:211: "Hooks only: the CLI keeps working") and append: `Never set it on a run that can start a shared OpenCode 2 or Codex service: each runs its hooks in its own environment and passes the value to every session it serves.`
- **:281**: add `[--workstream <name>]` to the synopsis.
- **:288** → `\`emit\` prints the **new event's ULID to stdout**: note it; that is the id used to \`--refs\` or \`resolve\` the event later. Reserved meanings: a \`handoff\`'s \`--refs\` replaces exactly the named positions (one workstream's; \`--workstream <name>\` when it is not this checkout's default) and nothing else; a \`note\`'s \`--conclude\` concludes exactly the named live positions; a \`decision\`'s \`--refs\` supersedes the named decisions. A root handoff (no \`--refs\`) retires nothing.`
- **:290**: the echo lines as in §4.1.
- **:317-320**: the `status` row becomes "deprecated alias of `brief`"; `open-items` gains `--all` and `--closeout <ws>`.
- **:326-328 "Fleet lifecycle"** → keep the section, rewritten: hooks keep the fleet rows; `register`, `heartbeat` and `done` are retired stubs; there is no cockpit. The idle, dormant and gone states that today's section describes through the `status` cockpit are removed.
- **New paragraph in that section, "Sessions Director stays out of":**
  ```
  Director injects nothing into, and keeps no fleet row for: Claude Code print-mode runs (`claude -p`) and anything started with `DIRECTOR_DISABLE`. It also injects nothing into a subagent and runs no guard or nudge for it. On Claude Code and Codex a subagent's tool calls still mark the parent session as active in that checkout, for up to 4 hours after the last one (the parent's next turn end, or on Claude Code its exit, archives that row sooner, unless a later subagent call recreates it), so a session that opens there in that time gets the "Other sessions" note; like any call, they write `.director/` into the subagent's checkout. There is no opt-in for a headless run, including one a tool drives for a human: resume it interactively to get the injection. Every muted session can still run every `director` command. Director does not recognize these, so it mutes them only when their launcher sets `DIRECTOR_DISABLE`: Claude Code background and daemon sessions, team teammates running as their own process, and sessions hosted by an Agent SDK application; every headless Codex run (`codex exec`, `exec fork`, `exec resume`); Codex threads that another tool starts through the Codex app-server. Interactive OpenCode 2 and Codex sessions on a shared service cannot be muted one by one. `director doctor` reports how many recent session starts Director stayed out of.
  ```
- **:338 handoff lifecycle** → `active → superseded (a later handoff naming it in \`--refs\`: exactly the positions named, same workstream) or concluded (a note's \`--conclude\`); schema-1 events written by older binaries keep their legacy sweep rules for schema-1 positions only`.
- **:341-342**: drop the cockpit and `done` wording.
- **:348**: the sentence that teaches the removed auto-route ("`/director:handoff` is the one boundary command: in a worktree whose PR is already merged and whose tree is clean it runs the `/director:complete` close-out instead of writing a resume point (running `/director:complete` directly stays valid), and a finished one-shot task such as a PR review takes a `note`, never a handoff.") → `\`/director:handoff\` checkpoints work that will resume and \`/director:complete <workstream>\` closes out a finished workstream; a finished one-shot task such as a PR review takes a \`note\`, never a handoff.`
- Also: :74, :81, :85-90, :113, :116, :130, :226-228, :249-261, :353 (its first sentence only: "A workstream's id is …" becomes "A checkout's default workstream id is …"; its fleet-row sentences stay), :357, :403, :414-415.
- (Deferred, §0.1) Also: :182, :192, :383-385.
- **New section "What an old binary sees"** (text in §8).

**getting-started.md:**
- **:523-547** → `### Several positions, several workstreams`:
  ```
  `director render` can list several positions, under one workstream or under several. Under one name they are parallel sessions that both handed off, or an older one a later handoff left unnamed; Director keeps both, and a later handoff replaces only what it names. If one looks covered by a later one, a session tells you; it never concludes it on its own judgment. Under several names they are separate lines of work. A handoff never retires a position it does not name, so starting your own workstream with `--workstream <name>` beside other sessions is safe. To close a finished line, run `/director:complete <workstream>`.
  ```
- **:562 troubleshooting row**: no change; today's row is already correct.
- **:565-567 (fleet rows)**: delete.
- Also: :9, :79-80, :114, :138-145, :214, :328, :375, :394-416, :441, :472-495, :499-521, :568.
- (Deferred, §0.1) Also: :190, :197, :258-263, :310, :383-390, :579.

**why-director.md:**
- **:22**: three views become two: `render` (the machine digest) and `brief` (the human re-orientation view).
- **:24** (the removed auto-route) → `- \`/director:handoff\` is the command to run when pausing a workstream: it records the resume point. \`/director:complete <workstream>\` closes out a finished one, with human confirmation of its open loops.`
- **:36-40**: drop `status` and the cockpit.
- **:55**: "a cockpit band for items that need you" → "a need-you count in every session's banner".
- **:77**: "by reading `brief` and `status`" → "by reading `brief`".
- :79 uses "cockpit" for something else (a long-lived session acting as one) and stays.
- **:92**: "one hub, many repos, one cockpit" → "one hub, many repos, one brief".

**Other files:**
- **dogfood.md:** :13.
- **docs/README.md:** :8 ("→ cockpit" becomes "→ brief").
- **site/index.html:** :361 → `The log collapses deterministically into the machine digest and the human brief. Every session and the human read the <em>same</em> picture, byte-identical, verifiable.`
- **docs/specs/2026-09-14-json-projection-design.md:**
  - :119 → `removed by a Note conclusion (exactly the Handoffs it names; for a schema-1 Handoff also the workstream's high-water mark); or removed by a later Handoff of the same workstream that named it, or for a schema-1 Handoff claimed through the implicit legacy rule`;
  - document `newer_schema_events` (omitempty) near :160-171;
  - :222-225: the fixture list adds era cases.

## 7. Removals (with file:line)
> **Deferred (§0.1): not built in v1.24.0,** with three exceptions: emit.go:147-353 and store.go:75-79 belong to the cutover step (§4.1); the items WO2 already removed are done; and §10 rule 5 assigns some of the stale comments to the hooks and cutover steps. The rest of this section is the design for a later release.

- **Whole files:**
  - internal/fleet/ (fleet.go, liveness.go, branchalive.go and their tests);
  - internal/render/status.go and status_test.go. They stay until the removals work order: `render.IdleAfter` and `render.DormantAfter` (status.go:19-20) are read by the old payload (sessionstart.go:273, :511) until WO6;
  - cmd/director/fleetcmd.go, after the §4.7 stubs replace it.
- **Code:**
  - context.go:7, :42-54;
  - adapter.go:25, :47-60;
  - sessionstart.go:13, :118-125, :145-168, :251-287 (rewritten), :488-536, :538-599 (rewritten);
  - posttooluse.go:12, :47-57;
  - stop.go:13, :121, :142, :161, :176-200;
  - sessionend.go:8-28 (rewritten);
  - emit.go:147-353;
  - projection.go:108-127 (`runStatus`; the alias replaces it);
  - main.go: the dispatch at :71-76 and :81-82 is **replaced** by the stubs and the alias (§4.7), not removed; the usage lines :123 and :129-133 are removed;
  - internal/adopt/adopt.go:19, :90-98;
  - director.js (§5.9).
- **Stale comments and strings:**
  - stderrguard.go:29; id.go:2;
  - event.go:35-36 ("`done` is fleet-liveness only");
  - internal/hook/disable.go:8-21: no change. The CLI refusals are dropped (§0.1), so its "scoped to hooks only: the CLI verbs (emit, resolve, render, ...) keep working" stays true;
  - store.go:75-79 (the emission-survives-a-read-broken-log promise gains its exceptions, §4.1);
  - store.go:259 and brief.go:158 ("fleet.dirTrulyAbsent");
  - installcmd.go:47 ("status");
  - doctorcmd.go:119, :665;
  - main.go:1-2 ("the only sanctioned writer of Director's log and fleet surfaces");
  - render.go:38 and :133-136, :142-146 (the "un-consolidated" stack and "the resume-point block below the digest ... take their union"); brief.go:94-100;
  - projection.go:129-131 and the flag help at :135 ("fleet altitude", "default: whole fleet"; §4.5);
  - stop.go:17-20, :110-115, :158-160, :166-168 and the health text at :172 ("row kept live");
  - sessionend.go:8-20; posttooluse.go:39-41, :43-46, :51-54;
  - sessionstart.go:18-26, :98-103, :214-234, :262-271, :355, :406, and :423-425 and :455-456 ("never state": the flavor now selects mute rules and session files); health.go:13-15 ("every Dispatch outcome" is logged: a muted hook logs nothing, §5.4);
  - adapter.go:109-110 ("skip its fleet bookkeeping").
- **Tests to rewrite or remove.** §10 assigns each to the work order that breaks it. The census:
  - hook_test.go, fleet expectations: `TestSessionStartInjectsGroundTruth` (:370-372), `TestSessionStartThrowawayDoesNotRegister` (:425-437), `TestSessionStartRegistersBranchForGone` (:444-479), `TestStopAlreadyArchivedRowIsQuietSuccess` (:802-837), `TestStopPayloadWithNonStringLastMessageStillParses` (:1138-1147), `TestStopBlockKeepsFleetRowLive` (:1250), `TestStopAllowArchivesFleetRow` (:1283), `TestSessionEndArchivesFleetRow` (:1317), `TestSessionEndAlreadyArchivedRowIsQuietSuccess` (:1359), `TestSessionEndResolveFailureDegradesToLog` (:1394-1414), `TestPostToolUseDisabledByDefault` (:1433-1437), `TestPostToolUseThrowawayDoesNotHeartbeat` (:1443-1456), `TestSessionStartCopilotDialect` (:2998-3001), `TestStopCopilotSkipsEmitGuard` (:3039-3060); the helpers `fleetRowExists`, `slugForMatch` and `fleetArchivedRowExists` (:1736-1800) go with their last caller;
  - hook_test.go, tests of the old payload that get a sibling's fleet row by dispatching a SessionStart: `TestSessionStartCloseOutNudgeForGoneSibling` (:571, the row at :583-588), `…SkipsZeroItemGone` (:632, :640-643), `…ScopedToRepo` (:704, :710-713), `TestSessionStartConcurrentSessionNote` (:2790, :2808-2811, :2819-2823) and `TestSessionStartConcurrentNoteForThrowaway` (:2850, :2862-2866); `…CloseOutNudgeFailsOpen` (:671) does not depend on a row;
  - disable_test.go: `TestDispatchDisabledIsInert` (:58-101), which seeds a fleet row by dispatching a SessionStart (:82-85);
  - hook_test.go, protocol and guard strings (:319-366, :764-769) and payload blocks (:306-311, :402, :513, :599-626, :2667-2718), and two leftover wordings (:2726, :2767 "un-consolidated");
  - status_test.go;
  - closeout_routing_test.go (`TestDoneWorkstreamRouting`; keep and extend `TestOpenItemsWorkstreamTargetsSibling`);
  - stderrguard_test.go:124-134 (the `runDone` block of the suppressed-stderr test: a compile break once fleetcmd.go goes, and `done` no longer fails);
  - adopt_routing_test.go and adopt_test.go (fleet row);
  - handoff_route_test.go (the route is removed: replace with a test that no installed copy names `gh pr view`);
  - complete_conclude_test.go (rewrite against §6.5, plus the A4 pin);
  - emit_test.go: `TestRunEmitImplicitHandoffWarns` (:78), `…HandoffWarningNeedsALivePosition` (:285), `…ImplicitHandoffRecovery` (:420), `…NoteConclusionConfirms` (:508), `…NoteConclusionRecovery` (:680), `…RoutingEcho` (:24, rewrite), `TestRunEmitConclude` (:962, exact semantics), `TestRunEmitNoteRefsRefuseHandoffs` (:815, new text);
  - render_test.go:657-699 and brief_test.go:183-196 (the stack marker);
  - event_test.go:95;
  - director.smoke.mjs: every scenario and assertion on Stop (the ordering scenarios from :1141 on, and the Stop assertions at :393-409, :501-533, :664-719 and :775-809);
  - test/integration/integration_test.go:199-236 (`TestT3ResumeAcrossCompaction`: `register` at :206 and :215, `status` at :229).
- **Canary:** hack/canary/opencode/director-live.sh. Its ROW verdict is fleet-based throughout (e.g. :12, :310-340, :435-439, :471-503); replace it with a session-record check.
- **Data:** `<hub>/fleet/` is left on disk unread. The docs say it can be deleted.

## 8. Upgrade and rollback guidance (becomes a docs section; generic)

**Before you upgrade,** do three things. They are what makes a rollback exact:
- **Checkpoint and close every running session.** One `director` binary serves every hook of every session, so the first event any session writes after the upgrade is a schema-2 event.
- **Keep a copy of the old binary.**
- **Copy the hub's `projects/` directory aside.** A restore puts back `projects/` only, never the whole hub directory: other things may live beside it.

1. **Upgrade every `director` binary** a hook or shell can reach. `director doctor` names each one that is older than v1.24.0 or whose version it cannot tell. Do this first: if a harness loads `skills/director/SKILL.md` or the commands straight from a checkout (a symlink into a clone), the new texts arrive when that checkout moves to the new release, and they are true only with the new binary.
2. **Run `director install` again with the targets you wired** (`--all` only if you wired all four harnesses: it wires every one). It refreshes commands, skills, the OpenCode plugin and the shims.
3. **Restart or `/clear` running sessions.** They hold the old protocol text. Until then, their handoffs through the new binary are either exact replacements, or roots that retire nothing, or refusals that write nothing. Never a sweep of a schema-2 position.
   - **A close-out run from an old copy of the close-out command** (step 2 not done yet, or a session that loaded the old text) concludes only the position it names, and the old text names the newest one. Under the old rules that also retired every older position of the workstream; under the new rules the older ones stay live. Nothing is lost: the old text's own check that the target shows no resume point then stops and asks. Run step 2 and close out again with the new command.
4. **Update anything else that restates the old rules.** Skills, memory files and instruction files of your own (or of tools you run on top of Director) may still say that a handoff without `--refs` retires every older position, or that a conclusion retires everything older. A session that reads that will keep avoiding handoffs beside other sessions. Search for those phrases and fix them.
5. **Run `director doctor`:** binaries, stale copies, recent late schema-1 writes, newer-schema events, and the count of session starts Director stayed out of.
6. **Existing positions stay correct.** Stacked positions on a checkout default keep working: each session continues its own with `--refs`, which retires exactly that one.
   - Naming lines is optional and happens at a session's next checkpoint. Choose the name first, emit the handoff as a root with `--workstream <name>` (the body carries the whole position), then, for a position this session wrote, `director emit --type note --workstream <name> --conclude <old ULID> -` (ask the human before concluding another session's).
   - Do this only after that line's other running sessions have checkpointed.
7. **Old or finished lines:** close them with `/director:complete <workstream>`. The note is tagged with that workstream.
   - Run `director open-items --all` once. Close tags you recognize that never held a handoff with the same command (an item-only close-out).
8. **"What an old binary sees"** (docs text): `An older director reads schema-2 events without checking them and folds them by its own rules: a schema-2 handoff with no refs looks like a sweep of older positions on its workstream, and a schema-2 conclusion looks like a high-water mark that retires older positions. Its digest, injected at session start as authoritative, is therefore wrong for those workstreams. Its own writes are schema-1. An upgraded director never lets them sweep a schema-2 position; the older director, in its own view, lets them sweep schema-2 positions too. Upgrade every binary; on a synced hub, run one version everywhere.`
9. **Rollback:** the log never changes, so downgrading runs. But after the first schema-2 write, the old binary's view is the stale view above, for good. Re-upgrading restores exact semantics for schema-2 positions; a schema-1 position swept while downgraded stays swept. There is no way to "un-version" events. **To return to the exact earlier state,** first checkpoint and close every running session (one still running can write a schema-2 event into the restored log, and the old binary then misreads it), then restore the copy of `projects/` taken before the upgrade, then reinstall the old binary and run its `director install` with the same targets. Every event written since the copy is lost. **Order matters when a harness loads the skill or the commands from a checkout:** return that checkout to the old release first, then the binary. New texts with an old binary is the one unsafe mix: the texts say a handoff without `--refs` retires nothing, and the old binary sweeps.

**Release: v1.24.0, a minor release.** The module path has no `/v2` suffix (go.mod:1) and `go install …@latest` is a documented install path (docs/getting-started.md:55-58). A v2 tag on a module path without `/v2` does not belong to the module, so `@latest` does not select it (the Go modules reference at go.dev/ref/mod: the go command only considers version tags that could belong to the target module; read, not tested here: `go list -m -versions` against a scratch tag would settle it). Users installing that way would stay on the previous release, which is the stale-binary case this section warns about. So the release stays on the v1 line and the module path does not move.

**The release notes must carry four things,** because a minor number will not announce them:
1. **Changed handoff semantics:** a handoff retires exactly the positions its `--refs` names; a handoff without `--refs` is a root and retires nothing; a note's `--conclude` retires exactly what it names; continuing a named workstream takes both `--refs` and `--workstream <name>`; `emit` now refuses foreign, spanning and handoff-less `--refs`, a note ref to an id the log does not hold (a link to another project's event goes in the note's body), and a `--refs` holding no id on any event (exit 2; it used to exit 0).
2. **Retired verbs:** `register`, `heartbeat` and `done` are one-line stubs; `status` is a deprecated alias of `brief`; all four go in the next release.
3. **Sessions Director now stays out of:** the README paragraph of that name (§6.8), including the sessions it does not recognize and that launchers must mute.
4. **Downgrade limits:** steps 8 and 9 above, verbatim.

## 9. Test plan
### 9.1 Fold
- F1-F26 (§3.6), each also permutation-tested.
- **P1, a seeded mixed-era property test** (`TestFoldMixedEraProperty`, internal/render). Every real log available is schema 1, so the legacy replay (§9.5) says nothing about mixed eras, and F1-F26 are hand-picked. P1 has three parts: two reference folds and a generator.
  - **Reference 1, `foldV1Reference`: a frozen copy of today's fold.** The `b41c438` `Fold` (fold.go:219-394) is copied into a test file (`fold_v1_reference_test.go`) together with the helpers it calls (`retire` :82-90, `isCloseMarker` :95-97, `conclusion` and `concludedBy` :99-120, `nextImplicit` :126-137), each renamed with a `v1ref` prefix so that later edits to the live helpers cannot reach it. Its header says it is frozen at `b41c438` and is never edited. It is the v1 oracle.
    - The oracle that exists today is not usable for this. `legacyWinners` (fold_test.go:836-869) models the rule from before explicit supersession: one winner per workstream. Its generator never lets a handoff name a handoff (fold_test.go:786-812), and its test requires `SupersededHandoffs` to be empty (:778-781). Explicit refs are valid v1 shapes today (fold.go:317-326): for R¹ < A¹ < B¹ with A and B both naming R, today's fold keeps {A, B} live and that oracle says {B}. `TestFoldLegacyEquivalenceProperty` (:757) stays as it is, a separate and narrower property.
  - **Reference 2, `bruteForceFold`: a direct transcription of §3.1-3.2.** It builds H, S, C1, C2, M1 and I1 as literal sets with nested loops, decides `live(h)` by the formula, and computes each attribution of §3.2 as "the lowest id among the candidates". It shares no helper with fold.go (not `retire`, not `nextImplicit`) and makes no sorted pass. It is written from the text of §3, not from the implementation.
  - **Generator, `mixedEraLog(r)`.** In-memory events (no store: Append validates and would refuse versions 0 and 3), 1 to 3 workstreams, 1 to 14 events, synthetic ascending ids as in fold_test.go:800. Each event is stamped 0, 1, 2 or (rarely) 3. It must produce:
    - handoffs with no refs, in both eras;
    - **handoffs naming earlier handoffs of their own workstream, in all four era pairings** (v1 names v1, v1 names v2, v2 names v1, v2 names v2), one or two refs each, including two handoffs naming the same parent (the F2 and F23 shapes);
    - handoffs naming a handoff of another workstream, their own id, a higher id, a non-handoff, and an id the log does not hold (all inert, §3.1);
    - notes naming handoffs of either era on any workstream, in both note eras, including two notes of different eras naming the same handoff in either id order (the F14 shape);
    - notes naming non-handoffs and unknown ids; decisions with refs; open-items with close-markers.

    The test counts these shapes over the whole sweep and fails if any one never occurred, so a later change to the generator cannot quietly empty the property.
  - **Seeds and size:** fixed seeds 1, 42 and 2026, 2,000 logs each. Each log is folded from a shuffle.
  - **Assertions on each log:**
    1. **v1 identity.** `Fold` of the log's era-1 events alone deep-equals `foldV1Reference` of the same events, on the whole Projection (with `NewerSchema` 0).
    2. **Mixed-era correctness.** `Fold` of the whole log equals `bruteForceFold` on the resume stack of every workstream, on `ConcludedHandoffs` and `SupersededHandoffs`, and on the `Retired` entry (By and verb) of every handoff. Its `Decisions`, `OpenItems`, `Notes`, `Handoffs` and non-handoff `Retired` entries equal `foldV1Reference` of the whole log: those rules have no era. `NewerSchema` equals the count of version-3 events.
    3. **Named retirement.** For every off-stack handoff h with era(h) ≠ 1, `Retired[h]` exists and the event it names in `By` has h in its refs. This is the assertion that catches era-1 attribution leaking onto a v2 handoff (the unguarded Pass 2 of §3.3): such a leak names a mark, not an event that named h.
    4. Every off-stack handoff of either era has a `Retired` entry, so `LifecycleOf` never errors (lifecycle.go:81-85).
    5. A second, different shuffle folds to the same Projection.
- `go test ./internal/render -run 'TestFoldEra|TestFoldMixedEraProperty|TestFoldLegacyEquivalenceProperty' -race`.

### 9.2 CLI cases (cmd/director, temp hub)
- **C1:** an explicit same-workstream handoff retires exactly as today. **C2:** a ref-less handoff is a root, with the echo `handoff <ULID>: root` or `handoff <ULID>: root; N other live position(s) on [<ws>] stay live`; the echo offers no recipe.
- **C3:** lone foreign refs exit 2 and the log is byte-identical. **C4:** spanning refs exit 2. **C5:** P = ∅ exits 2.
- **C6:** a valid parent plus an unknown id appends, with the unresolved line, which says the id is an unresolved cross-link in `--refs` that retires nothing in this log as read, and not that it was kept. The log it was printed for agrees: the id is not in it, and the fold after the append retires nothing and shows nothing live under it.
- **C7:** `--conclude` one of two live positions: the other stays live. `--conclude` naming a position that another handoff replaced since the listing exits 2 with the :435 text, the log is byte-identical, and the replacing position stays live (the retry case of §6.5).
- **C8:** the full log-read matrix, including an unreadable log.
- **C9:** a note `--refs` naming a handoff exits 2, with the new text.
- **C10:** `--workstream` charset, `.` and `..` refused; a 200-char valid name accepted.
- **C12:** an already-retired parent prints the replaced line and no unread line. A ref already replaced by a live position outside the refs prints the replaced line, which states that position is live in the log as read and that naming the ref retires nothing more, and nothing about it being live beside, or after, this handoff. A ref already replaced by a position that is itself in the refs prints the "no longer live (superseded by ...)" form, which claims no liveness. In both cases the position was not live in the log as read, so the echo does not list it: with the live replacement in the refs the echo is `replaces <that replacement>` only, and with the replaced ref alone it is `replaces nothing live`, followed by the count of the other live positions (the replacing one among them) in the same words as the root form. The scenario: P, then Q refs P, then a stale session emits R refs P: Q and R are both live.
- **C13:** continuing a 93-char existing workstream from another checkout: the guard's `--workstream <L>` retry appends.
- **C14:** lone-foreign remedy order: drop-and-cite always comes first, then read-in-full and `--workstream <L>`. No text says "printed with director show".
- **C15:** the spanning text leads with drop-and-cite.
- **C16:** W ≠ L leads with "fix --refs" and lists live positions on W; continue-L never appears.
- **C17:** with a schema-3 event in the log. The case is split across the work orders that build its parts (§10):
  - (a) fold: `NewerSchema` counts it;
  - (b) the `render` digest line and the JSON `newer_schema_events` appear;
  - (c) exit 1, log unchanged: handoff with refs, note with refs or `--conclude`, decision with refs, `resolve`, `promote` (the message carries N from the typed error); these append: ref-less handoff (with its `⚠` line), open-item, ref-less decision, ref-less note;
  - (d) the SessionStart preamble is swapped.
- **C18:** `register`, `heartbeat` and `done` each print their one line, exit 0, and write nothing. `status` prints its deprecation line on stderr, and its stdout and exit code equal `brief`'s for the same arguments (`--project` included).
- **C19:** `--closeout`:
  - own items in full;
  - >20 former items plus 3 window items: both classes shown by quota, class F first, highest ULID first inside each;
  - the overflow line, with K the number of candidates not listed;
  - the D count line;
  - a former-name chain across two moves; more than five former names print five and `(+K more)`;
  - t0 over T ∪ former(T): a line moved off D still lists an older item on a third tag;
  - D excluded from the classes;
  - **D's notes are not followed:** with a D-tagged v2 note concluding a handoff of an unrelated workstream X, X is not a former name of a line that moved off D;
  - T = D: former names are `none`, and other workstreams' items come through the window;
  - an item-only target;
  - `--closeout .` resolves D and prints its name;
  - the same log run from a non-default checkout: the main default appears as a former name under the class-F quota;
  - an event of T whose id does not parse and sorts lowest is skipped: t0 is the lowest parseable id; with no parseable id the header says `no window` and class W is empty; a resolved item of T that sorts lowest still sets t0, though the Projection no longer holds it.
- **C20:** a parent above the new id prints the skew line, which says this handoff does not retire it; `replaces` lists only the parents below the new id that were live in the log as read (a parent below the new id that a note or handoff sorting above it had already retired is not listed, although the fold including the new event credits it to the new id), and when none was live the line is `replaces nothing live`; when every parent is above the new id the echo's second line is the `root` form, never `replaces` with an empty list. The skew line adds that the parent is live only when the fold including the new event shows it live: a parent still live gets the claim, and one that a note concluded after it was written (a handoff written while the clock ran ahead, the clock corrected, the note, then a new handoff naming it), or that another handoff superseded, gets none. When the log cannot be read after the append, no skew line carries the claim.
- (Deferred, §0.1) **C21:** OpenCode `show` with an unwritable `reads/`: exit 0, no stderr.
- **C22:** the §6.5 note templates (with and without `--conclude`) are accepted by emit (extends `TestCompleteCommandTemplateIsAcceptedByEmit`, emit_test.go:1322).
- **C23:** a decision with refs on an unreadable log exits 1.
- **C24:** an invalid D from a hand-edited `.director/workstream-id` (a bad character, `.` and `..`) exits 1 with the remedy, on `emit`, `resolve` and `promote`; an `emit --workstream <name>` from that checkout appends.
- **C25:** `open-items --all` lists every tag.
- **C26:** a note `--refs` naming an id the log does not hold exits 2 and the log is byte-identical.
- **C27:** `--workstream ""` exits 2; a repeated `--workstream` exits 2 with no comma-list remedy.
- **C34:** `--refs` passed with no id (empty, a lone comma, spaces) is refused with exit 2 and nothing written, on every event type; no `--refs` at all is still a root.
- (Deferred, §0.1) **C28:** a receipt filed under another project's `reads/` counts at emit; an unreadable project dir is skipped.
- **C29:** `show`'s first two lines for a handoff are `<ULID> handoff…` and `workstream: …` (the contract the deferred receipt hook matches).
- **C30:** the brief age line skips a position whose id does not parse, and is absent when the newest id does not parse.
- **C31:** a CLI health line that cannot be written prints nothing. A refused or failed emit writes no health line. When the append fails after the pre-append report was printed, the report stays on stderr because it was true of the log as read, and nothing after the append (echo, notices, warning, health line) is printed or written.
- **C32:** `open-items` flags: any two of `--workstream`, `--all` and `--closeout` exit 2; `--closeout ""` and `--workstream ""` exit 2 with their messages; `--workstream .` is a literal name and lists `(none)`.
- **C33:** doctor: a schema-1 event above the first schema-2 event warns when its id time is within 14 days and does not when it is older; the mutes line counts `muted:` SessionStart lines by reason and names the date it counts from (7 days back, or the oldest line read when the tail is shorter); with no counted start it is absent; no doctor test executes a `director` binary (the probe is injected).

### 9.3 Hook cases (internal/hook, internal/session)
- (Deferred, §0.1) **K1:** the record is created at start; a touch is Chtimes plus `.ended` removal; a touch never creates; SessionEnd without a record writes nothing; GC at 14 days removes a group with no marker; **a group that holds `.muted` survives GC at any age** (a 30-day-old marker-only group is still there, and a `compact` for that id with an unreadable line 1 is still muted).
- (Deferred, §0.1) **K2:** generation:
  - (Deferred, §0.1) a reset-source start invalidates the session's receipts in **two projects** at once; `resume` keeps them;
  - (Deferred, §0.1) the generation is the file's maximum: appending an older timestamp changes nothing;
  - (Deferred, §0.1) a missing or unreadable `.gen` makes receipts untrusted, never valid;
  - (Deferred, §0.1) **a reset-source start whose append fails removes `.gen`,** and a receipt from before that start no longer counts: untrusted when the failing start is muted or its Resolve fails, older than the new generation when the start goes on to write the record (seeded: a `.gen` holding an old timestamp, a receipt after it, then the failing start). The append and the removal sit behind package-level function variables so the test can fail them without permission tricks, which do not fail for root or on Windows;
  - (Deferred, §0.1) when the removal fails too, the old maximum stands: the stated residue, pinned;
  - (Deferred, §0.1) **a muted start at a reset source advances an existing `.gen`** and creates none when there is none: Claude Code `compact` under the print-mode pair; Codex `compact` under a marker with the id proven;
  - (Deferred, §0.1) **a reset-source start whose `identity.Resolve` fails** (a cwd outside any repository) still advances an existing `.gen` and writes no record; **Codex, id unproven** (unreadable line 1, `compact`): an existing `.gen` is not advanced, none is created, no record is written, and `.ended` and `.muted` are untouched;
  - (Deferred, §0.1) a Codex rule-1 subagent start appends nothing;
  - (Deferred, §0.1) OpenCode: a second `startup` with a record present appends nothing; `compact` appends; `compact-handover` appends nothing.
- (Deferred, §0.1) **K3:** CC receipts by output match:
  - (Deferred, §0.1) a `show` header pair records;
  - (Deferred, §0.1) `agent_id` set records nothing;
  - (Deferred, §0.1) a non-handoff `show` records nothing;
  - (Deferred, §0.1) `--json` records;
  - (Deferred, §0.1) a handoff emit's echo pair records, in each of the `replaces`, `replaces nothing live` and `root` forms; a decision emit records nothing;
  - (Deferred, §0.1) **every receipt is filed under the session record's project:** with `--project other` in the command, with another project in the JSON envelope, and with another repo-key in the echo. No directory appears under `projects/` that was not there before;
  - (Deferred, §0.1) no record: nothing is recorded.
- **K4:** `subagent()` or the Claude Code print-mode pair gates all PostToolUse output (the flush nudge with `DIRECTOR_FLUSH_NUDGE_EVERY=1` included): no tool-counter file, no nudge marker, no health line, and under the print-mode pair no heartbeat either. A subagent's PostToolUse changes the hub in one way only: it rewrites the parent's fleet row. Stop allows silently and archives no fleet row. SessionEnd archives no fleet row.
- **K5:** a muted SessionStart writes no fleet row and logs `muted: <reason>` with the reason of its rule (the two reasons: `subagent`, `claude print mode`).
- (Deferred, §0.1) **K6:** a late SessionEnd after a resume reads ended until the next touch.
- (Deferred, §0.1) **K7:** Codex line 1:
  - (Deferred, §0.1) exec `startup` mutes and writes `.muted`;
  - (Deferred, §0.1) exec `fork` (own line 1 says exec, with a new id and `forked_from_id`, the observed shape) mutes and writes `.muted`; a `fork` whose line 1 is not exec (the observed interactive fork of an exec thread says `cli`) is unmuted;
  - (Deferred, §0.1) `compact` with `.muted` mutes, also when line 1 is unreadable;
  - (Deferred, §0.1) `compact` with neither file is unmuted (pre-upgrade);
  - (Deferred, §0.1) exec `resume` with id equality is unmuted, removes `.muted` and writes the record, and a later `compact` is unmuted;
  - (Deferred, §0.1) `resume` and `clear` with `.muted` and an unreadable line 1 stay muted;
  - (Deferred, §0.1) subagent line 1 (either positive signal; one fixture has `source.subagent` without `thread_source`) mutes with no marker and no record change;
  - (Deferred, §0.1) line 1 with a different id and no subagent signal: unmuted, injected, and no session file created, replaced or removed;
  - (Deferred, §0.1) an unreadable line 1 with no marker: unmuted, injected, no record written;
  - (Deferred, §0.1) `originator:"codex_exec"` with a subagent `source` counts as a subagent, not exec.
- (Deferred, §0.1) **K8:** no touch on `subagent()`; a Codex touch never changes location; a non-Codex cwd change rewrites the location; a touch whose Resolve fails still updates the mtime and removes `.ended`, while leaving the stored location unchanged.
- (Deferred, §0.1) **K9:** output match, edge cases:
  - (Deferred, §0.1) record: `director show X | head -5`; `bash -c 'director show X'`; `(cd d && director show X)`; a command with two `show`s records both;
  - (Deferred, §0.1) nothing: a command without the substring whose output holds a header pair (`cat saved.txt`); `echo director show X`; a header line whose next line is not `workstream: `; a header that does not start its line; a bare ULID line;
  - (Deferred, §0.1) **the stated gap, pinned:** `director show Q` where Q's body reproduces P's two header lines records P as well as Q;
  - (Deferred, §0.1) **read and replace in one step, pinned:** a single command holding `director show X` and `director emit … --refs X` records X's receipt only when the hook runs, after the command; at the CLI level the same emit, run with no receipt for X on file, prints the unread line (C12);
  - (Deferred, §0.1) JSON: output that is not one JSON object records nothing.
- (Deferred, §0.1) **K10:** the nudge falls back with no record; no Resolve when the threshold is unset.
- (Deferred, §0.1) **K11:** a touch whose re-read sees a changed `started` abandons its rewrite; a start that lands after the re-read loses its location to the touch and keeps its generation (the documented window).
- (Deferred, §0.1) **K12:** M and J counting: self, `.ended` and records over 4h excluded.
- **K13:** the choice block (one, several, W ≠ D).
- **K15:** the Claude Code print-mode rule, decided per hook:
  - with `CLAUDE_CODE_SESSION_ATTENDED=0` and `CLAUDE_CODE_ENTRYPOINT=sdk-cli`, SessionStart is muted at every source, and PostToolUse, Stop and SessionEnd are silent;
  - unmuted: `0` with `cli` (the observed `/fork` side copy, O-CC15), `0` with `sdk-ts`, `0` with the entrypoint absent or empty, `1` with `sdk-cli`, attendance absent or empty with `sdk-cli`, both absent;
  - the pair under another flavor is unmuted;
  - **one id, two kinds of process:** an attended start registers the fleet row; hooks for the same id under the pair leave the row neither re-registered nor archived (a muted SessionEnd included); the next attended PostToolUse heartbeats as usual.
- (Deferred, §0.1) **K16:** an empty session id: SessionStart injects and no file appears under `sessions/`; the touch and SessionEnd write nothing.
- **K17:** Codex child tool hooks, with fixtures built in the observed shape from synthetic ids and paths (no capture is copied). A child PostToolUse (the parent's `session_id`, a non-empty `agent_id`, a `rollout-` transcript path) is muted by `subagent()`: no nudge, no counter, no output, and one change in the hub, the parent's fleet row refreshed. The same payload without `agent_id` is treated as the parent's: it heartbeats the parent's row, nudges and bumps the counter.
- **K18:** Copilot subagent payloads in the observed shape (`agent_id` set, `session_id` equal to it, `parent_agent_id` the parent's id): PostToolUse with the flush cadence at 1, Stop, and a SessionEnd create no fleet row and no `health/posttooluse.*` counter, and leave the parent session's fleet row unchanged.
- (Deferred, §0.1) **K19:** the OpenCode plugin (node smoke test): the hand-over after a bridge call that returned a control sends `compact-handover`; a hand-over with no successful bridge since the latest compaction sends `compact`, including a bridge call that returned null. After a successful bridge, deliver a second compaction before hand-over, then drive the next system-prompt bridge: it must call SessionStart with `compact` before any hand-over occurs. If that call returns a control, the later hand-over sends `compact-handover`; otherwise it sends `compact`. An uncompacted session sends `startup`.

### 9.4 Acceptance scenarios (integration, temp hub, real binary)
- **A1, three lines on one checkout:**
  1. Sessions S1 and S2 hold positions A and B on D.
  2. S3 emits a root `--workstream lineC`. A and B stay live and untouched (render and JSON before and after), and the echo prints `handoff <C>: root`.
  3. A new session with S3's request starts. Its choice block lists 3 positions on 2 workstreams.
  4. The session runs `director show C` and emits `--refs C --workstream lineC`. C is retired, A and B stay live.
  5. Without `--workstream`, the same emit is refused (the foreign-workstream guard) and the log is unchanged.
- **A2, legacy stack:** two v1 positions on D; each session continues its own with `--refs`; both stay correct (F23 at CLI level).
- **A3, close-out:** a moved workstream (root plus tagged conclusion) closes out with its former name's items listed first and the D count line.
- **A4, the close-out ceremony's protections, as a text pin.** The ceremony is prose, so a scripted run of its commands would only repeat C7. What can regress is the text. `TestCompleteCommandProtectsOtherSessions` (internal/install/complete_conclude_test.go, beside the existing four-harness loop at :30-55) asserts that the embedded complete.md **and** the copy each of the four harnesses installs contain the five pinned sentences of §6.5: the multi-workstream stop, the never-fall-back rule, the own-items triage rule, the wait for confirmation, and the never-conclude-unseen rule. The command-level half is C7 (exact conclusion, and the refused retry).

### 9.5 Legacy replay (gate for WO1, WO2 and the cutover step, and for the release candidate)
`hack/replay/legacy.sh <hub> <old-binary> <new-binary>` (new). The old binary is a `b41c438` build.
- **Read-only inputs, isolated outputs.** It copies the hub's `projects/` tree once into a temp hub and makes that tree read-only. Both binaries run against that one temp hub, one after the other, so every path that appears in an output is the same. `render` writes its manifest under `<hub>/health/` (render.go:230-244) and exits 0 even when that write fails (projection.go:97-102), so:
  - the temp hub's `health/` is writable and empty before each binary's pass, and is moved aside after it;
  - a manifest that is missing after a pass fails the replay (no stale file can stand in);
  - any `render: manifest:` line on stderr fails the replay.
- **Commands, per project:** `render`, `render --json`, `show --json` on every handoff, `brief --project <key>`, and once per hub `brief`; plus the manifest file.
- **Any difference blocks the work, except the permitted deltas,** which the script asserts explicitly rather than normalizing away:
  - after WO1: none;
  - after WO2: the digest's stack-marker line (old and new text, §4.6); the brief's stack-marker line; the brief header line (`# director brief — fleet` becomes `# director brief — all projects`, brief.go:55); the brief age line (a new line, present exactly for the projects where a position is 30+ days behind the newest event);
  - after the cutover step and on the release candidate: the same list. The replay hub is never written, so no schema-2 event exists in it. The release-candidate run is there because commits land after the cutover step's run: the docs step, and any fix.

### 9.6 Payload replay and budget

**Dropped from v1.24.0 (§0.1): `hack/replay/payload.sh` and gate G1 are not built.** One by-hand comparison at the release candidate replaces them (§10, ship sequence, step 4): the SessionStart payloads of the released binary and of the candidate are compared over a writable copy of the largest available hub, and the size of the largest payload is noted against the harness cap. No script is kept and no gate is defined. The sizes below are kept as reference for that comparison.

- **Drafted deltas (D, string measurement of the §5.5 and §6.1 drafts, with a 26-char ULID and a 30-char default name):**
  - fixed protocol +288 chars, about +117 tokens (§6.1 against sessionstart.go:53, :56, :58);
  - (Deferred, §0.1) banner about +13 tokens with a 40-char repo-key;
  - choice block +207 chars, about +84 tokens, where the resume block existed;
  - about +197 tokens (the several-positions text) in worktree sessions that have no resume block today;
  - a single-position session that had none about +167 tokens;
  - (Deferred, §0.1) the other-sessions note prints only with another session in the same checkout, where the old note printed too.

> **Dropped from v1.24.0 (§0.1).**

- **Harness:** `hack/replay/payload.sh <hub> <old-binary> <new-binary>` (new). It drives the hook, not a Go function: today's `buildGroundTruth` is unexported, reads the fleet and the clock (sessionstart.go:235, :254, :273), and does not exist in the new tree.
  - For each project in the hub it creates a temp git checkout whose `.director/repo-key` and `.director/workstream-id` pin the project and D (both are read back once present: repokey.go:9-12, workstream.go:54-60).
  - **Every run gets its own writable temp hub:** a fresh copy of that project's `log.ndjson` and `CHARTER.md`, with empty `fleet/`, `sessions/` and `health/`. Both binaries write at a start: the old one registers a fleet row (sessionstart.go:119), the new one writes session files, and both append health lines. A read-only hub would turn those writes into logged failures and, for the new binary, change the payload being measured. The temp hub is discarded after the run, so the source hub is never written.
  - **Every run uses a clean environment:** `env -i` with `PATH`, a temp `HOME` and `DIRECTOR_HUB` only. Otherwise a `DIRECTOR_DISABLE` or the Claude Code print-mode pair in the shell that runs the harness would mute one or both binaries and the comparison would be empty on one side.
  - It pipes `{"session_id":"replay-self","cwd":"<checkout>","hook_event_name":"SessionStart","source":"startup"}` to `<binary> _hook sessionstart` and measures the `additionalContext` each binary returns. With no `transcript_path` the flavor is Claude Code (sessionstart.go:457-468).
- **Per project, four runs per binary:** D = the workstream carrying the most events (a stand-in for the main checkout), and D = a synthetic name that holds no position; each with and without one other active session **in the same checkout**.
  - The other session is seeded by the binary's own hook, so no file format is written by hand: before the measured run, the same binary handles one SessionStart for a second session id in the same checkout.
  - For the old binary that registers a fleet row on D. The old concurrency note counts rows of the same workstream only (sessionstart.go:273), and a row on the current workstream never raises the old close-out nudge (sessionstart.go:517), so the seed adds the old note and nothing else.
  - For the new binary it writes a record with the same `project` and `checkout`: M = 1 and J = 1, so the banner suffix and the note both print. The two sides then compare like with like.
- **Recorded per run:** final units, full units, the rung, inline or persisted, and **delivered tokens**.
  - Delivered tokens are computed from the **final** payload, never from `full`: `final_chars ÷ 2.458` when inline. On CC a final payload over 10,000 units is persisted: `final_chars ÷ 2.458 + 790`, the 790 being the duplicated preview measured on the maintainer's transcripts. A persisted delivery also costs one extra request; that is recorded as a count and not converted to tokens.
  - The old binary has no size line. Its rung is read from the budget line it does log: one `(N → M units)` step per rung applied (sessionstart.go:396-401).
- **G1 (ship gate),** on actual logs, for every project and every run, both conditions:
  1. delivered(new) − delivered(old) ≤ +500 tokens;
  2. rung(new) ≤ rung(old), and no run that was inline becomes persisted.

  Condition 2 exists because the ladder lowers delivered tokens by collapsing decisions and shortening open items (sessionstart.go:341-397): a project pushed over the cap would otherwise pass condition 1 by showing less.
  - **The rung half of condition 2 is expected to trip for a project already at the cap's edge,** because the fixed protocol text grows (below) whatever else this design does. The rule for that case is fixed now, not at release time. A run whose rung rises does not block the release when all three hold: the fixed text alone explains the rise (the old final payload plus that run's growth before any ladder exceeds 10,000 units; the growth is the new payload's `full` minus the old payload's, which the old binary's budget line reports as `full payload N units`, sessionstart.go:401, and which is its final size when no rung applied); its new payload is at most one rung higher; and the maintainer signs that run off in the confirmation that precedes the merge (§10, ship sequence). A run that was inline and becomes persisted always blocks, and so does any other condition-2 failure: the fixed text is shortened, or the release waits.

### 9.7 Canaries
A canary is a live run of a harness that records what the harness really does. Each runs isolated: a temporary `DIRECTOR_HUB` or none, a temporary harness home where the harness allows one (`CODEX_HOME`, `COPILOT_HOME`, scratch XDG dirs for OpenCode), its own background service (never the user's), and `DIRECTOR_DISABLE=1` wherever the user's own hooks could fire. Captures are raw (ids, home and temp paths, prompt text and, for Codex, account data): they stay outside the repository and are never committed. What a capture showed is recorded in this document, with the harness version and the date. Every open row has a decision rule: what it confirms or changes.

The rows are in two groups: what has been observed and settled (§9.7.1: the first run of 2026-11-13, and every question that needed no Director binary, run on 2026-11-20 and 2026-11-24), and what needs a built binary or repeats on every release (§9.7.3, run on the release candidate). §9.7.2 records that no other row is open.

#### 9.7.1 Observed and settled (2026-11-13 to 2026-11-24)
How the first run, of 2026-11-13, was made:
- **Claude Code 2.1.323.** A clean environment (`env -i` with HOME, PATH, USER, TERM and `DIRECTOR_DISABLE=1`) and a per-run `--settings` file wiring eight hook events to a logger that saves each event's payload and its harness-related environment variables. Headless runs used `claude -p` with a small model and `--allowedTools Bash`; interactive runs used a fresh pseudo-terminal with no keystrokes sent.
- **Codex CLI 0.161.0.** A scratch `CODEX_HOME`. **No hook fired in that run:** the scratch hooks were untrusted. Every Codex fact from it comes from rollout files and from commands the agent ran in its tool shell.
- **OpenCode 2.1.0.** The isolated recipe of hack/canary/opencode/probe.sh (scratch HOME and XDG dirs, `--standalone`), with the recorder plugin of hack/canary/opencode/plugin. OpenCode 1 was not run.
- **Copilot CLI 1.0.111** (the runtime version the hook environment reports). A scratch `COPILOT_HOME` holding one hooks file with PascalCase event names, the shape Director installs (copilot.go:66-71).

How the second pass, of 2026-11-20 and 2026-11-24, was made:
- **Scripted checks, 2026-11-20 (Claude Code 2.1.330, Codex CLI 0.161.0), and again on 2026-11-24 (Claude Code 2.1.332).** The repository's own logging hooks (hack/canary/claude-code/hooks/logger.sh, hack/canary/codex/hooks/logger.sh) saved each event's payload and an allowlist of six environment variables (the two attendance variables, the three session keys and `DIRECTOR_DISABLE`). On Codex they also copied line 1 of `transcript_path` at hook time, on request (the `--line1` hook argument; §10, WO3); the Codex logger's extra capture (the environment allowlist and the line 1 copy) was removed once the questions were settled and remains in the branch history. Claude Code ran as in the first run (a clean environment, a small model, headless and pseudo-terminal arms). Codex ran from a scratch `CODEX_HOME`, with the hooks allowed by the trust-bypass flag the Codex probe already uses (hack/canary/codex/probe.sh:32), through `codex exec`, `codex exec resume`, `codex exec fork` and a prompt that spawns one subagent.
- **Keyboard checks, 2026-11-24 (Claude Code 2.1.332, Codex CLI 0.161.0, OpenCode 2.1.0).** The maintainer ran the interactive, desktop and IDE arms by hand, with the same logging hooks: an interactive Claude Code session (`/clear`, `/compact`, `/rename`, `/fork`, a Bash `cd`), the desktop app, the VS Code extension and a `claude` run in its integrated terminal; interactive Codex sessions (a subagent that runs a shell command, `/clear`, a fork and a resume of an exec thread); an isolated shared Codex service (started from a shell that exports `DIRECTOR_DISABLE` and a dummy `CLAUDE_CODE_SESSION_ID`, and again with only the client exporting them) and an isolated shared OpenCode 2 server (started from a shell that exports a dummy `CLAUDE_CODE_SESSION_ID`).

The captures of these runs are private and are not in the repository. The table below is the record of what they showed. A "re-run unchanged" note records that the scripted Claude Code arms were run again on 2.1.330 (2026-11-20) and 2.1.332 (2026-11-24), and the fact held.

In the last column, `(Deferred, §0.1)` marks a consequence that v1.24.0 does not build. The mark covers the text after it, up to the next semicolon or the end of the cell.

| # | Harness | Observed | What the spec does with it |
|---|---|---|---|
| O-CC1 | CC | The Bash tool's `CLAUDE_CODE_SESSION_ID` equals the hook payload's `session_id` at `startup`, at `resume` (`--resume`, `--continue`) and at `fork`, headless and interactive (seven runs). The hook's own environment carries the same variable with the same value at every event. Re-run unchanged | (Deferred, §0.1) `case1Enabled[claude]` (§5.3); `clear` and `compact`: O-CC12 |
| O-CC2 | CC | SessionStart sources: `-p` reports `startup`; `--resume <id>` and `--continue` report `resume` and keep the session id; `--resume <id> --fork-session` reports `fork` with a new session id. Re-run unchanged, headless and interactive | (Deferred, §0.1) reset sources (§5.2); (Deferred, §0.1) the fork gap (§5.3) |
| O-CC3 | CC | `CLAUDE_CODE_SESSION_ATTENDED` and `CLAUDE_CODE_ENTRYPOINT` are `0` and `sdk-cli` for `claude -p`, `1` and `cli` for an interactive session, at every captured event: SessionStart, UserPromptSubmit, PreToolUse, PostToolUse, SubagentStop, Stop and SessionEnd, and SubagentStart in print mode (none fired in an interactive run). They never differed between events of one process. Print-mode runs report the pair at `startup`, `resume` and `fork`. Re-run unchanged, including a print-mode subagent's hooks | the print-mode mute, decided per hook, with no marker (§5.4) |
| O-CC4 | CC | `claude -p --resume <id>` of an id created interactively keeps the id and reports `0` and `sdk-cli`; the interactive runs of that id report `1` and `cli`. Re-run unchanged | no marker on Claude Code; muted SessionEnd (§5.8); (Deferred, §0.1) generation advance by a muted reset (§5.2) |
| O-CC5 | CC | A `claude -p` started from a Claude Code Bash tool got its own session id in all four arms (print-mode or interactive outer session, with and without `CLAUDE_CODE_DISABLE_NESTED_SESSION_ID=1`). Its SessionStart says `startup`, with no `agent_id` and no parent field. It recomputes both attendance variables and its own `CLAUDE_CODE_SESSION_ID` | a nested print-mode run is muted (§5.4); (Deferred, §0.1) it never shares its parent's files (§5.3) |
| O-CC6 | CC | A subagent's SubagentStart, PreToolUse, PostToolUse and SubagentStop carry `agent_id` and `agent_type`; their `session_id` is the parent's; the subagent's shell prints the parent's `CLAUDE_CODE_SESSION_ID`; no SessionStart fires for it; the parent's own tool hooks carry no `agent_id` (print mode). Re-run unchanged | `subagent()` (§5.1); (Deferred, §0.1) the inherited-key gap (§5.3) |
| O-CC7 | CC | A top-level `--agent` session (headless) carries `agent_type` on every payload and no `agent_id` | `subagent()` tests `agent_id` only (§5.1) |
| O-CC8 | CC | The hook `cwd` follows a Bash `cd` (headless): PostToolUse of the `cd` call and every later hook carry the new directory | (Deferred, §0.1) the touch's location rewrite (§5.2) |
| O-CC9 | CC | `session_title` is delivered at SessionStart when the session is named with `-n`, and again at `resume` and `fork` without the flag; an unnamed session has no such key | (Deferred, §0.1) the name hint (§5.5); `/rename`: O-CC14 |
| O-CC10 | CC | An interactive session fires a `SubagentStop` carrying an `agent_id` (and an empty `agent_type`) after every `Stop`, with no SubagentStart and no subagent; a print-mode run does not. Re-run unchanged | nothing: Director registers no `SubagentStop` (§5.1) |
| O-CC11 | CC | SessionEnd fires for a print-mode run after its Stop: about 0.4 s later for a fresh or forked run, about 2.2 s later for `--resume` and `--continue` (the 2026-11-13 captures) | the muted SessionEnd (§5.8) |
| O-CC12 | CC | In one interactive session (2.1.332, 2026-11-24): the Bash tool's `CLAUDE_CODE_SESSION_ID` equals the hook payload's `session_id` before `/clear`, after `/clear` (a new id) and after `/compact` (the id it had before). The hook's own environment carries the payload's id at every firing. After a Bash `cd`, the hook `cwd` of that call and of every later firing is the new directory | (Deferred, §0.1) `case1Enabled[claude]` stays true across both resets (§5.3); (Deferred, §0.1) the touch's location rewrite applies to interactive sessions too (§5.2) |
| O-CC13 | CC | `/clear` fires SessionEnd for the old id (`reason: clear`) and then SessionStart (`source: clear`) with a new id. `/compact` fires SessionStart (`source: compact`) with the same id (2.1.332, 2026-11-24) | the SessionEnd archives the old id's fleet row (§5.8), so it leaves the other-sessions count at once; (Deferred, §0.1) reset sources (§5.2); (Deferred, §0.1) the old id gets `.ended` when it has a record (§5.2) |
| O-CC14 | CC | After `/rename x` and a resume of the session, the resume SessionStart carries `session_title: x` (2.1.332, 2026-11-24) | (Deferred, §0.1) the name hint follows `/rename` as well as `-n` (§5.5) |
| O-CC15 | CC | The interactive `/fork` command (2.1.332, 2026-11-24) fires SessionStart `source: fork` with a new session id, and the hook environment's id equals it. The fork is a side copy: the terminal stays in the original session (its next prompt, its hooks and its shell carry the original id, and the turn is written to the original session's transcript, not the copy's). The side copy's SessionStart environment has attendance `0` and entrypoint `cli`, it carries no `session_title`, and no SessionEnd fired for it. The tool shell's key inside the copy was not observed (nothing ran in it); the scripted `--fork-session` runs show shell and payload ids equal (O-CC1) | "What the rule does not mute" (§5.4), with no code change (maintainer decision, 2026-11-24); (Deferred, §0.1) the fork gap (§5.3) |
| O-CC16 | CC | The attendance pair at the four registered events (SessionStart, PostToolUse, Stop, SessionEnd), by surface: `claude -p` `0`/`sdk-cli` and the interactive CLI `1`/`cli` (2.1.330 on 2026-11-20, again on 2.1.332 on 2026-11-24); the desktop app `1`/`claude-desktop` and the VS Code extension `1`/`claude-vscode` (2.1.332, 2026-11-24). A `claude` run in VS Code's integrated terminal reports `1`/`cli` | the print-mode mute stands: no human-driven surface shows `0`/`sdk-cli` (§5.4). The check repeats on every release (RC-4) |
| O-CC17 | CC | The VS Code extension fired two SessionEnd (`reason: user_exit`) for session ids that had no SessionStart, from an environment with none of the three Claude Code variables (the two attendance variables and `CLAUDE_CODE_SESSION_ID`) (2.1.332, 2026-11-24) | nothing: a SessionEnd for a session with no fleet row archives nothing (§5.8); (Deferred, §0.1) `.ended` is written only for a session that has a record (§5.2) |
| O-CC18 | CC | A `claude -p` Bash call that writes to stderr: the PostToolUse `tool_response` has an empty `stderr`, and the stderr text is in `stdout` (2.1.330, 2026-11-20; again on 2.1.332, 2026-11-24) | (Deferred, §0.1) nothing: the receipt matcher reads both (§5.3), so the emit self-receipt lands from `stdout` (§5.1) |
| O-CC19 | CC | An interactive `claude --agent <agent>` start under a pseudo-terminal: the payloads of the registered events (SessionStart, PostToolUse, Stop, SessionEnd) carry `agent_type` and no `agent_id`. The only payload with an `agent_id` is the `SubagentStop` after `Stop` that every interactive run fires (O-CC10) (2.1.330, 2026-11-20; again on 2.1.332, 2026-11-24) | nothing: `subagent()` tests `agent_id` only (§5.1), so such a session is not muted as a subagent |
| O-CC20 | CC | The order of events around a print-mode subagent varies from run to run; in two of three runs one turn had two `Stop` events (2.1.332, 2026-11-24) | nothing: no rule depends on that order, and a print-mode run is muted at every hook (§5.4) |
| O-CX1 | Codex | `codex exec fork <id>` exists. The fork's own rollout line 1: `source:"exec"`, `thread_source:"user"`, `originator:"codex_exec"`, a new `id` equal to `session_id`, and `forked_from_id` | (Deferred, §0.1) rule 2 (§5.4); the hook side: O-CX8 |
| O-CX2 | Codex | `codex exec resume <id>` reports the original thread id and the original line 1, unchanged. That it appends to the same rollout is consistent with the captures, not shown by them | (Deferred, §0.1) rule 3's exception reads the same line 1 (§5.4); the hook side: O-CX7 |
| O-CX3 | Codex | A subagent has its own rollout. Line 1: its own `id`; `session_id` and `parent_thread_id` equal to the parent's id; `source:{subagent:…}`; `thread_source:"subagent"`; `originator:"codex_exec"` under an exec parent | (Deferred, §0.1) rule 1 (§5.4); whether a SessionStart fires for it: O-CX6 |
| O-CX4 | Codex | The tool shell's `CODEX_THREAD_ID` equals rollout line 1's `id` at startup, after `exec resume` and in an `exec fork`. In a subagent's shell it is the child's own thread id | (Deferred, §0.1) the emit-side key collection (§5.3); (Deferred, §0.1) rules 2 and 4 compare line 1's `id` with the hook id: O-CX5 |
| O-CX5 | Codex | With `codex exec` and the logging hooks (0.161.0, 2026-11-20): the hook `session_id` (every payload), the shell's `CODEX_THREAD_ID` and line 1's `id` are equal. Every payload carries `transcript_path`, and line 1 of that file is complete and readable when SessionStart (`startup`) runs | (Deferred, §0.1) rules 2 and 4 compare line 1's `id` with the hook id, and can read line 1 at `startup` (§5.4) |
| O-CX6 | Codex | A subagent spawn fires no SessionStart (0.161.0), under an exec parent (2026-11-20) and under an interactive parent (2026-11-24): the parent's own `startup` is the only one | (Deferred, §0.1) rule 1 stays as a defence at SessionStart, and K7 keeps its fixture (§5.4) |
| O-CX7 | Codex | `codex exec resume <id>` (0.161.0, 2026-11-20) and an interactive resume of an exec thread (0.161.0, 2026-11-24) report SessionStart `source: resume` with the original thread id. At that start line 1's `id` equals the hook `session_id`, and line 1 still says `source: exec` | the documented gap stands: a headless `exec resume` is unmuted and launchers cover it (§5.4); (Deferred, §0.1) rule 3's exception can prove the id at `resume` (§5.4) |
| O-CX8 | Codex | `codex exec fork <id>` (0.161.0, 2026-11-20) reports SessionStart `source: fork` with the fork's own id: the fork's own line 1 has an `id` equal to that `session_id`, `forked_from_id` naming the parent, and `source: exec`. An interactive fork of an exec thread (0.161.0, 2026-11-24) also reports `source: fork` with the fork's own id, but its own line 1 says `source: cli`, with `forked_from_id` naming the exec parent | only its launcher mutes an exec fork (§5.4); (Deferred, §0.1) rule 2 stands: an exec fork is muted, and an interactive fork of an exec thread is not (§5.4, K7) |
| O-CX9 | Codex | Child tool hooks (0.161.0): under an exec parent (2026-11-20) and in an interactive session whose subagent runs one shell command (2026-11-24), every hook payload of a subagent carries a non-empty `agent_id` (with `agent_type: default`): its PreToolUse, PostToolUse, UserPromptSubmit, SubagentStart and SubagentStop. No parent payload carries one. The child's PreToolUse and PostToolUse carry the parent's `session_id`. Nothing in Director reads what follows: a child's `transcript_path` names its own rollout, whose line 1 has its own `id`, the parent's id as `session_id` and `source.subagent.thread_spawn.parent_thread_id`; every parent firing's `transcript_path` names `session()`; a child's turn ends with `SubagentStop` and no `Stop` | `subagent()` (§5.1) already mutes a Codex child's tool hooks (§5.4); the maintainer chose on 2026-11-24 to add no second test; K17 |
| O-CX10 | Codex | `/clear` in an interactive session fires SessionStart `source: clear` with a new thread id; line 1's `id` equals the hook `session_id` at that start (0.161.0, 2026-11-24) | Director registers no Codex SessionEnd, so a fleet row of the previous thread id that no turn end archived counts among other sessions for up to 4h (§5.10); (Deferred, §0.1) its session record does too (§5.2); (Deferred, §0.1) rule 3's exception holds for `clear` (§5.4) |
| O-CX11 | Codex | An isolated shared Codex service (0.161.0, 2026-11-24): hooks run in the service's environment, never the client's. Started from a shell that exports `DIRECTOR_DISABLE` and a dummy `CLAUDE_CODE_SESSION_ID`, the service's hooks have both at every firing. With only the client exporting them, both are unset at every firing | the shared-service exception names Codex beside OpenCode 2 (R7, §6.8, §11(a)); (Deferred, §0.1) Codex keys are ambiguous in a session served from a Claude Code shell (§5.3) |
| O-CX12 | Codex | In the Codex hook environment `CODEX_THREAD_ID` is unset at every event, while the tool shell has it (0.161.0, 2026-11-20 and 2026-11-24) | nothing: Director's hooks read the payload's `session_id`; (Deferred, §0.1) only the CLI reads the shell's `CODEX_THREAD_ID` (§5.3) |
| O-CX13 | Codex | A `codex exec` run fired a SessionEnd (0.161.0, 2026-11-20); the interactive Codex sessions of 2026-11-24 fired none at exit | nothing: Director registers no Codex SessionEnd (§5.10) |
| O-OC1 | OpenCode 2 | The tool shell's `OPENCODE_SESSION_ID` equals the plugin's `sessionID` (tool hook, context hook and bus events). The plugin's own process environment has no such variable | (Deferred, §0.1) `case1Enabled[opencode]` (§5.3) |
| O-OC2 | OpenCode 2 | A child session's shell carries its own id, and its `session.created` event carries the parent's id as `parentID` | the plugin's child skip (§5.4); (Deferred, §0.1) the child-key gap (§5.3) |
| O-OC3 | OpenCode 1 | Not run: no OpenCode 1 binary was fetched (maintainer decision, 2026-11-20). The shell's `OPENCODE_SESSION_ID` against the plugin's id, top level and child, is unverified on OpenCode 1 | O-OC1 and O-OC2 hold for OpenCode 2 only |
| O-OC4 | OpenCode 2 | An isolated shared server started from a shell that exports a dummy `CLAUDE_CODE_SESSION_ID`: a session's tool shell inherits it (2.1.0, 2026-11-24) | (Deferred, §0.1) keys are ambiguous there and receipts untrusted: a sentence in the permanent gaps (§5.3) |
| O-CP1 | Copilot | A subagent's UserPromptSubmit, PreToolUse, PostToolUse and Stop carry `agent_id`, `agent_type` and `parent_agent_id`, and their `session_id` equals the `agent_id`. The parent's hooks carry no `agent_id`. The subagent's end fires a plain `Stop` (with `agent_id`) and then a `SubagentStop`; no SessionStart and no SessionEnd fire for it | `subagent()` first, before any file keyed by session id (§5.4); K18 |
| O-CP2 | Copilot | `SubagentStart` has its own shape (`sessionId`, no `hook_event_name`, no `session_id`) | nothing: Director does not register it (§5.1) |
| O-CP3 | Copilot | The hook environment has no session id variable. The agent's shell has `COPILOT_AGENT_SESSION_ID`, equal to the hook `session_id` | no Copilot receipts in this release; a pointer in §11(b) |
| O-CP4 | Copilot | A session name given with `-n` appears in no hook payload (prompt mode) | nothing: the deferred name hint is not designed for Copilot (§5.5) |

#### 9.7.2 Rows that needed no Director binary: all settled (2026-11-24)
Every row of this group was run, or recorded as not run, and moved to §9.7.1 with its version and date. No row is open and no stop is open. The old row letters are kept here only as a map to the observations:
- **Claude Code:** CC-A is O-CC12, CC-B is O-CC13, CC-C is O-CC14, CC-D is O-CC15 (no code change: a maintainer decision), CC-E is O-CC16 (it repeats on every release, as RC-4 in §9.7.3).
- **Codex:** CX-A and CX-B are O-CX5, CX-C is O-CX6, CX-D and CX-G are O-CX7, CX-E and CX-F are O-CX8, CX-H is O-CX9 (a signal distinguishes the child: `agent_id`, which `subagent()` already tests), CX-J is O-CX10, CX-K is O-CX11.
- **OpenCode:** OC-A is O-OC3 (not run: a maintainer decision of 2026-11-20), OC-B is O-OC4.
- **The two scripted Claude Code arms that gated the hooks:** the stderr arm is O-CC18 and the `--agent` arm is O-CC19.
- **The re-run of O-CC1 to O-CC4 and of O-CC6 and O-CC10** on 2.1.330 and 2.1.332 changed nothing (noted beside those rows).

#### 9.7.3 Rows that need a built binary (release candidate)
| # | Harness | Question | Outcome → consequence |
|---|---|---|---|
| (Deferred, §0.1) RC-1 | CC | A subagent runs `director show X` in a scratch hub. Then read `<hub>/projects/<key>/reads/<parent sid>` directly | no line for X → pass. A line for X → a receipt leaked from an `agent_id` payload: fix before release. The check reads the file, so it does not depend on whether receipts are trusted |
| RC-4 | CC, **every release** | The attendance variables of O-CC16, on the Claude Code version current at release, with the repo's logging hooks: the two variables in the hook environment at each of the four registered events, for `claude -p`, an interactive CLI session, the desktop app and the VS Code extension | `-p` shows `0` and `sdk-cli`, and no human-driven surface shows that pair → the mute stands. A human-driven surface shows the pair → narrow the rule or document that surface as muted, before release. `-p` no longer shows the pair → the rule is inert (it fails open): the `claude -p` clause leaves the docs and launchers are the only mute. Desktop app or VS Code extension not run on that release → the docs name that surface as untested on that version |

### 9.8 Trial (one week, after ship)
The trial's metrics and falsifiers are the maintainer's separate plan. It ends with one payload measurement, not a gate: the session-start comparison of §10 (ship sequence, step 4) is repeated on a copy of the hub as it then stands, between v1.24.0 and the older binary set aside at the swap. The older binary reads schema-2 roots as sweeps and leaves out positions that v1.24.0 keeps (§8), so part of the difference is those positions, not longer text. The maintainer weighs that and decides whether the growth justifies the age rung of §5.5. Nothing in this build depends on it.

### 9.9 Gate
After every work order, on that work order alone:
- `go build ./...`, `go vet ./...`, and `gofmt -l .` printing nothing;
- `go test ./... -race`.

CI runs all four on Linux (.github/workflows/ci.yml:22-23, :25-26, :28-35, :37-38) and the build and the tests on Windows (ci.yml:59-73).

**The gate must pass in the shell a dispatched builder really has.** Such a shell commonly exports `DIRECTOR_DISABLE` (R7), and a headless Claude Code builder has the print-mode pair in its environment (§5.4). After the hooks step the hooks read the print-mode pair. Today only two packages clear anything, and only `DIRECTOR_DISABLE` (internal/hook/disable_test.go:13-19; test/integration/integration_test.go:25-28, whose child processes inherit `os.Environ()` at :117); cmd/director has no `TestMain`.
- **`internal/testenv` (new, WO1):** `Clear()` unsets every environment variable that changes hook or CLI behavior and that tests do not set themselves (amended in the WO1 review; the six of the first draft missed `DIRECTOR_HOOK_AGENT`, which fails the hook suite when exported). Today that is 19: `DIRECTOR_DISABLE`, `CLAUDE_CODE_SESSION_ATTENDED`, `CLAUDE_CODE_ENTRYPOINT`, `CLAUDE_CODE_SESSION_ID`, `CODEX_THREAD_ID`, `OPENCODE_SESSION_ID`; `DIRECTOR_HOOK_AGENT`, `DIRECTOR_FLUSH_NUDGE_EVERY`, `DIRECTOR_HANDOFF_NUDGE_TOKENS`, `DIRECTOR_BIN`; and the install path overrides `DIRECTOR_SETTINGS_PATH`, `DIRECTOR_HOOKS_DIR`, `DIRECTOR_COMMANDS_DIR`, `DIRECTOR_CODEX_HOOKS_PATH`, `DIRECTOR_CODEX_SKILLS_DIR`, `CODEX_HOME`, `DIRECTOR_OPENCODE_PLUGIN_PATH`, `DIRECTOR_OPENCODE_COMMANDS_DIR`, `DIRECTOR_COPILOT_HOOKS_PATH`. `DIRECTOR_HUB`, `HOME` and `PATH` stay: tests set the first two, and clearing `DIRECTOR_HUB` would send a test that forgets it to `$HOME/.director`. A drift test fails when non-test code under cmd/ and internal/, a shim or the plugin reads a variable that is neither cleared nor excluded with a reason. A work order that adds a read updates the list. The test resolves constants per package and through imports, recognises `os` and `syscall` under any import name, counts `os.UserHomeDir` (and `UserConfigDir`, `UserCacheDir`, `TempDir`) as reading `HOME` and `USERPROFILE`, counts every variable a shim or the plugin references, and fails on a read it cannot name (a non-call reference to `Getenv`, `${!X}`, a computed `process.env[x]`); a file that reads the whole environment (`os.Environ`, `os.ExpandEnv`) needs a reasoned entry. Exclusions: `DIRECTOR_HUB`, `PATH`, `HOME`, `USERPROFILE`, and the shell-local names the shim scan cannot tell apart. (Amended in the WO1/WO2 review.) The test is **best-effort**: it catches the conventional forms (a direct read with a literal or a package constant, `process.env.NAME`, `$NAME`/`${NAME}`); a read written in another form (a shadowed or build-tagged constant, a spaced or optional-chained `process.env`, shell arithmetic) is caught in review, not by the test. The hooks step narrows the test's comments to say so and adds reasoned exclusion rows for `PWD` (read by `os.Getwd`) and, on Windows, `PATHEXT` and `NoDefaultCurrentDirectoryInExePath` (read by `exec.LookPath`). The hooks step also isolates the tests from the real home: every `TestMain` that calls `Clear()` points `DIRECTOR_HUB` and the home directory at a temporary directory (§10, the hooks step), so a test that forgets to set them can no longer reach `$HOME/.director`.
- **A `TestMain` calls it** in cmd/director (new), internal/hook (replacing the one-variable version), internal/install (new; its node smoke test passes `os.Environ()` to the plugin, opencode_plugin_node_test.go:54) and test/integration (before the binary is built and run). A test that needs one of the cleared variables sets it with `t.Setenv`, as hook_test.go:2851 already does.
- **Each work order's gate is run twice:** once plainly, and once as `DIRECTOR_DISABLE=1 CLAUDE_CODE_SESSION_ATTENDED=0 CLAUDE_CODE_ENTRYPOINT=sdk-cli CLAUDE_CODE_SESSION_ID=z CODEX_THREAD_ID=x OPENCODE_SESSION_ID=y go test ./... -race`. Both must pass.

**Windows.** Cases that rely on unix permission bits skip on Windows and for root, in the way emit_test.go:341-347 does today: the unreadable-log rows of C8 and C23 and the unwritable health dir of C31.

## 10. Build record (work orders for builders)

**This section records how v1.24.0 was built; it is no longer a plan.** Items 1 to 6 below (WO1, WO2, WO3, the hooks step, the cutover step and the docs step) and steps 1 to 10 of the ship sequence are done: pull request #99 merged as `f9a6519`, and v1.24.0 was released on 2026-11-30. The work orders and steps keep the wording they were carried out from, so their instructions and future tense are those of the build. What is still ahead is the deferred work orders (WO4, WO6 and WO8, §0.1) and the maintainer's decisions after the trial (step 11, §9.8).

**Five rules for the whole sequence:**
1. **One integration branch.** WO1 to WO3, the hooks step, the cutover step and the docs step land on one branch, which merges to main once, at release. Nothing ships ahead of it.
2. **No intermediate build on a real hub.** No binary built from the integration branch is installed on a PATH, wired into hooks, or pointed at a real hub. Tests and replays use temp hubs and hub copies. If a harness loads `skills/director/SKILL.md` or the commands straight from a checkout (a symlink), the branch is checked out somewhere else: the new texts must not reach sessions that still run the old binary, where "a root retires nothing" is false.
3. **A test is rewritten by the work order that breaks it,** never earlier and never later. Each work order below lists the tests it rewrites, taken from the test files at `b41c438`. A builder who finds another test broken by its change rewrites it too and names it in the hand-over; a test broken by something outside the work order's scope is reported, not edited.
4. **Every work order passes the gate of §9.9 on its own,** in both of its runs.
5. **A comment or docstring is fixed by the step that makes it false,** like a test under rule 3. §7 lists the stale comments: each step takes from that list the ones its own change falsifies, and the rest wait for the deferred removals. Known so far: the hooks step takes health.go:13-15 ("every Dispatch outcome" is logged, where a muted hook logs nothing); the cutover step takes the comments that state the old retirement or consolidation rules (render.go:38, :133-136 and :142-146, brief.go:94-100, sessionstart.go:355 and :406).

Where items 1 to 3 below name WO4, WO5 or WO7, read the hooks step, the cutover step and the docs step.

The writer keeps stamping schema 1 through the hooks step. That is what lets WO1, WO2 and the hooks step pass the existing suite: tests that drive `runEmit` and assert today's sweep (emit_test.go:420-470, and the others listed under the cutover step) stay green until the cutover step. Part 1 of that step rewrites only the subcases whose shape its guards refuse, and the commit that changes what the writer writes rewrites the rest.

1. **WO1, schema read side and fold (stop for review: the fold and the event schema are the system of record).**
   - **Scope:** `SchemaV1`, `SchemaV2`, with `SchemaVersion` left at 1; Validate accepting 1 and 2 with the v2 charset rule; `event.Era`; `id.Time`; fold.go per §3 (two note maps, the three-part survival test, era-gated attribution, the direct-conclusion retire); `Projection.NewerSchema`; the §6.3 docstrings; F1-F26; P1 with its two reference folds (§9.1); `hack/replay/legacy.sh`; `internal/testenv` and the `TestMain` functions of §9.9 in cmd/director, internal/hook, internal/install and test/integration.
   - **Rewrites:** event_test.go:95 (version 2 is now valid: the refused case becomes 3, plus 0). The fixture move to `SchemaV1` in the 12 files of §2 is a rename with no assertion change, because both constants are 1. internal/hook/disable_test.go:13-19 (its `TestMain` now calls `testenv.Clear()`). cmd/director/main_test.go:23-24: the `_hook` cases set no hub or home override, so `_hook sessionstart` resolves the real hub (hookcmd.go:25-34) and logs a health line there (adapter.go:295-300); they get a temp `DIRECTOR_HUB` through `t.Setenv`.
   - **Accept:** the gate with the rest of the existing suite untouched (that it stays green is itself legacy evidence); F1-F26 and P1 green, P1's shape counters all non-zero; C17(a); the legacy replay shows zero diffs on a copy of every available hub. Then STOP for review.
2. **WO2, read verbs, retired verbs and doctor.**
   - **Scope:** `open-items --all`, `--closeout` and the flag rules (§4.4); render (marker, newer line, JSON field, §4.6); brief (header, marker, age line, `--project` help, §4.5); the `status` alias and the three stubs (§4.7), with `runStatus`, context.go:42-54 and fleetcmd.go gone; adopt's fleet row removed; doctor checks 1-5 and 7 (§4.8) with the install renderer refactor and `firstSchemaV2Release = "v1.24.0"`. `render.Status` and status.go are not touched here (§7).
   - **Rewrites:** render_test.go:657-699 and brief_test.go:183-196 (marker text); closeout_routing_test.go (`TestDoneWorkstreamRouting` removed, `TestOpenItemsWorkstreamTargetsSibling` kept and extended); stderrguard_test.go:124-134 (the `runDone` block goes: the function is gone and the stub exits 0); test/integration/integration_test.go:199-236 (`TestT3ResumeAcrossCompaction` loses its `register` calls and its `status` assertion and asserts the same thing through `brief`; C18 is added); adopt_test.go and adopt_routing_test.go (fleet row).
   - **Accept:** the gate; C17(b), C18, C19, C25, C29, C30, C32, C33; doctor unit tests for each check, including "after `director install --all`, the copies check reports nothing", and the files `director install --all` writes into a temp home are byte-identical to those a `b41c438` install writes there, the `bin/director` symlink aside (it points at the installing binary). The comparison is made once, at this work order: later work orders change installed files on purpose (the renderer refactor changes no installed byte); the legacy replay with the WO2 permitted deltas (§9.5).
3. **WO3, the canary work order (no Go change; it may run beside WO1 and WO2; WO4 waits for the rows that gate it, and WO7 for the others).**
   - **Why it exists:** several harness questions (now settled, below) decided what the hooks do (the Codex child-hook classifier, the fork rule, whether Claude Code receipts may be trusted), and some could stop the design. Answering them after the hooks are built would mean building on a guess and changing reviewed code late. Almost all of them are payload or environment captures that need no Director binary.
   - **Scope:**
     1. **Captures stay private.** No capture file is committed. Raw captures hold ids, home and temp paths, prompt text and, for Codex, account data; the 2026-11-13 run and every later run are recorded as rows of §9.7.1 (observation, harness version, date), and the scripts that produced them refuse an output directory inside a git work tree. `hack/canary/last-tested.json` and the retention rule of hack/canary/README.md are not touched. (Amended 2026-11-21. The first version of this item committed sanitized captures, with a sanitizer, a leak-check script and a Copilot canary module. That put a private-to-public boundary into a step whose purpose is to answer questions: the tools drew most of the review findings and no review found a leak in the data, so they were removed.)
     2. **Extend the logging hooks** (hack/canary/claude-code/hooks/logger.sh, hack/canary/codex/hooks/logger.sh; today they save the payload and no environment): at every hook event, save an allowlist of environment variables (the two attendance variables, the three session keys and `DIRECTOR_DISABLE`; nothing else, so no secret can be captured) and, on Codex, an opt-in copy of line 1 of `transcript_path` taken at hook time (the `--line1` hook argument, refused when the results directory is inside a git work tree). The attendance check can then be re-run from the repo on every release (RC-4). (Both loggers were extended for the settling runs; the Codex logger's extension was removed once the questions were settled and remains in the branch history, so only the Claude Code logger saves the environment now, and RC-4 reads that.)
     3. **The Codex trust step.** The scratch hooks must be allowed to fire: either with the flag the Codex probe already uses (hack/canary/codex/probe.sh:32, :111-113), or by the maintainer trusting them in-product once in the scratch `CODEX_HOME`. After that the rows marked S are scripted.
     4. **Run every row that was in §9.7.2 (done: §9.7.1).** The rows marked M were the maintainer's. A builder ran the rows marked S and prepared the scripts and the settings files for the others.
     5. **The fold-in commit.** For each row: move it to §9.7.1 with its version and date, and apply its consequence to every section, test case and work-order line that states the changed rule (the row names them; a search for the rule's terms finds any other). Where the outcome is the first one listed, nothing else changes. The commit ends with a consistency read: no case in §9 and no line in §10 contradicts §5 as amended. This document is kept at `docs/specs/2026-11-13-workstream-identity-design.md`: WO3 commits it on the integration branch before its fold-in, and the fold-in is a commit there. §9.7.1's observation table stays in this document: it is the record, and §5's O-… references resolve to it.
   - **Rows that stay on the release candidate:** RC-1 and RC-4 (§9.7.3). RC-1 needs a built binary, and RC-4 repeats on every release.
   - **Status, 2026-11-24: step 3's questions are settled, and no stop is open.** Every row that was in §9.7.2 was run, or recorded as not run (OC-A, a maintainer decision of 2026-11-20), and is in §9.7.1; each answer is applied to §5, §9 and this section. The Codex child-hook row found that every Codex subagent payload carries `agent_id`, so `subagent()` already mutes a child's tool hooks and no Codex test is added (§5.4). The interactive `/fork` row (CC-D) found an unmuted side copy, which the maintainer accepted with no code change (§5.3). WO4, WO5 and WO7 build from this document as it stands: none waits on a canary row.
   - **Accept:** every row that was in §9.7.2 is either folded in as a row of §9.7.1, or recorded there as not run with the fallback its row named; no stop is unresolved; the maintainer has read the fold-in commit (it is a spec edit, reviewed at the stakes of the hooks it specifies); the gate still passes. A row is settled when it is folded in or recorded as not run, no stop it raised is open, and the maintainer has read that part of the fold-in. WO4 is dispatched once the rows that gate it are settled; WO7 needs the others.
   - **After WO3, a canary consequence is never an unowned edit.** One that changes code goes to the work order that owns the code, or to a named follow-up with the gate.
4. **The hooks step: two stateless mutes, the newer-schema preamble, test isolation.**
   - **Scope:**
     - **The two mutes of §5.4,** `subagent()` (with the `AgentID` adapter field of §5.1) and the Claude Code print-mode pair, checked once in `Dispatch`, right after the event is routed (adapter.go:336-347) and before any handler runs, which gives all four handlers the test order of §5.4. A muted SessionStart never reaches `identity.Resolve`; the flavor is computed first, because the print-mode pair applies to Claude Code only: it injects nothing, registers no fleet row, and logs one health line, `muted: <reason>`, built with `hook.MutedPrefix` (internal/hook/health.go:40). A muted PostToolUse, Stop or SessionEnd returns before any effect: no heartbeat, no nudge of either kind, no emit guard, no fleet archive, no health line. The one exception is a subagent's PostToolUse on Claude Code and Codex, for which `Dispatch` runs the heartbeat alone (`refreshFleetRow`, §5.4) and drops its error.
     - **The newer-schema preamble** (§5.5).
     - **Doctor's mute check, trimmed of its marker parts** (doctorchecks.go: the `countMuteMarkers` path and the lines that report markers), with `TestDoctorMutesMarkers` and the sessions subtest that seeds markers. The count of muted starts by reason stays.
     - **Test isolation, built first as its own order,** so that every later test run is isolated and a red gate has one cause. No test process, and no child process a test starts, may resolve a hub or a home directory under the real home. Every `TestMain` that calls `testenv.Clear()` also calls a new testenv function that points `DIRECTOR_HUB`, the home directory (`HOME`, and its Windows kin) and `XDG_CONFIG_HOME` at a temporary directory, removed when the binary exits. `Clear()` itself keeps leaving them alone (testenv_test.go:65-79 pins that). The same function also removes every variable of git's own `GIT_` namespace from the test process (`ClearGit`; a `TestMain` that runs git or `go build` before it calls the function calls `ClearGit` first, as the integration test does): with `GIT_DIR` exported, as inside a git hook, a test's `git init`, `git config` or `git commit` would otherwise act on that repository. Director's code reads none of these variables, so they stay out of `Clear()`'s list, and the drift test fails if that changes. The packages whose tests run git with no `TestMain` today (internal/identity, internal/fleet, internal/adopt) gain the same one. Known traps: the integration test builds the real binary (integration_test.go:47-52), so it builds before the home directory changes; `os.Exit` skips deferred calls, so the temporary root is removed explicitly after `m.Run()`; and the guard test, which asserts that the hub and the home a test resolves are under the temporary root, compares paths after resolving symlinks.
     - **Carried from the review of WO1's test environment:** `internal/testenv`'s drift-guard comments are narrowed from "every variable" to best-effort conventional forms (§9.9), and its exclusion table gains reasoned rows for `PWD` (`os.Getwd`: cmd/director/context.go:30, doctorcmd.go:214) and for the Windows `PATHEXT` and `NoDefaultCurrentDirectoryInExePath` (`exec.LookPath`).
   - **Rewrites:** none of the fleet expectations in hook_test.go change, because the fleet stays. The doctor tests named above are trimmed. Rule 3 covers any other test this change breaks.
   - **Accept:** the gate; K4, K5, K15, K17 and K18 as reworded in §9.3; C17(d); the isolation guard test.
5. **The cutover step: emit write path, stamp flip, and every text that states write semantics (stop for review: this is the event-schema change).**
   - **Scope, in two parts.** The gate passes at the end of each part.
     - **Part 1, era-independent commits** (they are true under either stamp, so they may land as several reviewable commits): `--workstream`, the charset and invalid-D messages; the §4.1 derivation and guards with the no-receipt remedy order (§0.1); the log-read matrix; the newer-schema and note-ref refusals; `NewerSchemaError` and the invalid-D message in resolve and promote (§4.2); the removal of `closeOutNudge` (sessionstart.go:251-261, :488-536) and the reworded concurrency note (§0.1); and `hack/replay/legacy.sh` refuses special files (a FIFO and the like) in the copied `projects/` tree before the `cksum` fingerprint, where legacy.sh:297 hangs on a FIFO with no writer. Part 1 also carries line 1 of the echo (the workstream the event landed on, with the checkout default when the two differ: emit.go:135 prints the default, which is false once an event lands elsewhere) and the comment at store.go:75-79, which its refusals make false.
     - **Part 2, the cutover commit** (one commit, because each piece is false without the others):
       - `SchemaVersion = SchemaV2`;
       - the echo's second line and the pre-append report (§4.1) (its replaced, unresolved and skew lines), together with the removal of emit.go:147-353: the old warnings describe the sweep that stops existing here, and the new lines replace them on the same surface;
       - the `vetNoteRefs` texts at :435 and :449;
       - the choice block, which replaces `resumePoint` (§5.5; sessionstart.go:286, :590-599): 'a handoff retires only what `--refs` names' is false under the schema-1 stamp, so it lands here and not earlier;
       - the texts: emit flag help; §6.1; §6.2; §6.4; §6.5; §6.6; §6.7; the stamp comment at event.go:25-27; the package doc of fold.go (:1-7, §6.3), which still names `status` as a view; the comment at retired.go:8.
   - **Rewrites:** emit_test.go `TestRunEmitRoutingEcho` (:24), `TestRunEmitImplicitHandoffWarns` (:78), `TestRunEmitHandoffWarningNeedsALivePosition` (:285), `TestRunEmitImplicitHandoffRecovery` (:420), `TestRunEmitNoteConclusionConfirms` (:508), `TestRunEmitNoteConclusionRecovery` (:680), `TestRunEmitNoteRefsRefuseHandoffs` (:815), `TestRunEmitConclude` (:962), `TestCompleteCommandTemplateIsAcceptedByEmit` (:1322, C22); hook_test.go's protocol and guard strings (:319-366, :764-769); complete_conclude_test.go (its `--conclude <handoff-ulid>` constant at :19 no longer matches the template; the A4 pin is added); handoff_route_test.go (becomes "no installed copy names `gh pr view`"); write_test.go:44-45 keeps asserting the stamp and needs no edit. `TestWriterStampStaysSchemaV1` (era_test.go:38-45) becomes the schema-2 pin. hook_test.go seeds its logs through `event.Emit` (44 call sites), so those events become schema 2 here; its stacked-position cases name their parents in refs (:2648-2752) and fold the same in both eras. Any test that passes `event.Emit` a workstream name outside the charset, or that relied on a ref-less handoff sweeping, surfaces when the suite runs and is rewritten here under rule 3. From the payload: hook_test.go's resume-point block (:306-311, :402, :513, :2667-2718) and the wordings at :2726 and :2767 are rewritten around the choice block; the four close-out nudge tests (:571-741) are removed with the nudge; the two concurrency-note tests (:2790-2878) are reworded.
   - **Accept:** the gate; C1-C10, C12-C16, C17(c), C20, C22-C24, C26, C27, C31 and C34, as reworded in §9.2; A1, A2, A3 and A4; K13 (its choice-block part); the legacy replay re-run with the permitted deltas of this step. Then STOP for review of the cutover commit and of the step's whole diff.
6. **The docs step.**
   - **Scope:** §6.8 as amended; §8 as a docs section; the release-notes draft with its four required parts (§8); `spec_lifecycle_test` if the lifecycle table it checks changes. Also the documents that entered main after the line lists of §6.8 were taken: docs/getting-started.md:268-280, which restates the `DIRECTOR_DISABLE` and shared-service text and must name Codex beside OpenCode 2 as the amended README row (§6.8) does; and docs/architecture/02-constraints.md, 08-crosscutting-concepts.md and 11-risks-and-technical-debt.md, which restate the implicit mark, the conclusion high-water mark and `director status`. How ADRs 0001 and 0004 are superseded is the maintainer's call when this step's order is written.
   - **Accept:** the gate. `TestNoRetiredVocabulary` is not built (§0.1); the one search of the ship sequence uses the lists below.
     - **Files:** README.md, docs/getting-started.md, docs/why-director.md, docs/dogfood.md, docs/README.md, site/index.html, skills/director/SKILL.md, internal/install/commands/*.md.
     - **Forbidden substrings:** `director done`, `director status`, `un-consolidated`, `retires every older`, `rehydrated from`, `whose PR is already merged`, `Close-out pending`.
     - **Allowed lines, each identified by a substring:** the upgrade section's step 4, which quotes the old rule on purpose so that users can search for it (`Update anything else that restates the old rules`); and lines that state the deprecation (`deprecated alias of`, `is deprecated and now runs`, `is retired:`).
     - The new ceremony texts need no exception: §6.4 says "sweeps every older position" where it describes the old binary.
     - Historical files are out of scope on purpose and stay as written: docs/specs/ (apart from the edit of §6.8), docs/plans/, docs/review-*, docs/handoff-*, hack/canary/*/findings/, and any stale worktree copy under `.claude/`.

**Deferred work orders (not in v1.24.0, §0.1). Their text is kept as it stood at `ed4c069`; the test lines they cite will have moved by the time they are built.**

- (Deferred, §0.1) **WO4, session files and lifecycle hooks. Dispatched only after the WO3 rows that gate it are settled; it builds §5 as the fold-in commit left it.**
   - **Scope:** adapter fields (§5.1); the `internal/session` package: files, the generation rule, GC, presence counts, and the receipt reader with `case1Enabled` (§5.2, §5.3); mutes (§5.4); SessionStart steps 1-3 (§5.5: mutes, identity, session files; `refreshFleet` goes; the payload is not touched yet, so `sessionUUID` and the payload's fleet reads stay until WO6); PostToolUse with the touch and the CC output-match receipts (§5.6, §5.3); Stop (§5.7); SessionEnd (§5.8); the plugin's hand-over source (§5.9, first bullet); `.gitignore` (§5.10).
   - **Rewrites, hook_test.go, fleet expectations of the four handlers:** `TestSessionStartInjectsGroundTruth` (:370-372, a session record replaces the row), `TestSessionStartThrowawayDoesNotRegister` (:425-437, becomes K16), `TestSessionStartRegistersBranchForGone` (:444-479, removed), `TestStopAlreadyArchivedRowIsQuietSuccess` (:802-837, removed), `TestStopPayloadWithNonStringLastMessageStillParses` (:1138-1147, the row checks go), `TestStopBlockKeepsFleetRowLive` (:1250), `TestStopAllowArchivesFleetRow` (:1283), `TestSessionEndArchivesFleetRow` (:1317) and `TestSessionEndAlreadyArchivedRowIsQuietSuccess` (:1359) (rewritten around `.ended`), `TestSessionEndResolveFailureDegradesToLog` (:1394-1414, its `resolve workstream` failure line no longer exists: SessionEnd is git-free), `TestPostToolUseDisabledByDefault` (:1433-1437, the touch replaces the heartbeat row), `TestPostToolUseThrowawayDoesNotHeartbeat` (:1443-1456), `TestSessionStartCopilotDialect` (:2998-3001) and `TestStopCopilotSkipsEmitGuard` (:3039-3060, the row before and after the stop).
   - **Rewrites, hook_test.go, old-payload tests that obtain a fleet row by dispatching a SessionStart.** With `refreshFleet` gone no dispatch writes a row, and the old payload still reads rows until WO6. So these tests keep testing the old payload and **seed their row directly** with `fleet.Register`, using the row shape `refreshFleet` writes today (sessionstart.go:152-166: workstream, session id, repo key, handle, branch, dir):
     - they fail without it: `TestSessionStartCloseOutNudgeForGoneSibling` (:583-588), `TestSessionStartConcurrentSessionNote` (the first session's row, :2808-2811, which the second start must see) and `TestSessionStartConcurrentNoteForThrowaway` (:2862-2866);
     - they would pass emptily without it, so they are converted too: `TestSessionStartCloseOutNudgeSkipsZeroItemGone` (:640-643) and `…ScopedToRepo` (:710-713).

     WO6 then replaces all of them with tests of the new payload.
   - **Rewrites, disable_test.go:** `TestDispatchDisabledIsInert` (:58-101) seeds its hub by dispatching a SessionStart and requires a fleet row (:82-85). The seed becomes the session record that dispatch writes; the hub-snapshot assertion stays.
   - **Known and accepted on the branch:** the old `## Resume point` text (sessionstart.go:596-598) and the old banner outlive the cutover commit until WO6.
   - **Accept:** the gate; K1-K12 and K15-K19 (there is no K14).
- (Deferred, §0.1) **WO6, the SessionStart payload.**
   - **Scope:** §5.5 step 4 (banner, other-sessions note, choice block, name hint, newer-schema preamble, and the four-field size line); removal of `closeOutNudge`, `concurrencyNote`, `resumePoint`, the fleet reads and `sessionUUID` (adapter.go:47-60); `hack/replay/payload.sh`.
   - **Rewrites:** hook_test.go's payload tests: the resume-point block (:306-311, :402, :513, :2667-2718), the four close-out nudge tests (:571-741), the two concurrency-note tests (:2790-2878), and the wordings at :2726 and :2767.
   - **Accept:** the gate; K13; C17(d); A1; a test for the size line's four fields over an under-budget and an over-budget fixture; G1 met on every available hub.
- (Deferred, §0.1) **WO8, removals.**
   - **Scope:** the four stale comments of §5.10, and §7 (the fleet package, status.go and status_test.go, the OpenCode Stop machinery and its smoke scenarios, the canary ROW verdict, the stale comments and strings, any test file left with no test). `TestNoRetiredVocabulary` is extended to every non-test `.go` file under cmd/ and internal/, comments included, with the §4.7 stub and alias messages allowed by the same substrings. It runs here and not in WO7 because the comments it would flag are fixed here.
   - **Rewrites:** director.smoke.mjs (every Stop scenario and assertion listed in §7 goes with the machinery it tests).
   - **Accept:** `go build ./...`; the gate (it includes the plugin node test via internal/install/opencode_plugin_node_test.go); `grep -rn "internal/fleet" --include=*.go cmd internal test` is empty.

**Ship sequence** (not a work order; each step names what a failure sends back):
1. Build the release candidate from the branch head, stamped with `-X main.version=v1.24.0-rc.N` (an unstamped build reports a VCS-derived version, which doctor rates "compatibility unverified"), and run the gate of §9.9, both runs.
2. Run RC-4 (§9.7.3) with that binary, in an isolated home. A consequence that changes code goes back through the gate.
3. **Run the legacy replay (§9.5) on a copy of every available hub and record the outcome:** the hub, its event count, and every difference. Zero differences outside the permitted deltas.
4. **The by-hand payload comparison** (it replaces G1, §9.6). On a writable copy of the largest available hub, run the SessionStart hook of the released binary and of the candidate from the checkouts of its most active projects, and compare. The expected differences are the protocol text, the choice block, the removed nudge and the reworded note. Note the largest payload's size against the harness cap. A throwaway loop does this; nothing is committed.
5. **The downgrade drill.** On a hub copy, the candidate writes a schema-2 root handoff, a continuation and a conclusion; the released binary then renders that copy. What it shows is checked against the "what an old binary sees" text of §8 step 8, and a mismatch corrects the text.
6. **One search of the doc files for the retired phrases** (the lists of the docs step). It replaces `TestNoRetiredVocabulary`.
7. Write the release notes with their four required parts (§8).
8. **The maintainer confirms explicitly,** naming the replay outcome of step 3 and the comparison of step 4, before the release candidate is installed on any machine that works on a real hub and before anything is merged, tagged or released. Step 9 puts the first schema-2 writer on a real hub, and that cannot be undone (§8, step 9).
9. **The swap, in this order, on every machine that works on a real hub:**
   1. Checkpoint and close every running session. One binary serves every hook of every session, so the first event any session writes after the swap is schema 2; closing them first makes that write deliberate.
   2. Copy the released binary aside.
   3. Copy the hub's `projects/` directory aside and record its per-log line counts. A restore covers `projects/` only.
   4. Install the release-candidate binary and run `director install --all`.
10. **Only then do the texts move.** Merge the integration branch, tag v1.24.0, release; a checkout that a harness loads the skill or the commands from (a symlink into a clone) moves to the merged main only after step 9 is done on that machine (§8, step 1). **A rollback runs the other way:** that checkout returns to the old release first, then the binary and its `director install --all` (§8, step 9).
11. Run the trial (§9.8).

## 11. Appendices
**(a) Facts a launcher or another tool may rely on** (generic; nothing in this spec depends on any tool using them):
- Any launcher may set `DIRECTOR_DISABLE` on agents it dispatches, except on a run that can start the shared OpenCode 2 service or a shared Codex service: each runs its hooks in its own environment, never the client's (O-CX11).
- Director mutes on its own only what it positively recognizes: subagents and `claude -p`. Everything else a launcher starts unattended needs `DIRECTOR_DISABLE`: Claude Code background, daemon and separate-process teammate sessions, Agent SDK hosts, every headless Codex run, and app-server threads.
- No harness gets read receipts in this release.
- A muted session, `DIRECTOR_DISABLE` included, can still run every `director` command.
- Text that teaches the old rules (a handoff without `--refs` sweeps; a conclusion retires everything older; `director done`; `director status`) is stale after this release (§8, step 4).

**(b) Separate proposals (pointers only; none is built here):**
- the open-items injection collapse, with a resolve-rate metric;
- the Codex `additionalContextLimit` setting (needs a per-entry field in the hook settings merge, and re-prompts trust);
- a Codex SessionEnd hook entry, so that Codex presence ends before the 4h TTL (it needs a per-entry `timeout` in the hook settings merge, a review of that merge, and a trust prompt for every Codex user);
- the main-checkout repo-key lookup;
- Copilot read receipts: the agent shell carries `COPILOT_AGENT_SESSION_ID`, equal to the hook `session_id` (O-CP3), so a CLI-written receipt keyed like OpenCode's is possible;
- the session-name hint outside Claude Code: OpenCode delivers user-set and generated titles through the same event with no field telling them apart (obs, in the events a plugin receives), Copilot delivers no name to hooks (O-CP4, prompt mode), and Codex has none (doc);
- Codex read receipts: the CLI writers in `show` and `emit`, a generation advance for an id the rollout did not prove, and `case1Enabled[codex]`. They wait for a measurement of how often a sandboxed run can write them; the hook id equals line 1's `id` (O-CX5);
- the age rung of §5.5, if the payload measurement that ends the post-release trial justifies it (§9.8);
- a derived `concludes:` line in `show` for a note that concludes positions.

**(c) Sources.** The Director log decisions this document absorbed; `director show <ulid>` prints each original. Several were amended by later ones, and this document states the outcome. The scope of v1.24.0 and the replacement of ADR 0001 and ADR 0004 are recorded in [ADR 0005](../adr/0005-workstream-identity-and-exact-retirement.md).
- `01M62S59Z5FGE5V43168HZDZ1B`: human roles stay out of scope; a session's line is identity, never routing (§1.1, §1.2).
- `01M62TM0SR3GAP2VXJSA2QCBEC`: the workflow answers behind the requirements (§1.1).
- `01M6P8178QEG4S9DY0QT5AA8FE`: detect before preventing, mute only on positive signals, an era-gated fold (§1.1, §3.1, §5.4).
- `01M6S8WCPCM9GEXMJPK7JPQXSQ`: the core: lines by reference, schema-2 exact retirement, explicit close-out (§0, §2, §3).
- `01M70X17WWE6HBMS9HST5G8TRW`: the shared-service exception, the age line in `brief`, a routing-only choice block (§1.1, §4.5, §5.5).
- `01M71N5KHDSTKS0XWAC1GKHRAW`: no `concludes` field: a schema-2 note ref that names a handoff is an exact conclusion (§0, §2).
- `01M71N7HPQ0450110V7RQSSQKF`: the spec stays generic: no role names and no migration plan (§1.2, §8).
- `01M71NTE59SH4P91279K34P2T0`: no coupling to any other tool; a session finds its line from Director's own protocol (§1.2, §5.5, §6.1).
- `01M71NYA5A6DEER6D545NJ3D15`: the session-name hint as an exact match (§5.5, deferred).
- `01M735HS5Y4XN19KDZ09JM5FZH`: review batch 1: no hint without a match, name the line first, the `status` alias (§4.7, §5.5, §6.1).
- `01M75MGXEASDH5EEJGQKS6EDNT`: review batch 2: ships as v1.24.0, decision refs fail closed, the close-out window, the print-mode mute (§4.1, §4.4, §5.4, §8).
- `01M7AM5JXP4TF8W7AK6FT2F6PJ`: revision 2 calls: the two-signal mute, the echo's second line, unknown note refs refused (§4.1, §5.4).
- `01M7BKCGZGBQJAKESHVBY6FG2M`: revision 3 calls: Codex SessionEnd and Codex receipts deferred, the close-out triage of a session's own items (§4.4, §6.5, §11(b)).
- `01M7GW97X791Y9NAXR6D1FQ6XK`: schema-1 handoffs keep the legacy identity (§3.1, §3.5).
- `01M7H82XNQ2SKKQZ2MRCCJM3SY`: doctor's version rule and its 14-day late-write window (§4.8).
- `01M7XC18PG3S2VXSBP3CQR5GC8`: an id reused across workstreams keeps its legacy fold; one handoff id on two lines of different eras is unsupported (§3.1).
- `01M7Y2XV08P7ZDE4ZQ61ABPSYB`: Claude Code `--agent` sessions are not muted (§5.1).
- `01M88CGSQ246X820RN4Z21X8A3`: the `/fork` side copy stays unmuted (§5.4).
- `01M88FHMK8GDNVMWF0YY1DBDE3`: Codex subagent tool calls are muted by `agent_id` alone (§5.4).
- `01M8D6NVZW7AJ20KRGWDZ4KR9S`: upgrade safety: the old binary kept, `projects/` copied, sessions closed, the binary before the texts (§8, §10).
- `01M8MRPVQWTMV1BP562AKPZY8A`: a subagent refreshes its parent's row, `--area` refuses control characters, an error while writing the log is not a refusal, later schemas never retype a field (§2, §4.1, §5.4, §6.4).
- `01M8N8MM1VX4H7Q7CNM8TDJ77F`: `--settings` refuses a flag-shaped value (§4.1).
- `01M8PJP4WCZPWGB980VQAJ12JT`: the wording for a session's own piled-up positions (§6.1, §6.4).
- `01M8PKJYKKKGXF84YWJHC529ZX`: the first-handoff line, the several-positions sentence, the concurrency note (§0.1, §5.5, §6.1).
- `01M8PY8XRE7EKM0E5XNSY3SVQA`: `--conclude` only positions you wrote; ask before concluding another session's (§4.1, §6.1).
