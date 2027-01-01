package testenv

import (
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"testing"
)

// pinned is the full list Clear unsets, restated here so that a change to it is a
// deliberate edit of two places (and of spec §9.9, which describes it).
var pinned = []string{
	"DIRECTOR_DISABLE",
	"CLAUDE_CODE_SESSION_ATTENDED",
	"CLAUDE_CODE_ENTRYPOINT",
	"CLAUDE_CODE_SESSION_ID",
	"CODEX_THREAD_ID",
	"OPENCODE_SESSION_ID",
	"DIRECTOR_HOOK_AGENT",
	"DIRECTOR_FLUSH_NUDGE_EVERY",
	"DIRECTOR_HANDOFF_NUDGE_TOKENS",
	"DIRECTOR_BIN",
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

// notCleared names each variable the scan finds the code reading that Clear leaves
// alone, and why.
var notCleared = map[string]string{
	"DIRECTOR_HUB": "every test that needs a hub sets it; clearing it would send a test that forgets to $HOME/.director, so a TestMain calls Isolate, which points it at a temporary directory instead",
	"PATH":         "the tests that run git and the built binary need it; doctor reads it only to list the directories whose `director` it would probe, and a test that reaches doctorInputsFromEnv stubs both that list and the probe (doctorPathDirs, doctorDirectorVersion), so no test depends on its value",
	"HOME":         "os.UserHomeDir reads it on Unix, and every default path under it (~/.claude, ~/.agents, ~/.config/opencode, ~/.director) is resolved from it; a TestMain calls Isolate, which points it at a temporary directory, and the tests that reach a default set it themselves (isolateDoctorHome) or the path override; git, which the tests run, reads its global configuration from it, so a test that commits sets a local identity",
	"USERPROFILE":  "os.UserHomeDir reads it on Windows, where Isolate sets it beside HOME and the tests that reach a default path set it beside HOME (isolateDoctorHome); the same reasons as HOME",

	"GIT_CEILING_DIRECTORIES": "the walk to the checkout ends where the user told git to end its own (internal/identity/checkout.go); Isolate removes it with the other GIT_ variables, and the test that needs it sets it",

	// Names that exec.LookPath and os.Getwd read implicitly (the scan counts both).
	"PWD":                                "os.Getwd (resolveContext in cmd/director/context.go, doctorInputsFromEnv in doctorcmd.go) returns it on Unix only when it is an absolute name of the current directory, so a stale or hostile value changes at most how the directory is spelled, never which directory; the tests that change directory use t.Chdir, which sets it to match",
	"PATHEXT":                            "exec.LookPath reads it on Windows to decide which extensions make a bare command name executable (doctor's binary lookups); it is the machine's own setting, an empty value means Go's built-in list, and no code or test of ours branches on its value",
	"NoDefaultCurrentDirectoryInExePath": "exec.LookPath on Windows only tests whether it is set: unset, the current directory is searched for a bare command name before PATH (doctor's binary lookups); it is the machine's own setting, which no code or test of ours branches on",

	// Names the shell shims reference that are not inherited variables. The scan of
	// a shell script lists every $NAME it sees and cannot tell these apart.
	"BASH_SOURCE":  "a bash builtin array the shell sets to the script's own path; it is not read from the environment",
	"director_bin": "a local the shims assign before they read it, from DIRECTOR_BIN (cleared) and the PATH lookup",
	"dir":          "a local the shims assign before they read it: the PATH entry their lookup is at",
}

// wholeEnvUses names each file the scan finds using the environment as a whole
// (os.Environ, os.ExpandEnv): the guard cannot say which variables such a use
// reads.
var wholeEnvUses = map[string]string{
	"internal/identity/git.go": "passes the inherited environment on to the git it runs, without the variables that point git at another repository; the variables git reads (GIT_DIR and the like) are not in Clear's list, because Director does not read them: testenv.Isolate removes every GIT_ variable from the test process instead (gitenv.go)",
}

func TestClearUnsetsExactlyThePinnedList(t *testing.T) {
	if got := Vars(); !reflect.DeepEqual(got, pinned) {
		t.Fatalf("Vars() = %v\nwant %v", got, pinned)
	}
	// t.Setenv restores each variable when the test ends, so Clear cannot leak
	// into a sibling test.
	for _, v := range pinned {
		t.Setenv(v, "hostile")
	}
	kept := map[string]string{"DIRECTOR_HUB": "kept-hub", "HOME": "kept-home", "PATH": os.Getenv("PATH")}
	for k, v := range kept {
		t.Setenv(k, v)
	}
	Clear()
	for _, v := range pinned {
		if val, ok := os.LookupEnv(v); ok {
			t.Errorf("%s is still set to %q after Clear", v, val)
		}
	}
	for k, v := range kept {
		if got := os.Getenv(k); got != v {
			t.Errorf("Clear touched %s: %q, want %q", k, got, v)
		}
	}
}

// moduleName is the module path of the repository the guard scans.
func moduleName(t *testing.T, root string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(root, "go.mod"))
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`(?m)^module\s+(\S+)`).FindSubmatch(b)
	if m == nil {
		t.Fatal("go.mod names no module")
	}
	return string(m[1])
}

