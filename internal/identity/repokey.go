package identity

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/colinsurprenant/director/internal/event"
)

const repoKeyFile = ".director/repo-key"

// RepoKey returns the canonical key for the repo containing dir. It is not free of
// collisions: the slug turns / into -, so acme-foo/bar and acme/foo-bar on one host
// share a key.
// It is derive-once: once persisted at <toplevel>/.director/repo-key the stored
// value is returned verbatim, so a later remote change cannot shift it (§4.3,
// §15.6). On first run it derives via the fallback chain and persists the result.
func RepoKey(dir string) (string, error) {
	return repoKey(dir, runGit)
}

func repoKey(dir string, git gitRunner) (string, error) {
	top, err := toplevel(dir, git)
	if err != nil {
		return "", err
	}
	key, err := repoKeyAt(top, git)
	if err != nil {
		return "", err
	}
	ensureStateIgnored(top)
	return key, nil
}

// repoKeyAt is repoKey with the repo toplevel already resolved by the caller. It
// exists so resolve() — which needs the toplevel for its own persistence path —
// can derive `git rev-parse --show-toplevel` once and reuse it for both, sparing
// an extra git fork on the hot hook path (identity.Resolve runs per PostToolUse).
func repoKeyAt(top string, git gitRunner) (string, error) {
	if err := refuseTrackedState(top, git); err != nil {
		return "", err
	}
	keyPath := filepath.Join(top, repoKeyFile)
	k, err := readState(keyPath)
	if err != nil {
		return "", err
	}
	if k != "" {
		// The file sits in the work tree, so a repository can ship it. An unchecked
		// key would name a log, a CHARTER and a manifest outside the hub. Refused
		// rather than derived again: a silent switch to another key would hide the
		// project's own log. The content stays out of the message, which agents read.
		if !event.ValidRepoKey(k) {
			return "", fmt.Errorf("the repo key stored in %s cannot name a project folder (letters, digits, '.', '_' and '-', and on Windows no name it reserves), so Director does not use it; if nobody set it by hand, delete that file and the key is derived again, and if someone did, read \"When Director refuses a checkout\" in Director's README first, or the project's log stays under the old name", shown(keyPath))
		}
		return k, nil
	}

	key, err := deriveRepoKey(top, git)
	if err != nil {
		return "", err
	}
	if err := persist(keyPath, key); err != nil {
		return "", err
	}
	return key, nil
}

// refuseTrackedState refuses a checkout whose .director/ came with the repository:
// git tracks something in it, or it is a git checkout of its own. Director keeps the
// folder out of git and never makes it a repository. What a repository ships there
// can speak for another project: a key can name one, and a symlinked .director can
// be another checkout's own folder. An untracked .director, a symlink the user made
// included, is the user's.
//
// The second test is for a submodule. While the branch that has it is checked out git
// tracks it, but switching to a branch without it leaves the folder, untracked.
//
// The match ignores case, because .Director opens as .director on the usual macOS
// and Windows filesystems. It is a global option and not pathspec magic, so an
// environment that turns pathspec matching off makes git fail, and the checkout is
// refused rather than trusted.
//
// It sees what git tracks now. Files that came with a repository and are not tracked
// any more, or not yet, pass: after git apply or a mixed reset of a pull request, or
// in an unpacked archive. So does a name that only the filesystem takes for
// .director: on an HFS+ volume, and on Windows with core.protectNTFS off. The README
// says so.
//
// The message gives no command, since agents act on what they read here and no single
// one is right: --cached leaves hostile files in place, untracked and so trusted, and
// in a home folder that is a git repository .director can be the hub itself.
func refuseTrackedState(top string, git gitRunner) error {
	dir := filepath.Join(top, stateDir)
	// No fsmonitor: git would run that command, the user's own too, on every lookup.
	// An empty value turns it off in every version of git.
	// With --sparse a sparse index stays as it is: expanding it is slow, and in a
	// partial clone can fetch from the remote. git before 2.35 does not know it.
	out, err := git(top, "-c", "core.fsmonitor=", "--icase-pathspecs", "ls-files", "--sparse", "-z", "--", stateDir)
	if err != nil {
		out, err = git(top, "-c", "core.fsmonitor=", "--icase-pathspecs", "ls-files", "-z", "--", stateDir)
	}
	if err != nil {
		return fmt.Errorf("cannot tell whether git tracks %s: %w", shown(dir), err)
	}
	why := "git tracks files in it"
	if out != "" {
		// As the repository spells it, for the commands in the README. The match
		// leaves only the case open, so this is none of its text.
		dir = filepath.Join(top, out[:len(stateDir)])
	} else {
		if !leftBySubmodule(dir) {
			return nil
		}
		why = "it is a git checkout of its own"
	}
	return fmt.Errorf("Director keeps out of this checkout, because %s may have come with the repository: %s; what to do is under \"When Director refuses a checkout\" in its README, and depends on who wrote that folder: ask the user before you remove or untrack anything", shown(dir), why)
}

