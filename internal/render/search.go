package render

import (
	"fmt"
	"math/bits"
	"slices"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/colinsurprenant/director/internal/event"
	"github.com/colinsurprenant/director/internal/id"
)

// SearchDefaultLimit is how many hits a search shows unless told otherwise.
const SearchDefaultLimit = 10

// The snippet under a text hit, in runes: its size, and how much of it comes
// before the match.
const (
	snippetRunes = 200
	snippetLead  = 60
)

// lifecycleUnknown labels a text hit LifecycleOf cannot place. The JSON form
// has no such value: it fails instead, as `show --json` does.
const lifecycleUnknown = "unknown"

// SearchQuery selects events: the filters all have to hold, and at least one
// term has to match unless there are none.
type SearchQuery struct {
	Terms      []string     // from SearchTerms
	Kinds      []event.Kind // empty for every kind
	Area       string       // whole, any case; empty for every area
	Workstream string       // whole, any case; empty for every workstream
	Live       bool         // leave out what the fold has retired
	Limit      int          // hits kept; the total still counts the rest
}

// TermCount is how many searched events contain a term, before any filter. A
// reader sees from it which word is rare or absent, and rewords.
type TermCount struct {
	Term   string `json:"term"`
	Events int    `json:"events"`
}

// SearchHit is one matching event.
type SearchHit struct {
	Score        int64
	Matched      []string // the query's terms this event contains, in query order
	Event        event.Event
	Lifecycle    Lifecycle
	LifecycleErr error // why Lifecycle is empty, when LifecycleOf could not place the event
	Closing      Closing
}

func (h SearchHit) live() bool {
	return h.LifecycleErr == nil && h.Lifecycle.Retirement.By == "" && h.Lifecycle.State != StateResolutionMarker
}

// SearchResult is a search's answer. Total counts every hit, Hits holds the
// first Limit of them.
type SearchResult struct {
	Terms []TermCount
	Total int
	Hits  []SearchHit
}

// SearchTerms turns command-line words into terms: split on whitespace, lower
// case, duplicates dropped. Splitting inside an argument is deliberate. A quoted
// "merge adapter" taken as one phrase would answer zero hits on a log full of
// both words, and a reader takes zero hits for "nothing is recorded".
func SearchTerms(args []string) []string {
	var terms []string
	for _, arg := range args {
		for _, term := range strings.Fields(strings.ToLower(arg)) {
			if !slices.Contains(terms, term) {
				terms = append(terms, term)
			}
		}
	}
	return terms
}

// Search finds the events of a log that match q, best first, each with its
// lifecycle in proj (the fold of the same events). It is a function of the event
// set and the query alone: no clock, and whole numbers only, because Go may fuse
// floating-point operations differently per architecture and two machines would
// then order near-ties differently. The one exception is Fold's: events that
// share an id, which Store.Append refuses to write, keep their order in the log.
//
// A close-marker is not a hit of its own. What it says about an open-item is
// searched as part of that item, which is what a reader is after, and being almost
// empty the marker would outrank every real match on a workstream or area name.
func Search(proj Projection, events []event.Event, q SearchQuery) SearchResult {
	said := closingsOf(events)
	docs := make([]searchDoc, 0, len(events))
	var totalLen int64
	for _, ev := range events {
		if isCloseMarker(ev) {
			continue
		}
		d := newSearchDoc(ev, proj.Retired[ev.ID], said)
		totalLen += int64(len(d.text))
		docs = append(docs, d)
	}

	res := SearchResult{Terms: make([]TermCount, len(q.Terms))}
	weights := make([]int64, len(q.Terms))
	for i, term := range q.Terms {
		n := 0
		for _, d := range docs {
			if d.count(term) > 0 {
				n++
			}
		}
		res.Terms[i] = TermCount{Term: term, Events: n}
		if n > 0 {
			weights[i] = termWeight(len(docs), n)
		}
	}

	for _, d := range docs {
		if !q.passes(d.ev) {
			continue
		}
		hit := SearchHit{Event: d.ev, Closing: d.closing}
		for i, term := range q.Terms {
			count := d.count(term)
			if count == 0 {
				continue
			}
			hit.Matched = append(hit.Matched, term)
			hit.Score += matchScore(weights[i], int64(count), int64(len(d.text)), totalLen, int64(len(docs)))
		}
		if len(q.Terms) > 0 && len(hit.Matched) == 0 {
			continue
		}
		hit.Lifecycle, hit.LifecycleErr = LifecycleOf(proj, d.ev)
		if q.Live && !hit.live() {
			continue
		}
		res.Hits = append(res.Hits, hit)
	}

	sort.SliceStable(res.Hits, func(i, j int) bool {
		a, b := res.Hits[i], res.Hits[j]
		if a.Score != b.Score {
			return a.Score > b.Score
		}
		// Without terms the listing is purely newest first.
		if len(q.Terms) > 0 && a.live() != b.live() {
			return a.live()
		}
		return a.Event.ID > b.Event.ID
	})
	res.Total = len(res.Hits)
	if len(res.Hits) > q.Limit {
		res.Hits = res.Hits[:q.Limit]
	}
	return res
}

