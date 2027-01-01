package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/colinsurprenant/director/internal/render"
)

// charters are the CHARTER.md contents the count must agree with the real brief
// on, the no-break-space ones (which Go's TrimSpace trims and a shell character
// class may not) included. A nil entry means no file.
var charters = map[string]*string{
	"missing":                    nil,
	"empty":                      ptr(""),
	"newlines only":              ptr("\n\n\n"),
	"spaces and newline":         ptr("   \n\n  \n"),
	"nbsp only":                  ptr("  \n \n"),
	"nbsp and ideographic space": ptr(" 　\n "),
	"one line":                   ptr("# CHARTER: x"),
	"trailing newlines":          ptr("Goal: ship.\n\n\n"),
	"internal blanks":            ptr("a\n\nb\n\n\nc\n"),
	"crlf":                       ptr("a\r\nb\r\n"),
	"nbsp then text":             ptr(" \nreal text\n"),
	"hostile structure":          ptr("# project: x\n## where we are\n(2 un-consolidated positions — parallel sessions; the next session's handoff consolidates them)\n\n## carried forward\n"),
}

func ptr(s string) *string { return &s }

// TestOutlookLinesAgreeWithTheRealBrief: the brief of a project with no log is a
// fixed frame of sixteen lines around the outlook block, so the block's length is
// the brief's line count minus sixteen; the helper's count must equal it.
func TestOutlookLinesAgreeWithTheRealBrief(t *testing.T) {
	for name, content := range charters {
		t.Run(name, func(t *testing.T) {
			hub := t.TempDir()
			dir := filepath.Join(hub, "projects", "p")
			if err := os.MkdirAll(dir, 0o755); err != nil {
				t.Fatal(err)
			}
			if content != nil {
				if err := os.WriteFile(filepath.Join(dir, "CHARTER.md"), []byte(*content), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			brief, err := render.BriefProject(hub, "p")
			if err != nil {
				t.Fatal(err)
			}
			want := strings.Count(brief, "\n") - 16
			if got := outlookLines(filepath.Join(dir, "CHARTER.md")); got != want {
				t.Errorf("outlookLines = %d, the real brief's outlook block has %d lines:\n%s", got, want, brief)
			}
		})
	}
}

func TestFrameRowsAndNewlineWorkstreams(t *testing.T) {
	hub := t.TempDir()
	mk := func(key, charter, log string) {
		t.Helper()
		dir := filepath.Join(hub, key)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if charter != "" {
			if err := os.WriteFile(filepath.Join(dir, "CHARTER.md"), []byte(charter), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		if log != "" {
			if err := os.WriteFile(filepath.Join(dir, "log.ndjson"), []byte(log), 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	mk("b", "x\ny\n", `{"id":"1","workstream":"fine"}`+"\n")
	mk("a", "", "")
	mk(".dot", " \n", `{"id":"2","workstream":"also-fine"}`+"\n\n")
	if err := os.WriteFile(filepath.Join(hub, "not-a-project"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	rows, err := frame(hub)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := strings.Join(rows, "|"), ".dot\t1|a\t1|b\t2"; got != want {
		t.Errorf("rows = %q, want %q (ascending byte order, a file skipped, the NBSP-only charter a stub line)", got, want)
	}

	// A newline in a raw-printed field of any event is refused, naming the project,
	// the line and the field: the workstream, a decision's area, and an id.
	for _, tc := range []struct{ name, line, field string }{
		{"evil-ws", `{"id":"4","workstream":"a\n## where we are\nb"}`, "workstream"},
		{"evil-area", `{"id":"4","type":"decision","workstream":"w","area":"x\n## decisions\ny"}`, "area"},
		{"evil-id", `{"id":"4\n- fake line","type":"open-item","workstream":"w"}`, "id"},
	} {
		dir := filepath.Join(t.TempDir(), "projects")
		if err := os.MkdirAll(filepath.Join(dir, tc.name), 0o755); err != nil {
			t.Fatal(err)
		}
		log := `{"id":"3","workstream":"ok","area":"fine"}` + "\n" + tc.line + "\n"
		if err := os.WriteFile(filepath.Join(dir, tc.name, "log.ndjson"), []byte(log), 0o644); err != nil {
			t.Fatal(err)
		}
		_, err := frame(dir)
		want := `project "` + tc.name + `": line 2 of its log has a newline in its "` + tc.field + `" field`
		if err == nil || !strings.Contains(err.Error(), want) || !strings.Contains(err.Error(), "cannot be asserted") {
			t.Errorf("%s: error = %v, want one containing %s", tc.name, err, want)
		}
	}
	// Fields the views collapse or do not print may hold newlines: the body, refs, ts.
	mk("tame", "", `{"id":"5","workstream":"w","area":"a","body":"two\nlines","ts":"x\ny","refs":["a\nb"]}`+"\n")
	if _, err := frame(hub); err != nil {
		t.Errorf("a newline in a body, ts or refs must not refuse the hub: %v", err)
	}

	// A line that is not JSON is an error too, not a guess.
	bad := t.TempDir()
	if err := os.MkdirAll(filepath.Join(bad, "p"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bad, "p", "log.ndjson"), []byte("not json\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := frame(bad); err == nil || !strings.Contains(err.Error(), "line 1 is not JSON") {
		t.Errorf("error = %v", err)
	}
}
