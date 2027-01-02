package identity

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"syscall"
)

// checkout is a git checkout as its files describe it. The folders are real paths: git
// leaves relative paths in its files, and .. after a link leads elsewhere than its text says.
type checkout struct {
	top      string // the root of the work tree
	gitDir   string // its own git dir
	common   string // the git dir all worktrees of the repository share
	agreed   bool   // git was asked about top, and takes it for the root of a checkout
	gitNamed string // the git dir git gave then
}

// owned reports whether a file is the user's own. It is a variable because a test
// cannot give a file to somebody else.
var owned = ownedByUser

// findRoot walks up from dir to the folder that holds a .git, and returns what that
// entry leads to. Nothing is opened yet.
//
// Only the name .git counts. git itself takes any folder that looks like a git
// directory for a repository, so a repository can commit one as plain files and have
// git read the config in it. What a repository cannot ship is a .git: git tracks no
// path with that name in it. An exported GIT_DIR plays no part either, so it cannot point a
// lookup elsewhere.
//
// A .git that is neither a file nor a folder with a HEAD is passed over, as git does. Like
// git, the walk ends where the filesystem does and below a ceiling the user has set, and a
// folder inside a .git folder is in no checkout. One inside a git dir of another name is in
// the checkout around it, as any folder is that only looks like a git dir.
func findRoot(dir string) (top string, entry os.FileInfo, err error) {
	abs, err := absolute(dir)
	if err != nil {
		return "", nil, err
	}
	// Before the walk, so that every parent is the real one: a link a repository ships
	// must not lead the walk to a neighbour.
	at, err := realPath(abs)
	if err != nil {
		return "", nil, err
	}
	here, err := os.Stat(at)
	if err != nil {
		return "", nil, err
	}
	if !here.IsDir() {
		return "", nil, fmt.Errorf("%s is not a directory", dir)
	}
	var ceiling func(string, os.FileInfo) bool // made on the first step up, since it can look at slow drives
	var below os.FileInfo                      // the folder the walk came up from
	for {
		own := filepath.Join(at, ".git")
		fi, err := os.Stat(own)
		switch {
		case err != nil && !absent(err):
			return "", nil, err // not "no .git here", or the checkout around it would be taken
		case err == nil && fi.Mode().IsRegular():
			return at, fi, nil
		case err == nil && fi.IsDir():
			_, err := os.Lstat(filepath.Join(own, "HEAD"))
			if err != nil && !absent(err) {
				return "", nil, err
			}
			if err == nil && below != nil && os.SameFile(fi, below) {
				return "", nil, fmt.Errorf("%s is inside a git directory: %w", dir, ErrNotGitRepo)
			}
			if err == nil {
				return at, fi, nil
			}
		}
		parent := filepath.Dir(at)
		if ceiling == nil {
			ceiling = ceilings(at)
		}
		if parent == at || ceiling(parent, nil) { // before it is looked at
			return "", nil, fmt.Errorf("%s: %w", dir, ErrNotGitRepo)
		}
		up, err := os.Stat(parent)
		if err != nil {
			return "", nil, err // a sandbox can hide it, and then there may be a checkout
		}
		if !sameFilesystem(here, up) || ceiling(parent, up) {
			return "", nil, fmt.Errorf("%s: %w", dir, ErrNotGitRepo)
		}
		at, here, below = parent, up, here
	}
}

// ceilings returns the function that says whether a walk from at may not go up into a
// folder, by its path alone or by what it is too. This is git's own setting, for people whose
// home folder is a repository, or who have network drives above their projects. It says
// nothing about the folder a walk starts in. As git reads it, a link counts as the folder it
// leads to, except after an empty entry: what follows one has to be the real path as git
// writes it, with / on Windows too, and is not looked at unless only the case differs from
// the folder's as it was typed.
func ceilings(at string) func(path string, fi os.FileInfo) bool {
	type entry struct {
		path string // as git writes it, without a slash at the end
		set  string // as the setting has it
		fi   os.FileInfo
	}
	gits := func(path string) string { return strings.TrimSuffix(filepath.ToSlash(path), "/") }
	var entries []entry
	resolve := true
	// Not filepath.SplitList, which takes quotes off on Windows. git does not.
	for _, dir := range strings.Split(os.Getenv("GIT_CEILING_DIRECTORIES"), string(filepath.ListSeparator)) {
		if dir == "" {
			resolve = false
			continue
		}
		if !filepath.IsAbs(dir) && !os.IsPathSeparator(dir[0]) {
			continue
		}
		e := entry{path: strings.TrimSuffix(dir, "/"), set: dir}
		if resolve {
			real, err := realPath(within(at, dir))
			if err != nil {
				continue
			}
			if e.fi, err = os.Stat(real); err != nil {
				continue
			}
			e.path = gits(real)
		}
		entries = append(entries, e)
	}
	return func(path string, fi os.FileInfo) bool {
		return slices.ContainsFunc(entries, func(e entry) bool {
			if e.path == gits(path) {
				return true
			}
			// A folder that is mounted in two places is not one that is typed in two ways.
			if fi == nil || !strings.EqualFold(e.path, gits(path)) {
				return false
			}
			if e.fi == nil {
				// Only a real path counts here. One with a link in it is another to git.
				if real, err := realPath(e.set); err == nil && gits(real) == e.path {
					e.fi, _ = os.Stat(real)
				}
			}
			return e.fi != nil && os.SameFile(e.fi, fi)
		})
	}
}

