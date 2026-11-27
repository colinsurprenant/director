package install

import (
	"fmt"
	"os"
	"testing"

	"github.com/colinsurprenant/director/internal/testenv"
)

// TestMain starts the suite from a clean environment. The node smoke test hands
// os.Environ() to the OpenCode plugin, and the install tests resolve their targets
// through the path overrides, so a shell that exports any variable testenv.Clear
// lists would otherwise reach them. A test that needs one sets it with t.Setenv.
// Isolate moves the hub and the home directory under a temporary root, so a test
// that forgets to set its own cannot reach the developer's real ones.
func TestMain(m *testing.M) {
	testenv.Clear()
	remove, err := testenv.Isolate()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	code := m.Run()
	remove() // os.Exit skips deferred calls
	os.Exit(code)
}
