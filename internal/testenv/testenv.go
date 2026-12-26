// Package testenv holds the helpers every test binary of this repo shares. Clear
// is a way to start from a clean slate of the environment variables the code
// under cmd/ and internal/ reads to decide what it does: a dispatched builder's
// shell commonly exports some of them (and a developer's may export others), and
// a test that does not set a variable itself must not inherit it. Isolate points
// the places a test binary could reach outside its own temporary directories (the
// coordination hub, the home directory, the configuration directory) at a
// temporary root, so that a test that forgets to set its own cannot read or write
// the developer's real ones, and removes the variables that point git at another
// repository or configuration (see ClearGit). It is imported by tests only, and by
// nothing but the standard library: internal/install's tests import it.
package testenv

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// vars are the variables Clear unsets. The environment variables the non-test
// code under cmd/ and internal/ reads, in the conventional forms scan_test.go
// recognizes (a Go call that names one, one of the variables os.UserHomeDir and
// its kin read, a variable a shell shim references or the OpenCode plugin reads),
// are each either here or in the exclusion table of testenv_test.go, which fails
// when a new one appears in neither. The scan is best-effort: a read written in
// another form is caught in review, not by the test.
var vars = []string{
	// Session recognition and mutes (the harnesses export these).
	"DIRECTOR_DISABLE",
	"CLAUDE_CODE_SESSION_ATTENDED",
	"CLAUDE_CODE_ENTRYPOINT",
	"CLAUDE_CODE_SESSION_ID",
	"CODEX_THREAD_ID",
	"OPENCODE_SESSION_ID",

	// Hook behavior: the output dialect, and the two opt-in nudges.
	"DIRECTOR_HOOK_AGENT",
	"DIRECTOR_FLUSH_NUDGE_EVERY",
	"DIRECTOR_HANDOFF_NUDGE_TOKENS",

	// Which binary the shims, the OpenCode plugin and doctor run or check.
	"DIRECTOR_BIN",

	// Where install, uninstall and doctor read and write. A test that sets only
	// some of these relies on the others being absent (the install-target test
	// leaves codex, copilot and antigravity with "no override left to resolve
	// through").
	"DIRECTOR_SETTINGS_PATH",
	"DIRECTOR_HOOKS_DIR",
	"DIRECTOR_COMMANDS_DIR",
	"DIRECTOR_CODEX_HOOKS_PATH",
	"DIRECTOR_CODEX_SKILLS_DIR",
	"CODEX_HOME",
	"DIRECTOR_OPENCODE_PLUGIN_PATH",
	"DIRECTOR_OPENCODE_COMMANDS_DIR",
	"DIRECTOR_COPILOT_HOOKS_PATH",
	"DIRECTOR_ANTIGRAVITY_HOOKS_PATH",
}

// Clear unsets every variable in the list above. A TestMain calls it so that a
// shell which exports any of them cannot turn the suite into a run of no-ops or
// change what a test's session, hook dialect, or install target resolves to. A
// test that needs one sets it with t.Setenv. It leaves DIRECTOR_HUB, HOME and
// PATH alone: Isolate is what moves the first two.
func Clear() {
	for _, v := range vars {
		os.Unsetenv(v)
	}
}

// Vars returns the variable names Clear unsets, so a test can assert the list
// without restating it.
func Vars() []string {
	return append([]string(nil), vars...)
}

// root is the temporary root of the Isolate that has not been removed yet.
var root string

