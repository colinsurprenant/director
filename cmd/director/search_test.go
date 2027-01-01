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

func searchIDs(t *testing.T, args ...string) []string {
	t.Helper()
	var code int
	stdout, stderr := captureStreams(t, func() { code = run(append([]string{"search", "--json", "--project", "widget"}, args...)) })
	if code != 0 || stderr != "" {
		t.Fatalf("search %v: exit %d, stderr %q", args, code, stderr)
	}
	var got render.JSONSearch
	if err := json.Unmarshal([]byte(stdout), &got); err != nil {
		t.Fatalf("search %v: %v\n%s", args, err, stdout)
	}
	ids := make([]string, len(got.Hits))
	for i, h := range got.Hits {
		ids[i] = h.Record.Event.ID
	}
	return ids
}

func TestSearchExitCodes(t *testing.T) {
	hub := t.TempDir()
	t.Setenv("DIRECTOR_HUB", hub)
	lifecycleLog(t, hub)

	tests := []struct {
		name string
		args []string
		want int
	}{
		{"hits", []string{"decision"}, 0},
		{"no hits is an answer", []string{"nowhere"}, 0},
		{"a filter alone", []string{"--kind", "note"}, 0},
		{"live alone", []string{"--live"}, 0},
		{"nothing to go on", nil, 2},
		{"a blank word", []string{" "}, 2},
		{"empty word with filter", []string{"--kind", "note", ""}, 2},
		{"blank among words", []string{"decision", " \t "}, 2},
		{"unknown kind", []string{"--kind", "decisions", "x"}, 2},
		{"empty area", []string{"--area", "", "x"}, 2},
		{"empty project", []string{"--project", "", "x"}, 2},
		{"limit below one", []string{"--limit", "0", "x"}, 2},
		{"unknown flag", []string{"--since", "x"}, 2},
		{"flag for a value", []string{"--area", "--live", "x"}, 2},
		{"flag for a value after a word", []string{"x", "--area", "--live"}, 2},
		{"traversal project", []string{"--project", "../../tmp/evil", "x"}, 2},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var code int
			stdout, stderr := captureStreams(t, func() {
				code = run(append([]string{"search", "--project", "widget"}, tt.args...))
			})
			if code != tt.want {
				t.Errorf("exit = %d, want %d (stderr %q)", code, tt.want, stderr)
			}
			if (stdout == "") != (code != 0) || (stderr == "") != (code == 0) {
				t.Errorf("exit %d with stdout %q and stderr %q", code, stdout, stderr)
			}
		})
	}
}

// Zero hits from an empty log says so: a project with nothing recorded must not
// read as "nothing is recorded about this".
func TestSearchEmptyLog(t *testing.T) {
	hub := t.TempDir()
	t.Setenv("DIRECTOR_HUB", hub)
	if err := os.MkdirAll(filepath.Join(hub, "projects", "widget"), 0o755); err != nil {
		t.Fatal(err)
	}
	var code int
	stdout, stderr := captureStreams(t, func() { code = run([]string{"search", "--project", "widget", "word"}) })
	if code != 0 || stdout != "terms: word 0\n0 hits\n" || !strings.Contains(stderr, "widget has no recorded events") {
		t.Errorf("exit %d stdout %q stderr %q", code, stdout, stderr)
	}
}

func TestSearchUnplaceableEventFailsJSON(t *testing.T) {
	hub := t.TempDir()
	t.Setenv("DIRECTOR_HUB", hub)
	writeRawLog(t, hub, "widget", event.Event{ID: mintID(t), Type: event.Kind("blocker"), Workstream: "w", Body: "stuck"})

	var code int
	stdout, stderr := captureStreams(t, func() { code = run([]string{"search", "--project", "widget", "--json", "stuck"}) })
	if code != 1 || stdout != "" || stderr == "" {
		t.Errorf("JSON over an event the fold cannot place: exit %d stdout %q stderr %q, want 1, empty, a reason", code, stdout, stderr)
	}
}

