// Command handoffids reads one project log for the legacy replay
// (hack/replay/legacy.sh), which runs `director show` on every handoff and must
// not claim to have compared more than it did.
//
//	handoffids <log.ndjson> <outdir>
//
// It writes two files into outdir:
//
//	lines   one "<line number>\t<id>" per log line that parses as a handoff, in
//	        file order, with the id in the canonical spelling `show` looks up
//	reused  one "H|-\t<id>\t<detail>" per id carried by MORE THAN ONE log line,
//	        of any type ("H" when one of the lines is a handoff)
//
// It reads the log the way the store does: each line is parsed as JSON (never
// matched as text, so `"type": "handoff"`, reordered keys and a differently
// cased key are found), a blank line is skipped, and a line longer than the
// store's limit is refused (the same bufio.Scanner and buffer, so the same
// boundary). Ids go through internal/id.Parse, the function `show` canonicalizes
// its argument with, so the replay asks `show` for exactly what `show` will look
// up. Apart from the standard library it imports only internal/id, the one seam
// over the ULID library (nothing else in the repo imports that library).
//
// Why reuse is reported: `show <id>` prints the FIRST event whose id equals the
// canonical spelling, so when two lines carry an id (a note X then a handoff X,
// or a handoff X twice) the later line is never shown, and a handoff among them
// is not covered by a show of that id. The replay cannot make `show` pick a
// line, so it names every such id and does not count its handoffs as shown. Ids
// are grouped by canonical spelling, which also flags a lowercase spelling next
// to an uppercase one (the fold sees two ids; `show` could reach only one): the
// report errs toward naming too much, never too little.
//
// Failure is loud and total, never a skipped line: a line that is not JSON, a
// line over the limit, a handoff whose id is not a valid ULID, or a handoff
// stored in a spelling `show` can never reach (it looks up the canonical
// spelling by exact match, so a lowercase handoff id would be answered by some
// other line, or by none) ends the run with the line number on stderr and exit
// status 1. Only an empty line is skipped, as the store skips it.
//
// A read error ends the run too, and is reported as what it is. bufio.Scanner
// hands over the bytes that arrived before a read error as one last token, as if
// the log ended there. That token is the front of a line the failure cut short,
// or a record whose newline never came: it is neither counted as a line nor
// parsed (so a JSON error on it cannot hide the read error, and the error is not
// reported against a line after it), and the message names the last complete
// line. The same bytes at a clean end of file are the log's last line, as the
// store reads them.
package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/colinsurprenant/director/internal/id"
)

// maxLineBytes is the store's limit on one log line (internal/event/store.go,
// maxLineBytes): a longer line makes every verb that reads the log fail. The test
// checks the boundary against the store itself.
const maxLineBytes = 1 << 20

// line carries the two fields of an event the replay needs. The tags match
// internal/event.Event's, and encoding/json matches them case-insensitively here
// just as it does there.
type line struct {
	ID   string `json:"id"`
	Type string `json:"type"`
}

// carrier is one log line that carries an id.
type carrier struct {
	n       int
	typ     string
	spelled string
}

