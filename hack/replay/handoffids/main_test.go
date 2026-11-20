package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/colinsurprenant/director/internal/event"
)

const (
	idA = "01K00000000000000000000001"
	idB = "01K00000000000000000000002"
	idC = "01K00000000000000000000003"
)

// list runs the helper on a log and returns what it wrote to lines and reused.
func list(t *testing.T, log string) (lines, reused string, err error) {
	t.Helper()
	var l, r strings.Builder
	err = run(strings.NewReader(log), &l, &r)
	return l.String(), r.String(), err
}

func mustList(t *testing.T, log string) (lines, reused string) {
	t.Helper()
	lines, reused, err := list(t, log)
	if err != nil {
		t.Fatal(err)
	}
	return lines, reused
}

// TestListsEveryShapeTheParserReadsAsAHandoff is the first finding this helper
// exists for: text matching on `"type":"handoff"` missed every spelling below
// except the first.
func TestListsEveryShapeTheParserReadsAsAHandoff(t *testing.T) {
	log := strings.Join([]string{
		`{"id":"` + idA + `","schema_version":1,"type":"handoff","workstream":"w","body":"writer's shape"}`,
		`{"id":"` + idB + `","schema_version":1,"type": "handoff","workstream":"w","body":"a space after the colon"}`,
		`{ "type" : "handoff" , "id" : "` + idC + `", "workstream":"w"}`,
		`{"workstream":"w","type":"handoff","id":"` + idA + `"}`,
		`{"ID":"` + idB + `","TYPE":"handoff"}`,
		`{"id":"01K00000000000000000000004","type":"note","body":"it says \"type\":\"handoff\" in its body"}`,
		`{"id":"01K00000000000000000000005","type":"decision"}`,
		`{"id":"01K00000000000000000000006","type":"Handoff"}`,
	}, "\n") + "\n"
	got, _ := mustList(t, log)
	want := fmt.Sprintf("1\t%s\n2\t%s\n3\t%s\n4\t%s\n5\t%s\n", idA, idB, idC, idA, idB)
	if got != want {
		t.Errorf("handoff lines =\n%q\nwant\n%q", got, want)
	}
}

// TestAgreesWithTheStoreParser feeds the same corpus to event.Unmarshal, the
// store's parser, and requires the helper to list exactly the lines it reads as
// handoffs.
func TestAgreesWithTheStoreParser(t *testing.T) {
	corpus := []string{
		`{"id":"` + idA + `","schema_version":1,"type":"handoff","workstream":"w"}`,
		`{"id":"` + idB + `","schema_version":1,"type": "handoff","workstream":"w"}`,
		`{"type":"handoff","id":"` + idC + `"}`,
		`{"ID":"01K00000000000000000000004","Type":"handoff"}`,
		`{"id":"01K00000000000000000000005","type":"note","body":"\"type\":\"handoff\""}`,
		`{"id":"01K00000000000000000000006","type":"open-item","status":"open"}`,
		`{"id":"01K00000000000000000000007","type":"decision","refs":["` + idA + `"]}`,
		`{"id":"01K00000000000000000000008","type":"handoff ","workstream":"w"}`,
		`{"id":"01K00000000000000000000009","type":"HANDOFF"}`,
		``,
		`{"id":"01K0000000000000000000000A","type":"handoff","type":"note"}`,
	}
	var want strings.Builder
	for i, l := range corpus {
		if l == "" {
			continue
		}
		ev, err := event.Unmarshal([]byte(l))
		if err != nil {
			t.Fatalf("corpus line %d does not parse with the store's parser: %v", i+1, err)
		}
		if ev.Type == event.KindHandoff {
			fmt.Fprintf(&want, "%d\t%s\n", i+1, ev.ID)
		}
	}
	got, _ := mustList(t, strings.Join(corpus, "\n")+"\n")
	if got != want.String() {
		t.Errorf("helper lists\n%q\nthe store's parser reads handoffs at\n%q", got, want.String())
	}
}

