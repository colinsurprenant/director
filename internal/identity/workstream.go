package identity

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"

	"github.com/colinsurprenant/director/internal/event"
)

// Workstream is the stable identity of one unit of work — a repo plus a worktree
// branch. ID survives session resume and compaction because it is derived
// deterministically and read back from the git dir once saved (§4.2, §15.6). In v1 ID
// is also the human handle used in filenames, render, and addressing; the spec keeps
// the two named separately to allow divergence later, but they coincide here.
type Workstream struct {
	ID      string
	RepoKey string
	Branch  string // as HEAD names it now, for people to read; empty where it does not say
	// Unsaved is set when the git dir could not be written. Every lookup then derives
	// again, so the key follows the remote and the ID follows the branch.
	Unsaved bool
}

// Resolve returns the workstream identity of the checkout dir is in: read back when
// Director has seen the checkout before, else made and saved. A resumed session gets the
// same ID; after a branch rename the saved ID stays put while Branch reflects the new
// name (§13 t3).
//
// It runs on every tool call, and starts no git process for a checkout seen before,
// except where git has to say whose files these are (see vouch).
func Resolve(dir string) (Workstream, error) {
	return resolve(dir, runGit)
}

func resolve(dir string, git gitRunner) (Workstream, error) {
	c, err := locate(dir, git)
	if err != nil {
		return Workstream{}, err
	}
	key, err := storedKey(c.keyPath())
	if err != nil {
		return Workstream{}, err
	}
	id, found, err := readState(c.idPath())
	if err != nil {
		return Workstream{}, err
	}
	if found && id == "" {
		return Workstream{}, fmt.Errorf("%s is empty; delete it and it is written again", shown(c.idPath()))
	}
	ws := Workstream{ID: id, RepoKey: key, Branch: c.headBranch()}
	if ws.ID != "" && ws.RepoKey != "" {
		return ws, nil
	}
	return c.firstSight(ws, git)
}

// firstSight makes what ws lacks, and saves it. This is the one moment git is asked
// about a checkout, and the one moment the files of older versions are looked at.
func (c checkout) firstSight(ws Workstream, git gitRunner) (Workstream, error) {
	if err := c.ask(git); err != nil {
		return Workstream{}, err
	}
	old, err := readOld(c.top, git, true)
	if err != nil {
		return Workstream{}, err
	}
	if ws.RepoKey == "" {
		if ws.RepoKey, err = c.chooseKey(old, git); err != nil {
			return Workstream{}, err
		}
		err := createState(c.keyPath(), ws.RepoKey)
		if errors.Is(err, fs.ErrExist) {
			// A session in another worktree was first, and the repository has one key.
			if ws.RepoKey, err = storedKey(c.keyPath()); err != nil {
				return Workstream{}, err
			}
			if ws.RepoKey == "" {
				return Workstream{}, fmt.Errorf("%s came and went while it was read; try again", shown(c.keyPath()))
			}
		}
		ws.Unsaved = err != nil
	}
	if old.key != "" && old.key != ws.RepoKey {
		return Workstream{}, unsettled(old.keyPath)
	}
	if ws.ID == "" {
		if ws.ID = old.id; !event.ValidWorkstreamName(ws.ID) {
			if ws.ID, err = c.deriveID(ws.RepoKey, git); err != nil {
				return Workstream{}, err
			}
		}
		// Never an ID without its key: the next lookup would derive a key for it that
		// the ID was not made from.
		ws.Unsaved = ws.Unsaved || replaceState(c.idPath(), ws.ID) != nil
	}
	return ws, nil
}

// deriveID builds the workstream handle from the repo's name and the branch, which git
// gives: with reftable storage HEAD does not name it, and only git knows how it shortens
// the commit of a detached head.
func (c checkout) deriveID(key string, git gitRunner) (string, error) {
	branch, err := currentBranch(c.top, git)
	if err != nil {
		return "", err
	}
	return handle(repoBasename(c.top, git), branch, key), nil
}

// repoBasename is the readable repo prefix for the handle: the basename of the dir
// holding the shared .git (git-common-dir's parent), so every worktree of a repo
// yields the SAME name. filepath.Base(toplevel) would instead use a linked
// worktree's OWN dir (often "<repo>-<branch>"), which doubled the branch in the
// handle. Degrades to the basename of dir if git can't report the common dir.
func repoBasename(dir string, git gitRunner) string {
	commonDir, err := gitCommonDir(dir, git)
	if err != nil {
		return filepath.Base(dir)
	}
	return filepath.Base(filepath.Dir(commonDir))
}

// handle builds the stable, collision-free workstream handle
// <repo>-<branch>-<shortid>. shortid is derived from the full repo-key + branch,
// so two repos that share a basename and branch still get distinct handles.
func handle(repoName, branch, key string) string {
	sum := sha256.Sum256([]byte(key + "\x00" + branch))
	short := hex.EncodeToString(sum[:])[:8]
	return slugSegment(repoName) + "-" + slugSegment(branch) + "-" + short
}

// currentBranch returns the checked-out branch, or a stable detached-HEAD marker
// so a detached session still resolves to a fixed id rather than an empty one.
func currentBranch(dir string, git gitRunner) (string, error) {
	branch, err := git(dir, "branch", "--show-current")
	if err != nil {
		return "", err
	}
	if branch != "" {
		return branch, nil
	}
	short, err := git(dir, "rev-parse", "--short", "HEAD")
	if err != nil {
		return "", err
	}
	return "detached-" + short, nil
}
