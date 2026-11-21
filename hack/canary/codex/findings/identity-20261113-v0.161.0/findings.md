# Identity canary findings: Codex CLI 0.161.0

Sanitized evidence for the observations O-CX1 to O-CX4 of the workstream identity design (spec section 9.7.1), from live runs on 2026-11-13. This directory is evidence the identity spec cites, not a baseline: it is never pruned and `hack/canary/last-tested.json` does not point at it.

## Version

Harness version: Codex CLI 0.161.0 (the banner line of `exec-startup/stderr.txt`).

**Evidence.**

- `exec-startup/stderr.txt`: lines matching `^OpenAI Codex v`

## Runs

The committed files hold no hook capture (no `fired.log`, no payload, no env file); by the run notes, which are not committed, no hook fired because the scratch hooks were untrusted. Every fact below comes from rollout line 1 (the session metadata line of each rollout file) or from the output of commands the agent ran in its tool shell (lines of `stderr.txt` and `stdout.txt`). Runs used a scratch `CODEX_HOME` and a clean environment. A rollout line 1 file keeps the type and `payload_keys` always: `payload_keys` lists the payload's key names (the instruction and account fields among them are listed by name only; their values are not in the files and the committed files never hold them).

## How to read the files

- A file is named `RUN/FILE`; RUN is the name of the capture run's directory (the rollout line 1 files sit in `rollout-line1/`).
- A placeholder such as `UUID-1` stands for one raw id. Placeholders are keyed by the raw value, never by the field: the same id has the same placeholder in every file, field and line of this directory (payload field, env value, tool output, file name), and different ids have different placeholders. `UUID-n` is a full UUID, `UUIDV7-n` a UUID with version 7 (Codex thread ids), `SES-n` an OpenCode `ses_` id, `AGENT-n` a Claude Code agent id. `<HOME>`, `<TMP>` and `<SCRATCH>` replace the home, temp and session-scratch path prefixes. The only absolute paths left start with a placeholder (the capture-time `<scratch>`, `<private>`, `<ws>`, `<sandbox>` and `<iso>` are the same kind) or with a public system root (`/opt/homebrew`, `/usr`, `/bin`, `/sbin`, `/System`, `/dev/null`, as in a `PATH` or a redirect); `hack/canary/leakcheck.sh` fails on any other absolute path (also one glued to other text, as in an attached option or a redirect), on any parent-directory (two-dot) path component, and on any symbolic link.
- A JSON file keeps its full top-level key list. A value that no entry cites is `<redacted>`, so a missing key (no `agent_id`, no `session_title`) is read from the key list.
- This directory holds no `fired.log`, hook payload or env file, so there is no firing order to read here.
- `manifest.json` is the allowlist that produced the files; `hack/canary/sanitize.sh <raw-captures-dir> <this-dir>` regenerates them byte for byte (all or nothing, and any other file in this directory is removed) and prints the kept field and line list, and `hack/canary/sanitize.sh --check <this-dir>` checks that this file names every kept item, that every file the manifest produces is present, that the directory holds no file the manifest does not produce, that nothing in it is a symbolic link, and that this file cites no script internals (only files of this directory and the commands `sanitize.sh` and `leakcheck.sh`). The raw captures are private and are not in the repository.

## Commands

The sanitized command line of each run. Runs start from a clean environment (`env -i` with the variables shown). Prompts are the test prompts; paths are placeholders.

**exec-startup**

```
env -i HOME=$HOME PATH=$PATH USER=$USER TERM=xterm DIRECTOR_DISABLE=1 CODEX_HOME=<scratch>/codex-home codex exec --sandbox workspace-write -C <SCRATCH>/canaries/ws-cx Run the shell command: echo TID=$CODEX_THREAD_ID   then reply with the single word ok
```

**exec-resume**

```
env -i HOME=$HOME PATH=$PATH USER=$USER TERM=xterm DIRECTOR_DISABLE=1 CODEX_HOME=<scratch>/codex-home codex exec resume UUIDV7-1 Run the shell command: env | grep -E "^CODEX_" | grep -viE "key|token|secret" | sort   then reply with the single word ok
```

**exec-fork**

```
env -i HOME=$HOME PATH=$PATH USER=$USER TERM=xterm DIRECTOR_DISABLE=1 CODEX_HOME=<scratch>/codex-home codex exec fork UUIDV7-1 Run the shell command: env | grep -E "^CODEX_" | grep -viE "key|token|secret" | sort   then reply with the single word ok
```

**exec-subagent**

```
env -i HOME=$HOME PATH=$PATH USER=$USER TERM=xterm DIRECTOR_DISABLE=1 CODEX_HOME=<scratch>/codex-home codex exec --sandbox workspace-write -C <SCRATCH>/canaries/ws-cx Spawn one subagent (sub-agent / child thread) and have it run the shell command: echo CHILD_TID=$CODEX_THREAD_ID . Wait for it, then run yourself: echo PARENT_TID=$CODEX_THREAD_ID . Then reply with both lines.
```

## Entries

### O-CX1

**Observed.** `codex exec fork <id>` ran (the command line of exec-fork, and a `session id:` line of its own). The fork's own rollout line 1 has `source` `exec`, `thread_source` `user`, `originator` `codex_exec`, a new `id` equal to `session_id`, and `forked_from_id`.