// Isolate creates a temporary root and points, for the rest of the process,
// DIRECTOR_HUB, the home directory (HOME, and USERPROFILE on Windows) and
// XDG_CONFIG_HOME at directories under it, so that no test in the binary, and no
// child process it starts, resolves a hub or a home under the real home. It
// leaves XDG_CACHE_HOME, APPDATA and LOCALAPPDATA alone. A caller that runs `go`
// (the integration test builds the binary) does so before it calls Isolate: the
// Go build cache defaults to a path under the home directory and moves with it.
//
// Isolate also removes every variable git reads (ClearGit): with GIT_DIR
// exported, as inside a git hook, a test's `git init`, `git config` or
// `git commit` would otherwise act on that repository instead of the test's own.
//
// The returned function removes the root and puts the variables back as they
// were. A TestMain calls it after m.Run and before os.Exit, which skips deferred
// calls. On an error nothing is left behind: no directory, no changed variable.
func Isolate() (remove func(), err error) {
	dir, err := os.MkdirTemp("", "director-test-root-*")
	if err != nil {
		return nil, fmt.Errorf("testenv: create the temporary root: %w", err)
	}
	home := filepath.Join(dir, "home")
	set := []struct{ key, value string }{
		{"DIRECTOR_HUB", filepath.Join(dir, "hub")},
		{"HOME", home},
		{"XDG_CONFIG_HOME", filepath.Join(dir, "config")},
	}
	if runtime.GOOS == "windows" {
		set = append(set, struct{ key, value string }{"USERPROFILE", home})
	}

	type previous struct {
		key, value string
		was        bool
	}
	var saved []previous
	restore := func() {
		for i := len(saved) - 1; i >= 0; i-- {
			if p := saved[i]; p.was {
				os.Setenv(p.key, p.value)
			} else {
				os.Unsetenv(p.key)
			}
		}
	}
	fail := func(err error) (func(), error) {
		restore()
		os.RemoveAll(dir)
		return nil, err
	}

	for _, e := range set {
		if err := os.MkdirAll(e.value, 0o755); err != nil {
			return fail(fmt.Errorf("testenv: create %s: %w", e.value, err))
		}
	}
	for _, e := range set {
		old, was := os.LookupEnv(e.key)
		saved = append(saved, previous{e.key, old, was})
		if err := os.Setenv(e.key, e.value); err != nil {
			return fail(fmt.Errorf("testenv: set %s: %w", e.key, err))
		}
	}
	restoreGit, err := ClearGit()
	if err != nil {
		return fail(err)
	}
	root = dir
	return func() {
		root = ""
		restoreGit()
		restore()
		if err := os.RemoveAll(dir); err != nil {
			fmt.Fprintf(os.Stderr, "testenv: remove the temporary root: %v\n", err)
		}
	}, nil
}

// Root returns the temporary root of the Isolate that has not been removed yet,
// "" when there is none.
func Root() string { return root }

// CheckIsolated reports why the test binary is not isolated: it returns an error
// unless Isolate has run and the home directory os.UserHomeDir resolves, the
// directory XDG_CONFIG_HOME names and hub (the path the code under test resolved
// for the coordination hub) are all under the temporary root. Paths are compared
// after their symbolic links are resolved, because the temporary directory
// itself sits behind one on macOS.
func CheckIsolated(hub string) error {
	if root == "" {
		return errors.New("testenv.Isolate has not run (or was removed): this test binary resolves the real home directory and hub")
	}
	realRoot, err := resolve(root)
	if err != nil {
		return fmt.Errorf("resolve the temporary root %s: %w", root, err)
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return fmt.Errorf("os.UserHomeDir: %w", err)
	}
	for _, c := range []struct{ what, path string }{
		{"home directory (os.UserHomeDir)", home},
		{"configuration directory (XDG_CONFIG_HOME)", os.Getenv("XDG_CONFIG_HOME")},
		{"hub", hub},
	} {
		if c.path == "" {
			return fmt.Errorf("the %s resolved to no path", c.what)
		}
		resolved, err := resolve(c.path)
		if err != nil {
			return fmt.Errorf("resolve the %s %s: %w", c.what, c.path, err)
		}
		if !within(realRoot, resolved) {
			return fmt.Errorf("the %s is %s (%s), which is not under the temporary root %s (%s)", c.what, c.path, resolved, root, realRoot)
		}
	}
	return nil
}

// resolve makes p absolute and resolves its symbolic links. A path that does not
// exist yet (a hub the code creates on first write) resolves through its nearest
// existing ancestor.
func resolve(p string) (string, error) {
	abs, err := filepath.Abs(p)
	if err != nil {
		return "", err
	}
	var missing []string
	for cur := abs; ; {
		resolved, err := filepath.EvalSymlinks(cur)
		if err == nil {
			for i := len(missing) - 1; i >= 0; i-- {
				resolved = filepath.Join(resolved, missing[i])
			}
			return resolved, nil
		}
		parent := filepath.Dir(cur)
		if !errors.Is(err, fs.ErrNotExist) || parent == cur {
			return "", err
		}
		missing = append(missing, filepath.Base(cur))
		cur = parent
	}
}

// within reports whether path is dir or lies under it.
func within(dir, path string) bool {
	rel, err := filepath.Rel(dir, path)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}
