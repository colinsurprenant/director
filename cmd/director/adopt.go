package main

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/colinsurprenant/director/internal/adopt"
	"github.com/colinsurprenant/director/internal/identity"
	"github.com/colinsurprenant/director/internal/render"
)

const adoptUsage = `usage: director adopt [<dir>]
Registers the git repository at <dir> (default: the current directory) and writes a CHARTER
stub to fill in. Running it again keeps an edited CHARTER.
`

// runAdopt registers an existing repo (§6): derive the stable identity and
// scaffold a CHARTER stub. That is ALL the CLI does — deterministic, no analysis. The informed pass (CHARTER proposal +
// triaged open-loop import) is the model-orchestrated /director:adopt command
// (docs/specs/2026-07-03-informed-adoption-design.md), which starts by running
// this. dir defaults to the current directory.
func runAdopt(args []string) int {
	fs := flag.NewFlagSet("adopt", flag.ContinueOnError)
	fs.Usage = func() { fmt.Fprint(fs.Output(), adoptUsage) }

	// Pull the optional <dir> positional out before flag parsing so a stray flag
	// in any position (e.g. the removed --scan) fails loudly as unknown instead of
	// being swallowed as a directory name.
	dir := "."
	seenDir := false
	flags := make([]string, 0, len(args))
	for _, a := range args {
		if a == "" {
			// An unset shell variable must not adopt the current directory.
			fmt.Fprintln(os.Stderr, "adopt: empty directory name; leave the argument out for the current directory")
			return 2
		}
		if !strings.HasPrefix(a, "-") {
			if seenDir {
				fmt.Fprintf(os.Stderr, "adopt: unexpected argument %q (usage: director adopt [<dir>])\n", a)
				return 2
			}
			dir, seenDir = a, true
			continue
		}
		flags = append(flags, a)
	}
	if err := fs.Parse(flags); err != nil {
		return 2
	}
	absDir, err := filepath.Abs(dir)
	if err != nil {
		fmt.Fprintf(os.Stderr, "adopt: %v\n", err)
		return 1
	}

	hub, err := hubRoot()
	if err != nil {
		fmt.Fprintf(os.Stderr, "adopt: %v\n", err)
		return 1
	}

	res, err := adopt.Adopt(hub, absDir)
	if err != nil {
		if errors.Is(err, identity.ErrUnreadableGitRepo) {
			fmt.Fprintf(os.Stderr, "adopt: git cannot read the repository at %s despite a .git marker in this directory or an ancestor\nCheck that git's repository files are accessible; for a linked worktree in Antigravity's sandbox, see the read_file rule for the main repository's .git in docs/getting-started.md.\n", render.NoControl(absDir))
			return 1
		}
		if errors.Is(err, identity.ErrNotGitRepo) {
			fmt.Fprintf(os.Stderr, "adopt: %s is not inside a git work tree\nDirector derives workstream identity from git — run 'git init' there first (an empty init is enough; a bare repo or a .git path will not do), then re-run adopt.\n", render.NoControl(absDir))
			return 1
		}
		fmt.Fprintf(os.Stderr, "adopt: %s\n", render.NoControl(err.Error()))
		return 1
	}
	fmt.Printf("adopted %s\n", render.NoControl(res.Workstream.ID))
	if res.CharterScaffolded {
		fmt.Printf("  CHARTER scaffolded at %s — fill in goal / non-goals / risk-line, or run /director:adopt in a session to draft it from the repo's docs\n", render.NoControl(res.CharterPath))
	} else {
		fmt.Printf("  CHARTER already present at %s — left untouched\n", render.NoControl(res.CharterPath))
	}
	return 0
}
