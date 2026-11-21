# Identity canary findings: Claude Code 2.1.323

Sanitized evidence for the observations O-CC1 to O-CC11 of the workstream identity design (spec section 9.7.1), from live runs on 2026-11-13. This directory is evidence the identity spec cites, not a baseline: it is never pruned and `hack/canary/last-tested.json` does not point at it.

## Version

Harness version: Claude Code 2.1.323 (`claude --version`, as the run notes, which are not committed, record it). The committed files show the version for one run only: the launching-shell variables of `p-nested-default-inner` carry `CLAUDE_CODE_EXECPATH` under `<HOME>/.local/share/claude/versions/2.1.323`. That the other runs used the same binary rests on the run notes.

**Evidence.**

- `p-nested-default-inner/launching-shell-env.txt`: `CLAUDE_CODE_EXECPATH`

## Runs

Runs: headless `claude -p` runs and interactive runs, as the command lines below show (`--model haiku` and `--allowedTools Bash`; the interactive runs in a fresh pseudo-terminal with no keystrokes sent). Every command line starts from a clean environment (`env -i` with HOME, PATH, USER, TERM and `DIRECTOR_DISABLE=1`) and passes a per-run `--settings` file. Two things are not committed, so they come from the run notes and the raw captures: the settings files (they wired eight hook events to a logger that saved each payload and the harness-related environment variables; the events that appear in the committed `fired.log` files are SessionStart, UserPromptSubmit, PreToolUse, PostToolUse, Stop, SessionEnd, SubagentStart and SubagentStop) and the 2026-11-13 logger itself. The 2026-11-13 runs used a private logger that wrote the old layout (a millisecond epoch stamp, pid, ppid and cwd in `fired.log`; the environment as sorted `NAME=value` lines), which the sanitizer reads and rewrites into the layout described below.

## How to read the files

- A file is named `RUN/FILE`; RUN is the name of the capture run's directory.
- A placeholder such as `UUID-1` stands for one raw id. Placeholders are keyed by the raw value, never by the field: the same id has the same placeholder in every file, field and line of this directory (payload field, env value, tool output, file name), and different ids have different placeholders. `UUID-n` is a full UUID, `UUIDV7-n` a UUID with version 7 (Codex thread ids), `SES-n` an OpenCode `ses_` id, `AGENT-n` a Claude Code agent id. `<HOME>`, `<TMP>` and `<SCRATCH>` replace the home, temp and session-scratch path prefixes. The only absolute paths left start with a placeholder (the capture-time `<scratch>`, `<private>`, `<ws>`, `<sandbox>` and `<iso>` are the same kind) or with a public system root (`/opt/homebrew`, `/usr`, `/bin`, `/sbin`, `/System`, `/dev/null`, as in a `PATH` or a redirect); `hack/canary/leakcheck.sh` fails on any other absolute path (also one glued to other text, as in an attached option or a redirect), on any parent-directory (two-dot) path component, and on any symbolic link.
- A JSON file keeps its full top-level key list. A value that no entry cites is `<redacted>`, so a missing key (no `agent_id`, no `session_title`) is read from the key list.
- `fired.log` has one `<ISO UTC> <Event>` line per firing, in firing order; a stamp with milliseconds comes from a capture that had them. The Nth `<Event>` line of a `fired.log` goes with the file `payload.<Event>.N.*` of the same run. What was verified: the raw 2026-11-13 `fired.log` lines carried the hook's `pid=`, and for every event of every raw Claude Code run (123 lines in 18 runs) the Nth line of an event named the pid in the name of `payload.<Event>.N.<pid>.json`, with no payload file left without its line. That check was made on the raw captures, which are not in the repository, and the committed `fired.log` no longer carries the pid. A capture made by a current Claude Code, Codex or Copilot logger writes the hook's pid as a third field of each line, `<ISO UTC> <Event> <pid>`, and a line goes with the payload file whose name has that event and that pid (the Cursor and OpenCode recorders still write two fields); a line with two fields can be matched to a payload file by count only, as the committed lines above were.
- An env file lists only the names an entry cites, as `set NAME=<value>` or `unset NAME`.
- `manifest.json` is the allowlist that produced the files; `hack/canary/sanitize.sh <raw-captures-dir> <this-dir>` regenerates them byte for byte (all or nothing, and any other file in this directory is removed) and prints the kept field and line list, and `hack/canary/sanitize.sh --check <this-dir>` checks that this file names every kept item, that every file the manifest produces is present, that the directory holds no file the manifest does not produce, that nothing in it is a symbolic link, and that this file cites no script internals (only files of this directory and the commands `sanitize.sh` and `leakcheck.sh`). The raw captures are private and are not in the repository.

## Commands

The sanitized command line of each run. Runs start from a clean environment (`env -i` with the variables shown). Prompts are the test prompts; paths are placeholders.

**p-startup**

