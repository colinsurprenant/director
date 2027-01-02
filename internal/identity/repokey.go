package identity

import (
	"errors"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/colinsurprenant/director/internal/event"
)

// RepoKey returns the canonical key for the repo containing dir. It is not free of
// collisions: the slug turns / into -, so acme-foo/bar and acme/foo-bar on one host
// share a key.
// It is derive-once: once saved in the git dir the stored value is returned verbatim, so
// a later remote change cannot shift it (§4.3, §15.6).
func RepoKey(dir string) (string, error) {
	ws, err := Resolve(dir)
	return ws.RepoKey, err
}

func repoKey(dir string, git gitRunner) (string, error) {
	ws, err := resolve(dir, git)
	return ws.RepoKey, err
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
	urls, err := remoteURLs(dir, git, 1)
	if err != nil {
		return "", err
	}
	if len(urls) > 0 {
		if key, ok := remoteKey(urls[0]); ok {
			return key, nil
		}
	}
	return pathKey(dir, git)
}

// explainedKeys returns every key that is this checkout's own: that of its folder and
// those of all its remotes.
func explainedKeys(dir string, git gitRunner) ([]string, error) {
	path, err := pathKey(dir, git)
	if err != nil {
		return nil, err
	}
	urls, err := remoteURLs(dir, git, -1)
	if err != nil {
		return nil, err
	}
	keys := []string{path}
	for _, url := range urls {
		if key, ok := remoteKey(url); ok {
			keys = append(keys, key)
		}
	}
	return keys, nil
}

// remoteKey is the key of a remote's URL. ok is false for one such as "..", which slugs
// to no usable name; the common dir always does.
func remoteKey(url string) (key string, ok bool) {
	key = slugSegment(normalizeRemoteURL(url))
	return key, event.ValidRepoKey(key)
}

func pathKey(dir string, git gitRunner) (string, error) {
	commonDir, err := gitCommonDir(dir, git)
	if err != nil {
		return "", err
	}
	return "path-" + slugSegment(commonDir), nil
}

// gitCommonDir is the real path of the shared git dir. git gives it, and not the walk of
// findRoot, because git knows how a folder typed in another case is really spelled.
func gitCommonDir(dir string, git gitRunner) (string, error) {
	commonDir, err := git(dir, "rev-parse", "--git-common-dir")
	if err != nil {
		return "", err
	}
	if !filepath.IsAbs(commonDir) {
		top, err := git(dir, "rev-parse", "--show-toplevel")
		if err != nil {
			return "", err
		}
		commonDir = filepath.Join(top, commonDir)
	}
	if resolved, err := filepath.EvalSymlinks(commonDir); err == nil {
		commonDir = resolved
	}
	return commonDir, nil
}

// remoteURLs returns the URLs of the first max remotes that have one, or of all when max
// is negative, the one that best identifies the repo first: upstream (so a fork collapses
// to its canonical parent) over origin over the others as git lists them.
//
// A failure is an error and not "no remote", since the key is saved for good.
func remoteURLs(dir string, git gitRunner, max int) ([]string, error) {
	out, err := git(dir, "remote")
	if err != nil {
		return nil, err
	}
	var names []string
	listed := strings.Fields(out)
	for _, pref := range []string{"upstream", "origin"} {
		if slices.Contains(listed, pref) {
			names = append(names, pref)
		}
	}
	for _, name := range listed {
		if !slices.Contains(names, name) {
			names = append(names, name)
		}
	}
	var urls []string
	for _, name := range names {
		if len(urls) == max {
			break
		}
		url, err := git(dir, "remote", "get-url", "--", name)
		// git lists a remote that has any setting, also one without a URL, and one whose
		// URL is in the user's own config, which it does not use. Asked for the URL of
		// such a remote it fails, or takes the remote's name for one, and rewrites that as
		// url.<base>.insteadOf says. So the config has to say whether there is a URL.
		var scope []string
		if err != nil {
			scope = []string{"--local", "--includes"}
		}
		has, cerr := hasURL(git, dir, name, scope...)
		switch {
		case err != nil && (has || cerr != nil):
			return nil, err
		case cerr != nil:
			return nil, cerr
		case has && url != "":
			urls = append(urls, url)
		}
	}
	return urls, nil
}

// hasURL reports whether the config gives the remote a URL. An empty one clears those
// before it and is none. One of spaces only clears nothing.
func hasURL(git gitRunner, dir, name string, scope ...string) (bool, error) {
	// With -z each value ends in a NUL: one can hold line breaks, also as its last character.
	args := append(append([]string{"config", "-z"}, scope...), "--get-all", "remote."+name+".url")
	out, err := git(dir, args...)
	if exit := (*exec.ExitError)(nil); errors.As(err, &exit) && exit.ExitCode() == 1 {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	out = strings.TrimSuffix(out, "\x00")
	last := out[strings.LastIndex(out, "\x00")+1:]
	return last != "", nil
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
