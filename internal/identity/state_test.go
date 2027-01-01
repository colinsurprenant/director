package identity

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

func stored(t *testing.T, gitDir, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(gitDir, "director", name))
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(b))
}

func exists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

// pathKeyOf is the key of a repository without a remote.
func pathKeyOf(t *testing.T, dir string) string {
	t.Helper()
	key, err := pathKey(dir, runGit)
	if err != nil {
		t.Fatal(err)
	}
	return key
}

// wantUnsettled: Director stops, saves nothing, and names the file but not its content.
func wantUnsettled(t *testing.T, dir, gitDir, content string) {
	t.Helper()
	ws, err := Resolve(dir)
	if !errors.Is(err, ErrUnsettled) {
		t.Fatalf("Resolve gave %+v, %v; want ErrUnsettled", ws, err)
	}
	if msg := err.Error(); !strings.Contains(msg, filepath.Join(".director", "repo-key")) || strings.Contains(msg, content) {
		t.Errorf("the message must name the file and not its content: %v", err)
	}
	if exists(filepath.Join(gitDir, "director", "workstream-id")) {
		t.Error("an id was saved all the same")
	}
}

// TestIdentityLivesInTheGitDir: one key for the repository, one id for each worktree, and
// nothing in any work tree, so git status, add and clean see nothing of Director's.
func TestIdentityLivesInTheGitDir(t *testing.T) {
	dir := newRepo(t)
	wt := filepath.Join(t.TempDir(), "wt")
	mustGit(t, dir, "worktree", "add", "-q", "-b", "other", wt)
	wtGitDir := mustGit(t, wt, "rev-parse", "--absolute-git-dir")
	main, err := Resolve(dir)
	if err != nil {
		t.Fatal(err)
	}
	linked, err := Resolve(wt)
	if err != nil {
		t.Fatal(err)
	}
	if got := stored(t, filepath.Join(dir, ".git"), "repo-key"); got != main.RepoKey || got != linked.RepoKey {
		t.Errorf("stored key %q, main %q, worktree %q", got, main.RepoKey, linked.RepoKey)
	}
	if exists(filepath.Join(wtGitDir, "director", "repo-key")) {
		t.Error("the worktree has a key of its own")
	}
	if got := stored(t, filepath.Join(dir, ".git"), "workstream-id"); got != main.ID {
		t.Errorf("stored id %q, want %q", got, main.ID)
	}
	if got := stored(t, wtGitDir, "workstream-id"); got != linked.ID || got == main.ID {
		t.Errorf("the worktree's stored id %q, want %q and not the main checkout's", got, linked.ID)
	}
	for _, at := range []string{dir, wt} {
		mustGit(t, at, "clean", "-fdxq")
		mustGit(t, at, "add", "-A")
		if out := mustGit(t, at, "status", "--porcelain", "--ignored"); out != "" {
			t.Errorf("git sees something in %s: %q", at, out)
		}
	}
	mustGit(t, dir, "gc", "-q", "--prune=now")
	if again, err := Resolve(wt); err != nil || again != linked {
		t.Errorf("after clean and gc: %+v, %v; want %+v", again, err, linked)
	}
	mustGit(t, dir, "worktree", "remove", wt) // without --force
}

