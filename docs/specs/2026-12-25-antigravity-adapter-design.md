# Antigravity CLI adapter: Director's fifth delivery surface

**Date:** 2026-12-25

**Status:** built.

Like the [Copilot adapter](2026-08-17-copilot-adapter-design.md), this is a delivery
target and not a core change: the four event kinds, the fold and the projections stay as
they are. Two things are new. Antigravity speaks its own hook dialect, and it says nothing
to a hook when it compacts, so Director has to notice that by itself.

Scope: the Antigravity CLI (`agy`), 1.6.4 or newer, on macOS, Linux and WSL.

## What was verified, and how

Every row marked **live** was observed on `agy` 1.6.4 on macOS, with throwaway repos and
logging hooks. Linux and WSL were not run. **Doc** means the reference that ships inside
`agy` (its `agy-customizations` skill, `docs/hooks.md` and `docs/plugins.md`) or its
changelog, and not run.

| Fact | Evidence |
|---|---|
| `PreInvocation` runs before every model call, and what it injects reaches the model, in `agy -p` and in the interactive UI | live |
| The transcript the payload names exists at the first call, and the user's message is its last record by then | live |
| Every transcript record has a `type`, a `source`, a `created_at` (RFC 3339, whole seconds) and, when it has text, a `content` | live |
| Every record has a `step_index`, one above the record before it. `/rewind` removes nothing from the file: the records that follow number on from the step it went back to. A rewind to the first message, and `/fork`, start a new conversation instead, whose transcript does not hold the earlier records | live, 2026-12-26; 770 records in 61 transcripts |
| `agy` can attach to a shared server (`agy server`, off by default), and hooks then run in the server's environment, not the client's | live, 2026-12-26 |
| An injected text is recorded whole, in the `content` of a record of `type` `SYSTEM_MESSAGE` and `source` `SYSTEM_SDK`, after a sentence of `agy`'s own on the same line | live |
| A user message is a `USER_INPUT`. Each model call adds one `PLANNER_RESPONSE`, with or without tool calls | live |
| `invocationNum` is sent on every call, the 0 of a turn's first call included | live |
| That record is there by the next `PreInvocation` | live, in the two conversations where another call followed a delivery |
| A 16,000-character injection arrives whole | live, from `SessionStart` |
| A compaction drops injected text from what the model sees; what survives is what the summarizer chose to copy. The old record stays in the transcript | live, `/compact` and automatic |
| A compaction adds a record of type `CHECKPOINT` to the transcript | live, `/compact` and automatic |
| An automatic compaction runs after `PreInvocation` and before the model call it precedes; `/compact <message>` answers in the same way, with no hook in between | live |
| `SessionStart` fires once per conversation, and not on a resume or after a compaction | live |
| Claude Code's `hookSpecificOutput` shape injects nothing, with no error the session can see | live |
| A hook that prints nothing is harmless | live |
| A subagent runs the hooks too. Its `conversationId` differs from its `rootConversationId`; in a top-level session the two are equal | live |
| `Stop` fires at turn end and can keep the session going | live |
| In the `hooks.json` format used here, `PostToolUse` can replace a tool's result and cannot add context | doc |
| There is no session-end event and no compaction event | doc |
| A skill `handoff` in a plugin `director` is listed as `director:handoff` and runs as `/director:handoff` | live |
| `director emit -` with a quoted heredoc runs from `agy -p`, with and without an allow rule, and from an interactive session, where the default permissions ask first | live |
| A plugin folder in `~/.gemini/config/plugins/` is discovered and enabled, and its hooks fire, with no change to `config.json` | live, 2026-12-26, first check of the build |
| A folder built exactly as in section 1 passes `agy plugin validate`: three skills, one hook | live |

One row carries risk: the transcript format is not documented, so a release can change it.

## Design

### 1. `director install --antigravity`

