package install

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// shimLookup is the part of a shim that resolves the binary: everything between
// `set -u` and the exec line.
func shimLookup(t *testing.T, name string) string {
	t.Helper()
	data, err := shimFS.ReadFile("shims/" + name + ".sh")
	if err != nil {
		t.Fatal(err)
	}
	_, rest, ok := strings.Cut(string(data), "\nset -u\n")
	body, _, found := strings.Cut(rest, "\nexec ")
	if !ok || !found {
		t.Fatalf("%s.sh: no lookup between `set -u` and the exec line", name)
	}
	var code []string // comments differ: only sessionstart.sh explains the block
	for _, line := range strings.Split(body, "\n") {
		if l := strings.TrimSpace(line); l != "" && !strings.HasPrefix(l, "#") {
			code = append(code, line)
		}
	}
	return strings.Join(code, "\n")
}

// TestShimsShareOneLookup: the shims are standalone scripts, so each carries its
// own copy of the lookup. TestShimsRunOnlyAnAbsoluteDirector executes one of them,
// and this is what makes that speak for the others.
func TestShimsShareOneLookup(t *testing.T) {
	want := shimLookup(t, "sessionstart")
	for _, name := range []string{"posttooluse", "stop", "sessionend", "preinvocation"} {
		if got := shimLookup(t, name); got != want {
			t.Errorf("%s.sh resolves the binary differently from sessionstart.sh:\n%s\n--- want\n%s", name, got, want)
		}
	}
}

// TestShimsRunOnlyAnAbsoluteDirector executes an embedded shim from inside a
// checkout that ships its own ./director, under the PATH shapes that make a bare
// lookup search the working directory. A hook fires on its own at session start,
// in whatever repository was opened, so the planted file must never run: a shim
// takes the first executable director of an absolute PATH entry, and otherwise the
// copy install links beside it. Every case also runs in bash's posix mode, where
// `command -v` reports a relative hit as an absolute path, and under the system
// bash (3.2 on macOS) as well as the one on PATH.
func TestShimsRunOnlyAnAbsoluteDirector(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the fake binaries are POSIX shell scripts")
	}
	var shells []string
	if p, err := exec.LookPath("bash"); err == nil {
		shells = append(shells, p)
	}
	if _, err := os.Stat("/bin/bash"); err == nil && (len(shells) == 0 || shells[0] != "/bin/bash") {
		shells = append(shells, "/bin/bash")
	}
	if len(shells) == 0 {
		t.Skip("no bash")
	}

	root := t.TempDir()
	fake := func(name string, mode os.FileMode, elem ...string) string {
		t.Helper()
		path := filepath.Join(append([]string{root}, elem...)...)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("#!/bin/sh\necho "+name+" \"$@\"\n"), mode); err != nil {
			t.Fatal(err)
		}
		return path
	}
	checkout := filepath.Dir(fake("planted", 0o755, "work", "checkout", "director"))
	fake("planted", 0o755, "work", "checkout", "sub", "director")
	fake("planted", 0o755, "work", "bin", "director") // <checkout>/../bin, what a lost shim directory would name
	onPath := filepath.Dir(fake("on-path", 0o755, "path", "director"))
	notExecutable := filepath.Dir(fake("not-executable", 0o644, "plain", "director"))
	fake("installed", 0o755, "director home", "bin", "director")
	override := fake("override", 0o755, "override", "director")
	empty := filepath.Join(root, "empty") // stands for a PATH without a director; the shims need no other tool
	isDir := filepath.Join(root, "dir")
	for _, dir := range []string{empty, filepath.Join(isDir, "director")} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	hooks := filepath.Join(root, "director home", "hooks")
	bareHooks := filepath.Join(root, "no-copy", "hooks") // no installed copy beside these
	for _, dir := range []string{hooks, bareHooks} {
		if err := writeShims(dir); err != nil {
			t.Fatal(err)
		}
	}

	// linked/../bin is real/bin through the link, and root/bin when the text is
	// collapsed without looking.
	fake("on-path", 0o755, "real", "bin", "director")
	fake("collapsed", 0o755, "bin", "director")
	linked := filepath.Join(root, "linked")
	if err := os.MkdirAll(filepath.Join(root, "real", "v2"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(root, "real", "v2"), linked); err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name, hooks, path, bin, want string
	}{
		{"an entry through a link and back up", hooks, linked + "/../bin", "", "on-path"},
		{"absolute entry", hooks, empty + ":" + onPath, "", "on-path"},
		{"absolute entry before a relative one", hooks, onPath + ":.", "", "on-path"},
		{"dot before the absolute entry", hooks, ".:" + onPath, "", "on-path"},
		{"no director on PATH", hooks, empty, "", "installed"},
		{"started by its bare name", hooks, empty, "", "installed"},
		{"empty entry last", hooks, empty + ":", "", "installed"},
		{"empty entry first", hooks, ":" + empty, "", "installed"},
		{"empty entry between", hooks, empty + "::" + empty, "", "installed"},
		{"dot last", hooks, empty + ":.", "", "installed"},
		{"relative directory", hooks, empty + ":sub", "", "installed"},
		{"empty PATH", hooks, "", "", "installed"},
		{"a glob is not expanded", hooks, root + "/*", "", "installed"},
		{"not executable", hooks, notExecutable, "", "installed"},
		{"not executable, then a good one", hooks, notExecutable + ":" + onPath, "", "on-path"},
		{"a directory named director", hooks, isDir, "", "installed"},
		{"relative entry and no installed copy", bareHooks, empty + ":.", "", ""},
		{"DIRECTOR_BIN wins", hooks, onPath, override, "override"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			for _, shell := range shells {
				for _, posix := range []bool{false, true} {
					cmd := exec.Command(shell, filepath.Join(tc.hooks, "sessionstart.sh"))
					cmd.Dir = checkout
					if tc.name == "started by its bare name" {
						cmd = exec.Command(shell, "sessionstart.sh")
						cmd.Dir = tc.hooks
					}
					cmd.Env = []string{"PATH=" + tc.path, "HOME=" + root}
					if posix {
						cmd.Env = append(cmd.Env, "POSIXLY_CORRECT=1")
					}
					if tc.bin != "" {
						cmd.Env = append(cmd.Env, "DIRECTOR_BIN="+tc.bin)
					}
					out, err := cmd.CombinedOutput()
					want := ""
					if tc.want != "" {
						want = tc.want + " _hook sessionstart"
					}
					if got := strings.TrimSpace(string(out)); got != want || err != nil {
						t.Errorf("%s (posix %v): got %q (%v), want %q and exit 0", shell, posix, got, err, want)
					}
				}
			}
		})
	}
}
