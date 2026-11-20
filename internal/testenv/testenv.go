// Package testenv holds the one helper every test binary of this repo shares:
// a way to start from a clean slate of the environment variables the code under
// cmd/ and internal/ reads to decide what it does. A dispatched builder's shell
// commonly exports some of them (and a developer's may export others), and a
// test that does not set a variable itself must not inherit it. It is imported
// by tests only.
package testenv

import "os"

// vars are the variables Clear unsets. Every environment variable the non-test
// code under cmd/ and internal/ reads (a Go call that names it, one of the
// variables os.UserHomeDir and its kin read, a variable a shell shim references
// or the OpenCode plugin reads) is either here or in the exclusion table of
// testenv_test.go, which fails when a new one appears in neither. scan_test.go
// says exactly what counts as a read.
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
	// leaves codex and copilot with "no override left to resolve through").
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

// Clear unsets every variable in the list above. A TestMain calls it so that a
// shell which exports any of them cannot turn the suite into a run of no-ops or
// change what a test's session, hook dialect, or install target resolves to. A
// test that needs one sets it with t.Setenv.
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
