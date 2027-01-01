package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/colinsurprenant/director/internal/event"
)

// TestEmptyProjectIsRefused: `--project "$P"` with P unset must not answer for this
// checkout (show, render) or for every project (brief) as if that were the one asked
// about.
func TestEmptyProjectIsRefused(t *testing.T) {
	r := newRORepo(t)
	item := roID(t, 1)
	r.seed(t, roOpen(item, r.ws.ID, "an item on the default"))
	for _, args := range [][]string{
		{"show", "--project", "", item},
		{"show", "--project=", item},
		{"render", "--project", ""},
		{"brief", "--project", ""},
	} {
		stdout, stderr, code := runCLI(t, args...)
		if want := args[0] + ": empty project key\n"; code != 2 || stdout != "" || stderr != want {
			t.Errorf("%q: exit %d stdout %q stderr %q, want exit 2 and %q", args, code, stdout, stderr, want)
		}
	}
	if stdout, stderr, code := runCLI(t, "show", item); code != 0 || !strings.Contains(stdout, "an item on the default") {
		t.Errorf("show without --project: exit %d stdout %q stderr %q", code, stdout, stderr)
	}
}

// TestHelpSaysWhatTheVerbDoes: -h prints the usage line and more than the flag names.
func TestHelpSaysWhatTheVerbDoes(t *testing.T) {
	for verb, want := range map[string][]string{
		"adopt":   {"usage: director adopt [<dir>]", "CHARTER"},
		"doctor":  {"usage: director doctor", "Exits 1"},
		"show":    {"<ulid or unique prefix>", "first 6 or more characters", "--json"},
		"promote": {"usage: director promote <ulid>... --to <doc>", "leave the digest"},
		"search":  {"usage: director search", "--live ", "--limit "},
	} {
		for _, h := range []string{"-h", "--help"} {
			_, stderr, code := runCLI(t, verb, h)
			if code != 2 {
				t.Errorf("%s %s: exit %d, want 2", verb, h, code)
			}
			for _, w := range want {
				if !strings.Contains(stderr, w) {
					t.Errorf("%s %s lacks %q:\n%s", verb, h, w, stderr)
				}
			}
			if strings.Contains(stderr, "unknown flag") {
				t.Errorf("%s %s is taken for a mistake:\n%s", verb, h, stderr)
			}
		}
	}
}

// TestPromoteErrorHasOnePrefix: the event package's errors already name the verb.
func TestPromoteErrorHasOnePrefix(t *testing.T) {
	r := newRORepo(t)
	item := roID(t, 1)
	r.seed(t, roOpen(item, r.ws.ID, "not a decision"))
	for _, target := range []string{item, roID(t, 2), "not-a-ulid"} {
		_, stderr, code := runCLI(t, "promote", target, "--to", "docs/x.md")
		if code != 2 || !strings.HasPrefix(stderr, "promote: ") || strings.Count(stderr, "promote: ") != 1 {
			t.Errorf("promote %s: exit %d stderr %q, want exit 2 and one prefix", target, code, stderr)
		}
	}
}

// TestHeaderFieldsFromTheLogAreFlattened: reads validate nothing, so a line another
// tool wrote can hold a terminal escape in any field. show's header lines and the
// refusal of emit's --conclude must not pass it on.
func TestHeaderFieldsFromTheLogAreFlattened(t *testing.T) {
	r := newRORepo(t)
	alien := roID(t, 1)
	r.seed(t, roOpen(roID(t, 2), r.ws.ID, "an ordinary item"))
	appendRawLines(t, mustMarshal(t, event.Event{ID: alien, SchemaVersion: event.SchemaV1, Type: "odd\x1b[2J", Status: "s\x1b[2J", Risk: "r\x1b[2J", TS: "t\x1b[2J", PromotedTo: "p\x1b[2J", Workstream: r.ws.ID, Body: "x"}))
	for _, args := range [][]string{
		{"show", alien},
		{"emit", "--type", "note", "--conclude", alien, "n"},
	} {
		stdout, stderr, _ := runCLI(t, args...)
		if out := stdout + stderr; strings.Contains(out, "\x1b") || !strings.Contains(out, "odd [2J") {
			t.Errorf("%q printed %q, want the kind flattened", args, out)
		}
	}
	stdout, _, _ := runCLI(t, "show", alien)
	for _, want := range []string{"[status:s [2J]", "[risk:r [2J]", "ts: t [2J\n", "promoted_to: p [2J\n"} {
		if !strings.Contains(stdout, want) {
			t.Errorf("show lacks %q:\n%s", want, stdout)
		}
	}
}

