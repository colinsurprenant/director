# 11. Risks and technical debt

Accepted limitations and known weak points, each with the reason it is accepted.

## Concurrency: shared-write surfaces and known races

Many short-lived processes write shared files at the same time: several `director` commands, and one hook process per tool call. This section records how each shared file is written and which races are known. Of these files the event log is the system of record. The fleet rows, the health log, the nudge files and the render manifest hold liveness and health data. The identity files, the CHARTER, `.director/.gitignore` and the installer files are durable configuration, and a bad write there is not telemetry loss: the persisted repo key and workstream id decide which log and workstream an event is routed to, and the CHARTER is injected into sessions.

A concurrency audit on 2026-07-02, prompted by the marker race found in PR #6, examined the event log, the health log, the fleet rows and the two nudge files. It accepted some of the races it found as benign, and queued a fix for the tool counter, which has since landed. Later review found cases its reasoning did not cover; they are stated under [Known races](#known-races). The audit has not been redone, so its verdicts are provisional, and this section does not restate them as settled. Redoing it is open work.

A new shared-write surface needs its own row here.

### How each surface is written

| Surface | Write | Code |
|---|---|---|
| Event log | one line per event, in a single `O_APPEND` write | `Store.Append`, `internal/event/store.go` |
| Hook health log | one line per record, in a single `O_APPEND` write | `internal/hook/health.go` |
| Fleet rows (the hooks write them; no command does) | a temp file, renamed into place | `internal/fleet/fleet.go` |
| Flush-nudge counter (opt-in, `DIRECTOR_FLUSH_NUDGE_EVERY`) | appends one byte; the count is the file size | `bumpToolCounter`, `internal/hook/posttooluse.go` |
| Handoff-nudge marker (opt-in, `DIRECTOR_HANDOFF_NUDGE_TOKENS`) | created with `O_EXCL`, removed to re-arm | `internal/hook/handoffnudge.go` |
| Render manifest | a temp file, renamed into place | `WriteManifest`, `internal/render/render.go` |
| Identity files (the repo key and `.director/workstream-id`) | a plain `os.WriteFile`, after a check that the file is not a symlink (a process that swaps it in between is not covered) | `readState` and `persist`, `internal/identity/repokey.go` |
| `.director/.gitignore` | an exclusive create, then a guarded completion | `ensureStateIgnored`, `internal/identity/gitignore.go` |
| CHARTER scaffold | an exclusive create, then a write | `internal/adopt/adopt.go` |
| Files `director install` and `director uninstall` manage | written by a command the user runs, not by hooks | `internal/install/` |

What the mechanism gives, and no more:

- A single `O_APPEND` write per line means concurrent appenders neither interleave nor drop records on a local filesystem. A networked filesystem such as NFS does not guarantee this, and a networked hub is a known v1 limitation.
- On filesystems with atomic rename, a reader sees a complete fleet row or render manifest. The last rename wins.
- A counter that is a file size does not lose an increment when bumps run concurrently. A counter that reads, parses and rewrites a number would.
- A plain `os.WriteFile` gives neither property: two writers can interleave, and a reader can see a truncated file.

This table comes from a search of the non-test code for file writes. Treat it as a starting point, not as proof that nothing else writes. The identity files, `.director/.gitignore`, the CHARTER scaffold and the installer files have never been analysed for races.

### Known races

**Heartbeat lost update.** `fleet.Heartbeat` reads a row, stamps the heartbeat and rewrites the row, without comparing against what is stored. Two concurrent heartbeats normally stamp about the same time, so either order gives the same picture. A heartbeat that stalls between its read and its write overwrites a newer one with its older timestamp, so a busy session can look staler than it is to the count of sibling sessions until its next heartbeat.

**Archive against a straggling heartbeat.** `Heartbeat` is create-or-update, so one that writes after `Done` archived the row re-creates it as a ghost. If the heartbeat had read the row before the archive, the ghost keeps its branch and directory. If it found no row, the ghost is bare: it carries no branch or directory. Either way the ghost counts as a live session for four hours after its last heartbeat (`IdleAfter` in `internal/render/status.go`, applied by `fleet.LiveSessions` in `internal/fleet/liveness.go`): a session that starts on the same checkout in that window is told `⚠ N other live session(s) on this checkout`, and gets an `## Other sessions` note, for a sibling that is not there. No timer removes a row, and only the owning session archives one: its next allowed Stop or its SessionEnd hook, if either has yet to run (`internal/hook/stop.go`, `internal/hook/sessionend.go`). No verb archives rows and `fleet.DoneWorkstream` has no caller, so a ghost whose session has already ended stays in `fleet/` for good, and is ignored after the four hours. The audit judged this race close to unreachable on the premise that Claude Code blocks on PostToolUse hooks before a turn can end. That premise has not been re-verified.

