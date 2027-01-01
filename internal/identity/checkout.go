package identity

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// checkout is a git checkout as its files describe it.
type checkout struct {
	top    string // the root of the work tree
	gitDir string // its own git dir
	common string // the git dir all worktrees of the repository share
	agreed bool   // git was asked about top, and takes it for the root of a checkout
}

// owned reports whether a file is the user's own. It is a variable because a test
// cannot give a file to somebody else.
var owned = ownedByUser

// findRoot walks up from dir to the folder that holds a .git, and returns what that
// entry leads to. Nothing is opened yet.
//
// A folder that is a link is left for its target before the walk goes on to the parent, so
// the parents are the real ones. filepath.EvalSymlinks would do that at once, but it
// fails below a Windows junction.
//
// Only the name .git counts. git itself takes any folder that looks like a git
// directory for a repository, so a repository can commit one as plain files and have
// git read the config in it. What a repository cannot ship is a .git: git tracks no
// path with that name in it. The environment plays no part either, so an exported
// GIT_DIR cannot point a lookup elsewhere.
//
// A .git that is neither a file nor a folder with a HEAD is passed over, as git does.
func findRoot(dir string) (top string, entry os.FileInfo, err error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return "", nil, err
	}
	// Without this a deleted folder would belong to the checkout around it.
	if fi, err := os.Stat(abs); err != nil {
		return "", nil, err
	} else if !fi.IsDir() {
		return "", nil, fmt.Errorf("%s is not a directory", shown(dir))
	}
	at, links := abs, 0
	for {
		own := filepath.Join(at, ".git")
		if fi, err := os.Stat(own); err == nil {
			if fi.Mode().IsRegular() {
				return at, fi, nil
			}
			if fi.IsDir() {
				if _, err := os.Lstat(filepath.Join(own, "HEAD")); err == nil {
					return at, fi, nil
				}
			}
		}
		if target, ok := linkTarget(at); ok && links < maxLinks {
			at = target
			links++
			continue
		}
		parent := filepath.Dir(at)
		if parent == at {
			return "", nil, fmt.Errorf("%s: %w", shown(dir), ErrNotGitRepo)
		}
		at = parent
	}
}

// maxLinks ends a walk through links that lead to each other.
const maxLinks = 255

// linkTarget returns where path leads when it is a link. Go calls a Windows junction
// irregular and not a symlink, and reads its target all the same.
func linkTarget(path string) (string, bool) {
	fi, err := os.Lstat(path)
	if err != nil || fi.Mode()&(os.ModeSymlink|os.ModeIrregular) == 0 {
		return "", false
	}
	target, err := os.Readlink(path)
	if err != nil {
		return "", false
	}
	if !filepath.IsAbs(target) {
		target = filepath.Join(filepath.Dir(path), target)
	}
	return filepath.Clean(target), true
}

// locate finds the checkout dir is in, from files. It starts git only where the files
// are not the user's own.
func locate(dir string, git gitRunner) (checkout, error) {
	top, entry, err := findRoot(dir)
	if err != nil {
		return checkout{}, err
	}
	c := checkout{top: top, gitDir: filepath.Join(top, ".git")}
	root, err := os.Stat(top)
	if err != nil {
		return checkout{}, err
	}
	// Of a .git that is a link, the link counts too: whoever can write to a folder of the
	// user's could point one at another checkout of theirs.
	link, err := os.Lstat(c.gitDir)
	if err != nil {
		return checkout{}, err
	}
	if err := c.vouch(git, root, link, entry); err != nil {
		return checkout{}, err
	}
	if !entry.IsDir() {
		// A linked worktree, a submodule, or a git dir kept elsewhere. As git reads it:
		// all but the line ending is the path.
		target, err := readSmall(c.gitDir, entry)
		if err != nil {
			return checkout{}, err
		}
		target, ok := strings.CutPrefix(strings.TrimRight(target, "\r\n"), "gitdir: ")
		if !ok || target == "" {
			return checkout{}, fmt.Errorf("%s names no git directory", shown(c.gitDir))
		}
		if c.gitDir, err = c.follow(git, top, target); err != nil {
			return checkout{}, err
		}
	}
	c.common = c.gitDir
	shared := filepath.Join(c.gitDir, "commondir")
	if fi, err := os.Stat(shared); err == nil {
		target, err := readSmall(shared, fi)
		if err != nil {
			return checkout{}, err
		}
		if c.common, err = c.follow(git, c.gitDir, strings.TrimRight(target, "\r\n")); err != nil {
			return checkout{}, err
		}
	}
	return c, nil
}