// TestEveryVariableTheCodeReadsIsAccountedFor is the drift guard behind the
// list. It is best-effort: it finds the environment variables the non-test code
// under cmd/ and internal/ reads in the conventional forms (scanEnvReads:
// os.Getenv and os.LookupEnv calls, however os is imported, resolving the
// constant they name in its own package; the variables os.UserHomeDir, os.Getwd,
// exec.LookPath and their kin read; the variables the shell shims reference as
// $NAME or ${NAME} and the OpenCode plugin reads as process.env.NAME) and
// requires each to be cleared or excluded with a reason. A read written in
// another form (a shadowed or build-tagged constant, a spaced or optional-chained
// process.env, shell arithmetic) is caught in review, not here. A reference that
// hides the variable it reads, such as `getenv := os.Getenv`, fails as
// unaccountable. A new read in a conventional form added without deciding which
// fails here.
func TestEveryVariableTheCodeReadsIsAccountedFor(t *testing.T) {
	root := filepath.Join("..", "..")
	scan, err := scanEnvReads(root, moduleName(t, root), []string{"cmd", "internal"})
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range scan.problems {
		t.Error(p)
	}
	read := scan.reads
	if len(read) == 0 {
		t.Fatal("the guard found no environment reads at all: it is scanning the wrong place")
	}
	// The variables git reads are not in the list above and not in the table below:
	// Isolate removes every GIT_ variable (gitenv.go), which is only right while
	// Director's own code reads none of them. The one exception has its reason in
	// notCleared, and is read only to end a search, so a test that lost it would
	// search further and not elsewhere.
	for name, where := range read {
		if isGitVar(name) && name != "GIT_CEILING_DIRECTORIES" {
			t.Errorf("%s (read in %s) is in the GIT_ namespace, which testenv.Isolate removes from every test: read it under another name, or narrow ClearGit", name, where)
		}
	}

	t.Logf("%d variables read by the non-test code, e.g. %s", len(read), read["DIRECTOR_HOOK_AGENT"])
	cleared := map[string]bool{}
	for _, v := range pinned {
		cleared[v] = true
	}
	var names []string
	for name := range read {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		if cleared[name] {
			continue
		}
		if why, ok := notCleared[name]; ok && why != "" {
			continue
		}
		t.Errorf("%s (read in %s) is neither cleared by testenv.Clear nor excluded with a reason in notCleared", name, read[name])
	}
	for name, why := range notCleared {
		if why == "" {
			t.Errorf("notCleared lists %s with no reason", name)
		}
		if _, ok := read[name]; !ok {
			t.Errorf("notCleared lists %s, which no non-test code reads any more: drop it", name)
		}
		if cleared[name] {
			t.Errorf("%s is both cleared and excluded", name)
		}
	}
	for _, name := range []string{"HOME", "USERPROFILE"} {
		if notCleared[name] == "" {
			t.Errorf("%s must be excluded with a reason: every os.UserHomeDir call reads it", name)
		}
	}

	for file, fn := range scan.whole {
		if why := wholeEnvUses[file]; why == "" {
			t.Errorf("%s uses %s, which reads the environment without naming a variable: add a reasoned entry to wholeEnvUses, or read the variables it needs directly", file, fn)
		}
	}
	for file := range wholeEnvUses {
		if _, ok := scan.whole[file]; !ok {
			t.Errorf("wholeEnvUses lists %s, which no longer uses the environment as a whole: drop it", file)
		}
	}
}

