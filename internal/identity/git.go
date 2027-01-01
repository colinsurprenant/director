// Package identity derives the two stable keys Director coordinates on: the
// canonical repo-key (one per logical repo, collapsing all its worktrees) and
// the workstream-id (one per repo+branch unit of work). Both are derive-once:
// computed deterministically, then read back from in-worktree .director/ files
// so a resumed session, a branch rename, or a remote change cannot shift them
// (§4.2, §4.3, §15.6).
package identity

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

// ErrNotGitRepo reports that a directory is not inside a git work tree. Identity
// is structurally git-derived, so callers surface this with the `git init` remedy
// instead of a raw rev-parse failure.
var ErrNotGitRepo = errors.New("not inside a git work tree")

// ErrUnreadableGitRepo reports that a .git marker exists but git could not
// discover its repository. A linked worktree may have its target hidden by a sandbox.
var ErrUnreadableGitRepo = errors.New("cannot read the repository")

// EnsureGitRepo verifies dir is inside a git work tree. Both failure shapes map
// to ErrNotGitRepo (wrapped with dir): a non-repo dir fails the probe, and a
// bare repo or a path inside .git answers it with "false" — the probe's exit
// code alone cannot distinguish those from success, so stdout must be checked.
// A failed discovery with a .git marker maps to ErrUnreadableGitRepo instead.
// Any other failure (git missing from PATH, permission errors) surfaces as-is
// rather than being mislabeled. The probe pins LC_ALL=C so the stderr match is
// not defeated by a localized git.
func EnsureGitRepo(dir string) error {
	var stdout, stderr bytes.Buffer
	cmd := exec.Command("git", "rev-parse", "--is-inside-work-tree")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "LC_ALL=C")
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		msg := stderr.String()
		if (strings.Contains(msg, "not a git repository") ||
			strings.Contains(msg, "gitfile does not point to a valid repository")) && hasGitMarker(dir) {
			return fmt.Errorf("%s: %w", dir, ErrUnreadableGitRepo)
		}
		if strings.Contains(msg, "not a git repository") {
			return fmt.Errorf("%s: %w", dir, ErrNotGitRepo)
		}
		// Append stderr only when git produced any — a missing git binary fails
		// with an empty stderr, and a bare "...: %s" would end in a dangling colon.
		if msg := strings.TrimSpace(stderr.String()); msg != "" {
			return fmt.Errorf("git rev-parse --is-inside-work-tree: %w: %s", err, msg)
		}
		return fmt.Errorf("git rev-parse --is-inside-work-tree: %w", err)
	}
	if strings.TrimSpace(stdout.String()) != "true" {
		return fmt.Errorf("%s: %w", dir, ErrNotGitRepo)
	}
	return nil
}

// hasGitMarker checks for a .git file (including a linked worktree whose
// target is missing), or a .git directory with a HEAD entry. An empty .git
// directory alone is not evidence of a repository. It does not read the
// target or treat a marker as proof that a repository is valid.
func hasGitMarker(dir string) bool {
	dir, err := filepath.Abs(dir)
	if err != nil {
		return false
	}
	for {
		marker := filepath.Join(dir, ".git")
		if fi, err := os.Lstat(marker); err == nil {
			if !fi.IsDir() {
				return true
			}
			if _, err := os.Lstat(filepath.Join(marker, "HEAD")); err == nil || errors.Is(err, os.ErrPermission) {
				return true
			}
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return false
		}
		dir = parent
	}
}

// gitRunner runs git in dir and returns stdout without its last line ending, and
// otherwise as it is: a path may end in a space or a tab, and a folder named .git and
// a tab is not .git. It is the injectable
// seam over the git CLI (plan Task 1.1) so derivation can be fault-tested
// without a real repo and so a git failure surfaces as a typed error.
type gitRunner func(dir string, args ...string) (string, error)

func runGit(dir string, args ...string) (string, error) {
	var stdout, stderr bytes.Buffer
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("git %s: %w: %s", strings.Join(args, " "), err, strings.TrimSpace(stderr.String()))
	}
	out := strings.TrimSuffix(stdout.String(), "\n")
	if runtime.GOOS == "windows" {
		out = strings.TrimSuffix(out, "\r")
	}
	return out, nil
}

// toplevel returns the root of the checkout dir is in, and refuses one whose git
// directory is not what <root>/.git says it is. It comes before every other git
// call of a lookup, and they all run in the root it returns, where git finds that
// .git first, and not in dir.
//
// git takes any folder that looks like a git directory for a repository, so a
// repository can commit one as plain files. From inside it git reads the config that
// was shipped: core.worktree there can name another checkout of the user's, the
// index is not the real one, and core.fsmonitor is a command that git runs for any
// call that reads the index. What a repository cannot ship is a .git, because git
// tracks no path with that name in it. rev-parse reads no index and runs nothing.
//
// A GIT_DIR that names the checkout's own .git passes, as git sets it for its hooks.
// One that joins a repository kept elsewhere to a folder without a .git, a way to
// track dotfiles, is refused: from here it looks the same as the attack. A relative
// GIT_DIR or GIT_WORK_TREE names another place once the calls run in the root. The
// README tells people to unset those.
func toplevel(dir string, git gitRunner) (string, error) {
	out, err := git(dir, "rev-parse", "--show-toplevel", "--absolute-git-dir")
	if err != nil {
		return "", err
	}
	top, gitDir, ok := strings.Cut(out, "\n")
	if runtime.GOOS == "windows" {
		top = strings.TrimSuffix(top, "\r")
	}
	if !ok || top == "" || gitDir == "" || strings.Contains(gitDir, "\n") {
		return "", fmt.Errorf("git gave no usable root for %s", shown(dir))
	}
	if !sameGitDir(top, gitDir) {
		return "", fmt.Errorf("the git repository found from %s is %s, which is not the .git of %s: a folder of the repository can be made to look like that, so Director does nothing here; \"When Director refuses a checkout\" in its README says more", shown(dir), shown(gitDir), shown(top))
	}
	return top, nil
}

// sameGitDir reports whether <top>/.git is gitDir, or is the file that names it, as
// in a linked worktree or a submodule.
func sameGitDir(top, gitDir string) bool {
	own := filepath.Join(top, ".git")
	fi, err := os.Stat(own)
	if err != nil {
		return false
	}
	if !fi.IsDir() {
		b, err := os.ReadFile(own)
		if err != nil {
			return false
		}
		// As git reads it: all but the line ending is the path.
		target, ok := strings.CutPrefix(strings.TrimRight(string(b), "\r\n"), "gitdir: ")
		if !ok {
			return false
		}
		if own = target; !filepath.IsAbs(own) {
			own = filepath.Join(top, own)
		}
		if fi, err = os.Stat(own); err != nil {
			return false
		}
	}
	found, err := os.Stat(gitDir)
	return err == nil && os.SameFile(fi, found)
}
