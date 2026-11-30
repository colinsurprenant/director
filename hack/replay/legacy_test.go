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
	return legacyRunStubs(t, hub, nil, "#!/bin/sh\nexit 1\n", "#!/bin/sh\nexit 2\n")
}

// legacyRunStubs is legacyRun with the two binaries given as the text of their
// scripts, and with extra arguments (such as --mode zero) ahead of the operands.
func legacyRunStubs(t *testing.T, hub string, extra []string, oldScript, newScript string) (code int, out string) {
	t.Helper()
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("no bash on PATH")
	}
	bin := t.TempDir()
	oldBin, newBin := filepath.Join(bin, "old"), filepath.Join(bin, "new")
	for path, script := range map[string]string{oldBin: oldScript, newBin: newScript} {
		if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
	}

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, bash, append(append([]string{"legacy.sh"}, extra...), hub, oldBin, newBin)...)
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

// stubBinary is the text of a stand-in director that exits 0 and prints something
// on every command, writes the render manifest of both render commands, prints
// brief as given for the hub-wide brief (no arguments but `brief`), and drains its
// stdin the way a binary that reads it would. tag differs between two stubs so the
// replay does not refuse them as byte-identical.
func stubBinary(fleetHeader, tag string) string {
	return `#!/bin/sh
# ` + tag + `
cat >/dev/null
key=
for a in "$@"; do
  case "$a" in --project=*) key=${a#--project=} ;; esac
done
if [ "$1" = render ]; then
  echo '{}' >"$DIRECTOR_HUB/health/render-manifest.$key.json"
fi
if [ "$*" = brief ]; then
  echo '` + fleetHeader + `'
else
  echo 'stub output'
fi
exit 0
`
}

// TestLegacyRefusesAnOldBinaryThatIsNotPreV124: the old binary is the oracle only
// if it is a pre-v1.24 build, and the one line only such a build prints is the
// hub-wide brief's header, "# director brief — fleet". A stub that succeeds on every
// command but prints another header is refused in both modes, naming that line;
// without the check two builds of the same source report ZERO diffs.
func TestLegacyRefusesAnOldBinaryThatIsNotPreV124(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("legacy.sh is a bash script")
	}
	hubWithNoLog := func(t *testing.T) string {
		t.Helper()
		hub := t.TempDir()
		if err := os.MkdirAll(filepath.Join(hub, "projects", "p"), 0o755); err != nil {
			t.Fatal(err)
		}
		return hub
	}
	const fleet = "# director brief \u2014 fleet"
	for _, mode := range []string{"wo2", "zero"} {
		t.Run("not a pre-v1.24 build, mode "+mode, func(t *testing.T) {
			code, out := legacyRunStubs(t, hubWithNoLog(t), []string{"--mode", mode},
				stubBinary("# director brief \u2014 all projects", "old"), stubBinary("# director brief \u2014 all projects", "new"))
			if code != 1 {
				t.Errorf("exit = %d, want 1\n%s", code, out)
			}
			for _, want := range []string{"legacy.sh: the old binary ", "is not a pre-v1.24 build", "'# director brief \u2014 all projects'", "not '" + fleet + "'"} {
				if !strings.Contains(out, want) {
					t.Errorf("the refusal lacks %q:\n%s", want, out)
				}
			}
			if strings.Contains(out, "ZERO diffs") || strings.Contains(out, "\nnew: ") {
				t.Errorf("the replay went on after refusing the old binary:\n%s", out)
			}
		})
	}

	// The control: the same stubs with the pre-v1.24 header pass the check, and the
	// replay goes on to the new pass. (In mode zero they are identical in output,
	// so it ends with no difference.)
	t.Run("a pre-v1.24 build passes the check", func(t *testing.T) {
		code, out := legacyRunStubs(t, hubWithNoLog(t), []string{"--mode", "zero"},
			stubBinary(fleet, "old"), stubBinary(fleet, "new"))
		if strings.Contains(out, "is not a pre-v1.24 build") {
			t.Errorf("a binary printing the pre-v1.24 header was refused:\n%s", out)
		}
		if code != 0 || !strings.Contains(out, "legacy replay: ZERO diffs") {
			t.Errorf("exit = %d, want 0 and ZERO diffs\n%s", code, out)
		}
	})
}

// TestLegacyBinariesUnderTestDoNotReadTheIdsFile: the show loop reads the ids of a
// project's handoffs from a file on its stdin, and runs the binary inside it. A
// binary that reads stdin (the stubs drain it) must find /dev/null there, not the
// rest of that file: otherwise only the first handoff is shown and the replay
// stops on its coverage check.
func TestLegacyBinariesUnderTestDoNotReadTheIdsFile(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("legacy.sh is a bash script")
	}
	hub := t.TempDir()
	project := filepath.Join(hub, "projects", "p")
	if err := os.MkdirAll(project, 0o755); err != nil {
		t.Fatal(err)
	}
	// Two handoff lines, so a drained ids file leaves one show uncompared.
	var log strings.Builder
	for _, id := range []string{"01KZ3QXFG027H6P3AMKDQG6STT", "01KZ3QXFG027H6P3AMKDQG6STV"} {
		log.WriteString(`{"id":"` + id + `","schema_version":1,"type":"handoff","workstream":"w","area":"x","body":"b"}` + "\n")
	}
	if err := os.WriteFile(filepath.Join(project, "log.ndjson"), []byte(log.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	const fleet = "# director brief \u2014 fleet"
	code, out := legacyRunStubs(t, hub, []string{"--mode", "zero"}, stubBinary(fleet, "old"), stubBinary(fleet, "new"))
	if code != 0 || !strings.Contains(out, "2 handoffs shown") || !strings.Contains(out, "legacy replay: ZERO diffs") {
		t.Errorf("exit = %d, want 0, both handoffs shown and ZERO diffs\n%s", code, out)
	}
}
