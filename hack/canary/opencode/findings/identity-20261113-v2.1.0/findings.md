# Identity canary findings: OpenCode 2.1.0

Sanitized evidence for the observations O-OC1 and O-OC2 of the workstream identity design (spec section 9.7.1), from live runs on 2026-11-13. This directory is evidence the identity spec cites, not a baseline: it is never pruned and `hack/canary/last-tested.json` does not point at it.

## Version

Harness version: OpenCode 2.1.0 (`.app.version` of the plugin-init payload). By the run notes, which are not committed, OpenCode 1 was not run, so these rows are answered for OpenCode 2 only.

**Evidence.**

- `top-keys/payload.plugin.init.v2.1.json`: keys, `.app.version`

## Runs

Runs used an isolated setup (scratch HOME and XDG dirs, `--standalone`) with a copy of a recorder plugin in the scratch config dir. The copy used for the `top-keys` run was patched for that run to also dump the keys, `sessionID` and the plugin process's own `OPENCODE_SESSION_ID` of the tool `execute.after` event (the `eventKeys`, `sessionID`, `envSessionID` and `envClaudeSessionID` fields of its payload); the patch itself is not committed. The `note:` line of the `top-keys` command file says a patch was made; that `envSessionID` is the plugin process's own variable is how the run notes describe it.

## How to read the files

- A file is named `RUN/FILE`; RUN is the name of the capture run's directory.
- A placeholder such as `UUID-1` stands for one raw id. Placeholders are keyed by the raw value, never by the field: the same id has the same placeholder in every file, field and line of this directory (payload field, env value, tool output, file name), and different ids have different placeholders. `UUID-n` is a full UUID, `UUIDV7-n` a UUID with version 7 (Codex thread ids), `SES-n` an OpenCode `ses_` id, `AGENT-n` a Claude Code agent id. `<HOME>`, `<TMP>` and `<SCRATCH>` replace the home, temp and session-scratch path prefixes. The only absolute paths left start with a placeholder (the capture-time `<scratch>`, `<private>`, `<ws>`, `<sandbox>` and `<iso>` are the same kind) or with a public system root (`/opt/homebrew`, `/usr`, `/bin`, `/sbin`, `/System`, `/dev/null`, as in a `PATH` or a redirect); `hack/canary/leakcheck.sh` fails on any other absolute path (also one glued to other text, as in an attached option or a redirect), on any parent-directory (two-dot) path component, and on any symbolic link.
- A JSON file keeps its full top-level key list. A value that no entry cites is `<redacted>`, so a missing key (no `agent_id`, no `session_title`) is read from the key list.
- This directory holds no `fired.log` and no env file, and no entry depends on the order of events. The payload files here are named `payload.<event>.N.json`, with a per-event count and no pid in the name, so a `fired.log` could not be tied to them by pid either.
- `manifest.json` is the allowlist that produced the files; `hack/canary/sanitize.sh <raw-captures-dir> <this-dir>` regenerates them byte for byte (all or nothing, and any other file in this directory is removed) and prints the kept field and line list, and `hack/canary/sanitize.sh --check <this-dir>` checks that this file names every kept item, that every file the manifest produces is present, that the directory holds no file the manifest does not produce, that nothing in it is a symbolic link, and that this file cites no script internals (only files of this directory and the commands `sanitize.sh` and `leakcheck.sh`). The raw captures are private and are not in the repository.

## Commands

The sanitized command line of each run. Runs start from a clean environment (`env -i` with the variables shown). Prompts are the test prompts; paths are placeholders.

**top-keys**

