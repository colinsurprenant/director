# 0006. A decision is superseded only through an explicit `--supersedes`

- **Status:** Accepted
- **Date:** 2026-12-23

## Context

A decision leaves the active set when another decision's `refs` name it. Until this record, `director emit --type decision --refs <ulid>` was the way to write that, so one flag carried two intents: replacing a decision, and linking to a related one. `emit` printed nothing about it, so a link retired its target without a word, and a retired decision disappears from the digest.

The maintainer's own logs, read on 2026-12-22, hold 257 ids named by decisions' `--refs`:

- None was unknown to its log, so a mistyped id, the failure first suspected, had not happened.
- 57 named an open-item, a note or a handoff, which are links and retire nothing.
- 200 named a decision. Of the 30 pairs a filter singled out, five were read in full, and in each the retired decision still held in whole or in part. Two of the five replacements say in their own text that the earlier decision stands.

The protocol skill encouraged part of this: it told authors to ref an earlier decision when theirs "amends" it, which retired the parts the amendment left alone.

## Decision

1. **Replacing is its own flag.** `director emit --type decision --supersedes <ulid[,...]>` names the decisions this one replaces whole, of any workstream. Each must be active. A live promote-marker counts, because superseding it is how a mispointed promotion is undone.
2. **A decision's `--refs` are links.** One that names a decision, active or not, is refused, and so is one that names an id the log does not hold, since a merged log could later deliver it as a decision. The message offers the link first (cite the ULID in the body) and the replacement second.
3. **`emit` says what it replaced**, one stderr line for each decision: `supersedes <ulid> [<area>] <headline>`.

This is a rule of the write site only (`vetDecisionRefs` in `cmd/director/emit.go`). The stored event is unchanged: its `refs` hold the `--refs` ids, then the `--supersedes` ids. The fold and the schema do not change, and logs already written read as before.

## Alternatives considered

- **Warn after the append, and keep one flag.** There is no undo, so the author would learn of the loss when the only remedy left is to emit the lost decision again.
- **Refuse only unknown or newer ids.** It guards against the mistyped id, which had not happened, and lets the real failure through.
- **A new `supersedes` field on the event.** It would make the stored intent explicit too, but it is a schema change with a second fold rule for old events, to express what the write site can already enforce.

## Consequences

- An author has to choose. A session still running on the older protocol text gets one refusal that names both remedies, and nothing is written.
- A partial amendment has no flag of its own. Either the new decision restates what still holds and supersedes the old one, or it cites the old one and both stay active.
- Decisions already retired by a link stay retired. Bringing one back means emitting it again.
- The flag mirrors `--conclude` on notes ([ADR 0001](0001-handoff-conclusion-is-explicit.md)): retiring something is explicit, and `--refs` that would do it by accident is refused. A handoff's `--refs` keep their replacing meaning ([ADR 0005](0005-workstream-identity-and-exact-retirement.md)), because continuing a position is the ordinary case there.

## Sources

- `01MAHZ9G2ZEVRN5HYSGPTQ43GR`: replacing a decision becomes explicit.
- `01MAGF05HR5MRASEKWKA8PMAFS` (note): the measurement and the five pairs.
