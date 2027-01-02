# Identity in the git dir: design

Status: approved 2027-01-01. Built: sections 3, 4, 5.3 and 5.4, with the keys of v1.28.1. Not built: sections 5.1 and 5.2 and the notices of 4.5. Line references are to `main` at `3a1d38a` (v1.28.1 plus docs), from before the change.

Tags: **R** read or run (a file:line, or a probe of 2027-01-01 with git 2.53 on macOS, in throwaway repositories), **D** derived from those, **U** unverified, with the check that would settle it.

## 1. Goal

What a repository contains never decides which project a checkout belongs to, and a tool call does not pay for making sure.

Today a checkout's identity is two files in its work tree, `.director/repo-key` and `.director/workstream-id` (repokey.go:13, workstream.go:9). A repository can ship files there. v1.28.1 answers that by asking git, on every lookup, whether it tracks anything in that folder (`refuseTrackedState`, repokey.go:96). That leaves known gaps, listed in the README under "When Director refuses a checkout", and costs a git process per tool call on top of two others.

Success criteria:

1. Once the identity of a checkout is saved, nothing in its work tree is read. Before that, a file there can confirm a key the checkout has a right to, and never gives it another one.
2. A lookup in a checkout seen before starts no git process on macOS and Linux, and one on Windows or as root.
3. Two addresses that name different repositories give different keys, within the limits of §8.
4. An existing checkout keeps its key and its workstream id without a question when its stored key is one §5.4 can explain. Otherwise it stops and the user is told. No key changes silently.
5. A git dir that cannot be written still gets an answer.

## 2. Decisions

Settled with the maintainer on 2027-01-01:

- **Two files, two places.** The repo key goes in the shared git dir, the workstream id in the worktree's own git dir.
- **git is asked when a checkout is first seen, and files are read after that.** §6 says why not never.
- **No question before a checkout joins a project.** Hooks have no way to ask a person: the agent would read the question, and could answer it.
- **The key comes from the address alone.** An address that could be read two ways, or is not well formed, gets its key plus a hash.

An earlier draft kept a record in the hub of the address behind each key. Two reviews showed what that costs: whoever comes first gets the key, a second hub knows nothing of the first, two processes can race, and the user's own checkout can be the one that stops. A rule without state has none of these.

Accepted gaps are in §8.

## 3. Where identity lives

| File | Holds | One per |
|---|---|---|
| `<shared git dir>/director/repo-key` | the key | repository, so every worktree agrees |
| `<git dir>/director/workstream-id` | the workstream id | worktree |

In a main checkout the two git dirs are the same folder. In a linked worktree, `<git dir>` is `<shared git dir>/worktrees/<name>`.

Why a repository cannot write there: git tracks no path with a `.git` component, in any spelling its filesystem would take for it (R, tried in three spellings on 2026-12-31). A submodule whose name would put its git dir inside another's `director/` is refused by git (R). Refs, remotes and worktree names land under `refs/`, `remotes/` and `worktrees/` (D).

What git does with a folder it does not know (R): `gc --prune=now`, `clean -fdx`, `worktree move`, `worktree repair` and `worktree prune` leave it. `git worktree remove` deletes it with the worktree, without `--force`. `git clone` does not copy it.

Two things get better on the way:

- **A new worktree always joins its repository's project.** Today each worktree derives its own key, so when the main checkout stored its key before the repository had a remote, a worktree made later gets another one, and the project is split in two.
- **Nothing is left in the work tree.** `.director/.gitignore` is no longer needed (`ensureStateIgnored`, gitignore.go:41). Tools that refuse to remove a worktree with untracked files no longer trip over Director.

The files keep their format and limits: one line, 4 KiB at most, a regular file and not a link (`readState`, repokey.go:299), and a key that `event.ValidRepoKey` accepts. They are written through a temp file, which is hard-linked into place. That fails when there is a file already (R), and then that one counts: for a key go through §5.4 again, so that two worktrees first seen at the same moment cannot give their repository two keys, and two sessions in one checkout cannot go by two ids. Where the filesystem has no hard links, the file is created exclusively and then written. A reader in between finds it empty, which is an error and no identity.

