# Getting started with Director

Sessions are disposable; the state of the work isn't. Every session with a coding agent starts fresh
on that state: what was decided, which loops are open, where the last one stopped. **The session
boundary is where the state leaks**, whether it's a reset, a compaction, or weeks away. Director makes
the reset free: sessions write durable coordination state (decisions, open loops, handoffs) to a shared
append-only LOG as they work, and every new session starts from that record instead of from git
archaeology, so re-entering a parked project picks up exactly where the last block left off. You
don't operate it: you read the projection (`brief`) and step in only
where a human is actually needed.

This guide walks the first run end to end, written in Claude Code terms with the Codex, OpenCode,
Copilot CLI, and Antigravity CLI differences called out where they exist (see "Using OpenAI Codex?", "Using
OpenCode?", "Using GitHub Copilot CLI?", and "Using Google Antigravity CLI?" in section 1). Go is only needed for the
`go install` and build-from-source paths. For the full command/flag reference see
[`../README.md`](../README.md).

---

## 1. Install (one time)

### The one-liner (recommended)

```bash
curl -fsSL https://raw.githubusercontent.com/colinsurprenant/director/main/install.sh | sh
```

One command downloads the right prebuilt binary for your platform (checksum-verified), installs it to
`~/.local/bin`, and runs `director install` to wire Claude Code (wire Codex instead with
`… | sh -s -- --codex`, OpenCode with `--opencode`, GitHub Copilot CLI with `--copilot`, Google
Antigravity CLI with `--antigravity`, all five with `--all`; wire flags combine, and
`… | sh -s -- --no-wire` installs the binary only).
**Already ran it?** The binary is in place: run `director doctor` to confirm the wiring, then skip
to section 2.

Prefer to place the binary yourself? Any of the three paths below gets `director` onto your `PATH`;
then run `director install` (the "Wire the hooks" step below).

### From a release

Each tagged release publishes prebuilt binaries for macOS, Linux, and Windows (amd64 and arm64) as
`director_<tag>_<os>_<arch>.tar.gz` (`.zip` for Windows), plus a `checksums.txt`, on the
[releases page](https://github.com/colinsurprenant/director/releases). Download the archive for your
platform, verify it, and put the binary on your `PATH`. For example, on an Apple Silicon Mac
(adjust `darwin_arm64` for your platform):

```bash
tag=$(curl -fsSL https://api.github.com/repos/colinsurprenant/director/releases/latest | sed -n 's/.*"tag_name": *"\([^"]*\)".*/\1/p')
curl -LO "https://github.com/colinsurprenant/director/releases/download/${tag}/director_${tag}_darwin_arm64.tar.gz"
curl -LO "https://github.com/colinsurprenant/director/releases/download/${tag}/checksums.txt"
shasum -a 256 --check --ignore-missing checksums.txt   # on Linux: sha256sum --check --ignore-missing
tar -xzf "director_${tag}_darwin_arm64.tar.gz"
sudo install director /usr/local/bin/director          # or copy anywhere on PATH
```

### With `go install`

```bash
go install github.com/colinsurprenant/director/cmd/director@latest
```

### Build from source

```bash
git clone https://github.com/colinsurprenant/director && cd director
go build -o bin/director ./cmd/director
sudo install bin/director /usr/local/bin/director   # or copy anywhere on PATH
```

Confirm the binary resolves with `director version`. A release or `go install` binary prints its
version (e.g. `director v1.7.0`); a `go build` from a git clone prints the version Go derives from
the checkout (a tag or pseudo-version, `+dirty` if modified); `director dev` appears only when no
VCS metadata is available.

**Windows note.** This guide, including the `director install` step above, assumes a unix-like
environment: macOS, Linux, or Windows via [WSL](https://learn.microsoft.com/windows/wsl/), which is
the recommended Windows setup: with the Linux binary, install and hooks work there exactly as on
Linux. On native Windows the CLI itself works (build and tests run in CI on `windows-latest`), but
`director install` refuses to run there: the hook shims are bash scripts, which Claude Code on
native Windows cannot execute, so the ambient layer (session-start injection, heartbeats, boundary
nudges) is not wired there yet. You can still use the manual verbs (`emit`, `render`, `brief`, `show`,
`search`, `resolve`) from PowerShell.

**Single-machine note.** Director's hub lives on the machine you install it on; there is no
cross-machine sync yet. If you work a repo from two machines (a laptop and a desktop, say), each keeps
its own separate hub, and neither sees the other's decisions, open loops, or handoffs. Multi-machine
sync is on the roadmap (see [`../README.md`](../README.md) "Status & scope"); until then, drive a
given repo's Director state from a single machine.

### Wire the hooks

```bash
director install
```

Bare `install` wires Claude Code. The target flags mirror the one-liner's wire flags and combine:
`--codex`, `--opencode`, `--copilot`, `--antigravity`, `--claude` name targets (`--codex --opencode` wires
exactly those two), and `--all` wires all five in one run.

```text
installed Director hooks into /Users/you/.claude/settings.json (set DIRECTOR_SETTINGS_PATH to override)
  shims written to /Users/you/.claude/director/hooks (set DIRECTOR_HOOKS_DIR to override)
  commands written to /Users/you/.claude/commands/director (/director:adopt, /director:complete, /director:handoff; set DIRECTOR_COMMANDS_DIR to override)
  hub ~/.director granted write access in settings.json (sandbox.filesystem.allowWrite, so sandboxed sessions can record coordination state; set DIRECTOR_HUB to override)
  binary symlinked at /Users/you/.claude/director/bin/director (hook fallback when director is not on PATH, e.g. desktop app launches)
```

`director install` is **self-contained and idempotent**:

- It writes the five hook **shims** (embedded in the binary; one is for Antigravity CLI alone) into `~/.claude/director/hooks/`, executable.
  There is no manual copy step.
- It merges four hooks into `~/.claude/settings.json` (`SessionStart`, `PostToolUse`, `Stop`, `SessionEnd`), each tagged
  `"_managedBy":"director"` so they coexist with GSD and any hand-rolled hooks. Re-running changes nothing.
- It materializes the three slash commands: `/director:adopt` (informed adoption, see section 2),
  `/director:handoff` (the boundary command: pause a workstream and record the resume point) and
  `/director:complete <workstream>` (close out a finished workstream). More on the boundary pair in section 5.
- It grants the hub write access in `sandbox.filesystem.allowWrite`. A sandboxed session may write only its
  working directory and session tmp, so without this the first write into `~/.director` (or your `DIRECTOR_HUB`)
  stops on a permission prompt: from a hook, that reads as Director silently doing nothing. Your own
  `allowWrite` entries are preserved, and `director uninstall` takes back only Director's.

Verify it took. `director doctor` is the thorough check: it walks the same binary-resolution ladder
the hooks walk and reports each link (binary, Claude Code hooks, Codex, OpenCode, Copilot CLI, and Antigravity CLI hooks if
present, the hub's sandbox write grant (for Antigravity CLI, a rule you add yourself), hub), so a broken install becomes loud instead of a silent no-op. It exits non-zero when the install is broken,
and warns (without failing) on a partial one, such as a terminal-only install the desktop app would miss, or on
installed files that differ from the ones this binary carries.

```bash
director doctor
```

```text
✓ binary: director resolves on your PATH (/usr/local/bin/director), and the install symlink ~/.claude/director/bin/director backs desktop-app (Dock/Launchpad) launches — both launch contexts covered
✓ claude code hooks: wired in ~/.claude/settings.json; shims present in ~/.claude/director/hooks
✓ sandbox write access: ~/.claude/settings.json grants write access to the hub (~/.director)
✓ hub: ~/.director does not exist yet — it is created on first write

✓ Director is healthy: the hooks will fire and coordination is live.
  (For a repo's coordination state, run `director brief`.)
```

With a binary you built from a clone, away from a release tag or with local changes, `doctor` adds a `binaries`
warning that its compatibility is unverified and ends with "Director works, with caveats". That is expected: such
a build carries no release version.

`director brief --all-projects` confirms the read side:

```bash
director brief --all-projects
# (no projects yet)            ← expected before you adopt anything / open a session
```

> **Keep `director` on `PATH`.** With `DIRECTOR_BIN` set, the shims use it and nothing else: a
> stale value exits 0 without ever trying `PATH` or the symlink. Unset, they fall back to `director`
> on `PATH`, then to the symlink `install` drops next to them at `<hooks dir>/../bin/director`
> (`~/.claude/director/bin/director` by default; a `DIRECTOR_HOOKS_DIR` override moves it too).
> Only absolute `PATH` entries count: through a relative or empty one, a repository could supply its
> own `./director`.
> If the binary isn't found, the shims exit 0 (fail-safe) and
> coordination silently no-ops: nothing breaks, but nothing coordinates. After rebuilding the binary,
> re-run `director install` to refresh the shims. The same applies after **upgrading**: re-run
> `director install` with every target you wired (the bare curl one-liner does it for Claude Code
> only). It also refreshes the installed boundary commands and the OpenCode plugin, which a new
> release may have changed: see [Upgrading to v1.29.0](../README.md#upgrading-to-v1290), and from a release before v1.28.1
> also [Upgrading to v1.28.1](../README.md#upgrading-to-v1281), a security release. Upgrading across v1.24.0, which
> changes how a handoff retires positions, takes more than that: before you upgrade, read
> [Upgrading to v1.24.0](../README.md#upgrading-to-v1240) (what to do first, and what a rollback costs).
>
> The last tier is what the install's **bin symlink** provisions, and it matters more than it looks:
> the Claude Code **desktop app** launched from the Dock/Launchpad inherits the bare launchd `PATH`
> (no `/opt/homebrew/bin`, `/usr/local/bin`, or `~/go/bin`,
> [anthropics/claude-code#44649](https://github.com/anthropics/claude-code/issues/44649)), so the
> `PATH` tier misses there even when your terminal finds `director` fine. The explicit alternative is
> pinning the binary via `DIRECTOR_BIN` in `~/.claude/settings.json`:
>
> ```json
> { "env": { "DIRECTOR_BIN": "/absolute/path/to/director" } }
> ```
>
> Install never overwrites a **regular file** already sitting at the fallback path
> (`<hooks dir>/../bin/director`). A binary you placed there yourself stays, and the shims run it
> as long as it is executable.

### Using OpenAI Codex?

```bash
director install --codex
```

Codex's hook contract mirrors Claude Code's, so the same shims serve every command-hook agent (Claude Code, Codex, Copilot CLI, Antigravity CLI). The `--codex` form
merges the three hooks into `~/.codex/hooks.json` (never your `config.toml`) and installs the boundary
commands as **agent skills** under `~/.agents/skills`: invoke them as `$director-adopt`,
`$director-complete`, `$director-handoff` (or find them in the `/skills` browser). Skills are the
surface Codex recommends; its older `~/.codex/prompts` custom prompts are deprecated upstream. Two
Codex-specific notes:

- **Trust the hooks once.** Codex asks you to review and trust the three hook definitions at your next
  session start; until you do, they are silently skipped. If you dismiss or interrupt that prompt (an
  Esc is enough), run `/hooks` inside the session to review and trust them.
- Ground truth injection and close-out work identically on Claude Code, Codex, and Copilot
  CLI, and equivalently on OpenCode (same injected state, different mechanism: its plugin injects on
  the first user message on OpenCode 1 and into the system prompt on OpenCode 2, neither of which has
  a session-start hook; see "Using OpenCode?" below) and on Antigravity CLI (before a model call; see
  "Using Google Antigravity CLI?" below). Injecting again after a compaction is not verified on
  Copilot CLI. The
  Stop emit-guard and the context-fill handoff nudge are Claude Code-only for now (they read CC's
  transcript format and stay safely inert on the other harnesses). The `SessionEnd` row
  reaper runs on Claude Code and Copilot CLI only: OpenCode and Antigravity CLI have no session-end event, and Director does
  not register the one Codex has. On Codex the liveness row registers at session start and only a
  turn end archives it, so a row still live when the session exits, gracefully or not, ages out by TTL
  instead (OpenCode's case differs slightly; see below).
- **Grant the project's log dir, or every emit asks for approval.** `director emit` appends to
  `<hub>/projects/<key>/log.ndjson`, and the hub (`~/.director` by default, or your `DIRECTOR_HUB` value) sits outside Codex's
  workspace-write sandbox, so each emit stops on an approval prompt. Launch Codex with
  `codex --add-dir <hub>/projects/<key>`: the project's log is the only write an emit needs. When it has something
  to report it may also append a line to `<hub>/health/hook.log`; that line is optional, and emit ignores a failure
  to write it. A message for a session of another project is written to that project's log, so that one emit
  still asks.
  This holds under Codex's default `on-request` approvals.
  `<key>` is the project's repo key. Run `director render` in the repo and read the key at the end of its
  first line, or `ls <hub>/projects`; the protocol Codex receives at session
  start also names the exact path. Two cautions. `-c sandbox_workspace_write.writable_roots=[...]`
  replaces the writable roots you already configured instead of adding to them, so `--add-dir` is the
  safer flag. And do not add a `director` allow rule to Codex's execpolicy (`rules/*.rules` under your Codex home: `~/.codex`, or `CODEX_HOME` when set):
  a matched allow rule runs the command outside the sandbox, so any Codex agent, a read-only
  reviewer included, could then write the log. `director doctor` warns when Codex's own check
  (`codex execpolicy check`), run over your user rules dir, says `director emit`, `director resolve` or `director promote`
  is allowed. It does not see project-level `.codex/rules` or managed policy.
- **A shared Codex service runs its hooks in its own environment.** When Codex sessions are served by a
  shared service (the Codex app-server another tool starts threads through, for one), its hooks see the
  environment the service was started with, never your terminal's: a `DIRECTOR_DISABLE` exported in a
  client does not reach them, and one set where the service started applies to every session it serves. Interactive Codex sessions on such a service cannot be muted one by one, so never
  set `DIRECTOR_DISABLE` on a run that can start the service. Headless Codex runs (`codex exec`, and its
  `fork` and `resume` forms) are not recognized by Director either: their launcher mutes them with
  `DIRECTOR_DISABLE`. See "Sessions Director stays out of" in [`../README.md`](../README.md#sessions-director-stays-out-of).

The rest of this guide uses the Claude Code command names (`/director:adopt` etc.), which Antigravity CLI shares; on Codex and Copilot
CLI, read each as its `$director-*` skill twin, and on OpenCode as its flat `/director-*` custom command:
same command, same behavior.

`director uninstall --codex` removes only Director's own entries (tagged, or untagged at its shim paths),
plus the three skill directories once no Copilot CLI install still needs them. The hook shims are shared
with the Claude Code, Copilot CLI and Antigravity CLI installs: any uninstall form leaves them in place while another
agent's install still references them, and reclaims them once none does, so uninstalling one agent
never silently breaks another, and uninstalling the last one leaves no shim files behind.

### Using OpenCode?

```bash
director install --opencode
```

OpenCode's hooks are in-process plugin function calls, not command hooks, so there are no shims on
this path: the `--opencode` form drops one self-contained managed plugin at
`~/.config/opencode/plugin/director.js` (a pure file drop: OpenCode loads it with no registration,
and none of your config files are merged or modified) and the boundary commands as custom commands
at `~/.config/opencode/command/`, invoked as `/director-adopt`, `/director-complete`,
`/director-handoff`. OpenCode-specific notes:

- **One plugin file serves OpenCode 1 and OpenCode 2** (verified live on 1.18.3, 1.19.3, and 2.1.0;
  the file also loaded on the older 1.x releases spot-checked, 1.14.17, 1.15.0, 1.16.0, 1.17.20, and
  1.18.0, where only the load was checked; releases before 1.14.17 are untested). The two majors scan the same plugin directory and each rejects a
  plugin in the other's shape, so the file's default export carries both entry points and each major
  uses the one it knows. If you upgraded OpenCode to 2 while an older Director plugin (the OpenCode 1
  shape) was installed, that plugin no longer loads and Director silently stops firing: re-run
  `director install --opencode`, and use `director doctor` to confirm.
- **Injection needs no session-start hook, because OpenCode has none.** On OpenCode 1 the plugin
  prepends the ground truth to the first user message of each session; after a compaction the resumed
  turn is re-grounded through the system prompt (OpenCode's auto-continuation bypasses the message
  hook; the turn's first model request can go out before the plugin hears of the compaction, and then
  misses it), and the next user message re-injects the state durably. On OpenCode 2 the plugin fetches the
  ground truth on a session's first model request and appends it to the system prompt of every
  request (OpenCode 2 does not persist such additions, so each request needs its own); a compaction
  makes the next request fetch it again. Either way the session receives the same state as on Claude
  Code.
- The Stop emit-guard and the context-fill handoff nudge read CC's transcript format and stay safely
  inert on OpenCode; end-of-turn fleet bookkeeping still runs (OpenCode 1's `session.idle` and
  OpenCode 2's `session.execution.succeeded`/`failed` are turn-end signals, so they match Claude
  Code's `Stop`; on OpenCode 2 an interrupted turn does not archive the row, as on Claude Code,
  while the OpenCode 1 plugin treats every `session.idle` as a turn end). OpenCode has no
  session-end event, so it gets no equivalent of Claude Code's `SessionEnd` row reaping. It needs one
  less than Codex does: the liveness row registers on that same first user message (on OpenCode 2,
  the session's first model request) and every turn end archives it, so an exit at the prompt normally
  leaves nothing behind. A session that dies before a turn ends, or that exits after an interrupted turn
  on OpenCode 2, leaves a row that ages out by TTL.
- The plugin resolves the `director` binary the same way the shims do: `DIRECTOR_BIN`, then `PATH`,
  then the symlink `install` drops at `<hooks root>/bin/director`.
- **On OpenCode 2, environment variables come from the server, not your terminal, and the hazard
  runs both ways.** Plugins run inside OpenCode's server process, and by default every OpenCode 2
  client (the TUI, `opencode run`) connects to one shared background server. That service is
  spawned with the environment of whichever client starts it and keeps it until the service
  restarts. `DIRECTOR_DISABLE`, `DIRECTOR_HUB`, `DIRECTOR_BIN`, and `DIRECTOR_FLUSH_NUDGE_EVERY` are
  read from that environment. So a value exported in one terminal reaches the plugin only with
  `--standalone` (`opencode run --standalone` starts a private server that inherits your
  environment; verified), and conversely a `DIRECTOR_DISABLE=1` or `DIRECTOR_HUB=...` on the
  `opencode run` that happens to start the service silently applies to every later session on the
  machine until the service restarts: nothing in Director or `director doctor` can see that. **On
  OpenCode 2, pair any per-run `DIRECTOR_DISABLE` or `DIRECTOR_HUB` with `--standalone`.** To set
  one for the service on purpose, put it in the environment that starts the service, or in the
  service's own config (`opencode service set env NAME VALUE`, which OpenCode applies to the service
  process; check `opencode service set --help`). OpenCode 1 starts its server with each invocation,
  so your environment reaches the plugin there. A shared Codex service has the same hazard (see
  "Using OpenAI Codex?" above), with no per-run `--standalone` equivalent that Director has verified: on
  either, never set `DIRECTOR_DISABLE` on a run that can start the shared service.

`director uninstall --opencode` removes only the managed plugin (it refuses to touch a
`director.js` it does not own) and the `/director-*` command files; the shared bin symlink survives
while a Claude Code, Codex, Copilot CLI, or Antigravity CLI install still references it.

### Using GitHub Copilot CLI?

```bash
director install --copilot
```

Copilot CLI speaks Claude Code's hook dialect once the events are registered under their PascalCase
names, so the same shims serve this path too. The `--copilot` form writes one Director-owned hooks file
at `~/.copilot/hooks/director.json` (`DIRECTOR_COPILOT_HOOKS_PATH` overrides the path) registering the
four events, and delivers the boundary commands as the **agent skills** under `~/.agents/skills` that
the Codex install also writes: `$director-adopt`, `$director-complete`, `$director-handoff`.
Copilot-specific notes:

- **Nothing to trust, nothing of yours merged.** Copilot loads every JSON file in its hooks directory,
  so Director owns one file there and no config file of yours is read or rewritten, and there is no
  trust ceremony (Codex has one): the hooks are live at the next session start. Verified on Copilot CLI
  1.0.80, in interactive and `-p` (non-interactive) runs alike.
- **The skills surface is shared with Codex.** Copilot discovers `~/.agents/skills` natively, so
  installing either target provides the three boundary commands, and uninstalling one spares them while
  the other remains.
- The Stop emit-guard and the context-fill handoff nudge read CC's transcript format and stay safely
  inert on Copilot CLI, whose transcript is a different format. The rest runs as on Claude Code:
  session-start injection, the `PostToolUse` heartbeat, end-of-turn bookkeeping, and the `SessionEnd`
  row reaper, so a session that exits archives its row instead of aging out by TTL (Director has no such
  hook on Codex, OpenCode and Antigravity CLI). The remaining liveness details are in
  [architecture section 6](architecture/06-runtime-view.md#how-liveness-differs-between-harnesses).
- The hooks resolve the `director` binary exactly as the Claude Code path does: `DIRECTOR_BIN`, then
  `PATH`, then the symlink `install` drops at `<hooks dir>/../bin/director`.

`director uninstall --copilot` removes only the Director-owned hooks file, and refuses to touch a
`director.json` it does not fully own (one you wrote, or one of ours you have since added your own
command to). Every shared surface is spared while anything still needs it: the three skill directories
go only once neither a Codex install nor another Copilot install still lists them, the shims survive
while a Claude Code, Codex, Antigravity CLI, or other Copilot install still references them, and the bin symlink while
any install at all (OpenCode included) still probes it. "Another Copilot install" is not hypothetical:
it is what a `--settings <path>` uninstall leaves untouched at the default path.

### Using Google Antigravity CLI?

```bash
director install --antigravity
```

For the Antigravity CLI (`agy`), 1.6.4 or newer. The `--antigravity` form writes one plugin folder that
belongs to Director, `~/.gemini/config/plugins/director/`: the hook wiring (`hooks.json`), which goes through
the shims every command-hook agent shares, and the boundary commands as skills. They have the names they have
in Claude Code: `/director:adopt`, `/director:complete`, `/director:handoff`. Tested on macOS; Linux and WSL use
the same files and have not been run. Antigravity-specific notes:

- **Nothing of yours is merged.** `agy` finds the folder by itself. Your own `~/.gemini/config/hooks.json` and
  `config.json` are never written.
- **When the ground truth arrives.** Before the first model call of a conversation, and again after a
  compaction, after a move to another checkout, and when you come back after more than 4 silent hours. `agy`
  keeps the old text when you resume a conversation, so without the last one a session resumed days later
  would work from days-old state.
- **The first answer after a compaction can miss it.** `agy` compacts after Director's hook has run and before
  the model call, so that one call sees only the summary. The ground truth is back with the next model call,
  which is your next message when that call ended the turn. `/compact <message>` answers from the summary in
  the same way. If an answer right after a compaction matters, send one more message first.
- **Auto mode needs one rule from you.** In Auto mode, the default on personal accounts, an agent's commands run in
  [`agy`'s terminal sandbox](https://antigravity.google/docs/sandbox.md), which hides `~/.director` from them. The
  hooks run outside it, so the session still gets the ground truth, but a `director` command fails there, unless
  `agy` lets the agent run it again outside the sandbox. To open the hub to the sandbox, add this to
  `~/.gemini/antigravity-cli/settings.json`, with the absolute path of your hub, not `~`:

  ```json
  "permissions": { "allow": ["write_file(/Users/you/.director)"] }
  ```

  `install` does not write the rule, because the file is yours and the rule does more than open the sandbox: `agy`'s
  file tools may then edit the hub without asking you. `director doctor` warns until the rule is in that file; the
  doctor of v1.27.0 and older does not know this check. You can ignore the warning if your hub is inside the folder
  you open `agy` in, or if you saved the rule under Project or Shared in `/permissions`, which doctor does not read.
  Doctor also warns about a `deny` rule in that file that closes the hub or a part of it, wherever the hub is.
  Neither matters if your sessions never use the sandbox.
- **Where `agy` does not see the whole repository, that rule is not enough.** The sandbox shows the folder you open
  `agy` in. When a part of the repository is outside that folder, `git` fails there, and so does every `director`
  command that finds the project from the checkout. `director doctor` does not check for this.
  - In a linked git worktree the error says that the git directory is not where the checkout's files say. Add `"read_file(/Users/you/repo/.git)"` to the
    same list, for the main repository's `.git`. That is enough for `director` once a session has started in the worktree, but not for an agent to commit from
    the sandbox.
  - In a subfolder of a repository the error names a folder that cannot be looked at, or says that the folder is not inside a git work tree. Open `agy` at the root of
    the repository instead.
- **No guard, no nudges.** The Stop emit-guard and the context-fill handoff nudge read CC's transcript format,
  and a hook cannot add text after a tool call on `agy`, so `DIRECTOR_FLUSH_NUDGE_EVERY` does nothing there
  either.
- **`agy -p` is treated like an interactive session**, because its hooks receive the same fields. Set
  `DIRECTOR_DISABLE=1` for a headless run that should stay out.
- **A shared server runs its hooks in its own environment.** `agy` can serve interactive sessions from one
  background server (`agy server`, off by default). Hooks then see the environment that server was started
  with, never your terminal's, so a `DIRECTOR_DISABLE` or `DIRECTOR_HUB` set for one session does not reach
  them. Start that session with `--no-server`, which keeps it in your environment.
- **To switch it off without uninstalling**, run `agy plugin disable director`. A later
  `director install --antigravity` keeps that choice, and it and `director doctor` say so.
- **Two sets of commands when Codex or Copilot CLI is wired too.** `agy` also reads `~/.agents/skills`, so it
  lists `director-handoff` beside `director:handoff`. Use the second: the text of the first names its siblings
  the way Codex does.

`director uninstall --antigravity` removes the files Director wrote and then the folder. If you added files of
your own to it, they stay, and so does `plugin.json`, because `agy` would stop loading them without it. Both
verbs refuse a folder whose `hooks.json` or `plugin.json` is not Director's.

---

## 2. Adopt a repo

Bring an existing repo under Director. From inside it (or pass a path):

```bash
cd ~/dev/src/some-project
director adopt
```

```text
adopted some-project-main-1a2b3c4d
  CHARTER scaffolded at ~/.director/projects/<repo-key>/CHARTER.md — fill in goal / non-goals / risk-line, or run /director:adopt in a session to draft it from the repo's docs
```

A bare `adopt` **registers** (the fast, deterministic floor): it derives a **stable workstream identity**
(handles worktrees, remotes, forks), creates `projects/<repo-key>/` in the hub, scaffolds a ~3-line
**CHARTER stub**. Re-adopting never clobbers an edited CHARTER.

The understand layer is the **`/director:adopt`** command (installed in section 1), run inside an agent
session. It starts with the same `director adopt`, then fans out read-only agents over the repo
(docs and planning files, code TODOs read *in context*, git state, the repo's self-descriptions) and brings
back two things for your confirmation:

- a **CHARTER proposal** (every claim cited, inferences marked, plus the questions only you can answer),
  so adoption starts from an informed draft instead of a blank template;
- the repo's open loops **triaged**: genuinely **in-flight** work (imported as `open-item` events after your
  confirm; git state must corroborate the prose, which keeps this bucket small), **backlog** (stays in your
  tracker and TODO docs), **doc-stamps** (feed the CHARTER), and **fossils**. Every bucket's count is
  reported; nothing is imported silently.

Re-run `/director:adopt` anytime: on an adopted repo it refreshes a stale CHARTER (shown as a diff) and
triages only loops the log doesn't already carry.

### The CHARTER: where you steer

`adopt` scaffolds `projects/<repo-key>/CHARTER.md` in the hub (`~/.director`, or your `DIRECTOR_HUB`), with
placeholders. Intent isn't in the code,
so the content comes from you, but you don't have to write it from scratch: run **`/director:adopt`** and
confirm the proposal it drafts from the repo's own docs (the recommended path), or hand-edit the stub (the
fallback, and still the way to steer it afterwards):

```markdown
# CHARTER: github.com-acme-some-project

- **Goal:** ship the v2 billing API behind a flag, dark-launched to 5% of traffic
- **Non-goals:** migrating the legacy invoice store; touching the auth service
- **Risk line:** any change to money math or idempotency keys — escalate before merging
```

Re-adopting never clobbers an edited CHARTER. The CHARTER is injected into every session as Ground Truth, so
this is where you steer a project.

---

## 3. Open an agent session

Just start Claude Code (or Codex, or OpenCode, or Copilot CLI, or Antigravity CLI) in the adopted repo as usual. Director's `SessionStart` hook (on Antigravity CLI, the one before a model call) fires automatically and:

- registers/refreshes the workstream's liveness row, and
- injects the **CHARTER + a deterministic digest** of the LOG as the session's *authoritative current
  state* ("Ground Truth"). The digest is an index of capped headlines; `director show <ulid>` prints
  any entry in full, and
- when the project has a live resume position, ends with a short **Resume choice** block: where to look,
  and which flags continue a position (`--refs`, plus `--workstream <name>` when it is not this checkout's
  default) or start a line of work of its own. It names no position as the session's own: whether this
  session continues one is decided from what you ask it to do.

Director stays out of some sessions: a subagent and a Claude Code print-mode run (`claude -p`) get no
injection (and a subagent no guard or nudge), a print-mode run gets no liveness row, and nothing is injected
into anything started with `DIRECTOR_DISABLE`. On Claude Code, Codex and Antigravity CLI a subagent's tool calls still mark
the parent session as active in that checkout, for up to 4 hours after the last one.
See "Sessions Director stays out of" in [`../README.md`](../README.md#sessions-director-stays-out-of).

You don't run anything. The session is now coordinating. As it works, its `PostToolUse` hook keeps the
liveness heartbeat fresh, and its `Stop` hook archives the liveness row at each turn end. On Claude Code
and Copilot CLI a `SessionEnd` hook also archives it when the session exits (on Claude Code, an `/exit`
before the first turn included).

---

## 4. Read the brief

One read view tells you where a project stands:

```bash
director brief                       # the project you are in
director brief --project <repo-key>  # another one, from anywhere
director brief --all-projects        # a short board of every project, to choose what to pick up
```

`brief` composes the outlook (the CHARTER), what needs you, the resume point(s) per workstream, the other
carried-forward open items, and the newest decisions: the moving narrative between the stable CHARTER and the
per-session handoff. It's fully deterministic: you read the same picture a fresh session reads. Each entry's line
carries its ULID, and `director show --project <repo-key> <ulid>` prints it whole. For one project, resume points are
printed in full and no open item is left out. The `--all-projects` board shortens resume points and lists only the
open items that need you. When a resume point has not moved for 30 days or more while the project kept working, a line says so,
and asks you to close it if it is finished.

```text
# project: github.com-acme-acme-api
1 resume point(s) · 2 open item(s), 1 need(s) you · 1 decision(s)

## outlook
# CHARTER: acme-api

- **Goal:** Ship cursor-based pagination across the public API without breaking existing clients.
- **Non-goals:** No offset fallback; no response-shape changes beyond the added cursor field.
- **Risk line:** Never run the backfill against production without a verified dry-run first.

## needs you
- 01K9T4B2XG3M8Q0V5R7N1C6DWE (2026-11-28) [risk:escalate] timezone edge case before the backfill merges

## where we are
- 01K9T4C7HJ2P9S4W6Y8A0E3FZK (2026-11-28) [acme-api-main-7c21e9d4] cursor rework done · next: the backfill script · watch the p99

## carried forward
- 01K9T4BKQ5N7R1T3V9X2Z4B6DG (2026-11-28) drop the legacy /v1/list alias once dashboards migrate

## decisions
- 01K9T4A8M0C2E4G6J8K1N3P5RT (2026-11-28) [api] cursor pagination, not offset; offsets break under deletes

`director show --project github.com-acme-acme-api <ulid>` prints one in full.
```

What is waiting on *you* is an open item with `--risk escalate`; it also counts as a need-you in the banner every new session opens with. When one is yours to decide, make the call in the session, then close the loop:

```bash
director show <ulid>                    # read it in full first: brief and digest lines are capped headlines
director resolve <ulid> "done in #41"   # the ULID from emit/render/open-items/show, and how it ended
```

The reason stays with the item: `director show` prints it, and `director search` finds the item by it. A
close ends every point the item holds, and there is no reopen, so `resolve` prints the whole item back:
anything in it that is not finished becomes an open item of its own. `--to` says where the work went when
it moved, was replaced or was dropped.

The digest shows only what is live, and never notes. To look through everything ever recorded, search:

```bash
director search cursor pagination             # any of the words, best match first
director search --kind decision --area api    # no words: what the filters select, newest first
director search cursor --live                 # leave out what is closed or superseded
```

Each hit carries its current status, so a superseded decision reads `superseded by <ulid>`. Words match
inside longer words too, and the first 6 or more characters of a ULID find the entry and what refers to it.
`--area` matches the whole tag: a decision tagged `internal/api` is not in `--area api`, but the word `api` finds it.
Ten hits are shown unless you pass `--limit`.

For an integration, use `director render --json` to read the live semantic projection
without parsing the text digest. Use `director show --json <ulid>` when the integration
needs one current or historical event and its folded lifecycle, and `director search --json`
to find events by word or filter. All three outputs carry a
top-level `schema_version`; their nested events retain the durable event schema version.

---

## 5. How the model uses Director

You rarely run `emit`/`resolve` by hand; **the session does**, guided by the coordination protocol the
SessionStart hook injects into every managed-repo session (the fuller, readable version of the same guidance
is [`../skills/director/SKILL.md`](../skills/director/SKILL.md)). The protocol teaches two habits no hook can
perform for the model:

- **Continuous boundary-flush**: emit durable state *as work happens* (a `decision` in the turn it's made,
  an `open-item` in the turn a loop is deferred, a `handoff` at each natural boundary: current task, next
  action, hypotheses, and the dead ends already tried), never batched for the end. Transient working state
  survives a compaction only if it was written to the LOG during a turn. An emit rides along with the
  next tool call, its body on stdin as a quoted heredoc, so the habit usually costs a tool call, not a
  turn.
- **Ground Truth**: treat the injected CHARTER + digest as authoritative: build on it, don't re-derive it
  by re-scanning the repo or re-reading the log.

There are exactly four event kinds: `decision`, `open-item` (the home for "documented, not dropped";
`--risk escalate` is the "needs a human" subset: it counts as a need-you in every session's banner and
stays in `brief` until resolved), `handoff`, and `note`. There is no `blocker` kind, and nothing is marked
done: what's done belongs in a handoff body when the work resumes, or in a `note` when it doesn't.

There is no message kind either. When another session must see something, the session writes an
`open-item` in that session's project (an emit lands in the log of the repo it is run from), and
resolving it with a reason is the answer back. A `note` is for what may be read on demand: no digest
shows it.

Three meanings are reserved, and each acts on exactly what it names and nothing else:

- a `handoff` whose `--refs` name positions (handoffs of one workstream) **replaces** exactly those, so a
  position it never named survives instead of being silently overwritten;
- a `note` emitted with `--conclude <handoff-ulid,...>` **concludes** exactly those live handoffs (that is
  how `/director:complete` stops a finished workstream from offering a dead resume point). A note's
  `--refs` may not name a handoff, or an id this log does not hold: `emit` refuses it and writes nothing, so
  cite the ULID in the note's body instead;
- a `decision` emitted with `--supersedes <decision-ulid,...>` **replaces** exactly those active decisions
  (any workstream), dropping them from the digest. Its `--refs` are links and retire nothing: they may not
  name a decision, or an id this log does not hold, so one that still holds is cited by ULID in the body.

A handoff without `--refs` is a **root**: a new position that retires nothing, beside whatever is already
live. Flags go before the body: `emit` refuses its own flags placed after it (any other word there is
body text), a `-` with anything beside it, and `--refs`, `--supersedes`, `--conclude` or `--workstream` given twice. A `--refs` passed with no id
(empty, for example from an unset shell variable) is refused on every event type, exit 2 and nothing
written, with `emit: --refs needs at least one ULID`. An empty `--risk`, `--area`,
`--workstream`, `--supersedes` or `--conclude` is refused too, each with a message of its own. A write whose effect depends
on the log (a handoff with `--refs`, a note with `--refs` or `--conclude`, a decision with `--refs` or `--supersedes`) is
refused, exit 1 and nothing written, when the log cannot be read or holds events from a newer director; to
record it anyway, drop the flag and cite the ULIDs in the body (except a handoff that continues a position, your own
earlier one included, and a decision that replaces another: without the flag the old one stays live beside the new, so fix the read first). `emit` confirms on stderr what it did:
`handoff <ULID>: replaces <ULIDs>` (the positions it named that were live when it was written), or
`handoff <ULID>: replaces nothing live` (it named positions, none of them still live), or
`handoff <ULID>: root` (the last two gain `; N other live position(s) on [<workstream>] stay live`
when there are some), or, for a note with `--conclude`, `concludes <ULIDs>`, or, for a decision with `--supersedes`, one `supersedes <ULID> [<area>] <headline>` line for each; `director render` is the final check. Events written by binaries before v1.24.0 keep their legacy sweep
rules, over schema-1 positions only (see [Upgrading to v1.24.0](../README.md#upgrading-to-v1240)).
Your job is to **review**: read `brief`, answer the escalations, edit CHARTERs to steer, not to relay.

At block boundaries, `/director:handoff` is the one slash command you need (installed by
`director install`), with `/director:complete <workstream>` for a finished workstream:

- **`/director:handoff`** when pausing work you will resume. It first names the line of work (the
  workstream of a position it continued; a short name of its own for new work in a project that runs
  several long-lived lines; otherwise this checkout's default, which needs no flag), then flushes pending
  decisions and open items and emits a self-sufficient handoff: a checkpoint written to your future self,
  so the next block (even weeks later) resumes from the parked handoff instead of re-deriving state. Its
  `--refs` name exactly the positions it replaces, and only the first handoff of new work is a root. It is also the right first
  move when a session has degraded (you keep repeating the same correction): hand off the distilled state,
  then `/clear`, because a fresh session resuming from the checkpoint beats pushing a rotten context
  forward. A finished one-shot task, such as a PR review or an investigation, takes a `note`, never a
  handoff.
- **`/director:complete <workstream>`** closes out a finished workstream. It targets the workstream you
  name, else the one workstream this session worked on, and asks when that is not exactly one. It closes
  the workstream's open loops with your confirmation, then emits one summary note whose `--conclude`
  retires exactly the positions you confirmed, so the digest stops offering a dead resume point. It has
  no fleet step. Nothing auto-resolves; close-out is human-confirmed. The same command closes out a
  *dead sibling*: a worktree that merged and was deleted before anyone ran the close-out. That is a manual
  step, best done right after its PR merges.

A workstream parked between blocks is not a problem to clean up. Dormant is a first-class state: the parked handoff is
what `brief` shows and what the next session starts from.

### Several positions, several workstreams

`director render` can list several positions, under one workstream or under several. Under one name they are parallel sessions that both handed off, or an older one a later handoff left unnamed; Director keeps both, and a later handoff replaces only what it names. If one looks covered by a later one, a session tells you; it never concludes it on its own judgment. Under several names they are separate lines of work. A handoff never retires a position it does not name, so starting your own workstream with `--workstream <name>` beside other sessions is safe. To close a finished line, run `/director:complete <workstream>`.

`/director:handoff` re-reads the live positions just before it writes (the session-start snapshot cannot show a handoff a parallel session wrote mid-session) and reads each position it names in full. A position that lands after the re-read is not named, so it stays live beside the new one.

### Naming a line of work

Most sessions need no name: their events land on the checkout's default workstream. Name a line when the work outlives the session or runs beside other sessions in the same project (a long migration, a review track): pick a short name once (`--workstream backfill`) and put it on every emit of that line, items and decisions included, so its close-out lists them. The first handoff of the line is a root (`--workstream backfill`, no `--refs`); each later checkpoint names its position and the line (`--refs <ULID> --workstream backfill`). Continuing the checkout's default line takes `--refs` only. `emit` refuses a handoff whose `--refs` belong to several workstreams, or to a workstream other than the one it is on, and says which flags fix it.

---

## 6. Troubleshooting

Start with **`director doctor`**: it checks the whole install chain (binary resolution, Claude Code,
Codex, OpenCode (including whether an OpenCode 2 host can load the plugin), Copilot CLI, and Antigravity CLI hooks, shims present, the hub's sandbox write grant, hub writable) and names the broken link, exiting non-zero when coordination
would not fire, or when it finds a log from a newer director or, once the hub holds schema-2
events (or may hold some, when doctor could not read every log), a binary that misreads them (before that, with every log read, such a binary is a warning); it also warns on installed files (shims, commands, skills, the plugin) that differ from the ones this binary carries, which re-running `director install` with the targets you wired fixes, on a `DIRECTOR_DISABLE` left set, on a `director` older than v1.27.0 where Antigravity CLI is wired, when no rule opens the hub to Antigravity CLI's sandbox or one closes it, and when Codex's execpolicy, checked over your user rules dir, allows `director emit`, `director resolve` or `director promote`; and it reports how many recent session starts, and on Antigravity CLI subagent turns, Director stayed out of. The table covers the specifics.

| Symptom | Cause & fix |
|---|---|
| **Hooks don't seem to fire** | Confirm `director install` ran, then run `director doctor`: its `binary` row says which `director` the hooks resolve (`command -v director` can also find one through a relative `PATH` entry, which the hooks skip). Check the shims exist: `ls $DIRECTOR_HOOKS_DIR` (default `~/.claude/director/hooks`). Re-run `director install` after moving/rebuilding the binary. |
| **Coordination silently does nothing** | The shims fail-safe to exit 0 when the binary is missing. Ensure `DIRECTOR_BIN` (or `PATH`, or the `~/.claude/director/bin/director` symlink a re-run of `director install` refreshes) resolves `director`. |
| **Works in the terminal, dead in the desktop app** | Dock/Launchpad launches get the bare launchd `PATH` ([anthropics/claude-code#44649](https://github.com/anthropics/claude-code/issues/44649)), so the shims' `PATH` tier misses. Re-run `director install` (it drops the `~/.claude/director/bin/director` symlink the shims fall back to), or pin the binary explicitly with `DIRECTOR_BIN` via `"env"` in `settings.json`. |
| **State is in the wrong place** | All cross-repo state lives under `DIRECTOR_HUB` (default `~/.director`). If you set it for one command, set it for all: sessions and your CLI must agree. |
| **A sandbox or CI clone gets the digest and the emit guard** | Identity is keyed by the origin URL, so any clone of an adopted repo (a review sandbox, a CI checkout, a dispatched agent's copy) is treated as that project. Export `DIRECTOR_DISABLE=1` where that agent or job is launched: every hook becomes a no-op (no digest, no emit guard, no fleet rows) and the CLI still works. All five integrations share one hook entry point, so all honor it; the variable reaching hooks from the launching shell is confirmed for Claude Code, for a Codex run that Codex starts itself, and for OpenCode 1 (on OpenCode 2 only with `--standalone`, or when set where the shared background server is started, and never on an `opencode run` that may start that service, or it applies to every later session: see "Using OpenCode?"; a shared Codex service passes its own environment, never the client's: see "Using OpenAI Codex?") and for Antigravity CLI (not under a shared `agy server`: see "Using Google Antigravity CLI?"), not yet for Copilot CLI. Director already stays out of subagents and `claude -p` runs by itself; the other unattended runs need this variable from their launcher (see "Sessions Director stays out of" in [`../README.md`](../README.md#sessions-director-stays-out-of)). Don't pin it in `~/.claude/settings.json` `"env"`: that disables Director in every Claude Code session. |
| **A session got no digest, and `director doctor` says Director stayed out of it** | By design: Director injects nothing into a subagent or a Claude Code print-mode run (`claude -p`), and `doctor` counts those starts (on Antigravity CLI, a subagent's turns). To get the injection, resume the session interactively. See "Sessions Director stays out of" in [`../README.md`](../README.md#sessions-director-stays-out-of). |
| **`emit` refused a handoff, a note or a decision** | By design, and nothing was written: read its lines and take the first remedy unless you know a later one fits. The usual cases: a handoff whose `--refs` belong to a workstream other than this checkout's default needs `--workstream <that name>`; a handoff that only started from other positions drops them from `--refs` and cites their ULIDs in the body; a note's `--refs` may not name a handoff (cite it in the body, or `--conclude` it to close it out, if this session wrote it; ask before concluding another session's); each `--conclude` id must be a live handoff; a decision's `--refs` may not name a decision (cite it in the body if it still holds, `--supersedes` it if the new one replaces it whole); each `--supersedes` id must be an active decision; and neither a note's nor a decision's `--refs` may name an id this log does not hold, such as another project's (cite it in the body). See "emit: the model write path" in [`../README.md`](../README.md#emit-the-model-write-path). |
| **A hook seems broken** | Hooks are fail-safe by design: a failure never blocks a session, it logs. Read `$DIRECTOR_HUB/health/hook.log` (one line per outcome, `ok=false` marks failures). |
| **`director _hook ...`** | Internal: invoked by the shims, never run by hand. |
| **`adopt` imported nothing** | By design: the CLI registers only (identity + CHARTER stub). The import path is `/director:adopt` in an agent session: it triages the repo's real open loops and imports only what you confirm. |
| **`install` refused** | Your `~/.claude/settings.json` has a malformed (non-object) `hooks` value. Director won't overwrite data it doesn't understand: fix the file, then re-run. |
| **`install --copilot` or `uninstall --copilot` refused** | `~/.copilot/hooks/director.json` exists and is not fully Director's: either it is a file you wrote, or you added a command of your own (or a `powershell` field) to one of ours. Both verbs rewrite or delete that file whole, so Director refuses rather than destroy your work. Move your commands into another `*.json` in the same directory (Copilot loads them all), or point Director elsewhere with `DIRECTOR_COPILOT_HOOKS_PATH`, then re-run. `director doctor` names the events involved. |
| **`install --antigravity` or `uninstall --antigravity` refused** | `hooks.json` or `plugin.json` in `~/.gemini/config/plugins/director/` is not Director's, cannot be parsed, or holds something you added; or the folder holds other files only; or a symlink stands where Director's skills go. Both verbs rewrite or delete these files whole, so Director refuses rather than destroy your work. Move what the message names, a file or the whole folder (a hook of your own belongs in `~/.gemini/config/hooks.json`), then re-run. |
| **`director` fails in `agy` with `operation not permitted` or `file exists`** | `agy`'s terminal sandbox, on in Auto mode, hides `~/.director` from the commands an agent runs. Add the `write_file` rule shown under "Using Google Antigravity CLI?" in section 1 to `~/.gemini/antigravity-cli/settings.json`. `director doctor` names it too, but the doctor of v1.27.0 and older does not know this check. If the error is about the repository instead (`the git directory of … is not where its files say`, `not inside a git work tree`, or a parent folder that cannot be looked at; `unable to get current working directory`, or `director adopt` asking for a `git init`) while `git status` works there in your own terminal, do not run `git init`. Check whether `agy` was opened in a linked worktree or a subfolder, and see "Where `agy` does not see the whole repository" in the same section. |
| **Director is wired but silent in `agy`** | Run `director doctor`: it warns when the plugin is switched off (`agy plugin enable director` turns it back on) and fails when a hook lost its shape. If both are fine, read `$DIRECTOR_HUB/health/hook.log`: a line `no invocationNum in the payload` means this `agy` release changed what its hooks receive, which needs a Director update. A line `unknown hook event "preinvocation"` means the hooks reach a `director` older than v1.27.0: upgrade or remove it. `director doctor` names each one it finds, but the doctor of v1.27.0 and older does not know this check, and the command runs whichever `director` comes first on your `PATH`. `type -a director` lists them all. |
| **`director doctor` fails `opencode hooks` on OpenCode 2** | OpenCode 2 refuses any plugin that lacks a default export (`export default { id, setup }`), and the plugin file on disk is the OpenCode 1 shape that earlier Director releases installed, so on OpenCode 2 it never loads and Director does not fire in OpenCode sessions (#89). `doctor` runs `opencode --version` to tell, and fails only when a line of its output is a version with major 2 or more and the installed plugin has no `export default` at the start of a line. OpenCode 1 is unaffected. Re-run `director install --opencode`: the plugin this release installs carries both shapes and loads on OpenCode 1 and 2. |

---

## Dogfooding Director on its own repo

To coordinate Director's own development with Director, point the hub at the repo so the LOG and CHARTER are
git-tracked (the repo's `.gitignore` already keeps exactly `projects/*/log.ndjson` and `projects/*/CHARTER.md`
committable, ignoring the volatile `fleet/` and `health/`):

```bash
export DIRECTOR_HUB=$(git rev-parse --show-toplevel)
director adopt          # register only; run /director:adopt in a session for the informed pass
director brief
```

---

See [`../README.md`](../README.md) for the full command reference, the identity model, the hub layout, and
the v1 quality gate.