// Flags count wherever they stand, and a word may start with a dash after --.
func TestSearchFlagsAnywhere(t *testing.T) {
	hub := t.TempDir()
	t.Setenv("DIRECTOR_HUB", hub)
	ids := lifecycleLog(t, hub)
	store := event.NewStore(hub, "widget")
	dashed := event.Event{ID: mintID(t), SchemaVersion: event.SchemaV2, Type: event.KindNote, Workstream: "w", Body: "pass --live to hide them"}
	if err := store.Append(dashed); err != nil {
		t.Fatal(err)
	}

	for _, args := range [][]string{
		{"--area", "hooks", "decision"},
		{"decision", "--area", "hooks"},
		{"decision", "--area=hooks", "active"},
		{"active decision", "--kind", "note", "--kind", "decision", "--area", "hooks"},
	} {
		if got := searchIDs(t, args...); len(got) != 1 || got[0] != ids.decActive {
			t.Errorf("search %v = %v, want only %s", args, got, ids.decActive)
		}
	}
	if got := searchIDs(t, "--", "--live"); len(got) != 1 || got[0] != dashed.ID {
		t.Errorf("search -- --live = %v, want only %s", got, dashed.ID)
	}
}

func TestSearchUsageOnRequest(t *testing.T) {
	_, stderr := captureStreams(t, func() { run([]string{"search", "-h"}) })
	if !strings.Contains(stderr, "usage: director search") {
		t.Errorf("search -h printed %q", stderr)
	}
}

func TestShowPrefix(t *testing.T) {
	hub := t.TempDir()
	t.Setenv("DIRECTOR_HUB", hub)
	var events []event.Event
	for _, id := range []string{"01K0AAAAAA0000000000000001", "01K0AAAAAA0000000000000002", "01K0BBBBBB0000000000000001"} {
		events = append(events, event.Event{ID: id, SchemaVersion: event.SchemaV2, Type: event.KindNote, Workstream: "w", TS: lifecycleTS, Body: "body of " + id})
	}
	writeRawLog(t, hub, "widget", events...)
	show := func(args ...string) (code int, stdout, stderr string) {
		stdout, stderr = captureStreams(t, func() { code = run(append([]string{"show", "--project", "widget"}, args...)) })
		return code, stdout, stderr
	}

	_, whole, _ := show(events[2].ID)
	for _, prefix := range []string{"01K0BB", "01k0bbbbbb", events[2].ID[:25]} {
		if code, stdout, stderr := show(prefix); code != 0 || stdout != whole || stderr != "" {
			t.Errorf("show %s: exit %d stdout %q stderr %q, want what the whole id prints", prefix, code, stdout, stderr)
		}
	}

	wantList := "show: 01K0AA matches 2 events in widget, newest first:\n" +
		"  01K0AAAAAA0000000000000002 note (2026-07-04) body of 01K0AAAAAA0000000000000002\n" +
		"  01K0AAAAAA0000000000000001 note (2026-07-04) body of 01K0AAAAAA0000000000000001\n"
	for _, args := range [][]string{{"01k0aa"}, {"--json", "01K0AA"}} {
		if code, stdout, stderr := show(args...); code != 1 || stdout != "" || stderr != wantList {
			t.Errorf("show %v: exit %d stdout %q stderr %q, want 1, empty and\n%s", args, code, stdout, stderr, wantList)
		}
	}
	if code, stdout, stderr := show("01K0CC"); code != 1 || stdout != "" || !strings.Contains(stderr, "no event 01K0CC in widget") {
		t.Errorf("absent prefix: exit %d stdout %q stderr %q", code, stdout, stderr)
	}
	for _, bad := range []string{"01K0A", "01K0AI", "merge-adapter"} {
		if code, stdout, _ := show(bad); code != 2 || stdout != "" {
			t.Errorf("show %s: exit %d stdout %q, want a usage error", bad, code, stdout)
		}
	}
}

// resolve still wants a whole id, even when the prefix names one open item: a
// near miss there would close the wrong one.
func TestResolveRefusesPrefix(t *testing.T) {
	repo := t.TempDir()
	gitInitRepo(t, repo)
	t.Chdir(repo)
	t.Setenv("DIRECTOR_HUB", t.TempDir())
	hub, ws, err := resolveContext()
	if err != nil {
		t.Fatal(err)
	}
	store := event.NewStore(hub, ws.RepoKey)
	item := event.Event{ID: mintID(t), SchemaVersion: event.SchemaV2, Type: event.KindOpenItem, Status: event.StatusOpen, Workstream: "w", Body: "loop"}
	if err := store.Append(item); err != nil {
		t.Fatal(err)
	}

	var code int
	_, stderr := captureStreams(t, func() { code = run([]string{"resolve", item.ID[:12], "shipped"}) })
	if code == 0 || stderr == "" {
		t.Errorf("resolve of a prefix: exit %d, stderr %q, want a refusal", code, stderr)
	}
	if events, err := store.ReadAll(); err != nil || len(events) != 1 {
		t.Errorf("the log holds %d events after a refused resolve (err %v), want 1", len(events), err)
	}
}
