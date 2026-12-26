package install

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// complete_conclude_test.go pins the one place an agent is told HOW to conclude
// a finished workstream, and the sentences that keep the close-out from
// touching what belongs to another session. `director emit` refuses a handoff
// ULID in a note's --refs (concluding is the explicit --conclude), so a
// /director:complete that still taught `--refs <handoff-ulid>` would fail on
// every harness at the exact close-out step. The embedded complete.md is the
// single source for the Claude Code command and the Codex, OpenCode, Copilot and
// Antigravity copies; these tests check the source and what each harness actually installs
// from it.

const (
	concludeTemplate = "--conclude <those live ULIDs>"
	staleRefsHandoff = "--refs <handoff"
)

// completeProtections are the five sentences of the close-out (spec 6.5, "The
// pinned sentences") that close the ways it could retire or resolve what
// belongs to another session. The ceremony is prose a model follows, so a test
// can only pin that they survive into every installed copy. None contains a
// command name, so the per-harness command rewrite leaves them intact.
var completeProtections = map[string]string{
	"the multi-workstream stop":      "If that is more than one workstream, or none, STOP and ask me which workstream to close.",
	"the never-fall-back rule":       "Never fall back to this checkout's default on your own",
	"the own-items triage rule":      "triage only the items THIS session emitted or knows it finished",
	"the wait for confirmation":      "WAIT for me to confirm which to conclude",
	"the never-conclude-unseen rule": "Never put a ULID in `--conclude` that I have not seen.",
}

// eachCompleteCopy runs fn on the embedded complete.md and then, in one subtest
// per harness, on the copy that harness installs from it.
func eachCompleteCopy(t *testing.T, fn func(t *testing.T, what, text string)) {
	t.Helper()
	src, err := commandsFS.ReadFile("commands/complete.md")
	if err != nil {
		t.Fatalf("read embedded complete.md: %v", err)
	}
	fn(t, "embedded complete.md", string(src))

	cases := []struct {
		name    string
		install func() error
		path    func() string // where this harness installs the complete command
	}{
		{
			name:    "claude",
			install: func() error { return Install(os.Getenv(settingsPathEnv)) },
			path:    func() string { return filepath.Join(os.Getenv(commandsDirEnv), "complete.md") },
		},
		{
			name:    "codex",
			install: func() error { return InstallCodex(os.Getenv(codexHooksPathEnv)) },
			path:    func() string { return filepath.Join(os.Getenv(codexSkillsDirEnv), "director-complete", "SKILL.md") },
		},
		{
			name:    "opencode",
			install: func() error { return InstallOpenCode(os.Getenv(opencodePluginPathEnv)) },
			path:    func() string { return filepath.Join(os.Getenv(opencodeCommandsDirEnv), "director-complete.md") },
		},
		{
			name:    "copilot",
			install: func() error { return InstallCopilot(os.Getenv(copilotHooksPathEnv)) },
			path:    func() string { return filepath.Join(os.Getenv(codexSkillsDirEnv), "director-complete", "SKILL.md") },
		},
		{
			name:    "antigravity",
			install: func() error { return InstallAntigravity(os.Getenv(antigravityHooksPathEnv)) },
			path: func() string {
				return filepath.Join(filepath.Dir(os.Getenv(antigravityHooksPathEnv)), "skills", "complete", "SKILL.md")
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			writeFixture(t, "")
			if err := tc.install(); err != nil {
				t.Fatalf("install: %v", err)
			}
			b, err := os.ReadFile(tc.path())
			if err != nil {
				t.Fatalf("installed complete command missing: %v", err)
			}
			fn(t, tc.name+" complete command", string(b))
		})
	}
}

func TestCompleteCommandTeachesConclude(t *testing.T) {
	eachCompleteCopy(t, func(t *testing.T, what, text string) {
		if !strings.Contains(text, concludeTemplate) {
			t.Errorf("%s no longer shows the %q emit template", what, concludeTemplate)
		}
		if strings.Contains(text, staleRefsHandoff) {
			t.Errorf("%s still teaches %q, which `director emit` now refuses on a note", what, staleRefsHandoff)
		}
	})
}

// TestCompleteCommandProtectsOtherSessions is case A4: the embedded complete.md
// and the copy each of the five harnesses installs carry the five pinned
// sentences. The command-level half of the protections is C7 (exact
// conclusion, and the refused retry).
func TestCompleteCommandProtectsOtherSessions(t *testing.T) {
	eachCompleteCopy(t, func(t *testing.T, what, text string) {
		for rule, want := range completeProtections {
			if !strings.Contains(text, want) {
				t.Errorf("%s lost %s; missing %q", what, rule, want)
			}
		}
	})
}