```
env -i HOME=$HOME PATH=$PATH USER=$USER TERM=xterm DIRECTOR_DISABLE=1 claude -p Make two separate Bash tool calls, in order. First: cd sub && echo SID=$CLAUDE_CODE_SESSION_ID ATT=$CLAUDE_CODE_SESSION_ATTENDED EP=$CLAUDE_CODE_ENTRYPOINT   Second: pwd   Then reply with the single word ok. --model haiku --allowedTools Bash -n canary-named-p --settings <hooks-><SCRATCH>/canaries/cc/p-startup>  (cwd=<SCRATCH>/canaries/ws-cc)
```

**p-resume**

```
env -i HOME=$HOME PATH=$PATH USER=$USER TERM=xterm DIRECTOR_DISABLE=1 claude -p Run the Bash command: echo SID=$CLAUDE_CODE_SESSION_ID ATT=$CLAUDE_CODE_SESSION_ATTENDED  then reply with the single word ok --model haiku --allowedTools Bash --resume UUID-1 --settings <hooks-><SCRATCH>/canaries/cc/p-resume>  (cwd=<SCRATCH>/canaries/ws-cc)
```

**p-continue**

```
env -i HOME=$HOME PATH=$PATH USER=$USER TERM=xterm DIRECTOR_DISABLE=1 claude -p Run the Bash command: echo SID=$CLAUDE_CODE_SESSION_ID ATT=$CLAUDE_CODE_SESSION_ATTENDED  then reply with the single word ok --model haiku --allowedTools Bash --continue --settings <hooks-><SCRATCH>/canaries/cc/p-continue>  (cwd=<SCRATCH>/canaries/ws-cc)
```

**p-resume-fork**

```
env -i HOME=$HOME PATH=$PATH USER=$USER TERM=xterm DIRECTOR_DISABLE=1 claude -p Run the Bash command: echo SID=$CLAUDE_CODE_SESSION_ID ATT=$CLAUDE_CODE_SESSION_ATTENDED  then reply with the single word ok --model haiku --allowedTools Bash --resume UUID-1 --fork-session --settings <hooks-><SCRATCH>/canaries/cc/p-resume-fork>  (cwd=<SCRATCH>/canaries/ws-cc)
```

**i-startup**

```
ptyrun.py 40 (fresh pty, no keystrokes, SIGHUP at the end) env -i HOME=$HOME PATH=$PATH USER=$USER TERM=xterm DIRECTOR_DISABLE=1 claude Run the Bash command: echo SID=$CLAUDE_CODE_SESSION_ID ATT=$CLAUDE_CODE_SESSION_ATTENDED EP=$CLAUDE_CODE_ENTRYPOINT  then reply with the single word ok --model haiku --allowedTools Bash -n canary-named-i --settings <hooks-><SCRATCH>/canaries/cc/i-startup>  (cwd=<HOME>/dev/src/director)
```

**i-resume**

```
ptyrun.py 40 (fresh pty, no keystrokes, SIGHUP at the end) env -i HOME=$HOME PATH=$PATH USER=$USER TERM=xterm DIRECTOR_DISABLE=1 claude Run the Bash command: echo SID=$CLAUDE_CODE_SESSION_ID ATT=$CLAUDE_CODE_SESSION_ATTENDED EP=$CLAUDE_CODE_ENTRYPOINT  then reply with the single word ok --model haiku --allowedTools Bash --resume UUID-3 --settings <hooks-><SCRATCH>/canaries/cc/i-resume>  (cwd=<HOME>/dev/src/director)
```

**i-resume-fork**

```
ptyrun.py 40 (fresh pty, no keystrokes, SIGHUP at the end) env -i HOME=$HOME PATH=$PATH USER=$USER TERM=xterm DIRECTOR_DISABLE=1 claude Run the Bash command: echo SID=$CLAUDE_CODE_SESSION_ID ATT=$CLAUDE_CODE_SESSION_ATTENDED EP=$CLAUDE_CODE_ENTRYPOINT  then reply with the single word ok --model haiku --allowedTools Bash --resume UUID-3 --fork-session --settings <hooks-><SCRATCH>/canaries/cc/i-resume-fork>  (cwd=<HOME>/dev/src/director)
```

**p-resume-of-interactive**

```
env -i HOME=$HOME PATH=$PATH USER=$USER TERM=xterm DIRECTOR_DISABLE=1 claude -p Run the Bash command: echo SID=$CLAUDE_CODE_SESSION_ID ATT=$CLAUDE_CODE_SESSION_ATTENDED EP=$CLAUDE_CODE_ENTRYPOINT  then reply with the single word ok --model haiku --allowedTools Bash --resume UUID-3 --settings <hooks-><SCRATCH>/canaries/cc/p-resume-of-interactive>  (cwd=<HOME>/dev/src/director)
```

**p-agentflag**

