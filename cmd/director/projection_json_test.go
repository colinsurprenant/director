package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/colinsurprenant/director/internal/event"
	"github.com/colinsurprenant/director/internal/render"
)

func TestRunRenderJSONVerify(t *testing.T) {
	hub := t.TempDir()
	t.Setenv("DIRECTOR_HUB", hub)
	store := event.NewStore(hub, "widget")
	body := strings.Repeat("uncapped machine-readable rationale ", 40)
	ev := event.Event{
		ID: mintID(t), SchemaVersion: event.SchemaV1, Type: event.KindDecision,
		Workstream: "widget-main", Refs: []string{}, TS: "2026-09-14T12:00:00Z", Body: body,
	}
	if err := store.Append(ev); err != nil {
		t.Fatal(err)
	}

	var code int
	stdout, stderr := captureStreams(t, func() {
		code = runRender([]string{"--project", "widget", "--json", "--verify"})
	})
	if code != 0 || stderr != "" {
		t.Fatalf("render --json --verify exit = %d stderr = %q", code, stderr)
	}
	var got render.JSONProjection
	if err := json.Unmarshal([]byte(stdout), &got); err != nil {
		t.Fatalf("parse render JSON: %v\n%s", err, stdout)
	}
	if len(got.Decisions) != 1 || got.Decisions[0].Lifecycle != "active" {
		t.Fatalf("decisions = %+v, want one active decision", got.Decisions)
	}
	if got.Decisions[0].Event.Body != body {
		t.Error("render --json changed or truncated the event body")
	}

	stdout, stderr = captureStreams(t, func() {
		code = runRender([]string{"--project", "widget"})
	})
	if code != 0 || stderr != "" {
		t.Fatalf("default render exit = %d stderr = %q", code, stderr)
	}
	wantText := render.Digest(render.Fold([]event.Event{ev}), "widget")
	if stdout != wantText {
		t.Errorf("default render changed:\n--- want ---\n%s\n--- got ---\n%s", wantText, stdout)
	}
}

// A positional stops Go's flag parsing, so `render extra --json` used to print
// the text digest with exit 0 to a consumer that asked for JSON. It is a usage
// error, as it is for show.
func TestRunRenderRejectsPositionals(t *testing.T) {
	hub := t.TempDir()
	t.Setenv("DIRECTOR_HUB", hub)
	ev := event.Event{
		ID: mintID(t), SchemaVersion: event.SchemaV1, Type: event.KindDecision,
		Workstream: "widget-main", Body: "a decision the digest would print",
	}
	if err := event.NewStore(hub, "widget").Append(ev); err != nil {
		t.Fatal(err)
	}

	for _, args := range [][]string{
		{"--project", "widget", "extra", "--json"},
		{"--project", "widget", "--json", "extra"},
		{"--project", "widget", "extra"},
	} {
		var code int
		stdout, stderr := captureStreams(t, func() { code = runRender(args) })
		if code != 2 {
			t.Errorf("render %v exit = %d, want 2", args, code)
		}
		if stdout != "" || !strings.HasPrefix(stderr, "usage: director render") {
			t.Errorf("render %v stdout = %q stderr = %q, want a usage line only", args, stdout, stderr)
		}
	}
}

// A positional stops Go's flag parsing, so `brief my-repo-key` and
// `status x --project k` used to print the whole-hub brief with exit 0. They are
// usage errors, as for render, and print nothing.
func TestRunBriefRejectsPositionals(t *testing.T) {
	hub := t.TempDir()
	t.Setenv("DIRECTOR_HUB", hub)
	ev := event.Event{
		ID: mintID(t), SchemaVersion: event.SchemaV1, Type: event.KindDecision,
		Workstream: "widget-main", Body: "a decision the brief would print",
	}
	if err := event.NewStore(hub, "widget").Append(ev); err != nil {
		t.Fatal(err)
	}

	for _, args := range [][]string{
		{"brief", "my-repo-key"},
		{"brief", "--project", "widget", "extra"},
		{"brief", "extra", "--project", "widget"},
		{"status", "x", "--project", "k"},
	} {
		var code int
		stdout, stderr := captureStreams(t, func() { code = run(args) })
		if code != 2 {
			t.Errorf("%v exit = %d, want 2", args, code)
		}
		if stdout != "" || !strings.HasSuffix(stderr, "usage: director brief [--project <repo-key>]\n") {
			t.Errorf("%v stdout = %q stderr = %q, want the brief usage line and no output", args, stdout, stderr)
		}
	}
}

// The render package's brief errors carry no "brief: " prefix of their own: the
// command adds the one, so a failure reads "brief: read log for widget: ...", not
// "brief: brief: read log for widget: ...".
func TestRunBriefErrorsCarryOnePrefix(t *testing.T) {
	t.Run("a log that cannot be read", func(t *testing.T) {
		hub := t.TempDir()
		t.Setenv("DIRECTOR_HUB", hub)
		writeLogText(t, hub, "widget", `{"id":"x","body":"`+strings.Repeat("a", 1<<20)+`"}`+"\n")
		for _, args := range [][]string{{"brief", "--project", "widget"}, {"brief"}} {
			var code int
			stdout, stderr := captureStreams(t, func() { code = run(args) })
			if code != 1 || stdout != "" || !strings.HasPrefix(stderr, "brief: read log for widget: ") || strings.Contains(stderr, "brief: brief") {
				t.Errorf("%v: exit %d stdout %q stderr %q, want exit 1 and one 'brief: read log for widget: ' prefix", args, code, stdout, stderr)
			}
		}
	})
	t.Run("a projects directory that cannot be listed", func(t *testing.T) {
		hub := t.TempDir()
		t.Setenv("DIRECTOR_HUB", hub)
		if err := os.WriteFile(filepath.Join(hub, "projects"), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
		var code int
		stdout, stderr := captureStreams(t, func() { code = run([]string{"brief"}) })
		if code != 1 || stdout != "" || !strings.HasPrefix(stderr, "brief: read projects dir: ") || strings.Contains(stderr, "brief: brief") {
			t.Errorf("exit %d stdout %q stderr %q, want exit 1 and one 'brief: read projects dir: ' prefix", code, stdout, stderr)
		}
	})
}
