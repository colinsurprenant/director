package main

import (
	"bytes"
	"fmt"
	"strings"
	"testing"

	"github.com/colinsurprenant/director/internal/event"
)

const (
	idA = "01K00000000000000000000001"
	idB = "01K00000000000000000000002"
	idC = "01K00000000000000000000003"
)

func list(t *testing.T, log string) (string, error) {
	t.Helper()
	var out bytes.Buffer
	err := run(strings.NewReader(log), &out)
	return out.String(), err
}

// TestListsEveryShapeTheParserReadsAsAHandoff is the finding this helper exists
// for: text matching on `"type":"handoff"` missed every spelling below except
// the first.
func TestListsEveryShapeTheParserReadsAsAHandoff(t *testing.T) {
	log := strings.Join([]string{
		`{"id":"` + idA + `","schema_version":1,"type":"handoff","workstream":"w","body":"writer's shape"}`,
		`{"id":"` + idB + `","schema_version":1,"type": "handoff","workstream":"w","body":"a space after the colon"}`,
		`{ "type" : "handoff" , "id" : "` + idC + `", "workstream":"w"}`,
		`{"workstream":"w","type":"handoff","id":"` + idA + `"}`,
		`{"ID":"` + idB + `","TYPE":"handoff"}`,
		`{"id":"` + idC + `","type":"note","body":"it says \"type\":\"handoff\" in its body"}`,
		`{"id":"` + idC + `","type":"decision"}`,
		`{"id":"` + idC + `","type":"Handoff"}`,
	}, "\n") + "\n"
	got, err := list(t, log)
	if err != nil {
		t.Fatal(err)
	}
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
		`{"ID":"` + idA + `","Type":"handoff"}`,
		`{"id":"` + idA + `","type":"note","body":"\"type\":\"handoff\""}`,
		`{"id":"` + idB + `","type":"open-item","status":"open"}`,
		`{"id":"` + idC + `","type":"decision","refs":["` + idA + `"]}`,
		`{"id":"` + idC + `","type":"handoff ","workstream":"w"}`,
		`{"id":"` + idC + `","type":"HANDOFF"}`,
		``,
		`{"id":"` + idC + `","type":"handoff","type":"note"}`,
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
	got, err := list(t, strings.Join(corpus, "\n")+"\n")
	if err != nil {
		t.Fatal(err)
	}
	if got != want.String() {
		t.Errorf("helper lists\n%q\nthe store's parser reads handoffs at\n%q", got, want.String())
	}
}

func TestBlankLinesCountButAreSkippedAndEndingsVary(t *testing.T) {
	// A blank line takes a line number and is skipped (as the store does); a CRLF
	// ending and a missing final newline do not hide a line.
	log := `{"id":"` + idA + `","type":"handoff"}` + "\r\n" + "\n" + `{"id":"` + idB + `","type":"handoff"}`
	got, err := list(t, log)
	if err != nil {
		t.Fatal(err)
	}
	if want := fmt.Sprintf("1\t%s\n3\t%s\n", idA, idB); got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	if got, err := list(t, ""); err != nil || got != "" {
		t.Errorf("empty log: %q, %v; want nothing and no error", got, err)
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
			_, err := list(t, tt.log)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("err = %v, want one naming %q", err, tt.want)
			}
		})
	}
	// A non-handoff with an odd id is not the replay's business: no show runs on it.
	if got, err := list(t, `{"id":"x","type":"note"}`+"\n"); err != nil || got != "" {
		t.Errorf("note with a short id: %q, %v; want nothing and no error", got, err)
	}
}

func TestLongLineIsNotDropped(t *testing.T) {
	// Well past bufio's default token limit: it is listed, not lost.
	body := strings.Repeat("x", 3<<20)
	got, err := list(t, `{"id":"`+idA+`","type":"handoff","body":"`+body+`"}`+"\n")
	if err != nil {
		t.Fatal(err)
	}
	if want := "1\t" + idA + "\n"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}