// sameFilesystem is a variable because a test cannot mount one.
var sameFilesystem = onOneFilesystem

// absent reports whether err says that there is no such file, and not that it could not be
// looked at.
func absent(err error) bool {
	return errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR)
}

// absolute makes dir absolute and changes nothing else. filepath.Abs would also clean it,
// and after a link .. leads elsewhere than its text says.
func absolute(dir string) (string, error) {
	if filepath.IsAbs(dir) {
		return dir, nil
	}
	if volume := filepath.VolumeName(dir); volume != "" { // on Windows, C:x is in the current folder of C:
		wd, err := filepath.Abs(volume + ".")
		return wd + string(filepath.Separator) + dir[len(volume):], err
	}
	wd, err := os.Getwd()
	return within(wd, dir), err
}

// within returns path as seen from the folder from, which is absolute. It is not
// filepath.Join, which would clean .. by its text.
func within(from, path string) string {
	switch {
	case filepath.IsAbs(path):
		return path
	case path != "" && os.IsPathSeparator(path[0]): // on Windows, from the root of this volume
		return filepath.VolumeName(from) + path
	}
	return from + string(filepath.Separator) + path
}

// realPath returns an absolute path, which has to lead somewhere, without links. It may
// hold .. after a link, and then leads where the system goes.
//
// It is not filepath.EvalSymlinks, which does not take a Windows junction for a link: it
// fails below one, and returns one at the end of the path as it is.
func realPath(path string) (string, error) {
	if runtime.GOOS == "windows" {
		// Windows takes folder\.. out of a path by its text, before it looks at anything.
		path = filepath.Clean(path)
	}
	real, err := resolveLinks(path)
	if err != nil {
		return "", err
	}
	if _, err := os.Stat(real); err != nil {
		return "", err
	}
	if runtime.GOOS == "windows" {
		// No link is left. This spells short names out, as git does.
		if long, err := filepath.EvalSymlinks(real); err == nil {
			real = long
		}
	}
	return real, nil
}

// maxLinks ends a path through links that lead to each other.
const maxLinks = 255

// resolveLinks resolves an absolute path from its root down, so that the target of each
// link is read from the real folder the link is in.
func resolveLinks(path string) (string, error) {
	split := func(p string) []string {
		return strings.FieldsFunc(p, func(r rune) bool { return r < 0x80 && os.IsPathSeparator(uint8(r)) })
	}
	rootOf := func(p string) string { return filepath.VolumeName(p) + string(filepath.Separator) }
	at := rootOf(path)
	rest := split(path[len(filepath.VolumeName(path)):])
	for links := 0; len(rest) > 0; {
		part := rest[0]
		rest = rest[1:]
		if part == "." {
			continue
		}
		if part == ".." {
			// The system goes into a folder before it comes out of it again. On Unix that
			// takes the right to enter it. On Windows . can be a name, in a path after \\?\.
			inside := at
			if runtime.GOOS != "windows" {
				inside += "/."
			}
			if fi, err := os.Stat(inside); err != nil {
				return "", err
			} else if !fi.IsDir() {
				return "", fmt.Errorf("%s is not a directory", at)
			}
			at = filepath.Dir(at)
			continue
		}
		next := filepath.Join(at, part)
		target, ok := linkTarget(next)
		if !ok {
			at = next
			continue
		}
		if links++; links > maxLinks {
			return "", fmt.Errorf("%s leads through too many links", path)
		}
		switch {
		case filepath.IsAbs(target):
			at = rootOf(target)
			target = target[len(filepath.VolumeName(target)):]
		case target != "" && os.IsPathSeparator(target[0]): // on Windows, from the root of this volume
			at = rootOf(at)
		}
		rest = append(split(target), rest...)
	}
	return at, nil
}