```
env -i PATH=/opt/homebrew/bin:/usr/bin:/bin:/usr/sbin:/sbin HOME=<iso>/home XDG_*=<iso>/... TERM=dumb DIRECTOR_DISABLE=1 OPENCODE_DISABLE_CLAUDE_CODE=1 OPENCODE_DISABLE_AUTOUPDATE=1 OPENCODE_DISABLE_EXTERNAL_SKILLS=1 opencode run --standalone -m opencode/big-pickle --auto Run the shell command: echo SID=$OPENCODE_SESSION_ID    then reply with the single word ok  (cwd=ws-oc; recorder plugin = copy of hack/canary/opencode/plugin/canary.js in <iso>/config/opencode/plugin)
note: recorder copy patched to also dump execute.after event keys/sessionID
```

**top-untitled-child**

```
env -i PATH=/opt/homebrew/bin:/usr/bin:/bin:/usr/sbin:/sbin HOME=<iso>/home XDG_*=<iso>/... TERM=dumb DIRECTOR_DISABLE=1 OPENCODE_DISABLE_CLAUDE_CODE=1 OPENCODE_DISABLE_AUTOUPDATE=1 OPENCODE_DISABLE_EXTERNAL_SKILLS=1 opencode run --standalone -m opencode/big-pickle --auto Use the task tool to start one subagent (general agent) with the instruction: run the shell command  echo CHILD_SID=$OPENCODE_SESSION_ID  and report the output. After it returns, run yourself the shell command  echo PARENT_SID=$OPENCODE_SESSION_ID . Reply with both lines.  (cwd=ws-oc; recorder plugin = copy of hack/canary/opencode/plugin/canary.js in <iso>/config/opencode/plugin)
```

## Entries

### O-OC1

**Observed.** The tool shell's `OPENCODE_SESSION_ID` equals the plugin's `sessionID` in the tool hook, the context hook and the bus events. The plugin's own process environment has no such variable.

**Check.** In `top-keys`, the `SID=` line of the agent's shell, `.sessionID` of the `execute.after` payload (the tool hook), `.sessionID` of the context payload and `.data.sessionID` of the `session.created` bus event are one placeholder. `.envSessionID` of the `execute.after` payload (the plugin process's own variable) is `null`, and `.eventKeys` lists the keys of the tool event, `sessionID` among them. The `session.created` event of this top-level session has no `parentID` key.

**Evidence.**

- `top-keys/command.txt`: lines matching `^note: `
- `top-keys/stderr.txt`: lines matching `^SID=ses_`
- `top-keys/payload.execute.after.1.json`: keys, `.sessionID`, `.eventKeys`, `.envSessionID`
- `top-keys/payload.context.1.json`: keys, `.sessionID`
- `top-keys/payload.event.session.created.1.json`: keys, `.data.sessionID`

### O-OC2

**Observed.** A child session's shell carries its own id, and its `session.created` event carries the parent's id as `parentID`.

**Check.** In `top-untitled-child`, `stdout.txt` holds `CHILD_SID=` and `PARENT_SID=` with two different placeholders, and the `PARENT_SID=` line of `stderr.txt` repeats the parent's. The `shell.created` events show which session ran each shell: the one running `echo CHILD_SID=...` has the child's placeholder under `.data.info.metadata.sessionID`, the one running `echo PARENT_SID=...` the parent's. The second `session.created` event has the child's placeholder as `.data.sessionID` and the parent's as `.data.parentID`; the first (the parent's own) has the parent's placeholder and no `parentID` key.

**Evidence.**

- `top-untitled-child/stderr.txt`: lines matching `^PARENT_SID=`
- `top-untitled-child/stdout.txt`: lines matching `^(CHILD|PARENT)_SID=`
- `top-untitled-child/payload.event.session.created.1.json`: keys, `.data.sessionID`
- `top-untitled-child/payload.event.session.created.2.json`: keys, `.data.sessionID`, `.data.parentID`
- `top-untitled-child/payload.event.shell.created.1.json`: keys, `.data.info.command`, `.data.info.metadata.sessionID`
- `top-untitled-child/payload.event.shell.created.2.json`: keys, `.data.info.command`, `.data.info.metadata.sessionID`
