package testenv

import (
	"crypto/sha256"
	"encoding/hex"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// gitRedirects are the variables the work order names, plus the ones of the same
// kind that the environment section of `git help git` (git 2.53) lists: the ones
// that choose the repository, redirect its objects, index or namespace, replace
// its configuration, set the identity or the format of what a test creates, or
// change which helper programs git runs. They are all removed by ClearGit because
// all share the GIT_ prefix; the list is here so that a variable taken off the
// rule's reach by a future edit is noticed.
var gitRedirects = []string{
	"GIT_DIR", "GIT_WORK_TREE", "GIT_COMMON_DIR", "GIT_INDEX_FILE",
	"GIT_OBJECT_DIRECTORY", "GIT_ALTERNATE_OBJECT_DIRECTORIES", "GIT_NAMESPACE",
	"GIT_CONFIG_GLOBAL", "GIT_CONFIG_SYSTEM", "GIT_CONFIG_NOSYSTEM",
	"GIT_CONFIG_COUNT", "GIT_CONFIG_KEY_0", "GIT_CONFIG_VALUE_0",
	"GIT_CONFIG_KEY_1", "GIT_CONFIG_VALUE_1", "GIT_CONFIG_PARAMETERS",
	"GIT_CEILING_DIRECTORIES", "GIT_DISCOVERY_ACROSS_FILESYSTEM",
	"GIT_AUTHOR_NAME", "GIT_AUTHOR_EMAIL", "GIT_AUTHOR_DATE",
	"GIT_COMMITTER_NAME", "GIT_COMMITTER_EMAIL", "GIT_COMMITTER_DATE",
	"GIT_DEFAULT_HASH", "GIT_DEFAULT_REF_FORMAT", "GIT_INDEX_VERSION",
	"GIT_EXEC_PATH", "GIT_ATTR_SOURCE", "GIT_NO_REPLACE_OBJECTS",
}

// withoutGit is the environment with every GIT_ variable removed and both of
// git's per-user configuration roots (HOME and XDG_CONFIG_HOME) moved, for the
// commands that build or inspect the decoy: they must not be steered by what the
// test itself exports, nor run a hook the caller's own git configuration names.
func withoutGit(home string) []string {
	var env []string
	for _, kv := range os.Environ() {
		name, _, _ := strings.Cut(kv, "=")
		if isGitVar(name) || name == "HOME" || name == "XDG_CONFIG_HOME" {
			continue
		}
		env = append(env, kv)
	}
	return append(env, "HOME="+home, "XDG_CONFIG_HOME="+filepath.Join(home, ".config"), "LC_ALL=C")
}

// runGit runs git the way the repository's tests run it (exec.Command, the
// directory set, the environment inherited) when env is nil, and under env
// otherwise. It fails the test on an error and returns trimmed output.
func runGit(t *testing.T, dir string, env []string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = env
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v in %s: %v\n%s", args, dir, err, out)
	}
	return strings.TrimSpace(string(out))
}

// decoyState is what the proof compares: the commit HEAD names, the repository's
// local configuration, and a checksum of every file of the decoy, its work tree
// and its git directory (index, refs, logs and objects included).
type decoyState struct{ head, config, files string }

