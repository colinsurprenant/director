package testenv

import (
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"sort"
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
}

// notCleared names every variable the code reads that Clear leaves alone, and why.
var notCleared = map[string]string{
	"DIRECTOR_HUB": "every test that needs a hub sets it; clearing it would send a test that forgets to $HOME/.director",
	"PATH":         "the tests that run git and the built binary need it; doctor reads it only to list the directories whose `director` it would probe, and a test that reaches doctorInputsFromEnv stubs both that list and the probe (doctorPathDirs, doctorDirectorVersion), so no test depends on its value",
	"HOME":         "os.UserHomeDir reads it on Unix, and every default path under it (~/.claude, ~/.agents, ~/.config/opencode, ~/.director) is resolved from it; the tests that reach a default set it (isolateDoctorHome) or the path override, and git, which the tests run, reads its configuration from it",
	"USERPROFILE":  "os.UserHomeDir reads it on Windows, where the tests that reach a default path set it beside HOME (isolateDoctorHome); the same reasons as HOME",

	// Names the shell shims reference that are not inherited variables. The scan of
	// a shell script lists every $NAME it sees and cannot tell these apart.
	"BASH_SOURCE":  "a bash builtin array the shell sets to the script's own path; it is not read from the environment",
	"director_bin": "a local the shims assign before they read it, from DIRECTOR_BIN (cleared) and the PATH lookup",
	"here":         "a local the shims assign before they read it: the directory the shim lives in",
}

// wholeEnvUses names every file that uses the environment as a whole (os.Environ,
// os.ExpandEnv): the guard cannot say which variables such a use reads.
var wholeEnvUses = map[string]string{
	"internal/identity/git.go": "passes the inherited environment on to the git it runs, adding LC_ALL=C, and names no variable itself; the variables git reads (GIT_DIR and the like) are not cleared by testenv.Clear",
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
// list: it finds every environment variable the non-test code under cmd/ and
// internal/ reads (scanEnvReads: os.Getenv and os.LookupEnv calls, however os is
// imported, resolving the constant they name in its own package; the variables
// os.UserHomeDir and its kin read; every variable the shell shims reference and
// the OpenCode plugin reads) and requires each to be cleared or excluded with a
// reason. A reference that hides the variable it reads, such as `getenv :=
// os.Getenv`, fails as unaccountable. A new read added without deciding which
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
