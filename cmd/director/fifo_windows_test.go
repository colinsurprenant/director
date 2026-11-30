//go:build windows

package main

import "testing"

// makeFIFO skips: Windows has no named pipes in the file system to make.
func makeFIFO(t *testing.T, path string) {
	t.Helper()
	t.Skip("no FIFOs on Windows")
}