func TestBlankLinesCountButAreSkippedAndEndingsVary(t *testing.T) {
	// A blank line takes a line number and is skipped (as the store does); a CRLF
	// ending and a missing final newline do not hide a line.
	log := `{"id":"` + idA + `","type":"handoff"}` + "\r\n" + "\n" + `{"id":"` + idB + `","type":"handoff"}`
	got, _ := mustList(t, log)
	if want := fmt.Sprintf("1\t%s\n3\t%s\n", idA, idB); got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	if got, reused, err := list(t, ""); err != nil || got != "" || reused != "" {
		t.Errorf("empty log: %q %q %v; want nothing and no error", got, reused, err)
	}
}

func TestUnreadableLinesAndUnaddressableIDsFailLoudlyWithTheLineNumber(t *testing.T) {
	tests := []struct {
		name, log, want string
	}{
		{"not json", `{"id":"` + idA + `","type":"handoff"}` + "\n" + `not json` + "\n", "line 2"},
		{"truncated", `{"id":"` + idA + `","type":"hand`, "line 1"},
		{"whitespace only", `{"id":"` + idA + `","type":"note"}` + "\n   \n", "line 2"},
		{"type is not a string", `{"id":"` + idA + `","type":5}`, "line 1"},
		{"short handoff id", `{"id":"abc","type":"handoff"}`, "line 1"},
		{"handoff id with a newline", `{"id":"` + idA[:25] + `\n","type":"handoff"}`, "line 1"},
		{"handoff id with a dot", `{"id":"` + idA[:24] + `.1","type":"handoff"}`, "line 1"},
		{"handoff without an id", `{"type":"handoff"}`, "line 1"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, _, err := list(t, tt.log)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("err = %v, want one naming %q", err, tt.want)
			}
		})
	}
	// A non-handoff with an odd id is not the replay's business: no show runs on it.
	if got, _, err := list(t, `{"id":"x","type":"note"}`+"\n"); err != nil || got != "" {
		t.Errorf("note with a short id: %q, %v; want nothing and no error", got, err)
	}
}

// TestIDsAreCanonicalizedTheWayShowDoes is finding E. `director show` strict-parses
// its argument with internal/id and then matches events by EXACT id, so a handoff
// whose stored id is not the canonical spelling can never be reached by any
// argument; and a 26-character id outside the Crockford alphabet is not a ULID at
// all. Both end the run, naming the line, instead of being passed to `show`,
// which would answer with some other line (or none) and so claim coverage the
// replay does not have.
func TestIDsAreCanonicalizedTheWayShowDoes(t *testing.T) {
	lower := strings.ToLower(idA)
	tests := []struct {
		name, log, want string
	}{
		{"lowercase handoff id", `{"id":"` + lower + `","type":"handoff"}`, "canonical spelling"},
		{"lowercase handoff id beside the note it would alias",
			`{"id":"` + idA + `","type":"note"}` + "\n" + `{"id":"` + lower + `","type":"handoff"}`, "line 2"},
		{"U is not Crockford", `{"id":"01U00000000000000000000001","type":"handoff"}`, "not a valid ULID"},
		{"first character overflows the timestamp", `{"id":"81K00000000000000000000001","type":"handoff"}`, "not a valid ULID"},
		{"26 characters, one of them not base32", `{"id":"01K0000000000000000000000!","type":"handoff"}`, "not a valid ULID"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, _, err := list(t, tt.log)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("err = %v, want one containing %q", err, tt.want)
			}
		})
	}
	// The lowercase spelling of a NOTE's id is no handoff's problem: it lists
	// nothing, and the reuse report below names the shared canonical id.
	if got, _, err := list(t, `{"id":"`+lower+`","type":"note"}`+"\n"); err != nil || got != "" {
		t.Errorf("lowercase note id: %q, %v; want nothing and no error", got, err)
	}
}