func (q SearchQuery) passes(ev event.Event) bool {
	return (len(q.Kinds) == 0 || slices.Contains(q.Kinds, ev.Type)) &&
		(q.Area == "" || sameName(q.Area, ev.Area)) &&
		(q.Workstream == "" || sameName(q.Workstream, ev.Workstream))
}

// sameName ignores surrounding spaces because emit stores --area with them.
func sameName(a, b string) bool {
	return strings.EqualFold(strings.TrimSpace(a), strings.TrimSpace(b))
}

// searchDoc is an event as the terms see it.
type searchDoc struct {
	ev      event.Event
	closing Closing
	text    string   // the body, the tags that name something and what a close says, lower case
	ids     []string // the event's own id, its refs, and for a closed item its close-marker and an id its work went to
}

func newSearchDoc(ev event.Event, r Retirement, said closings) searchDoc {
	// The newline keeps a term from matching across two fields.
	text := strings.Join([]string{ev.Body, ev.Area, ev.Workstream, ev.PromotedTo, ev.AddressedTo}, "\n")
	ids := append([]string{ev.ID}, ev.Refs...)
	if ev.Type == event.KindOpenItem && r.Verb == VerbClosed {
		ids = append(ids, r.By)
	}
	c := said.of(ev, r)
	if c.Reason != "" {
		text += "\n" + c.Reason
	}
	if to, err := id.Parse(c.To); err == nil {
		ids = append(ids, to)
	} else if c.To != "" {
		text += "\n" + c.To
	}
	return searchDoc{ev: ev, closing: c, text: strings.ToLower(text), ids: ids}
}

// count is how often term occurs in d. The ids are matched only by a term that
// can be the beginning of one: they are random letters, so a short word like
// "qa" turns up inside them by chance far more often than anyone writes it.
func (d searchDoc) count(term string) int {
	n := strings.Count(d.text, term)
	prefix, err := id.ParsePrefix(term)
	if err != nil {
		if prefix, err = id.Parse(term); err != nil {
			return n
		}
	}
	for _, ref := range d.ids {
		if strings.HasPrefix(ref, prefix) {
			n++
		}
	}
	return n
}

// termWeight is 1 + floor(log2(total/containing)): each halving of how many
// events contain a term makes it worth one more.
func termWeight(total, containing int) int64 {
	return int64(bits.Len(uint(total / containing)))
}

