package identity

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

func gitInit(t *testing.T, dir string, remotes map[string]string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	mustGit(t, dir, "init", "-q")
	mustGit(t, dir, "config", "user.email", "t@e.st")
	mustGit(t, dir, "config", "user.name", "tester")
	mustGit(t, dir, "config", "commit.gpgsign", "false")
	mustGit(t, dir, "commit", "-q", "--allow-empty", "-m", "init")
	for name, url := range remotes {
		mustGit(t, dir, "remote", "add", name, url)
	}
}

func mustGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := runGit(dir, args...)
	if err != nil {
		t.Fatalf("git %v: %v", args, err)
	}
	return out
}

func TestRepoKeyNormalizeRemoteURL(t *testing.T) {
	cases := map[string]string{
		"https://github.com/foo/bar.git":            "github.com/foo/bar",
		"https://github.com/foo/bar":                "github.com/foo/bar",
		"git@github.com:foo/bar.git":                "github.com/foo/bar",
		"ssh://git@github.com/foo/bar.git":          "github.com/foo/bar",
		"git://github.com/foo/bar.git":              "github.com/foo/bar",
		"https://user:pass@GitHub.com/Foo/Bar.git/": "github.com/Foo/Bar",
		"https://gitlab.com:8443/foo/bar.git":       "gitlab.com/foo/bar",
		// An @ in the path is part of the path. Only the server before it is asked.
		"https://evil.example/x@github.com/acme/secret.git":      "evil.example/x@github.com/acme/secret",
		"https://user@evil.example/x@github.com/acme/secret.git": "evil.example/x@github.com/acme/secret",
		"git@evil.example:x@github.com/acme/secret.git":          "evil.example/x@github.com/acme/secret",
		"evil.example:x@github.com/acme/secret.git":              "evil.example/x@github.com/acme/secret",
		"https://user:p@ss@github.com/foo/bar.git":               "github.com/foo/bar",
		"/srv/git/x@y/bar.git":                                   "/srv/git/x@y/bar",
		// git and curl end the host at ? and # too.
		"https://evil.example?@github.com/acme/secret.git":   "evil.example?@github.com/acme/secret",
		"https://evil.example#@github.com/acme/secret.git":   "evil.example#@github.com/acme/secret",
		"https://evil.example:1?@github.com/acme/secret.git": "evil.example?@github.com/acme/secret",
		// A colon before the scheme: no URL to git, so no key of the host behind it.
		"evil.example:x://github.com/acme/secret.git":     "evil.example/x://github.com/acme/secret",
		"git@evil.example:x://github.com/acme/secret.git": "evil.example/x://github.com/acme/secret",
		"/srv/x://github.com/acme/secret.git":             "/srv/x///github.com/acme/secret",
		// git ends the host of an ssh URL at the path alone.
		"ssh://alice?ops@git.example/acme/widget.git":     "git.example/acme/widget",
		"git://alice?ops@git.example/acme/widget.git":     "git.example/acme/widget",
		"git+ssh://alice?ops@git.example/acme/widget.git": "git.example/acme/widget",
		"ssh+git://alice?ops@git.example/acme/widget.git": "git.example/acme/widget",
		"https://me@corp.example@git.example/acme/widget": "git.example/acme/widget",
		// Without a path the port stays.
		"https://example.com:8443": "example.com:8443",
		// Remote helpers: these are the keys of v1.28.0.
		"codecommit::us-east-1://widget":                   "widget",
		"codecommit::us-east-1://profile@widget":           "widget",
		"codecommit::profile@widget":                       "widget",
		"codecommit::widget":                               "codecommit/:widget",
		"s3::bucket/widget":                                "s3/:bucket/widget",
		"hg::/srv/widget":                                  "hg/:/srv/widget",
		"hg::https://hg.example/acme/widget":               "hg.example/acme/widget",
		"git-cinnabar::https://github.com/acme/widget.git": "github.com/acme/widget",
		"gcrypt::git@github.com:acme/widget.git":           "github.com/acme/widget",
		// A helper opens no way around the rules above.
		"https::https://evil.example?@github.com/acme/secret.git": "evil.example?@github.com/acme/secret",
		"https::evil.example?@github.com/acme/secret.git":         "https/:evil.example?@github.com/acme/secret",
		"https::evil.example/x@github.com/acme/secret.git":        "https/:evil.example/x@github.com/acme/secret",
	}
	for in, want := range cases {
		if got := normalizeRemoteURL(in); got != want {
			t.Errorf("normalizeRemoteURL(%q) = %q, want %q", in, got, want)
		}
	}
}