An explicit flag, additive with the other four, and `--all` wires all five. It writes one
plugin folder that belongs to Director:

```
~/.gemini/config/plugins/director/
├── hooks.json
├── skills/{adopt,complete,handoff}/SKILL.md
└── plugin.json
```

The whole `plugin.json`. All three fields are ones `agy` accepts:

```json
{
  "name": "director",
  "description": "Managed by director install --antigravity, do not edit",
  "repository": "https://github.com/colinsurprenant/director"
}
```

The whole `hooks.json`. `PostToolUse` is grouped under a matcher and the other two events
are not, as `agy` requires:

```json
{
  "director": {
    "PreInvocation": [
      {"type": "command", "command": "DIRECTOR_HOOK_AGENT=antigravity '<hooks dir>/preinvocation.sh'", "timeout": 30}
    ],
    "PostToolUse": [
      {"matcher": "*", "hooks": [
        {"type": "command", "command": "DIRECTOR_HOOK_AGENT=antigravity '<hooks dir>/posttooluse.sh'", "timeout": 30}
      ]}
    ],
    "Stop": [
      {"type": "command", "command": "DIRECTOR_HOOK_AGENT=antigravity '<hooks dir>/stop.sh'", "timeout": 30}
    ]
  }
}
```

- **A plugin, not `~/.gemini/config/hooks.json`.** That file is the user's, and `agy`'s own
  `/hooks` command writes to it. A folder of our own needs no merge, so an install cannot
  damage anyone's hooks, and `agy plugin disable director` is an off switch for free.
- **Commands.** The three boundary commands ship inside the plugin, so they carry the names
  they have in Claude Code (`/director:handoff`), and the names inside them and in the
  protocol need no rewriting. A renderer beside the existing ones adds the `name:` field a
  skill must have (`withSkillName`, `internal/install/codex.go`). The skills Codex and
  Copilot share in `~/.agents/skills` cannot serve here: their text names the commands
  `$director-...` (`internal/install/render.go`). `agy` reads that folder too, so a
  machine that also has Codex or Copilot wired lists both sets (section 5).
- **Shims.** The shared ones, plus a new `preinvocation.sh`. The path is quoted with
  `shellquote.Single`, because `agy` runs the command through `sh -c`, in the folder that holds
  `hooks.json` and not in the session's. For the same reason a relative `DIRECTOR_HOOKS_DIR` is
  made absolute in the commands. That function moved
  from `internal/hook` to a leaf package: `internal/hook`'s tests import `internal/install`,
  so an import the other way would be a cycle.
- **Path override.** `DIRECTOR_ANTIGRAVITY_HOOKS_PATH` or `--settings` moves the `hooks.json`,
  and the other files are its siblings. As for the other harnesses, this is for tests: `agy`
  does not load a plugin from just any folder. A file name other than `hooks.json` is refused,
  because `agy` reads no other. For any path but the default, `install` says that `agy` may
  not load it, and so does doctor's row when the variable is set to one. Doctor never sees a
  path given with `--settings`, as for Copilot (`internal/install/copilot.go`).

**Ownership.** Two files can prove that the folder is ours:

- `hooks.json`, when it holds at least one Director command and nothing Director does not
  write. A command counts only whole: the prefix and one quoted path to one of our shims, or
  the bare path of a shim in the current hooks directory. With anything of the user's around
  it, such as `&& notify`, it is theirs, because both verbs would drop it. An empty `{}` proves
  nothing.
- `plugin.json`, when its three fields are exactly the ones above. The description is the
  marker, as `_managedBy` is in the OpenCode plugin (`internal/install/opencode.go`). A
  name and a repository address alone prove nothing: another plugin can carry both.

Each may also hold the user's switch, `true` or `false`: `"enabled"` in `hooks.json`, beside the
three events, and `"disabled"` in `plugin.json`. A reinstall keeps it.

The first row that fits decides, so one proof never outweighs a foreign file beside it:

| Found | Install | Uninstall |
|---|---|---|
| `hooks.json` or `plugin.json` is there and is not ours, or does not parse | refuses, says why | refuses, says why |
| at least one of the two is there, and ours | writes whatever is missing or old | removes our files |
| other files only | refuses, says why | refuses, says why |
| no folder, or an empty one | writes everything | nothing to do |

- **Inside a folder that is ours**, both verbs also refuse, before they change anything, when
  something other than a real directory stands where the skills go, or other than a regular
  file at a `SKILL.md`. Through a symlinked directory, install would overwrite and uninstall
  delete files outside the folder; a symlinked file would itself be taken. For that reason a
  symlinked `hooks.json` or `plugin.json` is refused like one that is not ours. The folder as a
  whole may be a symlink.
- **What a refusal tells the user to move.** The refused file, while the other proof is still
  there. When none would be left, the whole folder, and out of the plugins directory, since
  install would refuse what remains and `agy` loads a renamed folder too.
- **Install** writes the shims and the bin symlink first, so that a live plugin never points
  at a shim that is not there. In the folder it then writes `hooks.json`, the skills, and
  last `plugin.json`, which is what makes a new folder live.
- **Uninstall** removes `plugin.json`, the skills, then `hooks.json`, then the folder if it is
  empty. If the user has added files of their own, `plugin.json` stays, because without it
  `agy` would stop loading them; it also lets a later install take the folder up again. Last,
  uninstall looks at what other installs still need and reclaims the shared pieces.
- **An interrupted run** is finished by the next one, since one of the two proofs is there at
  every step but the first and the last. Before the first, the folder is empty. After the
  last, shared shims can be left behind; they do nothing on their own, and Copilot's uninstall
  can leave the same.
- **Leftovers.** Every write is atomic (`writeFileAtomic`, `internal/install/install.go`),
  so a killed one can leave a `.<name>.tmp-*`. The table ignores those that carry the names of
  our own files, and both verbs delete them, but only once the table has let the run go
  ahead: in somebody else's folder nothing is touched.
- **Reading.** A path that is not a regular file is refused before it is opened, as for the
  OpenCode plugin (`ReadOpenCodePlugin`, `internal/install/opencode.go`), so a pipe cannot
  hang an install. `config.json` is never written.

### 2. The dialect

The prefix tells the adapter which wire format to expect before it parses. The payload is
decoded into its own struct and mapped onto `Input` (`internal/hook/adapter.go`), so no
handler learns a second set of names:

| `Input` | Antigravity payload |
|---|---|
| `SessionID` | `rootConversationId`, or `conversationId` when the root is missing |
| `AgentID` | `conversationId`, only when a root is present and differs |
| `TranscriptPath`, `CWD`, `HookEventName` | `transcriptPath`, `cwd`, `hookEventName` |
| `StopHookActive` | `continuationActive` |
| `ToolName` | `toolCall.name` |
| new: `Invocation`, optional | `invocationNum`: which model call of the turn this is, from 0. Only `PreInvocation` has it; section 3 says what a missing one means |
| `Source` | not sent; Director sets it (section 3) |

`lastUserInput` holds what the user typed. Director does not decode it, log it or store it.

With this mapping `muteReason` (`adapter.go`) keeps a subagent out unchanged. Because
`SessionID` is the root's, `antigravity` can join `claude` and `codex` in
`subagentRefreshesRow` (`adapter.go`): a subagent at work keeps its parent's liveness row
fresh, which Copilot cannot do. The exception is the one Codex has: under a `claude -p` that
launched it, a subagent refreshes nothing.

The answer to `PreInvocation` is this shape and nothing else, because `agy` discards an
answer that has an unknown key:

```json
{"injectSteps": [{"systemMessage": {"systemMessage": "<ground truth>"}}]}
```

