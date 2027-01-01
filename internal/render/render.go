package render

import (
	"crypto/rand"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/colinsurprenant/director/internal/event"
)

// Digest is the fully deterministic text projection a SessionStart hook injects as
// Ground Truth (§5.4, §14.2). It is a pure function of the Projection: no
// time.Now(), no map-iteration order — every section is sorted by a stable key — so
// the same event set always renders byte-identically (§13 t4). repoKey titles the
// digest so a multi-project injection stays unambiguous.
//
// The digest is size-bounded per LINE, not per section (§15.5): every entry of
// the COMPLETE active set is present, but each body is capped to a headline —
// nothing is dropped, the full body is one deterministic hop away via
// `director show <ulid>`. Caps are generous where the content is actionable
// (open-items, the resume stack) and tight where it is deferrable rationale
// (decisions, whose durable home is the living docs, not the log body). This is
// what keeps the SessionStart injection safely under the harness's inline
// hook-output budget as a project's log grows (the un-capped digest was
// observed at 36KB after one month of dogfood — demoted to a 2KB preview).
//
// Sections, in fixed order — actionable state first, so anything that
// truncates the digest (the harness's inline hook-output budget, a human
// skimming) costs deferrable decision rationale, never the open loops or the
// resume stack:
//   - open-set, each line date-tagged, with risk:escalate marked (ULID order)
//   - the resume stack per workstream, each line date-tagged (sorted by
//     workstream key, then ULID within a workstream — normally one line per
//     workstream, more when parallel sessions left several positions live)
//   - active decisions (ULID order)
//
// Empty sections still print their header with a "(none)" line so the absence of
// work is itself a stable, diffable fact rather than a missing section.
func Digest(proj Projection, repoKey string) string {
	return digest(proj, repoKey, len(proj.Decisions), openItemBodyRunes)
}

// DigestCompact is the hook's FIRST deterministic degradation rung: identical
// to Digest except only the NEWEST decisions survive individually — those whose
// id is above sinceID (the hook passes the oldest live position of the checkout
// default's workstream: a size heuristic for what a resuming session is likeliest
// to be missing, not a claim that the position is the reader's own), capped
// at recentDecisionsKept — while the older tail collapses to a count-plus-pointer
// line. The newest decisions are precisely the ones a rehydrating session is
// most likely to be missing (a sibling's course correction landed the splash
// deferral reversal in exactly this band, and the all-or-nothing collapse hid
// it — incident note 01KWW146C7), so they are the last decision content to go.
// sinceID == "" (no live position on that workstream) keeps the newest
// recentDecisionsKept outright. Decisions are ULID-ascending, so "above sinceID"
// is always a trailing suffix and the kept set is always "the newest N". With
// nothing unseen (KeptDecisions == 0) every decision collapses to the
// count-plus-pointer line, which is the all-collapsed digest.
func DigestCompact(proj Projection, repoKey, sinceID string) string {
	return digest(proj, repoKey, KeptDecisions(proj, sinceID), openItemBodyRunes)
}

// KeptDecisions reports how many decisions DigestCompact would keep for
// sinceID — the count-and-cap in one place, so a caller choosing between
// degradation rungs (the SessionStart hook) sees exactly what the compact
// digest will do: 0 means DigestCompact collapses every decision, and the
// last rung (DigestCollapsedShort) then has no band left to collapse.
func KeptDecisions(proj Projection, sinceID string) int {
	kept := 0
	for _, d := range proj.Decisions {
		if d.ID > sinceID {
			kept++
		}
	}
	if kept > recentDecisionsKept {
		kept = recentDecisionsKept
	}
	return kept
}

// DigestCompactShort is the SECOND degradation rung: DigestCompact (same
// kept-newest band, older decisions collapsed) with every open-item headline
// additionally capped at openItemCompactRunes. It sits before the band
// collapses because the unseen decisions are the content a rehydrating
// session is most likely to be missing, while a shortened open-item headline
// keeps its ULID, date and escalate tags and its full text is one
// `director show` away. No open-item is dropped and the handoff lines are not
// touched. For bodies already within the cap it is byte-identical to
// DigestCompact, which the hook uses to skip the rung.
func DigestCompactShort(proj Projection, repoKey, sinceID string) string {
	return digest(proj, repoKey, KeptDecisions(proj, sinceID), openItemCompactRunes)
}

