package main

import (
	"fmt"
	"os"
	"testing"

	"github.com/colinsurprenant/director/internal/testenv"
)

// TestMain starts the suite from a clean environment: a shell that exports any
// variable testenv.Clear lists (the disable switch, the print-mode pair, a session
// key, the hook dialect, an install path override, ...) would otherwise change
// what every command and hook test resolves. A test that needs one sets it with
// t.Setenv. Isolate then moves the hub and the home directory under a temporary
// root, so a test that forgets to set its own (the _hook cases of main_test.go
// did) cannot reach the developer's real ones.
func TestMain(m *testing.M) {
	testenv.Clear()
	remove, err := testenv.Isolate()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	// doctorInputsFromEnv fills the inputs that reach a real executable from these
	// variables: the version probe would execute every `director` on the
	// developer's PATH and the Go test binary the shim fallback points at (which,
	// given the argument "version", runs this whole suite again), and the others
	// would run a real `opencode` or `codex` or depend on the developer's PATH.
	// No test may do that, so every default fails loudly: a test that reaches
	// doctorInputsFromEnv or runDoctor replaces them (isolateDoctorHome).
	const hint = ": stub it with stubDoctorProbes (isolateDoctorHome)"
	doctorDirectorVersion = func(path string) string {
		panic("a test reached the real `director version` probe for " + path + hint)
	}
	doctorLookDirector = func() (string, bool) {
		panic("a test reached the real PATH lookup of `director`" + hint)
	}
	doctorOpenCodeVersion = func() string {
		panic("a test reached the real `opencode --version` probe" + hint)
	}
	doctorCodexExecpolicy = func(rules, command []string) string {
		panic("a test reached the real `codex execpolicy check` runner" + hint)
	}
	code := m.Run()
	remove() // os.Exit skips deferred calls
	os.Exit(code)
}
