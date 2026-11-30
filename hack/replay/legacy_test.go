// Package replay holds the tests of the replay scripts in this directory. The
// scripts themselves are shell; their helpers are the commands in the
// subdirectories.
package replay

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// TestLegacyUsageAndHeaderStateTheContractOfBothModes keeps the statement of
// legacy.sh's contract from drifting back to a single mode: the usage text it
// prints, and the header comment above its code, both name the two modes and the
// default, the old-binary success check with its waiver for reused ids, and what
// each mode fails on. The script is run with no arguments, which prints the usage
// and exits 2 before it touches anything.
func TestLegacyUsageAndHeaderStateTheContractOfBothModes(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("legacy.sh is a bash script")
	}
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("no bash on PATH")
	}
	cmd := exec.Command(bash, "legacy.sh")
	cmd.Env = []string{"PATH=" + os.Getenv("PATH")}
	out, err := cmd.CombinedOutput()
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 2 {
		t.Fatalf("legacy.sh with no arguments: %v, want exit status 2\n%s", err, out)
	}
	// The texts wrap, so they are compared with their whitespace folded.
	fold := func(s string) string { return strings.Join(strings.Fields(s), " ") }
	usage := fold(string(out))
	for _, want := range []string{
		"[--mode wo2|zero]",
		"--mode wo2 (default)",
		"permitted",
		"--mode zero old and new output must be byte-identical",
		"it is the oracle, so it must exit",
		"except the show of a handoff id carried by more than one log line (a reused id)",
		"both modes also fail on:",
		"a missing render manifest",
		"a write outside health/",
		"a coverage gap",
		"A reused id",
		"exit: 0 as asked, 1 a failure, 2 usage",
	} {
		if !strings.Contains(usage, want) {
			t.Errorf("the usage text does not contain %q:\n%s", want, usage)
		}
	}

	script, err := os.ReadFile("legacy.sh")
	if err != nil {
		t.Fatal(err)
	}
	header, _, found := strings.Cut(string(script), "\nset -euo pipefail")
	if !found {
		t.Fatal("legacy.sh: cannot find the end of the header comment")
	}
	header = fold(strings.ReplaceAll(header, "\n#", "\n"))
	for _, want := range []string{
		"By default, exactly except for the permitted deltas",
		"--mode wo2 (the default)",
		"--mode zero no difference at all",
		"The old-binary success check.",
		"One command is waived:",
		"What each mode fails on",
		"a special file in projects/ (a FIFO, a socket, a device",
		"--mode zero fails on any byte difference",
		"--mode wo2 fails on a different set of files",
		"A REUSED id never fails the replay by itself.",
	} {
		if !strings.Contains(header, want) {
			t.Errorf("the header of legacy.sh does not contain %q", want)
		}
	}
}