// DigestCollapsedShort is the LAST degradation rung: every decision collapses
// to the count-plus-pointer line (the unseen band too) and every open-item
// headline is capped at openItemCompactRunes. It exists for the case where
// even DigestCompactShort leaves the SessionStart injection over its budget.
// Decisions are the one section whose set is deferrable (rationale, not open
// loops or the resume stack), and the collapsed line itself tells the model
// where the elided content lives, so the elision is never silent.
func DigestCollapsedShort(proj Projection, repoKey string) string {
	return digest(proj, repoKey, 0, openItemCompactRunes)
}

// digest renders the sections, keeping the newest keepDecisions decisions as
// individual index lines and collapsing any older remainder to the
// count-plus-pointer elision line. Digest passes the full count (no elision);
// DigestCollapsedShort passes 0 (everything elided); DigestCompact passes the
// recency-anchored band between them. openRunes caps each open-item headline:
// Digest and DigestCompact pass openItemBodyRunes, the two Short rungs pass
// openItemCompactRunes.
func digest(proj Projection, repoKey string, keepDecisions, openRunes int) string {
	var b strings.Builder

	fmt.Fprintf(&b, "# director render — %s\n", repoKey)
	b.WriteString(newerSchemaLine(proj))

	b.WriteString("\n## open-items\n")
	if len(proj.OpenItems) == 0 {
		b.WriteString("(none)\n")
	} else {
		for _, o := range proj.OpenItems {
			fmt.Fprintf(&b, "- %s %s%s%s\n", NoControl(o.ID), dateTag(o.TS), escalateTag(o.Risk), headline(o.Body, openRunes))
		}
	}

	b.WriteString("\n## handoffs\n")
	if len(proj.ResumeHandoffs) == 0 {
		b.WriteString("(none)\n")
	} else {
		// One line per SURVIVING position: workstreams sorted, then the
		// workstream's stack ULID-ascending. Parallel sessions leave more than
		// one line under the same [ws] tag; each is live until an event names it,
		// and the Resume choice block below the digest tells the reading session
		// to continue the one its request belongs to and replace only that.
		for _, ws := range sortedKeys(proj.ResumeHandoffs) {
			stack := proj.ResumeHandoffs[ws]
			for _, h := range stack {
				fmt.Fprintf(&b, "- %s %s[%s] %s\n", NoControl(h.ID), dateTag(h.TS), NoControl(ws), headline(h.Body, handoffBodyRunes))
			}
			// Named only in the >1 state, so a one-position digest is unchanged:
			// repeated [ws] lines otherwise read as a duplicate render rather
			// than as parallel positions, each live until something names it.
			// The marker only reports the state; it prescribes nothing. Same
			// wording as the brief's marker (see writePositions) — one state,
			// one sentence, whichever surface the reader is on.
			if len(stack) > 1 {
				fmt.Fprintf(&b, "  (%d parallel positions on this workstream)\n", len(stack))
			}
		}
	}

	// Defensive clamp so an over-count caller degrades to the full section
	// rather than slicing out of range.
	if keepDecisions > len(proj.Decisions) {
		keepDecisions = len(proj.Decisions)
	}
	b.WriteString("\n## decisions\n")
	switch {
	case len(proj.Decisions) == 0:
		b.WriteString("(none)\n")
	case keepDecisions == 0:
		fmt.Fprintf(&b, "(%d active decisions elided for size — run `director render` for the index, `director show <ulid>` for a full body)\n", len(proj.Decisions))
	default:
		if elided := len(proj.Decisions) - keepDecisions; elided > 0 {
			fmt.Fprintf(&b, "(%d older decision(s) elided for size — the newest %d follow; run `director render` for the full index, `director show <ulid>` for a full body)\n", elided, keepDecisions)
		}
		for _, d := range proj.Decisions[len(proj.Decisions)-keepDecisions:] {
			fmt.Fprintf(&b, "- %s\n", DecisionLine(d))
		}
	}

	return b.String()
}

