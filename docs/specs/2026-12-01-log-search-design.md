# Log search design

**Date:** 2026-12-01

**Status:** implemented.

The numbers below come from a private measurement over local session transcripts and
logs. Those hold private project content, so neither they nor the scripts are in this
repo.

## Problem

Sessions already search the log, by hand. Over 75 substantive Claude Code sessions
(2026-10-21 to 2026-12-01), 88% keyword-searched: 42 grepped the `render` output and 41
read `log.ndjson` directly with grep or jq. 43 `director show` calls failed because the
session passed a short ULID prefix, the form our own entries cite.

The hand-rolled path has three defects:

- **No lifecycle.** A raw grep shows a closed open-item or a superseded decision as if
  it were live. In the largest log measured, 610 of 840 open-items are closed.
- **Notes are unreachable any other way.** Notes are the most-written kind (1,461 emits
  against 411 decisions in the window) and `render` has no notes section.
- **The digest promised a pull it could not serve.** The injected protocol said "Pull an
  area's decisions before touching it", but `render` takes only `-json`, `-project` and
  `-verify`, and no command filtered by area or text.

This is also the precondition for shrinking the digest: pushing fewer headlines is only
safe once pulling is easy.

What this does not try to fix: the rare cases where a session proceeds without looking
(9 in six weeks). Those were never a search-quality failure, and a search on the task's
own words would have found the entry in the top 10 in 1 case of 7.

## Decision

Add one read-only command, and relax one input rule:

- `director search` finds events by text and by filter across a project's whole log, and
  labels every hit with its folded lifecycle.
- `director show` accepts a unique ULID prefix.

