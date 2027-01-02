# Security policy

## Report a vulnerability

Please report it privately, not in a public issue or pull request: [open a private report](https://github.com/colinsurprenant/director/security/advisories/new) (on GitHub: Security, then Advisories, then "Report a vulnerability").

It helps to include:

- the output of `director version`, your OS, and the coding agent you use
- what the attacker controls: a repository you clone, its remote address, the text of an event
- the steps, on a throwaway hub if you can (`DIRECTOR_HUB=$(mktemp -d)`)

Director is an open source project with one maintainer, so all of this is best effort and not a guarantee. The aim is a first answer within a week and, for a confirmed problem, a fix in a new release and a published advisory that credits you, unless you prefer none.

## Supported versions

Security fixes go into a new release, so please check that the problem is still there in the [latest one](https://github.com/colinsurprenant/director/releases/latest). There are no backports.

## What Director trusts, and what it does not

Director's hooks run with your privileges when a coding agent starts a session, and what they print reaches the agent as its authoritative state. That makes two boundaries matter.

**The hub is trusted.** Whoever can write to it (`~/.director`, or your `DIRECTOR_HUB`) can tell your agents what to believe. Keep it writable by you alone, and if you sync it between machines, protect the place it syncs through as you would your shell configuration.

**A repository you open is not trusted.** Which project it belongs to is kept in its git dir, where it cannot ship a file unless git's own protection of `.git` is turned off, and Director uses nothing that git tracks in a `.director/` folder, where older versions kept it. These are vulnerabilities, and reports about them are welcome:

- a repository that makes Director read or write a file outside the hub and the repository's own git dir, apart from reading its `.director/`, which it does until it has saved an identity
- a repository that gets its own text into a session as Director state
- text from a repository or an event that reaches your terminal as an escape sequence, except the body `director show` prints, which is the record exactly as stored (`show --json` escapes it)
- a change to your agent's settings by `director install` or `uninstall` beyond Director's own entries

Some cases are known and still open. The README lists [what Director does not catch](README.md#when-director-refuses-a-checkout). A report that one of them is worse than it says there is welcome too.

These are not vulnerabilities in Director:

- anything that needs write access to your hub or your user account first
- an agent that follows instructions in a CHARTER or an event you or your sessions wrote
- a flaw in a coding agent itself: report it to its vendor

## Network and downloads

The `director` binary opens no network connection itself and sends no telemetry. It runs `git`, which can fetch missing objects in some partial clones, and `director doctor` also runs the `director` binaries it finds and the command-line tools of some of the coding agents it checks.

`install.sh` downloads a release from GitHub and checks it against the release's `checksums.txt`. That catches a damaged download. It does not prove who built the file, since both come from the same release, and releases are not signed yet.
