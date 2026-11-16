package event

import (
	"bufio"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// logLine is a valid schema-1 event as a log line (with its newline).
func logLine(t *testing.T, version int, body string) string {
	t.Helper()
	ev := newEvent(t, body)
	ev.SchemaVersion = version
	b, err := Marshal(ev)
	if err != nil {
		t.Fatal(err)
	}
	return string(b) + "\n"
}

// writeLog puts text verbatim at the store's log path.
func writeLog(t *testing.T, s *Store, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(s.Path()), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(s.Path(), []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

// TestReadTolerantKeepsWhatParses: a line that does not parse is counted and
// skipped, the first is numbered the way ReadAll's error numbers it (blank lines
// count), and the events on both sides of it are kept in order.
func TestReadTolerantKeepsWhatParses(t *testing.T) {
	s := NewStore(t.TempDir(), "repo")
	a, b, c := logLine(t, SchemaV1, "a"), logLine(t, 3, "b"), logLine(t, SchemaV2, "c")
	writeLog(t, s, a+"\n"+"not json\n"+b+"{\"id\":\"trunc\n"+c+"{\"id\":\"no newline at the end")

	got, err := s.ReadTolerant()
	if err != nil {
		t.Fatalf("ReadTolerant: %v", err)
	}
	if len(got.Events) != 3 || got.Events[0].Body != "a" || got.Events[1].Body != "b" || got.Events[2].Body != "c" || got.Events[1].SchemaVersion != 3 {
		t.Errorf("events = %+v, want a, b (schema 3), c in order", got.Events)
	}
	if got.Bad != 3 || got.FirstBad != 3 {
		t.Errorf("Bad = %d FirstBad = %d, want 3 and 3 (line 2 is blank)", got.Bad, got.FirstBad)
	}
	// The same log fails ReadAll at the same line, which is what FirstBad names.
	if _, err := s.ReadAll(); err == nil || !strings.Contains(err.Error(), "line 3") {
		t.Errorf("ReadAll error = %v, want one naming line 3", err)
	}

	clean := NewStore(t.TempDir(), "clean")
	writeLog(t, clean, a+b)
	if got, err := clean.ReadTolerant(); err != nil || got.Bad != 0 || got.FirstBad != 0 || len(got.Events) != 2 {
		t.Errorf("clean log: %+v %v", got, err)
	}
}

// TestReadTolerantSplitsLinesLikeReadAll: the scanner is the store's, so one CR
// before the newline is dropped and a second stays in the token. A JSON line
// ending \r\r\n therefore still parses (JSON ignores the trailing CR), while a
// line that is only \r\r\n is a one-byte token, not blank, and does not.
func TestReadTolerantSplitsLinesLikeReadAll(t *testing.T) {
	s := NewStore(t.TempDir(), "repo")
	line := strings.TrimSuffix(logLine(t, SchemaV1, "crlf"), "\n")
	writeLog(t, s, line+"\r\n"+line+"\r\r\n"+"\r\r\n"+"\r\n"+line+"\n")

	got, err := s.ReadTolerant()
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Events) != 3 || got.Bad != 1 || got.FirstBad != 3 {
		t.Errorf("events %d, Bad %d, FirstBad %d; want 3 events and one bad line, number 3 (\\r\\r\\n alone)", len(got.Events), got.Bad, got.FirstBad)
	}
	if _, err := s.ReadAll(); err == nil || !strings.Contains(err.Error(), "line 3") {
		t.Errorf("ReadAll must reject the same line: %v", err)
	}
}

// TestReadTolerantLineLimitBoundary pins the limit where store_test.go pins it for
// the writer: a framed line (JSON plus its newline) of exactly maxLineBytes is the
// largest the scanner can tokenize, and one byte more stops the read with
// bufio.ErrTooLong, keeping every event before it.
func TestReadTolerantLineLimitBoundary(t *testing.T) {
	line := func(framed int) string {
		base := len(`{"id":"x","schema_version":1,"type":"note","workstream":"w","body":""}`) + 1
		return `{"id":"x","schema_version":1,"type":"note","workstream":"w","body":"` + strings.Repeat("x", framed-base) + `"}` + "\n"
	}
	before, after := logLine(t, SchemaV1, "before"), logLine(t, SchemaV1, "after")

	exact := line(maxLineBytes)
	if len(exact) != maxLineBytes {
		t.Fatalf("setup: %d bytes", len(exact))
	}
	s := NewStore(t.TempDir(), "exact")
	writeLog(t, s, before+exact+after)
	got, err := s.ReadTolerant()
	if err != nil || len(got.Events) != 3 || got.Bad != 0 {
		t.Fatalf("a line of exactly %d framed bytes must read: %d events, Bad %d, err %v", maxLineBytes, len(got.Events), got.Bad, err)
	}
	if all, err := s.ReadAll(); err != nil || len(all) != 3 {
		t.Fatalf("ReadAll disagrees at the boundary: %d events, %v", len(all), err)
	}

	over := line(maxLineBytes + 1)
	o := NewStore(t.TempDir(), "over")
	writeLog(t, o, before+over+after)
	got, err = o.ReadTolerant()
	if err == nil || !errors.Is(err, bufio.ErrTooLong) {
		t.Fatalf("a line one byte over must stop the read with bufio.ErrTooLong, got %v", err)
	}
	if len(got.Events) != 1 || got.Events[0].Body != "before" {
		t.Errorf("the events before the long line must come back with the error: %+v", got.Events)
	}
	if _, err := o.ReadAll(); !errors.Is(err, bufio.ErrTooLong) {
		t.Errorf("ReadAll disagrees one byte over the limit: %v", err)
	}
}

// failingReader yields its prefix, then an I/O error instead of EOF.
type failingReader struct {
	prefix io.Reader
	err    error
}

func (r failingReader) Read(p []byte) (int, error) {
	if n, err := r.prefix.Read(p); n > 0 || err == nil {
		return n, nil
	}
	return 0, r.err
}

// TestReadTolerantReadErrorKeepsThePrefix: an I/O error in the middle of the read
// ends it, and the evidence parsed before it comes back with the error, so a
// schema-3 event found before the failure is not lost.
func TestReadTolerantReadErrorKeepsThePrefix(t *testing.T) {
	boom := errors.New("input/output error")
	prefix := logLine(t, SchemaV1, "one") + "garbled\n" + logLine(t, 3, "newer")
	got, err := readTolerant(failingReader{prefix: strings.NewReader(prefix), err: boom}, "/hub/projects/p/log.ndjson")
	if !errors.Is(err, boom) || !strings.Contains(err.Error(), "store: read log /hub/projects/p/log.ndjson") {
		t.Fatalf("error = %v, want the read error wrapped with the log path", err)
	}
	if len(got.Events) != 2 || got.Events[1].SchemaVersion != 3 || got.Bad != 1 || got.FirstBad != 2 {
		t.Errorf("prefix evidence = %+v, want the schema-3 event and the bad line kept", got)
	}
}

// TestReadTolerantAbsenceMatchesReadAll: whether a log reads as absent or as a
// broken surface is logTrulyAbsent's call, shared with ReadAll, so the two agree
// on every shape of missing or broken path.
func TestReadTolerantAbsenceMatchesReadAll(t *testing.T) {
	skipIfNoSymlinks(t)
	cases := map[string]func(t *testing.T, s *Store){
		"no project dir": func(t *testing.T, s *Store) {},
		"project dir without a log": func(t *testing.T, s *Store) {
			if err := os.MkdirAll(filepath.Dir(s.Path()), 0o755); err != nil {
				t.Fatal(err)
			}
		},
		"project path is a file": func(t *testing.T, s *Store) {
			dir := filepath.Dir(s.Path())
			if err := os.MkdirAll(filepath.Dir(dir), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(dir, []byte("x"), 0o644); err != nil {
				t.Fatal(err)
			}
		},
		"project path is a dangling symlink": func(t *testing.T, s *Store) {
			dir := filepath.Dir(s.Path())
			if err := os.MkdirAll(filepath.Dir(dir), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(filepath.Join(t.TempDir(), "gone"), dir); err != nil {
				t.Fatal(err)
			}
		},
		"project path is a symlink to a real dir": func(t *testing.T, s *Store) {
			dir := filepath.Dir(s.Path())
			if err := os.MkdirAll(filepath.Dir(dir), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(t.TempDir(), dir); err != nil {
				t.Fatal(err)
			}
		},
		"log is a dangling symlink": func(t *testing.T, s *Store) {
			if err := os.MkdirAll(filepath.Dir(s.Path()), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(filepath.Join(t.TempDir(), "gone"), s.Path()); err != nil {
				t.Fatal(err)
			}
		},
		"hub is a file": func(t *testing.T, s *Store) {
			hub := filepath.Dir(filepath.Dir(filepath.Dir(s.Path())))
			if err := os.RemoveAll(hub); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(hub, []byte("x"), 0o644); err != nil {
				t.Fatal(err)
			}
		},
	}
	for name, setup := range cases {
		t.Run(name, func(t *testing.T) {
			s := NewStore(filepath.Join(t.TempDir(), "hub"), "repo")
			setup(t, s)
			_, allErr := s.ReadAll()
			got, tolErr := s.ReadTolerant()
			if (allErr == nil) != (tolErr == nil) {
				t.Fatalf("ReadAll error = %v, ReadTolerant error = %v: they must agree on whether the log is absent or broken", allErr, tolErr)
			}
			if tolErr != nil && (len(got.Events) != 0 || got.Bad != 0) {
				t.Errorf("an unopenable log yields no evidence: %+v", got)
			}
		})
	}
}

// TestPathTrulyAbsent: the exported wrapper decides as logTrulyAbsent does, for a
// path that is not a log: nothing there under a real directory is absence; a
// dangling symlink at the path, a dangling symlink or a file above it, and an
// error that is not "not found" are not.
func TestPathTrulyAbsent(t *testing.T) {
	skipIfNoSymlinks(t)
	dir := t.TempDir()
	stat := func(p string) error { _, err := os.Stat(p); return err }

	missing := filepath.Join(dir, "no", "such", "file")
	if !PathTrulyAbsent(missing, stat(missing)) {
		t.Error("nothing there, under real directories (or none at all), is absence")
	}

	if err := os.Symlink(filepath.Join(dir, "gone"), filepath.Join(dir, "dangling")); err != nil {
		t.Fatal(err)
	}
	for name, p := range map[string]string{
		"a dangling symlink at the path":    filepath.Join(dir, "dangling"),
		"a dangling symlink above the path": filepath.Join(dir, "dangling", "inner", "file"),
	} {
		if PathTrulyAbsent(p, stat(p)) {
			t.Errorf("%s is a broken surface, not absence", name)
		}
	}

	file := filepath.Join(dir, "a-file")
	if err := os.WriteFile(file, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	under := filepath.Join(file, "inner")
	if PathTrulyAbsent(under, stat(under)) {
		t.Error("a path under a regular file is a broken surface, not absence")
	}
	if PathTrulyAbsent(missing, errors.New("permission denied")) {
		t.Error("an error that is not a plain not-found is never absence")
	}
}
