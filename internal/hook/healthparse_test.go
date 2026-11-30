package hook

import (
	"os"
	"strings"
	"testing"
	"time"
)

// TestParseHealthLineReadsWhatLogHealthWrites: the parser is the reader of the
// writer next to it, so a record written by logHealth parses back to its time,
// event and detail, including a muted detail that starts with MutedPrefix.
func TestParseHealthLineReadsWhatLogHealthWrites(t *testing.T) {
	hub := t.TempDir()
	at := time.Date(2026, 11, 2, 9, 30, 0, 123456789, time.UTC)
	for _, line := range []healthLine{
		{Event: EventSessionStart, OK: true, Session: "s1", Detail: MutedPrefix + "codex exec"},
		{Event: EventStop, OK: false, Session: "", Detail: "handler error: a\ttabbed\nmessage"},
	} {
		if err := logHealth(hub, line, at); err != nil {
			t.Fatal(err)
		}
	}
	raw, err := os.ReadFile(HealthLogPath(hub))
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSuffix(string(raw), "\n"), "\n")
	if len(lines) != 2 {
		t.Fatalf("log holds %d lines, want 2:\n%s", len(lines), raw)
	}
	ts, event, detail, ok := ParseHealthLine(lines[0])
	if !ok || !ts.Equal(at) || event != EventSessionStart || detail != "muted: codex exec" || !strings.HasPrefix(detail, MutedPrefix) {
		t.Errorf("muted line parsed as %v %q %q ok=%v", ts, event, detail, ok)
	}
	_, event, detail, ok = ParseHealthLine(lines[1])
	if !ok || event != EventStop || detail != "handler error: a tabbed message" {
		t.Errorf("failure line parsed as %q %q ok=%v", event, detail, ok)
	}
	for _, bad := range []string{"", "not a record", "yesterday\tsessionstart\tok=true\tsession=s\tx", "2026-11-02T09:30:00Z\tsessionstart\tok=true"} {
		if _, _, _, ok := ParseHealthLine(bad); ok {
			t.Errorf("ParseHealthLine(%q) = ok, want a skip", bad)
		}
	}
}
