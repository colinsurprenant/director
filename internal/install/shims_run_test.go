package install

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// TestShimsRunOnlyAnAbsoluteDirector executes the embedded shims from inside a
// checkout that ships its own ./director, under the PATH shapes that make a bare
// lookup search the working directory. A hook fires on its own at session start,
// in whatever repository was opened, so the planted file must never run: the shims
// take a director found on PATH only by an absolute path, and otherwise the copy
// install links beside them.
func TestShimsRunOnlyAnAbsoluteDirector(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the fake binaries are POSIX shell scripts")
	}
	root := t.TempDir()
	fake := func(name string, elem ...string) string {
		t.Helper()
		path := filepath.Join(append([]string{root}, elem...)...)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("#!/bin/sh\necho "+name+" \"$@\"\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		return path
	}
	// tools holds what a shim itself looks up, so that no directory of the
	// developer's PATH (and no real director in it) takes part.
	tools := filepath.Join(root, "tools")
	if err := os.MkdirAll(tools, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, tool := range []string{"bash", "dirname"} {
		real, err := exec.LookPath(tool)
		if err != nil {
			t.Skipf("%s is not on PATH", tool)
		}
		if err := os.Symlink(real, filepath.Join(tools, tool)); err != nil {
			t.Fatal(err)
		}
	}
	checkout := filepath.Dir(fake("planted", "checkout", "director"))
	fake("planted", "checkout", "sub", "director")
	onPath := filepath.Dir(fake("on-path", "path", "director"))
	fake("installed", "director-home", "bin", "director")
	override := fake("override", "override", "director")
	hooks := filepath.Join(root, "director-home", "hooks")
	bareHooks := filepath.Join(root, "no-copy", "hooks") // no installed copy beside these
	for _, dir := range []string{hooks, bareHooks} {
		if err := writeShims(dir); err != nil {
			t.Fatal(err)
		}
	}

	cases := []struct {
		name, hooks, path, bin, want string
	}{
		{"absolute entry", hooks, tools + ":" + onPath, "", "on-path"},
		{"absolute entry before a relative one", hooks, tools + ":" + onPath + ":.", "", "on-path"},
		{"no director on PATH", hooks, tools, "", "installed"},
		{"empty entry last", hooks, tools + ":", "", "installed"},
		{"empty entry first", hooks, ":" + tools, "", "installed"},
		{"empty entry between", hooks, tools + "::" + root, "", "installed"},
		{"dot last", hooks, tools + ":.", "", "installed"},
		{"relative directory", hooks, tools + ":sub", "", "installed"},
		{"dot before the absolute entry", hooks, tools + ":.:" + onPath, "", "installed"},
		{"relative entry and no installed copy", bareHooks, tools + ":.", "", ""},
		{"empty PATH", hooks, "", "", ""},
		{"DIRECTOR_BIN wins", hooks, tools + ":" + onPath, override, "override"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			for _, shim := range []string{"sessionstart", "posttooluse", "stop", "sessionend"} {
				cmd := exec.Command(filepath.Join(tc.hooks, shim+".sh"))
				cmd.Dir = checkout
				cmd.Env = []string{"PATH=" + tc.path, "HOME=" + root}
				if tc.bin != "" {
					cmd.Env = append(cmd.Env, "DIRECTOR_BIN="+tc.bin)
				}
				out, err := cmd.Output()
				got := strings.TrimSpace(string(out))
				want := ""
				if tc.want != "" {
					want = tc.want + " _hook " + shim
				}
				if got != want {
					t.Errorf("%s.sh ran %q, want %q", shim, got, want)
				}
				// Without a PATH the shebang itself finds no bash, which is the
				// harness's failure to report; everywhere else a shim exits 0.
				if err != nil && tc.path != "" {
					t.Errorf("%s.sh: %v, want exit 0", shim, err)
				}
			}
		})
	}
}
