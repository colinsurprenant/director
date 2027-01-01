//go:build !windows

package identity

import (
	"path/filepath"
	"syscall"
	"testing"
)

// TestAPipeNamedGitIsPassedOver: opening it would block every session below it.
func TestAPipeNamedGitIsPassedOver(t *testing.T) {
	dir := newRepo(t)
	sub := filepath.Join(dir, "sub")
	if err := syscall.Mkdir(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(filepath.Join(sub, ".git"), 0o644); err != nil {
		t.Skipf("no pipes here: %v", err)
	}
	if ws, err := Resolve(sub); err != nil || ws.RepoKey != "github.com-acme-widget" {
		t.Errorf("%+v, %v; want the checkout around it", ws, err)
	}
}