For the same reason `PostToolUse` must stay silent. Both nudges are skipped for this flavor
in code: the handoff nudge, as for Copilot (`internal/hook/posttooluse.go`), and the flush
nudge, which every other flavor may run. A user who set `DIRECTOR_FLUSH_NUDGE_EVERY` for another
harness would otherwise get Claude Code's envelope sent to `agy`.

A relative `DIRECTOR_HUB` is taken from the payload's `cwd`, because the hook itself runs in the
plugin's folder while the commands a session runs take the variable from the session's.

### 3. Delivering the ground truth

One hook does it, `PreInvocation`, at the start of a conversation and again whenever the
block is gone or stale. The transcript is the only memory: `agy` records what a hook
injected, so Director looks for its own block there and keeps no delivery state of its own.

On this harness the block opens with a marker, `[Director ground truth: "<workstream>" @
"<repo key>" in "<hub>"]`, and it counts in the block's budget. The names are written with
`strconv.Quote`. That keeps the marker on one line and never makes two different names look
alike, which `render.NoControl` can: it is for text people read. A record is our block when
its `type` is `SYSTEM_MESSAGE`, its `source` is `SYSTEM_SDK` and its `content` contains a
marker. It is not at the start of a line there, because `agy` puts its own sentence first.
The same words in a prompt or a tool result are in a different type of record.

Before each model call Director reads the transcript backwards to the newest record that is
a block or a `CHECKPOINT`. That record decides:

| Newest | Due | Delivered as |
|---|---|---|
| neither exists | yes | `startup` |
| a `CHECKPOINT` | yes | `compact` |
| a block for another checkout: its marker differs from the one Director would write now | yes | `resume` |
| a block, and from it on two neighbouring records are more than 4 hours apart (`render.IdleAfter`) | yes | `resume` |
| any other block | no | |

"Another checkout" means another hub, repo key or workstream. Two clones that share all three
share one log and one default workstream, so the block for one says what the block for the
other would, and a move between them sends none.

**When a due block is sent.** At two moments, each with one retry:

- **At the start of a turn:** its first two model calls, whatever the reason.
- **After a compaction inside the turn** (the `CHECKPOINT` is newer than the turn's
  `USER_INPUT`): while one or two `PLANNER_RESPONSE` records follow the `CHECKPOINT`. The
  first of those is the call `agy` makes before any hook can run (section 5). A line after the
  `CHECKPOINT` that does not parse counts as a response, so that the window always closes.

**What a rewind undid does not count.** `agy` leaves the undone records in the file, so a block
or a `CHECKPOINT` there may be gone from the context. Steps only count up otherwise. So, going
backwards, a record whose `step_index` is not below that of every later record is passed over
as if it were not there. Without this, `/compact`, a question, and a rewind to that question
left the session with no block and Director silent (seen live).

At any other call nothing is sent. This is what keeps a fault from flooding the session: if a
release stopped recording injected text, every call would look due, and the cost is at most
two blocks per turn and two per compaction. No counter has to be kept, reset or cleaned up.
Section 5 lists what each change in `agy`'s format would cost.

So a move to another checkout, or a pause of more than 4 hours, that comes after a turn's
second call is answered at the next turn. Claude Code does not refresh in the middle of a
turn for either.

A due block is the one `handleSessionStart` builds, with `Source` set, so it has the same
content, budget and after-compaction steps as on Claude Code.

- **A lost delivery repairs itself.** If the hook is killed, times out or cannot read
  Director's own log, no block is recorded, so the retry sends it, and after that the next
  turn does.
- **A fork needs no rule of its own.** Its transcript starts empty, so it gets a block at its
  first call, beside the one its context inherited.
- **A conversation that began before the install** has no block, so it gets one.

**Details that matter to the build.**

- The first call of a turn also registers the session's liveness row (`refreshFleet`,
  `internal/hook/sessionstart.go`), whether or not a block is due. `agy` has no event for
  a resume, so without this a resumed session would have no row until its first tool call.