// TestAdoptRefusesAnEmptyDirectory: `adopt "$D"` with D unset must not register the
// current directory.
func TestAdoptRefusesAnEmptyDirectory(t *testing.T) {
	r := newRORepo(t)
	stdout, stderr, code := runCLI(t, "adopt", "")
	if code != 2 || stdout != "" || !strings.HasPrefix(stderr, "adopt: empty directory name") {
		t.Errorf("exit %d stdout %q stderr %q, want a refusal", code, stdout, stderr)
	}
	if _, err := os.Stat(filepath.Join(r.hub, "projects")); !os.IsNotExist(err) {
		t.Errorf("the refusal left a project in the hub: %v", err)
	}
}

// TestUnknownProjectIsRefused: a --project key no project has, a typo for example, is
// an error and not an empty project, and nothing is written for it. A project that is
// there but empty is no error, whatever it lacks.
func TestUnknownProjectIsRefused(t *testing.T) {
	hub := t.TempDir()
	t.Setenv("DIRECTOR_HUB", hub)
	writeRawLog(t, hub, "widget", event.Event{ID: mintID(t), SchemaVersion: event.SchemaV1, Type: event.KindNote, Workstream: "w", Body: "a word"})
	if err := os.MkdirAll(filepath.Join(hub, "projects", "fresh"), 0o755); err != nil {
		t.Fatal(err)
	}
	verbs := [][]string{
		{"render"}, {"render", "--json"}, {"render", "--verify"}, {"brief"},
		{"search", "word"}, {"search", "--json", "word"}, {"show", mintID(t)},
	}
	for _, verb := range verbs {
		args := append(append([]string{}, verb[0], "--project", "widgte"), verb[1:]...)
		stdout, stderr, code := runCLI(t, args...)
		if code != 1 || stdout != "" || !strings.HasPrefix(stderr, verb[0]+": no project widgte in ") || strings.Count(stderr, "\n") != 1 {
			t.Errorf("%v: exit %d stdout %q stderr %q, want exit 1 and one line that says there is no such project", args, code, stdout, stderr)
		}
	}
	for _, left := range []string{"health", filepath.Join("projects", "widgte")} {
		if _, err := os.Lstat(filepath.Join(hub, left)); !os.IsNotExist(err) {
			t.Errorf("%s exists after the refusals (%v), want nothing written", left, err)
		}
	}
	for _, verb := range verbs[:len(verbs)-1] { // show has no event to print there
		args := append(append([]string{}, verb[0], "--project", "fresh"), verb[1:]...)
		if _, stderr, code := runCLI(t, args...); code != 0 {
			t.Errorf("%v: exit %d stderr %q, want 0 for a project with no log", args, code, stderr)
		}
	}
}

// TestUnknownProjectIsNotABrokenOne: a project folder that is a link to nothing is
// reported as what it is, not as a key nobody has.
func TestUnknownProjectIsNotABrokenOne(t *testing.T) {
	hub := t.TempDir()
	t.Setenv("DIRECTOR_HUB", hub)
	if err := os.MkdirAll(filepath.Join(hub, "projects"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(hub, "gone"), filepath.Join(hub, "projects", "widget")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	for _, args := range [][]string{{"render", "--project", "widget"}, {"brief", "--project", "widget"}, {"search", "--project", "widget", "word"}} {
		if _, stderr, code := runCLI(t, args...); code != 1 || strings.Contains(stderr, "no project") || stderr == "" {
			t.Errorf("%v: exit %d stderr %q, want exit 1 and the read error", args, code, stderr)
		}
	}
}

// TestRenderInARepoNotAdoptedYet: without --project the key is this checkout's own, so
// a project with no folder yet is a fresh one and not a typo.
func TestRenderInARepoNotAdoptedYet(t *testing.T) {
	r := newRORepo(t)
	if _, err := os.Lstat(filepath.Join(r.hub, "projects", r.ws.RepoKey)); !os.IsNotExist(err) {
		t.Fatalf("setup: the project folder is there already (%v)", err)
	}
	for _, args := range [][]string{{"render"}, {"render", "--json"}, {"search", "word"}} {
		if _, stderr, code := runCLI(t, args...); code != 0 {
			t.Errorf("%v: exit %d stderr %q, want 0", args, code, stderr)
		}
	}
}