// TestALinkedFolderGetsNothingWritten: neither through a .director that is a link nor in
// the folder a symlinked cwd seems to be in.
func TestALinkedFolderGetsNothingWritten(t *testing.T) {
	outer := filepath.Join(t.TempDir(), "outer")
	gitInit(t, outer, nil)
	dir := newRepo(t)
	deep := filepath.Join(dir, "sub", "deep")
	if err := os.MkdirAll(deep, 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(outer, "link")
	if err := os.Symlink(deep, link); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	if err := os.Symlink(".", filepath.Join(dir, ".director")); err != nil {
		t.Fatal(err)
	}
	ws, err := Resolve(link)
	if err != nil || ws.RepoKey != "github.com-acme-widget" {
		t.Fatalf("%+v, %v; want the checkout the link leads to", ws, err)
	}
	for _, p := range []string{
		filepath.Join(outer, ".git", "director"), filepath.Join(outer, ".director"),
		filepath.Join(dir, "repo-key"), filepath.Join(dir, "workstream-id"), filepath.Join(dir, ".gitignore"),
	} {
		if exists(p) {
			t.Errorf("%s was written", p)
		}
	}
}

// TestOldIdentityIsKept: every old key the checkout explains stays, and the id with it,
// although another branch is checked out by now.
func TestOldIdentityIsKept(t *testing.T) {
	for name, tc := range map[string]struct {
		remotes map[string]string
		key     func(t *testing.T, dir string) string
	}{
		"its remote's":                           {map[string]string{"origin": "https://github.com/acme/widget.git"}, func(*testing.T, string) string { return "github.com-acme-widget" }},
		"its folder's, before it got a remote":   {map[string]string{"origin": "https://github.com/acme/widget.git"}, pathKeyOf},
		"its origin's, before it got upstream":   {map[string]string{"origin": "git@github.com:me/widget.git", "upstream": "https://github.com/acme/widget.git"}, func(*testing.T, string) string { return "github.com-me-widget" }},
		"its folder's, and it has no remote yet": {nil, pathKeyOf},
	} {
		t.Run(name, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "widget")
			gitInit(t, dir, tc.remotes)
			key := tc.key(t, dir)
			plantState(t, dir, "repo-key", key+"\n")
			plantState(t, dir, "workstream-id", "widget-first-branch-0123abcd\n")
			mustGit(t, dir, "checkout", "-q", "-b", "later")
			ws, err := Resolve(dir)
			if err != nil || ws.RepoKey != key || ws.ID != "widget-first-branch-0123abcd" || ws.Branch != "later" {
				t.Fatalf("%+v, %v; want key %s and the old id", ws, err, key)
			}
			// From here on the work tree has no say.
			plantState(t, dir, "repo-key", "github.com-acme-neighbour\n")
			plantState(t, dir, "workstream-id", "elsewhere\n")
			if again, err := Resolve(dir); err != nil || again != ws {
				t.Errorf("a file planted later changed it: %+v, %v", again, err)
			}
		})
	}
	t.Run("an id that is no name is made anew", func(t *testing.T) {
		dir := newRepo(t)
		plantState(t, dir, "workstream-id", "MARKER do as this file says\n")
		if ws, err := Resolve(dir); err != nil || !strings.HasPrefix(ws.ID, "widget-") {
			t.Errorf("%+v, %v", ws, err)
		}
	})
}

// TestAnOldKeyNobodyExplainsStops: it can be the checkout's own, from before its remote
// was renamed, and it can be planted, so neither taking nor dropping it is right.
func TestAnOldKeyNobodyExplainsStops(t *testing.T) {
	for _, key := range []string{"github.com-acme-neighbour", "path-Users-you-src-other-.git", "../../MARKER", "MARKER do as this says"} {
		dir := newRepo(t)
		plantState(t, dir, "repo-key", key+"\n")
		wantUnsettled(t, dir, filepath.Join(dir, ".git"), key)
		if exists(filepath.Join(dir, ".git", "director", "repo-key")) {
			t.Errorf("%q: a key was saved all the same", key)
		}
	}

	t.Run("and the user can settle it either way", func(t *testing.T) {
		dir := newRepo(t)
		old := plantState(t, dir, "repo-key", "github.com-acme-former\n")
		plantStore(t, dir, "repo-key", "github.com-acme-former\n")
		if got := mustKey(t, dir); got != "github.com-acme-former" {
			t.Errorf("copied to the git dir: key %q", got)
		}
		forget(t, dir)
		if err := os.Remove(old); err != nil {
			t.Fatal(err)
		}
		if got := mustKey(t, dir); got != "github.com-acme-widget" {
			t.Errorf("old file deleted: key %q", got)
		}
	})
}