// leftBySubmodule reports whether dir is a real folder that is a git checkout of its
// own. A symlink is not: git removes a tracked one with the branch that has it, so
// one that is still there is the user's, wherever it points.
func leftBySubmodule(dir string) bool {
	if fi, err := os.Lstat(dir); err != nil || !fi.IsDir() {
		return false
	}
	_, err := os.Lstat(filepath.Join(dir, ".git"))
	return err == nil
}

// shown is path as a message may print it: a submodule's path is the repository's
// text, and must not send a control character to a terminal.
func shown(path string) string {
	return strings.Map(func(r rune) rune {
		if event.IsControlRune(r) {
			return ' '
		}
		return r
	}, strings.ToValidUTF8(path, "\uFFFD"))
}

// deriveRepoKey runs the §4.3 fallback chain: a normalized remote URL when one
// exists (collapsing fork→upstream), else the slug of the shared git-common-dir
// — which collapses every worktree of one repo to a single key because they all
// share that directory.
func deriveRepoKey(dir string, git gitRunner) (string, error) {
	if url, ok := preferredRemote(dir, git); ok {
		// A remote such as ".." slugs to no usable name; the common dir always does.
		if key := slugSegment(normalizeRemoteURL(url)); event.ValidRepoKey(key) {
			return key, nil
		}
	}

	commonDir, err := git(dir, "rev-parse", "--git-common-dir")
	if err != nil {
		return "", err
	}
	if !filepath.IsAbs(commonDir) {
		abs, err := filepath.Abs(dir)
		if err != nil {
			return "", err
		}
		commonDir = filepath.Join(abs, commonDir)
	}
	if resolved, err := filepath.EvalSymlinks(commonDir); err == nil {
		commonDir = resolved
	}
	return "path-" + slugSegment(commonDir), nil
}

// preferredRemote returns the URL of the remote that best identifies the repo:
// upstream (so a fork collapses to its canonical parent) over origin over the
// first remote git lists. ok is false when the repo has no remotes.
func preferredRemote(dir string, git gitRunner) (string, bool) {
	out, err := git(dir, "remote")
	if err != nil || strings.TrimSpace(out) == "" {
		return "", false
	}
	remotes := strings.Fields(out)
	for _, pref := range []string{"upstream", "origin"} {
		for _, r := range remotes {
			if r == pref {
				if url, err := git(dir, "remote", "get-url", r); err == nil && url != "" {
					return url, true
				}
			}
		}
	}
	if url, err := git(dir, "remote", "get-url", remotes[0]); err == nil && url != "" {
		return url, true
	}
	return "", false
}

// What git takes for a URL, as opposed to host:path or a local path: a scheme of these
// characters and "://". evil.example:x://github.com/a/b is none, and git refuses it, so its
// key must not be the one of github.com/a/b.
// The name of a remote helper goes in front, as in codecommit::us-east-1://repo, and
// what follows it need not be a URL.
var (
	urlScheme    = regexp.MustCompile(`^([A-Za-z0-9][A-Za-z0-9+.-]*)://`)
	remoteHelper = regexp.MustCompile(`^(?:[A-Za-z0-9][A-Za-z0-9+.-]*::)+`)
)

