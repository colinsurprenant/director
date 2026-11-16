package event

// tolerant.go is a read-only variant of the store's reader for a diagnostic
// (`director doctor`): the same scanner, buffer limit, line splitting, blank-line
// skip and missing-log rule as scan (store.go), except that a line that does not
// parse is recorded and skipped instead of ending the read. ReadAll and the
// writer are untouched; only constants and helpers are shared.

import (
	"bufio"
	"fmt"
	"io"
	"os"
)

// TolerantRead is what ReadTolerant found in a log.
type TolerantRead struct {
	Events   []Event // every line that parsed, in file order
	Bad      int     // how many lines did not parse
	FirstBad int     // the 1-based number of the first of them, 0 when there is none
}

// ReadTolerant reads the whole log, keeping the events of the lines that parse
// and counting the ones that do not. A log that is truly absent is an empty read
// (see logTrulyAbsent); one that cannot be opened is an error with no events. When
// the read stops early, on a line over the scanner's limit or on an I/O error, the
// error is returned together with every event parsed before it, and Bad and
// FirstBad cover the lines before the stop. It never writes.
func (s *Store) ReadTolerant() (TolerantRead, error) {
	f, err := os.Open(s.Path())
	if err != nil {
		if logTrulyAbsent(s.Path(), err) {
			return TolerantRead{}, nil
		}
		return TolerantRead{}, fmt.Errorf("store: open log %s: %w", s.Path(), err)
	}
	defer f.Close()
	return readTolerant(f, s.Path())
}

// PathTrulyAbsent reports whether err, the error of opening or statting path,
// means nothing is there, by the store's own rule (logTrulyAbsent): the path
// itself must be nothing, and the nearest ancestor that exists must be a real
// directory, so a dangling symlink at the path or above it, an ancestor that is a
// file, or an error that is not a plain "not found" is a broken surface and not an
// absence. It is exported so that a diagnostic making the same decision about a
// path next to the log (the health log, the sessions directory, an installed
// copy) decides it the same way, without a second implementation.
func PathTrulyAbsent(path string, err error) bool { return logTrulyAbsent(path, err) }

// readTolerant is the loop of ReadTolerant over r, split out so a test can feed
// it a reader that fails. path only names the log in the error.
func readTolerant(r io.Reader, path string) (TolerantRead, error) {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 64*1024), maxLineBytes)

	var out TolerantRead
	lineNo := 0
	for sc.Scan() {
		lineNo++
		raw := sc.Bytes()
		if len(raw) == 0 {
			continue // tolerate a trailing/blank line
		}
		ev, err := Unmarshal(raw)
		if err != nil {
			out.Bad++
			if out.FirstBad == 0 {
				out.FirstBad = lineNo
			}
			continue
		}
		out.Events = append(out.Events, ev)
	}
	if err := sc.Err(); err != nil {
		return out, fmt.Errorf("store: read log %s: %w", path, err)
	}
	return out, nil
}
