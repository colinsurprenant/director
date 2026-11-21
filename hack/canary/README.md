# Live-contract canary harness

Repo dev tooling that verifies a coding-agent harness's hook contract actually
works, so an upstream release cannot silently break Director's integration.

## What a live-contract canary is

A doctor command checks *wiring*: is the config present, are paths valid, is the
binary installed. This harness checks the *contract*: given a correctly wired
setup, does the harness actually honor it at runtime.

Concretely, for each harness the canary asserts three things:

1. Hooks fire. Every event documented for the tested harness version (see
   `last-tested.json`) is wired to one probe hook, and the run records which
   events actually fired. The wiring itself is a snapshot: an event upstream
   adds later still needs a template line here before it is watched.
2. Injection lands. The harness's session-start injection channel carries a
   secret token (Cursor: `additional_context` plus an `env` block; Claude
   Code and Codex: `hookSpecificOutput.additionalContext`; OpenCode 1: a
   `chat.message` synthetic part, OpenCode 2: a `context` hook system part); the canary then asks the agent to echo the
   token and checks it reached the model's context.
3. Payload shape holds. Each firing's raw payload is saved and its top-level
   JSON keys are listed, so a shape change upstream is visible.

Verdicts are data, not pass/fail gates. A negative result (token not injected)
is a real finding worth recording, not a harness error.

## Why it exists

Upstream harnesses ship fast and their hook contracts drift. Two concrete
motivations on the Cursor side:

- Cursor's `sessionStart` `additional_context` injection had a known breakage in
  April 2026 where the returned context did not reach the model.
- Cursor CLI hook-event coverage was only partial as of January 2026, so which
  events actually fire is worth re-checking on every version bump.

Director integrates through exactly these mechanisms, so a silent upstream
regression would degrade Director without any error surfacing. The canary makes
that regression loud.

## Modules

- `claude-code/` — Claude Code (`claude`).
- `codex/` — Codex CLI (`codex`).
- `opencode/` — OpenCode (`opencode`).
- `cursor-cli/` — Cursor CLI (`cursor-agent`), plus the parked IDE check.
- `copilot/` (Copilot CLI): a capture script and its own hook logger for the
  identity canaries. It is not a probe module: no `probe.sh`, no verdicts, no
  `last-tested.json` entry. Its output dir follows the capture-dir rule below: it
  must not exist yet (empty or not) and is reserved with one atomic `mkdir`.

`sanitize.sh` and `leakcheck.sh` sit beside `lib.sh` and serve the identity
captures, not the probes (see "Identity evidence" below).

`claude-code/identity/` and `codex/identity/` hold the identity row scripts
(the scripted rows, the maintainer-row sessions, `attendance.sh` for CC-E) and
their summarizers. Each takes its output dir as an argument, refuses one inside
a git work tree, and launches with `DIRECTOR_DISABLE=1` except where
`DIRECTOR_DISABLE` is the variable under test (`codex/identity/m-service.sh`).
Each capture dir and each project dir is created with one atomic `mkdir` of its
final component (its parents may be made with `mkdir -p`), so two runs cannot
share one; a capture or project dir that already exists is refused, empty or
not (the loggers append, so a reused dir would mix runs). `summarize.sh` and
`m-project.sh --summarize` read an existing dir. A script removes the dirs it
created when it stops before its first launch, so a retry with the same name
works. A scripted arm whose launch fails (a nonzero headless exit, or a
`claude-code/identity/ptyrun.py` exit other than 0: it exits 0 when it ended a
session after the awaited `Stop` line, 124 at its cap, the child's own code when
the child exits first, 127 for an exec failure, 125 for a pty failure) is marked
in the summary and the script exits nonzero; a session the maintainer ends at
the keyboard never fails its script. Caps are enforced without coreutils.
`codex/identity/logger-smoke.sh` checks the logger contract against the HEAD
loggers; `codex/identity/identity-smoke.sh` runs the identity scripts against
stub harnesses.