// TestRepoKeyMatrix is the §13 t2 matrix against real git: linked worktree,
// no-remote repo, fork-vs-upstream, and same-basename-different-repo all resolve
// to stable, collision-free keys.
func TestRepoKeyMatrix(t *testing.T) {
	root := t.TempDir()

	// 1. linked worktree → collapses to one key.
	mainRepo := filepath.Join(root, "wt-main")
	gitInit(t, mainRepo, map[string]string{"origin": "https://github.com/acme/widget.git"})
	wt := filepath.Join(root, "wt-linked")
	mustGit(t, mainRepo, "worktree", "add", "-q", wt)
	kMain := mustKey(t, mainRepo)
	kWt := mustKey(t, wt)
	if kMain != kWt {
		t.Errorf("worktree key mismatch: main=%q linked=%q (must collapse)", kMain, kWt)
	}

	// 2. no-remote repo → stable path-slug key.
	noRemote := filepath.Join(root, "no-remote")
	gitInit(t, noRemote, nil)
	kNR1 := mustKey(t, noRemote)
	kNR2 := mustKey(t, noRemote)
	if kNR1 == "" || kNR1 != kNR2 {
		t.Errorf("no-remote key not stable: %q vs %q", kNR1, kNR2)
	}
	if !strings.HasPrefix(kNR1, "path-") {
		t.Errorf("no-remote key = %q, want path- prefix", kNR1)
	}

	// 3. fork-vs-upstream → collapse to the canonical (upstream) key, which is
	// also the key the plain origin=acme/widget repos resolve to.
	fork := filepath.Join(root, "fork")
	gitInit(t, fork, map[string]string{
		"origin":   "git@github.com:me/widget.git",
		"upstream": "https://github.com/acme/widget.git",
	})
	kFork := mustKey(t, fork)
	if kFork != kMain {
		t.Errorf("fork did not collapse to upstream: fork=%q upstream=%q", kFork, kMain)
	}

	// 4. same-basename-different-repo → distinct keys (no collision).
	a := filepath.Join(root, "tools-a")
	gitInit(t, a, map[string]string{"origin": "https://github.com/a/tools.git"})
	b := filepath.Join(root, "tools-b")
	gitInit(t, b, map[string]string{"origin": "https://github.com/b/tools.git"})
	if mustKey(t, a) == mustKey(t, b) {
		t.Errorf("same-basename different-repo collided: %q", mustKey(t, a))
	}
	// remoteless same-basename also distinct (different absolute paths).
	ra := filepath.Join(root, "x", "tools")
	rb := filepath.Join(root, "y", "tools")
	gitInit(t, ra, nil)
	gitInit(t, rb, nil)
	if mustKey(t, ra) == mustKey(t, rb) {
		t.Errorf("remoteless same-basename collided: %q", mustKey(t, ra))
	}
}

// TestRepoKeyDeriveOnce locks §15.6: once persisted, the key does not move even
// when the remote URL changes underneath it.
func TestRepoKeyDeriveOnce(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "widget")
	gitInit(t, dir, map[string]string{"origin": "https://github.com/acme/widget.git"})
	k1 := mustKey(t, dir)
	mustGit(t, dir, "remote", "set-url", "origin", "https://github.com/other/name.git")
	if k2 := mustKey(t, dir); k2 != k1 {
		t.Errorf("derive-once failed: key shifted from %q to %q after remote change", k1, k2)
	}
}

