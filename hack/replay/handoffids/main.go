// Command handoffids lists the handoff lines of one project log for the legacy
// replay (hack/replay/legacy.sh), which runs `director show` on every handoff
// and must not compare fewer than the log holds.
//
// It reads the log the way the store does, by parsing each line as JSON, never
// by matching text: a handoff written as `"type": "handoff"`, with its keys in
// another order, or with a differently cased key is a handoff to the parser and
// is listed. It uses only encoding/json, and decodes the two fields it needs
// through the same field tags internal/event.Event carries (the test checks the
// two agree on a corpus of line shapes).
//
// Output: one line per log line that parses as a handoff, `<line number>\t<id>`,
// in file order. A repeated id is listed once per line; the caller dedupes.
//
// Failure is loud and total, never a skipped line: a line that is not JSON, or a
// handoff whose id is not 26 ASCII letters and digits (so `show` could never
// address it, and it could not be named safely in a file or a command line),
// ends the run with the line number on stderr and exit status 1. Only an empty
// line is skipped, exactly as the store skips it.
package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"regexp"
)

// line carries the two fields of an event the replay needs. The tags match
// internal/event.Event's, and encoding/json matches them case-insensitively here
// just as it does there.
type line struct {
	ID   string `json:"id"`
	Type string `json:"type"`
}

var idShape = regexp.MustCompile(`^[0-9A-Za-z]{26}$`)

// run lists the handoff lines of the log in r on w.
func run(r io.Reader, w io.Writer) error {
	br := bufio.NewReader(r)
	for n := 1; ; n++ {
		raw, err := br.ReadBytes('\n')
		if len(raw) == 0 && err == io.EOF {
			return nil
		}
		if err != nil && err != io.EOF {
			return fmt.Errorf("line %d: read: %w", n, err)
		}
		// The store's scanner drops the line terminator and one trailing CR.
		if len(raw) > 0 && raw[len(raw)-1] == '\n' {
			raw = raw[:len(raw)-1]
		}
		if len(raw) > 0 && raw[len(raw)-1] == '\r' {
			raw = raw[:len(raw)-1]
		}
		if len(raw) == 0 {
			continue // the store tolerates a blank line
		}
		var l line
		if err := json.Unmarshal(raw, &l); err != nil {
			return fmt.Errorf("line %d is not an event the store can parse: %w", n, err)
		}
		if l.Type != "handoff" {
			continue
		}
		if !idShape.MatchString(l.ID) {
			return fmt.Errorf("line %d is a handoff whose id %q is not 26 letters and digits; `director show` cannot address it", n, l.ID)
		}
		if _, err := fmt.Fprintf(w, "%d\t%s\n", n, l.ID); err != nil {
			return err
		}
	}
}

func main() {
	if len(os.Args) != 2 {
		fmt.Fprintln(os.Stderr, "usage: handoffids <log.ndjson>")
		os.Exit(2)
	}
	f, err := os.Open(os.Args[1])
	if err != nil {
		fmt.Fprintf(os.Stderr, "handoffids: %v\n", err)
		os.Exit(1)
	}
	defer f.Close()
	out := bufio.NewWriter(os.Stdout)
	if err := run(f, out); err != nil {
		fmt.Fprintf(os.Stderr, "handoffids: %s: %v\n", os.Args[1], err)
		os.Exit(1)
	}
	if err := out.Flush(); err != nil {
		fmt.Fprintf(os.Stderr, "handoffids: %v\n", err)
		os.Exit(1)
	}
}
