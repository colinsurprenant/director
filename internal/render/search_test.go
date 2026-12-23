package render

import (
	"encoding/json"
	"fmt"
	"math/rand"
	"slices"
	"strings"
	"testing"

	"github.com/colinsurprenant/director/internal/event"
)

// sid is a fixed, ordered ULID-shaped id: the goldens below spell it out.
func sid(n int) string { return fmt.Sprintf("01K%023d", n) }

// searchLog holds every kind in every lifecycle, both markers included.
func searchLog() []event.Event {
	events := []event.Event{
		{ID: sid(1), Type: event.KindDecision, Workstream: "api-main", Area: "release", Body: "ship the adapter weekly"},
		{ID: sid(2), Type: event.KindDecision, Workstream: "api-main", Area: "release", Body: "ship the adapter monthly"},
		{ID: sid(3), Type: event.KindDecision, Workstream: "api-main", Area: "ci", Body: "cache modules between runs"},
		{ID: sid(4), Type: event.KindOpenItem, Status: event.StatusOpen, Workstream: "api-main", Area: "ci", Body: "flaky adapter test on arm"},
		{ID: sid(5), Type: event.KindOpenItem, Status: event.StatusOpen, Workstream: "api-main", Area: "ci", Body: "pin the runner image"},
		{ID: sid(6), Type: event.KindNote, Workstream: "billing", Body: "the adapter was measured at 40 ms"},
		{ID: sid(7), Type: event.KindHandoff, Workstream: "billing", Body: "TASK: invoices · NEXT: rounding"},
		{ID: sid(8), Type: event.KindHandoff, Workstream: "billing", Refs: []string{sid(7)}, Body: "TASK: invoices · NEXT: currencies"},
		{ID: sid(9), Type: event.KindHandoff, Workstream: "docs", Body: "TASK: guide · NEXT: publish"},
		{ID: sid(10), Type: event.KindDecision, Workstream: "api-main", Area: "release", Refs: []string{sid(1)}, Body: "ship on demand instead"},
		{ID: sid(11), Type: event.KindDecision, Status: event.StatusPromoted, PromotedTo: "docs/adr/0007-cache.md", Workstream: "api-main", Refs: []string{sid(3)}, Body: "promoted (1 decision)"},
		{ID: sid(12), Type: event.KindOpenItem, Status: event.StatusClosed, Workstream: "api-main", Refs: []string{sid(4)}},
		{ID: sid(13), Type: event.KindNote, Workstream: "docs", Refs: []string{sid(9)}, Body: "guide published"},
	}
	for i := range events {
		events[i].SchemaVersion = event.SchemaV2
		events[i].TS = fmt.Sprintf("2026-09-%02dT12:00:00Z", i+1)
	}
	return events
}

func search(events []event.Event, q SearchQuery, words ...string) SearchResult {
	q.Terms = SearchTerms(words)
	if q.Limit == 0 {
		q.Limit = 100
	}
	return Search(Fold(events), events, q)
}

func hitIDs(res SearchResult) []string {
	ids := make([]string, len(res.Hits))
	for i, h := range res.Hits {
		ids[i] = h.Event.ID
	}
	return ids
}

