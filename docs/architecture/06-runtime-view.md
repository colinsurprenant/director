# 6. Runtime view

How the important flows work, step by step.

Only the path from a harness event to a Director hook is written so far.

## From a harness event to a Director hook

Director acts at four moments of a session, and again after a compaction. Each harness has its own events for them, and the adapter maps those to Director's handlers ([section 5](05-building-block-view.md#harness-adapters)).

| Moment | What Director does | Claude Code | Codex | Copilot CLI | Antigravity CLI | OpenCode 1 | OpenCode 2 |
|---|---|---|---|---|---|---|---|
| Start | registers the session's liveness row and injects the ground truth | `SessionStart` | `SessionStart` | `SessionStart` | `PreInvocation`, on the first model call | `chat.message`, on the first user message | `session.hook("context")`, on the first model request |
| Tool call done | refreshes the row; may add a nudge | `PostToolUse` | `PostToolUse` | `PostToolUse` | `PostToolUse`; no nudge | `tool.execute.after` | `tool.hook("execute.after")` |
| Turn end | archives the row; on Claude Code the emit-guard can block | `Stop` | `Stop` | `Stop` | `Stop` | `session.idle` | `session.execution.succeeded` and `.failed` |
| After a compaction | injects again; a block still over budget opens with the steps to take before other work | `SessionStart`, source `compact` | `SessionStart`, source `compact` | not verified | `PreInvocation`, on the next model call it precedes: the first after `/compact`, the second after an automatic compaction | the system prompt, then the next user message | the next model request |
| Session exit | archives a row that is still live | `SessionEnd` | not registered | `SessionEnd` | no such event | no such event | no such event |

**Fail open.** A hook that cannot do its work leaves the session alone. A missing binary, an unreadable payload, a handler error or a timeout costs the injection or the bookkeeping, not the turn. The one answer meant to hold a session back is the emit-guard's block at turn end. One gap is known: when the OpenCode 1 half of the plugin meets a session it has not seen, it asks OpenCode about it without a time limit, so a lookup that never returned would hold the turn. The OpenCode 2 half has a deadline for the whole hook.

**Injection on OpenCode.** OpenCode has no session-start hook, so the plugin injects at the first moment it can.

- On OpenCode 1 the ground truth is a text part put in front of the first user message, so it stays in the conversation. After a compaction, OpenCode continues with a message that does not pass through `chat.message`. The plugin then adds the ground truth to the system prompt of the requests that follow, until the next user message carries it as a text part again. The first of those requests can miss it: OpenCode does not wait for the plugin to handle the compaction event.
- On OpenCode 2 whatever a context hook adds lasts for one request. The plugin fetches the ground truth on a session's first request, keeps it, and adds it to the system prompt of every request. When `session.compaction.ended` arrives, the next request fetches it again.

**Injection on Antigravity.** Antigravity has a session-start hook, but it fires once per conversation: not on a resume, and not after a compaction, which no hook is told about. So Director delivers from `PreInvocation`, which runs before every model call, and works out there whether a block is due (`internal/hook/preinvocation.go`).

- The conversation's transcript is the only memory. Antigravity records what a hook injected, so Director reads the transcript backwards to the newest record that is its own block or a compaction. A block is due when there is neither, when the compaction is the newer one, when the block was written for another checkout, or when more than 4 hours of silence follow it. Nothing about a delivery is stored, so one that was lost leaves no trace and is simply sent again. Records that a rewind undid stay in the file and are passed over: their step number is not below that of the records written since.
- A due block goes out on the first two model calls of a turn, the second being the retry of the first, and on the first two that a hook sees after a compaction inside the turn. That bound is what a change in the transcript format can cost at most, since the format is not documented ([section 11](11-risks-and-technical-debt.md#antigravitys-undocumented-transcript)).
- The first model call after a compaction can miss the block, because Antigravity compacts after the hook has run and before the call. The next call carries it.

**Turn end on OpenCode.** The plugin runs the `Stop` handler for its bookkeeping and ignores the answer, because OpenCode has no way to block a turn from ending.

**Subagents.** A subagent gets no injection, guard or nudge on any harness. For Claude Code, Codex and Copilot the hook recognizes one by the `agent_id` in its payload, and for Antigravity by a conversation id that differs from the root conversation's (`muteReason` and `antigravityInput`, `internal/hook/adapter.go`). For OpenCode the plugin skips a session that has a parent, and it also skips a call for a session it cannot classify, because a wrong guess would inject into a subagent or create a row for one. On OpenCode 2 the event stream is shared by every project the server has open, so each plugin instance also skips the sessions of other locations.

**Codex and session exit.** Codex has had a `SessionEnd` event since 0.145.0 (openai/codex#33895), and Director does not register it. On Codex 0.161.0 it fired for a `codex exec` run and not at the exit of an interactive session. Registering it would change the merge into the user's `hooks.json` and make every Codex user answer the trust prompt again, so it is [left for later](../specs/2026-11-13-workstream-identity-design.md#11-appendices). Until then only a turn end archives a Codex row.

## How liveness differs between harnesses

The liveness row tells a starting session that another one is at work in the same checkout. The table above gives the rule. The harnesses differ in these details:

- **Session exit** archives a live row on Claude Code and Copilot CLI only. On Codex, OpenCode and Antigravity CLI, and for a session that is killed on any harness, a row that is still live stops counting 4 hours after its last heartbeat (`render.IdleAfter`).
- **A resumed conversation** has a row from its first model call on Antigravity CLI, where that call registers the row on every turn because no event marks a resume. One conversation open in two windows shares one row there, so the first window to end a turn archives it for both until the other's next tool call or turn.
- **An interrupted turn** does not archive the row on Claude Code, whose `Stop` does not fire then, or on OpenCode 2, where the plugin ignores the event. The OpenCode 1 plugin archives it on every `session.idle`, whatever ended the turn. Codex, Copilot CLI and Antigravity CLI have not been checked.
- **A subagent's tool call** refreshes a row under its parent's session id on Claude Code, Codex and Antigravity CLI, in the checkout the subagent works in. When that is not the parent's checkout, the parent's turn end does not archive the row, and it stops counting after the same 4 hours. On Copilot CLI and OpenCode a subagent's call refreshes nothing (`subagentRefreshesRow`, `internal/hook/adapter.go`; the OpenCode plugin does not forward it).
- **A headless run** keeps no row on Claude Code (`claude -p`). On the other harnesses it is treated like any session unless `DIRECTOR_DISABLE` is set in the environment its hooks run in. A launcher can set it for its own run, but not for a run served by a shared OpenCode 2, Codex or Antigravity service: those hooks see the environment the service was started with, and a run that starts the service passes the setting on to every session it serves ([sessions Director stays out of](../../README.md#sessions-director-stays-out-of)).

Sources: `01KXRDKM2NMR75BYDA9BC3CSCY`, `01M5FBMV0G9T3GTRWJG1NGMSF2`