## 4. A lookup

`identity.Resolve(dir)`, as today.

### 4.1 Find the checkout, from files

Resolve the links in `dir`, which has to exist, from the root down, and walk up from there. A walk over the path as it was typed is wrong: after a link, `..` leads elsewhere than the text says, and two links that a repository ships can lead it to a neighbour. For the same reason the path is not cleaned first, except on Windows, where the system itself takes `folder\..` out of a path by its text. (`filepath.EvalSymlinks` is not enough: it does not take a Windows junction for a link, fails below one, and returns one at the end of a path as it is. Director resolves the path itself, in the same way on every system.) Every folder below is a real path for the same reason: git writes `../.git/modules/sub` and `../..` into its files.

The walk ends at the edge of the filesystem, as git's does, and a folder inside a `.git` folder is in no checkout. One inside a git dir of another name is in the checkout around it, by the rule for folders that look like a git dir below. It does not go up into a folder listed in `GIT_CEILING_DIRECTORIES`, git's own setting for a home folder that is a repository or for slow drives, with git's rules for links and empty entries (after an empty one a path counts as git writes it, with `/` on Windows too), except that a folder typed in another case is still the folder (the maintainer allowed this one variable on 2027-01-01). At each folder, look at an entry named exactly `.git`. Its type is taken before anything is opened, and after following a link, as git does (R):

- a folder that holds a `HEAD` is the git dir;
- a regular file of at most 4 KiB is a pointer: `gitdir: ` and a path, relative to the file's folder unless absolute. Any other content is an error;
- anything else, a folder without a `HEAD` or a pipe among them, is passed over, as git does (R);
- one that cannot be looked at is an error. Passed over, it would hand the folder to the checkout around it.

The shared git dir is what `<git dir>/commondir` names, relative to the git dir unless absolute, or the git dir itself when there is no such file. Any other failure to look at it is an error, or a worktree would pass for a repository of its own.

`GIT_DIR` and `GIT_WORK_TREE` play no part, so what the user exported can no longer point a lookup elsewhere. A folder that merely looks like a git dir is not named `.git`, so the walk goes past it and finds the real checkout. v1.28.1 refuses there.

No `.git` up to the filesystem root is `ErrNotGitRepo`. `EnsureGitRepo` (git.go:32) becomes this walk.

### 4.2 Check that the checkout is the user's

git refuses a repository owned by somebody else (`safe.directory`). A reader of files has to do the same, or anyone who can create `/tmp/.git` chooses the project of every session under `/tmp`. So the owner is checked before a file is read.

- **macOS and Linux:** the root, its `.git` (and the link, when it is one), the git dir and the shared git dir all belong to the effective user, who is not root: go on.
- **Anything else, and always on Windows:** ask git, on every lookup, with the question of §4.4. git applies its own rule, `safe.directory` exceptions included. On Windows `C:\.git` is the classic case, and reading an owner there takes code Director does not have.

### 4.3 Read the identity

Read the two files. This is the path of every tool call: no git process.

| Found | Then |
|---|---|
| a link, an empty file, one that is over the limit or cannot be read, or a bad key | error, naming the path and none of its content, as today. Only for one that cannot be read, it does not say to delete it: the key derived then can be another |
| both files | that is the answer |
| no key, or no id | first sight, §4.4. What is there is kept, and only what is missing is made |

The lookup also reads the branch from `<git dir>/HEAD`, for the fleet row, where a person reads it. Nothing depends on it, so a detached head or reftable storage leaves it empty.

An id that is not a valid name is returned as it is, as today (workstream.go:52-59): `emit` refuses to write under it and says what to do.

### 4.4 First sight

**Ask git whether it agrees.** In the root found in §4.1, run `git rev-parse --is-inside-work-tree --show-cdup --git-dir`. The answer has to be `true`, an empty line, and anything but `.`. Probed (R):

