// Command agelines computes, for the legacy replay (hack/replay/legacy.sh), the
// age line the brief must print for one project, from the OLD binary's own
// outputs and without any code of the binary under test.
//
//	agelines <render.json> <manifest.json>
//
// <render.json> is the old binary's `render --json --project <key>` output and
// <manifest.json> the manifest that render wrote. The project's positions are the
// surviving resume handoffs in the first (the old fold is the oracle, and the
// replay has already shown the new binary's render output identical to it); the
// newest event is the manifest's last_id. A position counts when the time in its
// ULID is 30 days or more before the time in the newest id. It prints the line
// the brief must carry after the project's positions, newline-terminated, or
// nothing when no position counts:
//
//	(K position(s) on [<ws>], [<ws>] have not moved for 30+ days while this project kept working; if finished, close each with the director close-out command, naming the workstream; the command's spelling depends on the harness)
//
// K counts positions; each workstream is named once, in ascending byte order. An
// id that does not parse is skipped, and when the newest id does not parse there
// is no line. A name is printed flattened, as the brief prints it: each control or
// line-breaking rune becomes one space, after the sort. The ULID time is decoded
// here by hand (Crockford base32 over the first ten characters), and the names are
// flattened by a local helper, not with internal/id or internal/render, so the
// replay's expectation shares no code with the brief it checks; a test pins the
// decode against the known values and against internal/id, and the flattening
// against render.NoControl.
package main

import (
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"strings"
	"unicode"
)

const (
	alphabet = "0123456789ABCDEFGHJKMNPQRSTVWXYZ"
	// staleMillis is 30 days. The brief's own constant is render.StaleAfter; this
	// is the replay's independent statement of the same rule.
	staleMillis = int64(30) * 24 * 3600 * 1000
)

// ulidMillis decodes the 48-bit millisecond timestamp of a ULID, strictly: 26
// bytes, every one an ASCII character of the Crockford alphabet (either case),
// and a first character of at most 7 (a larger one overflows 48 bits). Anything
// else is not an id and gets (0, false), as production skips it. The case fold is
// done byte by byte on ASCII: strings.ToUpper can change the length of a string
// that holds a non-ASCII letter (a long s, U+017F, upper-cases to S), which would
// leave fewer than 26 bytes to index.
func ulidMillis(s string) (int64, bool) {
	if len(s) != 26 {
		return 0, false
	}
	var up [26]byte
	for i := 0; i < 26; i++ {
		c := s[i]
		if c >= 'a' && c <= 'z' {
			c -= 'a' - 'A'
		}
		if strings.IndexByte(alphabet, c) < 0 { // a byte of 0x80 or more is never in it
			return 0, false
		}
		up[i] = c
	}
	if up[0] > '7' {
		return 0, false
	}
	var ms int64
	for i := 0; i < 10; i++ {
		ms = ms<<5 | int64(strings.IndexByte(alphabet, up[i]))
	}
	return ms, true
}

type renderJSON struct {
	ResumeHandoffs []struct {
		Workstream string `json:"workstream"`
		Handoffs   []struct {
			Event struct {
				ID string `json:"id"`
			} `json:"event"`
		} `json:"handoffs"`
	} `json:"resume_handoffs"`
}

type manifestJSON struct {
	LastID string `json:"last_id"`
}

func ageLine(render renderJSON, manifest manifestJSON) string {
	newest, ok := ulidMillis(manifest.LastID)
	if !ok {
		return ""
	}
	k := 0
	stale := map[string]bool{}
	for _, stack := range render.ResumeHandoffs {
		for _, h := range stack.Handoffs {
			ms, ok := ulidMillis(h.Event.ID)
			if !ok || newest-ms < staleMillis {
				continue
			}
			k++
			stale[stack.Workstream] = true
		}
	}
	if k == 0 {
		return ""
	}
	names := make([]string, 0, len(stale))
	for ws := range stale {
		names = append(names, ws)
	}
	sort.Strings(names)
	for i, ws := range names {
		names[i] = "[" + flatten(ws) + "]"
	}
	return fmt.Sprintf("(%d position(s) on %s have not moved for 30+ days while this project kept working; if finished, close each with the director close-out command, naming the workstream; the command's spelling depends on the harness)\n",
		k, strings.Join(names, ", "))
}

// flatten turns each rune of s for which unicode.IsControl is true, and U+2028 and
// U+2029, into one space, and changes nothing else (no trimming, no collapsing).
// It is what a stored workstream name goes through before the brief prints it, so
// a name written by another tool cannot break the line it is printed on.
func flatten(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || r == '\u2028' || r == '\u2029' {
			return ' '
		}
		return r
	}, s)
}

func readJSON(path string, into any) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	return json.Unmarshal(data, into)
}

func main() {
	if len(os.Args) != 3 {
		fmt.Fprintln(os.Stderr, "usage: agelines <render.json> <manifest.json>")
		os.Exit(2)
	}
	var render renderJSON
	var manifest manifestJSON
	if err := readJSON(os.Args[1], &render); err != nil {
		fmt.Fprintf(os.Stderr, "agelines: %s: %v\n", os.Args[1], err)
		os.Exit(1)
	}
	if err := readJSON(os.Args[2], &manifest); err != nil {
		fmt.Fprintf(os.Stderr, "agelines: %s: %v\n", os.Args[2], err)
		os.Exit(1)
	}
	fmt.Print(ageLine(render, manifest))
}
