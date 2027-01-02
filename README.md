# Director

[![ci](https://github.com/colinsurprenant/director/actions/workflows/ci.yml/badge.svg)](https://github.com/colinsurprenant/director/actions/workflows/ci.yml)
[![release](https://img.shields.io/github/v/release/colinsurprenant/director?display_name=tag)](https://github.com/colinsurprenant/director/releases/latest)
[![license](https://img.shields.io/badge/license-Apache--2.0-blue)](LICENSE)

**Save the work, not the chat.**

One shared log across **Claude Code · Codex · OpenCode · Copilot CLI · Antigravity CLI**: build in one, resume or review in another.

[![A Claude Code session records decisions, open items, and handoffs to an append-only log; a Codex session a day later starts with them injected and appends to the same log.](site/hero.svg)](https://colinsurprenant.github.io/director/)

**[The two-minute tour: colinsurprenant.github.io/director](https://colinsurprenant.github.io/director/)**

The session is long past its best. You keep pushing it anyway, because it holds everything you accumulated on the way here: the decisions, the dead ends, the loose ends, where you were going.

Director removes the fear of losing that context: your agent records the state of the work (decisions, open loops, handoffs) to a small local log as it goes, and every new session starts with the log loaded:

```text
$ claude
  … deep into the pagination rework …
▸ decision   recorded · cursor pagination, not offset; offsets break under deletes
  …
▸ open-item  recorded · timezone edge case before the backfill merges
  … later …
▸ handoff    parked · cursor rework done · next: the backfill script · watch the p99

──────────── session ends ────────────

$ codex
> where were we?
▸ Director: acme-api-main-7c21e9d4 · 1 open-item(s), 1 need-you

## open-items
01KWJ4X2…  open-item  timezone edge case before the backfill merges  [risk:escalate]

## handoffs
01KWJ9RM…  handoff    cursor rework done · next: the backfill script · watch the p99

## decisions
01KWJ4W8…  decision   cursor pagination, not offset; offsets break under deletes
```

*Recorded while it works; loaded when the next one starts.*

**Sessions are disposable. The state of the work isn't.** `/clear` the moment a session degrades. Park a repo, come back whenever. The state of the work lives in the log, not in the chat.

**Concurrent sessions, one ledger.** A builder in Claude Code, a reviewer in Codex, OpenCode, Copilot CLI, or Antigravity CLI, a third session in a parallel worktree: all writing the same log at once, losing nothing (see [One ledger, five harnesses](#one-ledger-five-harnesses)).

Three things it is not:

- **Not your CLAUDE.md.** A good CLAUDE.md already tells every session what the project *is*. Director records what *happened*.
- **Not a memory tool.** Memory answers "what does the agent *know*". Director answers "what is the state of the *work*". Run both; they don't overlap.
- **Not a methodology.** Frameworks checkpoint state at phase boundaries. Director makes a fresh start safe at any moment, in whatever process you already have. No phases, no ceremony.

Under the hood, deliberately boring:

- no daemon
- no database
- no cloud
- one concurrency-safe static binary
- a plain NDJSON log file

Install is one line (macOS / Linux / WSL); it wires Claude Code:

```bash
curl -fsSL https://raw.githubusercontent.com/colinsurprenant/director/main/install.sh | sh
```

Wire Codex instead with `… | sh -s -- --codex`, OpenCode with `--opencode`, GitHub Copilot CLI with `--copilot`, Google Antigravity CLI with `--antigravity`, all five with `--all` (flags combine; see [Install](#install)).

> **Scope:** single-machine for now, single-human by design; multi-machine sync is on the roadmap (see [Status & scope](#status--scope)).
>
> **New here?** [`docs/getting-started.md`](docs/getting-started.md) is the task-oriented first-run guide (install → adopt → first session → brief), plus how the model uses Director and a troubleshooting section. This README is the reference.
>
> **Upgrading from an earlier release?** Read [Upgrading to v1.29.0](#upgrading-to-v1290). From a release before v1.28.1, read [Upgrading to v1.28.1](#upgrading-to-v1281) as well, a security release. From a release before v1.24.0, read [Upgrading to v1.24.0](#upgrading-to-v1240) first: that one changed how a handoff retires positions. **Going back to one?** Start with the way back in the section of the release you have now, and go down from there.

## How it works

**The session boundary is where the state leaks**: a reset, a compaction, a session ending, a week away, a parallel worktree. Director sits at that boundary and makes the reset free, and you don't operate it: it wires into Claude Code, Codex, OpenCode, Copilot CLI, and Antigravity CLI through hooks, the session emits as it works, and that state is injected into the next one as ground truth. It moves you out of the **message bus** seat: the ledger carries the state between sessions, and you go back to **directing the work**. Built around a shared, durable, **append-only event log** per repo:

- Sessions **`emit`** typed events as they work (`decision` · `open-item` · `handoff` · `note`) and **`resolve`** open loops when they truly close.
- The log collapses deterministically into **`render`** (the machine digest) and **`brief`** (the human re-orientation view).
- A SessionStart hook **injects** the CHARTER + digest into every new session as ground truth, so a cold re-entry into a parked repo starts from your handoff instead of from git archaeology.
- The log is **model-agnostic**: the next session can be you tomorrow, you after a compaction, or a stronger model you escalate a stuck problem to, with the tried-and-failed hypotheses traveling along. Escalate with context, not with amnesia.

Back on a project after some days, `director brief` is the way in: what waits on *you* (an open loop marked `escalate`), where each workstream stands and what comes next, the other open loops, and the newest decisions. When several projects are in flight, `director brief --all-projects` is the board to choose from: each project's goal, its live resume points and what waits on you, in a few lines. *One human, many workstreams: which are parked between blocks, and the one loop blocked on a human call.*

Memory tools answer *"what does the agent know?"* Director answers *"what is the state of the work?"*: what was decided and why, which loops were deliberately deferred, and what still needs *you*. Facts accumulate; loops open and close, and nothing in a memory store ever *closes*. That lifecycle is the difference, and so is the delivery: pushed at session start, not recalled by similarity. Run both: they don't overlap.

The LOG (plus the deliberately-edited living docs) is the only system of record; sessions and every rendered view are disposable caches reconstructible from it. Director wires natively into **Claude Code, OpenAI Codex, OpenCode, GitHub Copilot CLI, and Google Antigravity CLI**: same log, same boundary commands, any of them alone or side by side. Harness-level wiring also means model-agnostic: sessions pointed at a compatible third-party endpoint (GLM via z.ai, OpenRouter, a local model) coordinate identically. A single static binary, stdlib-first, one vetted build-time dependency (`github.com/oklog/ulid/v2`). No daemon, no database, no cloud, no telemetry: the binary never opens a network connection, and the log is plain NDJSON.

## One ledger, five harnesses

Any number of sessions, in any mix of harnesses, share the same Director log through an append-only writer that loses nothing under concurrency on a local filesystem. Parallel worktrees see each other's decisions instead of clobbering them; a reviewer in another tool lands its verdict in the same log the builder reads. In practice:

- **Build in one, review from the others.** The setup Director itself is developed with: main work in Claude Code, with Codex and OpenCode (the latter running a non-Anthropic model) as standing reviewers on the same repo. A review session opens on the same injected ground truth the build session wrote (the decisions with their why, the open loops, where the work stopped), and what it finds lands back in the log: an `open-item` for each point the build session must act on, the verdict itself as a `note`. Different vendors, different models, one state of the work.
- **Hit a usage limit mid-task? Switch harnesses, not context.** Open another wired agent on the same repo and it starts from the same digest: what was decided, what is open, where you stopped. The wall costs you the tool, not the thread.
- **The ledger is neutral ground.** The state of the work lives in a plain NDJSON log on your machine, not in any one vendor's session format. Adding, dropping, or mixing agents never strands it.

Wiring is symmetric: `director install --all` (or any combination of `--claude` / `--codex` / `--opencode` / `--copilot` / `--antigravity`) gives every harness the same boundary commands and the same ground-truth injection at the top of every session. Details per agent are under [Install](#install).

## Why Director

The design in four ideas (the full argument, including honest comparisons, is [`docs/why-director.md`](docs/why-director.md)):

- **A portfolio, not a swarm.** Director's concurrency axis is *time and projects*, not just parallel terminals: one human, many workstreams, mostly one active at a time, dormant-between-blocks as a first-class state. Simultaneous sessions share the log too (supported, just not required).
- **The git of coordination.** Fierce about invariants (no open loop silently vanishes, a decision another session needs is durable and visible, history is append-only) and completely agnostic about your process. Not a methodology; it constrains *state*, never the *path*. Nudges, never gates.
- **The durability gradient.** Director owns only the fast layer (coordination in flight); plans and architecture docs own the slower ones. One home per fact; truth flows up, never sideways.
- **Steering is a hat, not a daemon.** No master session: the big picture is a durable projection owned by nobody, and any session wears the steering hat by reading `brief`. If a session dying loses real information, that's a liability, not an architecture.

**How it compares, in one line each** ([full versions](docs/why-director.md#how-it-compares)): compaction compresses the transcript at an arbitrary moment and hopes the right things survive (a rot vector, not a cure) while Director records the work itself, typed facts written when they happen that outlive the session; memory tools answer *"what does the agent know?"* while Director answers *"what is in flight?"*; issue trackers (beads et al.) hold the work items while Director holds **the narrative between tasks**; native multi-session features (Agent Teams) are session-scoped by design while Director is the durable, git-adjacent layer *underneath* them; and versus a markdown file plus discipline, Director adds append-only integrity under concurrent writers, byte-identical verifiable views, `resolve` lifecycle semantics, and push-injection that doesn't depend on the model remembering to read a file.

## Install

One command downloads the right prebuilt binary for your platform (checksum-verified), installs it to `~/.local/bin`, and wires it into Claude Code. Installed and wired, no second step (it tells you if `~/.local/bin` isn't on your `PATH` yet):

```bash
curl -fsSL https://raw.githubusercontent.com/colinsurprenant/director/main/install.sh | sh
```

Wire Codex instead with `… | sh -s -- --codex`, OpenCode with `--opencode`, GitHub Copilot CLI with `--copilot`, Google Antigravity CLI with `--antigravity`, all five agents with `--all` (wire flags combine: `--codex --opencode` wires exactly those two); install the binary only with `… | sh -s -- --no-wire`.

> **On Windows?** Run the one-liner inside [WSL](https://learn.microsoft.com/windows/wsl/) with the Linux binary: everything works there, hooks included. Native Windows is CLI-only for now: the binary is built and CI-tested, and every manual verb (`emit`, `render`, `brief`, `show`, `resolve`, …) works from PowerShell, but the hook shims are bash, so the ambient layer (session-start injection, heartbeats, boundary nudges) is not yet wired natively.

> **One machine for now.** Director's hub lives on the machine you install it on; there is no cross-machine sync yet. Work a repo from two machines (a laptop and a desktop, say) and each keeps its own separate hub: neither sees the other's decisions, open loops, or handoffs. Multi-machine sync is the one distribution mode on the roadmap (see [Status & scope](#status--scope)); until then, drive a given repo's Director state from a single machine.

**Other ways in:** prebuilt binaries for macOS, Linux, and Windows (amd64/arm64) are on the [releases page](https://github.com/colinsurprenant/director/releases) ([`docs/getting-started.md`](docs/getting-started.md) covers install-from-release), `go install github.com/colinsurprenant/director/cmd/director@latest` builds from source (Go 1.25+), or build it yourself:

```bash
go build -o bin/director ./cmd/director
sudo install bin/director /usr/local/bin/director   # or copy it anywhere on PATH
```

Then wire it into your agent. The one-liner already wired Claude Code; the sections below spell out what that does, and how to add Codex, OpenCode, Copilot CLI, and Antigravity CLI. The target flags combine, and naming any of them replaces the Claude Code default: `director install --claude --codex` wires exactly those two, and `director install --all` wires all five in one go. When you **upgrade**, re-run `director install` with every target you wired: it refreshes the hook shims, the boundary commands and the OpenCode plugin, which a release may have changed. The bare one-liner does that for Claude Code only; it takes the same flags for the others (`... | sh -s -- --claude --codex`). Upgrading across v1.24.0 takes more than that (what to do before, and what a rollback costs): see [Upgrading to v1.24.0](#upgrading-to-v1240).

### Wire into Claude Code

```bash
director install
```

`director install` does five things, all idempotent and self-contained:

1. **Writes the hook shims.** The shims are embedded in the binary, so `install` materializes them (executable) into the hooks dir. There is **no manual copy step**.
2. **Merges the hooks into `~/.claude/settings.json`.** Every entry it writes carries a `"_managedBy":"director"` tag, so Director's hooks run **alongside** GSD's and any hand-rolled hooks without clobbering them. Re-running adds nothing; `director uninstall` removes only Director's own entries (tagged, or untagged at its shim paths) **and** the command files it wrote, plus the shims unless another wired agent still uses them. Pass `--settings <path>` to target a project or test settings file.
3. **Materializes the slash commands.** The `/director:adopt`, `/director:complete`, and `/director:handoff` commands (also embedded) are written under `~/.claude/commands/director/`, namespaced so they never clobber a user's own commands.
4. **Grants the hub sandbox write access.** A sandboxed session can write only its working directory and session tmp by default, so the first coordination write would stop on a permission prompt. `install` adds the hub (`~/.director`, or your `DIRECTOR_HUB`) to `sandbox.filesystem.allowWrite` in `settings.json`, leaving any entries you added there untouched.
5. **Links the binary.** A symlink at `~/.claude/director/bin/director` gives the hooks a `director` to run when the agent was started without your shell's `PATH` (see [the binary must be findable](#environment-variables)).

The installed hook commands point at the **shims**, not the binary directly, so rebuilding or relocating `director` never requires rewriting `settings.json` (re-run `install` to refresh the shims to the current binary). If `~/.claude/settings.json` already has a malformed (non-object) `hooks` value, `install` refuses rather than overwrite it.

Confirm the wiring will actually fire with `director doctor`. The shims fail safe (a missing binary exits 0 and coordination silently no-ops), so a broken install is otherwise invisible; `doctor` walks the same binary-resolution ladder the shims walk and reports each link (binary, Claude Code hooks, Codex, OpenCode, Copilot CLI, and Antigravity CLI hooks if present, the hub's sandbox write grant (for Antigravity CLI, a rule you add yourself), hub). It exits non-zero when the install is broken, and warns (without failing) on a partial one, such as a terminal-only install the desktop app would miss, or on a `DIRECTOR_DISABLE` left set. It also warns when an installed shim, command, skill or plugin differs from the copy this binary carries (re-run `director install` with the targets you wired), or when Antigravity CLI is wired and a `director` it finds is too old for its hooks. And it fails when the hub holds events that this `director`, or another one on your `PATH`, is too old to read correctly:

```bash
director doctor
```

### Wire into OpenAI Codex

```bash
director install --codex
```

Codex's hook contract mirrors Claude Code's, so the **same shims serve every command-hook agent** (Claude Code, Codex, Copilot CLI, Antigravity CLI), and no install needs another: `--codex` works standalone on a machine that has never run Claude Code. It merges the three hooks into `~/.codex/hooks.json` (never your `config.toml`) and installs the boundary commands as agent skills under `~/.agents/skills`, invoked as `$director-adopt`, `$director-complete`, `$director-handoff`. Codex asks you to **trust** the three hooks at your next session start (if you dismiss that prompt, run `/hooks` in the session). Details, including what degrades on Codex, in [`docs/getting-started.md`](docs/getting-started.md).

Launch Codex with `codex --add-dir <hub>/projects/<key>` (`<hub>` is `~/.director` by default, or your `DIRECTOR_HUB` value; `<key>` ends the first line of `director render` in the repo; the protocol line Codex receives at session start names the exact path) so emits don't stop on an approval prompt under Codex's default `on-request` approvals: it grants only the project's log dir. Don't add a `director` allow rule to Codex's execpolicy instead: a matched allow runs the command outside the sandbox, so any Codex agent, read-only reviewers included, could write the log. `director doctor` warns when Codex's own check (`codex execpolicy check`), run over your user rules dir (`$CODEX_HOME/rules`, else `~/.codex/rules`), says `director emit`, `director resolve` or `director promote` is allowed; project-level `.codex/rules` and managed policy are not checked.

Everything below uses the Claude Code command names (`/director:adopt` etc.), which Antigravity CLI shares; on Codex and Copilot CLI, read each as its `$director-*` skill twin, and on OpenCode as its flat `/director-*` custom command (`/director-adopt`): same command, same behavior.

### Wire into OpenCode

```bash
director install --opencode
```

OpenCode hooks are in-process plugin calls, not command hooks, so instead of shims the `--opencode` form drops **one self-contained managed plugin** at `~/.config/opencode/plugin/director.js` (a pure file drop: OpenCode loads it with no registration, and no config file of yours is ever merged or modified) plus the boundary commands as custom commands at `~/.config/opencode/command/`, invoked as `/director-adopt`, `/director-complete`, `/director-handoff`. Works standalone; nothing else is required. Ground truth injection (first message of each session on OpenCode 1, the system prompt of every model request on OpenCode 2; re-grounded after a compaction on both), liveness, and close-out work as on Claude Code, apart from [a few liveness details](docs/architecture/06-runtime-view.md#how-liveness-differs-between-harnesses); the Stop emit-guard and the context-fill handoff nudge read CC's transcript format and stay safely inert on OpenCode. Details in [`docs/getting-started.md`](docs/getting-started.md).

**Both OpenCode majors are supported from the one plugin file** (verified live on OpenCode 1.18.3, 1.19.3, and 2.1.0). OpenCode 2 rejects the OpenCode 1 plugin shape and OpenCode 1 rejects the reverse, and both scan the same directory, so the file carries both entry points. If you upgraded OpenCode to 2 with an older Director plugin in place, Director silently stopped firing: re-run `director install --opencode` (`director doctor` flags it). One OpenCode 2 caveat: plugins run inside OpenCode's server, and by default every OpenCode 2 client shares one background server, spawned with the environment of whichever client starts it and keeping that environment until it restarts. `DIRECTOR_DISABLE`, `DIRECTOR_HUB`, `DIRECTOR_BIN`, and `DIRECTOR_FLUSH_NUDGE_EVERY` are read from that server's environment, so the hazard runs both ways: a value exported in one terminal does not reach a session served by an already-running service, and a `DIRECTOR_DISABLE=1` or `DIRECTOR_HUB=...` on the `opencode run` that happens to start the service applies silently to every later session on the machine, which `director doctor` cannot see. On OpenCode 2, **pair any per-run `DIRECTOR_DISABLE` or `DIRECTOR_HUB` with `--standalone`** (`opencode run --standalone`, a private server that inherits your environment), or set it deliberately where the service is started.

### Wire into GitHub Copilot CLI

```bash
director install --copilot
```

Copilot CLI speaks Claude Code's hook dialect once the events are registered under their PascalCase names, so the **same shims serve it too**, and it needs no other install: `--copilot` works standalone. It drops **one Director-owned hooks file** at `~/.copilot/hooks/director.json` registering the four events (Copilot loads every JSON file in that directory, so no config file of yours is ever merged or modified, and there is **no trust step**: the hooks are live at the next session start). The boundary commands are the same agent skills the Codex install writes under `~/.agents/skills`, invoked as `$director-adopt`, `$director-complete`, `$director-handoff`, and Copilot discovers that directory natively: installing either target provides them, and uninstalling one spares them while the other remains. Ground truth injection, liveness, and close-out work as on Claude Code, session-end row reaping included, apart from [a few liveness details](docs/architecture/06-runtime-view.md#how-liveness-differs-between-harnesses); the Stop emit-guard and the context-fill handoff nudge read CC's transcript format and stay safely inert. Details in [`docs/getting-started.md`](docs/getting-started.md).

### Wire into Google Antigravity CLI

```bash
director install --antigravity
```

For the Antigravity CLI (`agy`), 1.6.4 or newer. It writes **one plugin folder that belongs to Director**, `~/.gemini/config/plugins/director/`: the hook wiring, which goes through the **same shims**, and the boundary commands as skills under the names they have in Claude Code (`/director:adopt`, `/director:complete`, `/director:handoff`). `agy` finds the folder by itself, and no config file of yours is ever merged or modified. `--antigravity` works standalone, and `agy plugin disable director` switches it off without an uninstall. Ground truth arrives before the first model call of a conversation, and again after a compaction, after a move to another checkout, and when you come back after more than 4 silent hours. **One gap to know about:** `agy` compacts between Director's hook and the model call, so the first answer after a compaction can be written without the ground truth; it is back with the next model call. **One rule to add yourself:** in Auto mode, the default on personal accounts, `agy` runs an agent's commands in a sandbox that hides `~/.director`, so `director` fails there until `~/.gemini/antigravity-cli/settings.json` allows it; `director doctor` names the rule, except in v1.27.0 and older, which do not check for it. The Stop emit-guard and both nudges are off there, and the few liveness differences are [listed here](docs/architecture/06-runtime-view.md#how-liveness-differs-between-harnesses). Tested on macOS. Details in [`docs/getting-started.md`](docs/getting-started.md).

### Environment variables

Install paths and runtime knobs, common to every agent unless a default says otherwise:

| Variable | Default | Selects |
|---|---|---|
| `DIRECTOR_SETTINGS_PATH` | `~/.claude/settings.json` | the Claude Code settings file `install` merges into (also the probe that decides whether an uninstall may reclaim the shared shims) |
| `DIRECTOR_HOOKS_DIR` | `~/.claude/director/hooks` | where `install` writes the shims and the settings entries point; override to relocate them |
| `DIRECTOR_COMMANDS_DIR` | `~/.claude/commands/director` | where `install` writes the `/director:*` slash commands |
| `DIRECTOR_CODEX_HOOKS_PATH` | `~/.codex/hooks.json` | the Codex hooks file `install --codex` merges into |
| `DIRECTOR_CODEX_SKILLS_DIR` | `~/.agents/skills` | where `install --codex` **and** `install --copilot` write the `$director-*` agent skills. One shared surface: both agents read this directory, either install provides it, and uninstalling one leaves it alone while the other remains |
| `DIRECTOR_OPENCODE_PLUGIN_PATH` | `~/.config/opencode/plugin/director.js` | the managed plugin file `install --opencode` drops |
| `DIRECTOR_OPENCODE_COMMANDS_DIR` | `~/.config/opencode/command` | where `install --opencode` writes the `/director-*` custom commands |
| `DIRECTOR_COPILOT_HOOKS_PATH` | `~/.copilot/hooks/director.json` | the Director-owned hooks file `install --copilot` writes (Copilot CLI loads every JSON file in that directory) |
| `DIRECTOR_ANTIGRAVITY_HOOKS_PATH` | `~/.gemini/config/plugins/director/hooks.json` | the `hooks.json` of the plugin folder `install --antigravity` writes; the folder's other files go beside it. Meant for tests: `agy` loads plugins from its own folders only, so `install` and `director doctor` say so for any other path |
| `DIRECTOR_HOOK_AGENT` | (unset) | which agent a hook is running under. **Not a knob to set:** `install --copilot` writes `DIRECTOR_HOOK_AGENT=copilot` into each hook command it registers, because Copilot's payloads carry nothing that identifies them (no transcript path), and Copilot needs a different output shape than Claude Code; `install --antigravity` writes `DIRECTOR_HOOK_AGENT=antigravity`, because its payloads and answers both have a shape of their own. Exporting it globally in your shell mis-flavors the other harnesses' hooks, since this value outranks payload detection: leave it to the installer. `director doctor` fails the Copilot or Antigravity row if the prefix goes missing, which is otherwise a silent loss of ground-truth injection |
| `DIRECTOR_HUB` | `~/.director` | the central hub that holds all cross-repo coordination state |
| `DIRECTOR_BIN` | (PATH) | which `director` binary the shims invoke (defaults to `director` on `PATH`, absolute entries only, then the symlink `install` drops next to the shims at `<hooks dir>/../bin/director`, `~/.claude/director/bin/director` by default) |
| `DIRECTOR_DISABLE` | (unset) | `1` or `true` turns every hook into a no-op: no digest injection, no emit guard, no fleet rows, nothing written to the hub. Use it for throwaway clones of an adopted repo (review sandboxes, CI checkouts, dispatched agents): identity is keyed by the origin URL, so they are otherwise treated as the project. Hooks only: the CLI keeps working. `director doctor` warns when it is set, including when it is pinned in `~/.claude/settings.json` `"env"`, which disables Director in every Claude Code session. Never set it on a run that can start a shared OpenCode 2, Codex or Antigravity (`agy server`) service: each runs its hooks in its own environment and passes the value to every session it serves. Launchers set it for the unattended runs Director does not recognize: see [Sessions Director stays out of](#sessions-director-stays-out-of) |
| `DIRECTOR_FLUSH_NUDGE_EVERY` | (unset) | an opt-in reminder to record what is not recorded yet (not on Antigravity CLI, where a hook cannot add text after a tool call): with a whole number `N`, every `N`th tool call of a session adds a line asking it to emit its decisions and open loops (a call that carries the handoff nudge instead is not counted); unset, `0` or anything else disables it |
| `DIRECTOR_HANDOFF_NUDGE_TOKENS` | (unset) | the context-fill handoff nudge (Claude Code-only for now): an absolute token threshold at which sessions are nudged toward `/director:handoff`; unset or `0` disables it. Fires once per crossing and re-arms only after context falls below half the threshold (a compaction or a context clear) |

> **The binary must be findable.** With `DIRECTOR_BIN` set, the shims use it and nothing else; a stale value exits 0 without ever trying the other tiers. Unset, they fall back to `director` on `PATH`, then to the symlink `install` drops next to them at `<hooks dir>/../bin/director` (`~/.claude/director/bin/director` by default; a `DIRECTOR_HOOKS_DIR` override moves it too). This `PATH` lookup skips relative and empty entries: hooks fire inside whatever repository a session opens, and such an entry would find the repository's own `./director` (Antigravity CLI fires them inside the plugin's folder instead; the lookup is the same). A `DIRECTOR_BIN` is used as you set it, so make it an absolute path. A miss exits 0 (fail-safe) and coordination silently no-ops. The symlink tier covers the Claude Code **desktop app**, whose Dock/Launchpad launches get the bare launchd `PATH` ([anthropics/claude-code#44649](https://github.com/anthropics/claude-code/issues/44649)). To pin a specific binary explicitly, set `DIRECTOR_BIN` via `"env"` in `~/.claude/settings.json`. `director doctor` flags a stale `DIRECTOR_BIN` that resolves to nothing, the failure mode that silently disables the fallback tiers.

## Upgrading to v1.29.0

Director keeps the two small files that say which project a checkout belongs to in its git dir now, and no longer in `.director/` in the work tree. What a repository ships cannot reach them there, as long as git's own protection of `.git` is on. On macOS and Linux a tool call no longer starts git once the identity is saved, so the hook that runs on each one takes about a tenth of the time. On Windows, as root, and in another user's repository, git is still asked once per call.

`director brief` covers the project you are in now, short enough to read in one sitting. It used to print every live entry of every project, in full.

From v1.28.1 there is nothing to prepare: replace the binary, and each checkout moves over by itself the next time Director runs in it. Steps 2 to 5 are for the cases they name. The log format and the installed files do not change, and running sessions can go on.

Where the git dir cannot be written, as in some sandboxes, a checkout does not move over, and commands that need its identity say so on stderr. Without an old `.director/` in it, they work out each time what is not saved: the project from the remote, the workstream from the branch. Run `director render` there once outside the sandbox: that saves the identity.

1. **Upgrade every `director` binary** a hook or shell can reach. An older one still works beside it, but writes `.director/` again. In a new worktree it can store a key there that is not the one of the repository, and then this release stops in that worktree until you have chosen (step 2).
2. **If a session says that Director needs you in a checkout,** run `director render` there. Usually the key stored in it is not one Director can explain: the repository was renamed on its server, its folder was moved or is mounted at another path, as in a container, the key was set by hand or comes from an address an older release read in another way, or two worktrees hold different ones. The notes for v1.28.1 said to leave such keys alone, and the key still counts once you have confirmed it: [When Director refuses a checkout](#when-director-refuses-a-checkout) has the steps.
3. **If you had committed `.director/`,** Director ignores the committed files. Where the key in them is not the one it finds itself, the project looks empty: its log is still in the hub, and the same section says how to choose the key.
4. **If you wired Codex, run `director doctor`.** If you installed with `DIRECTOR_HOOKS_DIR` or `DIRECTOR_CODEX_HOOKS_PATH` set, set the same for every command in this step. If its `codex hooks` line passes, this step is done. Doctor checks all three of Director's entries in `~/.codex/hooks.json` now, where one was enough before, so it can fail on a file that was edited by hand, or wired while `DIRECTOR_HOOKS_DIR` had another value. Where the line fails or is missing:
   - Open the file, and correct it first if it is not valid JSON.
   - Under `SessionStart`, `PostToolUse` and `Stop`, delete every command of Director's, or a hook can run twice after the repair. They are marked `"_managedBy": "director"`. Without that mark, they run `director _hook` or a script in Director's hooks folder (`~/.claude/director/hooks/`, or the one you had set). Leave the commands of others.
   - Run `director install --codex`. Codex asks you to trust the hooks when its next session starts, and skips them until you do. If you miss the question, run `/hooks` there.
5. **Check your scripts that call `director`:**
   - **`director brief` without a flag covers one project,** and outside a git repository it exits 1. `director brief --all-projects` is a short board of every project, with its key, and `--project <repo-key>` prints one from anywhere. Nothing prints every project in full at once any more.
   - **The brief of one project is no longer the full text.** Only its resume points are whole. Open items and decisions are cut to a headline, and only the ten newest decisions are listed, newest first, where the oldest came first. A line starts with `- ` and the ULID, and the date and other tags stand before the text. A line of counts stands under the project's name, and what waits on you has its own section, `needs you`. For the full text read `director render --json --project <repo-key>`, or one entry with `director show --project <repo-key> <ulid>`.
   - **Exit 1 in place of 0:** `render`, `brief` and `search` on a `--project` key that no project has, where they printed an empty project, and `brief` on a hub that is a link to nothing, where it said that there are no projects.
   - **The first line of `director show`** says `[status:closed]` for a closed item, where it said `[status:open]`. `show --json` is unchanged.
   - **`.director/repo-key` and `.director/workstream-id`** are not written any more. With `GIT_DIR` and `GIT_COMMON_DIR` unset, read `$(git rev-parse --git-common-dir)/director/repo-key` and `$(git rev-parse --git-dir)/director/workstream-id`.
   - **`GIT_DIR` and `GIT_WORK_TREE` no longer choose the checkout.** Director goes by the folder it runs in and does not warn, so an event can land in another project: `cd` into the checkout first. It also ignores `GIT_DISCOVERY_ACROSS_FILESYSTEM`, so on macOS and Linux it does not find the repository from below a mount point inside it.

A new worktree now belongs to the project of its repository. Before, one made after the repository got its first remote could start a project of its own. In a repository made with `--separate-git-dir`, run Director in the main checkout first, or that can still happen.

**Leave the old `.director/` folders where they are.** Director reads each one once, the next time it runs in that checkout, and v1.28.1 needs them if you go back. A folder you delete before that takes the checkout's stored key and workstream with it, and the project can look empty. Once Director has saved an identity of its own for every checkout of a repository (a `director/workstream-id` in the git dir of each), they have no use but the way back. Where it says that the identity is not saved, or that it needs you, it still reads the old ones. `~/.director` is not one of them: it is your hub.

**To go back to v1.28.1,** reinstall that binary and undo what step 5 had you change in your scripts: it refuses `--all-projects` and prints the old forms. It reads the old folders. In a checkout first used since the upgrade, or one you moved to another project, the folder has no key, and v1.28.1 works the identity out again, which can give another name where the branch changed or a remote was added. To keep the identity, run this first, at the top of each such checkout. It copies nothing where a file that is there already differs:

```bash
unset GIT_DIR GIT_WORK_TREE GIT_COMMON_DIR GIT_INDEX_FILE
key="$(git rev-parse --git-common-dir)/director/repo-key"
id="$(git rev-parse --git-dir)/director/workstream-id"
if [ -L .director ] || [ -L .director/repo-key ] || [ -L .director/workstream-id ]; then
  echo "nothing copied: .director, or a file in it, is a link"
elif [ -e .director/.git ] || [ -L .director/.git ]; then
  echo "nothing copied: .director is a git checkout of its own, so v1.28.1 does nothing here"
elif ! shipped="$(git -c core.fsmonitor= --icase-pathspecs ls-files -- .director)"; then
  echo "nothing copied: git cannot say whether the repository ships a .director"
elif [ -n "$shipped" ]; then
  echo "nothing copied: the repository ships a .director, so v1.28.1 does nothing here"
elif ! [ -s "$key" ] || ! [ -s "$id" ]; then
  echo "nothing copied: no identity is saved in the git dir of this checkout"
elif [ -s .director/repo-key ] && ! cmp "$key" .director/repo-key; then
  echo "nothing copied: v1.28.1 would use another key"
elif [ -s .director/workstream-id ] && ! cmp "$id" .director/workstream-id; then
  echo "nothing copied: v1.28.1 would use another workstream"
else
  mkdir -p .director && cp "$key" .director/repo-key && cp "$id" .director/workstream-id &&
    echo "ready for v1.28.1" || echo "not ready: a file could not be copied"
fi
```

Where it finds a link, look at it first: v1.28.1 uses a `.director` that is a link, and refuses a file in it that is one. Where it says that v1.28.1 would use another key or workstream, that is the one in `.director/`: copy the one in the git dir over it if you want that one, and run this again.

Once v1.28.1 is back, run `director render` in each checkout where this copied the files, before your next `git add` there. That hides the folder from git. If it holds a `.gitignore` of your own, add a line with `*` to that file.

**To go back further,** do the same first, then go on with the way back in [Upgrading to v1.28.1](#upgrading-to-v1281).

**Coming from an older release,** read [Upgrading to v1.28.1](#upgrading-to-v1281) and what it points to as well.

## Upgrading to v1.28.1

**Going straight to v1.29.0 or later?** Then skip step 2 and what this section says about stored keys and rare addresses: [Upgrading to v1.29.0](#upgrading-to-v1290) replaces them. What it does not notice either is a key that comes from an [address made to pass for another](#when-director-refuses-a-checkout): look at `git remote -v` in a checkout whose address someone gave you.

**This is a security fix. Upgrade soon if you ever run an agent in a repository, or on a pull request, that someone else wrote.** Every earlier release trusts the `.director/` folder it finds in a checkout, and a repository can ship one. With it, a repository could:

- load the state of another of your projects, or text of its own, into your agent's session as Director's ground truth
- have `director render`, which `/director:handoff` runs, replace a `.json` file outside the hub, such as `~/.claude/settings.json`
- have Director create a file outside the checkout, or put the content of a private file into the session

In v1.23.0 and older, `director status` and the session start could also have run a command that such a repository chose. That was found by reading the code and not reproduced.

**Coming from a release before v1.28.0,** read [Upgrading to v1.28.0](#upgrading-to-v1280) too, and follow its steps with the v1.28.1 binary.

From v1.28.0:

1. **Upgrade every `director` binary** a hook or shell can reach. The log format and the installed files do not change. Running sessions can go on, except one you started in a checkout you do not trust: end it, since it may have read planted state.
2. **Look for repositories where you committed `.director/`:** at the top of a repository, `git -c core.fsmonitor= --icase-pathspecs ls-files -- .director` prints something. Director now does nothing in such a checkout until the folder is no longer tracked. [When Director refuses a checkout](https://github.com/colinsurprenant/director/blob/v1.28.1/README.md#when-director-refuses-a-checkout), in the README of that release, says how to do that without losing sight of the project's log.
3. **If Director does nothing in some checkout after the upgrade,** run `director render` there. It says why.

**To see whether a repository has tried this,** look at `.director/repo-key` in every checkout that held someone else's code, your own clone with a stranger's pull request included, and in the checkouts next to it. Each should name its own project. An older release may have stored a wrong one, and this release does not notice that. An older name of the same repository, the name of its upstream and one you set by hand are fine: leave those. One that starts with `path-` is fine if the rest spells the folder of this repository, now or earlier. If it names another project and the command of step 2 prints something there, follow [When Director refuses a checkout](https://github.com/colinsurprenant/director/blob/v1.28.1/README.md#when-director-refuses-a-checkout) in the README of v1.28.1. If it prints nothing:

- **`.director` is a link** (`ls -ld .director`): delete the link and nothing behind it. The file belongs to the other checkout.
- **It is a folder:** write the key down, then delete the file, and Director derives it again. Look at `git remote -v` first: from an [address made to pass for another](https://github.com/colinsurprenant/director/blob/v1.28.1/README.md#when-director-refuses-a-checkout) it derives the same wrong one, so do not start an agent there. What sessions in this checkout recorded so far stays in the hub, in `projects/<the key you wrote down>/`, in one log with the other project's.

The command of step 2 shows whether the branch or pull request you are on ships the folder. If `~/.claude/settings.json` holds a `repo_key` and event counts instead of your settings, restore it from a backup.

**Some rare remote addresses now give another key:** those with an `@` in the path, the user name or the password, with a port and then a `?` or `#`, or with a second address inside. A checkout you already have keeps the key it stored. If a new clone or worktree of a repository you trust starts out empty, and the key in the old checkout names that project, copy `.director/repo-key` from there.

A few cases stay open in this release. The same section [lists them](https://github.com/colinsurprenant/director/blob/v1.28.1/README.md#when-director-refuses-a-checkout).

**To go back to v1.28.0,** reinstall that binary. It trusts the folder again. For an older release, go on with the way back in [Upgrading to v1.28.0](#upgrading-to-v1280).

## Upgrading to v1.28.0

**Coming from a release before v1.24.0,** all of [Upgrading to v1.24.0](#upgrading-to-v1240) applies to you. Start with what it asks for **before** you upgrade: once the new binary has written an event, it is too late for the copy that makes a rollback exact.

**Coming from any release before v1.27.0,** read [Upgrading to v1.27.0](#upgrading-to-v1270) too, and follow its steps with the v1.28.0 binary. Its step 3 is about `--all`, which covers a fifth agent since then. It also says what releases before v1.26.0 need. Where it says that replacing the binary is enough, step 2 below still applies: v1.28.0 changed an installed file.

From v1.27.0 there is nothing to prepare. The log format does not change, the two versions read each other's events, and running sessions can go on.

1. **Upgrade every `director` binary** a hook or shell can reach.
2. **Run `director install` again with every target you wired.** It refreshes `/director:handoff` (`$director-handoff` in Codex and Copilot CLI, `/director-handoff` in OpenCode), the only installed file that changed. Until you do, the old text keeps working and `director doctor` reports it as a stale copy. The one-line installer replaces the binary it installed and does this step too, if you give it the same targets. Its `--all` now includes Antigravity CLI: name your targets to leave that out.
3. **If you wired Antigravity CLI, run `director doctor`.** It has two new warnings for it:
   - `antigravity sandbox access`: in Auto mode, the default on personal accounts, `agy` runs an agent's commands in a sandbox that hides the hub (`~/.director`), so `director` fails there. The warning names the rule to add to `~/.gemini/antigravity-cli/settings.json`, and any `deny` rule there that blocks it. It stays until both are settled. `install` does not add the rule, because it also lets `agy`'s file tools edit the hub without asking you. The rule is not always enough: a linked git worktree needs a second one, from a subfolder of a repository you have to open `agy` at the root instead, and a project folder in the hub that links to a place outside it is not covered. The first two, and when you can ignore the warning, are in [Using Google Antigravity CLI?](docs/getting-started.md#using-google-antigravity-cli).
   - `binaries`: it names every `director` older than v1.27.0 that it finds. An `agy` session whose hooks reach one gets no ground truth. Upgrade or remove it. This is a warning too, except that one older than v1.24.0 can make doctor fail, as before.
4. **Check your scripts that call `director search`.** A blank word, usually an unset shell variable in quotes, is now always refused with exit 2. v1.27.0 ignored it when there was another word or a filter.

**To go back to v1.27.0,** reinstall that binary and run its `director install` with the same targets. The rule you added for Antigravity CLI can stay: v1.27.0 needs it as much. For an older release, go on with the way back in [Upgrading to v1.27.0](#upgrading-to-v1270). Whenever you run `director uninstall --antigravity`, remove the rules you added for it by hand: `uninstall` leaves them in `agy`'s settings.

## Upgrading to v1.27.0

**If you use `--all`, with `director install`, `director uninstall` or the one-line installer,** read step 3 before you run it, here or in a section below: it now covers a fifth agent.

**Coming from a release before v1.24.0,** all of [Upgrading to v1.24.0](#upgrading-to-v1240) applies to you. Start with what it asks for **before** you upgrade: once the new binary has written an event, it is too late for the copy that makes a rollback exact.

**Coming from any release before v1.26.0,** follow steps 1 to 4 of [Upgrading to v1.26.0](#upgrading-to-v1260), with the v1.27.0 binary. That section says what releases before v1.25.0 need on top.

From v1.26.0, replacing the binary is the whole upgrade, unless you want Antigravity CLI. The log format does not change, and the two versions read each other's events. The hooks, commands and skills of the other four agents are those of v1.26.0, so there is nothing to refresh, and running sessions can go on.

1. **Upgrade every `director` binary** a hook or shell can reach. Do this before you wire Antigravity CLI: its hooks use an event that v1.26.0 does not know. When they reach an older `director`, the session gets no ground truth, and the `doctor` of v1.27.0 and older does not report it: that of v1.27.0 says the hooks are wired, an older one does not mention them.
2. **To add Antigravity CLI,** run `director install --antigravity`: see [Wire into Google Antigravity CLI](#wire-into-google-antigravity-cli). Then check it in `agy` itself: a new conversation in an adopted repo opens with the `▸ Director:` line.
3. **Check where you use `director install --all`,** or `--all` with the one-line installer. It now wires five agents, so it also creates `~/.gemini/config/plugins/director/`, even on a machine without `agy`. If a folder of that name is already there and is not Director's, `install` leaves it alone, wires the other four and exits 1. `director uninstall --all` covers the same five, and also exits 1 over such a folder once the other four are removed. To leave Antigravity CLI out, name the targets you want instead.

**To go back to v1.26.0 or older,** first run `director uninstall --antigravity` with v1.27.0 or newer if you wired Antigravity CLI (`--all` does). For v1.26.0, reinstall the old binary. From v1.27.0 you are then done: the other four agents need nothing. From v1.28.0 or newer, also run v1.26.0's `director install` with the targets you wired, without `--antigravity`, to bring back its `/director:handoff`. (With the one-line installer, pass `--version v1.26.0 --no-wire`: without `--no-wire` it wires Claude Code, and its `--all` includes a fifth agent, which the old binary refuses.) For an older release, go on with the way back in the sections below, and undo in your own scripts what step 4 of [Upgrading to v1.26.0](#upgrading-to-v1260) had you change: v1.25.0 refuses a `resolve` with a reason. No older release can remove that plugin: v1.26.0 does not know the flag, its `uninstall --all` deletes two of the three scripts the plugin calls and leaves the plugin itself, and its `doctor` does not mention it. If an old binary is already back, delete `~/.gemini/config/plugins/director/` by hand, after moving out anything you added to it.

## Upgrading to v1.26.0

**Coming from a release before v1.24.0,** start with [Upgrading to v1.24.0](#upgrading-to-v1240), and do what it asks for **before** you upgrade: once the new binary has written an event, it is too late for the copy that makes a rollback exact.

**Coming from any release before v1.25.0,** steps 3 to 5 of [Upgrading to v1.25.0](#upgrading-to-v1250) apply to you as well: OpenCode has to be restarted, and v1.25.0 changed how a decision is replaced and removed four commands.

From v1.25.0 there is nothing to prepare. The log format does not change, and the two versions read each other's events.

1. **Upgrade every `director` binary** a hook or shell can reach. Do this first: if a harness loads `skills/director/SKILL.md` or the commands straight from a checkout, the new texts teach a form of `resolve` that v1.25.0 refuses.
2. **Run `director install` again with every target you wired.** It refreshes the boundary commands, which changed. The hook shims and the OpenCode plugin are those of v1.25.0.
3. **Restart or `/clear` running sessions.** They hold the old protocol text, which closes an item with `director resolve <ulid>` alone. The new binary refuses that, writes nothing and says what to add.
4. **Update anything of yours that calls these.** Each is refused with exit 2, and nothing is written:
   - `director resolve <ulid>` without a reason. Add it on stdin (`director resolve <ulid> -`) or as an argument: how the item ended, and where. A close also prints the whole item to stderr now, so a script that wants the ULID must read stdout alone. [ADR 0007](docs/adr/0007-a-close-says-how-the-item-ended.md) explains why.
   - `director emit --to`. To reach another session, emit an `open-item` from its project's repo. To reach the human, add `--risk escalate`. (After a plain body argument, a leftover `--to` is not refused: it becomes part of the body.)
   - `director emit` with a standalone `-` beside other body words, such as an unquoted `emit --type note - foo`. A `-` means the body is on stdin.
   - An empty value, usually an unset shell variable: `--risk` and `--area` on `emit`, `--project` on `show`, `render` and `brief`, `--settings` on `install` and `uninstall`, and the directory of `adopt`. Each was read as if it had not been given. Quote your variables (`"$A"`): an unquoted empty one disappears, and the next word takes its place.
   - `install` and `uninstall` with a word that is not a flag (`uninstall codex` for `uninstall --codex`), or with every target switched off (`--codex=false`). v1.25.0 ignored such a word and every flag after it, and with no target left it acted on Claude Code.

**To go back to v1.25.0,** return any checkout a harness loads the skill or the commands from, then reinstall that binary and run its `director install` with the same targets, and restart or `/clear` running sessions: they hold the new `resolve` form, which v1.25.0 refuses. v1.25.0 reads an item closed with a reason as closed, and does not show the reason with it.

## Upgrading to v1.25.0

**Coming from a release before v1.24.0,** start with [Upgrading to v1.24.0](#upgrading-to-v1240), and do what it asks for **before** you upgrade: once the new binary has written an event, it is too late for the copy that makes a rollback exact.

From v1.24.0 there is nothing to prepare. The log format does not change, and the two versions read each other's events.

1. **Upgrade every `director` binary** a hook or shell can reach. Do this first: if a harness loads `skills/director/SKILL.md` or the commands straight from a checkout, the new texts teach `director search` and `--supersedes`, which v1.24.0 refuses. `director doctor` does not name a leftover v1.24.0 binary, since it reads the log correctly.
2. **Run `director install` again with every target you wired.** The hooks now skip relative and empty `PATH` entries, so a repository cannot supply its own `./director`. That fix lives in the installed shims and in the OpenCode plugin, so it takes effect only then.
3. **Restart or `/clear` running sessions.** They hold the old protocol text. Restart OpenCode itself, and on OpenCode 2 its background server: it loads the plugin when it starts, so until then it can keep running the old one.
4. **Update anything of yours that replaces a decision through `--refs`.** `director emit --type decision --supersedes <ulid,...>` is now the way to replace one. A decision's `--refs` are links: one that names a decision, or an id the log does not hold, is refused with exit 2 and nothing is written. Decisions that a link retired in the past stay retired: emit them again if they still hold. The reasons are in [ADR 0006](docs/adr/0006-a-decision-is-superseded-explicitly.md).
5. **Replace `director status` with `director brief`** (from v1.29.0 on: `director brief --all-projects`, a short board of every project) in your own scripts and notes, and drop `director register`, `heartbeat` and `done`, which already did nothing. All four are now unknown commands (exit 2). A close-out command installed before v1.24.0 still calls `director status` and `director done`: step 2 replaces it.

**To go back to v1.24.0,** return any checkout a harness loads the skill or the commands from, then reinstall that binary and run its `director install` with the same targets. The texts have to go back too: those of v1.25.0 teach `director search` and `--supersedes`, which v1.24.0 refuses.

## Upgrading to v1.24.0

v1.24.0 is a minor release that changes write semantics, so an older `director` binary misreads what this one writes. What changes:

- A handoff retires exactly the positions its `--refs` name. A handoff without `--refs` is a **root**: it retires nothing and lands beside any live positions. A note's `--conclude` retires exactly the handoffs it names ([emit](#emit-the-model-write-path)).
- `--workstream <name>` names a line of work on any emit. Continuing a named line takes `--refs` and `--workstream <name>`.
- `emit` refuses foreign, spanning and handoff-less `--refs` on a handoff, a note `--refs` to an id the log does not hold, and a `--refs` holding no id on any event (exit 2; it used to exit 0). Nothing is written when it refuses.
- `register`, `heartbeat` and `done` became stubs that do nothing, and `status` an alias of `brief`. v1.25.0 removes all four.
- Director now stays out of subagents and `claude -p` runs, except that on Claude Code and Codex a subagent's tool calls still mark the parent session as active ([Sessions Director stays out of](#sessions-director-stays-out-of)).

**Before you upgrade,** do three things. They are what makes a rollback exact:

- **Checkpoint and close every running session.** One `director` binary serves every hook of every session, so the first event any session writes after the upgrade is a schema-2 event.
- **Keep a copy of the old binary.**
- **Copy the hub's `projects/` directory aside.** A restore puts back `projects/` only, never the whole hub directory: other things may live beside it.

Then:

1. **Upgrade every `director` binary** a hook or shell can reach. `director doctor` names each one that is older than v1.24.0 or whose version it cannot tell (a binary reached through a relative or empty PATH entry is named but not run). Do this first: if a harness loads `skills/director/SKILL.md` or the commands straight from a checkout (a symlink into a clone), the new texts arrive when that checkout moves to the new release, and they are true only with the new binary.
2. **Run `director install` again with the targets you wired** (`--all` only if you wired every harness: it wires all of them). It refreshes commands, skills, the OpenCode plugin and the shims.
3. **Restart or `/clear` running sessions.** They hold the old protocol text. Until then, their handoffs through the new binary are either exact replacements, or roots that retire nothing, or refusals that write nothing. Never a sweep of a schema-2 position.
   - **A close-out run from an old copy of the close-out command** (step 2 not done yet, or a session that loaded the old text) concludes only the position it names, and the old text names the newest one. Under the old rules that also retired every older position of the workstream; under the new rules the older ones stay live. Nothing is lost: the old text's own check that the target shows no resume point then stops and asks. Run step 2 and close out again with the new command.
4. **Update anything else that restates the old rules.** Skills, memory files and instruction files of your own (or of tools you run on top of Director) may still say that a handoff without `--refs` retires every older position, or that a conclusion retires everything older. A session that reads that will keep avoiding handoffs beside other sessions. Search for those phrases and fix them.
5. **Run `director doctor`:** binaries, stale copies, recent late schema-1 writes, newer-schema events, and the count of session starts (on Antigravity CLI, subagent turns) Director stayed out of.
6. **Existing positions stay correct.** Stacked positions on a checkout default keep working: each session continues its own with `--refs`, which retires exactly that one.
   - Naming lines is optional and happens at a session's next checkpoint. Choose the name first, emit the handoff as a root with `--workstream <name>` (the body carries the whole position), then, for a position this session wrote, `director emit --type note --workstream <name> --conclude <old ULID> -` (ask the human before concluding another session's).
   - Do this only after that line's other running sessions have checkpointed.
7. **Old or finished lines:** close them with `/director:complete <workstream>`. The note is tagged with that workstream.
   - Run `director open-items --all` once. Close tags you recognize that never held a handoff with the same command (an item-only close-out).

Two more things to know before you start, in the next two sections: what an older binary does with the new events, and what a rollback costs.

### What an old binary sees

An older director reads schema-2 events without checking them and folds them by its own rules: a schema-2 handoff with no refs looks like a sweep of older positions on its workstream, and a schema-2 conclusion looks like a high-water mark that retires older positions. Its digest, injected at session start as authoritative, is therefore wrong for those workstreams. Its own writes are schema-1. An upgraded director never lets them sweep a schema-2 position; the older director, in its own view, lets them sweep schema-2 positions too. Upgrade every binary; on a synced hub, run one version everywhere.

### Rolling back

The log never changes, so downgrading runs. But after the first schema-2 write, the old binary's view is the stale view above, for good. Re-upgrading restores exact semantics for schema-2 positions; a schema-1 position swept while downgraded stays swept. There is no way to "un-version" events. **To return to the exact earlier state,** first checkpoint and close every running session (one still running can write a schema-2 event into the restored log, and the old binary then misreads it), then restore the copy of `projects/` taken before the upgrade, then reinstall the old binary and run its `director install` with the same targets. Every event written since the copy is lost. **Order matters when a harness loads the skill or the commands from a checkout:** return that checkout to the old release first, then the binary. New texts with an old binary is the one unsafe mix: the texts say a handoff without `--refs` retires nothing, and the old binary sweeps.

## Adopt an existing repo

A director's projects already exist, so adoption of existing repos is on the critical path. It has two layers: **`director adopt` registers; `/director:adopt` understands** (the same name on Antigravity CLI; on Codex and Copilot CLI: `$director-adopt`; on OpenCode: `/director-adopt` — same command, different delivery). From inside (or pointing at) a repo:

```bash
director adopt [<dir>]        # defaults to the current directory
```

Working in an agent session, you can skip straight to `/director:adopt` (Claude Code and Antigravity CLI), `$director-adopt` (Codex and Copilot CLI), or `/director-adopt` (OpenCode): the command runs this registration itself as its first step. The bare CLI verb is what you use outside a session (scripts, a quick shell registration).

Adoption **requires a git repository**: workstream identity is derived from git. On a non-git directory `adopt` fails fast and tells you to `git init` first (an empty init is enough).

`adopt` (the register layer) derives the repo's **stable workstream identity** (handling worktrees, remotes, and forks; see [Identity](#identity)), creates `projects/<repo-key>/` in the hub, and scaffolds a ~3-line **CHARTER stub** there. Re-adopting never clobbers an edited CHARTER. That is all the CLI does: deterministic, done in seconds.

The understand layer is **`/director:adopt`** (Claude Code and Antigravity CLI; `$director-adopt` on Codex and Copilot CLI; `/director-adopt` on OpenCode), installed by the matching `director install` form and run inside an agent session. It starts with the same `director adopt`, then fans out read-only agents over the repo (docs and planning files, code TODOs read *in context*, git state, the repo's self-descriptions) and brings back two things for your confirmation:

- a **CHARTER proposal** (goal, non-goals, risk line): every claim cited, inferences marked `(inferred)`, plus the short list of questions only you can answer. Approved, it replaces the stub; adoption starts from an informed draft instead of a blank template.
- the repo's open loops, **triaged** into four buckets: genuinely **in-flight** work (imported as `open-item` events after your confirm; git state must corroborate the prose, which keeps this bucket naturally small), **backlog** (stays in the repo's own tracker and planning docs; Director is not the tracker), **doc-stamps** (facts wearing a TODO costume; they feed the CHARTER), and **fossils**. Every bucket's count is reported; nothing is imported silently.

Re-running `/director:adopt` on an adopted repo is the refresh path: the proposal diffs against your current CHARTER, and triage dedupes against the log's existing open-set.

## Commands

```text
write path (model-emitted):
  emit        append a semantic event (decision|open-item|handoff|note)
              (--workstream <name>: the event's workstream; default this checkout's;
              --refs, --supersedes and --conclude name the events it links,
              replaces or concludes)
  resolve     close an open-item by its ULID, with the reason it ended on stdin:
              resolve [--to <where the work went>] <ulid> -
  promote     fold decisions' rationale into a slow-layer doc
              (promote <ulid>... --to <doc>; a doc pointer stays in the digest)

projections:
  render      deterministic machine digest (+ --json, --verify, manifest)
  brief       human re-orientation view (the bigger picture) of this project
              (--project names another; --all-projects: a short board of every one)
  open-items  a workstream's unresolved open-items (ULID + body), for /complete
              (default: current workstream; --workstream <id> targets a sibling;
              --all: every open item in the project; --closeout <ws>: <ws>'s
              items plus possibly related ones; the three cannot be combined)
  show        one event in full by ULID or a unique prefix of 6+ characters —
              the pull path behind the digest's capped headlines (+ --json;
              --project targets another project)
  search      find events by word across the whole log, notes and closed items
              included, each with its current status (--kind, --area,
              --workstream and --live filter, and list newest first without
              words; + --limit, default 10, --json, --project)

adoption & install:
  adopt       register an existing repo (identity + CHARTER stub)
  install     idempotent merge of Director hooks into settings.json
              (--codex: Codex's hooks.json + $director-* agent skills;
               --opencode: managed plugin + /director-* custom commands;
               --copilot: Copilot's hooks file + $director-* agent skills;
               --antigravity: Antigravity CLI plugin + /director:* skills;
               --claude: Claude Code, the default when no target is named;
               targets combine, --all wires all five)
  uninstall   remove only Director-managed hook entries (--codex / --opencode /
              --copilot / --antigravity: theirs; targets combine, --all for all five)
  doctor      check the install is wired and the hooks will actually fire

misc:
  version     print the director version
```

### emit: the model write path

`emit` is the **only** sanctioned way a semantic event reaches the LOG (never `Edit`/`Write` a log file):

```bash
director emit --type decision|open-item|handoff|note --area <subsystem> \
  [--risk low|escalate] [--refs <ulid,ulid>] [--supersedes <decision-ulid,...>] [--conclude <handoff-ulid,...>] \
  [--workstream <name>] - <<'DIRECTOR_EOF'
<body>
DIRECTOR_EOF
```

Every flag goes before the body (the `-` or a positional body): `emit` refuses its own flags placed after it (any other word there is body text), a `-` with anything beside it, and `--refs`, `--supersedes`, `--conclude` or `--workstream` given twice (several ULIDs are one comma-separated list, and an event has one workstream). The `-` reads the body from stdin; the quoted heredoc keeps `$`, backticks and quotes literal, which a double-quoted argument does not. (A plain `<body>` argument is still accepted, in quotes: unquoted, a standalone `-` in it is taken for the stdin one and refused. A body that begins with a dash is read as a flag even in quotes: send it on stdin, or quote it after a `--`.)

`emit` prints the **new event's ULID to stdout**: note it; that is the id to pass later, whole, to `resolve`, `--supersedes`, `--conclude` or a handoff's `--refs`, or to cite in a body. Reserved meanings: a `handoff`'s `--refs` replaces exactly the named positions (one workstream's; `--workstream <name>` when it is not this checkout's default) and nothing else; a `note`'s `--conclude` concludes exactly the named live positions; a `decision`'s `--supersedes` replaces exactly the named active decisions, while its `--refs` are links and retire nothing. A root handoff (no `--refs`) retires nothing. The kind table's lifecycle column below has the details.

**Naming a line of work.** `--workstream <name>` goes on any emit and says which line of work the event belongs to (a name uses only `A-Za-z0-9._-` and is not `.` or `..`). Without it, an event lands on this checkout's default workstream (see [Identity](#identity)). Continuing the checkout's default line takes `--refs` only; continuing a named line takes `--refs` and `--workstream <name>`. A handoff without `--refs` is a root: it lands on `--workstream <name>` or on the default, beside any live positions already there, and retires nothing. Choose a name for a line of work that will outlive the session, and put it on every emit of that line, items and decisions included, so its close-out lists them. In a script, pass a workstream from a variable quoted (`--workstream "$W"`) and the body on stdin (`-`): an unquoted empty variable lets the next word become the workstream.

**What `emit` refuses** (exit 2, nothing written). On every event type, a `--refs` passed with no id (empty, for example from an unset shell variable) is refused with `emit: --refs needs at least one ULID`. So is an `--area` that holds a line break or any other control character, with a message of its own: the digest prints the area, and a line break in it could forge a line there. An empty `--risk`, `--area`, `--workstream`, `--supersedes` or `--conclude` is refused too, each with a message of its own: without its risk, for one, an item meant for the human would never count as a need-you. On a handoff: `--refs` that name no handoff, `--refs` that span workstreams, `--refs` on a non-default workstream without `--workstream`, and `--refs` whose workstream differs from `--workstream`. On a note: `--refs` that name a handoff (cite its ULID in the note's body instead) or an id the log does not hold (a link to another project's event goes in the body too), and a `--conclude` id that is not a live handoff. On a decision: `--refs` that name a decision (cite its ULID in the body if it still holds, use `--supersedes` if this one replaces it whole) or an id the log does not hold, and a `--supersedes` id that is not an active decision. A write that has to read the log (a handoff with `--refs`, a note with `--refs` or `--conclude`, a decision with `--refs` or `--supersedes`) exits 1 when the log cannot be read or holds events from a newer director (schema 3 or later). Except for the one about control characters in `--area`, each message names the remedy.

`emit` also echoes to **stderr**. The first line, `→ <repo-key> · <workstream>`, names the project and the workstream the event landed on, plus ` (checkout default: <D>)` when the two differ. If that is not the project the session expects, its cwd drifted and the event landed in the wrong log. A handoff then prints `handoff <ULID>: replaces <ULIDs>` (only the positions it named that were live when it was written), `handoff <ULID>: replaces nothing live` (it named positions, but none was still live: they had already been replaced or concluded), or `handoff <ULID>: root` (it named no position, or only ones that sort after it). The last two gain `; N other live position(s) on [<workstream>] stay live` when there are such positions. A note with `--conclude` prints `concludes <ULIDs>`. A decision with `--supersedes` prints one line for each decision it replaced, `supersedes <ULID> [<area>] <headline>`: check that it is the one you meant, since there is no undo.

### resolve: close an open-item

```bash
director resolve [--to <where>] <ulid> - <<'DIRECTOR_EOF'
<how it ended>
DIRECTOR_EOF
```

`resolve` appends a close-marker for an open-item, with the reason it ended: done and where, or no longer wanted and who decided. The reason is read from stdin or from a plain argument, like `emit`'s body. Without one, `resolve` exits 2, writes nothing and prints the item in full.

A close ends every point an item holds, and there is no reopen. `resolve` therefore prints the whole item to stderr when it closes it: a point that is not finished has to be emitted as its own open-item. On stdout it prints the close-marker's ULID and nothing else.

`--to` names where the work went when it moved, was replaced or was dropped: the ULID of a decision or of an open-item that is still open, which `resolve` checks in this log, or a URL or a repo-relative path, of which it checks only the shape. `show` prints the destination and the reason on the closed item, and `search` finds the item by the words of either. The reasons for all this are in [ADR 0007](docs/adr/0007-a-close-says-how-the-item-ended.md).

The `<ulid>` **must** be one the CLI surfaced (from `emit`, `render`, or `open-items`); `resolve` validates the target and rejects invented ids, non-open-items, and already-closed items. Give it whole: only `show` and `search` accept the start of an id.

### promote: fold aged rationale into the docs

```bash
director promote <ulid> [<ulid>...] --to <doc>
```

`promote` is the grooming ceremony that keeps the digest tracking **current work, not project age**. Once a batch of aged-but-durable decisions' rationale has been written into a living doc (an ADR, an architecture overview), `promote` appends one **promote-marker**: a `decision` with `status: promoted`, `refs` naming the promoted decisions, and `promoted_to` carrying the doc path. The fold that builds the projections drops the promoted decisions from the active view; the marker stays as a one-line doc pointer, and `director show <ulid>` still serves every original in full. Nothing is lost, the rationale just changed address (and since Director is single-human by design, promotion into the slow layer is also the cross-human interface).

Validation is `resolve`-parity: every target must be a decision the CLI surfaced, not superseded by an ordinary decision, and not already claimed by a *live* promote-marker. Invented ids, non-decisions, already-promoted and superseded targets are refused, and one bad target rejects the whole batch (nothing is written). A mispointed promotion is recoverable: supersede the bad marker with an ordinary decision (`emit --supersedes <marker-ulid>`), then re-promote to the correct address. The digest then points there, while `show` and `search` keep naming the first marker as what retired the decision. Only *live* markers hold the already-promoted claim.

`--to` takes a **durable address**, not necessarily a file: a repo-relative path (`docs/adr/0007-cursor-pagination.md`) or a stable URL (a GitHub issue where the rationale now lives). Machine-specific paths (absolute, `~/…`) are refused: the log is a portable file and its pointers must travel. Two conventions, nudged not gated: prefer the repo doc (it's version-controlled and travels with the repo; a URL can die, though the original rationale stays one `show` away), and have the receiving doc cite the promoted ULIDs, so a reader can drill back from the ADR into the full decision chain, superseded alternatives included. Director records the address; it never dials it: no issue is created, no doc is checked, the write-the-doc-then-promote ordering is yours.

### The projections

| Command | Audience | What it is |
|---|---|---|
| `render [--project <key>] [--verify] [--json]` | machines / hooks | the deterministic digest a session-start injects; `--json` returns the same live projection as versioned JSON with complete event bodies; `--verify` re-folds and asserts the selected output is byte-identical, exiting non-zero on drift. Also writes a manifest under `health/`. |
| `brief [--project <key> \| --all-projects]` | human | the on-demand bigger-picture re-orientation view of this checkout's project, or of the one `--project` names: the counts, the CHARTER, what needs you, each resume point in full, every other open item, and the ten newest decisions, with the command that lists them all when there are more. Each entry's line carries its ULID, for `show`. It also names the resume points that have not moved for 30 days or more while the project kept working. `--all-projects` prints a short board instead: each project's counts, goal, resume points and what needs you. |

A `--project` key that no project has, a typo for example, is refused with exit 1 by `render`, `brief`, `search` and `show`, and nothing is written for it. A project that is there and holds nothing yet prints as an empty one. Where the file system ignores letter case, as macOS does by default, a key in another case still finds the project.

`brief` and `render` share the same byte-identical fold of the log: the human reads the same picture a fresh session reads. A narrower projection, `open-items`, lists a workstream's unresolved open-items (ULID + body); it exists to feed `resolve` and `/director:complete`. It defaults to the current workstream; `--workstream <id>` retargets it at a sibling: the close-out path for a workstream whose session is already gone. `--all` lists every open item of the project, whatever its workstream, and `--closeout <ws>` prints the close-out view `/director:complete` reads: the workstream's own open items, then possibly related ones from its former names and from other workstreams (`.` means this checkout's default). The three scopes cannot be combined.

The digest is deliberately an *index*: every line is capped to a headline so the injection stays small as a project's log grows, and nothing is lost: `show <ulid>` prints any single event in full (body verbatim, plus one derived `lifecycle:` line when the fold has retired it, and under it the `reason:` a close gave), one deterministic hop from any headline. When even the capped digest would overrun the injection budget, it degrades in a fixed order and the overflow lands in `health/` as a grooming signal: older decisions collapse to a count-plus-pointer line (up to the 10 newest decisions this workstream has not seen stay); if that is not enough, open-item headlines shorten to 160 characters (the full text stays one `show` away); only then do the unseen decisions collapse too. No open-item or resume point is ever dropped. After a compaction, a block that is still over budget opens with three steps for the session: read the saved file if only a preview arrived, read the handoff its summary names, and compare the block with the summary. The grooming verbs that keep that headroom are `resolve` (compacts the open-set), supersession (a decision's `--supersedes`, a handoff's `--refs`), and `promote` (compacts the decision set into the docs).

`search` finds what the digest does not show. `director search <word>...` looks through a project's whole log, notes and closed, superseded or concluded entries included, and labels each hit with its current status. An entry matches when it holds any of the words, inside a longer word too, and the best match comes first. `--kind`, `--area` (the whole tag, not a part of it), `--workstream` and `--live` filter; with a filter and no words, the newest come first. It shows 10 hits unless you pass `--limit`, and finding nothing still exits 0. `show` takes a whole ULID or its first 6 or more characters; when those match several events it exits 1 and lists them.

Machine consumers can use `render --json` instead of parsing the presentation-oriented digest. The JSON envelope has its own `schema_version`, independent of the durable event schema. It contains the active Decisions, open Open Items, and resumable Handoff stacks in deterministic order; every record includes its lifecycle and complete event. `show --json <ulid>` returns any current or historical event with its folded lifecycle and, for a retired one, the id of the event that retired it; a closed open-item also carries the `reason` its close gave and, when it names one, the destination (`resolved_to`). `search --json` returns the matching events, each as the record `show --json` gives, with the `total` that matched: like the text output it stops at 10 hits unless `--limit` says otherwise. When the log holds events from a newer director (schema 3 or later) the digest carries a ⚠ line under its heading and the JSON envelope gains a `newer_schema_events` count: this build folded them by the nearest rules it knows, so the view is approximate until you upgrade. That holds for a line that still parses: a later schema may add fields, but it never changes the type of an existing field, and `schema_version` stays a JSON integer. Any value but a JSON integer or null fails the read of the whole log loudly and is not skipped, and a null reads as an absent field does, as schema 1 (see "Additive-only schema" in [crosscutting concepts](docs/architecture/08-crosscutting-concepts.md)).

### Fleet lifecycle

Hooks keep a liveness row per session in `<hub>/fleet/`: SessionStart writes it (on Antigravity CLI, the first model call of every turn does), each tool call refreshes its heartbeat, each turn end archives it to `fleet/archive/<date>/` (archived, never deleted), and, on Claude Code and Copilot CLI, the session's exit archives a row that is still live. Director has no exit hook on Codex, OpenCode and Antigravity CLI, so a row still live when such a session exits stops counting 4 hours after its last heartbeat. Nobody maintains rows by hand: the verbs that did, `register`, `heartbeat` and `done`, are gone. There is no cockpit: nothing renders the rows as a board, and the idle, dormant and gone states that board used to derive from heartbeat age and branch existence are gone with it. What still reads the rows is the hook that injects the ground truth: a row with a recent heartbeat means another session is mid-turn in this checkout (or had a subagent make a tool call there in the last 4 hours), which adds `⚠ N other live session(s) on this checkout` to the banner and an `## Other sessions` note to the injection (uncommitted changes there may be theirs). Closing out a finished workstream, a dead sibling's included, is `/director:complete <workstream>`, run from anywhere in the repo.

### Sessions Director stays out of

Director injects nothing into, and keeps no fleet row for: Claude Code print-mode runs (`claude -p`) and anything started with `DIRECTOR_DISABLE`. It also injects nothing into a subagent and runs no guard or nudge for it. On Claude Code, Codex and Antigravity CLI a subagent's tool calls still mark the parent session as active in that checkout, for up to 4 hours after the last one (the parent's next turn end, or on Claude Code its exit, archives that row sooner, unless a later subagent call recreates it), so a session that opens there in that time gets the "Other sessions" note; like any call, they save an identity in the git dir of the subagent's checkout. There is no opt-in for a headless run, including one a tool drives for a human: resume it interactively to get the injection. Every muted session can still run every `director` command. Director does not recognize these, so it mutes them only when their launcher sets `DIRECTOR_DISABLE`: Claude Code background and daemon sessions, team teammates running as their own process, and sessions hosted by an Agent SDK application; every headless Codex run (`codex exec`, `exec fork`, `exec resume`); headless Copilot CLI runs, `opencode run` runs and `agy -p` runs; Codex threads that another tool starts through the Codex app-server. Interactive OpenCode 2, Codex and Antigravity CLI sessions on a shared service cannot be muted one by one. `director doctor` reports how many recent session starts (on Antigravity CLI, subagent turns) Director stayed out of: it counts only those Director muted itself (subagents and `claude -p`), so a `DIRECTOR_DISABLE` start leaves no trace.

## The four event kinds

There are exactly four model-emitted semantic kinds. Pick by what the fact *is*:

| Kind | Use it for | Lifecycle |
|---|---|---|
| `decision` | a choice + what it affects | active → superseded (another decision's `--supersedes`, any workstream) or promoted (via `promote`); carries `--risk low\|escalate` |
| `open-item` | an open loop / follow-up / deferred item, the canonical home for "documented, not dropped" | open → closed (via `resolve`) |
| `handoff` | a positional snapshot: current task · next action · hypotheses · dead ends (tried X, failed: Y) | active → superseded (a later handoff naming it in `--refs`: exactly the positions named, same workstream) or concluded (a note's `--conclude`, via `/director:complete`); either way it leaves the digest, stays in the log. Schema-1 events written by older binaries keep their legacy sweep rules for schema-1 positions only |
| `note` | context to be read on demand: a finished task's outcome (a review verdict, an investigation result), evidence behind a decision | none; no digest shows it, `show` and `search` do |

- **There is no `blocker` kind.** "Stuck, needs a human" is an `open-item` with `--risk escalate`, exactly the open-set that counts as a need-you in every session's banner and stays under `needs you` in `brief` until resolved.
- **There is no message kind.** What another session must see is an `open-item` in that session's project (an emit lands in the log of the repo it is run from), and what waits for the human is an `open-item` with `--risk escalate`. Resolving it with a reason is the answer back. A `note` or a handoff body is for what may be read on demand: no digest shows a note, and a handoff shows only its start.
- **Nothing is marked done.** "What's done" belongs in a `handoff` body when the work resumes, or in the task-outcome `note` when it doesn't.

## The coordination protocol

The SessionStart hook injects this protocol into every managed-repo session, so the emit habit is in context from turn one: pushed as injected state, not shipped as a lazy model-invoked skill, because an always-on habit only fires if it is already in the window. (`skills/director/SKILL.md` is the fuller, readable version of the same guidance.) It teaches a session two load-bearing habits that no hook can perform for it:

- **Continuous boundary-flush**: emit durable state to the LOG *as you work* (in the turn a decision is made or a loop is deferred, and a `handoff` at each natural boundary), never batched for the end of a session. `/director:handoff` checkpoints work that will resume and `/director:complete <workstream>` closes out a finished workstream; a finished one-shot task such as a PR review takes a `note`, never a handoff. Transient working state survives a compaction only if the model wrote it to the LOG during a turn. An emit rides along with the session's next tool call, its body on stdin as a quoted heredoc, so the habit usually costs a tool call, not a turn.
- **Ground Truth**: treat the CHARTER + digest injected at session start as the *authoritative current picture*: build on it, do not re-derive it by re-scanning the repo or re-reading the log.

## Identity

A checkout's default workstream id is `<repo>-<branch>-<shortid>`, derived deterministically from a canonical repo-key (a `git` fallback chain that collapses worktrees, prefers a normalized remote, and falls back to the common-dir path) plus the branch, and saved in the worktree's git dir ([Hub layout](#hub-layout) says where). A resumed or compacted session reads back the **same** id and updates the same fleet row; after a branch rename the persisted id stays put. This stability is what makes the fleet free of zombie rows. A line of work that outlives one checkout or session can carry a name of its own instead, chosen at write time: `emit --workstream <name>` (see [emit](#emit-the-model-write-path)).

## Status & scope

**In v1:** the hook-first coordination core (CLI write path, identity, event store, fleet/liveness, `render`/`brief`, hooks + the `_managedBy` installer, the injected coordination protocol), **informed adoption** (`adopt` registers; `/director:adopt` drafts the CHARTER proposal and runs the triaged open-loop import; see [Adopt an existing repo](#adopt-an-existing-repo)), and a **Codex adapter**: `director install --codex` wires the same hooks into Codex's `hooks.json` (Codex asks you to trust them at the next session start; if you dismiss that prompt, run `/hooks` in the session) and installs the boundary commands as agent skills: `$director-adopt`, `$director-complete`, `$director-handoff`. Ground truth injection and close-out work identically on both of those agents, and liveness works on every harness with [a few differences](docs/architecture/06-runtime-view.md#how-liveness-differs-between-harnesses); the emit-guard (it holds a turn end once when the turn looks like it left a decision or an open loop unrecorded; saying "wrap up" skips it) and the context-fill handoff nudge are Claude Code-only for now (they read CC's transcript format and stay safely inert on Codex). Single-machine. **Since v1** (v1.9.0): an **OpenCode adapter**, `director install --opencode` — a managed plugin plus the boundary commands as `/director-*` custom commands; injection and close-out work as on Claude Code, and the CC-only nudges stay safely inert there too. And (v1.12.0) a **GitHub Copilot CLI adapter**, `director install --copilot`: one Director-owned hooks file at `~/.copilot/hooks/director.json` (no trust step, no config file of yours touched) driving the same shims, with the boundary commands shared with the Codex agent skills; injection and close-out work as on Claude Code, session-end row reaping included, and the CC-only nudges stay inert there as well. And an **Antigravity CLI adapter**, `director install --antigravity`: one Director-owned plugin folder driving the same shims, with the boundary commands inside it; the ground truth is delivered before a model call and again after a compaction, and the guard and the nudges are off. Also since v1, **handoff supersession is explicit**: a checkpoint retires only the resume point(s) its `--refs` name, so two parallel sessions on one workstream stack their positions in the digest instead of the later one silently overwriting the earlier. Since v1.24.0 that holds without exception: a handoff without `--refs` is a root that retires nothing, a note retires only what its `--conclude` names, and a line of work carries a name chosen at write time (`--workstream`); see [Upgrading to v1.24.0](#upgrading-to-v1240).

**Deferred:** deeper brownfield analysis beyond the informed-adopt pass (doc living/record/rot reconciliation, an arc42 overview draft, back-dated decision records). `brief --synthesize` (model-narrated prose) is deferred: v1 ships the deterministic brief. A background monitor/reaper, notifications, and a freshness sweep come later.

**Multi-machine** is the one distribution mode on the roadmap, and its shape is settled: the hub becomes git-synced, and the merge is just the fold (the fold is a pure, order-independent function of the event set, so per-machine logs merge as set union). No server, no protocol, no conflict resolution, ever.

**Multi-user is different: not deferred, out of scope by design.** Director externalizes *one* human's in-flight working memory; sessions are plural, machines are plural, humans are not. A team syncs through the slower artifacts (plans, architecture docs), never through a shared in-flight log.

**Quality gate** (the bar for "done"):

| Property | Guarantee |
|---|---|
| No data loss | zero lost entries under N concurrent `emit` writers and across resume-after-compaction (local filesystems; an NFS-mounted hub is a known limitation, with multi-machine deferred) |
| Render determinism | same inputs → byte-identical `render` and `brief`; `render --verify` passes |
| Identity stability | one workstream keeps one id across resume/compaction |
| Fail-safe hooks | a broken hook never blocks session start (failure surfaces in `health/`) |

## Hub layout

`DIRECTOR_HUB` (default `~/.director`) holds all cross-repo coordination state:

```text
$DIRECTOR_HUB/
├── projects/<repo-key>/
│   ├── CHARTER.md          # living source of record: goal, non-goals, risk-line
│   └── log.ndjson          # append-only typed events (decision · open-item · handoff · note)
├── fleet/
│   ├── <workstream>--<uuid>-<hash>.json  # liveness row per session; -<hash> avoids slug collisions
│   └── archive/<date>/                   # rows retired at a turn end or session end — archived, never deleted
└── health/                 # hook health log + render manifests
```

In each repository, inside its git dir: `director/repo-key`, which every worktree shares (`git rev-parse --git-common-dir` prints where), and `director/workstream-id`, one per worktree (`git rev-parse --git-dir`). Both are tiny and written once, when Director first sees the checkout. It finds the checkout as git does, from the folder up to the one that holds a `.git`, no further than the filesystem goes, and not into a folder listed in `GIT_CEILING_DIRECTORIES`. It does not read `GIT_DIR`, `GIT_WORK_TREE` or `GIT_DISCOVERY_ACROSS_FILESYSTEM`. Nothing is written to the work tree, so `git status`, `git add -A` and `git clean` see nothing of Director's, and a clone does not copy them. Where the git dir cannot be written, as in some sandboxes, Director works the identity out again each time, and its commands say so.

Up to v1.28.1 both files were in `.director/` at the top of the checkout. Director reads them there when it first sees the checkout, and never again once it has saved its own. It never writes there.

### When Director refuses a checkout

Director does nothing in a checkout where it cannot tell which project it belongs to, or whether it is yours. The commands exit with a message. A session starts without the state of the project, and the reason is in `health/hook.log`.

**The message names a `.director/repo-key`.** An older Director, or you, or someone whose files you have, stored a key there that this checkout does not explain: it is not the key of its folder, nor of one of its remotes, or another worktree of the same repository has a different one. Common reasons are a repository that was renamed on its server, a folder that was moved or that a container mounts at another path, and a key set by hand. The session says so too. The choice is yours. Where a step here or further down deletes a file in a `.director`, look first whether that `.director` is a link (`ls -ld .director`). What is behind a link belongs to another checkout, so delete the link in place of the file.

- **You do not know the file, or someone else wrote the code:** delete `.director/repo-key` and `.director/workstream-id`, both, or the link. Director then uses the repository's own key and a name of its own.
- **The key in the file is the one you want:** look for it in `projects/` in your hub to be sure, then run this at the top of the checkout the message names, which can be the repository's main one. Every worktree of the repository follows it from then on.

  ```bash
  unset GIT_DIR GIT_WORK_TREE GIT_COMMON_DIR
  d="$(git rev-parse --git-common-dir)" && mkdir -p "$d/director" && cp .director/repo-key "$d/director/repo-key"
  ```

- **Two worktrees disagree:** run the same in the one whose key you want to keep, and delete `.director/repo-key`, or the link, in the other.

**The message names a `.director`, or a file in it, that Director cannot use:** a file that is a link, is over 4 KiB or cannot be read, or a `.director` that is a link to a place that is not there. If it is good and only out of reach, make it readable, or connect the drive it is on. Otherwise:

- **`workstream-id`:** delete that file and keep the `repo-key` beside it. The checkout stays in its project, under a new name. Where `.director` is a link, save the key first: run the commands above that copy `repo-key` into the git dir, and only then delete the link.
- **`repo-key`:** if you know the key, write it into `director/repo-key` in the shared git dir (`git rev-parse --git-common-dir`), and create the `director` folder there if it is missing. Then delete the old file. Without a key there, Director works one out.
- **`.director` itself, a link to nowhere:** the same as for `repo-key`, and delete the link.

**The message says that git does not take a folder for the root of a checkout.** `core.worktree` or `core.bare` in its config says otherwise, or its `.git` is damaged. Director works again when git does there.

**The message is git's own, about dubious ownership.** The repository belongs to another user. If you trust it, git's `safe.directory` setting covers Director too.

**The message names `director/repo-key` or `director/workstream-id` in the git dir.** If it cannot be read, make it readable and do not delete it. If it is empty, a link, too large, or holds something that is no key, delete it and Director writes it again. That can be another key than before, when the repository got its first remote since: the project then looks empty, and its log is still in the hub, in the folder of `projects/` that has the old key for its name. If you had set the key by hand, rename the project's folder in the hub and the key together instead, or its log stays under the old name.

The key is in the shared git dir (`git rev-parse --git-common-dir`), so changing it moves every worktree of the repository:

- **To make a clone join a project,** copy `director/repo-key` from the shared git dir of one of the project's checkouts to the clone's. Create the `director` folder there if it is missing, and delete `.director/repo-key`, or the link, in every checkout of the clone that still has one.
- **To make a repository leave a project,** write a key of its own into that file (letters, digits, `.`, `_` and `-`), and delete `.director/repo-key`, or the link, in every checkout of it that still has one.

**What a repository can ship.** git tracks nothing inside `.git`, so what someone else commits cannot name a project. A `.director/` that git tracks is ignored. These cases stay open:

- **Files that git does not show as tracked,** there before Director first saw the checkout: after `git apply` of someone's pull request, or in a source archive you turned into a repository yourself. A `repo-key` among them makes Director stop, unless it is a key the checkout explains. A `workstream-id` can file events under a wrong name, in the right project. Where the git dir cannot be written, this goes for files that come later too. On an HFS+ volume (the Mac format before APFS), and on Windows with git's `core.protectNTFS` off, a plain clone is enough: a name that only the filesystem takes for `.director` is not one git shows.
- **A pull request that ships `.director/repo-key`,** checked out before Director has moved your old one. git replaces your file, which it ignores, and removes it on the way back. If your key was the one of the folder, from before the repository had a remote, the project looks empty. Its log is still in the hub: find the folder in `projects/` that starts with `path-` and spells this repository's folder, and write that name into `director/repo-key` in the shared git dir.
- **A repository named to look like yours.** The key joins host, owner and name with `-`, so `acme-foo/bar` and `acme/foo-bar` share one.
- **A remote address made to pass for another,** such as `ssh://[other.example]@github.com/you/project` or `https://[::1]/github.com/you/project`: git asks the first host, and the key is the one of your project on the second. Look at `git remote -v` if someone gave you the address or a submodule brought it.
- **An archive that brings its own `.git`.** It can hold any address and any key. It can also make git run a command, so do not use one you do not trust. The same goes for a `.git` that another account can write to.
- **A git whose own protection is off.** With `core.protectNTFS` off on Windows, or `core.protectHFS` off on a Mac, a clone can write into `.git` itself: the key there, and settings that make git run a command.
- **A submodule whose name is used again.** A pull request can keep the name and change the address. git keeps the submodule's git dir, and the key in it.
- **A folder used again.** A repository without a remote is known by its folder, so another one made in the same place later gets its project.

In each case the session can load the state of another project of yours. If you do not trust the source, look at the owner's name and the address before you start an agent there.

## Fresh walkthrough

```bash
# 1. Build the binary, put it on PATH, wire in your agent(s)
go build -o bin/director ./cmd/director
sudo install bin/director /usr/local/bin/director
director install              # Claude Code (the default)
director install --codex      # OpenAI Codex (--opencode wires OpenCode)
director install --copilot    # GitHub Copilot CLI; targets combine (--codex --copilot)
director install --antigravity  # Google Antigravity CLI
director install --all        # or wire all five agents in one go
director doctor               # confirm the wiring will actually fire

# 2. Register an existing repo
cd ~/dev/src/some-project
director adopt

# 3. Open an agent session in that repo and run /director:adopt (Codex and
#    Copilot CLI: $director-adopt; OpenCode: /director-adopt) — it drafts the
#    CHARTER from the repo's docs and triages
#    its real open loops for import, everything confirmed by you (or skip it
#    and fill in the CHARTER stub by hand). From here on, every session start
#    injects CHARTER + digest as Ground Truth.

# 4. Read the brief
director brief
# the outlook from the CHARTER, where each workstream stands, what is still open
```

## License

[Apache-2.0](LICENSE).