```
env -i HOME=$HOME PATH=$PATH USER=$USER TERM=xterm DIRECTOR_DISABLE=1 claude -p Run the Bash command: echo SID=$CLAUDE_CODE_SESSION_ID ATT=$CLAUDE_CODE_SESSION_ATTENDED  then reply with the single word ok --model haiku --allowedTools Bash --agent general-purpose --settings <hooks-><SCRATCH>/canaries/cc/p-agentflag>  (cwd=<SCRATCH>/canaries/ws-cc3)
```

**p-subagent**

```
env -i HOME=$HOME PATH=$PATH USER=$USER TERM=xterm DIRECTOR_DISABLE=1 claude -p Use the Agent tool (subagent_type general-purpose) with the prompt: "Run the Bash command: echo CHILD_SID=$CLAUDE_CODE_SESSION_ID and report its output". Then reply with the single word ok. --model haiku --allowedTools Bash Agent Task --settings <hooks-><SCRATCH>/canaries/cc/p-subagent>  (cwd=<SCRATCH>/canaries/ws-cc2)
```

**p-nested-default-outer**

```
env -i HOME=$HOME PATH=$PATH USER=$USER TERM=xterm DIRECTOR_DISABLE=1 claude -p Run the Bash command: <SCRATCH>/canaries/bin/inner.sh p-nested-default-inner  (use a 120000 ms timeout) then reply with the single word ok --model haiku --allowedTools Bash --settings <hooks-><SCRATCH>/canaries/cc/p-nested-default-outer>  (cwd=<SCRATCH>/canaries/ws-cc4)
```

**p-nested-disable-outer**

```
env -i HOME=$HOME PATH=$PATH USER=$USER TERM=xterm DIRECTOR_DISABLE=1 CLAUDE_CODE_DISABLE_NESTED_SESSION_ID=1 claude -p Run the Bash command: <SCRATCH>/canaries/bin/inner.sh p-nested-disable-inner  (use a 120000 ms timeout) then reply with the single word ok --model haiku --allowedTools Bash --settings <hooks-><SCRATCH>/canaries/cc/p-nested-disable-outer>  (cwd=<SCRATCH>/canaries/ws-cc5)
```

**i-nested-default-outer**

```
ptyrun.py 70 (fresh pty, no keystrokes, SIGHUP at the end) env -i HOME=$HOME PATH=$PATH USER=$USER TERM=xterm DIRECTOR_DISABLE=1 claude Run the Bash command: <SCRATCH>/canaries/bin/inner.sh i-nested-default-inner  (use a 120000 ms timeout) then reply with the single word ok --model haiku --allowedTools Bash --settings <hooks-><SCRATCH>/canaries/cc/i-nested-default-outer>  (cwd=<HOME>/dev/src/director)
```

**i-nested-disable-outer**

```
ptyrun.py 70 (fresh pty, no keystrokes, SIGHUP at the end) env -i HOME=$HOME PATH=$PATH USER=$USER TERM=xterm DIRECTOR_DISABLE=1 CLAUDE_CODE_DISABLE_NESTED_SESSION_ID=1 claude Run the Bash command: <SCRATCH>/canaries/bin/inner.sh i-nested-disable-inner  (use a 120000 ms timeout) then reply with the single word ok --model haiku --allowedTools Bash --settings <hooks-><SCRATCH>/canaries/cc/i-nested-disable-outer>  (cwd=<HOME>/dev/src/director)
```

## Entries

### O-CC1

**Observed.** The Bash tool's `CLAUDE_CODE_SESSION_ID` equals the hook payload's `session_id` at startup, at resume (`--resume` and `--continue`) and at fork, headless and interactive: seven runs (p-startup, p-resume, p-continue, p-resume-fork, i-startup, i-resume, i-resume-fork). The hook's own environment carries the same variable with the same value at every event of p-startup and of i-startup (all their env files are committed) and at SessionStart in the other five runs.

