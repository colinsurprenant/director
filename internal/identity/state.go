package identity

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/colinsurprenant/director/internal/event"
)

const (
	storeDir = "director"  // in the git dir
	oldDir   = ".director" // in the work tree, where versions up to v1.28.1 kept both files

	keyFile = "repo-key"
	idFile  = "workstream-id"
)

// ErrUnsettled reports a checkout whose stored repo key Director cannot explain: it is
// neither the key of the checkout's folder nor of one of its remotes, or two worktrees of
// one repository hold different ones. Taking it could join another project, and dropping
// it could hide the checkout's own, so the user decides. The same goes for a file of an
// older version that cannot be used, since nobody knows what it held.
var ErrUnsettled = errors.New("only the user can say which project this checkout belongs to")

// unsettled names the file and not its key, and gives no command: agents act on what they
// read here, and the choice is the user's.
func unsettled(path string) error {
	return fmt.Errorf("the repo key in %s is not one this checkout explains, so Director does nothing here: %w; the choices are under \"When Director refuses a checkout\" in its README: ask the user before you change anything", path, ErrUnsettled)
}

// keyPath is in the shared git dir, so that all worktrees of a repository have one key.
func (c checkout) keyPath() string { return filepath.Join(c.common, storeDir, keyFile) }

func (c checkout) idPath() string { return filepath.Join(c.gitDir, storeDir, idFile) }

// storedKey returns the key saved at path, or "" when there is none. A key names a folder
// of the hub, so one that could leave the hub is refused, and its content stays out of the
// message, which agents read.
func storedKey(path string) (string, error) {
	key, found, err := readState(path)
	if err != nil {
		return "", rewritten(err)
	}
	if !found {
		return "", nil
	}
	if key == "" {
		return "", emptyState(path)
	}
	if !event.ValidRepoKey(key) {
		return "", fmt.Errorf("the repo key stored in %s cannot name a project folder (letters, digits, '.', '_' and '-', and on Windows no name it reserves), so Director does not use it; if nobody set it by hand, delete that file and the key is derived again, and if someone did, read \"When Director refuses a checkout\" in Director's README first, or the project's log stays under the old name", path)
	}
	return key, nil
}

// rewritten adds the remedy for a file in the git dir. It is not one for an old file, which
// nothing writes again, nor for one that only cannot be read: with it the checkout's key
// would go, and the one derived then can be another.
func rewritten(err error) error {
	if errors.As(err, new(misfit)) {
		return fmt.Errorf("%w; delete it and it is written again", err)
	}
	return fmt.Errorf("%w; do not delete it: it can hold what Director cannot work out again, and Director has to be able to read it", err)
}

func emptyState(path string) error {
	return fmt.Errorf("%s is empty; if that is still so when you try again, delete it and it is written again", path)
}

// storedID returns the workstream id saved at path, or "" when there is none.
func storedID(path string) (string, error) {
	id, found, err := readState(path)
	if err != nil {
		return "", rewritten(err)
	}
	if found && id == "" {
		return "", emptyState(path)
	}
	return id, nil
}

// readState returns the trimmed content of an identity file, and whether there is one. A
// link is refused, and so is a file over the limit: what it holds is copied into the hub.
// Only a file that is not there is none. One that cannot be seen or read is an error, or
// the checkout would get another identity without a word.
func readState(path string) (val string, found bool, err error) {
	fi, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	s, err := readSmall(path, fi)
	if err != nil {
		return "", false, err
	}
	return strings.TrimSpace(s), true, nil
}

// link is a variable because a test cannot take hard links from a filesystem.
var link = os.Link

// settle saves val at path and returns it, or what another session has saved there first,
// as stored reads it. Two that see a checkout for the first time at once can have different
// answers, when a branch or a remote changes in between, and both have to go by one, also
// where only the other can save.
func settle(path, val string, stored func(string) (string, error)) (settled string, saved bool, err error) {
	failed := createState(path, val)
	if failed == nil {
		return val, true, nil
	}
	settled, err = stored(path)
	if err != nil || settled != "" {
		return settled, true, err
	}
	if errors.Is(failed, fs.ErrExist) {
		return "", true, fmt.Errorf("%s came and went while it was read; try again", path)
	}
	return val, false, nil
}

