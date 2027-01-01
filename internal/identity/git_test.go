package identity

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
)

// TestEnsureGitRepo: both failure shapes must map to the typed ErrNotGitRepo
// (the CLI's fail-fast remedy hangs off errors.Is) — a plain non-git dir, and a
// bare repo, where the probe exits 0 but answers "false" (checking the exit code
// alone would let it through). A real work tree — even an empty `git init` with
// no commits — must pass.
func TestEnsureGitRepo(t *testing.T) {
	nongit := t.TempDir()
	if err := EnsureGitRepo(nongit); !errors.Is(err, ErrNotGitRepo) {
		t.Fatalf("EnsureGitRepo(non-git dir): got %v, want ErrNotGitRepo", err)
	}

	bare := t.TempDir()
	if out, err := exec.Command("git", "init", "-q", "--bare", bare).CombinedOutput(); err != nil {
		t.Fatalf("git init --bare: %v: %s", err, out)
	}
	if err := EnsureGitRepo(bare); !errors.Is(err, ErrNotGitRepo) {
		t.Fatalf("EnsureGitRepo(bare repo): got %v, want ErrNotGitRepo", err)
	}

	repo := t.TempDir()
	if out, err := exec.Command("git", "init", "-q", repo).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v: %s", err, out)
	}
	if err := EnsureGitRepo(repo); err != nil {
		t.Fatalf("EnsureGitRepo(fresh git init): got %v, want nil", err)
	}
}

// plantGitDir commits nothing: it lays out dir/name as a git directory made of plain
// files, all of which git would track, with config values of the repository's choice.
// git writes the values itself, since a path can hold what its config has to quote.
func plantGitDir(t *testing.T, dir, name string, config map[string]string) string {
	t.Helper()
	at := filepath.Join(dir, name)
	for path, content := range map[string]string{
		"HEAD":             "ref: refs/heads/main\n",
		"objects/keep":     "",
		"refs/heads/.keep": "",
		"config":           "[core]\n\trepositoryformatversion = 0\n\tbare = false\n",
	} {
		file := filepath.Join(at, filepath.FromSlash(path))
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for key, value := range config {
		mustGit(t, dir, "config", "-f", filepath.Join(at, "config"), key, value)
	}
	return at
}

// TestAGitDirectoryARepositoryShipsIsPassedOver: git takes a plain folder with the right
// files for a repository, and reads the config in it. That one could name another
// checkout, or give git a command to run. A lookup goes past it, to the checkout it is in.
func TestAGitDirectoryARepositoryShipsIsPassedOver(t *testing.T) {
	passed := func(t *testing.T, at, root string) {
		t.Helper()
		ws, err := Resolve(at)
		if err != nil || ws.RepoKey != "github.com-acme-widget" {
			t.Errorf("Resolve gave %+v, %v; want the checkout around it", ws, err)
		}
		if _, err := os.Stat(filepath.Join(root, ".git", "director", "repo-key")); err != nil {
			t.Errorf("the identity is not in the real git dir: %v", err)
		}
		if _, err := os.Stat(filepath.Join(at, "director")); err == nil {
			t.Error("something was written into the planted folder")
		}
	}

	t.Run("with a key beside it", func(t *testing.T) {
		dir := newRepo(t)
		at := plantGitDir(t, dir, "sub", map[string]string{"core.worktree": "."})
		plantState(t, at, "repo-key", "github.com-acme-neighbour\n")
		if top := mustGit(t, at, "rev-parse", "--show-toplevel"); filepath.Base(top) != "sub" {
			t.Fatalf("git found %s and not the planted folder, so this tests nothing", top)
		}
		passed(t, at, dir)
	})

	t.Run("pointing at another checkout", func(t *testing.T) {
		other := filepath.Join(t.TempDir(), "other")
		gitInit(t, other, map[string]string{"origin": "https://github.com/acme/neighbour.git"})
		if _, err := Resolve(other); err != nil {
			t.Fatal(err)
		}
		dir := newRepo(t)
		at := plantGitDir(t, dir, "sub", map[string]string{"core.worktree": other})
		if top := mustGit(t, at, "rev-parse", "--show-toplevel"); filepath.Base(top) != filepath.Base(other) {
			t.Fatalf("git found %s and not the other checkout, so this tests nothing", top)
		}
		passed(t, at, dir)
	})

	t.Run("with a name that is .git but for its end", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("Windows takes no such name")
		}
		// git tracks these: only .git itself, and what a filesystem takes for it, are
		// refused. The worktree is the real root, so nothing but the name is off.
		for _, name := range []string{".git\t", ".git\n", ".git\r", ".git\u00a0"} {
			dir := newRepo(t)
			at := plantGitDir(t, dir, name, map[string]string{
				"core.worktree":     "..",
				"remote.origin.url": "https://github.com/acme/neighbour.git",
			})
			passed(t, at, dir)
		}
	})

	t.Run("with a command for git to run", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("the planted command is a shell script")
		}
		dir := newRepo(t)
		ran := filepath.Join(t.TempDir(), "ran")
		script := filepath.Join(t.TempDir(), "planted.sh")
		if err := os.WriteFile(script, []byte("#!/bin/sh\ntouch '"+ran+"'\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		command := "'" + script + "'" // git gives it to a shell
		at := plantGitDir(t, dir, "sub", map[string]string{"core.worktree": ".", "core.fsmonitor": command})
		passed(t, at, dir)
		if _, err := os.Stat(ran); err == nil {
			t.Error("an identity lookup ran the command the repository shipped")
		}
		// The same command in the user's own config: a lookup is no place for it. With an
		// old file there, git is asked what it tracks.
		mustGit(t, dir, "config", "core.fsmonitor", command)
		forget(t, dir)
		plantState(t, dir, "repo-key", "github.com-acme-widget\n")
		if _, err := Resolve(dir); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(ran); err == nil {
			t.Error("an identity lookup ran the user's fsmonitor hook")
		}
		mustGit(t, dir, "ls-files")
		if _, err := os.Stat(ran); err != nil {
			t.Error("git did not run the command either, so this tests nothing")
		}
	})
}