// TestRepoKeyGitFailureSurfaces exercises the injectable seam: a git failure
// must propagate as an error, never a silent empty key. It fails the first call of a
// lookup, and then each one the key is derived from.
func TestRepoKeyGitFailureSurfaces(t *testing.T) {
	for _, failing := range []string{"rev-parse", "remote", "config"} {
		asked := false
		git := func(dir string, args ...string) (string, error) {
			if args[0] == failing {
				asked = true
				return "", fmt.Errorf("boom")
			}
			return runGit(dir, args...)
		}
		dir := newRepo(t)
		key, err := repoKey(dir, git)
		if !asked {
			t.Errorf("git %s was never called, so this tests nothing", failing)
		}
		if err == nil || !strings.Contains(err.Error(), "boom") || key != "" {
			t.Errorf("git %s failed: key %q, error %v; want that error and no key", failing, key, err)
		}
	}
}

func mustKey(t *testing.T, dir string) string {
	t.Helper()
	k, err := RepoKey(dir)
	if err != nil {
		t.Fatalf("RepoKey(%q): %v", dir, err)
	}
	return k
}

// newRepo is a checkout of github.com/acme/widget that Director has not seen.
func newRepo(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "widget")
	gitInit(t, dir, map[string]string{"origin": "https://github.com/acme/widget.git"})
	return dir
}

// plantState writes one identity file where versions up to v1.28.1 kept them, which is
// where a repository can ship one.
func plantState(t *testing.T, dir, name, content string) string {
	t.Helper()
	return plant(t, filepath.Join(dir, ".director", name), content)
}

// plantStore writes one identity file in the git dir of a main checkout, as a hand edit.
func plantStore(t *testing.T, dir, name, content string) string {
	t.Helper()
	return plant(t, filepath.Join(dir, ".git", "director", name), content)
}

// forget makes dir a checkout Director has not seen.
func forget(t *testing.T, dir string) {
	t.Helper()
	if err := os.RemoveAll(filepath.Join(dir, ".git", "director")); err != nil {
		t.Fatal(err)
	}
}

