package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/colinsurprenant/director/internal/event"
	"github.com/colinsurprenant/director/internal/render"
)

// TestC17aNewerSchemaCountedFromTempHubLog is C17(a) at the CLI's own seam: a
// project log on a temp hub holds schema-3 lines, one of each kind (written raw,
// because the writer refuses a version it does not know), and the projection
// that render, show and brief all build from it counts them. The target, the
// store and the fold are the ones runRender uses (projectTarget, event.NewStore
// ReadAll, render.Fold). The digest line and the JSON field that surface the
// count are TestC17bRenderSurfacesNewerSchema's (readverbs_test.go), so this
// asserts at the projection level, and that the CLI still reads the log whole.
func TestC17aNewerSchemaCountedFromTempHubLog(t *testing.T) {
	hub := t.TempDir()
	t.Setenv("DIRECTOR_HUB", hub)
	const project = "widget"
	older := event.Event{ID: mintID(t), SchemaVersion: event.SchemaV1, Type: event.KindHandoff, Workstream: "widget-main", Body: "an ordinary schema-1 position"}
	newer := []event.Event{
		{ID: mintID(t), SchemaVersion: 3, Type: event.KindDecision, Workstream: "widget-main", Body: "decision from a newer binary"},
		{ID: mintID(t), SchemaVersion: 3, Type: event.KindOpenItem, Status: event.StatusOpen, Workstream: "widget-main", Body: "open-item from a newer binary"},
		{ID: mintID(t), SchemaVersion: 3, Type: event.KindHandoff, Workstream: "widget-main", Body: "handoff from a newer binary"},
		{ID: mintID(t), SchemaVersion: 3, Type: event.KindNote, Workstream: "widget-main", Body: "note from a newer binary"},
	}
	writeRawLog(t, hub, project, append([]event.Event{older}, newer...)...)

	gotHub, gotKey, err := projectTarget(project)
	if err != nil {
		t.Fatalf("projectTarget: %v", err)
	}
	events, err := event.NewStore(gotHub, gotKey).ReadAll()
	if err != nil {
		t.Fatalf("ReadAll over a log with schema-3 lines: %v", err)
	}
	if len(events) != 5 {
		t.Fatalf("read %d events, want all 5 (reads never validate)", len(events))
	}
	proj := render.Fold(events)
	if proj.NewerSchema != 4 {
		t.Fatalf("NewerSchema = %d, want 4 (one schema-3 event of each kind)", proj.NewerSchema)
	}
	// Newer events fold by the era-2 rules: the schema-1 handoff is not swept by
	// the newer ref-less handoff, so both are resume points.
	if len(proj.Decisions) != 1 || len(proj.OpenItems) != 1 || len(proj.Notes) != 1 || len(proj.Handoffs) != 2 {
		t.Errorf("decisions %d, open-items %d, notes %d, handoffs %d; want 1, 1, 1, 2",
			len(proj.Decisions), len(proj.OpenItems), len(proj.Notes), len(proj.Handoffs))
	}
	if got := len(proj.ResumeHandoffs["widget-main"]); got != 2 {
		t.Errorf("resume stack holds %d positions, want 2", got)
	}

	// The same log with the stamps lowered counts none: the count is the version,
	// not the shape of the events.
	var lowered []event.Event
	for _, ev := range events {
		ev.SchemaVersion = event.SchemaV1
		lowered = append(lowered, ev)
	}
	if got := render.Fold(lowered).NewerSchema; got != 0 {
		t.Errorf("NewerSchema over the same events stamped schema 1 = %d, want 0", got)
	}

	// The CLI reads the log whole: render exits 0 with nothing on stderr and its
	// manifest counts all five lines.
	var code int
	stdout, stderr := captureStreams(t, func() { code = runRender([]string{"--project", project}) })
	if code != 0 || stderr != "" || stdout == "" {
		t.Fatalf("render over a schema-3 log: exit %d stderr %q stdout %d bytes", code, stderr, len(stdout))
	}
	raw, err := os.ReadFile(filepath.Join(hub, "health", "render-manifest."+project+".json"))
	if err != nil {
		t.Fatalf("manifest: %v", err)
	}
	var manifest render.Manifest
	if err := json.Unmarshal(raw, &manifest); err != nil {
		t.Fatalf("parse manifest: %v", err)
	}
	if manifest.Events != 5 || manifest.Handoffs != 2 {
		t.Errorf("manifest events %d handoffs %d, want 5 and 2", manifest.Events, manifest.Handoffs)
	}
}
