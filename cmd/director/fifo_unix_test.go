//go:build !windows

package main

import (
	"os"
	"syscall"
	"testing"
	"time"
)

// makeFIFO creates a named pipe at path, and skips the test where the platform
// cannot make one. The cleanup lets a reader that is blocked opening it (the
// failure a test of this kind exists to catch) run on to EOF instead of leaking:
// opening a FIFO read-write never blocks, and gives that reader a writer.
func makeFIFO(t *testing.T, path string) {
	t.Helper()
	if err := syscall.Mkfifo(path, 0o644); err != nil {
		t.Skipf("cannot make a FIFO here: %v", err)
	}
	t.Cleanup(func() {
		f, err := os.OpenFile(path, os.O_RDWR, 0)
		if err != nil {
			return
		}
		time.Sleep(20 * time.Millisecond)
		f.Close()
	})
}