// TestEveryGitCallRunsInTheRoot: the root is found from files, so no call may start from
// the folder the session is in, where git can find another repository.
func TestEveryGitCallRunsInTheRoot(t *testing.T) {
	dir := newRepo(t)
	sub := filepath.Join(dir, "a", "b")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	top, _, err := findRoot(sub)
	if err != nil {
		t.Fatal(err)
	}
	var calls int
	watching := func(from string, args ...string) (string, error) {
		if calls++; from != top {
			t.Errorf("git %v ran in %s, want %s", args, from, top)
		}
		return runGit(from, args...)
	}
	if _, err := resolve(sub, watching); err != nil {
		t.Fatal(err)
	}
	if calls < 4 {
		t.Errorf("only %d git calls seen, so this tests little", calls)
	}
}

// TestToplevelAcceptsEveryRealLayout: the .git of a checkout is a folder, or a file
// that names the git directory, by an absolute path or a relative one.
func TestToplevelAcceptsEveryRealLayout(t *testing.T) {
	main := newRepo(t)
	resolves := func(t *testing.T, dir string) {
		t.Helper()
		if _, err := Resolve(dir); err != nil {
			t.Errorf("Resolve(%s): %v", dir, err)
		}
	}

	t.Run("subfolder", func(t *testing.T) {
		sub := filepath.Join(main, "a", "b")
		if err := os.MkdirAll(sub, 0o755); err != nil {
			t.Fatal(err)
		}
		resolves(t, sub)
	})
	t.Run("linked worktree", func(t *testing.T) {
		wt := filepath.Join(t.TempDir(), "wt")
		mustGit(t, main, "worktree", "add", "-q", "-b", "other", wt)
		resolves(t, wt)
	})
	t.Run("worktree of a bare repository", func(t *testing.T) {
		root := t.TempDir()
		mustGit(t, root, "clone", "-q", "--bare", main, "bare")
		wt := filepath.Join(root, "wt")
		mustGit(t, filepath.Join(root, "bare"), "worktree", "add", "-q", "-b", "from-bare", wt)
		resolves(t, wt)
	})
	t.Run("git directory elsewhere", func(t *testing.T) {
		dir := filepath.Join(t.TempDir(), "widget")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		mustGit(t, dir, "init", "-q", "--separate-git-dir", filepath.Join(t.TempDir(), "elsewhere"))
		resolves(t, dir)
	})
	t.Run("git directory elsewhere, with a space at the end of its name", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("Windows takes no such name")
		}
		dir := filepath.Join(t.TempDir(), "widget")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		mustGit(t, dir, "init", "-q", "--separate-git-dir", filepath.Join(t.TempDir(), "elsewhere "))
		resolves(t, dir)
	})
	t.Run("submodule", func(t *testing.T) {
		super := newRepo(t)
		mustGit(t, super, "-c", "protocol.file.allow=always", "submodule", "--quiet", "add", main, "sub")
		resolves(t, filepath.Join(super, "sub"))
	})
	t.Run("GIT_DIR as git sets it for a hook", func(t *testing.T) {
		dir := newRepo(t)
		t.Setenv("GIT_DIR", filepath.Join(dir, ".git"))
		t.Setenv("GIT_WORK_TREE", dir)
		resolves(t, dir)
	})
}