**Check.** For each of the seven runs, the placeholder under `.session_id` in the SessionStart payload, the one in the PostToolUse payload, the id after `SID=` in `.tool_response.stdout` (the shell's own echo of the variable) and the value of `CLAUDE_CODE_SESSION_ID` in the SessionStart env file are the same. For p-startup (eight events) and i-startup (seven events, SubagentStop included) every env file listed below holds that same placeholder; the other five runs keep the SessionStart env file only.

**Evidence.**

- `p-startup/payload.SessionStart.1.40780.json`: keys, `.session_id`
- `p-startup/payload.PostToolUse.1.40992.json`: keys, `.session_id`, `.tool_response.stdout`
- `p-startup/env.SessionStart.1.40780.txt`: `CLAUDE_CODE_SESSION_ID`
- `p-resume/payload.SessionStart.1.42069.json`: keys, `.session_id`
- `p-resume/payload.PostToolUse.1.42681.json`: keys, `.session_id`, `.tool_response.stdout`
- `p-resume/env.SessionStart.1.42069.txt`: `CLAUDE_CODE_SESSION_ID`
- `p-continue/payload.SessionStart.1.43383.json`: keys, `.session_id`
- `p-continue/payload.PostToolUse.1.43868.json`: keys, `.session_id`, `.tool_response.stdout`
- `p-continue/env.SessionStart.1.43383.txt`: `CLAUDE_CODE_SESSION_ID`
- `p-resume-fork/payload.SessionStart.1.44250.json`: keys, `.session_id`
- `p-resume-fork/payload.PostToolUse.1.44418.json`: keys, `.session_id`, `.tool_response.stdout`
- `p-resume-fork/env.SessionStart.1.44250.txt`: `CLAUDE_CODE_SESSION_ID`
- `i-startup/payload.SessionStart.1.45936.json`: keys, `.session_id`
- `i-startup/payload.PostToolUse.1.46170.json`: keys, `.session_id`, `.tool_response.stdout`
- `i-startup/env.SessionStart.1.45936.txt`: `CLAUDE_CODE_SESSION_ID`
- `i-resume/payload.SessionStart.1.47470.json`: keys, `.session_id`
- `i-resume/payload.PostToolUse.1.48195.json`: keys, `.session_id`, `.tool_response.stdout`
- `i-resume/env.SessionStart.1.47470.txt`: `CLAUDE_CODE_SESSION_ID`
- `i-resume-fork/payload.SessionStart.1.50228.json`: keys, `.session_id`
- `i-resume-fork/payload.PostToolUse.1.50482.json`: keys, `.session_id`, `.tool_response.stdout`
- `i-resume-fork/env.SessionStart.1.50228.txt`: `CLAUDE_CODE_SESSION_ID`
- `p-startup/env.UserPromptSubmit.1.40870.txt`: `CLAUDE_CODE_SESSION_ID`
- `p-startup/env.PreToolUse.1.40958.txt`: `CLAUDE_CODE_SESSION_ID`
- `p-startup/env.PostToolUse.1.40992.txt`: `CLAUDE_CODE_SESSION_ID`
- `p-startup/env.PreToolUse.2.41016.txt`: `CLAUDE_CODE_SESSION_ID`
- `p-startup/env.PostToolUse.2.41052.txt`: `CLAUDE_CODE_SESSION_ID`
- `p-startup/env.Stop.1.41105.txt`: `CLAUDE_CODE_SESSION_ID`
- `p-startup/env.SessionEnd.1.41139.txt`: `CLAUDE_CODE_SESSION_ID`
- `i-startup/env.UserPromptSubmit.1.46001.txt`: `CLAUDE_CODE_SESSION_ID`
- `i-startup/env.PreToolUse.1.46121.txt`: `CLAUDE_CODE_SESSION_ID`
- `i-startup/env.PostToolUse.1.46170.txt`: `CLAUDE_CODE_SESSION_ID`
- `i-startup/env.Stop.1.46279.txt`: `CLAUDE_CODE_SESSION_ID`
- `i-startup/env.SubagentStop.1.46363.txt`: `CLAUDE_CODE_SESSION_ID`
- `i-startup/env.SessionEnd.1.46985.txt`: `CLAUDE_CODE_SESSION_ID`

### O-CC2

**Observed.** SessionStart `source` is `startup` for a fresh `claude -p`, `resume` for `--resume <id>` and for `--continue` (the id is kept), and `fork` for `--resume <id> --fork-session` (a new id). The interactive runs report the same three values.

**Check.** Read `.source` and `.session_id` in the SessionStart payload of p-startup, p-resume, p-continue and p-resume-fork: `startup`, `resume`, `resume`, `fork`; the first three share one placeholder and the fork has another. The interactive runs i-startup, i-resume and i-resume-fork read `startup`, `resume`, `fork` the same way, and i-resume shares i-startup's placeholder while i-resume-fork does not. The command lines show `--resume`, `--continue` and `--fork-session`.

**Evidence.**

- `p-startup/payload.SessionStart.1.40780.json`: keys, `.session_id`, `.source`
- `p-resume/payload.SessionStart.1.42069.json`: keys, `.session_id`, `.source`
- `p-continue/payload.SessionStart.1.43383.json`: keys, `.session_id`, `.source`
- `p-resume-fork/payload.SessionStart.1.44250.json`: keys, `.session_id`, `.source`
- `i-startup/payload.SessionStart.1.45936.json`: keys, `.session_id`, `.source`
- `i-resume/payload.SessionStart.1.47470.json`: keys, `.session_id`, `.source`
- `i-resume-fork/payload.SessionStart.1.50228.json`: keys, `.session_id`, `.source`

### O-CC3

**Observed.** `CLAUDE_CODE_SESSION_ATTENDED` and `CLAUDE_CODE_ENTRYPOINT` are `0` and `sdk-cli` for `claude -p`, and `1` and `cli` for an interactive session. The committed env files show it at every event of one print-mode process (p-startup: SessionStart, UserPromptSubmit, PreToolUse, PostToolUse, Stop, SessionEnd) and of one interactive process (i-startup: the same events and SubagentStop), at SubagentStart and SubagentStop of p-subagent, and at SessionStart of the other runs; within p-startup and within i-startup the pair never differed between events. Print-mode runs report the pair at startup, resume and fork. No SubagentStart fired in the interactive runs.

**Check.** In every env file of p-startup (`0`, `sdk-cli`) and of i-startup (`1`, `cli`) the two names carry those values. In the SessionStart env file of p-resume, p-continue and p-resume-fork they are `0` and `sdk-cli`; in those of i-resume and i-resume-fork `1` and `cli`. The env files of p-subagent's SubagentStart and SubagentStop show `0` and `sdk-cli`. The `fired.log` of p-subagent has a SubagentStart line; those of i-startup, i-resume and i-resume-fork have none.

Scope: the committed env files cover all events of one print-mode and one interactive process; the other runs keep their SessionStart env file (p-subagent keeps its SubagentStart and SubagentStop ones).

**Evidence.**

- `p-startup/env.SessionStart.1.40780.txt`: `CLAUDE_CODE_SESSION_ATTENDED`, `CLAUDE_CODE_ENTRYPOINT`
- `p-resume/env.SessionStart.1.42069.txt`: `CLAUDE_CODE_SESSION_ATTENDED`, `CLAUDE_CODE_ENTRYPOINT`
- `p-continue/env.SessionStart.1.43383.txt`: `CLAUDE_CODE_SESSION_ATTENDED`, `CLAUDE_CODE_ENTRYPOINT`
- `p-resume-fork/env.SessionStart.1.44250.txt`: `CLAUDE_CODE_SESSION_ATTENDED`, `CLAUDE_CODE_ENTRYPOINT`
- `i-startup/env.SessionStart.1.45936.txt`: `CLAUDE_CODE_SESSION_ATTENDED`, `CLAUDE_CODE_ENTRYPOINT`
- `i-resume/env.SessionStart.1.47470.txt`: `CLAUDE_CODE_SESSION_ATTENDED`, `CLAUDE_CODE_ENTRYPOINT`
- `i-resume-fork/env.SessionStart.1.50228.txt`: `CLAUDE_CODE_SESSION_ATTENDED`, `CLAUDE_CODE_ENTRYPOINT`
- `p-startup/env.UserPromptSubmit.1.40870.txt`: `CLAUDE_CODE_SESSION_ATTENDED`, `CLAUDE_CODE_ENTRYPOINT`
- `p-startup/env.PreToolUse.1.40958.txt`: `CLAUDE_CODE_SESSION_ATTENDED`, `CLAUDE_CODE_ENTRYPOINT`
- `p-startup/env.PostToolUse.1.40992.txt`: `CLAUDE_CODE_SESSION_ATTENDED`, `CLAUDE_CODE_ENTRYPOINT`
- `p-startup/env.PreToolUse.2.41016.txt`: `CLAUDE_CODE_SESSION_ATTENDED`, `CLAUDE_CODE_ENTRYPOINT`
- `p-startup/env.PostToolUse.2.41052.txt`: `CLAUDE_CODE_SESSION_ATTENDED`, `CLAUDE_CODE_ENTRYPOINT`
- `p-startup/env.Stop.1.41105.txt`: `CLAUDE_CODE_SESSION_ATTENDED`, `CLAUDE_CODE_ENTRYPOINT`
- `p-startup/env.SessionEnd.1.41139.txt`: `CLAUDE_CODE_SESSION_ATTENDED`, `CLAUDE_CODE_ENTRYPOINT`
- `i-startup/env.UserPromptSubmit.1.46001.txt`: `CLAUDE_CODE_SESSION_ATTENDED`, `CLAUDE_CODE_ENTRYPOINT`
- `i-startup/env.PreToolUse.1.46121.txt`: `CLAUDE_CODE_SESSION_ATTENDED`, `CLAUDE_CODE_ENTRYPOINT`
- `i-startup/env.PostToolUse.1.46170.txt`: `CLAUDE_CODE_SESSION_ATTENDED`, `CLAUDE_CODE_ENTRYPOINT`
- `i-startup/env.Stop.1.46279.txt`: `CLAUDE_CODE_SESSION_ATTENDED`, `CLAUDE_CODE_ENTRYPOINT`
- `i-startup/env.SubagentStop.1.46363.txt`: `CLAUDE_CODE_SESSION_ATTENDED`, `CLAUDE_CODE_ENTRYPOINT`
- `i-startup/env.SessionEnd.1.46985.txt`: `CLAUDE_CODE_SESSION_ATTENDED`, `CLAUDE_CODE_ENTRYPOINT`
- `p-subagent/env.SubagentStart.1.42556.txt`: `CLAUDE_CODE_SESSION_ATTENDED`, `CLAUDE_CODE_ENTRYPOINT`
- `p-subagent/env.SubagentStop.1.43263.txt`: `CLAUDE_CODE_SESSION_ATTENDED`, `CLAUDE_CODE_ENTRYPOINT`
- `p-subagent/fired.log`: all lines (`.*`)
- `i-startup/fired.log`: all lines (`.*`)
- `i-resume/fired.log`: all lines (`.*`)
- `i-resume-fork/fired.log`: all lines (`.*`)

### O-CC4

**Observed.** `claude -p --resume <id>` of an id created interactively keeps the id and reports `0` and `sdk-cli`; the interactive runs of that id report `1` and `cli`.

**Check.** The `.session_id` of the SessionStart payload in p-resume-of-interactive is the placeholder of i-startup and i-resume, with `.source` `resume`. Its env file has `CLAUDE_CODE_SESSION_ATTENDED=0` and `CLAUDE_CODE_ENTRYPOINT=sdk-cli`, while the SessionStart env files of i-startup and i-resume have `1` and `cli`.

**Evidence.**

- `i-startup/payload.SessionStart.1.45936.json`: keys, `.session_id`, `.source`
- `i-startup/env.SessionStart.1.45936.txt`: `CLAUDE_CODE_SESSION_ATTENDED`, `CLAUDE_CODE_ENTRYPOINT`
- `i-resume/payload.SessionStart.1.47470.json`: keys, `.session_id`, `.source`
- `i-resume/env.SessionStart.1.47470.txt`: `CLAUDE_CODE_SESSION_ATTENDED`, `CLAUDE_CODE_ENTRYPOINT`
- `p-resume-of-interactive/payload.SessionStart.1.49881.json`: keys, `.session_id`, `.source`
- `p-resume-of-interactive/env.SessionStart.1.49881.txt`: `CLAUDE_CODE_SESSION_ATTENDED`, `CLAUDE_CODE_ENTRYPOINT`, `CLAUDE_CODE_SESSION_ID`

### O-CC5

**Observed.** A `claude -p` started from a Claude Code Bash tool got its own session id in all four arms: print-mode or interactive outer session, with and without `CLAUDE_CODE_DISABLE_NESTED_SESSION_ID=1` on the outer process. Its SessionStart says `startup`, with no `agent_id` and no parent field. Its own env file holds a session id of its own and `0` and `sdk-cli`, whatever the launching shell held.

**Check.** In each arm the `.session_id` placeholder of the inner SessionStart differs from the outer one, `.source` is `startup`, and the key list has no `agent_id` and no key naming a parent. `launching-shell-env.txt` (the environment of the Bash tool that started the inner run) holds the outer id in `CLAUDE_CODE_SESSION_ID` and, in the interactive arms, `1` and `cli`; the inner env file holds the inner id and `0` and `sdk-cli` in every arm. `CLAUDE_CODE_DISABLE_NESTED_SESSION_ID` is `1` in the two disable arms and unset in the two default arms (their outer command lines carry the variable the same way).

No committed file shows how the inner run was started: the inner runs have no `command.txt` of their own. By the run notes, a script not committed here ran `claude -p` with a prompt that echoes `INNER_SID=$CLAUDE_CODE_SESSION_ID`, `--model haiku`, `--allowedTools Bash` and a `--settings` file wiring the same hooks to a second capture directory.

**Evidence.**

- `p-nested-default-outer/payload.SessionStart.1.41864.json`: keys, `.session_id`
- `p-nested-default-inner/payload.SessionStart.1.42912.json`: keys, `.session_id`, `.source`
- `p-nested-default-inner/env.SessionStart.1.42912.txt`: `CLAUDE_CODE_SESSION_ATTENDED`, `CLAUDE_CODE_ENTRYPOINT`, `CLAUDE_CODE_SESSION_ID`
- `p-nested-default-inner/launching-shell-env.txt`: `CLAUDE_CODE_SESSION_ATTENDED`, `CLAUDE_CODE_ENTRYPOINT`, `CLAUDE_CODE_SESSION_ID`, `CLAUDE_CODE_DISABLE_NESTED_SESSION_ID`
- `p-nested-disable-outer/payload.SessionStart.1.41883.json`: keys, `.session_id`
- `p-nested-disable-inner/payload.SessionStart.1.42957.json`: keys, `.session_id`, `.source`
- `p-nested-disable-inner/env.SessionStart.1.42957.txt`: `CLAUDE_CODE_SESSION_ATTENDED`, `CLAUDE_CODE_ENTRYPOINT`, `CLAUDE_CODE_SESSION_ID`
- `p-nested-disable-inner/launching-shell-env.txt`: `CLAUDE_CODE_SESSION_ATTENDED`, `CLAUDE_CODE_ENTRYPOINT`, `CLAUDE_CODE_SESSION_ID`, `CLAUDE_CODE_DISABLE_NESTED_SESSION_ID`
- `i-nested-default-outer/payload.SessionStart.1.47404.json`: keys, `.session_id`
- `i-nested-default-inner/payload.SessionStart.1.48130.json`: keys, `.session_id`, `.source`
- `i-nested-default-inner/env.SessionStart.1.48130.txt`: `CLAUDE_CODE_SESSION_ATTENDED`, `CLAUDE_CODE_ENTRYPOINT`, `CLAUDE_CODE_SESSION_ID`
- `i-nested-default-inner/launching-shell-env.txt`: `CLAUDE_CODE_SESSION_ATTENDED`, `CLAUDE_CODE_ENTRYPOINT`, `CLAUDE_CODE_SESSION_ID`, `CLAUDE_CODE_DISABLE_NESTED_SESSION_ID`
- `i-nested-disable-outer/payload.SessionStart.1.47409.json`: keys, `.session_id`
- `i-nested-disable-inner/payload.SessionStart.1.48375.json`: keys, `.session_id`, `.source`
- `i-nested-disable-inner/env.SessionStart.1.48375.txt`: `CLAUDE_CODE_SESSION_ATTENDED`, `CLAUDE_CODE_ENTRYPOINT`, `CLAUDE_CODE_SESSION_ID`
- `i-nested-disable-inner/launching-shell-env.txt`: `CLAUDE_CODE_SESSION_ATTENDED`, `CLAUDE_CODE_ENTRYPOINT`, `CLAUDE_CODE_SESSION_ID`, `CLAUDE_CODE_DISABLE_NESTED_SESSION_ID`

### O-CC6

**Observed.** A subagent's SubagentStart, PreToolUse, PostToolUse and SubagentStop carry `agent_id` and `agent_type`; their `session_id` is the parent's. The subagent's shell prints the parent's `CLAUDE_CODE_SESSION_ID`. No SessionStart fires for the subagent. The parent's own tool hooks carry no `agent_id`.

**Check.** In p-subagent the SubagentStart, the subagent's PreToolUse and PostToolUse (the second ones of each event, with the `echo CHILD_SID=...` command) and the SubagentStop show one `AGENT-n` placeholder under `.agent_id`, `general-purpose` under `.agent_type`, and the SessionStart placeholder under `.session_id`. The PostToolUse `.tool_response.stdout` is `CHILD_SID=` followed by that same session placeholder. The first PreToolUse and PostToolUse (the parent's `Agent` tool call) have no `agent_id` key. `fired.log` has one SessionStart line.