// follow returns the git dir that target names, seen from the folder from.
func (c *checkout) follow(git gitRunner, from, target string) (string, error) {
	if !filepath.IsAbs(target) {
		target = filepath.Join(from, target)
	}
	target = filepath.Clean(target)
	fi, err := os.Stat(target)
	if err != nil || !fi.IsDir() {
		return "", fmt.Errorf("the git directory of %s is not at %s", shown(c.top), shown(target))
	}
	return target, c.vouch(git, fi)
}

// vouch makes sure the files are the user's before they are read. Otherwise whoever
// can create /tmp/.git chooses the project of every session under /tmp. git has this
// rule, with the exceptions of safe.directory, so it is asked wherever the owner is not
// the user.
func (c *checkout) vouch(git gitRunner, files ...os.FileInfo) error {
	for _, fi := range files {
		if !owned(fi) {
			return c.ask(git)
		}
	}
	return nil
}

// ask has git confirm that c.top is the root of a checkout, once. It is how git's
// ownership rule gets applied, and it sees what the files do not show: a work tree that
// core.worktree puts elsewhere, or a damaged .git that git passes over. Then git can
// take the root itself for the git dir ("."), which reads a config the repository
// shipped.
//
// It compares no path, since git on Windows may spell one in a way Go does not.
func (c *checkout) ask(git gitRunner) error {
	if c.agreed {
		return nil
	}
	out, err := git(c.top, "rev-parse", "--is-inside-work-tree", "--show-cdup", "--git-dir")
	if err != nil {
		return err
	}
	if runtime.GOOS == "windows" {
		out = strings.ReplaceAll(out, "\r\n", "\n")
	}
	answer := strings.SplitN(out, "\n", 3)
	if len(answer) != 3 || answer[0] != "true" || answer[1] != "" || answer[2] == "" || answer[2] == "." {
		return fmt.Errorf("git does not take %s for the root of a checkout, or reads another repository there, so Director does nothing here; \"When Director refuses a checkout\" in its README says more", shown(c.top))
	}
	c.agreed = true
	return nil
}

// headBranch is the branch HEAD names, for people to read in a fleet row. It is empty
// for a detached head and where HEAD does not say, as with reftable storage. Whatever
// depends on the branch asks git.
func (c checkout) headBranch() string {
	path := filepath.Join(c.gitDir, "HEAD")
	fi, err := os.Stat(path)
	if err != nil {
		return ""
	}
	head, err := readSmall(path, fi)
	if err != nil {
		return ""
	}
	branch, ok := strings.CutPrefix(strings.TrimRight(head, "\r\n"), "ref: refs/heads/")
	if !ok || branch == ".invalid" {
		return ""
	}
	return branch
}

// maxStateBytes bounds the files read here. It is far above what any of them holds: a
// key and a workstream name both have to fit in a file name.
const maxStateBytes = 4096

// readSmall reads a file whose type and size fi gives. They are checked first, since a
// pipe would block and this runs on every tool call.
func readSmall(path string, fi os.FileInfo) (string, error) {
	if !fi.Mode().IsRegular() {
		return "", fmt.Errorf("%s is not a regular file, so Director neither reads nor writes it", shown(path))
	}
	if fi.Size() > maxStateBytes {
		return "", fmt.Errorf("%s is larger than anything it should hold (%d bytes), so Director does not read it", shown(path), fi.Size())
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	return string(b), nil
}
