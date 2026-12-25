# 6. Runtime view

How the important flows work, step by step.

Only the path from a harness event to a Director hook is written so far.

## From a harness event to a Director hook

Director acts at four moments of a session, and again after a compaction. Each harness has its own events for them, and the adapter maps those to Director's four handlers ([section 5](05-building-block-view.md#harness-adapters)).

| Moment | What Director does | Claude Code | Codex | Copilot CLI | OpenCode 1 | OpenCode 2 |
|---|---|---|---|---|---|---|
| Start | registers the session's liveness row and injects the ground truth | `SessionStart` | `SessionStart` | `SessionStart` | `chat.message`, on the first user message | `session.hook("context")`, on the first model request |
| Tool call done | refreshes the row; may add a nudge | `PostToolUse` | `PostToolUse` | `PostToolUse` | `tool.execute.after` | `tool.hook("execute.after")` |
| Turn end | archives the row; on Claude Code the emit-guard can block | `Stop` | `Stop` | `Stop` | `session.idle` | `session.execution.succeeded` and `.failed` |
| After a compaction | injects again; a block still over budget opens with the steps to take before other work | `SessionStart`, source `compact` | `SessionStart`, source `compact` | not verified | the system prompt, then the next user message | the next model request |
| Session exit | archives a row that is still live | `SessionEnd` | not registered | `SessionEnd` | no such event | no such event |

**Fail open.** A hook that cannot do its work leaves the session alone. A missing binary, an unreadable payload, a handler error or a timeout costs the injection or the bookkeeping, not the turn. The one answer meant to hold a session back is the emit-guard's block at turn end. One gap is known: when the OpenCode 1 half of the plugin meets a session it has not seen, it asks OpenCode about it without a time limit, so a lookup that never returned would hold the turn. The OpenCode 2 half has a deadline for the whole hook.

**Injection on OpenCode.** OpenCode has no session-start hook, so the plugin injects at the first moment it can.

- On OpenCode 1 the ground truth is a text part put in front of the first user message, so it stays in the conversation. After a compaction, OpenCode continues with a message that does not pass through `chat.message`. The plugin then adds the ground truth to the system prompt of the requests that follow, until the next user message carries it as a text part again. The first of those requests can miss it: OpenCode does not wait for the plugin to handle the compaction event.
- On OpenCode 2 whatever a context hook adds lasts for one request. The plugin fetches the ground truth on a session's first request, keeps it, and adds it to the system prompt of every request. When `session.compaction.ended` arrives, the next request fetches it again.

**Turn end on OpenCode.** The plugin runs the `Stop` handler for its bookkeeping and ignores the answer, because OpenCode has no way to block a turn from ending.

**Subagents.** A subagent gets no injection, guard or nudge on any harness. For Claude Code, Codex and Copilot the hook recognizes one by the `agent_id` in its payload (`muteReason`, `internal/hook/adapter.go`). For OpenCode the plugin skips a session that has a parent, and it also skips a call for a session it cannot classify, because a wrong guess would inject into a subagent or create a row for one. On OpenCode 2 the event stream is shared by every project the server has open, so each plugin instance also skips the sessions of other locations.

**Codex and session exit.** Codex has had a `SessionEnd` event since 0.145.0 (openai/codex#33895), and Director does not register it. On Codex 0.161.0 it fired for a `codex exec` run and not at the exit of an interactive session. Registering it would change the merge into the user's `hooks.json` and make every Codex user answer the trust prompt again, so it is [left for later](../specs/2026-11-13-workstream-identity-design.md#11-appendices). Until then only a turn end archives a Codex row.

## How liveness differs between harnesses

The liveness row tells a starting session that another one is at work in the same checkout. The table above gives the rule. The harnesses differ in these details:

- **Session exit** archives a live row on Claude Code and Copilot CLI only. On Codex and OpenCode, and for a session that is killed on any harness, a row that is still live stops counting 4 hours after its last heartbeat (`render.IdleAfter`).
- **An interrupted turn** does not archive the row on Claude Code, whose `Stop` does not fire then, or on OpenCode 2, where the plugin ignores the event. The OpenCode 1 plugin archives it on every `session.idle`, whatever ended the turn. Codex and Copilot CLI have not been checked.
- **A subagent's tool call** refreshes a row under its parent's session id on Claude Code and Codex, in the checkout the subagent works in. When that is not the parent's checkout, the parent's turn end does not archive the row, and it stops counting after the same 4 hours. On Copilot CLI and OpenCode a subagent's call refreshes nothing (`subagentRefreshesRow`, `internal/hook/adapter.go`; the OpenCode plugin does not forward it).
- **A headless run** keeps no row on Claude Code (`claude -p`). On the other harnesses it is treated like any session unless `DIRECTOR_DISABLE` is set in the environment its hooks run in. A launcher can set it for its own run, but not for a run served by a shared OpenCode 2 or Codex service: those hooks see the environment the service was started with, and a run that starts the service passes the setting on to every session it serves ([sessions Director stays out of](../../README.md#sessions-director-stays-out-of)).

Sources: `01KXRDKM2NMR75BYDA9BC3CSCY`, `01M5FBMV0G9T3GTRWJG1NGMSF2`