**Evidence.**

- `p-subagent/fired.log`: all lines (`.*`)
- `p-subagent/payload.SessionStart.1.41866.json`: keys, `.session_id`
- `p-subagent/payload.PreToolUse.1.42506.json`: keys, `.session_id`, `.tool_name`
- `p-subagent/payload.PostToolUse.1.42558.json`: keys, `.session_id`, `.tool_name`
- `p-subagent/payload.SubagentStart.1.42556.json`: keys, `.session_id`, `.agent_id`, `.agent_type`
- `p-subagent/payload.PreToolUse.2.42793.json`: keys, `.session_id`, `.agent_id`, `.agent_type`, `.tool_name`, `.tool_input.command`
- `p-subagent/payload.PostToolUse.2.42968.json`: keys, `.session_id`, `.agent_id`, `.agent_type`, `.tool_name`, `.tool_input.command`, `.tool_response.stdout`
- `p-subagent/payload.SubagentStop.1.43263.json`: keys, `.session_id`, `.agent_id`, `.agent_type`

### O-CC7

**Observed.** A top-level `--agent` session (headless) carries `agent_type` on each of the six payloads captured and no `agent_id`.

**Check.** In p-agentflag each of the six payloads (SessionStart, UserPromptSubmit, PreToolUse, PostToolUse, Stop, SessionEnd) has `.agent_type` equal to `general-purpose` and no `agent_id` key in its key list. The command line shows `--agent general-purpose`.

