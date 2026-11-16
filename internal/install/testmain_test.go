package install

import (
	"os"
	"testing"

	"github.com/colinsurprenant/director/internal/testenv"
)

// TestMain starts the suite from a clean environment. The node smoke test hands
// os.Environ() to the OpenCode plugin, and the install tests resolve their targets
// through the path overrides, so a shell that exports any variable testenv.Clear
// lists would otherwise reach them. A test that needs one sets it with t.Setenv.
func TestMain(m *testing.M) {
	testenv.Clear()
	os.Exit(m.Run())
}