// run reads the log in r, writing the handoff lines to lines and the ids carried
// by more than one line to reused.
func run(r io.Reader, lines, reused io.Writer) error {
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

	byULID := map[string][]carrier{} // canonical id -> its lines
	byRaw := map[string][]carrier{}  // an id that is not a ULID -> its lines
	handoffIDs := map[string]bool{}  // canonical ids with a handoff line

	n := 0
	for sc.Scan() {
		if unterminated && sc.Err() != nil {
			break // the bytes before a read error, not a line: the error is reported below
		}
		n++
		raw := sc.Bytes()
		if len(raw) == 0 {
			continue // the store tolerates a blank line
		}
		var l line
		if err := json.Unmarshal(raw, &l); err != nil {
			return fmt.Errorf("line %d is not an event the store can parse: %w", n, err)
		}
		canon, perr := id.Parse(l.ID)
		c := carrier{n: n, typ: l.Type, spelled: l.ID}
		if perr == nil {
			byULID[canon] = append(byULID[canon], c)
		} else {
			byRaw[l.ID] = append(byRaw[l.ID], c)
		}
		if l.Type != "handoff" {
			continue
		}
		if perr != nil {
			return fmt.Errorf("line %d is a handoff whose id %q is not a valid ULID, so `director show` cannot address it: %w", n, l.ID, perr)
		}
		if l.ID != canon {
			return fmt.Errorf("line %d is a handoff stored as %q, but `director show` looks an id up by its canonical spelling %q, by exact match, so it can never reach this line", n, l.ID, canon)
		}
		handoffIDs[canon] = true
		if _, err := fmt.Fprintf(lines, "%d\t%s\n", n, canon); err != nil {
			return err
		}
	}
	if err := sc.Err(); err != nil {
		// Only a line over the limit gets the limit's explanation; any other read
		// failure (an I/O error, a log that is a directory) is passed through as it
		// is, with the line it interrupted and the last line that was complete.
		if errors.Is(err, bufio.ErrTooLong) {
			return fmt.Errorf("line %d: %w (the store refuses a line over %d bytes, so every verb would fail on this log)", n+1, err, maxLineBytes)
		}
		if n == 0 {
			return fmt.Errorf("line 1: %w (no line was complete before it)", err)
		}
		return fmt.Errorf("line %d: %w (the last complete line is line %d)", n+1, err, n)
	}

	report := func(key, shown string, cs []carrier, handoff bool) error {
		var parts []string
		for _, c := range cs {
			p := fmt.Sprintf("line %d (%s)", c.n, strconv.Quote(c.typ))
			if c.spelled != key {
				p += " spelled " + strconv.Quote(c.spelled)
			}
			parts = append(parts, p)
		}
		mark := "-"
		if handoff {
			mark = "H"
		}
		_, err := fmt.Fprintf(reused, "%s\t%s\t%s\n", mark, shown, strings.Join(parts, ", "))
		return err
	}
	keys := make([]string, 0, len(byULID))
	for k, cs := range byULID {
		if len(cs) > 1 {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	for _, k := range keys {
		if err := report(k, k, byULID[k], handoffIDs[k]); err != nil {
			return err
		}
	}
	keys = keys[:0]
	for k, cs := range byRaw {
		if len(cs) > 1 {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	for _, k := range keys {
		// An id that is no ULID cannot be shown at all, and may hold any bytes: it
		// is named quoted, and never marked as a handoff (a handoff with such an id
		// already ended the run).
		if err := report(k, "(not a ULID) "+strconv.Quote(k), byRaw[k], false); err != nil {
			return err
		}
	}
	return nil
}

func main() {
	if len(os.Args) != 3 {
		fmt.Fprintln(os.Stderr, "usage: handoffids <log.ndjson> <outdir>")
		os.Exit(2)
	}
	if err := listLog(os.Args[1], os.Args[2]); err != nil {
		fmt.Fprintf(os.Stderr, "handoffids: %s: %v\n", os.Args[1], err)
		os.Exit(1)
	}
}

// listLog runs the helper on the log at path and writes lines and reused into dir.
func listLog(path, dir string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	lines, err := os.Create(filepath.Join(dir, "lines"))
	if err != nil {
		return err
	}
	reused, err := os.Create(filepath.Join(dir, "reused"))
	if err != nil {
		lines.Close()
		return err
	}
	return listInto(f, lines, reused)
}

// listInto runs the helper on r, writing into lines and reused and closing both.
// A failed close fails the run: output that may not have reached the disk is a
// listing the script would trust. Both files are closed whatever happened, and
// the first error is the one reported.
func listInto(r io.Reader, lines, reused io.WriteCloser) error {
	lw, rw := bufio.NewWriter(lines), bufio.NewWriter(reused)
	err := run(r, lw, rw)
	if err == nil {
		err = lw.Flush()
	}
	if err == nil {
		err = rw.Flush()
	}
	for _, out := range []struct {
		name string
		c    io.Closer
	}{{"lines", lines}, {"reused", reused}} {
		if cerr := out.c.Close(); cerr != nil && err == nil {
			err = fmt.Errorf("close %s: %w", out.name, cerr)
		}
	}
	return err
}
