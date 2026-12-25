# 0007. A close says how the item ended

- **Status:** Accepted
- **Date:** 2026-12-25

## Context

`director resolve <ulid>` closed an open-item and recorded nothing else. The disposition policy of 2026-07-27 asked for more by convention: a dropped item needs a decision saying why, and a migrated one a note with the pointer. Nothing enforced it, and nothing on the closed item led to either.

The maintainer's own logs, read on 2026-12-24, hold 1,314 closes in 12 projects. None carries a reason. One project then read all 675 of its closed items again, because approved work had disappeared. Most closes were right. One serious loss and about ten small ones were not. Six of the lost items were traced:

- Each held several points, and was closed when its main point was settled. The points left over went with it.
- Three had a decision on record that named the item as answered. The close did not say so.
- One was closed as "superseded", by a session's own report in a private file. That was wrong, and nobody knew the file was there.

So a missing reason makes a wrong close hard to find, and a reason alone does not prevent one. What was missing at the moment of closing was a look at the whole item. The digest shows only its headline.

## Decision

1. **A close needs a reason.** `director resolve [--to <where>] <ulid> -` reads it on stdin, as `emit` reads a body (a plain argument works too). Without one, `resolve` refuses, writes nothing, and prints the item in full.
2. **A close prints the item it closed**, in full on stderr, and says that a point which is not finished has to be emitted as its own open-item now. There is no reopen. This is on every close, not only on the refusal: a session that always passes a reason would otherwise never see it.
3. **`--to` names where the work went**, when it moved, was replaced or was dropped: the ULID of a decision or of an open open-item in the same log, a URL, or a repo-relative path. A ULID is checked to exist. Anything else has to look like an address, with a `/`, a `:` or an extension and no space, because a list of ids, a mistyped id or a word would otherwise pass as a file name and lead nowhere. Beyond that a URL or a path is checked for shape only, as `promote --to` is.
4. **The closed item leads to both.** `show` prints the destination on its lifecycle line and the reason under it, `search` finds a closed item by the words of its reason and prints it, and the JSON records carry `reason` and `resolved_to`.

The reason is the close-marker's body, which the event schema has always allowed. With `--to`, the body starts with a line `resolved-to: <where>`. The event schema does not change, and neither does the fold: it still decides only that an item is closed and by which marker. What the marker says is looked up when the item is shown, so nothing in a reason can change what is open.

On read, the first line counts as a destination only when it has that prefix and the shape of an id or an address, and what `show` and `search` print about a closed item is stripped of line breaks and control characters. A body written by hand therefore cannot forge a header line there. It can still name an id the log does not hold: that is checked when `resolve` writes, not on read. `show` on the marker itself prints its body as recorded, as it does for every event.

## Alternatives considered

- **Keep the convention, and say it louder.** It has been the policy since July, and 1,314 closes went by without it.
- **A fixed set of outcomes** (done, moved, dropped). The wrong close in the evidence would have picked one and passed. A sentence costs as little, and a reader can check it.
- **Refuse to close an item of several points.** Nothing in an item says reliably how many loops it holds. About a quarter of the closed items number their points.
- **Print the item only when the reason is missing.** See decision 2.
- **Fields on the event for the reason and the destination.** A schema change, to store what the body already can.
- **Carry the words in the fold's own record of the retirement**, as it carries a promotion's document. It was built first, and the tests that hold the fold to a frozen copy of itself refused it. They were right: the words decide nothing.
- **Put the destination in the marker's `refs`.** The fold closes everything a close-marker's refs name.

## Consequences

- A session on the older protocol text gets one refusal, which shows the form to use. Nothing is lost, and nothing is written.
- Each close costs one more line to write, and about 170 tokens to read for an item of median length.
- An older `director` closes the item too. It shows no reason, and v1.25.0's `search` lists a close-marker that has a body as a hit of its own.
- A close written before this holds no reason unless something other than `resolve` gave its marker a body, and `show` says nothing about it.
- `--to` was designed for the triage ceremony and leaves that build ([its spec](../specs/2026-09-09-triage-ceremony-design.md), work item 6).
- Two sessions that close one item at the same moment can both succeed, as before. The lower marker stands, so the other one's reason is reachable only by its own id.

## Sources

- `01MAQ1HBN5FBVN3ADF2CWMQPX7`: resolve says how an item ended. It amends `01KYJAXYZXZF2TDFTY7E6H28EZ` (enforcement was convention only) and `01M42CA2SKDMV060P68WCX8N4P` (any body but `resolved-to:` was to be ignored on read).
- `01MANA45B3GDE9CW3TTDMA5QER`: the evidence, with a correction in `01MANA4W11Q14K9GK8YE4VQVSC`.