- A record is matched by its parsed fields, never by searching the line for a word. A line
  that does not parse is skipped, except in the count after a `CHECKPOINT`, and for the 4-hour
  rule so is one without a valid `created_at`. There is no cap on the length of a line.
- The read goes backwards in pieces and stops at the first record that settles the question.
  From the third call of a turn on, that is the turn's own `USER_INPUT` at the latest, or the
  third response, after which no compaction could be answered any more. It
  never goes back more than 64 MB; if nothing was found by then, "neither exists" applies.
  Going through 32 MB, parsing included, took 0.2 to 0.25 s; the usual answer is in the last
  256 KB. The existing hooks take about 20 ms end to end.
- A transcript that is missing or unreadable counts as "neither exists", and the read error is
  logged with the send.
- Without an `invocationNum`, a call counts as past the second. Director does not try to work
  the number out from the transcript. Each such call writes a health line that says so, and
  nothing that belongs to a turn's first call is done: no registration, no line for a folder
  outside git, and no mute line for a subagent, which stays silent.
- Without an `invocationNum` and with a transcript that cannot be read, no block is sent at
  all, not even the first one, until one of the two is back. This is on purpose. Director
  could not tell a first call from any other, and a session without the block is a smaller
  fault than the block before every model call. The health lines are what shows it.
- Outside a git repo there is nothing to send, which is logged at the first call of a turn
  only. A git repo with no Director project does get a block, as on every harness: the
  preamble, an empty charter and an empty digest.
- Health lines carry this event's own name. Every attempt to send writes one, whether it
  worked or failed, and so does a failure to register the liveness row. A call that had
  nothing to send and nothing to report writes none, an exception to the rule in
  `internal/hook/health.go`, or there would be one per model call.
- A muted subagent writes one health line per turn, at its first call. `Dispatch` writes it
  and doctor's count of mutes (`countMutes`, `cmd/director/doctorchecks.go`) reads it, beside
  those of `SessionStart`. Doctor says "start(s) or turn(s)", since these are turns.

### 4. What an Antigravity session gets

| Moment | Behaviour |
|---|---|
| Start of a conversation | at the first model call: row registered, ground truth injected |
| Start of any turn | row registered again; a missing or stale block is sent |
| Tool call done | row refreshed; no nudge |
| Turn end | row archived; the emit-guard is skipped, as on Copilot (`internal/hook/stop.go`), because it reads a Claude Code transcript |
| After a compaction | delivered again, with the gap below |
| Session exit | no event: a row that is still live stops counting after 4 hours, as on Codex and OpenCode |

### 5. Known limits

Most of these are in `docs/getting-started.md` too, and the first one and the sandbox in the
README, so a change here may need one there.

- **One call after a compaction can miss the block.** `agy` compacts between `PreInvocation`
  and the model call, so that call sees only the summary. The block arrives with the next
  one, which is the next user message if that call ended the turn. This was seen live: a
  session compacted just before its final answer gave the outdated value. `/compact
  <message>` answers from the summary in the same way.
- **The design reads a format `agy` does not document.** This is what each change would cost.
  Most of it would show only as missing or stale state, so the live checks below belong to
  every bump of the supported `agy` version.

  | If a release changes this | Then |
  |---|---|
  | `invocationNum` is gone | nothing is sent or registered at the start of a turn; a compaction inside a turn is still answered. If only the 0 is left out, the second call delivers. If the transcript cannot be read either, nothing is sent at all |
  | the transcript cannot be read | two blocks at the start of every turn, none after a compaction inside one |
  | injected text is not recorded, or `SYSTEM_MESSAGE`, `SYSTEM_SDK` or `content` is renamed | two blocks per turn and two per compaction |
  | `CHECKPOINT` is renamed | no delivery after a compaction: the old block is still in the transcript, so nothing looks missing |
  | `PLANNER_RESPONSE` is renamed | a compaction inside a turn is answered at the next turn |
  | `USER_INPUT` is renamed | every call reads back to the newest block or `CHECKPOINT`. A compaction between turns counts as one inside the turn, which gives a lost block one more retry |
  | `created_at` is gone or in another form | the 4-hour rule stops |
  | `step_index` is gone | a block that a rewind undid counts as there |
  | `step_index` stops counting up | two blocks at the start of every turn, none after a compaction inside one |