// legacyRun runs legacy.sh against hub with two throwaway "binaries" and returns
// its exit code and combined output. A script that blocks is killed after the
// timeout: the FIFO case below fails by hanging, so the test must be able to fail
// without hanging with it.
func legacyRun(t *testing.T, hub string) (code int, out string) {
	t.Helper()
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("no bash on PATH")
	}
	bin := t.TempDir()
	oldBin, newBin := filepath.Join(bin, "old"), filepath.Join(bin, "new")
	for path, status := range map[string]string{oldBin: "1", newBin: "2"} {
		if err := os.WriteFile(path, []byte("#!/bin/sh\nexit "+status+"\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, bash, "legacy.sh", hub, oldBin, newBin)
	// The script builds its helpers with the Go toolchain, which needs a build
	// cache and a module cache; everything else it gets is the same emptied
	// environment its own header promises.
	cmd.Env = []string{"TMPDIR=" + t.TempDir()}
	for _, name := range []string{"PATH", "HOME", "GOCACHE", "GOMODCACHE", "GOPATH", "GOFLAGS", "GOROOT", "GOTOOLCHAIN", "GOPROXY"} {
		if v, ok := os.LookupEnv(name); ok {
			cmd.Env = append(cmd.Env, name+"="+v)
		}
	}
	// A child (cksum on a FIFO) that outlives a killed script keeps the output
	// pipe open; WaitDelay closes it so the wait cannot hang with it.
	cmd.WaitDelay = 5 * time.Second
	start := time.Now()
	b, err := cmd.CombinedOutput()
	if ctx.Err() != nil {
		t.Fatalf("legacy.sh did not finish within %s (it hangs on a special file it should have refused):\n%s", time.Since(start).Round(time.Second), b)
	}
	var exit *exec.ExitError
	switch {
	case err == nil:
		return 0, string(b)
	case errors.As(err, &exit):
		return exit.ExitCode(), string(b)
	}
	t.Fatalf("running legacy.sh: %v\n%s", err, b)
	return 0, ""
}

// TestLegacyRefusesSpecialFilesInTheHub: a FIFO (or any file that is neither a
// directory nor a regular file once symlinks are followed) under the hub's
// projects/ makes legacy.sh stop before it copies anything. Without the check the
// fingerprint of the copied tree (cksum) opens the FIFO for reading and blocks
// forever when nothing writes to it.
func TestLegacyRefusesSpecialFilesInTheHub(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("legacy.sh is a bash script")
	}
	mkfifo, err := exec.LookPath("mkfifo")
	if err != nil {
		t.Skip("no mkfifo on PATH")
	}
	newFIFO := func(t *testing.T, path string) {
		t.Helper()
		if out, err := exec.Command(mkfifo, path).CombinedOutput(); err != nil {
			t.Skipf("cannot make a FIFO here: %v\n%s", err, out)
		}
		// Opening a FIFO read-write never blocks and gives a reader stuck on it a
		// writer, so a regression leaves no process behind.
		t.Cleanup(func() {
			if f, err := os.OpenFile(path, os.O_RDWR, 0); err == nil {
				time.Sleep(20 * time.Millisecond)
				f.Close()
			}
		})
	}
	hubWith := func(t *testing.T) (hub, project string) {
		t.Helper()
		hub = t.TempDir()
		project = filepath.Join(hub, "projects", "p")
		if err := os.MkdirAll(project, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(project, "log.ndjson"), nil, 0o644); err != nil {
			t.Fatal(err)
		}
		return hub, project
	}

	t.Run("a FIFO in a project", func(t *testing.T) {
		hub, project := hubWith(t)
		fifo := filepath.Join(project, "stuck")
		newFIFO(t, fifo)
		code, out := legacyRun(t, hub)
		if code != 1 {
			t.Fatalf("exit = %d, want 1\n%s", code, out)
		}
		for _, want := range []string{"legacy.sh: special file", fifo} {
			if !strings.Contains(out, want) {
				t.Errorf("the refusal lacks %q:\n%s", want, out)
			}
		}
	})

	t.Run("a symlink to a FIFO", func(t *testing.T) {
		hub, project := hubWith(t)
		fifo := filepath.Join(t.TempDir(), "elsewhere")
		newFIFO(t, fifo)
		link := filepath.Join(project, "link")
		if err := os.Symlink(fifo, link); err != nil {
			t.Skipf("cannot make a symlink here: %v", err)
		}
		code, out := legacyRun(t, hub)
		if code != 1 || !strings.Contains(out, "legacy.sh: special file") || !strings.Contains(out, link) {
			t.Errorf("exit = %d; want 1 and the refusal naming %s:\n%s", code, link, out)
		}
	})

	t.Run("a FIFO behind a symlinked directory", func(t *testing.T) {
		hub, project := hubWith(t)
		other := t.TempDir()
		newFIFO(t, filepath.Join(other, "inside"))
		if err := os.Symlink(other, filepath.Join(project, "dir")); err != nil {
			t.Skipf("cannot make a symlink here: %v", err)
		}
		code, out := legacyRun(t, hub)
		if code != 1 || !strings.Contains(out, "legacy.sh: special file") {
			t.Errorf("exit = %d; want 1 and the refusal:\n%s", code, out)
		}
	})

	// The control: directories, regular files and symlinks to them are not special,
	// so the script gets past the check and stops later, on the first old-binary
	// command (the stub exits 1), not on a special file.
	t.Run("regular files, directories and links to them pass the check", func(t *testing.T) {
		hub, project := hubWith(t)
		if err := os.Mkdir(filepath.Join(project, "sub"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink("log.ndjson", filepath.Join(project, "log-link")); err != nil {
			t.Skipf("cannot make a symlink here: %v", err)
		}
		if err := os.Symlink("sub", filepath.Join(project, "sub-link")); err != nil {
			t.Fatal(err)
		}
		code, out := legacyRun(t, hub)
		if strings.Contains(out, "special file") {
			t.Errorf("a hub with only directories, regular files and links to them was refused as special:\n%s", out)
		}
		if code != 1 {
			t.Errorf("exit = %d, want 1 (the stub old binary fails its success check)\n%s", code, out)
		}
		// Any exit 1 would pass the check above, including the special-file refusal
		// this subtest rules out: the stop must be the oracle check's, on the stub.
		if want := "legacy.sh: old binary: `director render --project=p` exited 1 (stderr: )"; !strings.Contains(out, want) {
			t.Errorf("the script did not stop on the stub old binary's failure, want %q:\n%s", want, out)
		}
	})
}