`lib.sh` holds the shared helpers (timestamps, results-dir creation, fired-log
analysis, findings header, version recording) so the modules stay thin. The
claude-code and codex modules also probe the PostToolUse `additionalContext`
channel (the path Director's nudges ride) with a second token; opencode probes
its equivalents on both majors (`chat.message` synthetic-part injection and the
`tool.execute.after` output append on OpenCode 1; the session `context` hook
and the tool `execute.after` result-content append on OpenCode 2, from the same
dual-shape recorder plugin).

## Running a module

Every probe module (`claude-code/`, `codex/`, `opencode/`, `cursor-cli/`) has the
same interface, from its own directory (`copilot/` is the exception: it has no
`probe.sh`, and `copilot/capture.sh` takes an output dir, see its header):

```
./probe.sh            # full probe (turns 1 and 2, then analysis)
./probe.sh --dry-run  # set up sandbox + hooks, self-test the config template
                      # (where the module has one; opencode ships a plugin
                      # instead), print the commands it WOULD run, invoke
                      # nothing — and never copy credentials
./probe.sh --keep     # keep the temp sandbox dirs after the run
```

Exit codes: `0` the probe ran (verdicts follow), `2` auth-blocked, `1`
operational error.

Per-module prerequisites and sandboxing:

- `claude-code/` — needs a logged-in `claude`. Points `CLAUDE_CONFIG_DIR` at a
  throwaway config dir carrying only the canary hook wiring, so the real
  `~/.claude/settings.json` (which on a Director machine carries Director's
  own hooks) is never read and never written. Auth rides the macOS Keychain
  (config-dir independent); elsewhere `~/.claude/.credentials.json` is copied
  into the sandbox as a private 0600 copy (owner-writable, isolated from the
  real file).
- `codex/` — needs `~/.codex/auth.json` (run `codex login` once). Points
  `CODEX_HOME` at a throwaway dir seeded with a private 0600 copy of auth.json, a
  canary hooks.json, and a config.toml pre-trusting the throwaway workspace.
  The in-product hook trust gate is bypassed with codex's own automation
  affordance, `--dangerously-bypass-hook-trust` — safe because the sandbox's
  only hooks are the canary's logger. The gate itself is therefore not under
  test; the contract behind it is.
- `opencode/` — needs a configured provider, or `--isolate` with
  `CANARY_MODEL=opencode/big-pickle` (a free model that needs no credentials).
  Copies the canary plugin into the throwaway workspace's `.opencode/plugin/`
  dir (project-local, loaded with no registration, by both majors). Without
  `--isolate` the real `~/.config/opencode` is read (global plugins load) but
  never written, and OpenCode records the throwaway canary sessions in its real
  data dir (auth lives there, so the data dir cannot be isolated). With
  `--isolate` OpenCode runs under `env -i` (a minimal PATH, `CANARY_PATH` to
  override) with a scratch HOME and XDG dirs, so no real config, data, auth or
  `OPENCODE_*` variable reaches it, and the recorder plugin is installed in the
  scratch config dir rather than the workspace. The verdict tokens are random per
  run and travel by environment only, and a verdict is INVALID, not YES, if a
  tool result already carried a token (the agent read it from a file).
  `OPENCODE_BIN` picks the binary, which is how each major is
  tested; OpenCode 2 runs always use `--standalone`, so the plugin runs in a
  private server that inherits the probe's environment. `last-tested.json`
  tracks two OpenCode runs, one per major: `opencode` (2.x) and `opencode-v1`
  (1.x, recorded at the oldest supported release, 1.18.3).
  `opencode/director-live.sh` is the companion end-to-end test of Director's own
  plugin (installed by the real `director install --opencode` into a scratch
  config dir, with the agent confined by a permission ruleset to one allowed
  shell command; the script header says exactly what is and is not isolated):
  injection, fleet row, Stop, nudge, `DIRECTOR_DISABLE`, and on
  OpenCode 2 the two-projects-on-one-server scoping. Its runs land in
  `findings/director-*` dirs. `findings/loader-shape-1x-*.md` records a
  loader-only check of the dual shape across older 1.x releases.

Credential-copy caveat (claude-code off-macOS, codex): should the agent
refresh its OAuth token mid-run, the rotated token lands only in the sandbox
copy and the real credentials file may be left holding an invalidated one — a
logout on the next real session after a canary run traces here.

## Running the Cursor module

Prerequisites: the canary must actually run `cursor-agent`, which needs auth.
Do one of:

- run `cursor-agent login`, or
- export `CURSOR_API_KEY=<your key>`

Then run `./probe.sh` from `hack/canary/cursor-cli/` as above.

### Sandboxing

The probe never touches your real `~/.cursor` and never overrides `HOME` (so
Cursor auth stays reachable). It creates a throwaway workspace with `mktemp -d`
outside the repo, initializes a minimal git repo inside it (one committed
`README.md`, since some harnesses behave differently outside a repo), and writes
`.cursor/hooks.json` there from `cursor-cli/hooks.json.tmpl` with absolute hook
paths substituted. Unless `--keep` is passed, that workspace is removed on exit;
nothing else is ever deleted.

## How findings are recorded

Each run writes to `<module>/findings/run-<UTC timestamp>-v<version>/`:

- `fired.log` — one `<timestamp> <event>` line per hook firing, appended first,
  so line order is firing order. The claude-code, codex and copilot loggers write
  the hook's pid as a third field, `<ISO-UTC-seconds> <Event> <pid>`, the `<pid>`
  of that firing's `payload.<Event>.<n>.<pid>.json`; the cursor-cli and opencode
  recorders stay two-field. The identity summarizers attach a line to the payload
  with that event and pid (a pid repeated within one event, and a payload no line
  names, are warned about); a two-field capture (an older one, or cursor-cli or
  opencode) falls back to attaching by count, with a warning.
- `payload.<event>.<n>.<pid>.json` — the raw payload for each firing
  (`payload.<event>.<n>.json` from the opencode plugin, which has no pid; it
  caps payload dumps at 5 per hook name; fired.log counts stay exact).
- `env.<event>.<n>.<pid>.txt` — written by the claude-code and codex loggers at
  every hook event, with no opt-in, and by the copilot logger (which always writes
  it): exactly six lines, in this order, `set NAME=<value>` or `unset NAME`, for
  `CLAUDE_CODE_SESSION_ATTENDED`, `CLAUDE_CODE_ENTRYPOINT`,
  `CLAUDE_CODE_SESSION_ID`, `CODEX_THREAD_ID`, `OPENCODE_SESSION_ID`,
  `DIRECTOR_DISABLE`. Nothing else from the environment is saved. Same
  `<n>.<pid>` as the payload file of that firing. `claude-code/probe.sh` and
  `codex/probe.sh` unset `CLAUDE_CODE_SESSION_ID`, `CODEX_THREAD_ID`,
  `OPENCODE_SESSION_ID`, `CLAUDE_CODE_SESSION_ATTENDED` and
  `CLAUDE_CODE_ENTRYPOINT` before launching the harness, so the file shows only
  what the harness itself sets. The identity summarizers read it; no probe
  summarizer does. With `CANARY_RESULTS_DIR` unset or empty (no results dir
  named) the codex logger writes no `env.*` and no `line1.*`, not even a status
  file, and the claude-code logger no `env.*`; `fired.log` and the payloads still
  go to a fallback dir, so the hook never fails. `env.*`, `line1.*` and a results
  dir the logger creates are created under `umask 077`.
- `line1.<event>.<n>.<pid>.status` and `.jsonl` — codex logger, opt-in only
  (the argument `--line1` anywhere after the event name in the hook command
  string; other arguments are ignored; probe.sh never passes it): a raw copy of
  line 1 of the payload's `transcript_path` taken at hook time (the value of the
  `transcript_path` key at depth 1 of the payload, the first if it is repeated, so
  a key nested deeper or named inside a string is not read; no depth-1 key is
  `absent`; a value that is not a string, an empty string, one with a backslash
  escape, or a failed scan is `unparsed`), and one status line (`absent`, `unparsed`, `unreadable`,
  `partial <bytes>`, `complete <bytes>`, or `refused-git` when the results dir is
  inside a git work tree, in which case nothing is copied). With no results dir
  named, no status is written either (see the `env.*` bullet). The copy is raw
  (line 1 can hold instructions and account data): it goes through the sanitizer
  before anything is committed.