// TestReportsEveryIDCarriedByMoreThanOneLine is finding D. `show X` prints the
// first event whose id is X, so the report must name every id on two lines, of
// any type, and mark the ones a handoff is among.
func TestReportsEveryIDCarriedByMoreThanOneLine(t *testing.T) {
	log := strings.Join([]string{
		`{"id":"` + idA + `","type":"note"}`,                     // 1: A, a note first ...
		`{"id":"` + idA + `","type":"handoff","workstream":"w"}`, // 2: ... then a handoff
		`{"id":"` + idB + `","type":"handoff","workstream":"w"}`, // 3: B twice, both handoffs
		`{"id":"` + idB + `","type":"handoff","workstream":"v"}`, // 4
		`{"id":"` + idC + `","type":"note"}`,                     // 5: C on two notes, no handoff
		`{"id":"` + idC + `","type":"decision"}`,                 // 6
		`{"id":"01K00000000000000000000004","type":"handoff"}`,   // 7: unique
		`{"id":"` + strings.ToLower(idC) + `","type":"note"}`,    // 8: a lowercase spelling of C
		`{"id":"not-a-ulid","type":"note"}`,                      // 9: no ULID, twice
		`{"id":"not-a-ulid","type":"decision"}`,                  // 10
		`{"id":"01K00000000000000000000005","type":"open-item"}`, // 11: unique
	}, "\n") + "\n"
	lines, reused := mustList(t, log)
	if want := fmt.Sprintf("2\t%s\n3\t%s\n4\t%s\n7\t01K00000000000000000000004\n", idA, idB, idB); lines != want {
		t.Errorf("handoff lines =\n%q\nwant\n%q", lines, want)
	}
	want := strings.Join([]string{
		`H	` + idA + `	line 1 ("note"), line 2 ("handoff")`,
		`H	` + idB + `	line 3 ("handoff"), line 4 ("handoff")`,
		`-	` + idC + `	line 5 ("note"), line 6 ("decision"), line 8 ("note") spelled "` + strings.ToLower(idC) + `"`,
		`-	(not a ULID) "not-a-ulid"	line 9 ("note"), line 10 ("decision")`,
	}, "\n") + "\n"
	if reused != want {
		t.Errorf("reused report =\n%s\nwant\n%s", reused, want)
	}

	// A log with no shared id reports nothing.
	_, none := mustList(t, `{"id":"`+idA+`","type":"handoff"}`+"\n"+`{"id":"`+idB+`","type":"note"}`+"\n")
	if none != "" {
		t.Errorf("a log with unique ids reported %q", none)
	}
}

// TestLineLimitMatchesTheStore is finding F. The store refuses a line over its
// scanner limit, which breaks every verb that reads the log; the helper must fail
// at exactly the same length, naming the line, not buffer anything it is given.
// The boundary is checked against the store itself.
func TestLineLimitMatchesTheStore(t *testing.T) {
	// A handoff line of exactly n bytes (before its newline), padded in the body.
	lineOf := func(n int) string {
		prefix := `{"id":"` + idA + `","type":"handoff","workstream":"w","body":"`
		const suffix = `"}`
		pad := n - len(prefix) - len(suffix)
		if pad < 0 {
			t.Fatalf("cannot build a line of %d bytes", n)
		}
		return prefix + strings.Repeat("x", pad) + suffix
	}
	storeReads := func(t *testing.T, log string) error {
		t.Helper()
		hub := t.TempDir()
		path := event.NewStore(hub, "p").Path()
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(log), 0o644); err != nil {
			t.Fatal(err)
		}
		_, err := event.NewStore(hub, "p").ReadAll()
		return err
	}
	sawRefusal, sawAcceptance := false, false
	for _, n := range []int{maxLineBytes - 3, maxLineBytes - 2, maxLineBytes - 1, maxLineBytes, maxLineBytes + 1, 3 << 20} {
		for _, tail := range []string{"\n", ""} {
			name := fmt.Sprintf("%d bytes, newline %v", n, tail == "\n")
			t.Run(name, func(t *testing.T) {
				log := lineOf(n) + tail
				storeErr := storeReads(t, log)
				_, _, err := list(t, log)
				if (storeErr != nil) != (err != nil) {
					t.Fatalf("store error %v, helper error %v: they must agree at every length", storeErr, err)
				}
				if err != nil {
					sawRefusal = true
					if !strings.Contains(err.Error(), "line 1") || !strings.Contains(err.Error(), "token too long") {
						t.Errorf("err = %v, want one naming line 1 and the limit", err)
					}
				} else {
					sawAcceptance = true
				}
			})
		}
	}
	if !sawRefusal || !sawAcceptance {
		t.Fatalf("the lengths tried must straddle the limit (refused %v, accepted %v)", sawRefusal, sawAcceptance)
	}

	// The limit is per line, and the failing line is the one named.
	_, _, err := list(t, lineOf(100)+"\n"+lineOf(2<<20)+"\n")
	if err == nil || !strings.Contains(err.Error(), "line 2") {
		t.Errorf("err = %v, want one naming line 2", err)
	}
}

