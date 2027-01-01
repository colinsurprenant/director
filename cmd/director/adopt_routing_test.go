package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// gitInitRepo creates a real git repo at dir with one tracked file carrying a
// TODO marker — the bait a keyword scan would have imported; the log-emptiness
// assertion below proves nothing bites.
func gitInitRepo(t *testing.T, dir string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	run := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	run("init", "-q")
	run("config", "user.email", "t@e.st")
	run("config", "user.name", "tester")
	run("config", "commit.gpgsign", "false")
	if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte("package main\n// TODO: wire it up\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	run("add", "main.go")
	run("commit", "-q", "-m", "seed")
}

// projectLogEventCount counts NDJSON events across every project log under hub.
func projectLogEventCount(t *testing.T, hub string) int {
	t.Helper()
	logs, err := filepath.Glob(filepath.Join(hub, "projects", "*", "log.ndjson"))
	if err != nil {
		t.Fatal(err)
	}
	total := 0
	for _, p := range logs {
		b, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		for _, line := range strings.Split(strings.TrimSpace(string(b)), "\n") {
			if strings.TrimSpace(line) != "" {
				total++
			}
		}
	}
	return total
}

// TestRunAdoptRegistersOnly locks adopt's deterministic floor: `adopt` registers
// (identity + CHARTER) and imports NOTHING into the log — the import path is the
// model-orchestrated /director:adopt command, not the CLI. It writes no fleet
// row either: nothing but projects/ lands in the hub. The removed keyword-scan
// flags must fail loudly as unknown, not be silently accepted.
func TestRunAdoptRegistersOnly(t *testing.T) {
	hub := t.TempDir()
	t.Setenv("DIRECTOR_HUB", hub)
	repo := filepath.Join(t.TempDir(), "proj")
	gitInitRepo(t, repo)

	if code := runAdopt([]string{repo}); code != 0 {
		t.Fatalf("adopt exit = %d, want 0", code)
	}
	if n := projectLogEventCount(t, hub); n != 0 {
		t.Fatalf("adopt imported %d event(s); the CLI must register only", n)
	}
	entries, err := os.ReadDir(hub)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != "projects" {
		var names []string
		for _, e := range entries {
			names = append(names, e.Name())
		}
		t.Fatalf("hub holds %v after adopt, want only projects/ (no fleet row)", names)
	}

	for _, removed := range []string{"--scan", "--import-all"} {
		if code := runAdopt([]string{removed, repo}); code != 2 {
			t.Fatalf("adopt %s exit = %d, want 2 (flag removed with the keyword scan)", removed, code)
		}
	}

	// A second positional is rejected loudly, not silently dropped.
	if code := runAdopt([]string{repo, "extra"}); code != 2 {
		t.Fatalf("adopt <dir> extra exit = %d, want 2", code)
	}

	// Non-git dir: the remedy branch exits 1 (and registers nothing new).
	if code := runAdopt([]string{t.TempDir()}); code != 1 {
		t.Fatalf("adopt on non-git dir exit = %d, want 1", code)
	}
}

func TestRunAdoptUnreadableRepository(t *testing.T) {
	hub := t.TempDir()
	t.Setenv("DIRECTOR_HUB", hub)
	repo := t.TempDir()
	// A linked worktree whose Git directory is not visible. A missing target
	// reproduces the sandbox error even when tests run as root.
	marker := filepath.Join(repo, ".git")
	if err := os.WriteFile(marker, []byte("gitdir: "+filepath.Join(t.TempDir(), "missing")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	subdir := filepath.Join(repo, "sub")
	if err := os.Mkdir(subdir, 0o755); err != nil {
		t.Fatal(err)
	}
	unreadable := t.TempDir()
	// With just HEAD visible, Git's discovery reports "not a git repository".
	if err := os.Mkdir(filepath.Join(unreadable, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(unreadable, ".git", "HEAD"), []byte("ref: refs/heads/main\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{repo, subdir, unreadable, t.TempDir()} {
		t.Run(dir, func(t *testing.T) {
			code := 0
			_, stderr := captureStreams(t, func() { code = runAdopt([]string{dir}) })
			if code != 1 {
				t.Fatalf("exit = %d, want 1", code)
			}
			if dir == repo || dir == subdir || dir == unreadable {
				if strings.Contains(stderr, "run 'git init'") || !strings.Contains(stderr, "cannot read the repository") || !strings.Contains(stderr, "read_file") {
					t.Errorf("wrong remedy for unreadable checkout: %s", stderr)
				}
			} else if !strings.Contains(stderr, "run 'git init'") {
				t.Errorf("missing remedy for non-repo: %s", stderr)
			}
		})
	}
	if entries, err := os.ReadDir(hub); err != nil || len(entries) != 0 {
		t.Errorf("adopt registered a refused checkout: %v, %v", entries, err)
	}
}