// Manifest is the §9 expected-vs-actual artifact: a diffable record of what the
// fold read and produced. Counts make a dropped-or-extra event visible; LastID
// is the last-verified id the smoke test (§9) and `--verify` anchor on. It never
// feeds the Digest, so including counts here cannot make the digest nondeterministic.
type Manifest struct {
	RepoKey     string   `json:"repo_key"`
	Source      string   `json:"source"`      // the LOG path read
	Events      int      `json:"events"`      // total raw events read
	Decisions   int      `json:"decisions"`   // active decisions after supersession
	OpenItems   int      `json:"open_items"`  // open-set size
	Handoffs    int      `json:"handoffs"`    // raw handoff count
	Notes       int      `json:"notes"`       // raw note count
	LastID      string   `json:"last_id"`     // highest event id read (last-verified)
	Workstreams []string `json:"workstreams"` // workstreams with a live resume stack, sorted

	// ConcludedHandoffs lists the handoff ids a note's Refs concluded, ULID
	// order. Conclusion is one of the two fold rules that remove digest
	// content, so the removal is recorded here rather than silent: each id is
	// one `director show` away from the concluding note.
	ConcludedHandoffs []string `json:"concluded_handoffs"`

	// SupersededHandoffs lists the handoff ids a same-workstream handoff's
	// Refs superseded, ULID order — exactly the ids named, since the rule
	// retires by set membership. The other content-removing rule, recorded for
	// the same reason: each id is one `director show` away from the handoff
	// that consumed that position.
	SupersededHandoffs []string `json:"superseded_handoffs"`
}

// BuildManifest derives the manifest for one fold. rawCount is the number of
// events ReadAll returned (the digest's Projection has already dropped resolution
// markers, so the raw count is passed separately to keep the diff honest).
func BuildManifest(proj Projection, repoKey, source string, raw []event.Event) Manifest {
	return Manifest{
		RepoKey:     repoKey,
		Source:      source,
		Events:      len(raw),
		Decisions:   len(proj.Decisions),
		OpenItems:   len(proj.OpenItems),
		Handoffs:    len(proj.Handoffs),
		Notes:       len(proj.Notes),
		LastID:      LastID(raw),
		Workstreams: sortedKeys(proj.ResumeHandoffs),
		// Never nil: the sibling workstreams field always marshals as [], and
		// the §9 artifact is diffable — the first conclusion (or supersession)
		// must not flip the field null → [...].
		ConcludedHandoffs:  append([]string{}, proj.ConcludedHandoffs...),
		SupersededHandoffs: append([]string{}, proj.SupersededHandoffs...),
	}
}

// WriteManifest writes m to <hub>/health/render-manifest.<repoKey>.json, creating
// health/ if needed. The file is the §9 self-observability surface; a write
// failure is returned (not swallowed) so the caller can log it loudly.
func WriteManifest(hub string, m Manifest) error {
	if err := event.CheckKeySegment(m.RepoKey); err != nil {
		return fmt.Errorf("render: refusing to write a manifest: %w", err)
	}
	dir := filepath.Join(hub, "health")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("render: create health dir: %w", err)
	}
	path := filepath.Join(dir, "render-manifest."+m.RepoKey+".json")
	data, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return fmt.Errorf("render: marshal manifest: %w", err)
	}
	// Publish a complete file in one rename. As with os.WriteFile, the umask
	// applies to a new manifest and an existing one keeps its permission bits.
	mode, replaces := os.FileMode(0o644), false
	if info, err := os.Stat(path); err == nil {
		if info.Mode().IsRegular() {
			mode, replaces = info.Mode().Perm(), true
		}
	} else if !os.IsNotExist(err) {
		return fmt.Errorf("render: stat manifest %s: %w", path, err)
	}
	name := filepath.Join(dir, ".render-manifest."+rand.Text()+".tmp")
	tmp, err := os.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		return fmt.Errorf("render: create temp manifest for %s: %w", path, err)
	}
	defer os.Remove(name)
	if replaces {
		// The umask may have cut the new file's mode. Chmod only then: a filesystem
		// that refuses it usually gives every file one mode, and needs none.
		if info, err := tmp.Stat(); err != nil || info.Mode().Perm() != mode {
			if err := tmp.Chmod(mode); err != nil {
				tmp.Close()
				return fmt.Errorf("render: chmod manifest %s: %w", path, err)
			}
		}
	}
	if _, err := tmp.Write(append(data, '\n')); err != nil {
		tmp.Close()
		return fmt.Errorf("render: write manifest %s: %w", path, err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("render: close manifest %s: %w", path, err)
	}
	if err := os.Rename(name, path); err != nil {
		return fmt.Errorf("render: replace manifest %s: %w", path, err)
	}
	return nil
}

