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