func TestSearchTextGolden(t *testing.T) {
	got := SearchText(search(searchLog(), SearchQuery{Kinds: []event.Kind{event.KindDecision, event.KindOpenItem, event.KindHandoff, event.KindNote}}))
	want := `12 hits

01K00000000000000000000013 note recorded (2026-09-13) docs
  guide published
01K00000000000000000000011 decision active (2026-09-11) api-main
  promoted (1 decision)
01K00000000000000000000010 decision active (2026-09-10) [release] api-main
  ship on demand instead
01K00000000000000000000009 handoff concluded by 01K00000000000000000000013 (2026-09-09) docs
  TASK: guide · NEXT: publish
01K00000000000000000000008 handoff resumable (2026-09-08) billing
  TASK: invoices · NEXT: currencies
01K00000000000000000000007 handoff superseded by 01K00000000000000000000008 (2026-09-07) billing
  TASK: invoices · NEXT: rounding
01K00000000000000000000006 note recorded (2026-09-06) billing
  the adapter was measured at 40 ms
01K00000000000000000000005 open-item open (2026-09-05) [ci] api-main
  pin the runner image
01K00000000000000000000004 open-item closed by 01K00000000000000000000012 (2026-09-04) [ci] api-main
  flaky adapter test on arm
01K00000000000000000000003 decision promoted by 01K00000000000000000000011 to docs/adr/0007-cache.md (2026-09-03) [ci] api-main
  cache modules between runs
01K00000000000000000000002 decision active (2026-09-02) [release] api-main
  ship the adapter monthly
01K00000000000000000000001 decision superseded by 01K00000000000000000000010 (2026-09-01) [release] api-main
  ship the adapter weekly

` + "`director show <ulid>` prints one in full.\n"
	if got != want {
		t.Errorf("text listing:\n--- want ---\n%s\n--- got ---\n%s", want, got)
	}

	got = SearchText(search(searchLog(), SearchQuery{Limit: 1}, "adapter", "Arm", "nowhere"))
	want = `terms: adapter 4 · arm 1 · nowhere 0
4 hits, showing 1 (--limit <n> for more)

01K00000000000000000000004 open-item closed by 01K00000000000000000000012 (2026-09-04) [ci] api-main
  flaky adapter test on arm

` + "`director show <ulid>` prints one in full.\n"
	if got != want {
		t.Errorf("text search:\n--- want ---\n%s\n--- got ---\n%s", want, got)
	}

	if got, want := SearchText(search(searchLog(), SearchQuery{}, "nowhere")), "terms: nowhere 0\n0 hits\n"; got != want {
		t.Errorf("no hits: got %q, want %q", got, want)
	}
}

func TestSearchJSONGolden(t *testing.T) {
	out, err := SearchJSON(search(searchLog(), SearchQuery{}, "weekly", "nowhere"), "widget")
	if err != nil {
		t.Fatal(err)
	}
	// One event of 12 holds "weekly": weight 1 + floor(log2 12) = 4. Its text is
	// 23+7+8+0+0 bytes and the 4 newlines between: 42. The 12 texts hold 485.
	// 1000·4·10·485·1 / (485·13 + 9·42·12) = 1789.
	want := `{
  "schema_version": 1,
  "project": "widget",
  "terms": [
    {
      "term": "weekly",
      "events": 1
    },
    {
      "term": "nowhere",
      "events": 0
    }
  ],
  "total": 1,
  "hits": [
    {
      "score": 1789,
      "matched": [
        "weekly"
      ],
      "record": {
        "lifecycle": "superseded",
        "retired_by": "01K00000000000000000000010",
        "event": {
          "id": "01K00000000000000000000001",
          "schema_version": 2,
          "type": "decision",
          "workstream": "api-main",
          "area": "release",
          "ts": "2026-09-01T12:00:00Z",
          "body": "ship the adapter weekly"
        }
      }
    }
  ]
}
`
	if string(out) != want {
		t.Errorf("JSON search:\n--- want ---\n%s\n--- got ---\n%s", want, out)
	}

	out, err = SearchJSON(search(searchLog(), SearchQuery{}, "nowhere"), "widget")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(out), `"hits": []`) {
		t.Errorf("no hits must serialize as [], got:\n%s", out)
	}
}

// Every record carries what `show --json` carries for the same event.
func TestSearchJSONRecordMatchesShow(t *testing.T) {
	events := searchLog()
	proj := Fold(events)
	for _, hit := range search(events, SearchQuery{Workstream: "api-main"}).Hits {
		shown, err := ShowJSON(proj, "widget", hit.Event)
		if err != nil {
			t.Fatal(err)
		}
		var want JSONEvent
		if err := json.Unmarshal(shown, &want); err != nil {
			t.Fatal(err)
		}
		got, _ := json.Marshal(eventState(hit.Lifecycle, hit.Event))
		wantRecord, _ := json.Marshal(want.Record)
		if string(got) != string(wantRecord) {
			t.Errorf("record of %s:\n%s\nshow has:\n%s", hit.Event.ID, got, wantRecord)
		}
	}
}