// createState saves val at path, and fails with fs.ErrExist when there is a file already.
func createState(path, val string) error {
	tmp, err := tempState(path, val)
	if err != nil {
		return err
	}
	defer os.Remove(tmp)
	if err := link(tmp, path); err == nil || errors.Is(err, fs.ErrExist) {
		return err
	}
	// This filesystem has no hard links. The file is created for this process alone, and
	// is empty until the next line has run. Who reads it then gets an error, where a rename
	// could give two sessions an answer each.
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return err
	}
	_, werr := f.WriteString(val + "\n")
	if err := errors.Join(werr, f.Close()); err != nil {
		os.Remove(path)
		return err
	}
	return nil
}

// tempState writes val beside path, so that no reader ever sees half a file.
func tempState(path, val string) (string, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return "", err
	}
	f, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".tmp-*")
	if err != nil {
		return "", err
	}
	_, werr := f.WriteString(val + "\n")
	merr := f.Chmod(0o644)
	if err := errors.Join(werr, merr, f.Close()); err != nil {
		os.Remove(f.Name())
		return "", err
	}
	return f.Name(), nil
}

// oldState is what a version up to v1.28.1 left in a work tree.
type oldState struct {
	key, id string
	keyPath string
}

// agrees returns the error for an old key that is not the repository's.
func (o oldState) agrees(key string) error {
	if o.key != "" && o.key != key {
		return unsettled(o.keyPath)
	}
	return nil
}

// oldFile reports whether an older version can have left a file at path. Director never
// made a folder there.
func oldFile(path string) (bool, error) {
	fi, err := os.Lstat(path)
	if err != nil && absent(err) {
		return false, nil
	}
	return err == nil && !fi.IsDir(), err
}

// unusable is the error for something an older version left that is there and cannot be
// read: nobody knows what it held, so the user decides.
func unusable(err error) error {
	return fmt.Errorf("%w: %w; the choices are under \"When Director refuses a checkout\" in its README: ask the user before you change anything", err, ErrUnsettled)
}

// readOld returns the old files of the checkout at top that are the user's own: both, or
// the key only, for a checkout whose id is none of the caller's business.
//
// git is asked before anything looks into .director, which can be a link the repository
// ships, to a place that cannot be read or that leads back to itself.
func readOld(top string, git gitRunner, withID bool) (oldState, error) {
	dir := filepath.Join(top, oldDir)
	old := oldState{keyPath: filepath.Join(dir, keyFile)}
	fi, err := os.Lstat(dir)
	switch {
	case err != nil && absent(err):
		return old, nil
	case err != nil:
		return oldState{}, unusable(err)
	case fi.Mode().IsRegular():
		return old, nil
	}
	// The folder around a shared git dir is no checkout when that is a bare repository
	// named .git. Asked only here, where there is something to read: git can refuse the
	// main checkout, as one of another owner, and not the worktree the user is in.
	if gitDir, err := askRoot(top, git); err != nil || gitDir == "" {
		return oldState{}, err
	}
	shippedKey, shippedID, err := shipped(top, git)
	if err != nil {
		return oldState{}, err
	}
	if shippedKey && (shippedID || !withID) {
		return old, nil
	}
	// It can be a link of the user's to a drive that is away. Taken for empty, it would
	// cost the checkout its key for good.
	if _, err := os.Stat(dir); err != nil {
		return oldState{}, unusable(err)
	}
	for _, f := range []struct {
		path string
		skip bool
		into *string
	}{
		{old.keyPath, shippedKey, &old.key},
		{filepath.Join(dir, idFile), shippedID || !withID, &old.id},
	} {
		if f.skip {
			continue
		}
		there, err := oldFile(f.path)
		if err == nil && there {
			*f.into, _, err = readState(f.path)
		}
		if err != nil {
			return oldState{}, unusable(err)
		}
	}
	return old, nil
}

