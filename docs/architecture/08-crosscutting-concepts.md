# 8. Cross-cutting concepts

Models and invariants that span several parts.

## The event model

Terms first.

- **The log** is one append-only NDJSON file per repository (`<hub>/projects/<repo-key>/log.ndjson`, written by `internal/event/store.go`). Each line is one **event**: a ULID (a time-ordered unique id; on one machine, sorting by it gives a total order), a kind, a **workstream** (the line of work the event belongs to: by default the checkout's own, derived from the repo and the branch, so sessions on one checkout share it, or a name the writer chose with `emit --workstream <name>`), a **schema version**, optional `refs` naming other events, and a prose body.
- **The fold** is `render.Fold` (`internal/render/fold.go`). It reads the whole set of events and resolves it into a **projection**: the active decisions, the open-set (the open-items nothing has closed), each workstream's resume points, and so on.
- **The digest** is the text rendering of a projection (`director render`) that sessions are handed at start. `brief` is another read model over the same log, joined with the CHARTER file. Neither reads the fleet rows, the per-session liveness files the hooks keep, or the clock. Only the hook that injects the ground truth reads the rows (SessionStart, or PreInvocation on Antigravity CLI), to count the other sessions mid-turn in the checkout.

In classic event sourcing the log is the means and the current state is the product. Here the log is itself the product: a decision journal of coarse, prose-bodied events, with projections as conveniences over it. Three invariants protect that shape. They name properties the design already has; none of them adds behaviour. (A fourth, the frozen write side, is a constraint: see [section 2](02-constraints.md).)

### 1. The fold is the merge

`Fold` is a pure function of the set of events. It sorts a copy of its input by ULID and applies only order-independent set logic, so any permutation of the same events folds to the same projection. `director render --verify` asserts this on use: it re-folds a reversed copy of the events and compares the bytes (`cmd/director/projection.go`).

Two facts make merging trivial. The log is a grow-only set, and closing and decision supersession are monotone: a close-marker or a decision's `refs` retires its target for good, and nothing un-closes or un-supersedes. Merging two logs is therefore set union, conflict-free by construction. That is the property of a state-based CRDT (a replicated data type that merges by union), reached without setting out to build one.

The rule that follows: **a feature that makes the fold transport-aware or order-dependent forecloses distribution, and must not be added.**

Where the promise is weaker, the code says so:

- A reused event id gives the sort no order to use. For such a log (hand-edited, written before `Store.Append` began refusing duplicate ids, or produced by two appends racing that check) the fold promises only input-order determinism.
- Same-millisecond ULID ties across machines are not detected yet. One machine has a total order; flagging cross-machine ties is deferred to multi-machine sync, and the fold never reorders to hide one (`internal/render/fold.go`).

Distribution is planned, not built. The intended transport is git: one NDJSON shard per repo and machine merges cleanly, with no server and no protocol, ever. Today there is one log per repo on one machine, and a networked-filesystem hub is a known v1 limitation (the NFS caveat in `internal/event/store.go`).

### 2. Human-rate writes only

The write rate is bounded by human attention: roughly 10 to 50 events a day across a whole portfolio. Director never ingests machine-rate events such as tool telemetry, CI signals or per-commit hooks. Doing so would bring in the whole classic scaling apparatus of event sourcing at once: snapshots for rebuild speed, projection lag, partitioning. In the code this shows as a single rule: events come from a session running `emit`, `resolve` or `promote`, and hooks write none ([section 2](02-constraints.md)).

At human rate those problems cannot arrive. A decade of heavy use is on the order of 100,000 events, and the fold over that many is expected to stay fast. Every read also parses the whole file, which is expected to be the larger cost at that size ([ADR 0003](../adr/0003-log-is-never-compacted.md)). Neither has a benchmark in the repo. Log snapshotting, deferred since the first design, is likely deferrable for good on performance grounds.

### 3. Additive-only schema

Every shape considered so far needed at most optional fields (`omitempty` in the Go struct, for example an author or an origin). A feature that needs a breaking change to the event shape is rejected. `schema_version` is stamped on every event from the first one, so a migration can branch on it, and one has: the writer stamps 2 from v1.24.0 on (`event.SchemaVersion`), and the fold reads each event by its own era (`event.Era`). Version 2 added no field. It changes what a handoff's and a note's `refs` retire (see [Supersession and lifecycle](#supersession-and-lifecycle)) and limits a workstream name to one path-safe token. Events stored as version 1 keep their rules. An event from a version this build does not know (3 or later) folds by the schema-2 rules and is counted: the digest then says its view is approximate, and `emit` refuses the writes that would retire something on that log. That holds only while the line still parses, which is the reason the schema is additive-only: a later schema may add fields, but it must never change the type of an existing field, and `schema_version` stays a JSON integer. Any value but a JSON integer or null fails the read of the whole log with an error that names the line (`scan` in `internal/event/store.go`), and so does a known field of another type; the line is not skipped. A JSON `null` is not a change of type: Go's decoder accepts it for any field and leaves the field at its zero value, as for an absent one, so a `"schema_version": null` line reads as schema 1.

`status: promoted` and `promoted_to` were added this way. `Validate` runs only on the write path, so an older binary reading a log with promote-markers folds them as plain superseding decisions and shows the same active set (see the [promote ceremony](../specs/2026-07-06-promote-ceremony-design.md)).

The reasoning, and the distribution shapes that were explored and rejected, are in the [event-model vision](../specs/2026-07-05-event-model-vision-design.md).

Sources: `01KWT2NDC4MYFVJ5H2VXM0WAMZ`

## Supersession and lifecycle

Events are never edited. An event leaves the active view because a later event names it in `refs`. The one exception is the legacy era: handoffs stored as schema 1 (written before v1.24.0) also fall under two sweep rules, described under Handoffs below. What a ref means depends on the kind of event that carries it and the kind it names, and each meaning is reserved:

| An event that is... | whose `refs` name... | retires the named event by... | Written by |
|---|---|---|---|
| a close-marker (`open-item`, status `closed`) | an `open-item` | closing it | `director resolve` |
| a `decision` | a `decision`, of any workstream | superseding it | `director emit --type decision --supersedes` |
| a promote-marker (`decision`, status `promoted`) | `decision`s | promoting them (the fold treats it as supersession) | `director promote` |
| a `handoff` | a `handoff` of the same workstream with a lower ULID | superseding exactly that one | `director emit --type handoff --refs` |
| a `note` | a `handoff`, of any workstream | concluding exactly that one (a schema-1 note also concluded the older schema-1 handoffs on the named one's workstream: see Handoffs) | `director emit --type note --conclude` |

Any other `refs` are plain cross-links and retire nothing. The rules live in `internal/render/fold.go`.

**Open-items.** An open-item stays in the open-set until a close-marker names it. The marker is itself an `open-item` with status `closed`: it belongs to no set and is never retired. Before appending, `event.Resolve` checks that the target is an original open-item and not already closed, that the close says how the item ended, and that a destination it names can be followed; the CLI exits 2 for each of these rejections. The reason is the marker's body, and a destination is its first line, `resolved-to: <where>` ([ADR 0007](../adr/0007-a-close-says-how-the-item-ended.md)). The fold reads neither. It decides that an item is closed and by which marker, and `ClosingOf` (`internal/render/closing.go`) looks the words up when an item is shown, so nothing written in a reason can change what is open.

**Decisions.** A decision is active unless its own id appears in some decision's `refs`. The rule is set membership, not recency, and the fold checks no workstream, status or order: any decision's `refs` retire any decision they name. The write site keeps that deliberate: `emit` stores such a ref only from `--supersedes`, whose targets must be active, and refuses a `--refs` that names a decision or an id the log does not hold ([ADR 0006](../adr/0006-a-decision-is-superseded-explicitly.md)). A promote-marker rides the same rule. Its `refs` drop the promoted decisions from the active set, and the marker stays active as the pointer to the doc (`promoted_to`). Whether a target may be promoted again is write-side validation only (see the [promote ceremony](../specs/2026-07-06-promote-ceremony-design.md)); the fold stays monotone.

A superseded decision disappears from the digest instead of being listed with a marker. That is the design, because it saves injection budget. The event stays in the log, and `director show` serves it. The digest does not mark superseded decisions, because a marker spends injection budget. It also has no notes section, so a note that reconciles two decisions is not surfaced either. The choice between linking and superseding is the author's, so the injected protocol (`internal/hook/sessionstart.go`) and the protocol skill (`skills/director/SKILL.md`) state it beside the two handoff meanings.

**Handoffs.** A handoff records a **resume point**: the position the next session of a workstream picks up from. A workstream's surviving handoffs, in ULID order, are its **resume stack**. It normally holds one; it holds more when parallel sessions of one workstream handed off without seeing each other, or when a later handoff left an older one unnamed, and the digest then says `(N parallel positions on this workstream)` either way. A session never concludes such a position on its own judgment: if one looks covered by a later one, it tells the human. Which rules retire a handoff depends on the **era** of each event, read from the event's own `schema_version` (`event.Era`), so the fold stays a pure function of the set of events.

*Schema 2, written from v1.24.0 on: exact retirement.* A handoff leaves the stack only when an event names it. Nothing sweeps.

| Path | The handoff is retired if... | Kind of rule |
|---|---|---|
| Supersession | a handoff of the same workstream names it in its `refs`, and its id is below that handoff's own | exact set membership |
| Conclusion | a note names it in its `refs` (the note may belong to any workstream) | exact set membership |

A ref that names a note, a decision, an open-item, another workstream's handoff, an id the log does not hold, or an id at or above the handoff's own is a plain cross-link and retires nothing. A schema-2 handoff none of whose refs qualifies as supersession is a **root**: it retires nothing and lands beside whatever is live on its workstream. (An id the log does not hold retires nothing yet: the fold recomputes over the whole set, so if the id later arrives, in a merged log, and qualifies, the event that named it retires it then.)

The write side keeps this exact. A handoff's `--refs` replace exactly the positions they name, all of one workstream, and `emit` refuses (exit 2, nothing written) refs that name no handoff, refs that span workstreams, refs on a non-default workstream without `--workstream`, and refs whose workstream differs from `--workstream`. A note concludes a handoff only through `--conclude`: its `--refs` may name neither a handoff nor an id the log lacks, and each `--conclude` id must be a live handoff. A write that has to read the log (a handoff with `--refs`, a note with `--refs` or `--conclude`, a decision with `--refs` or `--supersedes`) exits 1 when the log cannot be read or holds schema 3 or later. The checks are `routeHandoff`, `vetNoteRefs` and `vetDecisionRefs` (`cmd/director/emit_route.go`, `cmd/director/emit.go`). The fold itself reads any note ref that names a handoff as a conclusion, however it was written, so a note from before `--conclude` existed still concludes.

**Naming a line of work.** The workstream is decided once, when the event is written. Without `--workstream` an event lands on the checkout's default workstream; `--workstream <name>` puts any event on a named line. A name uses only letters, digits, `.`, `_` and `-`, and is not `.` or `..`: `Validate` enforces that for schema-2 events and does not check schema-1 names. Continuing the checkout's default line takes `--refs` only; continuing a named line takes `--refs` and `--workstream <name>`.

*Schema 1, written before v1.24.0: the legacy era.* Events stored as schema 1 keep the rules they were written under, over schema-1 positions only. The fold classifies a schema-1 handoff from its own refs: **explicit** if they name at least one handoff of the same workstream with a lower id, **implicit** otherwise. Supersession and conclusion above apply to both eras. Two high-water marks retire schema-1 handoffs on top of them:

| Path | The schema-1 handoff is retired if... | Kind of rule |
|---|---|---|
| Implicit mark | its id is below the highest implicit schema-1 handoff of its workstream (a handoff with no usable refs claimed everything older) | high-water mark |
| Conclusion mark | its id is at or below the highest of its workstream's handoff ids that any schema-1 note names (the note itself may belong to any workstream) | high-water mark |

Neither mark ever reaches a schema-2 position: that one leaves only when an event names it. A log whose handoffs are all schema-1 and implicit yields at most one resume point per workstream (the highest handoff, unless a note has concluded it), so logs written before explicit supersession fold unchanged. The legacy marks stay because the log is never rewritten ([ADR 0003](../adr/0003-log-is-never-compacted.md)): old events keep folding by the rules they were written under. An older binary can still write schema-1 events after the upgrade, and they sweep schema-1 positions only. Concluded and superseded handoffs stay in the log. The choices behind these rules are [ADR 0005](../adr/0005-workstream-identity-and-exact-retirement.md) (schema 2), and [ADR 0004](../adr/0004-handoff-supersession-by-set-membership.md) and [ADR 0001](../adr/0001-handoff-conclusion-is-explicit.md) (the legacy era, which ADR 0005 supersedes for new events).

**Notes.** A note is never retired and never appears in the digest; the manifest only counts it. A note's `refs` are cross-links, except that naming a handoff concludes it (above). `emit` stores a note's `--conclude` ids there and refuses a `--refs` that names a handoff or an id the log does not hold.

**Seeing what happened.** Each kind has a small lifecycle vocabulary (`internal/render/lifecycle.go`):

| Kind | Live state | Retired by |
|---|---|---|
| decision | `active` | `superseded` (decision refs), `promoted` (promote-marker) |
| open-item | `open` (`resolution-marker` for a close-marker) | `closed` |
| handoff | `resumable` | `superseded` (a handoff that names it; for schema 1 also the implicit mark), `concluded` (a note that names it; for schema 1 also the conclusion mark) |
| note | `recorded` | never |

`director show <ulid>` prints the event as recorded, except that a closed open-item reads `[status:closed]` in its first line, and, only when the fold says it is retired, one derived line after the headers: `lifecycle: <verb> by <ulid>` (a promoted decision adds ` to <doc>`, and an open-item whose close names a destination ` to <where>`), and for a close that gave a reason a second one, `reason: <text>`. An active event prints with no lifecycle line. The text form shows the main fields, not every stored one (`schema_version` and the addressee are left out); `director show --json` gives the complete record and carries the same vocabulary (`lifecycle`, plus `retired_by` for a retired event, and `reason` and `resolved_to` for a closed open-item), and `director render --json` lists the live records with their `lifecycle`. When several events retire the same target, the lowest ULID is the one named, so the answer is a function of the set. This retirement trail has no weight in the digest.

`director search` finds events by word or by filter over the whole log and labels each with the same vocabulary. It is a read model like the others: a full scan with no index, no clock and whole-number scores, so its answer is a function of the event set and the query (see the [log search design](../specs/2026-12-01-log-search-design.md)).

Each `director render` also writes `<hub>/health/render-manifest.<repo-key>.json`: event counts, the last event id, and two lists of handoff ids. Each covers one path only: `concluded_handoffs` holds the handoffs a note named, and `superseded_handoffs` holds the ones a handoff named. Together they are the whole of what left the resume stack for schema-2 handoffs. For schema-1 handoffs they are not: the legacy marks retired older positions that no event named, and those are in neither list. The manifest never feeds the digest. It does not list superseded decisions or closed open-items by id; for those, `director show` on the event gives the answer.

Sources: `01M38PEM40DGHTP5MR4XD71MST`
