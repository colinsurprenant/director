package identity

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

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
// it could hide the checkout's own, so the user decides.
var ErrUnsettled = errors.New("only the user can say which project this checkout belongs to")

// unsettled names the file and not its key, and gives no command: agents act on what they
// read here, and the choice is the user's.
func unsettled(path string) error {
	return fmt.Errorf("the repo key in %s is not one this checkout explains, so Director does nothing here: %w; the choices are under \"When Director refuses a checkout\" in its README: ask the user before you change anything", shown(path), ErrUnsettled)
}

// keyPath is in the shared git dir, so that all worktrees of a repository have one key.
func (c checkout) keyPath() string { return filepath.Join(c.common, storeDir, keyFile) }

func (c checkout) idPath() string { return filepath.Join(c.gitDir, storeDir, idFile) }

// storedKey returns the key saved at path, or "" when there is none. A key names a folder
// of the hub, so one that could leave the hub is refused, and its content stays out of the
// message, which agents read.
func storedKey(path string) (string, error) {
	key, found, err := readState(path)
	if err != nil || !found {
		return "", err
	}
	if !event.ValidRepoKey(key) {
		return "", fmt.Errorf("the repo key stored in %s cannot name a project folder (letters, digits, '.', '_' and '-', and on Windows no name it reserves), so Director does not use it; if nobody set it by hand, delete that file and the key is derived again, and if someone did, read \"When Director refuses a checkout\" in Director's README first, or the project's log stays under the old name", shown(path))
	}
	return key, nil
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
		return "", false, fmt.Errorf("%w; delete it and it is written again", err)
	}
	return strings.TrimSpace(s), true, nil
}

// link is a variable because a test cannot take hard links from a filesystem.
var link = os.Link

// createState saves val at path, and fails with fs.ErrExist when there is a file already:
// of two worktrees first seen at the same moment, one gives the repository its key.
func createState(path, val string) error {
	tmp, err := tempState(path, val)
	if err != nil {
		return err
	}
	defer os.Remove(tmp)
	if err := link(tmp, path); err == nil || errors.Is(err, fs.ErrExist) {
		return err
	}
	// This filesystem has no hard links.
	if _, err := os.Lstat(path); err == nil {
		return fs.ErrExist
	}
	return os.Rename(tmp, path)
}

// replaceState saves val at path, over what is there.
func replaceState(path, val string) error {
	tmp, err := tempState(path, val)
	if err != nil {
		return err
	}
	defer os.Remove(tmp) // fails once renamed
	return os.Rename(tmp, path)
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

// oldFile reports whether an older version can have left a file at path. Director never
// made a folder there, so one came with the repository, and so did a .director that is a
// file.
func oldFile(path string) (bool, error) {
	fi, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) {
		return false, nil
	}
	return err == nil && !fi.IsDir(), err
}

// readOld returns the old files of the checkout at top that are the user's own: both, or
// the key only, for a checkout whose id is none of the caller's business.
func readOld(top string, git gitRunner, withID bool) (oldState, error) {
	old := oldState{keyPath: filepath.Join(top, oldDir, keyFile)}
	idPath := filepath.Join(top, oldDir, idFile)
	hasKey, err := oldFile(old.keyPath)
	if err != nil {
		return oldState{}, err
	}
	hasID := false
	if withID {
		if hasID, err = oldFile(idPath); err != nil {
			return oldState{}, err
		}
	}
	if !hasKey && !hasID {
		return old, nil
	}
	shippedKey, shippedID, err := shipped(top, git)
	if err != nil {
		return oldState{}, err
	}
	if hasKey && !shippedKey {
		if old.key, _, err = readState(old.keyPath); err != nil {
			return oldState{}, err
		}
	}
	if hasID && !shippedID {
		if old.id, _, err = readState(idPath); err != nil {
			return oldState{}, err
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
// and Windows filesystems. It is a global option and not pathspec magic, so an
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
		return false, false, fmt.Errorf("cannot tell whether git tracks %s: %w", shown(filepath.Join(top, oldDir)), err)
	}
	if leftBySubmodule(filepath.Join(top, oldDir)) {
		return true, true, nil
	}
	for path := range strings.SplitSeq(out, "\x00") {
		switch {
		case strings.EqualFold(strings.TrimSuffix(path, "/"), oldDir): // with a slash: a folder in a sparse index
			return true, true, nil
		case strings.EqualFold(path, oldDir+"/"+keyFile):
			key = true
		case strings.EqualFold(path, oldDir+"/"+idFile):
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
// the repository got its remote would take the remote's key for all of them.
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