// shipped reports which old files came with the repository: those git tracks, or both
// where git tracks .director itself (a link, a submodule) or where it is a git checkout of
// its own, which is what a submodule leaves behind when the branch that has it goes.
// Director never made it one of these. Each file counts for itself, since git leaves the
// user's own files beside the ones a pull request ships.
//
// The match ignores case, because .Director opens as .director on the usual macOS
// and Windows filesystems. Where it is another file it does not count. It is a global option and not pathspec magic, so an
// environment that turns pathspec matching off makes git fail, and that is an error and
// no permission.
//
// It sees what git tracks now. Files that came with a repository and are not tracked any
// more, or not yet, pass: after git apply of a pull request, or in an unpacked archive. So
// does a name that only the filesystem takes for .director. What a planted key can do then
// is limited by chooseKey.
func shipped(top string, git gitRunner) (key, id bool, err error) {
	// No fsmonitor: git would run that command, the user's own too. An empty value turns
	// it off in every version of git.
	// With --sparse a sparse index stays as it is: expanding it is slow, and in a
	// partial clone can fetch from the remote. git before 2.35 does not know it.
	out, err := git(top, "-c", "core.fsmonitor=", "--icase-pathspecs", "ls-files", "--sparse", "-z", "--", oldDir)
	if err != nil {
		out, err = git(top, "-c", "core.fsmonitor=", "--icase-pathspecs", "ls-files", "-z", "--", oldDir)
	}
	if err != nil {
		return false, false, fmt.Errorf("cannot tell whether git tracks %s: %w", filepath.Join(top, oldDir), err)
	}
	if leftBySubmodule(filepath.Join(top, oldDir)) {
		return true, true, nil
	}
	// Two spellings are one file where the filesystem says so: another case, or on HFS+ an
	// invisible character. A name that is tracked and cannot be found is not the user's
	// file, which can.
	is := func(tracked, own string) bool {
		if tracked == own {
			return true
		}
		b, err := os.Lstat(filepath.Join(top, own))
		if err != nil {
			return false
		}
		a, err := os.Lstat(filepath.Join(top, tracked))
		return err == nil && os.SameFile(a, b)
	}
	for path := range strings.SplitSeq(out, "\x00") {
		path = strings.TrimSuffix(path, "/")
		if path == "" || strings.Count(path, "/") > 1 {
			continue
		}
		switch {
		case !strings.Contains(path, "/") && is(path, oldDir): // a link, a submodule, or a folder in a sparse index
			return true, true, nil
		case is(path, oldDir+"/"+keyFile):
			key = true
		case is(path, oldDir+"/"+idFile):
			id = true
		}
	}
	return key, id, nil
}

// leftBySubmodule reports whether dir is a real folder that is a git checkout of its
// own. A symlink is not: git removes a tracked one with the branch that has it, so
// one that is still there is the user's, wherever it points.
func leftBySubmodule(dir string) bool {
	if fi, err := os.Lstat(dir); err != nil || !fi.IsDir() {
		return false
	}
	_, err := os.Lstat(filepath.Join(dir, ".git"))
	return err == nil
}

// chooseKey picks the key of a repository that has none in its git dir: the old one, when
// the checkout explains it, else the derived one.
//
// An old key is explained by the repository's folder or by any of its remotes. So a
// planted one cannot name a project that the checkout has nothing to do with.
//
// The main checkout's old key counts for a linked worktree too, or a worktree made after
// the repository got its remote would take the remote's key for all of them. Once the
// repository has a key, the worktree goes by that, and a main checkout that holds another
// one stops when it is looked up.
func (c checkout) chooseKey(old oldState, git gitRunner) (string, error) {
	if c.gitDir != c.common && filepath.Base(c.common) == ".git" {
		main, err := readOld(filepath.Dir(c.common), git, false)
		if err != nil {
			return "", err
		}
		if old.key != "" && main.key != "" && old.key != main.key {
			return "", unsettled(old.keyPath)
		}
		if old.key == "" {
			old = main
		}
	}
	if old.key == "" {
		return deriveRepoKey(c.top, git)
	}
	explained, err := explainedKeys(c.top, git)
	if err != nil {
		return "", err
	}
	if !slices.Contains(explained, old.key) {
		return "", unsettled(old.keyPath)
	}
	return old.key, nil
}
