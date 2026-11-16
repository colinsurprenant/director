// Package testenv holds the one helper every test binary of this repo shares:
// a way to start from a clean slate of the environment variables Director reads
// to recognize an unattended or muted session. It is imported by tests only.
package testenv

import "os"

// vars are the variables Clear unsets: the disable switch, the two attendance
// variables Claude Code's print mode sets, and the three session keys the
// harnesses export.
var vars = []string{
	"DIRECTOR_DISABLE",
	"CLAUDE_CODE_SESSION_ATTENDED",
	"CLAUDE_CODE_ENTRYPOINT",
	"CLAUDE_CODE_SESSION_ID",
	"CODEX_THREAD_ID",
	"OPENCODE_SESSION_ID",
}

// Clear unsets every variable in the list above. A TestMain calls it so that a
// shell which exports any of them (a dispatched builder commonly does) cannot
// turn the suite into a run of no-ops or change what a test's session resolves
// to. A test that needs one sets it with t.Setenv.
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