- `turn1.out.*` / `turn1.err`, `turn2.out.*` / `turn2.err` — agent output.
- `findings.md` — harness and version, date, the verdicts, a fired-event
  count table, per-event payload key listing, and the exact commands used.

`hack/canary/last-tested.json` is merge-updated with the latest run per harness:

```json
{ "claude-code": { "version": "...", "last_run": "...", "results": "relative/path" } }
```

Retention: commit only the latest baseline per harness (the run
`last-tested.json` points at), plus any run linked from an external tracker.
Superseded runs live in git history, not the working tree — a re-run diffs
against the current baseline, so old generations are dead weight (and inflate
the PR file count past review tooling's limits). Prune the previous run when a
fresh baseline lands.

Exception: `findings/identity-*` dirs are not baselines. Each holds the sanitized
evidence that the workstream identity design cites (one dir per harness and
capture set, named `identity-<date>-v<version>`), `last-tested.json` does not
point at it, and it is never pruned: a later capture set adds a new dir beside the
old one. The rule above, and the "prune the previous run" step of "When to run
it", apply to `run-*` and `director-*` dirs only.

The same rule covers what `opencode/` adds: keep the latest `findings/director-*`
run per OpenCode major and per release tested (`director-live.sh` records one
per run, and `last-tested.json` does not point at them, so prune superseded ones
by hand), and replace `findings/loader-shape-1x-*.md`, a dated loader-only check
of the dual plugin shape across 1.x releases, when it is repeated rather than
keeping both. `director-live.sh` writes only the text its detectors matched,
never the model's output (the scratch hub holds a copy of a real project's
digest), but still read a new `director-*` dir before committing it: no digest
body, home path or email belongs in the public repo.