**Evidence.**

- `p-agentflag/payload.SessionStart.1.41869.json`: keys, `.agent_type`
- `p-agentflag/payload.UserPromptSubmit.1.42334.json`: keys, `.agent_type`
- `p-agentflag/payload.PreToolUse.1.42454.json`: keys, `.agent_type`
- `p-agentflag/payload.PostToolUse.1.42489.json`: keys, `.agent_type`
- `p-agentflag/payload.Stop.1.42711.json`: keys, `.agent_type`
- `p-agentflag/payload.SessionEnd.1.42872.json`: keys, `.agent_type`

### O-CC8

**Observed.** The hook `cwd` follows a Bash `cd` (headless, p-startup): PostToolUse of the `cd` call and every later hook of that run carry the new directory.

**Check.** In p-startup the first PreToolUse `.cwd` is `<SCRATCH>/canaries/ws-cc`; the `.tool_input.command` of that call starts with `cd sub`. The PostToolUse of that call and the later PreToolUse, PostToolUse, Stop and SessionEnd all have `.cwd` `<SCRATCH>/canaries/ws-cc/sub`.

**Evidence.**

- `p-startup/payload.PostToolUse.1.40992.json`: keys, `.cwd`, `.tool_input.command`
- `p-startup/payload.PreToolUse.1.40958.json`: keys, `.cwd`, `.tool_input.command`
- `p-startup/payload.PreToolUse.2.41016.json`: keys, `.cwd`, `.tool_input.command`
- `p-startup/payload.PostToolUse.2.41052.json`: keys, `.cwd`, `.tool_input.command`
- `p-startup/payload.Stop.1.41105.json`: keys, `.cwd`
- `p-startup/payload.SessionEnd.1.41139.json`: keys, `.cwd`