// sortedKeys returns the map keys in ascending order — the helper that keeps
// every map-derived section of a digest deterministic.
func sortedKeys(m map[string][]event.Event) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// newerSchemaLine is the warning that stands right under a view's heading when the log
// holds events from a newer director, and "" when it holds none. Such a log folds by
// the nearest rules this build knows, so the view may be missing a rule only that
// binary has. That holds for a line that still parses; one that does not fails the read
// before it gets here (docs/architecture/08-crosscutting-concepts.md, "Additive-only
// schema").
func newerSchemaLine(proj Projection) string {
	if proj.NewerSchema == 0 {
		return ""
	}
	return fmt.Sprintf("⚠ %d event(s) from a newer director (schema ≥3): this view is approximate; upgrade director.\n", proj.NewerSchema)
}

// dateTag renders an entry's emission date — "(2026-07-07) " — onto the digest's two
// ground-truth sections (open-items, handoffs) and every entry of the brief, so a reading session can weigh
// staleness instead of taking every entry as equally current: stale state
// re-entering as apparent ground truth is the poisoning failure mode the LIE
// TEST guards against. The date is the event's own stamped ts, never the
// clock, so the digest stays a pure function of the event set (§13 t4) —
// relative ages ("12d") would break that. A missing or malformed ts renders
// nothing: the tag degrades, it never guesses. Malformed includes an
// impossible calendar date ("2026-99-99" — reachable only via a corrupt or
// hand-edited log, which reads do not validate): the shape check guarantees
// the emitted byte form, time.Parse guarantees the date exists, and the value
// is still emitted verbatim — validation only, never normalization.
func dateTag(ts string) string {
	if len(ts) < 10 {
		return ""
	}
	for i, r := range ts[:10] {
		if i == 4 || i == 7 {
			if r != '-' {
				return ""
			}
		} else if r < '0' || r > '9' {
			return ""
		}
	}
	if _, err := time.Parse("2006-01-02", ts[:10]); err != nil {
		return ""
	}
	return "(" + ts[:10] + ") "
}

// escalateTag prefixes the needs-you marker onto an open-item line when its risk
// is escalate, and nothing otherwise.
func escalateTag(r event.Risk) string {
	if r == event.RiskEscalate {
		return "[risk:escalate] "
	}
	return ""
}

// oneLine collapses a body to a single line so a multi-line note can't break the
// one-entry-per-line digest grammar that diffs and the byte-identical gate rely on.
// Every other control character becomes a space too: a terminal escape sequence in a
// body must not reach the terminal, or the injected block, through a list line.
func oneLine(s string) string {
	return strings.TrimSpace(NoControl(strings.ReplaceAll(s, "\r\n", " ")))
}