func snapshotDecoy(t *testing.T, decoy string, env []string) decoyState {
	t.Helper()
	gitDir := filepath.Join(decoy, ".git")
	state := decoyState{
		head:   runGit(t, decoy, env, "--git-dir="+gitDir, "rev-parse", "HEAD"),
		config: runGit(t, decoy, env, "--git-dir="+gitDir, "config", "--list", "--local"),
	}
	var paths []string
	if err := filepath.WalkDir(decoy, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() {
			paths = append(paths, p)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	sort.Strings(paths)
	sum := sha256.New()
	for _, p := range paths {
		b, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		rel, _ := filepath.Rel(decoy, p)
		sum.Write([]byte(rel))
		sum.Write([]byte{0})
		sum.Write(b)
		sum.Write([]byte{0})
	}
	state.files = hex.EncodeToString(sum.Sum(nil))
	return state
}

// TestIsolateKeepsATestsGitCommandsOffTheRepositoryGitIsPointedAt is the proof:
// with GIT_DIR and GIT_WORK_TREE pointing at a decoy repository (as inside a git
// hook), and GIT_CONFIG_* pointing git at hostile configuration, a git command
// run the way the repository's tests run it acts on the test's own directory
// after Isolate, with its own configuration, and the decoy is byte-for-byte
// unchanged.
func TestIsolateKeepsATestsGitCommandsOffTheRepositoryGitIsPointedAt(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git on PATH")
	}
	scratch := t.TempDir()
	clean := withoutGit(filepath.Join(scratch, "clean-home"))
	if err := os.MkdirAll(filepath.Join(scratch, "clean-home"), 0o755); err != nil {
		t.Fatal(err)
	}

	decoy := filepath.Join(scratch, "decoy")
	if err := os.MkdirAll(decoy, 0o755); err != nil {
		t.Fatal(err)
	}
	runGit(t, decoy, clean, "-c", "init.defaultBranch=main", "init", "-q")
	if err := os.WriteFile(filepath.Join(decoy, "file.txt"), []byte("decoy\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit(t, decoy, clean, "add", "file.txt")
	runGit(t, decoy, clean, "-c", "user.name=decoy", "-c", "user.email=decoy@example.invalid",
		"-c", "commit.gpgsign=false", "commit", "-q", "-m", "decoy commit")
	before := snapshotDecoy(t, decoy, clean)
	gitDir := filepath.Join(decoy, ".git")

	system := filepath.Join(scratch, "system.gitconfig")
	global := filepath.Join(scratch, "global.gitconfig")
	if err := os.WriteFile(system, []byte("[test]\n\tsystemmarker = hostile\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(global, []byte("[test]\n\tglobalmarker = hostile\n[init]\n\tdefaultBranch = from-global\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for k, v := range map[string]string{
		"GIT_DIR":              gitDir,
		"GIT_WORK_TREE":        decoy,
		"GIT_COMMON_DIR":       gitDir,
		"GIT_INDEX_FILE":       filepath.Join(gitDir, "index"),
		"GIT_OBJECT_DIRECTORY": filepath.Join(gitDir, "objects"),
		"GIT_NAMESPACE":        "hostile",
		"GIT_CONFIG_GLOBAL":    global,
		"GIT_CONFIG_SYSTEM":    system,
		"GIT_CONFIG_COUNT":     "1",
		"GIT_CONFIG_KEY_0":     "test.countmarker",
		"GIT_CONFIG_VALUE_0":   "hostile",
		"GIT_AUTHOR_NAME":      "hostile author",
		"GIT_COMMITTER_NAME":   "hostile committer",
	} {
		t.Setenv(k, v)
	}
	isolate(t)

	// The commands the repository's tests run (test/integration/integration_test.go
	// setup), inheriting the environment, in a directory of the test's own.
	work := filepath.Join(t.TempDir(), "widget")
	if err := os.MkdirAll(work, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{
		{"init", "-q"},
		{"config", "user.email", "t@e.st"},
		{"config", "user.name", "tester"},
		{"config", "commit.gpgsign", "false"},
		{"commit", "-q", "--allow-empty", "-m", "init"},
		{"remote", "add", "origin", "https://github.com/acme/widget.git"},
		{"checkout", "-q", "-b", "feature/login"},
	} {
		runGit(t, work, nil, args...)
	}

	if fi, err := os.Stat(filepath.Join(work, ".git")); err != nil || !fi.IsDir() {
		t.Errorf("the test's directory has no .git of its own: %v", err)
	}
	if got := runGit(t, work, nil, "rev-parse", "--git-dir"); got != ".git" {
		t.Errorf("git rev-parse --git-dir = %q, want .git (the test's own repository)", got)
	}
	if got := runGit(t, work, nil, "log", "-1", "--format=%s"); got != "init" {
		t.Errorf("the last commit is %q, want the test's own %q", got, "init")
	}
	if got := runGit(t, work, nil, "rev-parse", "--abbrev-ref", "HEAD"); got != "feature/login" {
		t.Errorf("HEAD names %q, want feature/login", got)
	}
	if got := runGit(t, work, nil, "config", "user.name"); got != "tester" {
		t.Errorf("user.name = %q, want the test's own tester", got)
	}
	if got := runGit(t, work, nil, "log", "-1", "--format=%an"); got != "tester" {
		t.Errorf("the commit's author is %q, want tester (GIT_AUTHOR_NAME must not apply)", got)
	}
	if got := runGit(t, work, nil, "log", "-1", "--format=%cn"); got != "tester" {
		t.Errorf("the commit's committer is %q, want tester (GIT_COMMITTER_NAME must not apply)", got)
	}
	for _, key := range []string{"test.systemmarker", "test.globalmarker", "test.countmarker"} {
		if out, err := exec.Command("git", "-C", work, "config", "--get", key).CombinedOutput(); err == nil {
			t.Errorf("git config --get %s = %q: configuration the environment pointed git at still applies", key, strings.TrimSpace(string(out)))
		}
	}

	if after := snapshotDecoy(t, decoy, clean); after != before {
		t.Errorf("the decoy repository changed:\nbefore: %+v\nafter:  %+v", before, after)
	}
}

// TestIsolateRemovesEveryGitVariableAndRemoveRestoresThem: each variable of the
// list, and any other in the GIT_ namespace (the indexed GIT_CONFIG_KEY_<n> pairs
// included), is absent from the process after Isolate and back as it was after the
// returned function ran. A variable that only looks like git's own (a hosting
// service's GITHUB_TOKEN) is left alone.
func TestIsolateRemovesEveryGitVariableAndRemoveRestoresThem(t *testing.T) {
	names := append([]string(nil), gitRedirects...)
	names = append(names, "GIT_CONFIG_KEY_17", "GIT_SOMETHING_NEW_IN_A_FUTURE_GIT")
	for _, n := range names {
		t.Setenv(n, "hostile-"+n)
	}
	t.Setenv("GITHUB_TOKEN", "kept")
	t.Setenv("GITLAB_CI", "kept")

	remove := isolate(t)
	for _, n := range names {
		if v, ok := os.LookupEnv(n); ok {
			t.Errorf("%s is still set to %q after Isolate", n, v)
		}
	}
	for _, n := range []string{"GITHUB_TOKEN", "GITLAB_CI"} {
		if got := os.Getenv(n); got != "kept" {
			t.Errorf("Isolate touched %s: %q", n, got)
		}
	}

	remove()
	for _, n := range names {
		if got, ok := os.LookupEnv(n); !ok || got != "hostile-"+n {
			t.Errorf("%s = %q (set: %v) after remove, want it back as %q", n, got, ok, "hostile-"+n)
		}
	}
}

// TestClearGitRemovesAndRestoresOnItsOwn is the form a TestMain uses before it runs
// a tool that runs git: nothing else moves, and the restore function puts back
// exactly what was removed.
func TestClearGitRemovesAndRestoresOnItsOwn(t *testing.T) {
	t.Setenv("GIT_DIR", "hostile-dir")
	t.Setenv("GIT_CONFIG_COUNT", "1")
	t.Setenv("GIT_CONFIG_KEY_0", "user.name")
	t.Setenv("GIT_CONFIG_VALUE_0", "hostile")
	t.Setenv("DIRECTOR_HUB", "kept-hub")
	t.Setenv("HOME", "kept-home")

	restore, err := ClearGit()
	if err != nil {
		t.Fatal(err)
	}
	for _, kv := range os.Environ() {
		if name, _, _ := strings.Cut(kv, "="); isGitVar(name) {
			t.Errorf("%s is still set after ClearGit", name)
		}
	}
	if os.Getenv("DIRECTOR_HUB") != "kept-hub" || os.Getenv("HOME") != "kept-home" {
		t.Errorf("ClearGit touched a variable outside the GIT_ namespace")
	}
	restore()
	if got := os.Getenv("GIT_DIR"); got != "hostile-dir" {
		t.Errorf("GIT_DIR = %q after the restore, want hostile-dir", got)
	}
	if got := os.Getenv("GIT_CONFIG_VALUE_0"); got != "hostile" {
		t.Errorf("GIT_CONFIG_VALUE_0 = %q after the restore, want hostile", got)
	}
}
