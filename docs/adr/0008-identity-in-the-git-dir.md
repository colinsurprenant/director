# 0008. Identity is kept in the git dir

- **Status:** Accepted
- **Date:** 2027-01-01

## Context

Which project a checkout belongs to was written down in its work tree, in `.director/repo-key` and `.director/workstream-id`. A repository can ship files there. With one, it could have the state of another of the user's projects loaded into a session, and have that session write to it.

v1.28.1 asked git on every lookup whether it tracks anything in that folder, and refused the checkout if so. That left what git does not show: files from `git apply` or an unpacked archive, and names that only the filesystem takes for `.director`. It also cost one more git process per tool call, on top of two.

## Decision

1. **The repo key is kept in the shared git dir and the workstream id in the worktree's own.** git tracks nothing there, so a repository cannot ship a file into it. All worktrees of a repository share one key.
2. **The checkout is found from files,** by the exact name `.git`, after every link in the path is resolved, and its owner is checked as git does. Where the owner is not the user, and on Windows, git is asked.
3. **git is asked for the rest once,** when Director first sees a checkout. After that a lookup reads files.
4. **Files of older versions are taken over once,** when the checkout explains their key: it is the key of its folder or of one of its remotes. The first checkout of a repository that is seen gives the repository its key, a linked worktree asks the main checkout first, and a checkout whose old key differs stops. So does one whose old key nothing explains, and the session says that the user has to choose.

The [design](../specs/2027-01-01-identity-in-git-dir-design.md) has the details, the tests and the gaps that stay open.

## Alternatives considered

- **Keep the files in the work tree and check them better.** Each review of v1.28.1 found another way for a file to be there without git saying so.
- **Keep the identity in the hub, by path.** A moved checkout would have to be confirmed again.
- **Never start git.** A prototype that read `.git/config` agreed with git on 37 of 37 checkouts, and was wrong for address shorthands, included config files and reftable storage. What is found at first sight is stored for good, so this is the moment to ask the program that knows.
- **Ask the user before a checkout joins a project.** Hooks cannot ask a person. The agent would read the question, and could answer it.

## Consequences

- A hook that runs on every tool call takes about 3 ms where it took about 30 (macOS, git 2.53, 50 runs).
- `git clean` and `git add -A` no longer touch Director's files, and a worktree can be removed without `--force`.
- Where the git dir cannot be written, every lookup asks git again for what is missing there: an unsaved key follows the remote, and an unsaved id the branch, unless an older version left one. In a checkout that waits for the user's choice git is asked again each time too.
- Director depends on git more than before: a folder that is no git checkout has no place for an identity that its content cannot reach.
- An old key that Director cannot explain stops it until the user has chosen, where earlier versions used it.