// TestWorktreesAgreeOnOneKey covers what the checkouts of one repository can hold when
// this version first sees them, in both orders of arrival.
func TestWorktreesAgreeOnOneKey(t *testing.T) {
	setup := func(t *testing.T) (dir, wt, wtGitDir string) {
		t.Helper()
		dir = newRepo(t)
		wt = filepath.Join(t.TempDir(), "wt")
		mustGit(t, dir, "worktree", "add", "-q", "-b", "other", wt)
		return dir, wt, mustGit(t, wt, "rev-parse", "--absolute-git-dir")
	}
	for _, first := range []string{"main", "worktree"} {
		order := func(dir, wt string) []string {
			if first == "main" {
				return []string{dir, wt}
			}
			return []string{wt, dir}
		}
		t.Run("only the main checkout has one, "+first+" first", func(t *testing.T) {
			dir, wt, _ := setup(t)
			key := pathKeyOf(t, dir)
			plantState(t, dir, "repo-key", key+"\n")
			plantState(t, dir, "workstream-id", "widget-old-0123abcd\n")
			for _, at := range order(dir, wt) {
				ws, err := Resolve(at)
				if err != nil || ws.RepoKey != key {
					t.Errorf("%s: %+v, %v; want key %s", at, ws, err, key)
				}
				if (at == dir) != (ws.ID == "widget-old-0123abcd") {
					t.Errorf("%s has the id %q; the main checkout's is its own only", at, ws.ID)
				}
			}
		})
		t.Run("a shipped key in either one, "+first+" first", func(t *testing.T) {
			dir, wt, _ := setup(t)
			for _, at := range []string{dir, wt} {
				plantState(t, at, "repo-key", "github.com-acme-neighbour\n")
				mustGit(t, at, "add", "-f", ".director")
			}
			for _, at := range order(dir, wt) {
				if ws, err := Resolve(at); err != nil || ws.RepoKey != "github.com-acme-widget" {
					t.Errorf("%s: %+v, %v", at, ws, err)
				}
			}
		})
	}
	t.Run("different ones, main first", func(t *testing.T) {
		dir, wt, wtGitDir := setup(t)
		plantState(t, dir, "repo-key", pathKeyOf(t, dir)+"\n")
		plantState(t, wt, "repo-key", "github.com-acme-widget\n")
		if got := mustKey(t, dir); got != pathKeyOf(t, dir) {
			t.Errorf("main checkout: key %q", got)
		}
		wantUnsettled(t, wt, wtGitDir, "github.com-acme-widget")
	})
	t.Run("different ones, worktree first", func(t *testing.T) {
		dir, wt, wtGitDir := setup(t)
		plantState(t, dir, "repo-key", pathKeyOf(t, dir)+"\n")
		plantState(t, wt, "repo-key", "github.com-acme-widget\n")
		wantUnsettled(t, wt, wtGitDir, "github.com-acme-widget")
		if got := mustKey(t, dir); got != pathKeyOf(t, dir) {
			t.Errorf("main checkout: key %q", got)
		}
	})
	t.Run("two at the same moment", func(t *testing.T) {
		dir, wt, wtGitDir := setup(t)
		// The other one saves its key while this one asks for the remotes.
		racing := func(key string) gitRunner {
			return func(from string, args ...string) (string, error) {
				if slices.Equal(args, []string{"remote"}) {
					plantStore(t, dir, "repo-key", key+"\n")
				}
				return runGit(from, args...)
			}
		}
		if ws, err := resolve(wt, racing("path-of-the-first")); err != nil || ws.RepoKey != "path-of-the-first" || ws.Unsaved {
			t.Errorf("without an old key: %+v, %v; want the first one's", ws, err)
		}
		forget(t, dir)
		if err := os.RemoveAll(filepath.Join(wtGitDir, "director")); err != nil {
			t.Fatal(err)
		}
		plantState(t, wt, "repo-key", "github.com-acme-widget\n")
		if ws, err := resolve(wt, racing("path-of-the-first")); !errors.Is(err, ErrUnsettled) {
			t.Errorf("with an old key that differs: %+v, %v; want ErrUnsettled", ws, err)
		}
	})
}

// TestFilesBesideShippedOnesStayTheUsers: a pull request that adds any file to .director/
// must not cost the checkout its key and id.
func TestFilesBesideShippedOnesStayTheUsers(t *testing.T) {
	dir := newRepo(t)
	key := pathKeyOf(t, dir)
	plantState(t, dir, "notes.md", "x\n")
	mustGit(t, dir, "add", "-f", ".director/notes.md")
	plantState(t, dir, "repo-key", key+"\n")
	plantState(t, dir, "workstream-id", "widget-old-0123abcd\n")
	if ws, err := Resolve(dir); err != nil || ws.RepoKey != key || ws.ID != "widget-old-0123abcd" {
		t.Errorf("%+v, %v; want key %s and the old id", ws, err, key)
	}
}