- **One conversation open in two windows** shares one liveness row, so the first window to
  end a turn archives it for both until the other's next tool call or turn. Two calls at the
  same moment can also send the block twice.
- **Under a shared `agy` server, hooks see the server's environment.** A `DIRECTOR_DISABLE` or
  `DIRECTOR_HUB` set for one client does not reach them, and one set where the server starts
  applies to every session it serves, as on OpenCode 2 and on a shared Codex service.
- **The terminal sandbox hides `~/.director`.** Auto mode, the default on personal accounts where the
  sandbox is available, runs an agent's commands in a sandbox that shows them little outside the
  workspace, and so not `~/.director`. The hooks run outside it, so the block arrives, but a `director`
  command run in it fails. Seen on 1.6.5, in a real session: `show` got `operation not
  permitted` on the log, and `emit` could not create the project's folder. With
  `write_file(<hub>)` in `permissions.allow` of `~/.gemini/antigravity-cli/settings.json`
  both work. The file is the user's and the rule also covers `agy`'s file tools, so `install`
  does not write it: doctor names it (section 6). The live checks before the merge missed
  this because their hub was in a temp folder. Whatever the hub's rule, `git`
  fails when `agy` is opened where the sandbox does not show the whole repository, and with it
  every `director` command that finds the project from the checkout. In a linked worktree a
  `read_file(<main repository>/.git)` rule is enough for `director`, though not for a commit;
  in a subfolder, the cure is to open `agy` at the root (all live on 1.6.5).
- **The shared skills name Codex's commands.** On a machine that also has Codex or Copilot
  wired, `agy` lists `director-handoff` beside `director:handoff`. It works, but it calls its
  sibling `$director-complete`, where `agy` would say `/director-complete`. Rewriting the
  shared text would break it for the other two.

### 6. Uninstall and doctor

Antigravity becomes a fourth user of the shims and a fifth of the bin symlink. It does not
use the shared skills. `antigravityInstallPresent()` joins the four gates that spare the
shims and the symlink (`codex.go`, `copilot.go`, `install.go`,
`opencode.go`), and `UninstallAntigravity` checks all five, its own default path
included. As for Copilot, any Director command in the file is enough to spare them.

`doctor` shows a row in two cases, and the first that fits decides:

- **It is our install:** `hooks.json` holds any Director command, or it cannot be read or parsed
  and `plugin.json` is ours. As for Copilot, a hook the user added does not hide the row.
  Antigravity counts as wired. The row fails unless each of the three events carries its own
  shim, with the prefix and in the shape `agy` needs. It also fails on a `plugin.json` that is
  missing, broken or without its name, and on a missing shim, checked against this harness's
  own set and not `ExpectedShims`.
- **It is not wired:** `plugin.json` is ours beside a `hooks.json` with no Director command, or
  neither file proves anything and one of them cannot be read or parsed. The row warns and
  says which, and Antigravity does not count as wired, as for an unreadable OpenCode plugin
  (`cmd/director/doctorcmd.go`).

A `DIRECTOR_ANTIGRAVITY_HOOKS_PATH` whose file is not called `hooks.json` gets a warning that
names the variable, and nothing there counts as wired.

Our `plugin.json` with no `hooks.json` beside it has no row: that is what uninstall leaves for
a user's own files.

In both cases, when `install` would refuse the folder because one of the two files is broken or
holds something that is not ours, the remedy says what to move first (section 1).

