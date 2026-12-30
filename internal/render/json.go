package render

import (
	"bytes"
	"encoding/json"
	"fmt"
	"unicode/utf8"

	"github.com/colinsurprenant/director/internal/event"
)

// JSONSchemaVersion versions the machine-readable render, show and search envelopes.
// It is independent of event.SchemaVersion: the event schema governs durable
// log records, while this version governs disposable read-model output.
const JSONSchemaVersion = 1

// EventState pairs an event's complete, untruncated record with its current
// folded lifecycle. Keeping the durable record nested makes its own schema
// version explicit and leaves room for projection metadata without changing
// the append-only event format.
//
// RetiredBy and PromotedTo carry the fold's Retirement for an event it has
// retired, so a consumer never has to re-derive who retired it (the implicit
// latest-wins rule has no ref to follow). They are empty for a live event, and
// so omitted, which is every record `render --json` lists. PromotedTo is the
// promote-marker's doc pointer, distinct from a marker's own Event.PromotedTo.
// Reason and ResolvedTo are what the close of an open-item says about it; a
// close-marker without a body, as resolve wrote them before, has neither.
type EventState struct {
	Lifecycle  string      `json:"lifecycle"`
	RetiredBy  string      `json:"retired_by,omitempty"`
	PromotedTo string      `json:"promoted_to,omitempty"`
	Reason     string      `json:"reason,omitempty"`
	ResolvedTo string      `json:"resolved_to,omitempty"`
	Event      event.Event `json:"event"`
}

// ResumeHandoffState is one workstream's surviving resume stack. A slice, not
// a JSON object keyed by workstream, gives consumers a fixed record shape and
// lets us state and test ordering directly.
type ResumeHandoffState struct {
	Workstream string       `json:"workstream"`
	Handoffs   []EventState `json:"handoffs"`
}

// JSONProjection is the machine-readable form of `director render`. It mirrors
// the live semantic sections of Digest, but carries complete event records.
//
// NewerSchemaEvents counts the events a newer director wrote, which this build
// folded by the nearest rules it knows (Projection.NewerSchema). A line that no
// longer parses fails the read instead (docs/architecture/08-crosscutting-concepts.md,
// "Additive-only schema"). It is omitted when zero, so the envelope of every log
// this build fully understands is unchanged, and the envelope's schema_version
// stays 1 (the field is additive).
type JSONProjection struct {
	SchemaVersion     int                  `json:"schema_version"`
	Project           string               `json:"project"`
	Decisions         []EventState         `json:"decisions"`
	OpenItems         []EventState         `json:"open_items"`
	ResumeHandoffs    []ResumeHandoffState `json:"resume_handoffs"`
	NewerSchemaEvents int                  `json:"newer_schema_events,omitempty"`
}

// JSONEvent is the machine-readable form of `director show`: one durable event
// plus its lifecycle in the projection built from the complete project log.
type JSONEvent struct {
	SchemaVersion int        `json:"schema_version"`
	Project       string     `json:"project"`
	Record        EventState `json:"record"`
}

// JSONSearch is the machine-readable form of `director search`. Total counts
// every hit; Hits holds the ones within the limit, best first.
type JSONSearch struct {
	SchemaVersion int             `json:"schema_version"`
	Project       string          `json:"project"`
	Terms         []TermCount     `json:"terms"`
	Total         int             `json:"total"`
	Hits          []JSONSearchHit `json:"hits"`
}

// JSONSearchHit is one hit: why it ranked where it did, and its full record.
type JSONSearchHit struct {
	Score   int64      `json:"score"`
	Matched []string   `json:"matched"`
	Record  EventState `json:"record"`
}

