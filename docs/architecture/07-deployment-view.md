# 7. Deployment view

What is installed where: the binary, the hub directory, and the per-harness files.

Only the per-harness files are written so far.

## What install writes for each harness

`director install` wires the harnesses its flags name (`--claude`, `--codex`, `--opencode`, `--copilot`, `--antigravity`, or `--all`), and Claude Code when it names none. The paths below are the defaults. The README lists the variables that move them, under "Environment variables".

| Harness | Hook wiring | Boundary commands |
|---|---|---|
| Claude Code | Director's entries, merged into `~/.claude/settings.json`: four events, and a sandbox write grant for the hub | `~/.claude/commands/director/` |
| Codex | Director's entries, merged into `~/.codex/hooks.json`: three events. `config.toml` is not touched, and Codex asks the user to trust the hooks before it runs them | agent skills, `~/.agents/skills/director-*/` |
| Copilot CLI | a file of its own, `~/.copilot/hooks/director.json`: four events | the same agent skills |
| Antigravity CLI | a plugin folder of its own, `~/.gemini/config/plugins/director/`: `hooks.json` with three events, and `plugin.json` | skills in the same folder, `skills/{adopt,complete,handoff}/` |
| OpenCode | a file of its own, `~/.config/opencode/plugin/director.js` | `~/.config/opencode/command/director-*.md` |

Copilot, OpenCode and Antigravity load every file or folder in those directories, so nothing has to be registered and no configuration file of the user's is edited. The risk there is a different one: writing the whole file would destroy a user's own file of the same name. Install and uninstall therefore refuse a file they do not recognize as Director's, and on Antigravity the whole folder when either `hooks.json` or `plugin.json` in it is not. On the other harnesses the boundary commands have no such check: their names (`director-*`, or the `director/` folder on Claude Code) are the claim, so a file of the user's under one of those names is overwritten.

## What the harnesses share

| Shared file | Used by | Uninstall removes it when |
|---|---|---|
| the hook shims, `~/.claude/director/hooks/` | Claude Code, Codex, Copilot CLI, Antigravity CLI | none of those four is still installed |
| the agent skills, `~/.agents/skills/director-*/` | Codex, Copilot CLI | neither is still installed |
| the link to the binary, `~/.claude/director/bin/director` | all five | none of the five is still installed |

The link lets a hook find the binary when the harness was started without the user's `PATH`. OpenCode uses the link and not the shims, which is why the two have separate rows.

Every hook looks for the binary in the same order: `DIRECTOR_BIN` when it is set, and then nothing else; otherwise the first executable `director` in an absolute `PATH` entry; otherwise the link. Relative and empty `PATH` entries are skipped because a hook runs in the directory of whatever repository the session opened, where such an entry would find that repository's own `./director`. (Antigravity CLI runs its hooks in the plugin's folder instead, with the same shims.) [Section 11](11-risks-and-technical-debt.md#a-repository-the-session-opened) has what this does not cover.

"Still installed" is read from each harness's default path (or the variable that replaces it). An install written elsewhere with `--settings <path>` is not seen, so uninstalling another harness can remove files it uses. Running its install again restores them.

## One plugin file for OpenCode 1 and 2

OpenCode 1 and 2 load plugins from the same directory, and each rejects a plugin written in the other's shape. Two files therefore cannot live side by side, and Director ships one file whose default export carries both entry points: `server` for OpenCode 1 and `setup` for OpenCode 2.

OpenCode 1.17.20 and later also call `setup`, with a partial context. The OpenCode 2 half therefore acts only on a context that has everything it needs (`hasV2Surface`), and each half stays out once the other is active, so one session is not wired twice.

A plugin installed before Director v1.21.0 has only the OpenCode 1 shape. OpenCode 2 does not load it, and Director then goes silent there without an error. `director doctor` catches this when the `opencode` it finds on its own `PATH` reports version 2 or later: its OpenCode check fails and says to run `director install --opencode` again. When it cannot tell the version, it skips this check.

On OpenCode 2 the plugin runs inside a background server that clients share by default, and it sees the environment that server was started with, not the one of the terminal in use. `opencode run --standalone` starts a private server that inherits the terminal's environment. [Getting started](../getting-started.md#using-opencode) covers what that means for Director's variables.

Sources: `01M5E6K06837Z7FSGWV15ZF8HJ`
