package integration

import (
	"testing"

	"github.com/colinsurprenant/director/internal/install"
	"github.com/colinsurprenant/director/internal/testenv"
)

// TestTestBinaryResolvesNeitherTheRealHomeNorTheRealHub is the guard behind
// this package's TestMain: the home directory os.UserHomeDir resolves, the
// configuration directory and the hub the code resolves
// (install.DefaultHubRoot, which the CLI's hubRoot delegates to) are all
// under the temporary root testenv.Isolate made, with symbolic links
// resolved. The binary under test and every command it runs inherit this
// environment (execBinStreams passes os.Environ()), so one that forgets its
// own hub cannot reach the developer's real one.
func TestTestBinaryResolvesNeitherTheRealHomeNorTheRealHub(t *testing.T) {
	hub, err := install.DefaultHubRoot()
	if err != nil {
		t.Fatal(err)
	}
	if err := testenv.CheckIsolated(hub); err != nil {
		t.Fatal(err)
	}
}
