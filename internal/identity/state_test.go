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
	"sync"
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

func mustStat(t *testing.T, path string) os.FileInfo {
	t.Helper()
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	return fi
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
		mustGit(t, at, "add", "-A")
		if out := mustGit(t, at, "status", "--porcelain", "--ignored"); out != "" {
			t.Errorf("git sees something in %s: %q", at, out)
		}
		if entries, err := os.ReadDir(at); err != nil || len(entries) != 1 {
			t.Errorf("%s holds more than its .git: %v, %v", at, entries, err)
		}
		mustGit(t, at, "clean", "-fdxq")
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
		// Also where git cannot name the branch: the user has to hear that they are needed.
		_, err := resolve(wt, func(from string, args ...string) (string, error) {
			if args[0] == "branch" {
				return "", errors.New("boom")
			}
			return runGit(from, args...)
		})
		if !errors.Is(err, ErrUnsettled) {
			t.Errorf("git branch fails too: %v; want ErrUnsettled", err)
		}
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
	t.Run("two at the same moment, and only the main checkout has an old key", func(t *testing.T) {
		dir, wt, _ := setup(t)
		plantState(t, dir, "repo-key", pathKeyOf(t, dir)+"\n")
		ws, err := resolve(wt, func(from string, args ...string) (string, error) {
			if slices.Equal(args, []string{"remote"}) {
				plantStore(t, dir, "repo-key", "github.com-acme-widget\n")
			}
			return runGit(from, args...)
		})
		if err != nil || ws.RepoKey != "github.com-acme-widget" {
			t.Errorf("%+v, %v; want the first one's key, as without a race", ws, err)
		}
		wantUnsettled(t, dir, filepath.Join(dir, ".git"), pathKeyOf(t, dir))
	})
	t.Run("two at the same moment, and only the other one can save", func(t *testing.T) {
		if runtime.GOOS == "windows" || os.Geteuid() == 0 {
			t.Skip("permissions do not stop this user")
		}
		dir := newRepo(t)
		folder := filepath.Join(dir, ".git", "director")
		t.Cleanup(func() { os.Chmod(folder, 0o755) })
		ws, err := resolve(dir, func(from string, args ...string) (string, error) {
			if slices.Equal(args, []string{"remote"}) {
				plantStore(t, dir, "repo-key", "path-of-the-first\n")
				if err := os.Chmod(folder, 0o555); err != nil {
					t.Error(err)
				}
			}
			return runGit(from, args...)
		})
		if err != nil || ws.RepoKey != "path-of-the-first" || !ws.Unsaved {
			t.Errorf("%+v, %v; want the first one's key, and an id that is not saved", ws, err)
		}
	})
	t.Run("two in one checkout, on two branches", func(t *testing.T) {
		dir := newRepo(t)
		ws, err := resolve(dir, func(from string, args ...string) (string, error) {
			out, err := runGit(from, args...)
			if args[0] == "branch" { // the other one saves its id after this one saw the branch
				plantStore(t, dir, "workstream-id", "widget-first-0123abcd\n")
			}
			return out, err
		})
		if err != nil || ws.ID != "widget-first-0123abcd" || ws.Unsaved {
			t.Errorf("%+v, %v; want the first one's id", ws, err)
		}
		if got := stored(t, filepath.Join(dir, ".git"), "workstream-id"); got != "widget-first-0123abcd" {
			t.Errorf("stored id %q; the first one's sessions go by theirs", got)
		}
	})
	t.Run("a main checkout git refuses, with nothing old in it", func(t *testing.T) {
		dir, wt, _ := setup(t)
		ws, err := resolve(wt, func(from string, args ...string) (string, error) {
			if fi, err := os.Stat(from); err != nil || os.SameFile(fi, mustStat(t, dir)) {
				return "", errors.New("fatal: detected dubious ownership")
			}
			return runGit(from, args...)
		})
		if err != nil || ws.RepoKey != "github.com-acme-widget" {
			t.Errorf("%+v, %v; want the worktree's own answer", ws, err)
		}
	})
	t.Run("a bare repository named .git", func(t *testing.T) {
		// The folder around it is no checkout, whatever lies in it.
		around := t.TempDir()
		mustGit(t, around, "clone", "-q", "--bare", newRepo(t), ".git")
		wt := filepath.Join(around, "wt")
		mustGit(t, filepath.Join(around, ".git"), "worktree", "add", "-q", "-b", "other", wt)
		plantState(t, around, "repo-key", "github.com-acme-neighbour\n")
		if ws, err := Resolve(wt); err != nil || ws.RepoKey == "github.com-acme-neighbour" {
			t.Errorf("%+v, %v", ws, err)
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
	t.Run("a URL that is the remote's name", func(t *testing.T) {
		dir := filepath.Join(t.TempDir(), "widget")
		gitInit(t, dir, map[string]string{"origin": "origin"})
		if got := mustKey(t, dir); got != "origin" {
			t.Errorf("key %q, want that of the local path", got)
		}
		forget(t, dir)
		plantState(t, dir, "repo-key", "origin\n")
		if got := mustKey(t, dir); got != "origin" {
			t.Errorf("the old key was not kept: %q", got)
		}
	})
	t.Run("with GIT_CONFIG exported", func(t *testing.T) {
		// Only git config reads it, and this one says nothing of origin.
		dir := filepath.Join(t.TempDir(), "widget")
		gitInit(t, dir, map[string]string{"origin": "origin"})
		t.Setenv("GIT_CONFIG", plant(t, filepath.Join(t.TempDir(), "config"), ""))
		if got := mustKey(t, dir); got != "origin" {
			t.Errorf("key %q, want that of the remote", got)
		}
	})
	t.Run("a URL in the user's own config", func(t *testing.T) {
		// git lists the remote and does not use it.
		t.Setenv("GIT_CONFIG_GLOBAL", plant(t, filepath.Join(t.TempDir(), "config"), "[remote \"work\"]\n\turl = https://github.com/acme/elsewhere.git\n"))
		bare := filepath.Join(t.TempDir(), "widget")
		gitInit(t, bare, nil)
		if got, want := mustKey(t, bare), pathKeyOf(t, bare); got != want {
			t.Errorf("no remote of its own: key %q, want %q", got, want)
		}
		dir := newRepo(t)
		plantState(t, dir, "repo-key", "github.com-acme-widget\n")
		if got := mustKey(t, dir); got != "github.com-acme-widget" {
			t.Errorf("with an old key: %q", got)
		}
	})
	t.Run("a name that is rewritten as a URL", func(t *testing.T) {
		t.Setenv("GIT_CONFIG_GLOBAL", plant(t, filepath.Join(t.TempDir(), "config"), "[url \"git@github.com:\"]\n\tinsteadOf = https://github.com/\n"))
		dir := filepath.Join(t.TempDir(), "widget")
		gitInit(t, dir, nil)
		mustGit(t, dir, "config", "remote.https://github.com/acme/neighbour.promisor", "true")
		if got, want := mustKey(t, dir), pathKeyOf(t, dir); got != want {
			t.Errorf("key %q, want %q", got, want)
		}
	})
	t.Run("a URL that ends in a line break", func(t *testing.T) {
		dir := filepath.Join(t.TempDir(), "widget")
		gitInit(t, dir, nil)
		mustGit(t, dir, "config", "remote.origin.url", "https://github.com/acme/widget.git\n")
		if got := mustKey(t, dir); got != "github.com-acme-widget" {
			t.Errorf("key %q", got)
		}
	})
	t.Run("a second URL of spaces only", func(t *testing.T) {
		dir := filepath.Join(t.TempDir(), "widget")
		gitInit(t, dir, map[string]string{"origin": "https://github.com/acme/widget.git"})
		mustGit(t, dir, "config", "--add", "remote.origin.url", " ")
		if got := mustKey(t, dir); got != "github.com-acme-widget" {
			t.Errorf("key %q, want that of the first", got)
		}
	})
	t.Run("an empty URL", func(t *testing.T) {
		dir := filepath.Join(t.TempDir(), "widget")
		gitInit(t, dir, nil)
		mustGit(t, dir, "config", "remote.origin.url", "")
		if got, want := mustKey(t, dir), pathKeyOf(t, dir); got != want {
			t.Errorf("key %q, want %q", got, want)
		}
	})
	t.Run("a remote that looks like a flag", func(t *testing.T) {
		dir := filepath.Join(t.TempDir(), "widget")
		gitInit(t, dir, nil)
		mustGit(t, dir, "config", "remote.--push.url", "https://github.com/acme/widget.git")
		if got := mustKey(t, dir); got != "github.com-acme-widget" {
			t.Errorf("key %q", got)
		}
	})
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
	for _, failing := range []string{"remote", "remote get-url -- origin", "config -z --get-all remote.origin.url", "branch --show-current", "rev-parse --git-common-dir"} {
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
		if exists(filepath.Join(dir, ".git", "director")) {
			t.Errorf("git %s failed and something was saved", failing)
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
	calls, asked := 0, 0
	allowing := func(from string, args ...string) (string, error) {
		if calls++; slices.Contains(args, "--is-inside-work-tree") {
			asked++
		}
		return runGit(from, args...)
	}
	if ws, err := resolve(dir, allowing); err != nil || ws.RepoKey != "github.com-acme-neighbour" || calls != 1 {
		t.Errorf("git allows it: %+v, %v after %d calls; want the stored identity after 1", ws, err, calls)
	}
	forget(t, dir)
	asked = 0
	if _, err := resolve(dir, allowing); err != nil || asked != 1 {
		t.Errorf("first sight: %v, and git was asked %d times whether it agrees, want once", err, asked)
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
	if volume := filepath.VolumeName(main); volume != "" {
		rooted := at("rooted")
		plant(t, filepath.Join(rooted, ".git"), "gitdir: "+strings.TrimPrefix(filepath.Join(main, ".git"), volume)+"\n")
		same["a .git file with a path from the root of the volume"] = rooted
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
	for _, name := range []string{"GIT_DIR", "GIT_WORK_TREE", "GIT_COMMON_DIR", "GIT_INDEX_FILE", "GIT_PREFIX", "GIT_IMPLICIT_WORK_TREE", "GIT_CONFIG"} {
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
		} else if strings.Contains(err.Error(), "; delete it") || errors.Is(err, ErrUnsettled) != (folder == ".director") {
			t.Errorf("%s files unreadable: %v", name, err)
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
	// Many at once, each with a key of its own: one is saved, and the others know it.
	for range 20 {
		forget(t, dir)
		path := filepath.Join(dir, ".git", "director", "repo-key")
		errs := make([]error, 8)
		var wg sync.WaitGroup
		for i := range errs {
			wg.Go(func() { errs[i] = createState(path, fmt.Sprintf("key-%d", i)) })
		}
		wg.Wait()
		won := -1
		for i, err := range errs {
			switch {
			case err == nil && won < 0:
				won = i
			case !errors.Is(err, fs.ErrExist):
				t.Fatalf("writer %d got %v after writer %d had saved its key", i, err, won)
			}
		}
		if got := stored(t, filepath.Join(dir, ".git"), "repo-key"); got != fmt.Sprintf("key-%d", won) {
			t.Fatalf("writer %d saved its key and the file holds %q", won, got)
		}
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

// TestLinksARepositoryShips: a target is read from the real folder its link is in. Read
// from the text of the path, two links could lead the walk out to a neighbour.
func TestLinksARepositoryShips(t *testing.T) {
	src := t.TempDir()
	victim, evil := filepath.Join(src, "victim"), filepath.Join(src, "evil")
	gitInit(t, victim, map[string]string{"origin": "https://github.com/acme/victim.git"})
	gitInit(t, evil, map[string]string{"origin": "https://github.com/acme/evil.git"})
	if _, err := Resolve(victim); err != nil {
		t.Fatal(err)
	}
	for _, d := range []string{"a/b/c", "a/victim"} {
		if err := os.MkdirAll(filepath.Join(evil, filepath.FromSlash(d)), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(filepath.FromSlash("a/b/c"), filepath.Join(evil, "l1")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	if err := os.Symlink(filepath.FromSlash("../../victim"), filepath.Join(evil, "a", "b", "c", "l2")); err != nil {
		t.Fatal(err)
	}
	if ws, err := Resolve(filepath.Join(evil, "l1", "l2")); err != nil || ws.RepoKey != "github.com-acme-evil" {
		t.Errorf("%+v, %v; want the checkout that ships the links", ws, err)
	}
}

// TestResolveLinks compares it with filepath.EvalSymlinks, whose place it takes, on links of
// every kind, one after another.
func TestResolveLinks(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "a", "b", "c"), 0o755); err != nil {
		t.Fatal(err)
	}
	for at, target := range map[string]string{
		"abs": filepath.Join(root, "a"), "rel": "a/b", "a/b/up": "../..", "a/b/c/out": "../../../rel/c", "a/self": ".", "twice": "rel/up/abs",
	} {
		if err := os.Symlink(filepath.FromSlash(target), filepath.Join(root, filepath.FromSlash(at))); err != nil {
			t.Skipf("symlinks unavailable: %v", err)
		}
	}
	sep := string(filepath.Separator)
	for _, p := range []string{"", "a/b/c", "abs/b", "rel/c/out", "rel/up/a", "twice/b/c/out/out", "a/self/self/b", "rel/../b", "twice/../a/./b/", "a//b"} {
		path := root + sep + filepath.FromSlash(p)
		want, err := filepath.EvalSymlinks(path)
		if err != nil {
			t.Fatal(err)
		}
		if got, err := resolveLinks(path); err != nil || got != want {
			t.Errorf("%s: %s, %v; want %s", p, got, err, want)
		}
	}
	if volume := filepath.VolumeName(root); len(volume) == 2 { // C:
		if got, err := resolveLinks(`\\?\` + root + `\a\b\..`); err != nil || got != `\\?\`+root+`\a` {
			t.Errorf("a path that Windows takes to the letter: %s, %v", got, err)
		}
	}
	plant(t, filepath.Join(root, "file"), "x\n")
	if err := os.Symlink(filepath.FromSlash("gone/../a"), filepath.Join(root, "past-nothing")); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"gone/../a", "file/../a", "past-nothing"} {
		path := root + sep + filepath.FromSlash(p)
		_, system := os.Stat(path)
		if got, err := realPath(path); (err == nil) != (system == nil) {
			t.Errorf("%s gave %s, %v; the system says %v", p, got, err, system)
		}
		if system == nil && runtime.GOOS != "windows" {
			t.Errorf("the system goes to %s, so this tests nothing", p)
		}
	}
	if err := os.Symlink("loop", filepath.Join(root, "loop")); err != nil {
		t.Fatal(err)
	}
	if got, err := resolveLinks(filepath.Join(root, "loop")); err == nil {
		t.Errorf("a link to itself gave %s", got)
	}
}

// TestRelativeGitDirsBehindALink: git writes ../.git/modules/sub and ../.. into its files,
// seen from the real folder. A session can come in through a link.
func TestRelativeGitDirsBehindALink(t *testing.T) {
	super := newRepo(t)
	lib := filepath.Join(t.TempDir(), "lib")
	gitInit(t, lib, map[string]string{"origin": "https://github.com/acme/lib.git"})
	mustGit(t, super, "-c", "protocol.file.allow=always", "submodule", "--quiet", "add", lib, "lib")
	sub := filepath.Join(super, "lib")
	mustGit(t, sub, "remote", "set-url", "origin", "https://github.com/acme/lib.git")
	wt := filepath.Join(t.TempDir(), "wt")
	mustGit(t, super, "worktree", "add", "-q", "-b", "other", wt)
	wtGitDir := mustGit(t, wt, "rev-parse", "--absolute-git-dir")

	elsewhere := t.TempDir()
	if err := os.Symlink(sub, filepath.Join(elsewhere, "to-lib")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	if ws, err := Resolve(filepath.Join(elsewhere, "to-lib")); err != nil || ws.RepoKey != "github.com-acme-lib" {
		t.Errorf("a link to a submodule: %+v, %v", ws, err)
	}
	// A .git that links to a worktree's git dir, whose commondir is ../..
	odd := filepath.Join(elsewhere, "x", "odd")
	if err := os.MkdirAll(odd, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(wtGitDir, filepath.Join(odd, ".git")); err != nil {
		t.Fatal(err)
	}
	// git on Windows takes the .. by the text, and finds no repository.
	_, gitErr := runGit(odd, "rev-parse", "--git-dir")
	if ws, err := Resolve(odd); (err == nil) != (gitErr == nil) || err == nil && ws.RepoKey != "github.com-acme-widget" {
		t.Errorf("a .git linked to a worktree's: %+v, %v; git says %v", ws, err, gitErr)
	}
	if gitErr != nil && runtime.GOOS != "windows" {
		t.Errorf("git finds no repository, so this tests nothing: %v", gitErr)
	}
	if exists(filepath.Join(elsewhere, "director")) || exists(filepath.Join(elsewhere, "x", "director")) {
		t.Error("a file was written outside any git dir")
	}
}

// TestNoCheckoutOutThere: the walk ends at the edge of a filesystem and at a git dir, as
// git's does, and not at the checkout around them.
func TestNoCheckoutOutThere(t *testing.T) {
	dir := newRepo(t)
	wt := filepath.Join(t.TempDir(), "wt")
	mustGit(t, dir, "worktree", "add", "-q", "-b", "other", wt)
	for _, at := range []string{".git", ".git/refs/heads", ".git/worktrees/wt"} {
		at := filepath.Join(dir, filepath.FromSlash(at))
		if ws, err := Resolve(at); !errors.Is(err, ErrNotGitRepo) {
			t.Errorf("%s: %+v, %v; want ErrNotGitRepo", at, ws, err)
		}
		if err := EnsureGitRepo(at); !errors.Is(err, ErrNotGitRepo) {
			t.Errorf("EnsureGitRepo(%s): %v", at, err)
		}
	}
	mounted := filepath.Join(dir, "mnt")
	if err := os.MkdirAll(filepath.Join(mounted, "deep"), 0o755); err != nil {
		t.Fatal(err)
	}
	disk, err := os.Stat(mounted)
	if err != nil {
		t.Fatal(err)
	}
	defer func(f func(a, b os.FileInfo) bool) { sameFilesystem = f }(sameFilesystem)
	sameFilesystem = func(a, _ os.FileInfo) bool { return !os.SameFile(a, disk) }
	if ws, err := Resolve(filepath.Join(mounted, "deep")); !errors.Is(err, ErrNotGitRepo) {
		t.Errorf("a mounted folder: %+v, %v; want ErrNotGitRepo", ws, err)
	}
	if _, err := Resolve(dir); err != nil {
		t.Errorf("the checkout itself: %v", err)
	}
}

// TestGitUsesAnotherGitDir: the files and git have to agree before anything is saved.
func TestGitUsesAnotherGitDir(t *testing.T) {
	dir, other := newRepo(t), newRepo(t)
	ws, err := resolve(dir, func(from string, args ...string) (string, error) {
		if slices.Contains(args, "--is-inside-work-tree") {
			return "true\n\n" + filepath.Join(other, ".git"), nil
		}
		return runGit(from, args...)
	})
	if err == nil || exists(filepath.Join(dir, ".git", "director")) {
		t.Errorf("%+v, %v; want an error and nothing saved", ws, err)
	}
}

// TestAShippedLinkThatLeadsNowhere: git is asked what .director is before anything looks
// through it.
func TestAShippedLinkThatLeadsNowhere(t *testing.T) {
	locked := filepath.Join(t.TempDir(), "locked")
	if err := os.Mkdir(locked, 0); err != nil {
		t.Fatal(err)
	}
	for _, target := range []string{".director", locked, "/nowhere"} {
		dir := newRepo(t)
		if err := os.Symlink(target, filepath.Join(dir, ".director")); err != nil {
			t.Skipf("symlinks unavailable: %v", err)
		}
		mustGit(t, dir, "add", "-f", ".director")
		if ws, err := Resolve(dir); err != nil || ws.RepoKey != "github.com-acme-widget" {
			t.Errorf(".director -> %s: %+v, %v", target, ws, err)
		}
	}
}

// TestFilesThatCannotBeLookedAt: a worktree whose commondir is not readable is no
// repository of its own, and a .git that cannot be looked at does not hand the folder to the
// checkout around it.
func TestFilesThatCannotBeLookedAt(t *testing.T) {
	dir := newRepo(t)
	wt := filepath.Join(t.TempDir(), "wt")
	mustGit(t, dir, "worktree", "add", "-q", "-b", "other", wt)
	shared := filepath.Join(mustGit(t, wt, "rev-parse", "--absolute-git-dir"), "commondir")
	sub := filepath.Join(dir, "sub")
	if err := errors.Join(os.Remove(shared), os.Mkdir(sub, 0o755)); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("commondir", shared); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	if err := os.Symlink(".git", filepath.Join(sub, ".git")); err != nil {
		t.Fatal(err)
	}
	// As on a system where the owner is the user: git fails here too, and would hide a walk
	// that goes on.
	defer func(f func(os.FileInfo) bool) { owned = f }(owned)
	owned = func(os.FileInfo) bool { return true }
	for _, at := range []string{wt, sub} {
		if c, err := locate(at, runGit); err == nil {
			t.Errorf("%s: %+v", filepath.Base(at), c)
		}
	}
}

// TestErrorsArePrintable: a path in one can be a submodule's, so the repository's text.
func TestErrorsArePrintable(t *testing.T) {
	dir := filepath.Join(newRepo(t), "sub\x1b[31m")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Skipf("this filesystem refuses such a name: %v", err)
	}
	plant(t, filepath.Join(dir, ".git"), "gitdir: nowhere\n")
	_, err := Resolve(dir)
	if err == nil || strings.Contains(err.Error(), "\x1b") || !strings.Contains(err.Error(), "sub [31m") {
		t.Errorf("want an error with the path made plain: %q", err)
	}
	if !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the cause is lost: %v", err)
	}
}

// TestAnotherCaseIsAnotherFile, where the filesystem says so.
func TestAnotherCaseIsAnotherFile(t *testing.T) {
	dir := newRepo(t)
	plant(t, filepath.Join(dir, ".Director", "repo-key"), "github.com-acme-neighbour\n")
	if exists(filepath.Join(dir, ".director")) {
		t.Skip("this filesystem ignores case")
	}
	mustGit(t, dir, "add", "-f", ".Director")
	key := pathKeyOf(t, dir)
	plantState(t, dir, "repo-key", key+"\n")
	for _, there := range []bool{true, false} {
		if !there {
			forget(t, dir)
			if err := os.RemoveAll(filepath.Join(dir, ".Director")); err != nil {
				t.Fatal(err)
			}
		}
		if ws, err := Resolve(dir); err != nil || ws.RepoKey != key {
			t.Errorf("the shipped file is there: %v: %+v, %v; want the user's own key %s", there, ws, err, key)
		}
	}
}

// TestCeilingsAsGitReadsThem compares the walk with git for each way to write the setting.
func TestCeilingsAsGitReadsThem(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	home := filepath.Join(root, "home")
	gitInit(t, home, map[string]string{"origin": "https://github.com/acme/dotfiles.git"})
	deep := filepath.Join(home, "scratch", "x")
	if err := os.MkdirAll(filepath.Join(deep, "y"), 0o755); err != nil {
		t.Fatal(err)
	}
	sep := string(filepath.ListSeparator)
	cases := map[string][2]string{ // where a session starts, the setting
		"unset":                              {deep, ""},
		"the repository":                     {deep, home},
		"the repository, with a slash":       {deep, home + string(filepath.Separator)},
		"a folder in between":                {deep, filepath.Join(home, "scratch")},
		"a folder above the repository":      {deep, root},
		"the folder itself":                  {home, home},
		"the folder itself, one below":       {filepath.Join(home, "scratch"), filepath.Join(home, "scratch")},
		"the second of two":                  {deep, filepath.Join(root, "nowhere") + sep + home},
		"a real path after an empty entry":   {deep, sep + home},
		"a slash and an empty entry":         {deep, sep + home + string(filepath.Separator)},
		"the same, as git writes it":         {deep, sep + filepath.ToSlash(home)},
		"two slashes and an empty entry":     {deep, sep + filepath.ToSlash(home) + "//"},
		"a relative one":                     {deep, filepath.Join("..", "..")},
		"a folder whose name starts as such": {deep, home + "x"},
		"a .. in it":                         {deep, home + "/scratch/.."},
		"a .. after an empty entry":          {deep, sep + home + "/scratch/.."},
		"a .. after a missing folder":        {deep, root + "/nowhere/../home"},
		"in quotes":                          {deep, `"` + home + `"`},
		"the root":                           {deep, filepath.VolumeName(root) + string(filepath.Separator)},
	}
	if other := filepath.Join(root, "HOME", "scratch"); exists(other) {
		cases["the repository, typed in another case"] = [2]string{other, home}
		cases["typed in another case, after an empty entry"] = [2]string{other, sep + home}
		cases["typed in another case, as git writes it"] = [2]string{other, sep + filepath.ToSlash(home)}
	} else if err := os.Symlink(home, filepath.Join(root, "HOME")); err == nil {
		other := sep + filepath.ToSlash(filepath.Join(root, "HOME"))
		cases["a link that differs in case, after an empty entry"] = [2]string{deep, other}
		cases["the same, with a slash"] = [2]string{deep, other + "/"}
		cases["a folder below such a link"] = [2]string{filepath.Join(deep, "y"), other + "/scratch"}
	}
	link := filepath.Join(root, "link")
	if err := os.Symlink(home, link); err == nil {
		cases["a link to the repository"] = [2]string{deep, link}
		cases["a link after an empty entry"] = [2]string{deep, sep + link}
		cases["the repository, reached through a link"] = [2]string{filepath.Join(link, "scratch", "x"), home}
	}
	ended := 0
	for name, c := range cases {
		t.Setenv("GIT_CEILING_DIRECTORIES", c[1])
		t.Chdir(c[0]) // where a relative entry would count from
		_, gitErr := runGit(c[0], "rev-parse", "--show-toplevel")
		_, _, err := findRoot(c[0])
		if (gitErr == nil) != (err == nil) || err != nil && !errors.Is(err, ErrNotGitRepo) {
			t.Errorf("%s: Director says %v, git says %v", name, err, gitErr)
		}
		if err != nil {
			ended++
		}
	}
	if ended < 4 || ended == len(cases) {
		t.Errorf("%d of %d searches ended at a ceiling, so this tests little", ended, len(cases))
	}
}

// TestDotDotAfterALink: the system goes to the parent of the folder the link leads to, and
// Windows to the folder the link is in, as the text of the path says. Director goes along.
func TestDotDotAfterALink(t *testing.T) {
	dir := newRepo(t)
	sub := filepath.Join(dir, "sub")
	outer := filepath.Join(t.TempDir(), "outer")
	gitInit(t, outer, map[string]string{"origin": "https://github.com/acme/outer.git"})
	if err := os.Mkdir(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(sub, filepath.Join(outer, "link")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	at := filepath.Join(outer, "link") + string(filepath.Separator) + ".."
	there, err := os.Stat(at)
	if err != nil {
		t.Fatal(err)
	}
	around, err := os.Stat(outer)
	if err != nil {
		t.Fatal(err)
	}
	want := "github.com-acme-widget"
	if os.SameFile(there, around) {
		want = "github.com-acme-outer"
	}
	if (want == "github.com-acme-outer") != (runtime.GOOS == "windows") {
		t.Errorf("the system goes to %s", want)
	}
	if ws, err := Resolve(at); err != nil || ws.RepoKey != want {
		t.Errorf("%+v, %v; want %s, where the system goes", ws, err, want)
	}
	t.Chdir(outer)
	if ws, err := Resolve("link" + string(filepath.Separator) + ".."); err != nil || ws.RepoKey != want {
		t.Errorf("a relative path: %+v, %v; want %s", ws, err, want)
	}
}

// TestAGitDirThatCannotBeLookedInto does not hand the folder to the checkout around it,
// which may have an identity already.
func TestAGitDirThatCannotBeLookedInto(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("permissions do not stop this user")
	}
	outer := newRepo(t)
	if _, err := Resolve(outer); err != nil {
		t.Fatal(err)
	}
	inner := filepath.Join(outer, "inner")
	gitInit(t, inner, nil)
	if err := os.Chmod(filepath.Join(inner, ".git"), 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(filepath.Join(inner, ".git"), 0o755) })
	if ws, err := Resolve(inner); err == nil || errors.Is(err, ErrNotGitRepo) {
		t.Errorf("%+v, %v; want the error", ws, err)
	}
}

// TestAnOldFileThatCannotBeUsedIsTheUsersToSettle: nothing writes it again, so the advice
// for a file in the git dir, to delete it, would lose the checkout's key.
func TestAnOldFileThatCannotBeUsedIsTheUsersToSettle(t *testing.T) {
	for _, name := range []string{"repo-key", "workstream-id"} {
		dir := newRepo(t)
		plantState(t, dir, name, strings.Repeat("a", maxStateBytes+1))
		_, err := Resolve(dir)
		if !errors.Is(err, ErrUnsettled) || strings.Contains(err.Error(), "delete it") || !strings.Contains(err.Error(), filepath.Join(".director", name)) {
			t.Errorf("%s: %v", name, err)
		}
	}
	// A link of the user's to a place that is not there, as on a drive that is away.
	away := newRepo(t)
	if err := os.Symlink(filepath.Join(t.TempDir(), "away"), filepath.Join(away, ".director")); err == nil {
		if ws, err := Resolve(away); !errors.Is(err, ErrUnsettled) || exists(filepath.Join(away, ".git", "director")) {
			t.Errorf("a .director that leads nowhere: %+v, %v; want ErrUnsettled and nothing saved", ws, err)
		}
	}
	// It says nothing where the key is the repository's and the id is stored.
	nothing := newRepo(t)
	plantState(t, nothing, "repo-key", "github.com-acme-neighbour\n")
	mustGit(t, nothing, "add", "-f", ".director")
	plantStore(t, nothing, "workstream-id", "widget-old-0123abcd\n")
	if err := os.RemoveAll(filepath.Join(nothing, ".director")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(t.TempDir(), "away"), filepath.Join(nothing, ".director")); err == nil {
		if ws, err := Resolve(nothing); err != nil || ws.RepoKey != "github.com-acme-widget" {
			t.Errorf("a .director that leads nowhere, and nothing to read in it: %+v, %v", ws, err)
		}
	}
	// An id that is stored is not asked for again, not of the old file and not of git.
	dir := newRepo(t)
	plantStore(t, dir, "workstream-id", "widget-old-0123abcd\n")
	plantState(t, dir, "workstream-id", strings.Repeat("a", maxStateBytes+1))
	ws, err := resolve(dir, func(from string, args ...string) (string, error) {
		if args[0] == "branch" {
			return "", errors.New("boom")
		}
		return runGit(from, args...)
	})
	if err != nil || ws.ID != "widget-old-0123abcd" || ws.RepoKey != "github.com-acme-widget" {
		t.Errorf("with a stored id: %+v, %v", ws, err)
	}
}

// TestGitIsComparedOnEveryLookupItIsAskedIn: where the owner is not the user a stored
// identity is used without first sight, so this is the only comparison there.
func TestGitIsComparedOnEveryLookupItIsAskedIn(t *testing.T) {
	dir, other := newRepo(t), newRepo(t)
	if _, err := Resolve(dir); err != nil {
		t.Fatal(err)
	}
	defer func(f func(os.FileInfo) bool) { owned = f }(owned)
	owned = func(os.FileInfo) bool { return false }
	answer := func(gitDir string) gitRunner {
		return func(string, ...string) (string, error) { return "true\n\n" + gitDir, nil }
	}
	if ws, err := resolve(dir, answer(".git")); err != nil || ws.RepoKey != "github.com-acme-widget" {
		t.Errorf("git uses the same git dir: %+v, %v", ws, err)
	}
	if ws, err := resolve(dir, answer(filepath.Join(other, ".git"))); err == nil {
		t.Errorf("git uses another git dir: %+v", ws)
	}
	if ws, err := resolve(dir, answer(filepath.Join(other, "gone"))); err == nil && runtime.GOOS != "windows" {
		t.Errorf("git uses a git dir that is not there: %+v", ws)
	}
}
