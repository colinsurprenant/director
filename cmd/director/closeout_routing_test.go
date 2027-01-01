package main

import (
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/colinsurprenant/director/internal/identity"
)

// closeout_routing_test.go locks the CLI surface of cross-workstream close-out
// targeting: `open-items --workstream` and `open-items --closeout`, the
// affordances /director:complete uses on a dead sibling.

// TestOpenItemsWorkstreamTargetsSibling: --workstream retargets the open-items
// filter to a sibling workstream of the same repo — the read affordance the
// close-out of a dead sibling consumes. The bare form stays scoped to the
// current (cwd-derived) workstream.
func TestOpenItemsWorkstreamTargetsSibling(t *testing.T) {
	hub := t.TempDir()
	t.Setenv("DIRECTOR_HUB", hub)

	repo := t.TempDir()
	gitInitRepo(t, repo)

	// Emit the sibling's open-item from its own linked WORKTREE — the shape that
	// produces a true sibling. Same-directory branch switching would not: the
	// workstream id is persisted per worktree (director/workstream-id in its git dir),
	// so a branch switch in one dir keeps one workstream identity.
	wtDir := filepath.Join(t.TempDir(), "repo-feature")
	gitRun(t, repo, "worktree", "add", "-q", "-b", "feature", wtDir)
	sibling, err := identity.Resolve(wtDir)
	if err != nil {
		t.Fatalf("identity.Resolve: %v", err)
	}
	t.Chdir(wtDir)
	if got := run([]string{"emit", "--type", "open-item", "--area", "x", "loose end from the sibling"}); got != 0 {
		t.Fatalf("emit = %d, want 0", got)
	}

	// Back in the main checkout: the sibling's items are invisible to the bare
	// form and reachable via --workstream.
	t.Chdir(repo)

	if out := captureStdout(t, func() { run([]string{"open-items"}) }); !strings.Contains(out, "(none)") {
		t.Errorf("bare open-items on main should see none of the sibling's items, got:\n%s", out)
	}
	out := captureStdout(t, func() { run([]string{"open-items", "--workstream", sibling.ID}) })
	if !strings.Contains(out, "loose end from the sibling") {
		t.Errorf("open-items --workstream should list the sibling's item, got:\n%s", out)
	}

	// --closeout names the same sibling from the same place and prints its own
	// section first, with the resolved name in the header; --all lists it under
	// its tag whichever checkout asks; and --closeout . resolves to THIS
	// checkout's default, which holds nothing.
	out = captureStdout(t, func() { run([]string{"open-items", "--closeout", sibling.ID}) })
	if !strings.HasPrefix(out, "## open items on ["+sibling.ID+"]\n") || !strings.Contains(out, "loose end from the sibling") {
		t.Errorf("open-items --closeout <sibling> should open with the sibling's own section, got:\n%s", out)
	}
	out = captureStdout(t, func() { run([]string{"open-items", "--all"}) })
	if !strings.Contains(out, " ["+sibling.ID+"] loose end from the sibling") {
		t.Errorf("open-items --all should list the sibling's item under its tag, got:\n%s", out)
	}
	main, err := identity.Resolve(repo)
	if err != nil {
		t.Fatalf("identity.Resolve: %v", err)
	}
	out = captureStdout(t, func() { run([]string{"open-items", "--closeout", "."}) })
	if !strings.HasPrefix(out, "## open items on ["+main.ID+"]\n(none)\n") {
		t.Errorf("open-items --closeout . should resolve to this checkout's default %s and find it empty, got:\n%s", main.ID, out)
	}
}

// gitRun runs git in dir, failing the test on error.
func gitRun(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

// captureStdout runs fn and returns what it printed to stdout (see
// captureStreams in emit_test.go for why the real fd is swapped).
func captureStdout(t *testing.T, fn func()) string {
	t.Helper()
	out, _ := captureStreams(t, fn)
	return out
}