**Bare rows are common, not exceptional.** The Stop hook archives the session's row each time a turn is allowed to end (`markFleetDone` in `internal/hook/stop.go`), and the next tool call's heartbeat re-creates it without branch or directory. From a session's second turn until its next session start, its row is bare. (Not on Antigravity CLI, where the first model call of every turn registers the row whole.) Nothing reads a row's branch or directory today: the count of sibling sessions looks only at the checkout's workstream and the heartbeat age, and the branch-gone check (`fleet.BranchAlive`) is called only by the retired status renderer (`internal/render/status.go`), which no verb runs. A bare row therefore costs nothing now, and it would matter again to any view that applied that check. Issue #30 tracks the fleet row lifecycle.

**Fleet rows no longer have a second writer.** A session's row is written only by that session's hooks (SessionStart, or on Antigravity CLI the first PreInvocation of a turn; each PostToolUse; Stop; SessionEnd). Three cases used to add other writers, and none is left: no verb archives other sessions' rows (`done` is gone, and `fleet.DoneWorkstream` has no caller), no verb writes the fixed `manual` row (`register` and `heartbeat` are gone), and `adopt` writes no `adopt` row (`ManualUUID` and `AdoptUUID` in `internal/fleet/fleet.go` stay as the ids the sibling count skips). A muted hook (a subagent's, a `claude -p` run's, or any hook under `DIRECTOR_DISABLE`) archives no row and writes none, with one exception: on Claude Code, Codex and Antigravity CLI a subagent's PostToolUse refreshes the heartbeat of its parent's row, the row whose id it carries, and so recreates that row after the parent's Stop archived it (`subagentRefreshesRow`, `internal/hook/adapter.go`). No other muted hook touches the row of an attended session whose id it carries. The lost-update race above still applies, between one session's own concurrent hook processes, a subagent's heartbeat among them.

**Handoff-nudge re-arm.** The nudge fires when context size crosses a token threshold, and the marker's exclusive create lets one hook process win a given create. A hook that reads usage under half the threshold removes the marker to re-arm it. That removal acts on the hook's own earlier reading and is not synchronised with creates, so a slow hook can remove a marker that a later crossing created, and the next hook over the threshold nudges again. Each occurrence is one redundant nudge. Nothing bounds how many can occur.

**Validate-then-append windows.** `event.Resolve` and `event.Promote` check their targets against a read of the log and then append, `emit` checks a handoff's `--refs`, a note's `--refs` and `--conclude`, and a decision's `--refs` and `--supersedes` against one read of the log (the refusals of [section 8](08-crosscutting-concepts.md#supersession-and-lifecycle)) and then appends, and `Store.Append` scans for a duplicate id before appending. Another writer can slip in between. For `emit` the exact-retirement rule bounds what that costs: a conclusion that another session already made is a redundant retirement, and a position that landed after the read is not named, so it stays live beside the new handoff. The comments in `internal/event/write.go`, `internal/event/store.go` and `cmd/director/emit.go` give the reasoning; for promotion see also the [promote ceremony](../specs/2026-07-06-promote-ceremony-design.md).

**Concurrent renders can finish out of order.** The last render to replace the manifest may have read an earlier version of the log. The manifest is a health artifact. It never feeds the digest.

**On Windows an open manifest or fleet row is not replaced.** The rename fails while another process holds the file open in the way most programs open one, Director's own readers included. A render then prints a warning and its output as usual, and the manifest stays as it was until a later render replaces it. A heartbeat that meets this is lost until the next one, and a session that ends can leave its row behind, a ghost like the ones above.

