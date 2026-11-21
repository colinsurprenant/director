# Identity canary findings: Copilot CLI 1.0.111

Sanitized evidence for the observations O-CP1 to O-CP4 of the workstream identity design (spec section 9.7.1), from live runs on 2026-11-13. This directory is evidence the identity spec cites, not a baseline: it is never pruned and `hack/canary/last-tested.json` does not point at it.

## Version

Harness version: Copilot CLI runtime 1.0.111, as the hook environment reports it (`COPILOT_CLI_BINARY_VERSION` in `p-shellsid/env.SessionStart.1.*.txt`). The run notes (not a committed file) add that the `copilot` launcher on the machine reported 1.0.88 and that its `COPILOT_CLI_PATH` pointed at a 1.0.80 install; the runtime that ran is the 1.0.111 one.

**Evidence.**

- `p-shellsid/env.SessionStart.1.61061.txt`: `COPILOT_CLI_BINARY_VERSION`

## Runs

Runs used a scratch `COPILOT_HOME` holding one user-level hooks file with PascalCase event names (the shape Director installs) and a clean environment with `DIRECTOR_DISABLE=1`; no credential was copied. They were prompt-mode runs (`-p`). The run script, the hooks file and the logger of the 2026-11-13 runs are not committed here: the logger was a private one that wrote the old layout (an epoch stamp, pid, ppid and cwd in `fired.log`; the environment variables with eight harness-related prefixes as `NAME=value` lines; described from the raw captures, which are not in the repository), which the sanitizer reads.

## How to read the files

- A file is named `RUN/FILE`; RUN is the name of the capture run's directory.
- A placeholder such as `UUID-1` stands for one raw id. Placeholders are keyed by the raw value, never by the field: the same id has the same placeholder in every file, field and line of this directory (payload field, env value, tool output, file name), and different ids have different placeholders. `UUID-n` is a full UUID, `UUIDV7-n` a UUID with version 7 (Codex thread ids), `SES-n` an OpenCode `ses_` id, `AGENT-n` a Claude Code agent id. `<HOME>`, `<TMP>` and `<SCRATCH>` replace the home, temp and session-scratch path prefixes. The only absolute paths left start with a placeholder (the capture-time `<scratch>`, `<private>`, `<ws>`, `<sandbox>` and `<iso>` are the same kind) or with a public system root (`/opt/homebrew`, `/usr`, `/bin`, `/sbin`, `/System`, `/dev/null`, as in a `PATH` or a redirect); `hack/canary/leakcheck.sh` fails on any other absolute path (also one glued to other text, as in an attached option or a redirect), on any parent-directory (two-dot) path component, and on any symbolic link.
- A JSON file keeps its full top-level key list. A value that no entry cites is `<redacted>`, so a missing key (no `agent_id`, no `session_title`) is read from the key list.
- `fired.log` has one `<ISO UTC> <Event>` line per firing, in firing order; a stamp with milliseconds comes from a capture that had them. The Nth `<Event>` line of a `fired.log` goes with the file `payload.<Event>.N.*` of the same run. What was verified: the raw 2026-11-13 `fired.log` lines carried the hook's `pid=`, and for every event of every raw Copilot run that has a `fired.log` (32 lines in 4 runs) the Nth line of an event named the pid in the name of `payload.<Event>.N.<pid>.json`, with no payload file left without its line. That check was made on the raw captures, which are not in the repository, and the committed `fired.log` no longer carries the pid. A capture made by a current Claude Code, Codex or Copilot logger writes the hook's pid as a third field of each line, `<ISO UTC> <Event> <pid>`, and a line goes with the payload file whose name has that event and that pid (the Cursor and OpenCode recorders still write two fields); a line with two fields can be matched to a payload file by count only, as the committed lines above were.
- An env file lists only the names an entry cites, as `set NAME=<value>` or `unset NAME`.
- `manifest.json` is the allowlist that produced the files; `hack/canary/sanitize.sh <raw-captures-dir> <this-dir>` regenerates them byte for byte (all or nothing, and any other file in this directory is removed) and prints the kept field and line list, and `hack/canary/sanitize.sh --check <this-dir>` checks that this file names every kept item, that every file the manifest produces is present, that the directory holds no file the manifest does not produce, that nothing in it is a symbolic link, and that this file cites no script internals (only files of this directory and the commands `sanitize.sh` and `leakcheck.sh`). The raw captures are private and are not in the repository.