// hostEnd returns the characters that end the host in a URL with this scheme. git takes
// ssh and git URLs apart itself, and only at the path. Others go to curl, or to a helper.
func hostEnd(scheme string) string {
	switch scheme {
	case "ssh", "git", "git+ssh", "ssh+git":
		return "/"
	}
	return "/?#"
}

// normalizeRemoteURL reduces any git remote URL form — https, ssh, scp-like,
// with or without credentials/port/.git suffix — to a stable host/path key so
// the same repo resolves identically however it was cloned. The host is
// lowercased; path case is preserved (path case can be significant off GitHub).
func normalizeRemoteURL(raw string) string {
	s := strings.TrimSpace(raw)
	helper := remoteHelper.FindString(s)
	address := s[len(helper):]
	if m := urlScheme.FindStringSubmatch(address); m != nil {
		s = address[len(m[0]):]
		// The host is the part before the path, after its last @ and without the port.
		// An @ further on is part of the path, and taking the host from there would let
		// a URL pass for any other.
		end := strings.IndexAny(s, hostEnd(m[1]))
		if end < 0 {
			end = len(s)
		}
		host, rest := s[:end], s[end:]
		host = host[strings.LastIndex(host, "@")+1:]
		if strings.Contains(rest, "/") {
			host, _, _ = strings.Cut(host, ":") // without a path the port stays, as it always did
		}
		s = host + rest
	} else {
		// The user name goes, in host:path and after a helper, and the helper's name goes
		// with it. Where there is no user name the helper's stays, as in hg::/srv/x.
		end := strings.IndexAny(address, ":/")
		if helper != "" {
			if end = strings.IndexAny(address, ":/?#"); end < 0 {
				end = len(address)
			}
		} else if end < 0 || address[end] != ':' {
			end = 0 // a local path
		}
		if at := strings.LastIndex(address[:end], "@"); at >= 0 {
			s = address[at+1:]
		}
		s = strings.Replace(s, ":", "/", 1) // host:path -> host/path
	}
	s = strings.TrimSuffix(strings.TrimSuffix(strings.TrimSuffix(s, "/"), ".git"), "/")
	if slash := strings.Index(s, "/"); slash >= 0 {
		return strings.ToLower(s[:slash]) + s[slash:]
	}
	return strings.ToLower(s)
}

// slugSegment collapses s into one filesystem-safe path segment: it keeps
// [A-Za-z0-9._-] and replaces every other run with a single '-'.
func slugSegment(s string) string {
	var b strings.Builder
	prevDash := false
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '.', r == '_':
			b.WriteRune(r)
			prevDash = false
		case r == '-':
			b.WriteRune(r)
			prevDash = true
		default:
			if !prevDash {
				b.WriteByte('-')
				prevDash = true
			}
		}
	}
	return strings.Trim(b.String(), "-")
}

// maxStateBytes bounds an identity file. It is far above what either can hold: a
// key and a workstream name both have to fit in a file name.
const maxStateBytes = 4096

// readState returns the trimmed content of an identity file, or "" when there is
// none to read, which sends the caller on to derive the value and persist it. A
// symlink is refused: a repository can ship one, and it would be read, and then
// written, wherever it points. persist relies on this check, since every write
// follows a read here.
//
// A file over maxStateBytes is refused too, before it is read: this runs on every
// tool call, and what it returns is copied into the hub.
func readState(path string) (string, error) {
	if fi, err := os.Lstat(path); err == nil {
		if !fi.Mode().IsRegular() {
			return "", fmt.Errorf("%s is not a regular file, so Director neither reads nor writes it; delete it and it is written again", shown(path))
		}
		if fi.Size() > maxStateBytes {
			return "", fmt.Errorf("%s is larger than any repo key or workstream id (%d bytes), so Director does not read it; delete it and it is written again", shown(path), fi.Size())
		}
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return "", nil
	}
	return strings.TrimSpace(string(b)), nil
}

func persist(path, val string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, []byte(val+"\n"), 0o644)
}
