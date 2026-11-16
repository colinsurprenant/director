package main

import (
	"os"
	"testing"

	"github.com/colinsurprenant/director/internal/testenv"
)

// TestMain starts the suite from a clean environment: a shell that exports any
// variable testenv.Clear lists (the disable switch, the print-mode pair, a session
// key, the hook dialect, an install path override, ...) would otherwise change
// what every command and hook test resolves. A test that needs one sets it with
// t.Setenv.
func TestMain(m *testing.M) {
	testenv.Clear()
	os.Exit(m.Run())
}