It also warns:

- When the plugin is switched off, which otherwise looks like a working install. `agy` looks
  first for the folder's name under `plugins` in `~/.gemini/config/config.json`, wherever the
  plugin is, and at `"disabled"` in `plugin.json` only when there is no entry, so doctor does
  the same. `"enabled": false` in `hooks.json` is the third switch. No `config.json` means no
  entry; one that cannot be read or parsed makes the row say that the switch is unknown.
  `install` prints the same warnings and still succeeds.
- On content that is not ours, on something in a skill's place that makes `install` refuse the
  folder, on a missing skill, and on a skill that is not the text this
  binary would write: when `hooks.json` holds a Director command, the plugin's skills join
  `copiesChecks` (`cmd/director/doctorchecks.go`).

A row of its own warns while no rule in `~/.gemini/antigravity-cli/settings.json` opens the hub
to `agy`'s sandbox (section 5). It shows wherever Antigravity counts as wired, except when
`DIRECTOR_HUB` is relative, since no rule could name that hub. It does not depend on the mode
the settings name, because `--mode auto` and `--sandbox` turn the sandbox on for one session. A
rule counts when its path is absolute and is the hub or a folder above it, or `*`. A
`write_file` or `read_file` rule in `permissions.deny` for the hub, or for a part of it, wins,
and the row names each; one in `permissions.ask` does not close the sandbox (both live on
1.6.5). Only this file is read, which is the Global scope of `/permissions`. The Project and
Shared scopes are kept elsewhere, in a form `agy` does not document.

It cannot see an organization's policy that blocks plugins, so the row says "wired", not
"running".

The check that excuses a missing Claude Code install when another harness is wired
(`cmd/director/doctorcmd.go`) must count Antigravity, or a machine with only Antigravity
is reported broken.

## What v1 does not do

- **No emit-guard and no context nudge.** `agy`'s transcript holds the assistant's text, its
  tool calls and token counts, so both look possible later, each as its own change.
- **No special case for headless runs.** `agy -p` sends the same payload fields and
  environment variable names as an interactive session, so it is treated like one.
  `DIRECTOR_DISABLE=1` keeps Director out, as on the other harnesses. `agy -p` cannot attach
  to a shared server, so the variable always reaches its hooks.
- **No claim about the Antigravity desktop app or IDE.** They may read the same global
  folder, in which case the hooks would run there too. Not tested.
- **No Gemini CLI support.** It is a different harness with different hooks.
- **No support for older `agy` versions.** `rootConversationId` reached hook payloads in
  1.5.22; without it a subagent is treated as a top-level session.

## Testing

- **Adapter:** one payload fixture per event plus a subagent's, one with no root id, and
  one with no `invocationNum`. Captured payloads hold paths, names and prompts, so fixtures
  are scrubbed. The output is compared as an exact key set. `PostToolUse` prints nothing
  with both nudge variables set.
- **Delivery:** one case per row of the table in section 3, then each of these, with the
  number of sends counted: a lost send retried on the next call and then on the next turn;
  a compaction in the middle of a turn, before its last call, between turns, by `/compact
  <message>`, and twice in a row; six long pauses in a row, each answered; a pause right
  after a block; a pause and a checkout move at the third call, both answered at the next
  turn; a move to another worktree and back; two workstream names that differ only in a
  control character; each row of the table of format changes in section 5, and a missing
  `invocationNum` together with an unreadable transcript; a half-written last line, a very
  long line, and nothing found within the read limit; the marker quoted in a prompt and in
  a tool result; a folder that is not a git repo, then one that is; a subagent.
- **Bookkeeping:** the liveness row at a turn's first call with no block due, and its
  failure logged; every send logged, at any call, worked or failed, with the read error
  when the transcript could not be read; a health line for each call without
  `invocationNum`; silence when there is nothing to send and nothing to report; and one
  mute line per subagent turn, counted by doctor.