The fleet races change what an injected ground truth says about other live sessions on the checkout (the banner's `⚠ N other live session(s)` and the `## Other sessions` note), and the nudge races change how often an opt-in nudge fires. Neither code path writes to the event log.

Sources: none absorbed. Reference: `01KWJ7F9GKDJEP1VKQPQGMN5AY`, the 2026-07-02 audit. It is not promoted, so it stays an active decision in the log, and `director show` prints it.

## A repository the session opened

Hooks run in the directory of the repository a session opened, so nothing they start may be taken from there. (Antigravity CLI is the exception: it runs them in the folder that holds `hooks.json`, so there a relative entry names something in the plugin's folder and not in the repository. The shims are the same, and so is the rule.) The shims and the OpenCode plugin therefore take `director` only from absolute `PATH` entries, or from the link `director install` made.

**A relative `PATH` entry can still supply `bash`.** The shims start through `#!/usr/bin/env bash`. A relative or empty entry placed before the system directories lets a repository provide that `bash`, before any line of the shim runs. No shim can prevent it, and with such a `PATH` every other command of the session is exposed in the same way, so it is accepted.

**`DIRECTOR_BIN` is used as set.** A relative value would name a file in the opened repository, or on Antigravity CLI in the plugin's folder. It is the user's explicit choice, and the README asks for an absolute path.

## What doctor can miss

`director doctor` is a diagnostic. Three of these gaps cost a wrong line in its report. The other two cost more: the first can leave a process running, and the third can run a program from the working directory. They are accepted because each needs an unusual setup. The last one is the exception: it includes linked worktrees, which are common, and is accepted because doctor cannot know where `agy` will be opened.

**A probe can leave a process behind.** Doctor asks other programs about themselves, each under a time limit: `director version` (`runDirectorVersion`, `cmd/director/doctorchecks.go`), `opencode --version` (`runOpenCodeVersion`, `cmd/director/doctorcmd.go`) and `codex execpolicy check` (`runCodexExecpolicyCheck`, `cmd/director/doctorrules.go`). At the limit Go kills the process doctor started and no other. When that is a wrapper, such as a script that starts the native binary, the binary can keep running. Doctor itself moves on, because `WaitDelay` stops it from waiting on the pipe. Killing the whole process group needs different code per platform.

**The closing line about `DIRECTOR_DISABLE` does not tell the harnesses apart.** Doctor warns when the variable is set in its own shell or pinned in the `env` block of Claude Code's settings, and `hasDisabled` (`cmd/director/doctorcmd.go`) takes either as "switches hooks off". A pin in the settings reaches Claude Code and what its sessions start, and an export reaches what is started from that shell, so a Codex started elsewhere still runs its hooks. The warning itself names the place it read.

**`GODEBUG=execerrdot=0` lets doctor run a harness from the working directory.** Go refuses to run a program it found through a relative `PATH` entry unless that setting switches the refusal off. Doctor's lookups of `opencode` and `codex` rely on the refusal, so with the setting, a relative entry and a repository that holds a file of that name, doctor runs that file. Any Go program that starts a command by its bare name, and does not check where it was found, is exposed in the same way in such a shell. What doctor runs as `director` does not depend on it, because there the path decides (`binaryCandidates`, `cmd/director/doctorchecks.go`). The ✓ for a bare `DIRECTOR_BIN` does depend on it (`binResolves`, `cmd/director/doctorcmd.go`), but that check runs nothing.

**A bare `DIRECTOR_BIN` name can be reported as broken when the shims would find it.** Doctor looks the name up with Go's rules (`binResolves`). A literal `~/bin` entry on `PATH` is not expanded there, although it is when doctor walks `PATH` itself (`resolvePathEntry`, `cmd/director/doctorchecks.go`), and a hit through a relative entry is refused without going on to a later absolute one.

**The Antigravity sandbox row looks at the hub's path and at one settings file.** So the row can be a ✓ while a `director` command fails in the sandbox:

- in a linked git worktree or a subfolder of a repository, where the sandbox does not show the whole repository, `git rev-parse` fails, and with it every command that finds the project from the checkout (`internal/identity/workstream.go`);
- a project folder that is a symlink to a place outside the hub is not covered by the rule, which names the hub (`AntigravityHubAccess`, `internal/install/antigravity.go`);
- a deny can come from somewhere else than that file: the Project and Shared scopes of Antigravity's `/permissions`, which are kept in a form Antigravity does not document, or the settings one session was given with `agy --settings`.

And it can warn that the rule is missing while the sandbox is open: when the rule came from one of those places, or when the hub is inside the workspace or a temp folder, which the sandbox shows anyway. A relative `DIRECTOR_HUB` gets no row.

Sources: none absorbed. From the open-items `01M5WJM5A5J60G6TZ3XMGWGEHY`, `01M8MZA1YHSWHQANKN9C1VSK6G` and `01M8MSYH7YQKBSVXQ8W23E9356`.

## Repeated and out-of-order ids

`Store.Append` refuses an id it finds in the log, and `emit` makes ids from the clock. The check is best effort: it is skipped when the log cannot be read, and two appends of one id can race it. A log merged from two machines, or edited by hand, does not pass through it at all. The cases below are accepted until the multi-machine work, which would make them common.

**An event that stands twice is listed twice.** The fold keeps every surviving line (`Fold`, `internal/render/fold.go`), so a repeated open-item or decision shows and counts twice, and a repeated handoff shows as two parallel positions. An event that retires the id retires both.

**The brief's age line trusts the id that sorts last.** `staleLine` (`internal/render/brief.go`) measures age from `LastID`, the highest id as a string. A lowercase id sorts after the uppercase ones, so an old event can pass for the newest, and the line then misses positions that are stale. An event written while the clock was ahead does the reverse: the line can call positions stale that are not. That one needs no merge, only a wrong clock on one machine. When the last id does not parse, the line is left out.

Sources: none absorbed. From the open-items `01M8MSYH7YQKBSVXQ8W23E9356` and `01M8MYPQ92EATKSKM021GHTXB0`.

## Antigravity's undocumented transcript

Limitations accepted with the Antigravity CLI adapter.

**Delivery rests on a file format that is not documented.** Whether a block is due is read from Antigravity's own transcript, because no hook is told about a compaction or a resume and because a delivery state kept by Director went wrong in every version tried. A release can rename a record type or a field. [The spec](../specs/2026-12-25-antigravity-adapter-design.md#5-known-limits) lists what each change would cost: at worst two extra blocks at the start of every turn and after every compaction, or a block that does not come back after a compaction. Most of it shows only as missing or stale state, with no error, so the spec's live checks are to be repeated before a newer Antigravity version is called supported.

**One model call after a compaction can lack the ground truth.** Antigravity compacts between the hook and the call. Forcing one more call at turn end would close the gap, but it spends a call and can rewrite a finished answer.

**An agent's own `director` commands fail in Antigravity's sandbox until the user adds a rule.** Auto mode, the default on personal accounts, turns the sandbox on, and it hides `~/.director` from those commands; the hooks are not affected. `director install` grants the hub in Claude Code's sandbox but not here, because the rule would go into a settings file the adapter otherwise leaves alone and would also let Antigravity's file tools edit the hub without asking. `director doctor` warns and names the rule.

## Schema eras, version skew and retired surfaces

Limitations accepted with v1.24.0, which moved the writer to schema 2 ([ADR 0005](../adr/0005-workstream-identity-and-exact-retirement.md)). The upgrade and rollback steps are in the README, under "Upgrading to v1.24.0".

**An older binary misreads schema-2 events.** Reads never validate, so an older `director` folds a schema-2 root handoff as a sweep of older positions and a schema-2 conclusion as a high-water mark. The digest it injects as authoritative is then wrong for those workstreams. Its own writes are schema 1 and, in its own view, sweep schema-2 positions too. The log is not damaged, and an upgraded binary reads it exactly. `director doctor` names the binaries older than v1.24.0 (`firstSchemaV2Release`, `cmd/director/doctorchecks.go`).

**The fold carries two rule sets for good.** The log is never rewritten, so the legacy marks stay for as long as a log holds a schema-1 event. A schema-1 position also stays exposed to the sweeps of any schema-1 write that comes after it, because an older binary writes schema 1 even after the upgrade. Two tests hold the line: a frozen copy of the fold that shipped before schema 2 (`internal/render/fold_v1_reference_test.go`), which the live fold must match on schema-1 events alone, and a seeded mixed-era property test (`internal/render/fold_mixed_era_property_test.go`). A change to the fold has to pass both.

**Director mutes only what it recognizes.** A subagent and a Claude Code print-mode run (`claude -p`) are muted by positive signals in the hook's own payload and environment. Claude Code background and daemon sessions, team teammates running as their own process, Agent SDK hosts, every headless Codex run, headless Copilot CLI runs, `opencode run` runs, `agy -p` runs and Codex threads started through the Codex app-server are not recognized: only a launcher that sets `DIRECTOR_DISABLE` mutes them. Interactive OpenCode 2, Codex and Antigravity CLI sessions on a shared service cannot be muted one by one, because the service runs its hooks in its own environment. Doctor counts only the starts Director muted itself, and on Antigravity CLI the muted turns of a subagent.

**A retired verb stays for one release, its machinery for longer.** v1.24.0 kept `register`, `heartbeat` and `done` as stubs and `status` as an alias of `brief`, so that command copies from an older install kept working, and v1.25.0 removed them. The fleet package, the hooks' fleet rows and the retired status renderer (`internal/render/status.go`) are still in the tree: the hooks keep writing and archiving rows, and the only thing that reads them at run time is the count of sibling sessions, taken when the ground truth is injected.

Sources: none absorbed. The reasoning is in [ADR 0005](../adr/0005-workstream-identity-and-exact-retirement.md).
