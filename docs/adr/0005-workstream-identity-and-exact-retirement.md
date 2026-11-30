# 0005. A line of work has a name chosen at write time, and retirement is exact

- **Status:** Accepted
- **Date:** 2026-11-26 (the design was written on 2026-11-13, the scope of v1.24.0 was set on 2026-11-26, and the cutover was accepted on 2026-11-28)

## Context

A workstream used to be derived from where a session ran: the repo plus the branch, so every session on one checkout shared one workstream. A workstream's live handoffs are its resume stack, and until v1.24.0 two rules removed a position from it without any event naming it:

- **The implicit mark.** A handoff with no usable `--refs` retired every older position of its workstream.
- **The conclusion high-water mark.** A note that concluded a handoff retired every handoff of that workstream at or below it.

Both are sweeps over positions their author never named. [ADR 0004](0004-handoff-supersession-by-set-membership.md) and [ADR 0001](0001-handoff-conclusion-is-explicit.md) narrowed them at the write site (supersession by set membership, `--conclude`, live targets only) and left them in the fold, and ADR 0004 recorded the residual hole: a ref-less handoff emitted last still retired a parallel session's position. Parallel sessions on one checkout are an ordinary way of working, and they kept losing positions to these two rules: a session that handed off without naming what it started from, or one that concluded the newest position of a line, took its siblings' positions with it, and the digest did not say so.

Four constraints applied:

- No new event kind and no new event field: the write side is frozen ([section 2](../architecture/02-constraints.md)).
- The fold stays a pure function of the set of events, so `director render --verify` keeps passing.
- The log is never rewritten ([ADR 0003](0003-log-is-never-compacted.md)), so events already written keep their meaning.
- One `director` binary serves every hook of every session on a machine, and a binary may read events that an older or a newer one wrote.

## Decision

From schema 2 on, retirement is exact and nothing sweeps: a handoff retires exactly the positions its `--refs` name, a note concludes exactly the handoffs it names, and a line of work carries a name chosen when the event is written. Events already stored as schema 1 keep the rules they were written under.

1. **A handoff retires exactly the positions its `--refs` name.** They are handoffs of its own workstream with lower ids. A handoff whose refs name none is a **root**: it lands on `--workstream <name>` or on the checkout default, beside any live positions, and retires nothing.
2. **A note concludes exactly the handoffs it names**, through `--conclude`, whatever their workstream.
3. **A line of work carries a name chosen at write time.** `--workstream <name>` goes on any emit (letters, digits, `.`, `_` and `-`, and not `.` or `..`). Without it an event lands on the checkout's default workstream, derived from the repo and the branch as before. No field was added: it is the same `workstream` field, decided once. Continuing the checkout's default line takes `--refs` only; continuing a named line takes `--refs` and `--workstream <name>`.
4. **The writer stamps `schema_version` 2, and the fold reads each event by its own era.** Schema-1 events keep the legacy sweep rules (the implicit mark and the conclusion high-water mark), over schema-1 positions only. Neither mark ever reaches a schema-2 position: it leaves the stack only when an event names it. An event stamped 3 or later folds by the schema-2 rules and is counted, so a surface can say its view is approximate. That holds only while the line still parses: a later schema may add fields, but it must never change the type of an existing field, and `schema_version` stays a JSON integer. Any value but a JSON integer or null fails the read of the whole log loudly and is not skipped, and a null reads as an absent field does, as schema 1 (see "Additive-only schema" in [crosscutting concepts](../architecture/08-crosscutting-concepts.md)).

At the write site `emit` refuses (exit 2, nothing written), on a handoff: `--refs` that name no handoff, `--refs` that span workstreams, `--refs` on a non-default workstream without `--workstream`, and `--refs` whose workstream differs from `--workstream`. On a note, `--refs` may name neither a handoff nor an id the log lacks, and each `--conclude` id must be a live handoff. A write that has to read the log exits 1 when the log cannot be read or holds schema 3 or later.

**What survives of ADR 0001 and ADR 0004,** so that their status lines stay true for events written from v1.24.0 on:

- A handoff is concluded only through a note's `--conclude`, and only if it is a live handoff.
- A note's `--refs` may not name a handoff, and now no id the log lacks either.
- Supersession is set membership, never a high-water mark, in both eras.

What does not survive for new events: the implicit mark, the conclusion high-water mark, the grandfather clause that read a ref-less handoff as a sweep, and the stderr warnings that described the sweep.

## Alternatives considered

- **Keep the sweeps and warn about them** (the position of ADR 0004, "detect before preventing"). A warning comes after the append, and a root that retires nothing needs none: a warning on every root would contradict "starting your own workstream is safe". The loss was in the rule, not in what the writer knew.
- **Treat every ref-less handoff as retiring nothing, with no version stamp** (the second option ADR 0004 rejected as naive stacking). On every existing log it resurfaces positions that the older rules had retired. The schema stamp is what lets new events take the rule while old events keep theirs.
- **A `concludes` field on notes.** It would make a conclusion explicit in the stored shape, but the write side is frozen: the version bump is the whole schema change. A schema-2 note ref that names a handoff is an exact conclusion because `emit` refuses every other note-ref-to-handoff shape, and a note ref to an id the log does not hold. The price is stated under Consequences.
- **A per-session identity kept in machine-local session files, with read receipts feeding a warning.** Deferred, not rejected: it supports the design without being it, answers no measured loss, and carries most of the new per-harness code and all of the new on-disk state. Adding it later needs no schema change, because it is never folded.
- **Forced consolidation**, where a handoff must name and merge every live position of its workstream. Rejected: two sessions on one line both stay visible to the next session, with no forced merge (a requirement of the design).
- **A major release** to announce the changed semantics. The module path has no `/v2` suffix, so a v2 tag does not belong to the module and `go install ...@latest` would keep installing the previous release, which is the stale-binary case this release warns about. It ships as v1.24.0, and the upgrade and rollback guidance is a README section.
- **Rewrite the schema-1 events as schema 2.** Ruled out by ADR 0003: the log is never rewritten, and a rewritten log would no longer fold to what sessions were handed before.