// A log whose lines a git merge reordered answers the same bytes.
func TestSearchIgnoresLineOrder(t *testing.T) {
	events := searchLog()
	queries := []SearchQuery{{}, {Live: true}, {Kinds: []event.Kind{event.KindDecision}}}
	for seed := int64(0); seed < 20; seed++ {
		shuffled := slices.Clone(events)
		rand.New(rand.NewSource(seed)).Shuffle(len(shuffled), func(i, j int) { shuffled[i], shuffled[j] = shuffled[j], shuffled[i] })
		for _, q := range queries {
			for _, words := range [][]string{nil, {"adapter"}, {"the", "ship", "ci"}} {
				if got, want := SearchText(search(shuffled, q, words...)), SearchText(search(events, q, words...)); got != want {
					t.Fatalf("seed %d, words %v: output depends on line order\n--- want ---\n%s\n--- got ---\n%s", seed, words, want, got)
				}
			}
		}
	}
}

func TestSearchMatchesEveryNamingField(t *testing.T) {
	tests := []struct {
		name string
		word string
		want []string
	}{
		{"body, any case", "ADAPTER", []string{sid(6), sid(4), sid(2), sid(1)}},
		{"part of a word", "invoic", []string{sid(8), sid(7)}},
		{"area", "release", []string{sid(10), sid(2), sid(1)}},
		{"workstream", "billing", []string{sid(8), sid(7), sid(6)}},
		{"promoted_to", "adr/0007", []string{sid(11)}},
		{"id prefix, and what refers to it", sid(9), []string{sid(13), sid(9)}},
		{"a closed item, not its empty close-marker", sid(4), []string{sid(4)}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := hitIDs(search(searchLog(), SearchQuery{}, tt.word))
			slices.Sort(got)
			slices.Sort(tt.want)
			if !slices.Equal(got, tt.want) {
				t.Errorf("hits = %v, want %v", got, tt.want)
			}
		})
	}
	// Ids are random letters: only the beginning of one counts as a match.
	random := []event.Event{{ID: "01KQAQAQAQA000000000000QA1", Type: event.KindNote, Workstream: "w", Refs: []string{"01KQAZ00000000000000000QA2"}, Body: "x"}}
	for word, want := range map[string]int{"qa": 0, "qaqaqa": 0, "01kqa": 0, "01kqaq": 1, "01KQAZ00000000000000000QA2": 1} {
		if got := search(random, SearchQuery{}, word); got.Total != want || got.Terms[0].Events != want {
			t.Errorf("%q matched %d events (counted %d), want %d", word, got.Total, got.Terms[0].Events, want)
		}
	}
	lower := []event.Event{{ID: sid(1), Type: event.KindNote, Workstream: "w", Refs: []string{strings.ToLower("01KQAZ00000000000000000QA2")}, Body: "x"}}
	if got := hitIDs(search(lower, SearchQuery{}, "01KQAZ")); len(got) != 1 {
		t.Errorf("a ref stored in lower case is out of reach")
	}
	addressed := []event.Event{{ID: sid(1), Type: event.KindNote, Workstream: "a", AddressedTo: "billing", Body: "x"}}
	if got := hitIDs(search(addressed, SearchQuery{}, "billing")); len(got) != 1 {
		t.Errorf("addressed_to is not searched")
	}
	// Two fields side by side are not one text.
	if got := hitIDs(search(searchLog(), SearchQuery{}, "weeklyrelease")); len(got) != 0 {
		t.Errorf("a term matched across two fields: %v", got)
	}
}

