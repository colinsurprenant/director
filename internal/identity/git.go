// Package identity gives a checkout the two stable names Director coordinates on: the
// canonical repo-key (one per repository, so all its worktrees share it) and the
// workstream-id (one per worktree, named after its repo and branch). Both are made once,
// when Director first sees the checkout, and read back after that, so a resumed session,
// a branch rename, or a remote change cannot shift them (§4.2, §4.3, §15.6).
//
// They are kept in the git dir, where a repository cannot ship a file. Design:
// docs/specs/2027-01-01-identity-in-git-dir-design.md.
package identity

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"slices"
	"strings"
)

// ErrNotGitRepo reports that a directory is not inside a git work tree. Identity is
// kept in the git dir, so callers surface this with the `git init` remedy.
var ErrNotGitRepo = errors.New("not inside a git work tree")

// EnsureGitRepo verifies dir is inside a git work tree, from files alone.
func EnsureGitRepo(dir string) error {
	_, _, err := findRoot(dir)
	return printable(err)
}

// printable makes the text of err fit for a terminal and for an agent to read. A path in
// it can be a submodule's, which is the repository's text.
func printable(err error) error {
	if err == nil {
		return nil
	}
	return printableError{err}
}

type printableError struct{ error }

func (e printableError) Error() string { return shown(e.error.Error()) }
func (e printableError) Unwrap() error { return e.error }

// gitRunner runs git in dir and returns stdout without its last line ending, and
// otherwise as it is: a path may end in a space or a tab. It is the injectable
// seam over the git CLI (plan Task 1.1) so derivation can be fault-tested
// without a real repo and so a git failure surfaces as a typed error.
type gitRunner func(dir string, args ...string) (string, error)

// movesRepository lists the variables that make git look at another repository, work
// tree or index than the one it finds in the folder it runs in. Every call here is about
// that one. GIT_CONFIG is among them because git config alone reads it, and would then
// answer from another file than git remote. Variables that carry configuration stay: a
// container can set safe.directory through them.
var movesRepository = []string{"GIT_DIR", "GIT_WORK_TREE", "GIT_COMMON_DIR", "GIT_INDEX_FILE", "GIT_PREFIX", "GIT_IMPLICIT_WORK_TREE", "GIT_CONFIG"}

// withoutMoves returns environ without the variables of movesRepository.
func withoutMoves(environ []string) []string {
	return slices.DeleteFunc(environ, func(kv string) bool {
		name, _, _ := strings.Cut(kv, "=")
		return slices.ContainsFunc(movesRepository, func(v string) bool {
			return v == name || runtime.GOOS == "windows" && strings.EqualFold(v, name)
		})
	})
}

func runGit(dir string, args ...string) (string, error) {
	var stdout, stderr bytes.Buffer
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = withoutMoves(os.Environ())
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
