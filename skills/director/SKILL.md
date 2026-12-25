---
name: director
description: >-
  Coordination protocol for working alongside other concurrent Claude Code sessions through
  the shared Director log. Use whenever you make a decision, defer a follow-up, hit a blocker,
  reach a handoff boundary, or need to leave context for a parallel/future session — anything
  that another session "should know." Covers how and when to run `director emit` and
  `director resolve`, and how to treat the CHARTER + digest injected at session start.
---

# Director coordination protocol

You are one of many concurrent Claude Code sessions a single human runs across many repos. You
coordinate with the others through a shared, durable, append-only **LOG** — not by relaying
messages through the human. The `director` CLI is the **only** sanctioned writer of that log:
**never** use Edit/Write to record coordination state, and never hand-edit the log file.

Your transient working state (what you decided, what you deferred, where you are) survives a
compaction or a fresh start **only if you wrote it to the LOG during a turn.** No hook can flush
it for you. The habit below is the real guarantee against lost context — treat it as load-bearing.

## 1. Continuous boundary-flush (the load-bearing habit)

Emit durable state to the LOG **as you work** — do not batch it for the end of the session — and
treat an emit as a tool call, not a turn.

- Emit a decision or a deferred follow-up **in the turn it arises**. An item written that turn
  survives an unexpected compaction; an item you were "going to log at the end" is exactly what
  gets lost.
- **Ride along, never stand alone.** Put the `director emit` in the same message as your next
  tool call, or as the last tool call of the turn when nothing else is left (an extra message
  beats a fact lost to compaction); several events go out as parallel calls in one message.
  Ride along with independent calls only: never in parallel with a call that removes the
  checkout or ends the session, since the emit may not have landed when that call runs.
  Every extra message re-reads the whole context, and that re-read, not the body, is what an
  emit costs (measured 2026-09: every emit took its own message plus a scratch-file Write for
  the body, roughly doubling the turns spent on the ledger).
- **Terse body, on stdin.** A headline plus a pointer (ULID, path, PR) for a decision,
  open-item, or note; a handoff's four parts joined with ` · `. Terse is not a word cap: if a
  body wants a file, the rationale belongs in a doc the body points at (routing rule below).
  Never draft the body in a scratch file first. Pass it on stdin as a quoted heredoc:

  ```bash
  director emit --type decision --area store - <<'DIRECTOR_EOF'
  Keep NDJSON append-only; the fold is the merge (see docs/specs/... §4). Rejected: SQLite.
  DIRECTOR_EOF
  ```

  Inside a quoted heredoc nothing expands, so apostrophes, quotes, `$` and backticks are safe.
  The delimiter is `DIRECTOR_EOF` rather than `EOF` because a body line that matches the
  delimiter ends the heredoc early and hands the rest of the body to the shell as commands;
  no body line reads `DIRECTOR_EOF`. Never wrap the call in `$( )` to capture the ULID: read
  it from the command's output instead. Bash 3.2 (macOS `/bin/bash`, which the Claude Code
  harness uses) scans the text inside `$( )` for quotes even within a quoted heredoc, so a
  body with an odd number of apostrophes breaks the whole call. A double-quoted argument is
  not safe either: the shell expands `$VAR`, backticks and `$( )` before
  `director` sees the body, and an embedded quote ends it early.
- At each **natural boundary of work that will resume** (finishing a sub-task, switching focus,
  pausing, wrapping up mid-workstream), emit a `handoff`: **current task · next action ·
  hypotheses · dead ends**. This is the positional snapshot a fresh session (you, after
  compaction, or a peer) reads to pick up where you left off.
  Dead ends go in the body ("tried X, failed because Y") — negative results are what stop the next
  session from re-walking a path this one already burned.
  `/director:handoff` is the command a person runs at a boundary of work that will resume; `/director:complete <workstream>` closes out a finished one.
- A deferred loop is its **own `open-item` event** — do **not** pack it into the handoff body.
  The handoff carries *position*; open-items carry *carried-forward loops*. `brief`/`render`
  join the two. Packing them together duplicates state, and duplication goes stale.
- A finished **self-contained task** (a PR review, a one-shot investigation) records its **outcome as a `note`** — a handoff is only for work that *resumes*, and starting a task needs no event at all.

Prefer **flush-often, then start fresh at a boundary** over riding a session up into the
degradation zone (a reliable degradation signal: the human giving you the same correction twice). Because you flush continuously, a fresh start is already covered — there is no
need to hand-compose a big handoff at the last second.

## 2. The four event kinds — when to use each

There are exactly four model-emitted kinds. Pick by what the fact *is*:

The `-` in each example reads the body from stdin (a quoted heredoc, §1); the second span is
the body.