### O-CC9

**Observed.** `session_title` is delivered at SessionStart when the session is named with `-n`, and again at `resume` and `fork` without the flag. The two sessions started without `-n` have no such key.

**Check.** `.session_title` in the SessionStart payload reads `canary-named-p` in p-startup, p-resume, p-continue and p-resume-fork, and `canary-named-i` in i-startup, i-resume and i-resume-fork; only the two startup command lines carry `-n`. The key lists of the SessionStart payloads of p-subagent and p-agentflag, which were started without `-n`, have no `session_title`.

**Evidence.**

- `p-startup/payload.SessionStart.1.40780.json`: keys, `.session_title`
- `p-resume/payload.SessionStart.1.42069.json`: keys, `.session_title`
- `p-continue/payload.SessionStart.1.43383.json`: keys, `.session_title`
- `p-resume-fork/payload.SessionStart.1.44250.json`: keys, `.session_title`
- `i-startup/payload.SessionStart.1.45936.json`: keys, `.session_title`
- `i-resume/payload.SessionStart.1.47470.json`: keys, `.session_title`
- `i-resume-fork/payload.SessionStart.1.50228.json`: keys, `.session_title`
- `p-agentflag/payload.SessionStart.1.41869.json`: keys
- `p-subagent/payload.SessionStart.1.41866.json`: keys