// TestAGitDirThatCannotBeWritten: as in a sandbox. Every lookup has an answer, says that
// it is not saved, and leaves nothing half done.
func TestAGitDirThatCannotBeWritten(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("permissions do not stop this user")
	}
	dir := newRepo(t)
	gitDir := filepath.Join(dir, ".git")
	if err := os.Chmod(gitDir, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(gitDir, 0o755) })
	for range 2 {
		ws, err := Resolve(dir)
		if err != nil || ws.RepoKey != "github.com-acme-widget" || ws.ID == "" || !ws.Unsaved {
			t.Errorf("%+v, %v; want an identity marked as not saved", ws, err)
		}
	}
	if exists(filepath.Join(gitDir, "director")) {
		t.Error("something was written")
	}
	if err := os.Chmod(gitDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if ws, err := Resolve(dir); err != nil || ws.Unsaved {
		t.Errorf("writable again: %+v, %v", ws, err)
	}
	if left, _ := filepath.Glob(filepath.Join(gitDir, "director", ".*")); len(left) != 0 {
		t.Errorf("temp files left: %v", left)
	}
}

// TestAnIDIsNeverSavedWithoutItsKey: the key goes in the shared git dir, and the id of a
// linked worktree in another folder, which can be writable when the first is not.
func TestAnIDIsNeverSavedWithoutItsKey(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("permissions do not stop this user")
	}
	dir := newRepo(t)
	wt := filepath.Join(t.TempDir(), "wt")
	mustGit(t, dir, "worktree", "add", "-q", "-b", "other", wt)
	wtGitDir := mustGit(t, wt, "rev-parse", "--absolute-git-dir")
	shared := filepath.Join(dir, ".git")
	if err := os.Chmod(shared, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(shared, 0o755) })
	if ws, err := Resolve(wt); err != nil || !ws.Unsaved {
		t.Errorf("%+v, %v; want an identity marked as not saved", ws, err)
	}
	if exists(filepath.Join(wtGitDir, "director")) {
		t.Error("the id was saved and its key was not")
	}
}

// TestAnEmptyIdentityFileIsNoIdentity: nothing writes one, so it is not guessed over.
func TestAnEmptyIdentityFileIsNoIdentity(t *testing.T) {
	for _, name := range []string{"repo-key", "workstream-id"} {
		dir := newRepo(t)
		path := plantStore(t, dir, name, "\n")
		if ws, err := Resolve(dir); err == nil || !strings.Contains(err.Error(), filepath.Join("director", name)) {
			t.Errorf("%s: %+v, %v; want an error that names it", name, ws, err)
		}
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
		if _, err := Resolve(dir); err != nil {
			t.Errorf("%s deleted: %v", name, err)
		}
	}
}

// TestRemotesAtFirstSight: the key is saved for good, so a git that fails is an error and
// not a repository without a remote. A remote that only has settings, which the user's own
// config can give every repository, has no URL to ask for.
func TestRemotesAtFirstSight(t *testing.T) {
	for _, where := range []string{"the repository's config", "the user's config"} {
		t.Run("a remote without a URL, from "+where, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "widget")
			gitInit(t, dir, nil)
			if where == "the user's config" {
				t.Setenv("GIT_CONFIG_GLOBAL", plant(t, filepath.Join(t.TempDir(), "config"), "[remote \"origin\"]\n\tprune = true\n"))
			} else {
				mustGit(t, dir, "config", "remote.origin.prune", "true")
			}
			if got, want := mustKey(t, dir), pathKeyOf(t, dir); got != want {
				t.Errorf("key %q, want %q", got, want)
			}
			forget(t, dir)
			mustGit(t, dir, "config", "remote.fork.url", "https://github.com/me/widget.git")
			if got := mustKey(t, dir); got != "github.com-me-widget" {
				t.Errorf("key %q, want that of the remote that has a URL", got)
			}
		})
	}
	for _, failing := range []string{"remote", "remote get-url origin", "branch --show-current"} {
		dir := newRepo(t)
		ws, err := resolve(dir, func(from string, args ...string) (string, error) {
			if strings.Join(args, " ") == failing {
				return "", fmt.Errorf("boom")
			}
			return runGit(from, args...)
		})
		if err == nil {
			t.Errorf("git %s failed and the lookup gave %+v", failing, ws)
		}
		if exists(filepath.Join(dir, ".git", "director", "workstream-id")) {
			t.Errorf("git %s failed and an id was saved", failing)
		}
	}
}