// TestListLogWritesBothFiles covers the command's file interface.
func TestListLogWritesBothFiles(t *testing.T) {
	dir := t.TempDir()
	log := filepath.Join(dir, "log.ndjson")
	body := `{"id":"` + idA + `","type":"handoff"}` + "\n" + `{"id":"` + idA + `","type":"note"}` + "\n"
	if err := os.WriteFile(log, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	out := t.TempDir()
	if err := listLog(log, out); err != nil {
		t.Fatal(err)
	}
	lines, _ := os.ReadFile(filepath.Join(out, "lines"))
	reused, _ := os.ReadFile(filepath.Join(out, "reused"))
	if string(lines) != "1\t"+idA+"\n" || !strings.HasPrefix(string(reused), "H\t"+idA+"\t") {
		t.Errorf("lines %q, reused %q", lines, reused)
	}
	if err := listLog(filepath.Join(dir, "absent.ndjson"), out); err == nil {
		t.Error("a missing log must be an error, not an empty listing")
	}
}

// TestReadErrorsAreNotLabeledLineLengthFailures: only a line over the store's
// limit gets the limit's explanation. An I/O error mid-log is reported as it is,
// naming the line it interrupted.
func TestReadErrorsAreNotLabeledLineLengthFailures(t *testing.T) {
	boom := errors.New("disk on fire")
	first := `{"id":"` + idA + `","type":"handoff"}` + "\n"
	r := io.MultiReader(strings.NewReader(first), iotest.ErrReader(boom))
	var l, reused strings.Builder
	err := run(r, &l, &reused)
	if !errors.Is(err, boom) {
		t.Fatalf("err = %v, want the injected read error", err)
	}
	if !strings.Contains(err.Error(), "line 2") {
		t.Errorf("err = %v, want it to name line 2, the line the failure interrupted", err)
	}
	if strings.Contains(err.Error(), "store refuses") || strings.Contains(err.Error(), "token too long") {
		t.Errorf("err = %v: a read failure was labeled a line-length failure", err)
	}
	// The line that was read before the failure is not trusted as a listing: the
	// caller gets an error, not a partial success.
	if l.String() != "1\t"+idA+"\n" {
		t.Errorf("lines written before the failure = %q", l.String())
	}
}

// dataThenError returns all of its data, and the error with the last byte in the
// same Read, as an io.Reader may.
type dataThenError struct {
	data string
	err  error
}

func (r *dataThenError) Read(p []byte) (int, error) {
	n := copy(p, r.data)
	r.data = r.data[n:]
	if r.data == "" {
		return n, r.err
	}
	return n, nil
}

// TestAPendingReadErrorIsReportedAgainstTheLastCompleteLine: bufio.Scanner hands
// the bytes that arrived before a read error over as one last token. That token is
// not a line: it is neither counted (the error is not reported against a line
// after it, one that does not exist) nor parsed (a JSON error on a truncated token
// does not hide the read error). Both the valid record with no final newline and
// the truncated one end in the read error, naming line 1, the last complete line.
func TestAPendingReadErrorIsReportedAgainstTheLastCompleteLine(t *testing.T) {
	boom := errors.New("disk on fire")
	first := `{"id":"` + idA + `","type":"handoff"}` + "\n"
	cases := []struct {
		name string
		tail string
	}{
		{"a valid record with no final newline", `{"id":"` + idB + `","type":"handoff"}`},
		{"truncated JSON", `{"id":"` + idB + `","type":"hand`},
		{"a lone carriage return", "\r"},
	}
	readers := map[string]func(text string) io.Reader{
		"the error in its own read": func(text string) io.Reader {
			return io.MultiReader(strings.NewReader(text), iotest.ErrReader(boom))
		},
		"the error with the last bytes": func(text string) io.Reader { return &dataThenError{text, boom} },
	}
	for _, tc := range cases {
		for rname, mk := range readers {
			t.Run(tc.name+", "+rname, func(t *testing.T) {
				var l, reused strings.Builder
				err := run(mk(first+tc.tail), &l, &reused)
				if !errors.Is(err, boom) {
					t.Fatalf("err = %v, want the injected read error", err)
				}
				if strings.Contains(err.Error(), "not an event the store can parse") {
					t.Errorf("err = %v: the read error was masked by a JSON error on the bytes before it", err)
				}
				if !strings.Contains(err.Error(), "the last complete line is line 1") || !strings.Contains(err.Error(), "line 2:") {
					t.Errorf("err = %v, want line 2 (the one the failure cut short) and line 1 as the last complete line", err)
				}
				if strings.Contains(err.Error(), "line 3") {
					t.Errorf("err = %v: the error was reported against a line that does not exist", err)
				}
				if l.String() != "1\t"+idA+"\n" {
					t.Errorf("lines = %q: the unterminated bytes before the error were counted as a line", l.String())
				}
			})
		}
	}

	// Nothing before the error: no line was complete.
	var l, reused strings.Builder
	err := run(io.MultiReader(strings.NewReader(`{"id":"`+idA+`","type":"hand`), iotest.ErrReader(boom)), &l, &reused)
	if !errors.Is(err, boom) || !strings.Contains(err.Error(), "no line was complete before it") {
		t.Errorf("err = %v, want the read error and that no line was complete", err)
	}

	// Complete lines that arrive in the same read as the error are lines: a bad one
	// among them is still the JSON error it is, not the read error.
	err = run(&dataThenError{"not json\n" + first, boom}, &l, &reused)
	if err == nil || errors.Is(err, boom) || !strings.Contains(err.Error(), "line 1 is not an event the store can parse") {
		t.Errorf("err = %v, want the JSON error on the complete line 1", err)
	}

	// At a clean end of file the same bytes are the log's last line: a valid record
	// is read, and a truncated one is the JSON error on line 2.
	lines, _, err := list(t, first+`{"id":"`+idB+`","type":"handoff"}`)
	if err != nil || lines != "1\t"+idA+"\n2\t"+idB+"\n" {
		t.Errorf("an unterminated last line at a clean EOF: %q, %v; want both handoffs and no error", lines, err)
	}
	if _, _, err := list(t, first+`{"id":"`+idB+`","type":"hand`); err == nil || !strings.Contains(err.Error(), "line 2 is not an event the store can parse") {
		t.Errorf("truncated JSON at a clean EOF: err = %v, want the JSON error on line 2", err)
	}
}

// closeFailer is a WriteCloser whose Close fails.
type closeFailer struct {
	strings.Builder
	err    error
	closed bool
}

func (c *closeFailer) Close() error { c.closed = true; return c.err }

// TestOutputCloseErrorsFailTheRun: the helper's two output files are closed with
// their errors checked, both are always closed, and the first failure is
// reported.
func TestOutputCloseErrorsFailTheRun(t *testing.T) {
	log := `{"id":"` + idA + `","type":"handoff"}` + "\n"
	boom := errors.New("write-behind failed")
	for _, tt := range []struct {
		name          string
		lines, reused error
		want          string
	}{
		{"lines", boom, nil, "close lines"},
		{"reused", nil, boom, "close reused"},
		{"both", boom, boom, "close lines"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			lines, reused := &closeFailer{err: tt.lines}, &closeFailer{err: tt.reused}
			err := listInto(strings.NewReader(log), lines, reused)
			if !errors.Is(err, boom) || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("err = %v, want one wrapping the close error and naming %q", err, tt.want)
			}
			if !lines.closed || !reused.closed {
				t.Errorf("closed lines %v, reused %v: both must be closed whatever happens", lines.closed, reused.closed)
			}
		})
	}
	lines, reused := &closeFailer{}, &closeFailer{}
	if err := listInto(strings.NewReader(log), lines, reused); err != nil {
		t.Fatalf("clean close: %v", err)
	}
	if lines.String() != "1\t"+idA+"\n" {
		t.Errorf("lines = %q", lines.String())
	}
}
