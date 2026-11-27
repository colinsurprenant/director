package fleet

import (
	"fmt"
	"os"
	"testing"

	"github.com/colinsurprenant/director/internal/testenv"
)

// TestMain starts the suite from a clean environment and moves the hub and the
// home directory under a temporary root: branchalive_test.go runs git, which reads its global configuration from
// the home directory, so a test must not depend on the developer's: one that
// commits sets a local identity.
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