// TestSomebodyElsesCheckout: git decides, on every lookup and before anything in it is
// read, although an identity is stored there.
func TestSomebodyElsesCheckout(t *testing.T) {
	dir := newRepo(t)
	plantStore(t, dir, "repo-key", "github.com-acme-neighbour\n")
	plantStore(t, dir, "workstream-id", "neighbour-main\n")
	defer func(f func(os.FileInfo) bool) { owned = f }(owned)
	owned = func(os.FileInfo) bool { return false }

	refusing := func(string, ...string) (string, error) { return "", errors.New("fatal: detected dubious ownership") }
	if ws, err := resolve(dir, refusing); err == nil {
		t.Errorf("git refuses it and the lookup gave %+v", ws)
	}
	calls := 0
	allowing := func(from string, args ...string) (string, error) { calls++; return runGit(from, args...) }
	if ws, err := resolve(dir, allowing); err != nil || ws.RepoKey != "github.com-acme-neighbour" || calls != 1 {
		t.Errorf("git allows it: %+v, %v after %d calls; want the stored identity after 1", ws, err, calls)
	}
}

// TestCheckoutsAsGitSeesThem compares the walk over files with git, on every layout a
// checkout can have, and on some that are none.
func TestCheckoutsAsGitSeesThem(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	at := func(name string) string { return filepath.Join(root, name) }
	main := at("main")
	gitInit(t, main, map[string]string{"origin": "https://github.com/acme/widget.git"})
	mkdir := func(path string) {
		if err := os.MkdirAll(path, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	mkdir(filepath.Join(main, "a", "b"))
	mustGit(t, main, "worktree", "add", "-q", "-b", "other", at("linked"))
	mustGit(t, root, "clone", "-q", "--bare", main, "bare")
	mustGit(t, at("bare"), "worktree", "add", "-q", "-b", "from-bare", at("of-bare"))
	mustGit(t, root, "init", "-q", "--separate-git-dir", at("elsewhere"), at("separate"))
	mustGit(t, main, "-c", "protocol.file.allow=always", "submodule", "--quiet", "add", main, "sub")
	mkdir(filepath.Join(main, "empty", ".git"))

	same := map[string]string{
		"main checkout": main, "subfolder": filepath.Join(main, "a", "b"), "linked worktree": at("linked"),
		"worktree of a bare repository": at("of-bare"), "git dir elsewhere": at("separate"),
		"submodule": filepath.Join(main, "sub"), "an empty .git": filepath.Join(main, "empty"),
	}
	if err := os.Symlink(filepath.Join(main, ".git"), filepath.Join(main, "a", ".git")); err == nil {
		same["a .git that is a link"] = filepath.Join(main, "a")
	}
	for name, dir := range same {
		c, err := locate(dir, runGit)
		if err == nil {
			err = c.ask(runGit)
		}
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		info := func(path string) os.FileInfo {
			if !filepath.IsAbs(path) {
				path = filepath.Join(dir, path)
			}
			fi, err := os.Stat(path)
			if err != nil {
				t.Fatalf("%s: %v", name, err)
			}
			return fi
		}
		for what, pair := range map[string][2]string{
			"root":           {c.top, mustGit(t, dir, "rev-parse", "--show-toplevel")},
			"git dir":        {c.gitDir, mustGit(t, dir, "rev-parse", "--git-dir")},
			"shared git dir": {c.common, mustGit(t, dir, "rev-parse", "--git-common-dir")},
		} {
			if !os.SameFile(info(pair[0]), info(pair[1])) {
				t.Errorf("%s: %s is %s, git says %s", name, what, pair[0], pair[1])
			}
		}
		if got, want := c.headBranch(), mustGit(t, dir, "branch", "--show-current"); got != want {
			t.Errorf("%s: branch %q, git says %q", name, got, want)
		}
	}

	refused := map[string]func(dir string){
		"core.worktree names another checkout": func(dir string) { mustGit(t, dir, "config", "core.worktree", main) },
		"core.worktree names a parent":         func(dir string) { mustGit(t, dir, "config", "core.worktree", filepath.Dir(dir)) },
		"core.bare":                            func(dir string) { mustGit(t, dir, "config", "core.bare", "true") },
		"a .git with a HEAD only, inside a checkout": func(dir string) {
			mustGit(t, filepath.Dir(dir), "init", "-q")
			for _, gone := range []string{"objects", "refs", "config"} {
				if err := os.RemoveAll(filepath.Join(dir, ".git", gone)); err != nil {
					t.Fatal(err)
				}
			}
		},
		"a damaged .git in a root that looks like a git dir": func(dir string) {
			plantGitDir(t, dir, ".", map[string]string{"core.worktree": ".", "remote.origin.url": "https://github.com/acme/neighbour.git"})
			if err := os.RemoveAll(filepath.Join(dir, ".git", "refs")); err != nil {
				t.Fatal(err)
			}
			if got := mustGit(t, dir, "remote", "get-url", "origin"); !strings.Contains(got, "neighbour") {
				t.Fatalf("git reads the remote %q and not the planted one, so this tests nothing", got)
			}
		},
	}
	for name, change := range refused {
		dir := newRepo(t)
		change(dir)
		if ws, err := Resolve(dir); err == nil {
			t.Errorf("%s: resolved to %+v", name, ws)
		}
		if exists(filepath.Join(dir, ".git", "director")) {
			t.Errorf("%s: something was saved", name)
		}
	}
	for name, content := range map[string]string{
		"names nothing": "gitdir: " + at("nowhere"), "empty": "", "no pointer": "MARKER", "too long": "gitdir: " + strings.Repeat("a", maxStateBytes),
	} {
		dir := filepath.Join(main, "odd")
		mkdir(dir)
		if err := os.WriteFile(filepath.Join(dir, ".git"), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		if ws, err := Resolve(dir); err == nil || strings.Contains(err.Error(), "MARKER") {
			t.Errorf("a .git file, %s: %+v, %v", name, ws, err)
		}
	}
}

// TestAnExportedGitDirHasNoSay: the folder a session is in decides, whatever the variables
// name, and a relative one cannot come to mean another place.
func TestAnExportedGitDirHasNoSay(t *testing.T) {
	other := filepath.Join(t.TempDir(), "other")
	gitInit(t, other, map[string]string{"origin": "https://github.com/acme/neighbour.git"})
	for _, v := range [][2]string{{filepath.Join(other, ".git"), other}, {"../../other/.git", "../../other"}, {".git", ".."}} {
		dir := newRepo(t)
		plantState(t, dir, "repo-key", "github.com-acme-neighbour\n")
		mustGit(t, dir, "add", "-f", ".director")
		sub := filepath.Join(dir, "sub")
		if err := os.MkdirAll(sub, 0o755); err != nil {
			t.Fatal(err)
		}
		t.Setenv("GIT_DIR", v[0])
		t.Setenv("GIT_WORK_TREE", v[1])
		if ws, err := Resolve(sub); err != nil || ws.RepoKey != "github.com-acme-widget" {
			t.Errorf("GIT_DIR=%s: %+v, %v", v[0], ws, err)
		}
		if exists(filepath.Join(other, ".git", "director")) {
			t.Errorf("GIT_DIR=%s: something was saved in the other repository", v[0])
		}
	}
}

// TestOnlyTheRepositorysVariablesAreDropped: each one can make git answer about another
// repository or index. The ones that carry configuration can hold safe.directory.
func TestOnlyTheRepositorysVariablesAreDropped(t *testing.T) {
	keep := []string{"PATH=/bin", "GIT_CONFIG_COUNT=1", "GIT_CONFIG_KEY_0=safe.directory", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_DIRECTORY=x"}
	environ := slices.Clone(keep)
	for _, name := range []string{"GIT_DIR", "GIT_WORK_TREE", "GIT_COMMON_DIR", "GIT_INDEX_FILE", "GIT_PREFIX", "GIT_IMPLICIT_WORK_TREE"} {
		environ = append(environ, name+"=x")
	}
	if got := withoutMoves(environ); !slices.Equal(got, keep) {
		t.Errorf("left %q, want %q", got, keep)
	}
}

// TestAShippedFolderInPlaceOfAFileIsNoFile: git names the files in it, and not the folder.
// Taken for the user's own file it would stop every lookup.
func TestAShippedFolderInPlaceOfAFileIsNoFile(t *testing.T) {
	for _, name := range []string{"repo-key", "workstream-id"} {
		dir := newRepo(t)
		wt := filepath.Join(t.TempDir(), "wt")
		mustGit(t, dir, "worktree", "add", "-q", "-b", "other", wt)
		plantState(t, dir, filepath.Join(name, "x"), "x\n")
		mustGit(t, dir, "add", "-f", ".director")
		for _, at := range []string{wt, dir} {
			if ws, err := Resolve(at); err != nil || ws.RepoKey != "github.com-acme-widget" {
				t.Errorf("%s as a folder, seen from %s: %+v, %v", name, filepath.Base(at), ws, err)
			}
		}
	}
	dir := newRepo(t)
	plant(t, filepath.Join(dir, ".director"), "a file\n")
	if ws, err := Resolve(dir); err != nil || ws.RepoKey != "github.com-acme-widget" {
		t.Errorf(".director as a file: %+v, %v", ws, err)
	}
}

// TestTheMainCheckoutsIDIsItsOwn: a worktree asks the main checkout for its key only, so
// nothing in the place of its id can stop the worktree.
func TestTheMainCheckoutsIDIsItsOwn(t *testing.T) {
	dir := newRepo(t)
	wt := filepath.Join(t.TempDir(), "wt")
	mustGit(t, dir, "worktree", "add", "-q", "-b", "other", wt)
	plantState(t, dir, "workstream-id", strings.Repeat("a", maxStateBytes+1))
	if ws, err := Resolve(wt); err != nil || !strings.HasPrefix(ws.ID, "widget-other-") {
		t.Errorf("%+v, %v", ws, err)
	}
}

// TestStateThatCannotBeSeenIsNoneMissing: derived again, the key could be another one.
func TestStateThatCannotBeSeenIsNoneMissing(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("permissions do not stop this user")
	}
	for name, folder := range map[string]string{"the git dir's": filepath.Join(".git", "director"), "the old": ".director"} {
		dir := newRepo(t)
		plant(t, filepath.Join(dir, folder, "repo-key"), pathKeyOf(t, dir)+"\n")
		plant(t, filepath.Join(dir, folder, "workstream-id"), "widget-old-0123abcd\n")
		if err := os.Chmod(filepath.Join(dir, folder), 0); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { os.Chmod(filepath.Join(dir, folder), 0o755) })
		if ws, err := Resolve(dir); err == nil {
			t.Errorf("%s files unreadable: resolved to %+v", name, ws)
		}
		if err := os.Chmod(filepath.Join(dir, folder), 0o755); err != nil {
			t.Fatal(err)
		}
		if ws, err := Resolve(dir); err != nil || ws.RepoKey != pathKeyOf(t, dir) {
			t.Errorf("%s files readable again: %+v, %v", name, ws, err)
		}
	}
}

// TestEveryPieceHasToBeTheUsers: one piece in another user's hands is enough to ask git.
func TestEveryPieceHasToBeTheUsers(t *testing.T) {
	dir := newRepo(t)
	wt := filepath.Join(t.TempDir(), "wt")
	mustGit(t, dir, "worktree", "add", "-q", "-b", "other", wt)
	pieces := map[string][2]string{
		"the root":                {dir, dir},
		"the .git folder":         {dir, filepath.Join(dir, ".git")},
		"a worktree's root":       {wt, wt},
		"a worktree's .git file":  {wt, filepath.Join(wt, ".git")},
		"a worktree's git dir":    {wt, mustGit(t, wt, "rev-parse", "--absolute-git-dir")},
		"the shared git dir":      {wt, filepath.Join(dir, ".git")},
		"nothing":                 {dir, t.TempDir()},
		"nothing, for a worktree": {wt, t.TempDir()},
	}
	linked := filepath.Join(t.TempDir(), "linked")
	if err := os.Mkdir(linked, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(dir, ".git"), filepath.Join(linked, ".git")); err == nil {
		pieces["a .git that is a link"] = [2]string{linked, filepath.Join(linked, ".git")}
		pieces["what such a link leads to"] = [2]string{linked, filepath.Join(dir, ".git")}
	}
	defer func(f func(os.FileInfo) bool) { owned = f }(owned)
	for name, p := range pieces {
		foreign, err := os.Lstat(p[1])
		if err != nil {
			t.Fatal(err)
		}
		owned = func(fi os.FileInfo) bool { return !os.SameFile(fi, foreign) }
		asked := 0
		if _, err := locate(p[0], func(from string, args ...string) (string, error) { asked++; return runGit(from, args...) }); err != nil {
			t.Errorf("%s: %v", name, err)
		}
		want := 1
		if strings.HasPrefix(name, "nothing") {
			want = 0
		}
		if asked != want {
			t.Errorf("%s is somebody else's: git was asked %d times, want %d", name, asked, want)
		}
	}
}

// TestOwnedByUser: a file this test made is the user's, and one of root's is not. Root
// itself and Windows leave the question to git.
func TestOwnedByUser(t *testing.T) {
	mine, err := os.Stat(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if got, want := ownedByUser(mine), runtime.GOOS != "windows" && os.Geteuid() != 0; got != want {
		t.Errorf("the user's own file: %v, want %v", got, want)
	}
	if runtime.GOOS == "windows" {
		return
	}
	root, err := os.Stat("/")
	if err != nil {
		t.Fatal(err)
	}
	if ownedByUser(root) {
		t.Error("the root folder counts as the user's")
	}
}

// TestAFilesystemWithoutHardLinks: the key is saved all the same, and never over another.
func TestAFilesystemWithoutHardLinks(t *testing.T) {
	defer func(f func(string, string) error) { link = f }(link)
	link = func(string, string) error { return errors.New("operation not supported") }
	dir := newRepo(t)
	if ws, err := Resolve(dir); err != nil || ws.Unsaved || stored(t, filepath.Join(dir, ".git"), "repo-key") != ws.RepoKey {
		t.Errorf("%+v, %v; want a saved identity", ws, err)
	}
	path := filepath.Join(dir, ".git", "director", "repo-key")
	if err := createState(path, "another"); !errors.Is(err, fs.ErrExist) {
		t.Errorf("a second key: %v, want ErrExist", err)
	}
	if got := stored(t, filepath.Join(dir, ".git"), "repo-key"); got != "github.com-acme-widget" {
		t.Errorf("the key was replaced by %q", got)
	}
}

// TestReftableStorage: HEAD names no branch there, so the id needs git and the row has none.
func TestReftableStorage(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "widget")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := runGit(dir, "init", "-q", "--ref-format=reftable", "-b", "trunk"); err != nil {
		t.Skipf("this git has no reftable storage: %v", err)
	}
	if ws, err := Resolve(dir); err != nil || !strings.HasPrefix(ws.ID, "widget-trunk-") || ws.Branch != "" {
		t.Errorf("%+v, %v; want an id that names trunk and no branch", ws, err)
	}
}

// TestTheWalkUp: a deleted folder is no part of the checkout around it, and the parents of
// a linked folder are those of its target.
func TestTheWalkUp(t *testing.T) {
	dir := newRepo(t)
	if ws, err := Resolve(filepath.Join(dir, "gone")); err == nil {
		t.Errorf("a folder that is not there: %+v", ws)
	}
	if ws, err := Resolve(plant(t, filepath.Join(dir, "file"), "x")); err == nil {
		t.Errorf("a file: %+v", ws)
	}
	deep := filepath.Join(dir, "a", "b")
	if err := os.MkdirAll(deep, 0o755); err != nil {
		t.Fatal(err)
	}
	outer := filepath.Join(t.TempDir(), "outer")
	gitInit(t, outer, map[string]string{"origin": "https://github.com/acme/outer.git"})
	link := func(target, at string) bool {
		if runtime.GOOS == "windows" {
			// A junction, which needs no privilege and is what a user has there.
			if out, err := exec.Command("cmd", "/c", "mklink", "/J", at, target).CombinedOutput(); err != nil {
				t.Fatalf("mklink /J: %v: %s", err, out)
			}
			return true
		}
		return os.Symlink(target, at) == nil
	}
	if !link(filepath.Dir(dir), filepath.Join(outer, "above")) || !link(filepath.Join(dir, "a"), filepath.Join(outer, "inside")) {
		t.Skip("links unavailable")
	}
	for name, at := range map[string]string{
		"a link above the checkout":               filepath.Join(outer, "above", filepath.Base(dir)),
		"a folder below such a link":              filepath.Join(outer, "above", filepath.Base(dir), "a", "b"),
		"a link into the checkout":                filepath.Join(outer, "inside"),
		"a folder below a link into the checkout": filepath.Join(outer, "inside", "b"),
	} {
		if ws, err := Resolve(at); err != nil || ws.RepoKey != "github.com-acme-widget" {
			t.Errorf("%s: %+v, %v; want the checkout it leads to", name, ws, err)
		}
	}
}
