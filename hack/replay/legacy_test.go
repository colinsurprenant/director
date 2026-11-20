// Package replay holds the tests of the replay scripts in this directory. The
// scripts themselves are shell; their helpers are the commands in the
// subdirectories.
package replay

import (
	"errors"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"testing"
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
		"--mode zero fails on any byte difference",
		"--mode wo2 fails on a different set of files",
		"A REUSED id never fails the replay by itself.",
	} {
		if !strings.Contains(header, want) {
			t.Errorf("the header of legacy.sh does not contain %q", want)
		}
	}
}