## Commands

The sanitized command line of each run. Runs start from a clean environment (`env -i` with the variables shown). Prompts are the test prompts; paths are placeholders.

**p-subagent**

```
env -i HOME=$HOME PATH=$PATH USER=$USER TERM=xterm DIRECTOR_DISABLE=1 COPILOT_HOME=<scratch>/copilot-home copilot -p Use the task tool to launch one general-purpose subagent with the instruction: "Run exactly this shell command: echo child-canary  and report its output". When it returns, run yourself exactly: echo parent-canary . Then reply with the single word ok. --allow-tool=shell(echo:*) --model auto --auto-tier balance   (cwd=ws-cp, user-level hooks in <scratch>/copilot-home/hooks/canary.json; no credentials copied)
```

**p-shellsid**

```
env -i HOME=$HOME PATH=$PATH USER=$USER TERM=xterm DIRECTOR_DISABLE=1 COPILOT_HOME=<scratch>/copilot-home copilot -p Run exactly this shell command: printenv COPILOT_AGENT_SESSION_ID    then reply with the single word ok --allow-tool=shell(printenv:*) --model auto --auto-tier balance   (cwd=ws-cp, user-level hooks in <scratch>/copilot-home/hooks/canary.json; no credentials copied)
```

**p-startup3**

```
env -i HOME=$HOME PATH=$PATH USER=$USER TERM=xterm DIRECTOR_DISABLE=1 COPILOT_HOME=<scratch>/copilot-home copilot -p Run exactly this shell command: echo hello-canary   then reply with the single word ok --allow-tool=shell(echo:*) --model auto --auto-tier balance -n canary-named-cp   (cwd=ws-cp, user-level hooks in <scratch>/copilot-home/hooks/canary.json; no credentials copied)
```

## Entries

### O-CP1

**Observed.** A subagent's UserPromptSubmit, PreToolUse, PostToolUse and Stop carry `agent_id`, `agent_type` and `parent_agent_id`, and their `session_id` equals the `agent_id`. The parent's hooks carry no `agent_id`. The subagent's end fires a plain `Stop` (with `agent_id`) and then a `SubagentStop`; no SessionStart and no SessionEnd fire for it.