## Consequences

- **The fold carries two rule sets for good.** The log is never rewritten, so the legacy marks stay for as long as a log holds a schema-1 event. The cost is paid in the fold (a note's refs are kept per era, and the survival test is gated by the era of the handoff) and in the tests: a frozen copy of the fold that shipped before schema 2 (`internal/render/fold_v1_reference_test.go`) must match the live fold on schema-1 events alone, and a seeded mixed-era property test (`internal/render/fold_mixed_era_property_test.go`) covers the mixtures. A schema-1 position also stays exposed to the sweeps of any schema-1 write that comes after it.
- **Parallel positions are normal.** A root lands beside live positions, so the stack grows when sessions start their own lines, and only an event naming a position retires it. `/director:complete <workstream>` closes a finished line. When the project has a live position, the session-start payload ends with a "Resume choice" block, which names no workstream as the reader's own. The close-out nudge is gone, and the concurrency note no longer says a position may be a sibling's.
- **What an older binary sees.** It reads schema-2 events without checking them and folds them by its own rules: a schema-2 root looks like a sweep of older positions, and a schema-2 conclusion looks like a high-water mark. The digest it injects as authoritative is therefore wrong for those workstreams. Its own writes are schema 1 and, in its own view, sweep schema-2 positions too; an upgraded director never lets them sweep a schema-2 position. Downgrading runs, because the log never changes, but the old binary's view stays stale for good, and a schema-1 position swept while downgraded stays swept. Returning to the exact earlier state means restoring a copy of the hub's `projects/` directory taken before the upgrade, which loses every event written since. `director doctor` names the binaries older than v1.24.0. The steps are the README's "Upgrading to v1.24.0".
- **A newer director's events degrade only if they still parse.** Folding schema 3 or later by the nearest rules this build knows works for a line that adds fields. It does not work for a line whose known field changed type, or whose `schema_version` is any value but a JSON integer or null (a null reads as an absent field does, as schema 1): the read of the whole log fails with an error naming the line, for every reader, and nothing is skipped. The rule is the one in "Additive-only schema" ([crosscutting concepts](../architecture/08-crosscutting-concepts.md)): a later schema may add fields and never changes the type of an existing one.
- **A ref is typed by what the log holds, not by what the writer meant.** A note ref that names a handoff concludes it, and only the CLI keeps that shape deliberate. A hand-written or merged log can still hold it, and the fold then reads it as an exact conclusion. The same late-arrival effect exists on handoffs on purpose: a handoff may carry a ref to an id the log does not hold, and if that id later arrives as a same-workstream handoff below it, the handoff retires it.
- **The route echo of [ADR 0002](0002-emit-echoes-its-route.md) gained a workstream and a second line.** It is still on stderr, and stdout is still the bare ULID. The first line is `→ <repo-key> · <workstream>`, plus ` (checkout default: <D>)` when the event landed on a workstream other than the checkout's. A handoff then prints `handoff <ULID>: replaces <ULIDs>`, `handoff <ULID>: replaces nothing live` or `handoff <ULID>: root`. `replaces` lists the positions it named that sort below it and were live in the log as read; `replaces nothing live` means it named some below it and none was live (they had already been replaced or concluded). The last two gain `; N other live position(s) on [<workstream>] stay live` when there are such positions. A note with `--conclude` prints `concludes <ULIDs>`. These lines replace the implicit-handoff warning and the conclusion confirmation, which described the sweep. The decision of ADR 0002 stands, so it stays Accepted.
- **What this release cut and deferred.** v1.24.0 builds the emit path and the stamp, every text that states write semantics, two stateless hook mutes (a subagent and a Claude Code print-mode run), the session-start changes above, and the docs. It defers session files with the presence counts built on them, read receipts with the pre-append warning they would feed, the Codex mute marker (every headless Codex run is muted only by its launcher), the session-name hint and the other session-start changes, the OpenCode plugin changes, and the removals. It drops `DIRECTOR_DISABLE` refusals in the CLI: `DIRECTOR_DISABLE` stays hooks-only. The fleet stays as it was: its package and the hooks' fleet rows remain, `register`, `heartbeat` and `done` are stubs, and `status` is a deprecated alias of `brief`.

## Sources

- The design spec, [`docs/specs/2026-11-13-workstream-identity-design.md`](../specs/2026-11-13-workstream-identity-design.md): section 0.1 states what v1.24.0 builds, defers and drops.
- `01M8D6NR58YQG05EST4731AESH`: the scope of v1.24.0.
- `01M8EZBHA7KGXVYHQM6ZX677BD`: the close-out nudge removed.
- `01M8H6YDJFSSZZJY3SSDEC8BP9`: the cutover accepted.
- `01M8H6YH9H7Q728A7VAMEERSMZ`: how ADR 0001 and ADR 0004 are superseded.
