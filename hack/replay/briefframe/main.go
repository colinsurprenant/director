// Command briefframe tells the legacy replay (hack/replay/legacy.sh) what it
// needs to know about a hub copy before it rewrites any brief or digest line. Like the
// replay, it describes the brief of the releases up to v1.28; later ones end the
// CHARTER at "## needs you" and print an id on each entry's line.
//
//	briefframe <projects dir>
//
// For every project directory under <projects dir>, in ascending byte order, it
// prints one "<key>\t<n>" line, where n is the number of lines the project's
// brief holds between "## outlook" and "## where we are": the CHARTER text, which
// is the user's own and may contain headings and marker-shaped lines, or the one
// stub line. The count is made the way internal/render's charterOutlook makes the
// text: the file read whole, trailing newlines trimmed, and the stub when the file
// cannot be read or what is left is blank by strings.TrimSpace (Unicode white
// space, a no-break space included). It is restated here and not imported, so the
// replay's expectation shares no code with the brief it checks, and a test pins
// the count against the real brief.
//
// It also refuses a hub it cannot give a trustworthy frame for: if any event of a
// project's log has a newline in a field that the digest or the brief prints raw,
// that value can forge the lines the replay walks, so the permitted deltas cannot
// be asserted for that project. It prints the project, the line and the field to
// stderr and exits 1, before anything is rewritten. The fields guarded are the
// three render.go and brief.go print without collapsing them:
//
//   - id: the ULID that leads every open-item, handoff and decision line of the
//     digest (a reused or hand-made id need not be a ULID);
//   - workstream: the "[ws]" of a handoff line, in the digest and the brief, and
//     the names of the brief's age line;
//   - area: the "[area]" tag of a decision line of the digest.
//
// Everything else an event prints is safe: the body goes through oneLine (which
// turns every control character into a space) and headline, the date through dateTag (which
// keeps only a validated YYYY-MM-DD), the risk is compared with a constant, and
// the remaining fields (refs, status, type, addressed_to, promoted_to) are not
// printed by either view.
package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// outlookLines is the number of lines charterOutlook's text holds for the
// CHARTER.md at path: 1 for the stub, else the lines of the trimmed text.
func outlookLines(path string) int {
	data, err := os.ReadFile(path)
	if err != nil {
		return 1
	}
	text := strings.TrimRight(string(data), "\n")
	if strings.TrimSpace(text) == "" {
		return 1
	}
	return strings.Count(text, "\n") + 1
}

// newlineField returns the 1-based number of the first line of the log at path
// whose event has a newline in one of the raw-printed fields (see the package
// comment), and the field's name; 0 and "" when none has. A log that does not
// exist has none (the old binary the replay runs first fails loudly on a broken
// one). A line that is not JSON is an error: the replay has already refused such
// logs, and guessing here would hide a real problem.
func newlineField(path string) (int, string, error) {
	f, err := os.Open(path)
	if err != nil {
		if os.IsNotExist(err) {
			return 0, "", nil
		}
		return 0, "", err
	}
	defer f.Close()
	r := bufio.NewReader(f)
	for lineNo := 1; ; lineNo++ {
		raw, rerr := r.ReadBytes('\n')
		if raw = bytes.TrimSpace(raw); len(raw) > 0 {
			var ev struct {
				ID         string `json:"id"`
				Workstream string `json:"workstream"`
				Area       string `json:"area"`
			}
			if err := json.Unmarshal(raw, &ev); err != nil {
				return 0, "", fmt.Errorf("line %d is not JSON: %w", lineNo, err)
			}
			for _, field := range []struct{ name, value string }{{"id", ev.ID}, {"workstream", ev.Workstream}, {"area", ev.Area}} {
				if strings.Contains(field.value, "\n") {
					return lineNo, field.name, nil
				}
			}
		}
		if rerr == io.EOF {
			return 0, "", nil
		}
		if rerr != nil {
			return 0, "", rerr
		}
	}
}

// frame returns the "<key>\t<n>" rows for the projects under dir.
func frame(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var keys []string
	for _, e := range entries {
		if e.IsDir() {
			keys = append(keys, e.Name())
		}
	}
	sort.Strings(keys)
	rows := make([]string, 0, len(keys))
	for _, key := range keys {
		line, field, err := newlineField(filepath.Join(dir, key, "log.ndjson"))
		if err != nil {
			return nil, fmt.Errorf("project %q: %w", key, err)
		}
		if line != 0 {
			return nil, fmt.Errorf("project %q: line %d of its log has a newline in its %q field, which the digest and the brief print raw and which can forge the lines the replay walks; the permitted deltas cannot be asserted for this project", key, line, field)
		}
		rows = append(rows, fmt.Sprintf("%s\t%d", key, outlookLines(filepath.Join(dir, key, "CHARTER.md"))))
	}
	return rows, nil
}

func main() {
	if len(os.Args) != 2 {
		fmt.Fprintln(os.Stderr, "usage: briefframe <projects dir>")
		os.Exit(2)
	}
	rows, err := frame(os.Args[1])
	if err != nil {
		fmt.Fprintf(os.Stderr, "briefframe: %v\n", err)
		os.Exit(1)
	}
	for _, r := range rows {
		fmt.Println(r)
	}
}
