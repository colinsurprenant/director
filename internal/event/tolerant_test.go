package event

import (
	"bufio"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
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

// scanLog runs ScanTolerant on the store's log and collects what the visitor was
// given, the way the tests below read a log whole.
func scanLog(s *Store) ([]Event, TolerantScan, error) {
	var events []Event
	got, err := s.ScanTolerant(func(ev Event) error { events = append(events, ev); return nil })
	return events, got, err
}

// TestScanTolerantKeepsWhatParses: a line that does not parse is counted and
// skipped, the first is numbered the way ReadAll's error numbers it (blank lines
// count), and the events on both sides of it are kept in order.
func TestScanTolerantKeepsWhatParses(t *testing.T) {
	s := NewStore(t.TempDir(), "repo")
	a, b, c := logLine(t, SchemaV1, "a"), logLine(t, 3, "b"), logLine(t, SchemaV2, "c")
	writeLog(t, s, a+"\n"+"not json\n"+b+"{\"id\":\"trunc\n"+c+"{\"id\":\"no newline at the end")

	events, got, err := scanLog(s)
	if err != nil {
		t.Fatalf("ScanTolerant: %v", err)
	}
	if len(events) != 3 || events[0].Body != "a" || events[1].Body != "b" || events[2].Body != "c" || events[1].SchemaVersion != 3 {
		t.Errorf("events = %+v, want a, b (schema 3), c in order", events)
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
	if events, got, err := scanLog(clean); err != nil || got.Bad != 0 || got.FirstBad != 0 || len(events) != 2 {
		t.Errorf("clean log: %d events, %+v, %v", len(events), got, err)
	}
}

// TestScanTolerantSplitsLinesLikeReadAll: the scanner is the store's, so one CR
// before the newline is dropped and a second stays in the token. A JSON line
// ending \r\r\n therefore still parses (JSON ignores the trailing CR), while a
// line that is only \r\r\n is a one-byte token, not blank, and does not.
func TestScanTolerantSplitsLinesLikeReadAll(t *testing.T) {
	s := NewStore(t.TempDir(), "repo")
	line := strings.TrimSuffix(logLine(t, SchemaV1, "crlf"), "\n")
	writeLog(t, s, line+"\r\n"+line+"\r\r\n"+"\r\r\n"+"\r\n"+line+"\n")

	events, got, err := scanLog(s)
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 3 || got.Bad != 1 || got.FirstBad != 3 {
		t.Errorf("events %d, Bad %d, FirstBad %d; want 3 events and one bad line, number 3 (\\r\\r\\n alone)", len(events), got.Bad, got.FirstBad)
	}
	if _, err := s.ReadAll(); err == nil || !strings.Contains(err.Error(), "line 3") {
		t.Errorf("ReadAll must reject the same line: %v", err)
	}
}

// TestScanTolerantLineLimitBoundary pins the limit where store_test.go pins it for
// the writer: a framed line (JSON plus its newline) of exactly maxLineBytes is the
// largest the scanner can tokenize, and one byte more stops the read with
// bufio.ErrTooLong, keeping every event before it.
func TestScanTolerantLineLimitBoundary(t *testing.T) {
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
	events, got, err := scanLog(s)
	if err != nil || len(events) != 3 || got.Bad != 0 {
		t.Fatalf("a line of exactly %d framed bytes must read: %d events, Bad %d, err %v", maxLineBytes, len(events), got.Bad, err)
	}
	if all, err := s.ReadAll(); err != nil || len(all) != 3 {
		t.Fatalf("ReadAll disagrees at the boundary: %d events, %v", len(all), err)
	}

	over := line(maxLineBytes + 1)
	o := NewStore(t.TempDir(), "over")
	writeLog(t, o, before+over+after)
	events, _, err = scanLog(o)
	if err == nil || !errors.Is(err, bufio.ErrTooLong) {
		t.Fatalf("a line one byte over must stop the read with bufio.ErrTooLong, got %v", err)
	}
	if len(events) != 1 || events[0].Body != "before" {
		t.Errorf("the events before the long line must be visited before the error: %+v", events)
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

// TestScanTolerantReadErrorKeepsThePrefix: an I/O error in the middle of the read
// ends it, and the evidence parsed before it has been visited and counted by the
// time the error comes back, so a schema-3 event found before the failure is not
// lost.
func TestScanTolerantReadErrorKeepsThePrefix(t *testing.T) {
	boom := errors.New("input/output error")
	prefix := logLine(t, SchemaV1, "one") + "garbled\n" + logLine(t, 3, "newer")
	var events []Event
	got, err := scanTolerant(failingReader{prefix: strings.NewReader(prefix), err: boom}, "/hub/projects/p/log.ndjson",
		func(ev Event) error { events = append(events, ev); return nil })
	if !errors.Is(err, boom) || !strings.Contains(err.Error(), "store: read log /hub/projects/p/log.ndjson") {
		t.Fatalf("error = %v, want the read error wrapped with the log path", err)
	}
	if len(events) != 2 || events[1].SchemaVersion != 3 || got.Bad != 1 || got.FirstBad != 2 {
		t.Errorf("prefix evidence = %d events %+v, %+v, want the schema-3 event visited and the bad line counted", len(events), events, got)
	}
}

// TestScanTolerantReadErrorAfterTruncatedBytesIsNotABadLine: the scanner hands the
// bytes that arrived before a read error over as one last token. When they do not
// parse, the cause is the read error, which is what comes back; they are not a bad
// line of the log, and FirstBad does not name one. When they do parse, they are
// evidence like any other line, and are visited.
func TestScanTolerantReadErrorAfterTruncatedBytesIsNotABadLine(t *testing.T) {
	boom := errors.New("input/output error")
	one, two := logLine(t, SchemaV1, "one"), logLine(t, 3, "two")
	scan := func(r io.Reader) ([]Event, TolerantScan, error) {
		var events []Event
		got, err := scanTolerant(r, "/hub/projects/p/log.ndjson", func(ev Event) error { events = append(events, ev); return nil })
		return events, got, err
	}

	truncated := strings.TrimSuffix(two, "\n")
	truncated = truncated[:len(truncated)/2]
	events, got, err := scan(failingReader{prefix: strings.NewReader(one + truncated), err: boom})
	if !errors.Is(err, boom) {
		t.Fatalf("error = %v, want the read error", err)
	}
	if len(events) != 1 || got.Bad != 0 || got.FirstBad != 0 {
		t.Errorf("%d events, %+v: want the first line only, and no bad line for the bytes the failure cut short", len(events), got)
	}

	// At a clean end of file the same bytes are a last line that does not parse.
	events, got, err = scan(strings.NewReader(one + truncated))
	if err != nil || len(events) != 1 || got.Bad != 1 || got.FirstBad != 2 {
		t.Errorf("clean EOF: %d events, %+v, %v: want one event and bad line 2", len(events), got, err)
	}

	// A record that parses, only without its newline, is visited either way.
	events, got, err = scan(failingReader{prefix: strings.NewReader(one + strings.TrimSuffix(two, "\n")), err: boom})
	if !errors.Is(err, boom) || len(events) != 2 || events[1].SchemaVersion != 3 || got.Bad != 0 {
		t.Errorf("a parsing last record before the error: %d events, %+v, %v: want both events and the read error", len(events), got, err)
	}
}

// TestScanTolerantVisitorErrorEndsTheScan: a visitor that fails stops the scan at
// that event, and its error comes back as it is, with the lines counted so far.
func TestScanTolerantVisitorErrorEndsTheScan(t *testing.T) {
	s := NewStore(t.TempDir(), "repo")
	writeLog(t, s, logLine(t, SchemaV1, "a")+"junk\n"+logLine(t, SchemaV1, "b")+logLine(t, SchemaV1, "c")+"more junk\n")
	stop := errors.New("enough")
	var seen []string
	got, err := s.ScanTolerant(func(ev Event) error {
		seen = append(seen, ev.Body)
		if ev.Body == "b" {
			return stop
		}
		return nil
	})
	if err != stop {
		t.Fatalf("error = %v, want the visitor's own error", err)
	}
	if strings.Join(seen, ",") != "a,b" || got.Bad != 1 || got.FirstBad != 2 {
		t.Errorf("seen %v, %+v: want a and b visited, and only the bad line before the stop counted", seen, got)
	}
}

// TestScanTolerantRetainsNoEvents is the point of the visitor form: scanning a log
// of many events must not hold them. The log here is about 8 MiB of event bodies;
// at the last visit, after a collection, the live heap must be a fraction of that.
// A scan that kept the events (the ReadTolerant it replaced) holds all of it.
func TestScanTolerantRetainsNoEvents(t *testing.T) {
	const events, bodyBytes = 4000, 2048
	body := strings.Repeat("x", bodyBytes)
	var log strings.Builder
	for i := 0; i < events; i++ {
		log.WriteString(logLine(t, SchemaV1, body))
	}
	s := NewStore(t.TempDir(), "big")
	writeLog(t, s, log.String())
	log.Reset()

	var base, atEnd runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&base)
	n := 0
	got, err := s.ScanTolerant(func(Event) error {
		n++
		if n == events {
			runtime.GC()
			runtime.ReadMemStats(&atEnd)
		}
		return nil
	})
	if err != nil || n != events || got.Bad != 0 {
		t.Fatalf("scan: %d visits, %+v, %v", n, got, err)
	}
	held := int64(atEnd.HeapAlloc) - int64(base.HeapAlloc)
	if limit := int64(events * bodyBytes / 4); held > limit {
		t.Errorf("the live heap grew by %d bytes over a scan of %d bytes of bodies (limit %d): the scan is keeping events", held, events*bodyBytes, limit)
	}
}

// TestScanTolerantAbsenceMatchesReadAll: whether a log reads as absent or as a
// broken surface is logTrulyAbsent's call, shared with ReadAll, so the two agree
// on every shape of missing or broken path.
func TestScanTolerantAbsenceMatchesReadAll(t *testing.T) {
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
			events, got, tolErr := scanLog(s)
			if (allErr == nil) != (tolErr == nil) {
				t.Fatalf("ReadAll error = %v, ScanTolerant error = %v: they must agree on whether the log is absent or broken", allErr, tolErr)
			}
			if tolErr != nil && (len(events) != 0 || got.Bad != 0) {
				t.Errorf("an unopenable log yields no evidence: %d events, %+v", len(events), got)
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

// TestSchemaVersionNullReadsAsAbsentAndNonIntegersFailTheRead pins what the
// additive-only rule says about the field: schema_version stays a JSON integer, any
// value but a JSON integer or null fails the read of the whole log (the error
// names the line), and a null reads as an absent field does, as schema 1. Go's
// decoder accepts a null for any field and leaves its value untouched, so the
// event decodes to the zero value.
func TestSchemaVersionNullReadsAsAbsentAndNonIntegersFailTheRead(t *testing.T) {
	withVersion := func(t *testing.T, literal string) string {
		t.Helper()
		line := logLine(t, 2, "b")
		if !strings.Contains(line, `"schema_version":2`) {
			t.Fatalf("setup: the line has no schema_version field: %s", line)
		}
		return strings.Replace(line, `"schema_version":2`, `"schema_version":`+literal, 1)
	}

	for literal, wantEra := range map[string]int{"null": 1, "1": 1, "2": 2, "3": EraNewer} {
		s := NewStore(t.TempDir(), "p")
		writeLog(t, s, withVersion(t, literal))
		got, err := s.ReadAll()
		if err != nil || len(got) != 1 {
			t.Errorf("schema_version %s: ReadAll = %d events, %v; want one event", literal, len(got), err)
			continue
		}
		if era := Era(got[0]); era != wantEra {
			t.Errorf("schema_version %s: era %d, want %d", literal, era, wantEra)
		}
	}
	// A null is the absent field: the same line without the field decodes alike.
	absent := strings.Replace(withVersion(t, "null"), `"schema_version":null,`, "", 1)
	a, err := Unmarshal([]byte(absent))
	if err != nil {
		t.Fatalf("a line without schema_version: %v", err)
	}
	n, err := Unmarshal([]byte(withVersion(t, "null")))
	if err != nil {
		t.Fatalf("a null schema_version: %v", err)
	}
	if a.SchemaVersion != 0 || n.SchemaVersion != 0 || Era(a) != Era(n) {
		t.Errorf("absent decodes to %d (era %d) and null to %d (era %d), want the same", a.SchemaVersion, Era(a), n.SchemaVersion, Era(n))
	}

	for _, literal := range []string{"2.0", "1e0", "2.5", `"2"`, "true", "[2]", "{}", "99999999999999999999"} {
		s := NewStore(t.TempDir(), "p")
		writeLog(t, s, logLine(t, 2, "a")+withVersion(t, literal)+logLine(t, 2, "c"))
		got, err := s.ReadAll()
		if err == nil || got != nil || !strings.Contains(err.Error(), " line 2") {
			t.Errorf("schema_version %s: ReadAll = %d events, %v; want no events and an error naming line 2", literal, len(got), err)
		}
	}
}