// ProjectionJSON serializes the live projection deterministically. Empty
// collections are always [] rather than null, so consumers do not need two
// representations for "no state".
func ProjectionJSON(proj Projection, repoKey string) ([]byte, error) {
	out := JSONProjection{
		SchemaVersion:     JSONSchemaVersion,
		Project:           repoKey,
		Decisions:         make([]EventState, 0, len(proj.Decisions)),
		OpenItems:         make([]EventState, 0, len(proj.OpenItems)),
		ResumeHandoffs:    make([]ResumeHandoffState, 0, len(proj.ResumeHandoffs)),
		NewerSchemaEvents: proj.NewerSchema,
	}
	for _, ev := range proj.Decisions {
		out.Decisions = append(out.Decisions, EventState{Lifecycle: StateActive, Event: ev})
	}
	for _, ev := range proj.OpenItems {
		out.OpenItems = append(out.OpenItems, EventState{Lifecycle: StateOpen, Event: ev})
	}
	for _, workstream := range sortedKeys(proj.ResumeHandoffs) {
		stack := ResumeHandoffState{
			Workstream: workstream,
			Handoffs:   make([]EventState, 0, len(proj.ResumeHandoffs[workstream])),
		}
		for _, ev := range proj.ResumeHandoffs[workstream] {
			stack.Handoffs = append(stack.Handoffs, EventState{Lifecycle: StateResumable, Event: ev})
		}
		out.ResumeHandoffs = append(out.ResumeHandoffs, stack)
	}
	return marshalJSON(out)
}

// ShowJSON serializes one event with its lifecycle in the projection built from
// the complete event set, which events is. Unlike ProjectionJSON, it can describe inactive
// historical records; an event the projection can neither place nor trace to a
// retirement is an error, never a defaulted label (see LifecycleOf).
func ShowJSON(proj Projection, events []event.Event, repoKey string, target event.Event) ([]byte, error) {
	lc, err := LifecycleOf(proj, target)
	if err != nil {
		return nil, err
	}
	out := JSONEvent{
		SchemaVersion: JSONSchemaVersion,
		Project:       repoKey,
		Record:        eventState(lc, ClosingOf(proj, events, target), target),
	}
	return marshalJSON(out)
}

func eventState(lc Lifecycle, c Closing, ev event.Event) EventState {
	return EventState{
		Lifecycle:  lc.State,
		RetiredBy:  lc.Retirement.By,
		PromotedTo: lc.Retirement.PromotedTo,
		Reason:     c.Reason,
		ResolvedTo: c.To,
		Event:      ev,
	}
}

// SearchJSON serializes a search result. Each record is what `show --json`
// carries for the same event, and like it one shown hit without a lifecycle
// fails the whole output.
func SearchJSON(res SearchResult, repoKey string) ([]byte, error) {
	out := JSONSearch{
		SchemaVersion: JSONSchemaVersion,
		Project:       repoKey,
		Terms:         append([]TermCount{}, res.Terms...),
		Total:         res.Total,
		Hits:          make([]JSONSearchHit, 0, len(res.Hits)),
	}
	for _, hit := range res.Hits {
		if hit.LifecycleErr != nil {
			return nil, hit.LifecycleErr
		}
		out.Hits = append(out.Hits, JSONSearchHit{
			Score:   hit.Score,
			Matched: append([]string{}, hit.Matched...),
			Record:  eventState(hit.Lifecycle, hit.Closing, hit.Event),
		})
	}
	return marshalJSON(out)
}

// marshalJSON indents by two spaces and ends with a newline. HTML escaping is
// off: bodies are code and prose, and \u003c for every < only gets in the way of
// a consumer that greps the bytes.
func marshalJSON(value any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(value); err != nil {
		return nil, err
	}
	// encoding/json escapes C0 controls. Escape DEL and C1 as well so that
	// printing the JSON cannot send these controls to the terminal.
	data := buf.Bytes()
	var escaped bytes.Buffer
	for {
		i := bytes.IndexFunc(data, func(r rune) bool { return r >= 0x7f && r <= 0x9f })
		if i < 0 {
			break
		}
		escaped.Write(data[:i])
		r, size := utf8.DecodeRune(data[i:])
		fmt.Fprintf(&escaped, "\\u%04x", r)
		data = data[i+size:]
	}
	if escaped.Len() == 0 {
		return data, nil
	}
	escaped.Write(data)
	return escaped.Bytes(), nil
}