| Layout | Answer | |
|---|---|---|
| main checkout, `.git` a link included | `true`, empty, `.git` | accepted |
| linked worktree, submodule, separate git dir | `true`, empty, the full path | accepted |
| `core.worktree` names another folder | `false`, or `true` with `../` | refused |
| `core.bare=true` | `false` | refused |
| a `.git` with a `HEAD` and nothing else, inside a checkout | `true`, `../` | refused |
| a damaged `.git`, in a repository whose own root looks like a git dir | `true`, empty, `.` | refused: git would read the config the repository shipped |
| a `.git` file that names nothing | exit 128 | refused |
| another user's repository | exit 128 | refused |

These answers compare no path, so a git that prints `/c/...` on Windows is no longer a question. The git dir of the third one is then compared, as a file, with the one §4.1 found. They have to be the same, unless a git on Windows prints a path that means nothing to the system.

Every git call runs in that root, without the variables that move a repository: `GIT_DIR`, `GIT_WORK_TREE`, `GIT_COMMON_DIR`, `GIT_INDEX_FILE`, `GIT_PREFIX` and `GIT_IMPLICIT_WORK_TREE`, and without `GIT_CONFIG`, which only `git config` reads, so that it would answer from another file than `git remote`. Those that carry configuration stay, since a container can set `safe.directory` through them. `--git-dir=<path>` is never passed: with it, git skips the ownership check (R).

**Then get the key:** §5.

**Then get the workstream id:** the old one if §5.3 lets it be used, else `handle(...)` of the repository's name, the branch and the key, as today (workstream.go:93). The branch comes from git: with reftable storage `HEAD` says `refs/heads/.invalid` (R), and only git knows how it shortens the commit of a detached head.

**Then save** the key and the id. Where another session was first with either, its answer counts for both.

The calls made here read no index and run no configured command: with 16 hostile settings planted, `rev-parse`, `remote`, `remote get-url` and `branch --show-current` ran none, and `git status` in the same repository ran one (R).

A git call that fails is an error, and nothing is saved: whatever can fail is asked first. Today a failing `git remote` counts as having no remote (repokey.go:178-181), which would now be saved for the whole repository. A remote can have settings and no address, for example from a `remote.origin.*` line in the user's own config. `git remote get-url` then fails, with an exit code that depends on the version, or takes the remote's name for an address (R), and rewrites it as the user's `url.<base>.insteadOf` says. An address in the user's own config, which git lists and does not use, makes it fail too. So `git config -z --get-all remote.<name>.url` says each time whether the remote has one, and where `get-url` failed, whether the repository gives it.

### 4.5 Errors, stops, notices, and nowhere to save

**An error** is as today: a command exits with the message, and a hook writes it to `health/hook.log`.

**A stop** is the error of §5.4 that only the user can settle: a stored key Director cannot explain, or an old file it cannot use.

**A notice** comes with an answer the user may not expect. There are two, each given once, at first sight:

- the hub holds a project under another key this checkout has a right to (§5.4). First sight returns those keys, and the caller looks, since identity does not know the hub;
- an old key was kept that §5.2 would not give for this address, and it is not the path key. Such a project is still open to a lookalike (§8).

Stops and notices also reach the session, which v1.28.1 does not do: SessionStart puts one fixed sentence in the block, asking the agent to tell the user that Director needs them in this checkout, and that the README section says why. The message of the command names the old file. None of these texts contains a stored key, an address, or a command that settles the matter, because agents act on what they read (repokey.go:93-95).

**When something cannot be saved,** answer with what was found. The id is never saved without the key. The next lookup makes again what is still missing, from the old files too, so there a file planted later still counts (§8). In a new checkout that means an unsaved key follows the remote, and an unsaved id the branch, until something can save them. Commands say on stderr that the identity is not saved here.

This happens in Codex: in its `workspace-write` sandbox `.git` is read-only. It ends with the first hook, because Codex runs hooks outside its sandbox: the hooks of the canary run of 2026-07-22 (0.144.6) wrote their log outside the workspace, and the source of 0.179.0 starts them with a plain process spawn (R, `codex-rs/hooks/src/engine/command_runner.rs`).

