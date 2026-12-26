//go:build !windows

package install

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// TestAntigravityPipesDoNotHang: a named pipe in place of any of the plugin's
// files is refused by both verbs before it is opened, and does not hang another
// harness's uninstall, which looks at the plugin to decide about the shims.
func TestAntigravityPipesDoNotHang(t *testing.T) {
	for _, rel := range antigravityWriteOrder {
		t.Run(rel, func(t *testing.T) {
			hooksPath, folder, _ := setupAntigravity(t)
			if err := InstallAntigravity(hooksPath); err != nil {
				t.Fatal(err)
			}
			settings := os.Getenv(settingsPathEnv)
			if err := Install(settings); err != nil {
				t.Fatal(err)
			}
			pipe := filepath.Join(folder, rel)
			if err := os.Remove(pipe); err != nil {
				t.Fatal(err)
			}
			if err := syscall.Mkfifo(pipe, 0o644); err != nil {
				t.Skipf("cannot make a FIFO here: %v", err)
			}
			run := func(what string, fn func() error) error {
				t.Helper()
				done := make(chan error, 1)
				go func() { done <- fn() }()
				select {
				case err := <-done:
					return err
				case <-time.After(5 * time.Second):
					t.Fatalf("%s did not return: it is blocked opening the pipe", what)
					return nil
				}
			}
			for what, verb := range map[string]func(string) error{"install": InstallAntigravity, "uninstall": UninstallAntigravity} {
				err := run(what, func() error { return verb(hooksPath) })
				if err == nil || !strings.Contains(err.Error(), pipe) || !strings.Contains(err.Error(), "is not a regular file") {
					t.Errorf("%s = %v, want a refusal naming the pipe", what, err)
				}
			}
			if err := run("another harness's uninstall", func() error { return Uninstall(settings) }); err != nil {
				t.Errorf("Uninstall: %v", err)
			}
			if fi, err := os.Lstat(pipe); err != nil || fi.Mode()&os.ModeNamedPipe == 0 {
				t.Errorf("the pipe is gone: %v", err)
			}
		})
	}
}