**Check.** In p-subagent the four subagent payloads (the second UserPromptSubmit, the second PreToolUse, the first PostToolUse and the first Stop) show one placeholder under `.session_id` and under `.agent_id`, a second placeholder under `.parent_agent_id` (the parent session's, the `.session_id` of the SessionStart payload), and `general-purpose` under `.agent_type`. The parent's payloads (the first UserPromptSubmit, the first and third PreToolUse, the second and third PostToolUse, the second Stop, the SessionEnd) have no `agent_id` key and the parent placeholder as `.session_id`. The SubagentStop payload has the parent placeholder as `.session_id` and the child's as `.agent_id`. In `fired.log` the first `Stop` line is followed by the `SubagentStop` line, and there is one SessionStart line and one SessionEnd line; the SessionStart and SessionEnd payloads both carry the parent's id.

**Evidence.**

- `p-subagent/fired.log`: all lines (`.*`)
- `p-subagent/payload.SessionStart.1.59777.json`: keys, `.session_id`
- `p-subagent/payload.UserPromptSubmit.1.59794.json`: keys, `.session_id`
- `p-subagent/payload.PreToolUse.1.59853.json`: keys, `.session_id`, `.tool_name`
- `p-subagent/payload.PostToolUse.2.60074.json`: keys, `.session_id`, `.tool_name`
- `p-subagent/payload.PreToolUse.3.60121.json`: keys, `.session_id`, `.tool_name`
- `p-subagent/payload.PostToolUse.3.60139.json`: keys, `.session_id`, `.tool_name`
- `p-subagent/payload.Stop.2.60198.json`: keys, `.session_id`
- `p-subagent/payload.SessionEnd.1.60215.json`: keys, `.session_id`
- `p-subagent/payload.UserPromptSubmit.2.59889.json`: keys, `.session_id`, `.agent_id`, `.agent_type`, `.parent_agent_id`
- `p-subagent/payload.PreToolUse.2.59941.json`: keys, `.session_id`, `.agent_id`, `.agent_type`, `.parent_agent_id`, `.tool_name`
- `p-subagent/payload.PostToolUse.1.59993.json`: keys, `.session_id`, `.agent_id`, `.agent_type`, `.parent_agent_id`, `.tool_name`
- `p-subagent/payload.Stop.1.60040.json`: keys, `.session_id`, `.agent_id`, `.agent_type`, `.parent_agent_id`
- `p-subagent/payload.SubagentStop.1.60057.json`: keys, `.session_id`, `.agent_id`, `.agent_type`, `.parent_agent_id`

### O-CP2

**Observed.** `SubagentStart` has its own shape: `sessionId`, no `hook_event_name`, no `session_id`.

**Check.** Read the key list of the SubagentStart payload of p-subagent: it contains `sessionId` and has neither `hook_event_name` nor `session_id`; compare the key list of any other payload of that run, which has both. Its other keys are `timestamp`, `cwd`, `transcriptPath`, `agentName`, `agent_id`, `agent_type`, `parent_agent_id`.

**Evidence.**

- `p-subagent/payload.SubagentStart.1.59872.json`: keys

### O-CP3

**Observed.** Among the hook environment's variables whose names begin with `CLAUDE`, `CODEX`, `OPENCODE`, `COPILOT`, `GITHUB_COPILOT`, `DIRECTOR`, `ANTHROPIC` or `OPENAI`, none is a session id variable. The agent's shell has `COPILOT_AGENT_SESSION_ID`, equal to the hook `session_id`.

**Check.** In `p-shellsid`, the committed name list of the SessionStart hook environment holds every name that begins with one of those eight prefixes, and none of them contains `SESSION`. The list is those names only: the 2026-11-13 logger kept only variables with those prefixes, so no other name was captured and the claim covers those prefixes and nothing else. The run's shell command was `printenv COPILOT_AGENT_SESSION_ID`: the PostToolUse `.tool_result.text_result_for_llm` starts with a placeholder that is the `.session_id` of the same payload and of the SessionStart payload.

**Evidence.**

- `p-shellsid/envnames.SessionStart.1.61061.txt`: names matching `^(CLAUDE|CODEX|OPENCODE|COPILOT|GITHUB_COPILOT|DIRECTOR|ANTHROPIC|OPENAI)`
- `p-shellsid/payload.SessionStart.1.61061.json`: keys, `.session_id`
- `p-shellsid/payload.PreToolUse.1.61137.json`: keys, `.tool_input.command`
- `p-shellsid/payload.PostToolUse.1.61189.json`: keys, `.session_id`, `.tool_input.command`, `.tool_result.text_result_for_llm`

### O-CP4

**Observed.** A session name given with `-n` appears in none of the six hook payloads of the run (prompt mode).

**Check.** The command line of `p-startup3` carries `-n canary-named-cp`. The key lists of its six payloads (SessionStart, UserPromptSubmit, PreToolUse, PostToolUse, Stop, SessionEnd, the six events of its `fired.log`) have no key that could hold a name. The values are redacted in the committed files, so the committed files do not show the second half: the manifest requires, for each of the six payloads, that the literal `canary-named-cp` does not occur in the raw file (`absent`), and the sanitizer stops if it does. It was run on the raw captures and printed `absent "canary-named-cp": not found in the raw file` for each of the six payloads; only a re-run on the raw captures repeats that.

**Evidence.**

- `p-startup3/fired.log`: all lines (`.*`)
- `p-startup3/payload.SessionStart.1.59295.json`: keys
- `p-startup3/payload.UserPromptSubmit.1.59313.json`: keys
- `p-startup3/payload.PreToolUse.1.59369.json`: keys
- `p-startup3/payload.PostToolUse.1.59422.json`: keys
- `p-startup3/payload.Stop.1.59477.json`: keys
- `p-startup3/payload.SessionEnd.1.59494.json`: keys