| Kind | Use it for | Example |
|---|---|---|
| `decision` | a choice + what it affects (carries `--risk low\|escalate`) | `director emit --type decision --area auth --risk low -` + `Use ULID not UUID for event ids — sortable, matches log fold` |
| `open-item` | an open loop / follow-up / deferred item — the canonical home for "documented, not dropped" | `director emit --type open-item --area render -` + `Resolve cross-machine ULID tie-break before multi-machine sync` |
| `handoff` | current task · next action · hypotheses · dead ends (positional snapshot at a boundary) | `director emit --type handoff --area store --refs <the position(s) this replaces> -` + `Done: NDJSON append. Next: wire emit dispatch. Hypothesis: O_APPEND is line-atomic on POSIX. Dead end: fsync-per-line, 30x too slow` |
| `note` | context to be read on demand: a finished task's outcome (a review verdict, an investigation result), evidence behind a decision. No digest shows it, so it is not a message (see below) | `director emit --type note --area hooks -` + `Reviewed PR #41: no blocking findings, verdict on the PR` |

Three reserved meanings, all load-bearing:

- A `handoff` whose `--refs` names handoff(s) REPLACES exactly those positions and nothing else; all named positions must belong to one workstream, and when that is not this checkout's default the handoff states it with `--workstream <name>` (`emit` refuses otherwise, writing nothing). Name the position(s) you continued plus any handoff you emitted earlier this session on the same line; read each in full first. A position you only started from is cited in the body. Only the first handoff of new work omits `--refs`: a root retires nothing, so other sessions' positions always stay live.
- `director emit --type note --conclude <handoff-ulid,...>` CONCLUDES exactly those live positions (they leave the digest, staying in the log): `/director:complete`, or a deliberate move of a position you wrote; ask the human before concluding one another session wrote. A note's `--refs` may not name a handoff, or an id the log does not hold: `emit` refuses it and writes nothing, so cite the ULID in the body. Put every flag before the body (or the stdin `-`) and give `--refs`, `--supersedes`, `--conclude` and `--workstream` once each.
- A `decision` emitted with `--supersedes <decision-ulid,...>` REPLACES exactly those active
  decisions, any workstream's: they leave the digest, staying in the log, and `emit` prints each one
  so you can check it. Use it only when yours replaces or withdraws the whole decision: read that one in
  full first (`director show <ulid>`), and restate anything in it that still holds. Its `--refs` are links and may not name a decision, or an id
  the log does not hold: when yours only amends or relates to one, cite that ULID in the body and
  both stay active.

Refs you pass to `emit` never retire an open-item; only `resolve` does, by writing a closed
open-item marker whose refs name its targets. A `note`'s or an `open-item`'s refs to a decision
do not supersede it. When your injected state shows several positions under one workstream, they are parallel sessions' positions, or an older one a later handoff left unnamed: replace only the one(s) you continued; if one looks covered by a later one, tell the human.

### Workstreams
A workstream is the name a line of work carries. By default it is this checkout's. When several long-running lines of work share a project, each chooses its own name before its first event (`--workstream <short name for what it does>`) and passes it on every emit, items and decisions included. At session start, Director lists the live positions under `## handoffs` and a `## Resume choice` block: continue the workstream your request belongs to by naming its position in `--refs`; ask the human if it is unclear. Several positions under one name are parallel sessions, or an older one a later handoff left unnamed: replace only what you continued; if one looks covered by a later one, tell the human.

