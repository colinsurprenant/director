package event

// tolerant.go is a read-only variant of the store's reader for a diagnostic
// (`director doctor`): the same scanner, buffer limit, line splitting, blank-line
// skip and missing-log rule as scan (store.go), except that a line that does not
// parse is recorded and skipped instead of ending the read, and that the events
// are handed to a visitor one at a time and kept by nobody: a diagnostic needs an
// aggregate of a log, and a log may be far larger than is worth holding. ReadAll
// and the writer are untouched; only constants and helpers are shared.

import (
	"bufio"
	"bytes"
	"fmt"
	"io"
	"os"
)

// TolerantScan is what ScanTolerant counted in a log. The events themselves went
// to the visitor.
type TolerantScan struct {
	Bad      int // how many lines did not parse
	FirstBad int // the 1-based number of the first of them, 0 when there is none
}

// ScanTolerant reads the whole log and calls visit with each line that parses, in
// file order, counting the ones that do not. It retains no event: a visitor that
// wants one keeps it. A log that is truly absent is an empty scan (see
// logTrulyAbsent); one that cannot be opened is an error with no visits. When the
// read stops early, on a line over the scanner's limit or on an I/O error, the
// error is returned after every event parsed before it has been visited, and Bad
// and FirstBad cover the lines before the stop. A visitor that returns an error
// ends the scan; ScanTolerant returns that error as it is. It never writes.
//
// It opens the log, so a caller that cannot afford to block on a path that is not
// a regular file (a FIFO hangs the open) checks that first: the store's own
// reader does not, and this one matches it.
func (s *Store) ScanTolerant(visit func(Event) error) (TolerantScan, error) {
	if err := CheckKeySegment(s.repoKey); err != nil {
		return TolerantScan{}, fmt.Errorf("store: refusing to read: %w", err)
	}
	f, err := os.Open(s.Path())
	if err != nil {
		if logTrulyAbsent(s.Path(), err) {
			return TolerantScan{}, nil
		}
		return TolerantScan{}, fmt.Errorf("store: open log %s: %w", s.Path(), err)
	}
	defer f.Close()
	return scanTolerant(f, s.Path(), visit)
}

// PathTrulyAbsent reports whether err, the error of opening or statting path,
// means nothing is there, by the store's own rule (logTrulyAbsent): the path
// itself must be nothing, and the nearest ancestor that exists must be a real
// directory, so a dangling symlink at the path or above it, an ancestor that is a
// file, or an error that is not a plain "not found" is a broken surface and not an
// absence. It is exported so that whoever makes the same decision about another
// path (the fleet rows, the projects directory, the health log, an installed copy)
// decides it the same way, without a second implementation.
func PathTrulyAbsent(path string, err error) bool { return logTrulyAbsent(path, err) }

// scanTolerant is the loop of ScanTolerant over r, split out so a test can feed
// it a reader that fails. path only names the log in the error.
func scanTolerant(r io.Reader, path string, visit func(Event) error) (TolerantScan, error) {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 64*1024), maxLineBytes)
	// ScanLines, as the store has it, noting whether the token it just returned
	// ended at the end of the input and not at a newline.
	unterminated := false
	sc.Split(func(data []byte, atEOF bool) (int, []byte, error) {
		advance, token, err := bufio.ScanLines(data, atEOF)
		unterminated = token != nil && bytes.IndexByte(data[:advance], '\n') < 0
		return advance, token, err
	})

	var out TolerantScan
	lineNo := 0
	for sc.Scan() {
		lineNo++
		raw := sc.Bytes()
		if len(raw) == 0 {
			continue // tolerate a trailing/blank line
		}
		ev, err := Unmarshal(raw)
		if err != nil {
			if unterminated && sc.Err() != nil {
				// The bytes that arrived before a read error come out of the scanner as
				// one last token, as if the log ended there. Failing to parse them is
				// the read error's doing, not a bad line: it is returned below, and
				// counting them would report a bad line that is not in the log.
				break
			}
			out.Bad++
			if out.FirstBad == 0 {
				out.FirstBad = lineNo
			}
			continue
		}
		if err := visit(ev); err != nil {
			return out, err
		}
	}
	if err := sc.Err(); err != nil {
		return out, fmt.Errorf("store: read log %s: %w", path, err)
	}
	return out, nil
}