## Identity evidence: sanitizer and leak check

The identity canaries record what a harness really passes to a hook (session ids,
attendance variables, subagent fields). Raw captures hold ids, home and temp
paths, prompts, model and agent names and, for Codex, account data, so they stay
outside the repository (`copilot/capture.sh` refuses an output dir inside a git
work tree). What is committed is a sanitized subset under `<module>/findings/identity-<date>-v<version>/`:
a `findings.md` (version, sanitized command lines, one entry per observation label
with the files and fields or lines that show it), a `manifest.json` (the allowlist
of kept files, fields and lines, each naming the entry that cites it) and only the
files the entries cite.

- `sanitize.sh RAW_DIR FINDINGS_DIR` writes the sanitized files from the raw
  captures and prints the kept field and line list per file. Ids are replaced by
  placeholders keyed by the raw value (`UUID-1`, `UUIDV7-1`, `SES-1`, `AGENT-1`:
  the same id gets the same placeholder in every file, field, line and file name;
  different ids get different ones), home, temp and scratch prefixes by `<HOME>`,
  `<TMP>`, `<SCRATCH>`, and every value no entry cites by `<redacted>` (a JSON
  file keeps its full key list). It reads both capture layouts (the 2026-11-13
  one and the one the current loggers write; a `fired.log` line keeps its third
  field only when it has exactly three fields and the third is the numeric pid
  the current loggers write, so a 2026-11-13 line comes out with two fields).
  `--out DIR` writes to a new dir instead, and `diff -r DIR FINDINGS_DIR` is then
  the reproduction check. Without
  `--out` the findings dir is regenerated in place, all or nothing: the new
  generation is staged beside it, the old dir is renamed aside, the stage renamed
  in (put back on any failure), and a file no manifest entry produces is gone;
  `manifest.json` and `findings.md` are kept. A private path prefix the built-in
  rules do not know (a build root) is replaced by `--map PREFIX=PLACEHOLDER` or
  `CANARY_SANITIZE_MAP` only, never from `manifest.json` or `findings.md`; it is
  replaced where a path starts (after a character outside `[A-Za-z0-9_.]` that is
  not the `>` closing a named placeholder, or as the `/` of an attached option
  such as `-I/p`), by the same rule the leak check's absolute-path class uses.
  `--check FINDINGS_DIR` checks that `findings.md` names every kept item, that
  every file the manifest produces is present, that the dir holds no file or dir
  the manifest does not produce, that nothing in it (nor the dir itself) is a
  symbolic link, and that `findings.md` cites no script internals (outside its
  command lines it names no `.sh`, `.py`, `.js` or `.go` file and no `canary_`
  function except `sanitize.sh` and `leakcheck.sh` and the files of its own dir);
  the sanitizer itself never writes a link and refuses a `manifest.json` or
  `findings.md` that is one;
  `--selftest` runs a synthetic sample of the current layout (built in a temp
  dir, never committed).
