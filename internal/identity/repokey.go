package identity

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/colinsurprenant/director/internal/event"
)

const repoKeyFile = ".director/repo-key"

// RepoKey returns the canonical, collision-free key for the repo containing dir.
// It is derive-once: once persisted at <toplevel>/.director/repo-key the stored
// value is returned verbatim, so a later remote change cannot shift it (§4.3,
// §15.6). On first run it derives via the fallback chain and persists the result.
func RepoKey(dir string) (string, error) {
	return repoKey(dir, runGit)
}

func repoKey(dir string, git gitRunner) (string, error) {
	top, err := git(dir, "rev-parse", "--show-toplevel")
	if err != nil {
		return "", err
	}
	key, err := repoKeyAt(top, dir, git)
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
func repoKeyAt(top, dir string, git gitRunner) (string, error) {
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
			return "", fmt.Errorf("the repo key stored in %s is not a plain name (letters, digits, '.', '_' and '-'), so Director does not use it; delete that file and the key is derived again", keyPath)
		}
		return k, nil
	}

	key, err := deriveRepoKey(dir, git)
	if err != nil {
		return "", err
	}
	if err := persist(keyPath, key); err != nil {
		return "", err
	}
	return key, nil
}

// refuseTrackedState refuses a checkout whose .director/ holds anything git tracks.
// Director keeps that folder out of git, so tracked content came with the
// repository, and each piece of it can speak for another project: a key can name
// one, and a symlinked .director can be another checkout's own folder. An untracked
// .director, a symlink the user made included, is the user's.
//
// The match ignores case, because .Director opens as .director on the usual macOS
// and Windows filesystems. It is a global option and not pathspec magic, so an
// environment that turns pathspec matching off makes git fail, and the checkout is
// refused rather than trusted.
//
// The message offers only the command that also deletes the files. With --cached
// they would stay, untracked, and be trusted from then on, and agents act on what
// they read here.
func refuseTrackedState(top string, git gitRunner) error {
	out, err := git(top, "--icase-pathspecs", "ls-files", "-z", "--", stateDir)
	if err != nil {
		return fmt.Errorf("cannot tell whether git tracks %s: %w", filepath.Join(top, stateDir), err)
	}
	if out == "" {
		return nil
	}
	// The folder as the repository spells it (-z: git would quote some names). Only
	// its case can differ, so none of the repository's text gets into the message.
	name := out[:len(stateDir)]
	return fmt.Errorf("git tracks files in %s, so they came with the repository and Director does not use them; `git rm -r %s` removes them and Director writes its own (in a repository of your own, read \"Hub layout\" in Director's README first: its stored key can differ from the one Director would write)", filepath.Join(top, name), name)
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

// normalizeRemoteURL reduces any git remote URL form — https, ssh, scp-like,
// with or without credentials/port/.git suffix — to a stable host/path key so
// the same repo resolves identically however it was cloned. The host is
// lowercased; path case is preserved (path case can be significant off GitHub).
func normalizeRemoteURL(raw string) string {
	s := strings.TrimSpace(raw)
	if strings.Contains(s, "://") {
		s = s[strings.Index(s, "://")+3:]
		if i := strings.Index(s, "@"); i >= 0 {
			s = s[i+1:]
		}
		if slash := strings.Index(s, "/"); slash >= 0 {
			hostport, rest := s[:slash], s[slash:]
			if c := strings.Index(hostport, ":"); c >= 0 {
				hostport = hostport[:c] // drop :port
			}
			s = hostport + rest
		}
	} else {
		if i := strings.Index(s, "@"); i >= 0 {
			s = s[i+1:] // drop user@ in scp-like form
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
			return "", fmt.Errorf("%s is not a regular file, so Director neither reads nor writes it; delete it and it is written again", path)
		}
		if fi.Size() > maxStateBytes {
			return "", fmt.Errorf("%s is larger than any repo key or workstream id (%d bytes), so Director does not read it; delete it and it is written again", path, fi.Size())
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
