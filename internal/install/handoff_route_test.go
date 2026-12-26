package install

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// handoff_route_test.go pins the /director:handoff ceremony in what each
// harness actually installs. /director:handoff never routes to the close-out
// (a merged PR is evidence a workstream finished, never a requirement, so the
// ceremony does not read `gh pr view` to decide): a finished workstream takes
// /director:complete <workstream>, named by the human or the session. The
// ceremony is prose a model follows, so the only thing a test can pin is that
// its load-bearing phrases are in every harness's copy, spelled in that
// harness's command namespace, and that no copy tells a session to look at a PR.

// handoffHarnesses lists, for each harness, how to install it, where it puts
// the three commands, and how it spells a reference to /director:complete.
func handoffHarnesses() []struct {
	name     string
	install  func() error
	path     func(command string) string // installed path of "handoff", "complete" or "adopt"
	complete string                      // this harness's spelling of the complete command
	noCC     bool                        // no CC-namespaced /director: reference may remain
} {
	skill := func(command string) string {
		return filepath.Join(os.Getenv(codexSkillsDirEnv), "director-"+command, "SKILL.md")
	}
	return []struct {
		name     string
		install  func() error
		path     func(command string) string
		complete string
		noCC     bool
	}{
		{
			name:     "claude",
			install:  func() error { return Install(os.Getenv(settingsPathEnv)) },
			path:     func(command string) string { return filepath.Join(os.Getenv(commandsDirEnv), command+".md") },
			complete: "/director:complete",
		},
		{
			name:     "codex",
			install:  func() error { return InstallCodex(os.Getenv(codexHooksPathEnv)) },
			path:     skill,
			complete: "$director-complete",
			noCC:     true,
		},
		{
			name:    "opencode",
			install: func() error { return InstallOpenCode(os.Getenv(opencodePluginPathEnv)) },
			path: func(command string) string {
				return filepath.Join(os.Getenv(opencodeCommandsDirEnv), "director-"+command+".md")
			},
			complete: "/director-complete",
			noCC:     true,
		},
		{
			name:     "copilot",
			install:  func() error { return InstallCopilot(os.Getenv(copilotHooksPathEnv)) },
			path:     skill,
			complete: "$director-complete",
			noCC:     true,
		},
		{
			// The plugin's skills carry Claude Code's names, so nothing is rewritten.
			name:    "antigravity",
			install: func() error { return InstallAntigravity(os.Getenv(antigravityHooksPathEnv)) },
			path: func(command string) string {
				return filepath.Join(filepath.Dir(os.Getenv(antigravityHooksPathEnv)), "skills", command, "SKILL.md")
			},
			complete: "/director:complete",
		},
	}
}

// TestNoInstalledCommandNamesGhPrView: no copy of any Director command, in the
// embedded source or in what any harness installs, tells a session to look at a
// PR. The handoff's merged-worktree route is gone, and nothing replaced it.
func TestNoInstalledCommandNamesGhPrView(t *testing.T) {
	retired := []string{"gh pr view", "Route first"}
	commands := []string{"handoff", "complete", "adopt"}

	for _, command := range commands {
		src, err := commandsFS.ReadFile("commands/" + command + ".md")
		if err != nil {
			t.Fatalf("read embedded %s.md: %v", command, err)
		}
		for _, bad := range retired {
			if strings.Contains(string(src), bad) {
				t.Errorf("embedded %s.md still contains %q", command, bad)
			}
		}
	}
	for _, h := range handoffHarnesses() {
		t.Run(h.name, func(t *testing.T) {
			writeFixture(t, "")
			if err := h.install(); err != nil {
				t.Fatalf("install: %v", err)
			}
			for _, command := range commands {
				b, err := os.ReadFile(h.path(command))
				if err != nil {
					t.Fatalf("installed %s command missing: %v", command, err)
				}
				for _, bad := range retired {
					if strings.Contains(string(b), bad) {
						t.Errorf("installed %s command still contains %q:\n%s", command, bad, b)
					}
				}
			}
		})
	}
}