## 5. Which key

### 5.1 The address

The address is that of the remote `preferredRemote` picks (repokey.go:177). It is **well formed** when every character is printable ASCII and not a space, and it has one of these forms, where a host starts with a letter or digit and goes on with letters, digits, `.`, `_` and `-`:

| Form | User part, optional |
|---|---|
| `http://` or `https://`, host, optional `:port`, `/path` | letters, digits and ``. _ ~ % ! $ & ' ( ) * + , ; = : -``, then `@` |
| `ssh://`, `git+ssh://` or `ssh+git://`, and the same | letters, digits, `.`, `_`, `+` and `-`, then `@` |
| `git://`, and the same | none: git takes it for a part of the host (R) |
| `host:path`, with no `://` and no `::` in it | as for `ssh://` |

On Windows a host of one letter and no user is a drive, and so not the last form.

What matters is that the host in the key is the host git contacts. Checked by differential test (R): 4,500 mutated addresses that this grammar accepts, given to git with a fake ssh, a fake proxy command and a local http proxy. git contacted the host the grammar read in 4,478 and refused the other 22 itself. The same test found the `git://` row.

### 5.2 The key

Normalize as today (`normalizeRemoteURL`, repokey.go:222) and make the slug as today. Call the slug S.

- **S stays as it is** when the address is well formed and the normalized text, with runs of `/` made one, can be read one way: exactly `host/owner/name`; letters, digits, `.` and `_` in the host and the owner; the same and `-` in the name; no part that is `.` or `..`; a name that does not end in `-`, nor in `-` and 16 hex digits in either case; and a host that is not `path`.
- **Any other well formed address** gives `S-<h>`, where h is the first 16 hex digits of the SHA-256 of `address:` and the normalized text, with runs of `/` made one, in lower case. Every usual spelling of one repository's address gives the same key, over ssh and https alike.
- **Any other address** gives `S-<h>`, from `other:` and the address as git has it. A relative local path is first joined to the checkout's root, for the hash only. Two spellings of one such address are two projects.
- **No usable remote,** or an S that `event.ValidRepoKey` refuses: the path key: `path-`, the slug of the shared git dir, and always a hash, from `path:` and the same path. A path can never be read back: today `~/a/b-c` and `~/a/b/c` share a key, and so do all folders with non-Latin names in one parent (R). The path is the one git gives, as today, since git knows the real spelling of a folder typed in another case (R).

Why one way: a dash in the key is a dash in the name, or stood for a `/`. With no dash allowed before the name, the first two dashes are the slashes.

Checked (R), with keys compared without case, since that is how a hub folder on macOS and Windows opens:

- over 3,368,400 addresses built from awkward parts (dashes at every place, dots, capitals, `.git`, names that end in a hash), today's rule gives a key that another address already has 2,191,513 times, and this one never;
- for 48 keys with a hash, the plain address that would read as that key, with the hash in lower, upper and mixed case: none of the 144 gets it. A rule that looks for a lower-case hash only fails this test.

What the common forms give (R):

| Address | Key |
|---|---|
| `github.com/acme/widget`, over https, ssh or `git@host:` | `github.com-acme-widget`, as today |
| `github.com/my-org/widget`, any form | `github.com-my-org-widget-e174ddb2991f6c16` |
| `gitlab.com/group/sub/widget`, any form | `gitlab.com-group-sub-widget-385f9ab2f4505916` |
| Azure DevOps, a server with one-part paths | with a hash |
| a local path, `file://`, a remote helper such as `codecommit::` | with a hash |
| no remote | `path-`, the folder, and a hash |

### 5.3 The old files

An older version left `repo-key` and `workstream-id` in `<root>/.director/`. They are looked at only at first sight.