// linkTarget returns what a link holds. Go calls a Windows junction irregular and not a
// symlink, and reads its target all the same.
func linkTarget(path string) (string, bool) {
	fi, err := os.Lstat(path)
	if err != nil || fi.Mode()&(os.ModeSymlink|os.ModeIrregular) == 0 {
		return "", false
	}
	target, err := os.Readlink(path)
	if runtime.GOOS == "windows" {
		target = filepath.Clean(target) // by its text, as in realPath
	}
	return target, err == nil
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
	if entry.IsDir() {
		if c.gitDir, err = realPath(c.gitDir); err != nil {
			return checkout{}, err
		}
	} else {
		// A linked worktree, a submodule, or a git dir kept elsewhere. As git reads it:
		// all but the line ending is the path.
		target, err := readSmall(c.gitDir, entry)
		if err != nil {
			return checkout{}, err
		}
		target, ok := strings.CutPrefix(strings.TrimRight(target, "\r\n"), "gitdir: ")
		if !ok || target == "" {
			return checkout{}, fmt.Errorf("%s names no git directory", c.gitDir)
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
	} else if !absent(err) {
		return checkout{}, err // a worktree would pass for a repository of its own
	}
	if c.agreed {
		return c, c.compare()
	}
	return c, nil
}

// follow returns the real path of the git dir that target names, seen from the real folder
// from.
func (c *checkout) follow(git gitRunner, from, target string) (string, error) {
	dir, err := realPath(within(from, target))
	if err != nil {
		return "", fmt.Errorf("the git directory of %s is not where its files say: %w", c.top, err)
	}
	fi, err := os.Stat(dir)
	if err != nil {
		return "", err
	}
	if !fi.IsDir() {
		return "", fmt.Errorf("the git directory of %s is no directory: %s", c.top, dir)
	}
	return dir, c.vouch(git, fi)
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
// What it accepts compares no path, since git on Windows may spell one in a way Go does not.
func (c *checkout) ask(git gitRunner) error {
	if c.agreed {
		return nil
	}
	gitDir, err := askRoot(c.top, git)
	if err != nil {
		return err
	}
	if gitDir == "" {
		return c.disagree()
	}
	c.gitNamed = gitDir
	c.agreed = true
	return nil
}

// askRoot returns the git dir of the checkout whose root is top, as git names it, or ""
// where git does not take top for the root of one.
func askRoot(top string, git gitRunner) (string, error) {
	out, err := git(top, "rev-parse", "--is-inside-work-tree", "--show-cdup", "--git-dir")
	if err != nil {
		return "", err
	}
	if runtime.GOOS == "windows" {
		out = strings.ReplaceAll(out, "\r\n", "\n")
	}
	answer := strings.SplitN(out, "\n", 3)
	if len(answer) != 3 || answer[0] != "true" || answer[1] != "" || answer[2] == "." {
		return "", nil
	}
	return answer[2], nil
}

// compare checks that the git dir the files led to is the one git uses. A git on Windows
// can spell its path in a way the system does not know, and then there is nothing to
// compare.
func (c *checkout) compare() error {
	gits, err := os.Stat(within(c.top, c.gitNamed))
	if err != nil && runtime.GOOS == "windows" && absent(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if own, err := os.Stat(c.gitDir); err != nil || !os.SameFile(own, gits) {
		return c.disagree()
	}
	return nil
}

func (c *checkout) disagree() error {
	return fmt.Errorf("git does not take %s for the root of a checkout, or reads another repository there, so Director does nothing here; \"When Director refuses a checkout\" in its README says more", c.top)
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

// misfit is the error for a file that can be seen and cannot be one Director wrote.
type misfit struct{ error }

// readSmall reads a file whose type and size fi gives. They are checked first, since a
// pipe would block and this runs on every tool call.
func readSmall(path string, fi os.FileInfo) (string, error) {
	if !fi.Mode().IsRegular() {
		return "", misfit{fmt.Errorf("%s is not a regular file, so Director neither reads nor writes it", path)}
	}
	if fi.Size() > maxStateBytes {
		return "", misfit{fmt.Errorf("%s is larger than anything it should hold (%d bytes), so Director does not read it", path, fi.Size())}
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	return string(b), nil
}