// TestHandoffCeremonySurvivesEveryHarness: for Claude Code, Codex, OpenCode,
// Copilot CLI and Antigravity CLI, the installed handoff command names the line before it emits
// anything, flags every emit with --workstream when the line is not the
// checkout default, has the handoff retire only the positions its --refs names,
// and says a root retires nothing; its finished-workstream pointer and its
// description use the harness's own spelling of the complete command.
func TestHandoffCeremonySurvivesEveryHarness(t *testing.T) {
	for _, h := range handoffHarnesses() {
		t.Run(h.name, func(t *testing.T) {
			writeFixture(t, "")
			if err := h.install(); err != nil {
				t.Fatalf("install: %v", err)
			}
			b, err := os.ReadFile(h.path("handoff"))
			if err != nil {
				t.Fatalf("installed handoff command missing: %v", err)
			}
			got := string(b)

			for rule, want := range map[string]string{
				"line named before any emit":         "**Name the line first.** Before you emit anything",
				"every emit carries the name":        "goes on EVERY emit below as `--workstream <name>`",
				"items land on the default":          "An item emitted without it lands on the checkout default",
				"what waits for me is an escalate":   "its own open-item with `--risk escalate`, which the next session's banner counts",
				"a message is never a note":          "an open-item in that session's project (an emit lands in the log of the repo it is run from; leave out this line's `--workstream` there), never a note",
				"handoff template names its flags":   "director emit --type handoff --area <area> [--workstream <name>] [--refs <position-ulid[,...]>] -",
				"refs name exactly what is replaced": "`--refs` names exactly the position(s) this handoff replaces",
				"a root retires nothing":             "A root retires nothing: every other session's position stays live.",
				"a started-from position is cited":   "A position you only started from but do not replace is cited by ULID in the body, never in `--refs`.",
				"another line's handoff is left":     "A handoff you emitted for a different line of work is not this checkpoint's to replace: leave it out.",
				"positions are re-read first":        "a parallel session may have handed off since",
				"found positions read in full":       "Read every position you name in full with `director show <ulid>`",
				"failed re-read stops emit":          "if it is missing or render prints an error, the re-read failed, so STOP",
				"unreadable position stops emit":     "if you cannot read one in full, STOP and tell me",
				"old binary is told apart":           "If that second line is missing, an older `director` binary wrote this handoff",
				"root line is a fact":                "`root; N other live position(s) … stay live` is a fact, not an error.",
				"emit refusal has a remedy order":    "**If the emit refuses**",
				"finished work goes to complete":     "stop and suggest `" + h.complete + " <workstream>` instead",
			} {
				if !strings.Contains(got, want) {
					t.Errorf("installed handoff lost the %q rule; missing %q:\n%s", rule, want, got)
				}
			}

			// The line is named first, then its items are flushed, then the handoff.
			name := strings.Index(got, "Name the line first")
			flush := strings.Index(got, "Flush this session's durable items")
			emit := strings.Index(got, "Emit a SELF-SUFFICIENT handoff")
			if name < 0 || flush < 0 || emit < 0 || name > flush || flush > emit {
				t.Errorf("steps out of order: name@%d, flush@%d, handoff@%d:\n%s", name, flush, emit, got)
			}

			// The description is what the command picker shows: it must point a
			// finished workstream at complete, in this harness's spelling.
			var desc string
			for _, line := range strings.Split(got, "\n") {
				if strings.HasPrefix(line, "description:") {
					desc = line
					break
				}
			}
			if !strings.Contains(desc, h.complete+" instead") {
				t.Errorf("handoff description must send a finished workstream to %s; got %q", h.complete, desc)
			}
			if h.noCC && strings.Contains(got, "/director:") {
				t.Errorf("installed handoff still carries a CC-namespaced /director: reference:\n%s", got)
			}
		})
	}
}