// matchScore is what one term adds to an event's score:
//
//	1000 · weight · count / (count + 0.3 + 0.9·length/average)
//
// rounded down. It is BM25's correction at its usual constants (k1 1.2, b 0.75).
// A match counts for less in a long event, which otherwise wins by touching on
// everything (a handoff is often several times longer than a decision), and a
// repeated term counts for a little more, never for more than 1000 · weight.
//
// average is totalLength/events, and the fraction is scaled by 10·totalLength so
// that the one division is the last step. The product it divides takes 128 bits:
// a word repeated through a very large log would overflow 64, and a wrapped
// score reverses the order.
func matchScore(weight, count, length, totalLength, events int64) int64 {
	hi, lo := bits.Mul64(uint64(1000*weight*10*count), uint64(totalLength))
	score, _ := bits.Div64(hi, lo, uint64(totalLength*(10*count+3)+9*length*events))
	return int64(score)
}

// SearchText is the text form of a search result.
func SearchText(res SearchResult) string {
	var b strings.Builder
	if len(res.Terms) > 0 {
		counts := make([]string, len(res.Terms))
		for i, t := range res.Terms {
			counts[i] = fmt.Sprintf("%s %d", NoControl(t.Term), t.Events)
		}
		fmt.Fprintf(&b, "terms: %s\n", strings.Join(counts, " · "))
	}
	noun := "hits"
	if res.Total == 1 {
		noun = "hit"
	}
	fmt.Fprintf(&b, "%d %s", res.Total, noun)
	if len(res.Hits) < res.Total {
		fmt.Fprintf(&b, ", showing %d (--limit <n> for more)", len(res.Hits))
	}
	b.WriteString("\n")
	if len(res.Hits) == 0 {
		return b.String()
	}

	events := make(map[string]int, len(res.Terms))
	for _, t := range res.Terms {
		events[t.Term] = t.Events
	}
	b.WriteString("\n")
	for _, hit := range res.Hits {
		ev := hit.Event
		fmt.Fprintf(&b, "%s %s %s %s", NoControl(ev.ID), NoControl(string(ev.Type)), hit.label(), dateTag(ev.TS))
		if ev.Area != "" {
			fmt.Fprintf(&b, "[%s] ", NoControl(ev.Area))
		}
		fmt.Fprintf(&b, "%s\n", NoControl(ev.Workstream))
		if s := snippet(ev.Body, hit.Matched, events); s != "" {
			fmt.Fprintf(&b, "  %s\n", s)
		}
		if hit.Closing.Reason != "" {
			fmt.Fprintf(&b, "  reason: %s\n", snippet(hit.Closing.Reason, hit.Matched, events))
		}
	}
	b.WriteString("\n`director show <ulid>` prints one in full.\n")
	return b.String()
}

// EventLine is ev on one line: id, kind, date, and at most max runes of its body.
func EventLine(ev event.Event, max int) string {
	return fmt.Sprintf("%s %s %s%s", NoControl(ev.ID), NoControl(string(ev.Type)), dateTag(ev.TS), headline(NoControl(ev.Body), max))
}

// label is the hit's lifecycle in the words of show's lifecycle line.
func (h SearchHit) label() string {
	if h.LifecycleErr != nil {
		return lifecycleUnknown
	}
	r := h.Lifecycle.Retirement
	if r.By == "" {
		return h.Lifecycle.State
	}
	return RetirementLabel(r, h.Closing)
}

// snippet is the part of body around the rarest matched term it holds (events
// says how many events contain each), or its start when it holds none.
func snippet(body string, matched []string, events map[string]int) string {
	body = strings.TrimSpace(NoControl(body))
	lower := strings.ToLower(body)
	at, rarest := 0, ""
	for _, term := range matched {
		i := strings.Index(lower, term)
		if i < 0 || (rarest != "" && events[term] >= events[rarest]) {
			continue
		}
		// ToLower maps rune by rune, so a rune offset holds in both strings
		// where a byte offset may not.
		at, rarest = utf8.RuneCountInString(lower[:i]), term
	}
	runes := []rune(body)
	if len(runes) <= snippetRunes {
		return body
	}
	start := min(max(at-snippetLead, 0), len(runes)-snippetRunes)
	end := start + snippetRunes
	s := strings.TrimSpace(string(runes[start:end]))
	if start > 0 {
		s = "…" + s
	}
	if end < len(runes) {
		s += "…"
	}
	return s
}