Routing rule: an **open loop you carry forward** → an `open-item` event (its one home).
**Durable structured knowledge** (intent, architecture, a decision's full rationale) → the living
docs (CHARTER, README, ADRs), with the `decision`/`open-item` body holding a short pointer, not
the full content.

### A message for another session is an open-item

The digest a session starts from shows no `note` at all, and only the first 500 characters of a handoff.
So when something must reach someone, write an `open-item`:

- **For another session**: an open-item in that session's project. An emit lands in the log of the repo
  it is run from, so for another project run it from a checkout of that repo, without your own line's
  `--workstream`, and check the project in the routing line it prints.
- **For the human**: an open-item with `--risk escalate` (next section). A question or an approval left
  only in a handoff body or a note does not reach them.

Say who it is for and what you need first: the digest cuts an open-item at 300 characters or fewer. The
item stays in every digest of that project until someone resolves it. That is the cost, so keep `note` for
what can wait until someone goes looking for it.

A session gets the digest when it starts and after a compaction: one that is already running does not see
the item before that, so do not wait for a reply, and take what is urgent to the human. Resolving the item
with a reason is the answer back. A resolved item leaves the digest, so if you need the answer, keep the
item's ULID and project in your handoff and read it with `director show <ulid>`, or from another repo
`director show --project <repo-key> <ulid>`.

### "Stuck, needs a human" — there is no `blocker` kind

When you are blocked and need the human, emit an **`open-item` with `--risk escalate`**:

```bash
director emit --type open-item --area deploy --risk escalate - <<'DIRECTOR_EOF'
Need prod DB creds to finish migration — cannot proceed
DIRECTOR_EOF
```

The escalate-flagged open-set is exactly what is marked `[risk:escalate]` in the digest and counted as need-you in the session banner. Use
`--risk escalate` only for genuine needs-a-human items; a routine follow-up is plain `open-item`.

There is no `done` kind. "What's done" belongs in the `handoff` body when the work resumes, or in the task-outcome `note` when it doesn't.

### emit returns the new event's ULID

`director emit` prints the new event's **ULID to stdout**. Note it — that is the id others (and
you) later pass, whole, to `resolve`, `--supersedes`, `--conclude` or a handoff's `--refs`, or cite in a body. It also echoes to **stderr**: a routing line,
`→ <repo-key> · <workstream>`, naming the project and workstream it wrote to (it ends with
` (checkout default: <name>)` when the event landed off this checkout's default), and for a
handoff a second line, `handoff <ULID>: replaces …`, `handoff <ULID>: replaces nothing live …` or
`handoff <ULID>: root …` (a concluding note prints `concludes …`). `replaces` names only the
positions that were live when the handoff was written; `replaces nothing live` means the
positions it named were already replaced or concluded, so it retired nothing. If the project is
not the one you expect, your cwd drifted and the event landed in the wrong log.

## 3. Closing open-items — resolve discipline

When an open-item has ended, close it and say how it ended:

```
director resolve <ulid> - <<'DIRECTOR_EOF'
done: PR #41, merged 2026-07-02
DIRECTOR_EOF
```

This appends a close-marker (an `open-item`-typed marker with `status: closed`) that carries the
reason. Critical:

- **Account for every point.** An item often holds several, and the digest shows only its headline:
  a close ends all of them, and there is no reopen. Read it in full (`director show <ulid>`), then emit
  each unfinished point as its own open-item, with the item's own area, risk and `--workstream`:
  otherwise it lands on your checkout's workstream and an escalate one stops waiting on the human.
  Close only once every one of those emits has printed its ULID. `resolve` prints the whole item back:
  if you see a point you missed, emit it right away.
- **The reason is what a later session has to go on**: done and where (a PR, a commit), or no longer
  wanted and who decided. Without one `resolve` refuses, writes nothing and prints the item.
- **`--to <where>`** (before the `-`) when the work moved, was replaced or was dropped: the ULID of
  the decision or of the open-item that carries it now, a URL, or a repo path. "Superseded" without
  the id of what superseded it is not a reason: name the item, and check that it holds every point.
- The `<ulid>` **must** be one the CLI surfaced to you — `emit` printed it when the item was
  created; `render` and `open-items --all` list open-items with their ids. **Copy it.**
- **Never invent, guess, or reconstruct a ULID.** `resolve` validates the target and rejects
  anything that isn't a real, currently-open `open-item` (invented ids, non-open-items, and
  already-closed items are refused). If you don't have the exact id in front of you, run
  `director open-items --all` (or `render`) to surface it, then copy it.

### Promoting decisions — human-directed only

`director promote <ulid>... --to <doc>` folds aged-but-durable decision rationale into a
slow-layer doc: the promoted decisions leave the digest and a one-line doc pointer stays.
Promotion is a curation act; **the human decides what graduates** to the slow layer. Run it only
at the human's direction, after the rationale has actually been written into the target doc,
never on your own initiative. The same ULID discipline applies: copy CLI-surfaced ids —
`promote` rejects invented, non-decision, already-promoted, and superseded targets.

## 4. Treat injected state as authoritative (Ground Truth)

At session start (including after an autocompaction) Director injects the project **CHARTER** plus
a bounded **digest** of current state. That block is your **authoritative current picture.**

- **Build on it. Do not rebuild it.** Do not re-read the log, re-scan the repo, or re-derive
  project state to "reconfirm" what you were just handed.
- Re-deriving burns the exact context budget the digest was sized to save — and accelerates the
  next compaction. Perfect context that you ignore and rediscover is no better than no context.
- The digest is an **INDEX**: every line is a capped headline, not the full text. The sanctioned
  deeper read is `director show <ulid>` — one event in full, one deterministic hop from any
  headline (a unique ULID prefix of 6 or more characters works). Before touching an area, pull the full bodies
  of its decisions rather than guessing past a headline.
- What the digest does not show, find with `director search <words>`: it covers the whole log,
  notes and closed or superseded entries included, and labels each with its current status.
  Without words, filters list newest first: `director search --area <area> --kind decision`.
  `--area` matches the whole tag; a plain word also finds it inside a longer one.
  Search before you decide, and before you conclude that nothing is recorded. Do not grep the
  log file: a raw line does not say whether it was later closed or superseded.
- **After a compaction**, a block over Director's injection budget opens with an
  `## After a compaction` list, whether the harness delivered it whole or as a preview. Do what it
  says: reading the block, and the handoff your summary names, is receiving state, not re-deriving
  it. Your summary is not a substitute for either.
- Reach past the digest, into the log (with `show` and `search`) or the docs, only to go **deeper** than the digest on a specific question,
  or when escalation requires a fresh authoritative read (a render can be stale — but that is a
  targeted `show`/scan, not a wholesale re-derivation of what you already hold).

Take the injected CHARTER + digest as true, start from there, and add to the LOG as you go.