git is asked before anything looks into `.director`, which can be a link the repository ships. An old file counts as absent when it is a folder, which Director never made, when git tracks it, when git tracks `.director` itself (a link, or a submodule), or when `.director` is a git checkout of its own. It is then the repository's. Each file is judged alone: when a pull request ships something else in the folder, git leaves the user's own files beside it (R), and they stay the user's. A name git tracks in another spelling counts when it opens the same file. What git tracks is asked with the `ls-files` call of v1.28.1 (repokey.go:96), in the root the folder is in. If git cannot say, that is an error.

In a linked worktree the main checkout's `repo-key` is always looked at as well, by the same rules, and never its id. The main checkout is the folder that holds the shared git dir, when that is named `.git` and git takes the folder for the root of a checkout, which it does not around a bare repository. In other layouts it is not looked for, and row 1 below catches a difference later.

The old id is used when `event.ValidWorkstreamName` accepts it. It cannot be left to derivation: on the maintainer's machine 8 of 37 stored ids differ from what would be derived now, because the branch changed since (R).

### 5.4 The choice

The first row that fits decides:

| | Situation | Key |
|---|---|---|
| 1 | the shared git dir has a key, and this root has an old one that differs | stop |
| 2 | the shared git dir has a key | that one |
| 3 | this root and the main checkout have old keys that differ | stop |
| 4 | an old key the checkout has a right to | the old one |
| 5 | any other old key | stop |
| 6 | no old key | the key of §5.2 |

An old file that is a link, too large or not readable stops the checkout as well, the id included, and so does a `.director` of the user's that leads nowhere: nobody knows what it held.

**A checkout has a right to** the path key of its shared git dir and to the key of any of its remotes, each by §5.2 or by the rule of v1.28.1. That covers a repository that got its remote after its first session, a fork whose `upstream` was added later, and every project whose key would get a hash now. On the maintainer's machine, of 37 checkouts 23 hold the key of their remote and 14 their path key. None holds anything else, and none is tracked (R, read-only scan).

**What a user does about a stop,** for the README:

- To give up an old key, delete that checkout's `.director/repo-key`. The checkout then follows the repository's key, or a new one. In a main checkout that was seen before, the key is in the git dir by now, so the other one has to be copied over it.
- To keep it, copy it to `<shared git dir>/director/repo-key`, over what is there. This moves every worktree of the repository.
- To make a clone join a project, copy that file from one of the project's checkouts, and delete the old `.director/repo-key` in every checkout of the clone.
- To make a checkout leave a project, write a key of your own in that file, and delete the checkout's old `.director/repo-key`. Deleting both is not enough: the address can give the same key again, and a worktree also looks at the main checkout's old one.

## 6. Without git

**Without the `git` program.** On macOS and Linux, a checkout seen before works. A new checkout does not: first sight fails with an error that says git is missing, and saves nothing. On Windows, and as root, every lookup needs it.

Reading the address from `.git/config` directly was tried: a prototype agreed with git on 37 of 37 real checkouts. It was wrong for an `insteadOf` shorthand, an included config file and reftable. At first sight an error is stored for good, so this is the one moment to ask the program that knows. Everything after it is files.

**In a folder that is not a git checkout.** Nothing, as today: `director adopt` stops with the `git init` remedy. This design does not change that limit, and does lean on it, since the git dir is the one place in a checkout that its content cannot reach. The older reason for the limit is gone, though: no live code asks git whether a branch still exists. If such folders are ever wanted, the way in is an explicit `director adopt` that records the folder's path in the hub. Out of scope here.

## 7. Upgrading and going back

**Upgrading** is replacing the binary. Each checkout moves over at its next lookup, and the old `.director/` stays where it is. The release notes say:

- **A checkout can stop after the upgrade** when its stored key is neither its folder's nor one of its remotes': a repository renamed on its server, a folder moved after its first session without a remote, a key set by hand. It can also stop when two worktrees of one repository hold different keys, or when a new worktree of a repository without a main checkout was opened before the old ones. §5.4 says how to settle each. The notes of v1.28.1 told users that such keys are fine (README.md:239), so this has to be said.
- **A new clone of an existing project can start out empty,** when the address now gets a hash: an owner or host with a dash, a nested path, Azure DevOps, a local path. A notice says so, and copying one file from an old checkout joins it.
- **Identity files you committed** are not used. Note the key first. v1.28.1 already refuses such a checkout.
- **Once, Director can say that it kept an old key** for a project whose address would get a hash now. §8 says what that leaves open, and how to close it.
- **A checkout made from an address that passes for another** keeps the key v1.28.1 gave it. Look at `git remote -v` where you are not sure, and make the checkout leave the project (§5.4).