- `leakcheck.sh [PATH...]` fails, naming `file:line` and the class, when a file
  name or content carries a symbolic link (in every mode: a link is a hit by
  itself and is never followed; as a file or dir argument, in a dir it walks, and
  in the default scan), a home or temp path, a tilde or HOME-variable path, the
  notes dir, the user name, a UUID (full, version 7 or partial; a date such as
  `20261113-` is exempt), an OpenCode or Claude
  agent id, an email, a token shape, a credential assignment, a Codex line-1
  instruction or account key, a model or agent name (as a bare name and as the value
  of `--model`, `-m`, `--fallback-model`, `-c model=`, `NAME_MODEL=`, `--agent`,
  `subagent_type` or a JSON `model` or `agent_type` key; the value an option names
  is a whole shell word, so a quoted or backslash-escaped space stays inside it,
  and a `$VAR` or `<placeholder>` is not a name), or an absolute path that is
  not under a placeholder or a public system root (`/opt/homebrew`, `/usr`, `/bin`,
  `/sbin`, `/System`, `/dev/null`) or that has a `..` component (every `:`-joined
  element of a token is checked, and a `/` starts a path after any character
  outside `[A-Za-z0-9_.]` other than the `>` that closes a named placeholder: so
  `--opt=/p`, `a,/p`, `2>/p`, `x@/p`, `${X:-/p}` and an attached option `-I/p` hit,
  and a byte above 0x7F counts like a letter). Every candidate of a class that
  exempts or allows something is judged on its own (`haiku opus` has two
  candidates, a calendar date followed by a partial id has two). With paths it is
  strict on every file; with none it checks the new or changed files under `hack/canary/`
  against `HEAD`, applying the path, credential-assignment, model-name, agent-name
  and absolute-path classes to evidence files (under a `findings/` dir) only, because
  scripts and prose name paths, a default model or an auth file on purpose. A value an
  entry or a command line cites on purpose (`--model haiku`) is let through by
  `leakcheck.allow`, where each literal names the entry that cites it; the match is
  exact (the hit's whole value, the unquoted word, JSON string or token, equals the
  literal, never a part of a longer name, a first word of a quoted value, or a part
  of the line) and applies to the model-name and agent-name classes only.
  `--selftest` builds one positive per class and per form and a clean sample
  and reports each (a symlink under a `findings/` path in a throwaway repo
  included); `copilot/capture.sh --selftest` does the same for its output-dir
  refusals and for its logger (the `fired.log` line, the owner-only modes).

Before committing a capture set: sanitize it, run `sanitize.sh --check`, run
`leakcheck.sh` on the new dir, and read the sanitized files once. A name or value
that looks private and matches no class is a gap in the check: fix the check.

## When to run it

The canary is on-demand maintainer tooling, not CI: a run needs real
per-harness auth, so it lives on the maintainer's machine and fires on one of
two triggers.

**A supported harness updated (regression check).** `director doctor` staying
green does not prove the contract survived the update; that is what this
verifies. There is no automatic detection: compare the installed version
(`<cli> --version`) against the `version` recorded for that harness in
`last-tested.json`, and re-run that module when they differ. The fresh run
writes a new `findings/run-*` dir and repoints `last-tested.json` at it, so
`git diff hack/canary/last-tested.json` shows both the prior baseline path and
the new one. Diff the new `findings.md` against that prior baseline to spot a
regression. A clean run is already the new baseline: commit it and prune the
prior dir. On a Claude Code version change also run
`claude-code/identity/attendance.sh` (CC-E, every release): it records what
`CLAUDE_CODE_SESSION_ATTENDED` and `CLAUDE_CODE_ENTRYPOINT` hold at the four
events Director registers, in `claude -p` and in an interactive session.

**A new harness (adapter acceptance).** Build the canary module before the
install adapter, not after. A green contract (hooks fire, injection lands,
payload shape captured) is the go/no-go on whether the harness is integrable at
all, and the probe becomes the adapter's acceptance test. The Cursor CLI module
shipped this way, ahead of any Cursor adapter.

**When a channel goes red.** A negative verdict is a finding, not a script
error. Record it: open a tracking issue naming the harness version, the failing
channel, an unpark condition (the release or upstream fix that would justify a
re-test), and the exact command to reproduce. The Cursor IDE case (issue #50)
is the worked example: injection broke upstream, so it is parked with a
`--multikey` re-test recipe and unparks on the next IDE release.
