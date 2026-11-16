package install

import (
	"os"
	"testing"

	"github.com/colinsurprenant/director/internal/testenv"
)

// TestMain starts the suite from a clean environment. The node smoke test hands
// os.Environ() to the OpenCode plugin, so a shell that exports DIRECTOR_DISABLE
// or a session key would otherwise reach the plugin. A test that needs one sets
// it with t.Setenv.
func TestMain(m *testing.M) {
	testenv.Clear()
	os.Exit(m.Run())
}