func TestSearchFilters(t *testing.T) {
	tests := []struct {
		name  string
		q     SearchQuery
		words []string
		want  []string
	}{
		{"kind", SearchQuery{Kinds: []event.Kind{event.KindNote}}, nil, []string{sid(13), sid(6)}},
		{"two kinds", SearchQuery{Kinds: []event.Kind{event.KindNote, event.KindOpenItem}}, nil, []string{sid(13), sid(6), sid(5), sid(4)}},
		{"area, whole and any case", SearchQuery{Area: "CI"}, nil, []string{sid(5), sid(4), sid(3)}},
		{"area with stray spaces", SearchQuery{Area: " ci "}, nil, []string{sid(5), sid(4), sid(3)}},
		{"area is not a substring", SearchQuery{Area: "rel"}, nil, nil},
		{"workstream", SearchQuery{Workstream: "Billing"}, nil, []string{sid(8), sid(7), sid(6)}},
		{"live, newest first", SearchQuery{Live: true}, nil, []string{sid(13), sid(11), sid(10), sid(8), sid(6), sid(5), sid(2)}},
		{"filters combine with words", SearchQuery{Live: true, Kinds: []event.Kind{event.KindDecision}}, []string{"adapter"}, []string{sid(2)}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := hitIDs(search(searchLog(), tt.q, tt.words...)); !slices.Equal(got, tt.want) {
				t.Errorf("hits = %v, want %v", got, tt.want)
			}
		})
	}
	spaced := []event.Event{{ID: sid(1), Type: event.KindNote, Workstream: "w", Area: " hooks", Body: "x"}}
	if got := hitIDs(search(spaced, SearchQuery{Area: "hooks"})); len(got) != 1 {
		t.Errorf("an area stored with a leading space is out of reach")
	}
	// The counts describe the log, not the filter: they tell a rare word from a
	// common one.
	if res := search(searchLog(), SearchQuery{Kinds: []event.Kind{event.KindNote}}, "adapter"); res.Terms[0].Events != 4 || res.Total != 1 {
		t.Errorf("counts = %+v total %d, want adapter in 4 events and 1 hit", res.Terms, res.Total)
	}
}

func TestSearchOrder(t *testing.T) {
	note := func(n int, body string) event.Event {
		return event.Event{ID: sid(n), SchemaVersion: event.SchemaV2, Type: event.KindNote, Workstream: "w", Body: body}
	}
	filler := func(from, n int) []event.Event {
		var out []event.Event
		for i := range n {
			out = append(out, note(from+i, "common words here"))
		}
		return out
	}

	t.Run("a rare word beats a common one", func(t *testing.T) {
		events := append(filler(10, 20), note(1, "unusual word here"))
		if got := hitIDs(search(events, SearchQuery{}, "common", "unusual")); got[0] != sid(1) {
			t.Errorf("first hit = %s, want the event with the rare word", got[0])
		}
	})
	t.Run("a short event beats a long one that also mentions the word", func(t *testing.T) {
		events := append(filler(10, 20),
			note(1, "the parser decision"),
			note(2, "the parser and "+strings.Repeat("everything else that went on ", 40)))
		if got := hitIDs(search(events, SearchQuery{}, "parser")); !slices.Equal(got, []string{sid(1), sid(2)}) {
			t.Errorf("hits = %v, want the short event first though it is older", got)
		}
	})
	t.Run("a repeated word adds less than a second word", func(t *testing.T) {
		events := append(filler(10, 20),
			note(1, "parser parser parser parser"),
			note(2, "parser lexer and some words"),
			note(3, "lexer parser and some words"))
		if got := hitIDs(search(events, SearchQuery{}, "parser", "lexer")); !slices.Equal(got, []string{sid(3), sid(2), sid(1)}) {
			t.Errorf("hits = %v", got)
		}
	})
	// The mean length here is 44.5. Rounded before the division, it would score
	// these two apart and put the retired one first.
	t.Run("the average is not rounded", func(t *testing.T) {
		for _, tt := range []struct{ count, length int64 }{{3, 36}, {4, 53}} {
			if got := matchScore(1, tt.count, tt.length, 36+53, 2); got != 744 {
				t.Errorf("matchScore(count %d, length %d) = %d, want 744", tt.count, tt.length, got)
			}
		}
	})
	t.Run("a huge log does not overflow", func(t *testing.T) {
		const body, events = 64 << 10, 200_000 // the longest body emit accepts, 13 GB of them
		rare := matchScore(18, body, body, body*events, events)
		common := matchScore(1, body, body, body*events, events)
		if common <= 0 || rare <= common || rare > 18_000 {
			t.Errorf("rare term scores %d, common %d", rare, common)
		}
	})
	t.Run("equal scores: live first, then newest", func(t *testing.T) {
		decision := func(n int, body string, refs ...string) event.Event {
			return event.Event{ID: sid(n), SchemaVersion: event.SchemaV2, Type: event.KindDecision, Workstream: "w", Refs: refs, Body: body}
		}
		events := []event.Event{
			decision(1, "use the parser"), decision(2, "use the parser"),
			decision(3, "use the parser"), decision(4, "drop it", sid(3)),
		}
		if got := hitIDs(search(events, SearchQuery{}, "parser")); !slices.Equal(got, []string{sid(2), sid(1), sid(3)}) {
			t.Errorf("hits = %v, want the superseded %s last", got, sid(3))
		}
	})
}