**Going back to v1.28.1.** Old checkouts find their old folder as it was. v1.28.1 works in checkouts first seen by the new version too, by deriving again, and that can give another answer: a key without its hash, the remote's key where a worktree had joined a path key or the remote came later, another id where the branch changed. To keep the identity, copy both files into the checkout's `.director/` before going back.

**Forward again:** the files in the git dir still count. What v1.28.1 wrote in between under another key stays in that project.

## 8. What this does not catch

This is the state with sections 5.1 and 5.2 and the notices of 4.5. Until they are built, every project is open to an address with the same key, malformed addresses included, and no notice is given: the README says what holds now.

- **An unpacked archive that brings its own `.git`.** It can carry the user's address, or a `director/` folder that names a project, and its files belong to the user who unpacked it. It can also run commands the moment anything runs `git status` in it, so joining a project is not the worst it can do.
- **An existing project whose address would get a hash now.** It keeps its key without one, so an address that gives that key plainly joins it: the project of `acme-foo/bar` is still open to `acme/foo-bar`. New projects are closed on both sides. To close an old one, rename its folder in the hub to the key with the hash, and write that key in its checkouts.
- **A checkout an older version let in.** §7 says how to find and remove one.
- **Another account or another port on the same host.** The user name and the port are not part of a key: with them, the ssh and https clones of one repository would be two projects. So `mallory@shared.example:team/project` and `you@shared.example:team/project` are the same, and so are `host:team/project`, in the home folder, and `host:/team/project`.
- **A stranger's fork with the user's repository as `upstream`,** as `gh repo clone` sets it up. It joins the user's project, as every fork does today. So does a pull request, or a submodule with the user's own address.
- **A submodule whose name is used again.** A pull request can keep the name and change the address. git keeps the git dir, and the identity with it.
- **A path key names a place.** A repository made where another one without a remote used to be takes its project.
- **Names that differ only in case** share a hub folder on macOS and Windows, as today, also where the server tells them apart.
- **A planted `.director/`** that git does not show as tracked, there before Director has saved an identity: left by `git apply` or an archive without `.git`, or under a name only the filesystem takes for `.director`. Its key makes the checkout stop, or join the project whose key v1.28.1 gave for the checkout's own address. So it takes a planted file and an address made for it together: `acme-foo/bar` with a planted key joins `acme/foo-bar`, with a notice. Its id can put events under a wrong name, in the right project.
- **A pull request that ships `.director/repo-key`,** checked out before the new version first sees the checkout. git replaces the user's ignored file with the shipped one and removes it on the way back (R), so an old path key is lost, as today. The first notice then tells the user that the hub holds a project under it.
- **A `.git` that another account can write to.** git trusts the config in it, so that account can already have git run a command as the user.
- **`GIT_DISCOVERY_ACROSS_FILESYSTEM`.** With it git goes on past the edge of a filesystem, and Director does not. Director reads none of git's variables (`internal/testenv`), with one exception, §4.1.

Closed compared with v1.28.1, for checkouts first seen by the new version and without a planted `.director/`: `acme-foo/bar` against any project of `acme/foo-bar`; malformed addresses. And for all of them: a planted key of a project the address has nothing to do with; an exported `GIT_DIR` or `GIT_WORK_TREE`.

## 9. Tests

The maintainer has approved replacing `TestResolveWritesNothingUnderGit` and the other tests of `gitignore_test.go`. Their place is taken by: a lookup writes nothing in the work tree, through a symlinked `.director` or a symlinked working folder included, and `status`, `add -A` and `clean -fdx` see and remove nothing.

