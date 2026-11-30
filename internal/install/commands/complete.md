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