func TestSearchTerms(t *testing.T) {
	got := SearchTerms([]string{"Merge  adapter", "MERGE", " ", "ci"})
	if want := []string{"merge", "adapter", "ci"}; !slices.Equal(got, want) {
		t.Errorf("SearchTerms = %q, want %q", got, want)
	}
}

func TestSearchSnippet(t *testing.T) {
	counts := map[string]int{"needle": 1, "common": 9}
	pad := strings.Repeat("é", 300) // two bytes a rune: a byte offset would cut wrong

	if got := snippet("a short body\nof two lines", []string{"two"}, counts); got != "a short body of two lines" {
		t.Errorf("short body = %q", got)
	}
	got := snippet("common "+pad+"needle"+pad, []string{"common", "needle"}, counts)
	want := "…" + strings.Repeat("é", 60) + "needle" + strings.Repeat("é", 134) + "…"
	if got != want {
		t.Errorf("snippet around the rarest term:\n%s\nwant:\n%s", got, want)
	}
	if got := snippet(pad+"needle", []string{"needle"}, counts); got != "…"+strings.Repeat("é", 194)+"needle" {
		t.Errorf("match at the end = %q", got)
	}
	if got := snippet(pad, []string{"elsewhere"}, counts); got != strings.Repeat("é", 200)+"…" {
		t.Errorf("match outside the body = %q", got)
	}
	// İ lower-cases to a different byte length.
	if got := snippet(strings.Repeat("İ", 300)+"needle", []string{"needle"}, counts); !strings.HasSuffix(got, "İneedle") {
		t.Errorf("offset drifted through lower-casing: %q", got)
	}
}

// A stored field cannot forge a line of the output.
func TestSearchTextStripsControlCharacters(t *testing.T) {
	events := []event.Event{{ID: sid(1), Type: event.KindNote, Workstream: "w\nx", Area: "a\x1b[31m", Body: "one\ntwo\x07"}}
	got := SearchText(search(events, SearchQuery{}, "one"))
	if strings.Contains(got, "\x1b") || strings.Contains(got, "\x07") || !strings.Contains(got, " w x\n  one two\n") {
		t.Errorf("control characters reached the output: %q", got)
	}
}

// Text degrades on an event the fold cannot place; JSON refuses, as show does.
func TestSearchUnplaceableEvent(t *testing.T) {
	events := []event.Event{
		{ID: sid(1), Type: event.Kind("blocker"), Workstream: "w", Body: "stuck here"},
		{ID: sid(2), Type: event.KindNote, Workstream: "w", Body: "stuck here too"},
	}
	res := search(events, SearchQuery{}, "stuck")
	if got := SearchText(res); !strings.Contains(got, sid(1)+" blocker unknown w\n") {
		t.Errorf("text should print the event with an unknown lifecycle:\n%s", got)
	}
	if out, err := SearchJSON(res, "widget"); err == nil {
		t.Errorf("JSON should fail, got:\n%s", out)
	}
	if got := hitIDs(search(events, SearchQuery{Live: true}, "stuck")); !slices.Equal(got, []string{sid(2)}) {
		t.Errorf("--live = %v, want only the event known to be live", got)
	}
}