**Check.** In the fork's line-1 file `.payload.id` and `.payload.session_id` are one placeholder, different from the original thread's; `.payload.forked_from_id` is the original thread's placeholder (the `.payload.id` of the startup line-1 file). `.payload.source`, `.payload.thread_source` and `.payload.originator` read `exec`, `user`, `codex_exec`. The fork run's `session id:` line is the fork's placeholder, and its command line is `codex exec fork` followed by the original id.

**Evidence.**

- `exec-fork/stderr.txt`: lines matching `^session id: `; lines matching `^CODEX_THREAD_ID=`
- `rollout-line1/rollout-2026-11-13T09-22-49-UUIDV7-2.line1.json`: keys, `.payload.id`, `.payload.session_id`, `.payload.forked_from_id`, `.payload.source`, `.payload.thread_source`, `.payload.originator`

### O-CX2

**Observed.** `codex exec resume <id>` keeps the thread id: the run reports the original id. By the run notes it also appended to the same rollout, with line 1 and the thread id unchanged; the committed files show the id and the intact line 1 of the original rollout, not the append.

**Check.** The resume run's `session id:` line and its shell's `CODEX_THREAD_ID` are the original thread's placeholder (the startup run's), and its command line names that id after `exec resume`. Line 1 of the original rollout, in the startup line-1 file, still has `.payload.id` and `.payload.session_id` equal, and `.payload.source` `exec`.

Support is partial: the committed files show that the resume reports the original id and that the original rollout's line 1 is intact. That the resume appended to the same file (no new rollout) and that line 1 stayed a single `session_meta` line are not shown by any committed file; the captured line-1 set holds four rollouts (startup, fork, subagent parent, subagent child), none for the resume run, which is consistent with an append but is not a proof.

**Evidence.**

- `exec-startup/stderr.txt`: lines matching `^session id: `
- `exec-resume/stderr.txt`: lines matching `^session id: `; lines matching `^CODEX_THREAD_ID=`
- `rollout-line1/rollout-2026-11-13T09-22-27-UUIDV7-1.line1.json`: keys, `.payload.id`, `.payload.session_id`, `.payload.source`, `.payload.thread_source`, `.payload.originator`

### O-CX3

**Observed.** A subagent has its own rollout. Its line 1 has its own `id`; `session_id` and `parent_thread_id` equal the parent's id; `source` is `{subagent: ...}`; `thread_source` is `subagent`; `originator` is `codex_exec` under an exec parent.

**Check.** In the child's line-1 file `.payload.id` is a placeholder of its own, while `.payload.session_id`, `.payload.parent_thread_id` and `.payload.source.subagent.thread_spawn.parent_thread_id` are one placeholder, the `.payload.id` of the parent's line-1 file. `.payload.thread_source` is `subagent` and `.payload.originator` is `codex_exec`. The parent run's `session id:` line is the parent's placeholder, and the two lines of `exec-subagent/stdout.txt` show a child and a parent placeholder that differ.

**Evidence.**

- `exec-subagent/stderr.txt`: lines matching `^session id: `; lines matching `^PARENT_TID=`
- `exec-subagent/stdout.txt`: lines matching `^(CHILD|PARENT)_TID=`
- `rollout-line1/rollout-2026-11-13T09-22-54-UUIDV7-3.line1.json`: keys, `.payload.id`, `.payload.session_id`
- `rollout-line1/rollout-2026-11-13T09-23-02-UUIDV7-4.line1.json`: keys, `.payload.id`, `.payload.session_id`, `.payload.parent_thread_id`, `.payload.source.subagent.thread_spawn.parent_thread_id`, `.payload.source.subagent.thread_spawn.depth`, `.payload.thread_source`, `.payload.originator`

### O-CX4

**Observed.** The tool shell's `CODEX_THREAD_ID` equals rollout line 1's `id` at startup, after `exec resume` and in an `exec fork`. In a subagent's shell it is the child's own thread id.

**Check.** Startup: the `TID=` line of `exec-startup/stderr.txt` is the placeholder of the startup line 1's `.payload.id`. Resume: the `CODEX_THREAD_ID=` line is that same placeholder. Fork: the `CODEX_THREAD_ID=` line is the fork's own placeholder, the `.payload.id` of the fork's line 1, not the original. Subagent: `CHILD_TID=` is the child's line-1 `.payload.id` and `PARENT_TID=` is the parent's, and the two differ.

**Evidence.**

- `exec-startup/stderr.txt`: lines matching `^session id: `; lines matching `^TID=`
- `exec-resume/stderr.txt`: lines matching `^session id: `; lines matching `^CODEX_THREAD_ID=`
- `exec-fork/stderr.txt`: lines matching `^session id: `; lines matching `^CODEX_THREAD_ID=`
- `exec-subagent/stderr.txt`: lines matching `^session id: `; lines matching `^PARENT_TID=`
- `exec-subagent/stdout.txt`: lines matching `^(CHILD|PARENT)_TID=`
- `rollout-line1/rollout-2026-11-13T09-22-27-UUIDV7-1.line1.json`: keys, `.payload.id`
- `rollout-line1/rollout-2026-11-13T09-22-49-UUIDV7-2.line1.json`: keys, `.payload.id`
- `rollout-line1/rollout-2026-11-13T09-22-54-UUIDV7-3.line1.json`: keys, `.payload.id`
- `rollout-line1/rollout-2026-11-13T09-23-02-UUIDV7-4.line1.json`: keys, `.payload.id`