**These also have to change,** approved by the maintainer on 2027-01-01.

Other behavior:

| Test | Today | After |
|---|---|---|
| `TestTrackedIdentityStateIsRefused` (identity), `TestSessionStartIgnoresStateARepositoryShips` (hook) | no identity | the checkout's own identity, and none of the shipped text |
| `TestAGitDirectoryARepositoryShipsIsRefused` (identity) | refused | the checkout around it; still runs no command |
| `TestStopGuardIsQuietWhereIdentityIsRefused`, `TestFlushNudgeIsQuietWhereIdentityIsRefused` (hook) | refused because of a shipped folder | the same checks, with a stop of §5.4 as the cause |

The same check, on a new path or number of calls:

- identity: `TestEveryGitCallAfterTheRootRunsInIt` (every call, and not all but the first), `TestResolveDerivesToplevelOnce` (a second lookup runs no git, or one call on Windows), `TestStoredRepoKeyMustBeAPlainName`, `TestStoredRepoKeyIsNoReservedWindowsName`, `TestIdentityFilesThatAreLinksAreRefused`, `TestOversizedIdentityFilesAreRefused`;
- cmd: `TestC18RemovedVerbs`, `TestInvalidDefaultWorkstream`, `TestRouteRefusalsPrintACheckoutDefaultOnOneLine`, `TestAShippedRepoKeyCannotOverwriteAFile`, `TestAShippedWorkstreamIDCannotForgeAdoptOutput`, and the helper that edits an id by hand;
- hook: `TestSessionStartNeutralizesACheckoutDefaultWithLineBreaks`;
- integration: `TestT3ResumeAcrossCompaction`;
- testenv: the entry that describes how `git.go` uses the environment (testenv_test.go:63).

The key rule changes no existing test: the addresses they use get no hash, and those without a remote only ask for a key that starts with `path-`.

New, each of which must fail when its guard is removed:

- every row of the tables in §4.3, §4.4, §5.1, §5.2 and §5.4, and every kind of right in §5.4;
- the exhaustive search of §5.2 on a smaller alphabet, the forged hashes, and the differential test of §5.1 with a fixed list of addresses;
- a linked worktree seen before its main checkout, where the main one holds a path key and the repository has a remote: both get the path key. And the same with a pull request that ships `.director/` checked out in either one: its key is ignored;
- a pull request that ships another file in `.director/`: the user's own key and id are used;
- a name outside ASCII, a relative remote, and two folders that differ in `-` and `/`: a key each;
- two worktrees of one repository first seen at once, with different old keys: one key;
- a git dir that cannot be written: an answer, and nothing half saved;
- no git process on the second lookup, by a runner that fails when called;
- ownership, through a seam, since a test cannot change a file's owner; and a pipe named `.git`, which must not block;
- no stop or notice contains a stored key or an address.

Before release: the attack reproductions kept from v1.28.1, on both binaries; the address comparison of v1.28.1, to show that an address that gets no hash has the key it had; and the time of a PostToolUse hook before and after, 50 runs each.

## 10. What goes

- `refuseTrackedState` on the path of every call, `toplevel`, `sameGitDir`, and all of `gitignore.go`.
- The git calls for the branch on every lookup.

The unused status renderer, `fleet.List` and `fleet.BranchAlive`, which ran git in a folder a fleet row names, went with #142 on 2027-01-01.

## 11. Order of work

1. **The unused code:** done, #142.
2. **The git dir,** one pull request: §4.1 with a test that compares it with git on every layout, then storage, then the old files, all with the key as it is derived today. Parts of it alone would leave checkouts with two identities.
3. **The key rule** of §5.1 and §5.2, and the notices. It must not ship before step 2: while each worktree still derives its own key, every new worktree of a project whose address gets a hash would split off from it.
4. **Docs with each:** the README's hub layout, "When Director refuses a checkout" and upgrade section, `SECURITY.md` (which promises writes only in the hub and `.director/`), the risk table in architecture 11, and an ADR for §2.