// Per-line digest caps (§15.5), in runes. Sized to context economy, not to the
// harness's inline hook-output limit — that limit is undocumented and has been
// observed to drift, so it must never be load-bearing. Generous where content
// is actionable, tight where it is deferrable:
//   - a decision line is an INDEX entry (ULID + area + headline); its full
//     rationale lives one hop away in `director show`, and its durable home is
//     the living docs anyway (CHARTER/ADRs), not the log body
//   - an open-item must carry enough of the loop to act on without a pull;
//     openItemBodyRunes is the normal cap, openItemCompactRunes the cap of
//     the two Short degradation rungs (DigestCompactShort,
//     DigestCollapsedShort), taken only when the payload is still over the
//     injection budget after the older decisions collapse. Open-items are
//     never DROPPED on any rung: the headline shortens and the full text
//     stays one `director show` away. The brief borrows the decision and
//     open-item caps (brief.go), so a change here changes it too
//   - the handoff is the resume point; cutting it defeats its purpose — and
//     that holds for EVERY line of a multi-position stack, since each is a
//     live position the resuming session may be continuing. No rung touches
//     this cap
const (
	decisionHeadlineRunes = 160
	openItemBodyRunes     = 300
	openItemCompactRunes  = 160
	handoffBodyRunes      = 500
)

// recentDecisionsKept bounds DigestCompact's kept-newest band. A decision index
// line runs ~200 UTF-16 units in practice (ULID + area + headline capped in
// RUNES — supplementary-plane runes count two units each, so the hard bound is
// nearer 2× that for emoji-dense bodies). The band therefore re-adds ~2K units
// typical, ~4K worst case, to an over-budget payload — affordable against the
// 10,000-unit injection budget because the hook still has the Short rungs
// (open-item headlines, then the band itself) when even that overflows.
const recentDecisionsKept = 10

// headline collapses a body to one line and caps it at max runes, marking a cut
// with "…" so a capped line is visibly a headline, never mistaken for the full
// text. Rune-safe: a cap mid-UTF-8-sequence would corrupt the byte-identical
// digest grammar.
func headline(s string, max int) string {
	s = oneLine(s)
	if len(s) <= max {
		// Byte length ≤ max implies rune count ≤ max — the common under-cap
		// case returns without the []rune allocation.
		return s
	}
	runes := []rune(s)
	if len(runes) <= max {
		return s
	}
	return strings.TrimSpace(string(runes[:max])) + "…"
}

// areaTag prefixes a decision's area onto its index line — the area is what
// lets a session scan the index for the decisions relevant to the code it is
// about to touch. Empty areas render nothing rather than an empty bracket.
func areaTag(area string) string {
	if area == "" {
		return ""
	}
	return "[" + NoControl(area) + "] "
}

// DecisionLine is a decision's index line without its bullet: id, area and capped
// headline. emit prints it for each decision a new one replaces.
func DecisionLine(d event.Event) string {
	return NoControl(d.ID) + " " + areaTag(d.Area) + headline(d.Body, decisionHeadlineRunes)
}

// NoControl turns each control or line-breaking rune of s (event.IsControlRune)
// into a single space and changes nothing else: no trimming, no collapsing. It
// is what a tag taken from a stored event goes through before it is printed, so
// an area or a schema-1 workstream name written by another tool cannot forge a
// line of the digest. Unlike oneLine it leaves surrounding whitespace alone,
// because emit stores --area untrimmed and a rendered line must not change.
//
// Bytes that are not valid UTF-8 become U+FFFD first: a lone 0x9b is no control
// character as a rune, but some terminals read the byte as one.
func NoControl(s string) string {
	s = strings.ToValidUTF8(s, "\uFFFD")
	if strings.IndexFunc(s, event.IsControlRune) < 0 {
		return s
	}
	return strings.Map(func(r rune) rune {
		if event.IsControlRune(r) {
			return ' '
		}
		return r
	}, s)
}

// NoControlLines is NoControl for a text that keeps its lines, such as a CHARTER:
// line feeds and tabs stay, a CRLF becomes a line feed, and every other control
// character becomes a space, so the text can hold no terminal escape sequence.
func NoControlLines(s string) string {
	s = strings.ReplaceAll(strings.ToValidUTF8(s, "\uFFFD"), "\r\n", "\n")
	acts := func(r rune) bool { return r != '\n' && r != '\t' && event.IsControlRune(r) }
	if strings.IndexFunc(s, acts) < 0 {
		return s
	}
	return strings.Map(func(r rune) rune {
		if acts(r) {
			return ' '
		}
		return r
	}, s)
}