### O-CC10

**Observed.** An interactive session fires a `SubagentStop` carrying an `agent_id` (and an empty `agent_type`) after its `Stop`, with no SubagentStart; the prompt of these runs asks for one Bash command and allows only the Bash tool (see the command lines). The print-mode runs that start no subagent fire none.

**Check.** In the `fired.log` of i-startup, i-resume and i-resume-fork there is one `Stop`, the line after it is `SubagentStop`, and there is no SubagentStart line; the SubagentStop payload has an `AGENT-n` placeholder under `.agent_id` (a different one in each run), `.agent_type` empty, and its `.session_id` is the run's own. The `fired.log` of p-startup, p-resume, p-continue, p-resume-fork, p-resume-of-interactive and p-agentflag (print mode, no subagent asked for) have no SubagentStop line.

**Evidence.**

- `p-startup/fired.log`: all lines (`.*`)
- `i-startup/fired.log`: all lines (`.*`)
- `i-startup/payload.SubagentStop.1.46363.json`: keys, `.session_id`, `.agent_id`, `.agent_type`
- `i-resume/fired.log`: all lines (`.*`)
- `i-resume/payload.SubagentStop.1.48636.json`: keys, `.session_id`, `.agent_id`, `.agent_type`
- `i-resume-fork/fired.log`: all lines (`.*`)
- `i-resume-fork/payload.SubagentStop.1.50672.json`: keys, `.session_id`, `.agent_id`, `.agent_type`
- `p-resume/fired.log`: all lines (`.*`)
- `p-continue/fired.log`: all lines (`.*`)
- `p-resume-fork/fired.log`: all lines (`.*`)
- `p-resume-of-interactive/fired.log`: all lines (`.*`)
- `p-agentflag/fired.log`: all lines (`.*`)

### O-CC11

**Observed.** SessionEnd fires for a print-mode run, about 0.4 s after its Stop.

**Check.** Subtract the `Stop` stamp from the `SessionEnd` stamp in each `fired.log`: p-startup 0.415 s, p-resume-fork 0.417 s, p-resume-of-interactive 0.409 s and p-agentflag 0.444 s. The two resumed runs, p-resume and p-continue, show about 2.2 s, so the 0.4 s figure holds for the fresh, forked, headless-resume-of-interactive and `--agent` runs, not for these two.

Divergence from the table row: it says about 0.4 s for a print-mode run; the committed stamps show that for four runs and about 2.2 s for the two `--resume <id>` and `--continue` runs.

**Evidence.**

- `p-startup/fired.log`: all lines (`.*`)
- `p-resume/fired.log`: all lines (`.*`)
- `p-continue/fired.log`: all lines (`.*`)
- `p-resume-fork/fired.log`: all lines (`.*`)
- `p-resume-of-interactive/fired.log`: all lines (`.*`)
- `p-agentflag/fired.log`: all lines (`.*`)