// isolatedNames are the variables Isolate points under its root.
func isolatedNames() []string {
	names := []string{"DIRECTOR_HUB", "HOME", "XDG_CONFIG_HOME"}
	if runtime.GOOS == "windows" {
		names = append(names, "USERPROFILE")
	}
	return names
}

// homeVar is the variable os.UserHomeDir reads here.
func homeVar() string {
	if runtime.GOOS == "windows" {
		return "USERPROFILE"
	}
	return "HOME"
}

// isolate runs Isolate for one test: the variables it moves hold a recognizable
// value first (t.Setenv puts the original back when the test ends), and the root
// is removed when the test ends if the test has not removed it.
func isolate(t *testing.T) (remove func()) {
	t.Helper()
	for _, n := range isolatedNames() {
		t.Setenv(n, "before-"+n)
	}
	remove, err := Isolate()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(remove)
	return remove
}

func TestIsolatePointsTheHubTheHomeAndTheConfigDirectoryUnderOneRoot(t *testing.T) {
	t.Setenv("XDG_CACHE_HOME", "kept-cache")
	isolate(t)
	dir := Root()
	if dir == "" {
		t.Fatal("Root is empty after Isolate")
	}
	seen := map[string]string{}
	for _, n := range isolatedNames() {
		v := os.Getenv(n)
		if !within(dir, v) || v == dir {
			t.Errorf("%s = %q, want a directory under the root %q", n, v, dir)
		}
		if fi, err := os.Stat(v); err != nil || !fi.IsDir() {
			t.Errorf("%s = %q is not an existing directory: %v", n, v, err)
		}
		if n != "USERPROFILE" {
			if other, dup := seen[v]; dup {
				t.Errorf("%s and %s are both %q", n, other, v)
			}
			seen[v] = n
		}
	}
	if home, err := os.UserHomeDir(); err != nil || home != os.Getenv(homeVar()) {
		t.Errorf("os.UserHomeDir() = %q, %v; want %s %q", home, err, homeVar(), os.Getenv(homeVar()))
	}
	if got := os.Getenv("XDG_CACHE_HOME"); got != "kept-cache" {
		t.Errorf("Isolate touched XDG_CACHE_HOME: %q", got)
	}
	if err := CheckIsolated(os.Getenv("DIRECTOR_HUB")); err != nil {
		t.Errorf("CheckIsolated(the hub): %v", err)
	}
}

func TestRemoveDeletesTheRootAndPutsTheVariablesBack(t *testing.T) {
	remove := isolate(t)
	dir := Root()
	if err := os.WriteFile(filepath.Join(os.Getenv("DIRECTOR_HUB"), "written"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	remove()
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Errorf("the root %s is still there after remove: %v", dir, err)
	}
	if Root() != "" {
		t.Errorf("Root() = %q after remove, want empty", Root())
	}
	for _, n := range isolatedNames() {
		if got := os.Getenv(n); got != "before-"+n {
			t.Errorf("%s = %q after remove, want %q", n, got, "before-"+n)
		}
	}
	if err := CheckIsolated(os.Getenv("DIRECTOR_HUB")); err == nil || !strings.Contains(err.Error(), "has not run") {
		t.Errorf("CheckIsolated after remove = %v, want the error that Isolate has not run", err)
	}
	remove() // a second call is harmless
}

// TestIsolateLeavesNothingBehindWhenItCannotCreateTheRoot: a TMPDIR that does not
// exist makes the temporary root impossible; the variables stay as they were.
func TestIsolateLeavesNothingBehindWhenItCannotCreateTheRoot(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("os.TempDir does not read TMPDIR on Windows")
	}
	for _, n := range isolatedNames() {
		t.Setenv(n, "before-"+n)
	}
	t.Setenv("TMPDIR", filepath.Join(t.TempDir(), "missing"))
	remove, err := Isolate()
	if err == nil {
		remove()
		t.Fatal("Isolate succeeded under a TMPDIR that does not exist")
	}
	if remove != nil || Root() != "" {
		t.Errorf("a failed Isolate returned a remove function (%v) or set a root (%q)", remove != nil, Root())
	}
	for _, n := range isolatedNames() {
		if got := os.Getenv(n); got != "before-"+n {
			t.Errorf("%s = %q after a failed Isolate, want %q", n, got, "before-"+n)
		}
	}
}