Neither changes the event schema, the log, the fold, or the four event kinds. Search is a
filter over the existing log, which is the growth the scope policy allows ("views,
digests, filters and ceremonies", [constraints](../architecture/02-constraints.md)).

## `director search`

```
director search [--project <repo-key>] [--kind <kind>[,<kind>]] [--area <area>]
                [--workstream <name>] [--live] [--limit <n>] [--json] [<word>...]
```

It follows the pattern of `show` (`cmd/director/show.go`): a stdlib flag set,
`flagAsValue`, `validProjectKey` and `projectTarget`, then `Store.ReadAll` and
`render.Fold`. The default scope is the whole project, every workstream.

Flags count wherever they stand. The flag package stops at the first word, so
`search merge --area ci` would otherwise look for the word `--area` and answer with
confidence. A bare `--` ends the flags, for a word that starts with a dash.

### Matching

- A term is a case-insensitive substring. No stemming, no fuzzy matching, no regex.
  Substring matching is what sessions do with grep today, and it makes a PR number, a
  path or a word stem (`merg`) work as a term with no special case.
- Arguments are split on whitespace, so `"merge adapter"` is two terms. Taken as one
  phrase it would answer zero hits on a log full of both words, and a session takes zero
  hits for "nothing is recorded".
- The searched text of an event is its body, area, workstream, `promoted_to` and
  `addressed_to`.
- Its id and refs are matched too, but only by a term that can be the beginning of a ULID:
  a prefix `director show` would accept, or a whole one. Searching an id therefore also
  returns every event that refers to it. Ids are random letters, so as plain text they
  matched short words by chance: in one log "qa" hit 45 events, one of which used the
  word. An id quoted inside a body is still body text.
- All four kinds are searched, and the promote-marker (a `decision`) with them. A
  close-marker without a body, which is every one `director resolve` writes, is left
  out: the item it closed already reads `closed by <ulid>`, and being almost empty it
  would outrank every real match on a workstream or area name. (Amended 2026-12-25: a
  close now says why the item ended, [ADR 0007](../adr/0007-a-close-says-how-the-item-ended.md).
  The marker is still never a hit. What it says is searched as part of the item it
  closed, and printed under it, which makes that hit three lines. A record in the JSON
  also carries `reason` and `resolved_to`. The marker's id, and a destination that is
  a ULID, are matched by their beginning, like the ids above.)
- An event is a hit when it passes the filters and matches at least one term.
- With no terms, at least one of `--kind`, `--area`, `--workstream` or `--live` is
  required, and the result is every event passing the filters, newest first. This is the
  by-area pull (`director search --area hooks --kind decision`), and the only way to find
  something known just as "recorded a moment ago".

### Filters

- `--kind`: any of `decision`, `open-item`, `handoff`, `note`. Repeating it adds kinds.
- `--area`, `--workstream`: the whole name, ignoring case and surrounding spaces (`emit`
  stores an area as given).
- `--live`: keep only events whose lifecycle is `active`, `open`, `resumable` or
  `recorded`.
- `--limit`: hits shown, default 10.

An empty `--area`, `--workstream` or `--project` is a usage error, not a dropped flag: it
is what an unset shell variable produces, and the answer would be about something else.

No date flag: the one date-filtered scan in the measured cases missed an entry two days
outside its window.

### Order

Integer arithmetic only (128 bits for the one large product), so the order is identical on
every machine:

1. Score, highest first. Each matching term adds
   `1000 · w · c / (c + 0.3 + 0.9 · length / average)`, rounded down, where
   - `w` is `1 + floor(log2(N / n))`, with `N` the number of searched events in the log and
     `n` the number containing the term, so a rare term outweighs a common one;
   - `c` is how often the term occurs in the event, so a repeat counts a little more, and
     never for more than `1000 · w` in all;
   - `length` is the size of the event's searched text in bytes and `average` the mean
     over the log, so a match counts for less in a long event.
2. On equal score, live events before retired ones.
3. Then newest first, by ULID.

`N`, `n` and `average` describe the whole log, before any filter.

The first draft summed `w` alone, on the claim that event bodies are similar in length.
They are not: a handoff's median length is two to three times that of the other kinds, and
the longest measured is 15,925 characters. A long handoff touches on everything, so it
collected points by accident. In one measured case it filled 22 of the first 26 places,
and the first of them did not contain the word that mattered.

The length and repeat terms are BM25's, at its usual constants (`k1` 1.2, `b` 0.75). Full
BM25 also weighs rarity on a continuous scale. The draft had rejected it because Go may
fuse floating-point operations differently per architecture, so that two machines could
order near-ties differently. That reason does not hold either (it can be computed in
integers), but in the replay it did no better than the coarse `w`, which is simpler.

The replay: 6 cases in which a person had to point a session at an existing entry, with
the rank of that entry for the person's own words (filler words removed) and for a
hand-picked query of two or three words.

| Order | Own words, top 5 | top 10 | Short query, top 5 | top 10 |
|---|---|---|---|---|
| `w` alone (first draft) | 1 | 2 | 2 | 2 |
| As implemented | 4 | 4 | 2 | 3 |
| BM25, in integers | 4 | 4 | 2 | 3 |

Six cases give a direction, not a proof. Nothing is stored, so the order can change
freely.

### Text output

```
terms: merge 212 · adapter 31 · ci 87
260 hits, showing 2 (--limit <n> for more)

01M0Z7AYVGVDRN6SYTT30M29X0 decision active (2026-09-14) [release] acme-api-main
  …merge the two adapter PRs once CI is green on both…
01M0Z68KEV9HAXFXQBNGK9F4GN open-item closed by 01M0Z7B0JD3QWQ3K4M2Y9N8H5T (2026-09-13) [ci] acme-api-main
  …

`director show <ulid>` prints one in full.
```

- The `terms:` line gives the number of events in the log containing each term, before any
  filter, so a session can see which word is rare or absent and reword.
- Each hit is two lines. The first: full ULID, kind, lifecycle (with `by <ulid>` when
  retired, and `to <doc>` when promoted), date, area, workstream. The second, unless the
  body is empty: up to 200 runes of it around the first occurrence of the rarest matched
  term it holds, or its start when the match is elsewhere. Control characters are
  stripped with `render.NoControl`, as `show` does.
- Lifecycle is the only status printed. The as-recorded `status` field is left out: on a
  closed open-item it still reads `open`.
- Ten hits are about 3KB.

### JSON output

```json
{
  "schema_version": 1,
  "project": "acme-api",
  "terms": [{"term": "merge", "events": 212}, {"term": "adapter", "events": 31}],
  "total": 12,
  "hits": [
    {"score": 9140, "matched": ["merge", "adapter"],
     "record": {"lifecycle": "active", "event": {}}}
  ]
}
```

`record` is exactly the record of `show --json`:
`lifecycle`, `retired_by` and `promoted_to` when retired, and the complete event. No new
lifecycle value is added, so `schema_version` stays 1 under the existing rule
([JSON projection](2026-09-14-json-projection-design.md)). Both forms take the lifecycle
from `render.LifecycleOf`. On an event it cannot place (a kind this build does not know,
an id reused across kinds) the JSON form fails whole when it is among the hits shown, as
`show --json` does. The text form
prints that hit with the lifecycle `unknown`, so one odd line does not hide the rest.

### Exit status

| Cause | Code |
|---|---|
| Success, including zero hits | 0 |
| The log cannot be read or parsed, or the project cannot be resolved | 1 |
| No term and no filter, an unknown kind or flag, an empty filter value, a bad project key, a limit below 1 | 2 |

Zero hits is not an error: the answer "nothing recorded" is a result. When the log itself
holds no events (a wrong directory), stderr says so. A `--project` key that no project
has, a mistyped one for example, is refused instead: the project cannot be resolved.

### Determinism and cost

- The output is a function of the event set and the arguments. No clock, no index file,
  no cache. A log whose lines are reordered (a git merge of two machines' logs) gives
  byte-identical output. This holds for distinct ids, as it does for the fold: events that
  share one, which `Store.Append` refuses to write, keep their order in the log.
- Every query is a full scan. On the largest log measured (5.4MB) it takes a quarter of a
  second; on eleven copies of it (54,580 events), half a second to two seconds.
- Reading is as strict as `show` and `render`: an unparsable line fails the whole read.

## `director show <prefix>`

- An argument of 26 characters is handled as today.
- A shorter argument of at least 6 valid ULID characters is a prefix. One matching event:
  shown as today. None: the existing not-found error, exit 1. Several: exit 1, and stderr
  lists up to 10 candidates, newest first (full ULID, kind, date, 80 runes of body).
- Anything else stays a usage error, exit 2.
- With `--json`, any failure leaves stdout empty, as today.

The write commands keep requiring a full ULID: `resolve`, `--refs`, `--conclude` and
`promote`. A wrong prefix there would retire the wrong record. `show` used to share its
input contract with `resolve`; this change splits them on purpose.

## Protocol text

The injected protocol said:

> Entries below are capped headlines: `director show <ulid>` prints one in full. Pull an
> area's decisions before touching it.

It now says:

> Entries below are capped headlines: `director show <ulid>` prints one in full.
> `director search <words>` finds entries across the whole log, notes included, each with
> its current status: search before you decide or conclude nothing is recorded.

This adds 121 bytes to a digest that is already over the harness cap. It is the one
sentence that turns the command into behaviour. Prefixes are not mentioned: sessions
already type them, and now they work.

## Tests

- Golden text and JSON over one fixture log covering every kind and both markers, with
  matches on body, id, refs, area, workstream and `promoted_to`, the ordering rules, each
  filter, the limit, zero hits, and a snippet cut inside multi-byte text.
- The same fixture with its lines shuffled gives byte-identical output.
- Each JSON record equals the one `show --json` gives.
- `show`: unique, ambiguous, absent, too-short and lowercase prefixes; `resolve` still
  refuses one.

## Out of scope

- Embeddings, a vector index, a database, stemming, fuzzy matching. The searcher is an
  agent that rewords, logs are small, and Director is
  [a ledger, not a memory](../architecture/02-constraints.md#a-ledger-not-a-memory).
- Searching transcripts, files outside the log, or several projects at once.
- Any hook that searches automatically.
- The digest, beyond the one sentence above.
- The write side, and prefixes on write commands.

## After release

Measure again after about three weeks of use. The signals: sessions reading `log.ndjson`
directly (41 of 75 before) should fall, failed prefix shows (43) should go to about zero,
and `director search` should appear in most sessions that look anything up. A check, not a
gate.
