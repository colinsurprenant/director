# Director documentation

Three kinds of documents live here, and the distinction is deliberate (it mirrors Director's own records-vs-living-docs model):

**Living documents**: kept current; when anything disagrees with these or the code, these win:

- [`why-director.md`](why-director.md), the positioning: what Director is, where it sits, what it refuses to be, honest comparisons.
- [`getting-started.md`](getting-started.md), task-oriented first run: install → adopt → first session → brief, plus troubleshooting.
- [`../README.md`](../README.md), the reference.
- [`architecture/`](architecture/README.md), how Director is built and why, in the arc42 structure (twelve sections, one file each).

**Decision records**: [`adr/`](adr/README.md), one file per architecture decision. An accepted record is never rewritten; a later record supersedes it.

**Frozen records**: dated artifacts kept for provenance as they were written, apart from status notes and marked amendments, superseded by later decisions in the Director LOG and the living docs. Read them for the design rationale and its adversarial review, not for current behavior:

- [`specs/2026-06-03-director-coordination-design.md`](specs/2026-06-03-director-coordination-design.md), the v1 design, including the corrections from adversarial review that shaped it.
- [`specs/2026-07-01-close-out-commands-design.md`](specs/2026-07-01-close-out-commands-design.md), the close-out commands design (`/director:complete`, `/director:handoff`, the `open-items` verb).
- [`specs/2026-07-03-informed-adoption-design.md`](specs/2026-07-03-informed-adoption-design.md), the informed-adoption design (`/director:adopt`: CHARTER proposal + triaged open-loop import; keyword-scan removal).
- [`specs/2026-07-03-branch-gone-targeting-design.md`](specs/2026-07-03-branch-gone-targeting-design.md), the branch-gone targeting design (closing out a dead sibling workstream from another session).
- [`specs/2026-07-03-codex-adapter-design.md`](specs/2026-07-03-codex-adapter-design.md), the Codex CLI adapter design (`director install --codex`).
- [`specs/2026-07-05-event-model-vision-design.md`](specs/2026-07-05-event-model-vision-design.md), the event-model vision (scale, distribution, single-human by design, and the read-model growth policy).
- [`specs/2026-07-06-promote-ceremony-design.md`](specs/2026-07-06-promote-ceremony-design.md), the promote ceremony design (`director promote`: folding aged decision rationale into slow-layer docs).
- [`specs/2026-08-17-copilot-adapter-design.md`](specs/2026-08-17-copilot-adapter-design.md), the Copilot CLI adapter design (`director install --copilot`).
- [`specs/2026-08-26-handoff-supersession-design.md`](specs/2026-08-26-handoff-supersession-design.md), the explicit handoff-supersession design (refs-scoped position retirement; parallel positions stack).
- [`specs/2026-09-09-triage-ceremony-design.md`](specs/2026-09-09-triage-ceremony-design.md), the triage ceremony design (`/director:triage`: the open-set outlet; DONE/MIGRATE/DROP/KEEP routed by kind of fact; unbuilt, review settled 2026-10-02).
- [`specs/2026-09-11-peer-chat-design.md`](specs/2026-09-11-peer-chat-design.md), the Parley design (peer chat: models collaborating over a chat stream one layer above the ledger; stream-with-cursor primitive, per-harness native delivery, the promotion protocol; sibling project `parley`, built through M7 and scored; Amendments section of 2026-09-23 indexes the Parley log).
- [`specs/2026-09-14-json-projection-design.md`](specs/2026-09-14-json-projection-design.md), the versioned machine-readable read contract (`render --json`, `show --json` and `search --json`; deterministic live projection, complete event records, folded lifecycle).
- [`specs/2026-11-13-workstream-identity-design.md`](specs/2026-11-13-workstream-identity-design.md), the workstream identity design (a handoff retires exactly what it names; `--workstream`; schema 2; section 0.1 says what v1.24.0 built and deferred).
- [`specs/2026-12-01-log-search-design.md`](specs/2026-12-01-log-search-design.md), the log search design (`director search`: words and filters over the whole log, folded lifecycle on every hit; `show` by ULID prefix).
- [`specs/2026-12-25-antigravity-adapter-design.md`](specs/2026-12-25-antigravity-adapter-design.md), the Antigravity CLI adapter design (`director install --antigravity`), agreed and not built yet.
- [`plans/2026-06-08-director-v1.md`](plans/2026-06-08-director-v1.md), the v1 build plan as executed.
- [`review-2026-06-08-director-v1.md`](review-2026-06-08-director-v1.md), the v1 pre-merge review, findings and resolutions.
- [`dogfood.md`](dogfood.md), the pre-code validation exercise (superseded before v1 shipped).