- **Install:** every row of the ownership table; a stop after each file and inside each
  write, in both directions, on a fresh folder and on a live older install; uninstall,
  reinstall and a second uninstall with a user's own file in the folder; each switch in
  both positions, kept by a reinstall, and its warning; a broken `config.json`, which warns
  and does not stop the install; the notice for a path that is not the default, and another
  file name refused; a temp file in somebody else's folder left alone; a foreign plugin
  with our name and repository address, and one of our two files beside a foreign other,
  both refused; a pipe in place of each file, also for doctor and for another harness's
  uninstall; a byte-identical re-run; a path with a space and one with an apostrophe; and
  the sparing matrix in both directions.
- **Doctor:** a machine with only Antigravity is healthy. One case per failure and per
  warning above, plus: `plugin.json` and `config.json` disagreeing in both directions, a
  broken `config.json`, no `config.json`, a path that is not the default, one of our two
  files broken while the other is fine, our `plugin.json` left beside a user's own
  `hooks.json`, the same after an uninstall that kept a user's file, every remedy carried out
  to the letter, a user's own hook in our `hooks.json`, and somebody else's plugin called
  `director`, which gets no row.
- **Existing lists of harnesses in tests** gain a fifth entry: `handoffHarnesses`,
  `eachCompleteCopy`, `TestSubagentRefreshNeedsAllThreeConditions` and the Stop-skip test.
  For the new shim: `TestShimsShareOneLookup`, `TestExpectedShims` and
  `TestTargetShimSets`.
- **Seam:** an install-to-hook test like `test/integration/copilot_test.go`.
- **Isolation:** `DIRECTOR_ANTIGRAVITY_HOOKS_PATH` joins `internal/testenv/testenv.go`, the
  pinned list in its test, and the helpers that set the other targets, or the suite reads
  the developer's own install.
- **Live, before merge:** hooks firing from the global folder (first, since the install
  design rests on it), the real block at start, after `/compact` and after a forced
  automatic compaction, a rewind, a fork, a subagent staying silent, and `director emit`
  from an interactive session under the default permissions, with the hub outside the temp
  folders.

## Rollout

- **With the code:** every place that lists or counts the harnesses. Docs: the README,
  `docs/getting-started.md`, `docs/why-director.md`, `TODOS.md`, this spec's line in
  `docs/README.md`, architecture sections 03, 05, 06, 07 and 11. Code: the help in
  `cmd/director/main.go`, `cmd/director/installcmd.go`, the "all four" remedy in
  `cmd/director/doctorchecks.go`, and the comments in `internal/hook/disable.go` and
  `sessionstart.go`.
- **After the release that has the flag:** `install.sh`, and every `install.sh` command line
  in the README, `docs/getting-started.md` and the site. The script is served from main and
  runs the latest released binary (`install.sh:265`), so before that release its
  `--antigravity`, and `--all` with it, would fail for new users.

## Decisions

1. **Fresh state after 4 silent hours** (owner, 2026-12-25). `agy` keeps the old block when a
   conversation is resumed, so someone who comes back after three days would work from
   three-day-old state presented as authoritative. It costs one block per long pause. A
   session left open that long gets it too, which Claude Code does not do.
2. **The one-call gap is accepted and documented** (owner, 2026-12-25). A `Stop` hook could
   force one more call to close it, which spends a call and can rewrite a finished answer.
3. **No delivery state is stored.** The first draft kept a transcript offset and a time per
   conversation. A hook that died after saving lost the block for good, a rewind looked like a
   compaction, and corrupt, shared and leftover files each needed a rule. The second kept only
   a count of sends, and its reset could be fooled into sending without end or into never
   sending again. The window in section 3 bounds the cost without remembering anything.
4. **No `SessionStart` hook.** It never fires again, so `PreInvocation` is needed anyway, and
   one path is easier to get right than two.