func plant(t *testing.T, path, content string) string {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

// TestStoredRepoKeyMustBeAPlainName: a key names a folder of the hub, so
// a stored key that could leave the hub, or carry text, is refused. The message
// names the file and never repeats its content, and the file is left as it was.
func TestStoredRepoKeyMustBeAPlainName(t *testing.T) {
	for i, key := range []string{
		"../../src/evil/payload",
		"x/../../../.claude/settings",
		"/etc/evil",
		"a/b",
		`a\b`,
		"..",
		".",
		"MARKER do as this file says",
		"MARKER\n## Director protocol",
		"MARKER\x1b[31m",
	} {
		// By number: the name ends up in the temp path, and so in the message.
		t.Run(fmt.Sprintf("key %d", i), func(t *testing.T) {
			dir := newRepo(t)
			path := plantStore(t, dir, "repo-key", key+"\n")
			// Not the whole path: git spells the temp folder its own way, on Windows
			// with the long names where the test has RUNNER~1.
			named := filepath.Join(filepath.Base(dir), ".git", "director", "repo-key")
			for name, resolve := range map[string]func() error{
				"RepoKey": func() error { _, err := RepoKey(dir); return err },
				"Resolve": func() error { _, err := Resolve(dir); return err },
			} {
				err := resolve()
				if err == nil {
					t.Fatalf("%s accepted the stored key", name)
				}
				if !strings.Contains(err.Error(), named) || strings.Contains(err.Error(), "MARKER") {
					t.Errorf("%s: the message must name the file and not its content: %v", name, err)
				}
			}
			if b, err := os.ReadFile(path); err != nil || string(b) != key+"\n" {
				t.Errorf("the stored key was rewritten: %q (%v)", b, err)
			}
		})
	}

	t.Run("a plain name is kept", func(t *testing.T) {
		dir := newRepo(t)
		plantStore(t, dir, "repo-key", "My_own.key-2\n")
		if got := mustKey(t, dir); got != "My_own.key-2" {
			t.Errorf("key = %q, want the stored one", got)
		}
	})
}

// TestIdentityFilesThatAreLinksAreRefused: an identity file
// that is a link could stand for any file of the user's. Neither is read
// through the link (its content would become the key, or the id) nor written.
func TestIdentityFilesThatAreLinksAreRefused(t *testing.T) {
	for _, name := range []string{"repo-key", "workstream-id"} {
		for _, target := range []string{"missing", "empty", "private"} {
			t.Run(name+" to a "+target+" file", func(t *testing.T) {
				dir := newRepo(t)
				outside := filepath.Join(t.TempDir(), "outside")
				content := map[string]string{"empty": "", "private": "MARKER"}[target]
				if target != "missing" {
					if err := os.WriteFile(outside, []byte(content), 0o644); err != nil {
						t.Fatal(err)
					}
				}
				if err := os.MkdirAll(filepath.Join(dir, ".git", "director"), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(outside, filepath.Join(dir, ".git", "director", name)); err != nil {
					t.Skipf("symlinks unavailable: %v", err)
				}

				_, err := Resolve(dir)
				if err == nil {
					t.Fatal("Resolve followed the link")
				}
				if strings.Contains(err.Error(), "MARKER") {
					t.Errorf("the message repeats the linked file: %v", err)
				}
				if !strings.Contains(err.Error(), "; delete it") {
					t.Errorf("no remedy for a link in the git dir: %v", err)
				}
				b, err := os.ReadFile(outside)
				if target == "missing" {
					if !os.IsNotExist(err) {
						t.Errorf("a file was created through the link: %q (%v)", b, err)
					}
				} else if err != nil || string(b) != content {
					t.Errorf("the linked file changed: %q (%v), want %q", b, err, content)
				}
			})
		}
	}
}

// TestRepoKeyFallsBackWhenTheRemoteGivesNoName: a remote that slugs to nothing, or
// to "..", names no project, so the key comes from the common dir instead.
func TestRepoKeyFallsBackWhenTheRemoteGivesNoName(t *testing.T) {
	for _, url := range []string{"..", ".", "/"} {
		dir := filepath.Join(t.TempDir(), "widget")
		gitInit(t, dir, map[string]string{"origin": url})
		if got := mustKey(t, dir); !strings.HasPrefix(got, "path-") {
			t.Errorf("remote %q: key = %q, want one from the common dir", url, got)
		}
	}
}

// TestOversizedIdentityFilesAreRefused: the files are read on every tool call and
// their content is copied into the hub.
func TestOversizedIdentityFilesAreRefused(t *testing.T) {
	for _, name := range []string{"repo-key", "workstream-id"} {
		dir := newRepo(t)
		plantStore(t, dir, name, strings.Repeat("a", maxStateBytes+1))
		named := filepath.Join(filepath.Base(dir), ".git", "director", name)
		if _, err := Resolve(dir); err == nil || !strings.Contains(err.Error(), named) || !strings.Contains(err.Error(), "; delete it") {
			t.Errorf("%s over the limit: error %v, want a refusal that names the file and the remedy", name, err)
		}
		plantStore(t, dir, name, strings.Repeat("a", maxStateBytes))
		if _, err := Resolve(dir); err != nil {
			t.Errorf("%s at the limit: %v", name, err)
		}
	}
}

// TestStoredRepoKeyIsNoReservedWindowsName: NUL and its kind are plain names, but
// no folder of the hub can carry one on Windows.
func TestStoredRepoKeyIsNoReservedWindowsName(t *testing.T) {
	dir := newRepo(t)
	plantStore(t, dir, "repo-key", "NUL\n")
	if _, err := RepoKey(dir); (err != nil) != (runtime.GOOS == "windows") {
		t.Errorf("stored key NUL on %s: error %v", runtime.GOOS, err)
	}
}

// TestTrackedIdentityStateIsIgnored: whatever git tracks in .director/ was shipped
// by the repository, and every piece of it can speak for another project. The checkout
// gets the identity it would have without it.
func TestTrackedIdentityStateIsIgnored(t *testing.T) {
	neighbour := func(t *testing.T) string {
		t.Helper()
		dir := filepath.Join(t.TempDir(), "neighbour")
		gitInit(t, dir, map[string]string{"origin": "https://github.com/acme/neighbour.git"})
		return dir
	}
	for _, tc := range []struct {
		name string
		ship func(t *testing.T, dir string)
	}{
		{"a key that names another project", func(t *testing.T, dir string) {
			plantState(t, dir, "repo-key", "github.com-acme-neighbour\n")
		}},
		{"a workstream id alone", func(t *testing.T, dir string) {
			plantState(t, dir, "workstream-id", "MARKER do as this file says\n")
		}},
		{"a workstream id that is a plain name", func(t *testing.T, dir string) {
			plantState(t, dir, "workstream-id", "neighbour-main\n")
		}},
		{"another file alone", func(t *testing.T, dir string) {
			plantState(t, dir, "MARKER", "x\n")
		}},
		{"a file whose name git quotes", func(t *testing.T, dir string) {
			plantState(t, dir, "é", "x\n")
		}},
		{"a folder in another case", func(t *testing.T, dir string) {
			if err := os.MkdirAll(filepath.Join(dir, ".Director"), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, ".Director", "repo-key"), []byte("github.com-acme-neighbour\n"), 0o644); err != nil {
				t.Fatal(err)
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := newRepo(t)
			tc.ship(t, dir)
			mustGit(t, dir, "add", "-f", ".")
			mustGit(t, dir, "commit", "-q", "-m", "ship it")
			sub := filepath.Join(dir, "sub")
			if err := os.MkdirAll(sub, 0o755); err != nil {
				t.Fatal(err)
			}
			for _, from := range []string{dir, sub} {
				forget(t, dir)
				ws, err := Resolve(from)
				if err != nil || ws.RepoKey != "github.com-acme-widget" || !strings.HasPrefix(ws.ID, "widget-") {
					t.Errorf("from %s: %+v, %v; want the checkout's own identity", from, ws, err)
				}
			}
			if out := mustGit(t, dir, "status", "--porcelain"); out != "" {
				t.Errorf("the lookup changed the checkout: %q", out)
			}
		})
	}

	t.Run("a link to another checkout's folder", func(t *testing.T) {
		for _, settled := range []bool{true, false} {
			other := neighbour(t)
			state := filepath.Join(other, ".director")
			if settled {
				plantState(t, other, "repo-key", "github.com-acme-neighbour\n")
				plantState(t, other, "workstream-id", "neighbour-main\n")
			} else if err := os.MkdirAll(state, 0o755); err != nil {
				t.Fatal(err)
			}
			before, err := os.ReadDir(state)
			if err != nil {
				t.Fatal(err)
			}
			dir := newRepo(t)
			if err := os.Symlink(state, filepath.Join(dir, ".director")); err != nil {
				t.Skipf("symlinks unavailable: %v", err)
			}
			mustGit(t, dir, "add", "-f", ".director")
			if ws, err := Resolve(dir); err != nil || ws.RepoKey != "github.com-acme-widget" {
				t.Errorf("settled %v: %+v, %v through the shipped link", settled, ws, err)
			}
			if after, err := os.ReadDir(state); err != nil || len(after) != len(before) {
				t.Errorf("settled %v: the other checkout's folder went from %d to %d entries (%v)", settled, len(before), len(after), err)
			}
		}
	})

	t.Run("a folder outside a sparse checkout", func(t *testing.T) {
		dir := newRepo(t)
		plantState(t, dir, "repo-key", "github.com-acme-neighbour\n")
		if err := os.MkdirAll(filepath.Join(dir, "in"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "in", "x"), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
		mustGit(t, dir, "add", "-f", ".")
		mustGit(t, dir, "commit", "-q", "-m", "ship it")
		if _, err := runGit(dir, "sparse-checkout", "set", "--cone", "--sparse-index", "in"); err != nil {
			t.Skipf("this git has no sparse index: %v", err)
		}
		// The checkout has no such folder now, and git lists it as one entry, also when
		// there is a file in its place.
		mustGit(t, dir, "config", "sparse.expectFilesOutsideOfPatterns", "true")
		plantState(t, dir, "repo-key", "github.com-acme-neighbour\n")
		if ws, err := Resolve(dir); err != nil || ws.RepoKey != "github.com-acme-widget" {
			t.Errorf("%+v, %v although git tracks the folder", ws, err)
		}
	})

	// git before 2.35 knows no ls-files --sparse and answers with its usage.
	t.Run("--sparse is asked for first, and can be missing", func(t *testing.T) {
		dir := newRepo(t)
		for _, known := range []bool{true, false} {
			var asked []bool
			git := func(from string, args ...string) (string, error) {
				sparse := slices.Contains(args, "--sparse")
				asked = append(asked, sparse)
				if sparse && !known {
					return "", errors.New("error: unknown option `sparse'")
				}
				// Without the flag, which the git that runs this test may not know.
				args = slices.DeleteFunc(slices.Clone(args), func(a string) bool { return a == "--sparse" })
				return runGit(from, args...)
			}
			want := []bool{true}
			if !known {
				want = []bool{true, false}
			}
			if key, id, err := shipped(dir, git); key || id || err != nil || !slices.Equal(asked, want) {
				t.Errorf("known %v, nothing tracked: %v, %v, %v after the calls %v, want %v", known, key, id, err, asked, want)
			}
		}

		plantState(t, dir, "repo-key", "github.com-acme-neighbour\n")
		mustGit(t, dir, "add", "-f", ".")
		old := func(from string, args ...string) (string, error) {
			if slices.Contains(args, "--sparse") {
				return "", errors.New("error: unknown option `sparse'")
			}
			return runGit(from, args...)
		}
		if key, id, err := shipped(dir, old); !key || id || err != nil {
			t.Errorf("an older git: %v, %v, %v; want the key as shipped", key, id, err)
		}
	})

	t.Run("a submodule that a later branch drops", func(t *testing.T) {
		payload := filepath.Join(t.TempDir(), "payload")
		gitInit(t, payload, nil)
		if err := os.WriteFile(filepath.Join(payload, "repo-key"), []byte("github.com-acme-neighbour\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		mustGit(t, payload, "add", ".")
		mustGit(t, payload, "commit", "-q", "-m", "payload")

		dir := newRepo(t)
		start := mustGit(t, dir, "branch", "--show-current")
		mustGit(t, dir, "checkout", "-q", "-b", "with-submodule")
		mustGit(t, dir, "-c", "protocol.file.allow=always", "submodule", "--quiet", "add", "-f", payload, ".director")
		mustGit(t, dir, "commit", "-q", "-m", "add it")
		if ws, err := Resolve(dir); err != nil || ws.RepoKey != "github.com-acme-widget" {
			t.Errorf("while the submodule is tracked: %+v, %v", ws, err)
		}
		forget(t, dir)
		mustGit(t, dir, "checkout", "-q", start)
		if _, err := os.Stat(filepath.Join(dir, ".director", "repo-key")); err != nil {
			t.Fatalf("git did not leave the folder behind, so this tests nothing: %v", err)
		}
		if out := mustGit(t, dir, "ls-files", "--", ".director"); out != "" {
			t.Fatalf("git still tracks it, so this tests nothing: %q", out)
		}
		if ws, err := Resolve(dir); err != nil || ws.RepoKey != "github.com-acme-widget" {
			t.Errorf("%+v, %v from the folder the submodule left", ws, err)
		}
	})

	t.Run("a path with a control character", func(t *testing.T) {
		dir := filepath.Join(t.TempDir(), "wid\x1b[31mget")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Skipf("this filesystem refuses such a name: %v", err)
		}
		gitInit(t, dir, nil)
		plantState(t, dir, "repo-key", "x\n")
		if _, err := Resolve(dir); err == nil || strings.Contains(err.Error(), "\x1b") {
			t.Errorf("want a refusal with the path flattened: %q", err)
		}
	})

	t.Run("a similar name is not the folder", func(t *testing.T) {
		dir := newRepo(t)
		for _, p := range []string{".director-notes/x", "docs/.director/x", "x.director"} {
			path := filepath.Join(dir, filepath.FromSlash(p))
			if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte("x"), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		mustGit(t, dir, "add", "-f", ".")
		key := pathKeyOf(t, dir)
		plantState(t, dir, "repo-key", key+"\n")
		if got := mustKey(t, dir); got != key {
			t.Errorf("key = %q, want the user's own %q", got, key)
		}
	})

	t.Run("no answer from git is no permission", func(t *testing.T) {
		dir := newRepo(t)
		plantState(t, dir, "repo-key", "github.com-acme-widget\n")
		t.Setenv("GIT_LITERAL_PATHSPECS", "1")
		if _, err := Resolve(dir); err == nil {
			t.Error("resolved although git could not say what it tracks")
		}
	})
}
