# 5. Building block view

The parts of the system and what each is responsible for.

Only the harness adapters are written so far.

## Harness adapters

Director runs under five harnesses: Claude Code, Codex, OpenCode, GitHub Copilot CLI and Google Antigravity CLI. They share one core, and each has a thin adapter.

- **The core** is the `director` binary: the commands, and the hook handlers behind `director _hook <event>` (`internal/hook`). A handler reads a JSON payload on stdin and writes its answer, if it has one, on stdout. The payload is in Claude Code's shape, except on Antigravity, whose own shape is mapped onto the same fields before any handler sees it (`antigravityInput`, `internal/hook/adapter.go`). The log, the event schema (`internal/event`) and the fold (`internal/render/fold.go`) contain nothing specific to a harness, so an adapter has no reason to touch them.
- **An adapter** gets one harness to call those handlers. It is install wiring (`internal/install`; [section 7](07-deployment-view.md) lists the files), plus a **flavor**: the name of the harness, which the hook resolves on each call and uses for the few things that differ.

| Harness | What calls the handler | How the hook knows the flavor |
|---|---|---|
| Claude Code | a bash shim per event | the default, when nothing below matches |
| Codex | the same shims | the payload's `transcript_path`: under a `.codex` directory, or a file name starting with `rollout-` |
| Copilot CLI | the same shims | `DIRECTOR_HOOK_AGENT=copilot`, which `director install` puts in front of each hook command |
| Antigravity CLI | the same shims, and one of its own for the event before a model call | `DIRECTOR_HOOK_AGENT=antigravity`, in front of each hook command |
| OpenCode | a JavaScript plugin that runs inside OpenCode, builds the payload itself and starts `director _hook` | the payload's `agent` field, which the plugin sets |

Copilot needs the prefix because its SessionStart payload names no transcript, so nothing in it tells a Copilot session from a Claude Code one. Antigravity needs it because the hook has to know which field names to expect before it reads the payload. OpenCode needs a plugin because its hooks are function calls inside its own process, not commands. The plugin also tracks what only OpenCode can tell it: which sessions are subagents, which belong to this project, and when a session needs its state again ([section 6](06-runtime-view.md)). `agentFlavor` (`internal/hook/sessionstart.go`) checks the `agent` field first, then the variable, then the transcript path.

What the flavor changes in the core:

- **Command names.** `/director:handoff` becomes `$director-handoff` on Codex and Copilot, where the boundary commands are agent skills, and `/director-handoff` on OpenCode, whose custom commands have no namespace (`commandNamesFor`). Antigravity keeps Claude Code's names, because the commands are skills inside a plugin called `director`. Only text that Director writes itself is renamed: the protocol block and the handoff nudge. The digest is passed through without renaming, so a command name inside a recorded event stays as it was written. That is why the renaming is in the core and not in the OpenCode plugin, which receives one finished text and cannot tell the two apart.
- **The shape of the answer.** Copilot reads injected text from a top-level `additionalContext` field, and Antigravity from an `injectSteps` list, where one unknown key makes it discard the whole answer. The others read it from Claude Code's `hookSpecificOutput` wrapper, which both of these ignore.
- **Which event delivers the ground truth.** `SessionStart` everywhere but on Antigravity, where it fires once per conversation and never after a compaction. There `PreInvocation`, which runs before every model call, delivers when the block is missing or stale ([section 6](06-runtime-view.md)). The block then opens with a marker line, which is how a later call finds it in the transcript (`internal/hook/preinvocation.go`).
- **One extra protocol line on Codex**, naming the project's log directory to grant with `--add-dir` (`protocolFor`).
- **The two checks that read Claude Code's transcript.** The emit-guard at turn end and the context-fill handoff nudge understand Claude Code's transcript format only. On Copilot and Antigravity the handlers skip both, and on Antigravity the flush nudge too, because its hooks cannot add text after a tool call. On Codex and OpenCode they run, find nothing they can read, and stay silent. On Claude Code the guard judges the turn's last message from the Stop payload (`last_assistant_message`) when the payload has one, because the transcript lags. Codex sends that field too, and the guard does not use it there.
- **Who is muted.** The print-mode mute applies to Claude Code only, and a subagent's tool call refreshes its parent's liveness row on Claude Code, Codex and Antigravity only (`muteReason` and `subagentRefreshesRow`, `internal/hook/adapter.go`).

The design records of three adapters are the [Codex spec](../specs/2026-07-03-codex-adapter-design.md), the [Copilot CLI spec](../specs/2026-08-17-copilot-adapter-design.md) and the [Antigravity CLI spec](../specs/2026-12-25-antigravity-adapter-design.md). OpenCode has no spec of its own: its design is in sections 5 to 7 and in the header of `internal/install/opencode/director.js`.

Sources: `01KXRDY28EM93F36Z9TT51A8QS`