func TestCheckIsolatedRefusesWhatIsNotUnderTheRoot(t *testing.T) {
	if err := CheckIsolated(t.TempDir()); err == nil || !strings.Contains(err.Error(), "has not run") {
		t.Fatalf("CheckIsolated before Isolate = %v, want the error that Isolate has not run", err)
	}
	isolate(t)
	hub := os.Getenv("DIRECTOR_HUB")
	outside := t.TempDir()

	for name, c := range map[string]struct {
		hub  string
		want string
	}{
		"a hub outside the root":  {outside, "hub is "},
		"a hub that is no path":   {"", "hub resolved to no path"},
		"a sibling of the root":   {Root() + "-sibling", "hub is "},
		"the parent of the root":  {filepath.Dir(Root()), "hub is "},
		"a hub that has no place": {filepath.Join(outside, "no", "such", "hub"), "hub is "},
	} {
		if err := CheckIsolated(c.hub); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: CheckIsolated(%q) = %v, want an error containing %q", name, c.hub, err, c.want)
		}
	}
	if err := CheckIsolated(filepath.Join(hub, "not", "created", "yet")); err != nil {
		t.Errorf("a hub path under the root that does not exist yet: %v", err)
	}

	t.Run("a home outside the root", func(t *testing.T) {
		t.Setenv(homeVar(), outside)
		if err := CheckIsolated(hub); err == nil || !strings.Contains(err.Error(), "home directory") {
			t.Errorf("CheckIsolated with the home moved out = %v, want an error naming the home directory", err)
		}
	})
	t.Run("a configuration directory outside the root", func(t *testing.T) {
		t.Setenv("XDG_CONFIG_HOME", outside)
		if err := CheckIsolated(hub); err == nil || !strings.Contains(err.Error(), "XDG_CONFIG_HOME") {
			t.Errorf("CheckIsolated with the configuration directory moved out = %v, want an error naming it", err)
		}
	})
}

// TestCheckIsolatedComparesAfterResolvingSymlinks: the temporary directory sits
// behind a symlink on macOS, so a spelling that goes through one is the same place
// as the other, and a link inside the root that leads out of it is not under it.
func TestCheckIsolatedComparesAfterResolvingSymlinks(t *testing.T) {
	isolate(t)
	hub := os.Getenv("DIRECTOR_HUB")
	links := t.TempDir()

	into := filepath.Join(links, "into")
	if err := os.Symlink(hub, into); err != nil {
		t.Skipf("cannot create a symlink here: %v", err)
	}
	if err := CheckIsolated(into); err != nil {
		t.Errorf("a symlink from outside to the hub: %v", err)
	}
	if err := CheckIsolated(filepath.Join(into, "later")); err != nil {
		t.Errorf("a not-yet-created path behind that symlink: %v", err)
	}

	out := filepath.Join(hub, "out")
	if err := os.Symlink(links, out); err != nil {
		t.Skipf("cannot create a symlink here: %v", err)
	}
	if err := CheckIsolated(out); err == nil {
		t.Error("a symlink inside the root that leads outside it passed")
	}
}
