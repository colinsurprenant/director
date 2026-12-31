package render

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/colinsurprenant/director/internal/event"
)

// TestDigestByteIdentical is the §13 t4 gate at the render layer: the same event
// set renders to a byte-for-byte identical digest across repeated calls AND
// across input shuffles. This is what lets `--verify` assert determinism and a
// fresh session trust the digest it is handed.
func TestDigestByteIdentical(t *testing.T) {
	events, _ := richSet(t)
	want := Digest(Fold(events), "widget")

	// Repeated calls on the same input.
	for i := 0; i < 5; i++ {
		if got := Digest(Fold(events), "widget"); got != want {
			t.Fatalf("digest not stable across repeated calls (iter %d)", i)
		}
	}
	// Across shuffled inputs.
	for _, seed := range []int64{1, 7, 99, 2026} {
		if got := Digest(Fold(shuffled(events, seed)), "widget"); got != want {
			t.Fatalf("digest changed under input shuffle seed %d:\n--- want ---\n%s\n--- got ---\n%s", seed, want, got)
		}
	}
}

// TestDigestThroughStore folds events that round-tripped through the real NDJSON
// store (not just in-memory structs), so the byte-identical guarantee holds end
// to end — appended, re-read, folded, rendered — twice.
func TestDigestThroughStore(t *testing.T) {
	hub := t.TempDir()
	store := event.NewStore(hub, "widget")
	events, _ := richSet(t)
	for _, ev := range events {
		if err := store.Append(ev); err != nil {
			t.Fatalf("append %s: %v", ev.ID, err)
		}
	}

	read1, err := store.ReadAll()
	if err != nil {
		t.Fatalf("read1: %v", err)
	}
	read2, err := store.ReadAll()
	if err != nil {
		t.Fatalf("read2: %v", err)
	}
	d1 := Digest(Fold(read1), "widget")
	d2 := Digest(Fold(read2), "widget")
	if d1 != d2 {
		t.Fatalf("digest differed across two reads of the same store:\n%s\n---\n%s", d1, d2)
	}

	// Section order must hold on a POPULATED digest too, not just the empty
	// skeleton — a future refactor that branches per-section could reorder one
	// path without touching the other.
	last := -1
	for _, header := range []string{"## open-items", "## handoffs", "## decisions"} {
		at := strings.Index(d1, header)
		if at < 0 || at < last {
			t.Fatalf("populated digest section %q missing or out of order (want open-items, handoffs, decisions):\n%s", header, d1)
		}
		last = at
	}

	// The escalate open-item must be marked in the digest.
	if !strings.Contains(d1, "[risk:escalate]") {
		t.Errorf("digest missing the risk:escalate marker:\n%s", d1)
	}
}

// TestDigestEmptyLogStable confirms an empty project still renders a stable,
// fully-populated skeleton — every section header present with "(none)".
func TestDigestEmptyLogStable(t *testing.T) {
	d := Digest(Fold(nil), "empty")
	// Fixed section order is survival order: actionable state (open-set, resume
	// stack) first, deferrable decision rationale last, so a truncated delivery
	// of the injected digest costs rationale, never open loops.
	last := -1
	for _, header := range []string{"## open-items", "## handoffs", "## decisions"} {
		at := strings.Index(d, header)
		if at < 0 {
			t.Errorf("empty digest missing header %q:\n%s", header, d)
			continue
		}
		if at < last {
			t.Errorf("digest section %q out of order (want open-items, handoffs, decisions):\n%s", header, d)
		}
		last = at
	}
	if strings.Count(d, "(none)") != 3 {
		t.Errorf("empty digest expected three (none) sections, got:\n%s", d)
	}
}

// Keep a second name for the file a reader started reading before the next
// render. This catches an in-place rewrite without relying on goroutine timing.
func TestWriteManifestReplacesCompleteFile(t *testing.T) {
	hub := t.TempDir()
	m := Manifest{RepoKey: "widget", Events: 12, LastID: "first"}
	if err := WriteManifest(hub, m); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(hub, "health", "render-manifest.widget.json")
	previous := filepath.Join(hub, "previous.json")
	if err := os.Chmod(path, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(path, previous); err != nil {
		t.Fatal(err)
	}

	next := Manifest{RepoKey: "widget", Events: 1234, LastID: "second"}
	if err := WriteManifest(hub, next); err != nil {
		t.Fatal(err)
	}
	before, err := os.Stat(previous)
	if err != nil {
		t.Fatal(err)
	}
	after, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := after.Mode().Perm(), before.Mode().Perm(); got != want {
		t.Errorf("manifest permissions changed from %v to %v", want, got)
	}
	for file, want := range map[string]Manifest{previous: m, path: next} {
		data, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		var got Manifest
		if err := json.Unmarshal(data, &got); err != nil {
			t.Fatalf("incomplete manifest at %s: %v", file, err)
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s: got %+v, want %+v", file, got, want)
		}
	}
}

// The umask cuts a wider mode only when a file is created, so a manifest someone
// opened up for others must not lose that on the next render. Under umask 0 there
// is nothing to cut and this test cannot fail.
func TestWriteManifestKeepsWiderMode(t *testing.T) {
	hub := t.TempDir()
	if err := WriteManifest(hub, Manifest{RepoKey: "widget"}); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(hub, "health", "render-manifest.widget.json")
	if err := os.Chmod(path, 0o666); err != nil {
		t.Fatal(err)
	}
	if err := WriteManifest(hub, Manifest{RepoKey: "widget", Events: 1}); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := info.Mode().Perm(); got != 0o666 {
		t.Errorf("a second render left the manifest with mode %v, want -rw-rw-rw-", got)
	}
}

func TestWriteManifestCleansUpFailedRename(t *testing.T) {
	hub := t.TempDir()
	dir := filepath.Join(hub, "health")
	const name = "render-manifest.widget.json"
	if err := os.MkdirAll(filepath.Join(dir, name), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := WriteManifest(hub, Manifest{RepoKey: "widget"}); err == nil {
		t.Fatal("expected an error replacing a directory")
	}
	files, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 1 || files[0].Name() != name || !files[0].IsDir() {
		t.Errorf("expected only the original directory, got %v", files)
	}
}

// TestWriteManifest confirms the §9 artifact lands at the expected path with the
// counts and last-id the fold produced.
func TestWriteManifest(t *testing.T) {
	hub := t.TempDir()
	events, ids := richSet(t)
	proj := Fold(events)
	m := BuildManifest(proj, "widget", "/some/log.ndjson", events)

	if err := WriteManifest(hub, m); err != nil {
		t.Fatalf("WriteManifest: %v", err)
	}
	path := filepath.Join(hub, "health", "render-manifest.widget.json")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read manifest: %v", err)
	}
	var got Manifest
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatalf("parse manifest: %v", err)
	}
	if got.Events != len(events) {
		t.Errorf("manifest events = %d, want %d", got.Events, len(events))
	}
	if got.LastID != lastIDOf(events) {
		t.Errorf("manifest last_id = %q, want %q", got.LastID, lastIDOf(events))
	}
	// decA superseded, supersedeA + decB active → 2 active decisions.
	if got.Decisions != 2 {
		t.Errorf("manifest decisions = %d, want 2", got.Decisions)
	}
	// openOpen open, openClosed closed → 1 in the open-set.
	if got.OpenItems != 1 {
		t.Errorf("manifest open_items = %d, want 1", got.OpenItems)
	}
	_ = ids
}

func lastIDOf(events []event.Event) string {
	last := ""
	for _, e := range events {
		if e.ID > last {
			last = e.ID
		}
	}
	return last
}

// TestDigestLineCaps locks the §15.5 per-line bounding: a decision body over the
// headline cap renders cut (with the "…" marker and its area tag), while the cap
// is rune-safe under multibyte text — a byte-boundary cut would corrupt the
// byte-identical digest grammar.
func TestDigestLineCaps(t *testing.T) {
	long := strings.Repeat("décision — ", 60) // multibyte, ~660 runes
	proj := Fold([]event.Event{
		{ID: mint(t), SchemaVersion: event.SchemaV1, Type: event.KindDecision, Workstream: "ws1", Area: "hooks", Body: long},
	})
	d := Digest(proj, "widget")

	line := ""
	for _, l := range strings.Split(d, "\n") {
		if strings.HasPrefix(l, "- ") && strings.Contains(l, "[hooks]") {
			line = l
		}
	}
	if line == "" {
		t.Fatalf("digest missing the decision index line with its area tag:\n%s", d)
	}
	if !strings.HasSuffix(line, "…") {
		t.Errorf("over-cap decision body should end with the cut marker:\n%s", line)
	}
	// "- " + 26-rune ULID + " " + "[hooks] " + capped headline + "…"
	if got, max := len([]rune(line)), 2+26+1+len("[hooks] ")+decisionHeadlineRunes+1; got > max {
		t.Errorf("decision line exceeds the headline cap: %d runes:\n%s", got, line)
	}
	if !utf8.ValidString(d) {
		t.Errorf("digest contains invalid UTF-8 after capping (byte-boundary cut?)")
	}

	// Under-cap bodies pass through unmarked.
	short := Digest(Fold([]event.Event{
		{ID: mint(t), SchemaVersion: event.SchemaV1, Type: event.KindDecision, Workstream: "ws1", Body: "small decision"},
	}), "widget")
	if !strings.Contains(short, "- ") || strings.Contains(short, "…") {
		t.Errorf("under-cap body must render whole, without a cut marker:\n%s", short)
	}

	// Each section gets ITS OWN cap — a transposition of the constants (e.g.
	// handoffs capped at the open-item bound) must fail here, not pass silently.
	filler := strings.Repeat("x", 1200) // over every cap; space-free so the cut is never trimmed shorter
	capped := Digest(Fold([]event.Event{
		{ID: mint(t), SchemaVersion: event.SchemaV1, Type: event.KindOpenItem, Workstream: "ws1", Status: event.StatusOpen, Body: filler},
		{ID: mint(t), SchemaVersion: event.SchemaV1, Type: event.KindHandoff, Workstream: "ws1", Body: filler},
	}), "widget")
	for _, l := range strings.Split(capped, "\n") {
		if !strings.HasPrefix(l, "- ") {
			continue
		}
		runes, isHandoff := len([]rune(l)), strings.Contains(l, "[ws1]")
		switch {
		case isHandoff && runes != 2+26+1+len("[ws1] ")+handoffBodyRunes+1:
			t.Errorf("handoff line not cut at handoffBodyRunes (%d runes):\n%s", runes, l)
		case !isHandoff && runes != 2+26+1+openItemBodyRunes+1:
			t.Errorf("open-item line not cut at openItemBodyRunes (%d runes):\n%s", runes, l)
		}
	}
}

// allCollapsed is the full-length all-collapsed digest: every decision elided,
// open-item headlines at the normal cap. The hook reaches it through
// DigestCompact when no decision is unseen, so it has no public entry point of
// its own; tests use it as the reference rendering the Short rungs derive from.
func allCollapsed(proj Projection, repoKey string) string {
	return digest(proj, repoKey, 0, openItemBodyRunes)
}

// TestDigestCompactWithNothingUnseenCollapsesAll: an anchor above every
// decision keeps nothing, so DigestCompact is the all-collapsed digest: every
// decision becomes one count-plus-pointer line and the actionable sections
// (open-items, handoffs) are untouched.
func TestDigestCompactWithNothingUnseenCollapsesAll(t *testing.T) {
	events, _ := richSet(t)
	proj := Fold(events)
	full := Digest(proj, "widget")
	collapsed := DigestCompact(proj, "widget", mint(t))

	if collapsed != allCollapsed(proj, "widget") {
		t.Errorf("compact with nothing unseen should be the all-collapsed digest:\n%s", collapsed)
	}
	if !strings.Contains(collapsed, "2 active decisions elided for size") {
		t.Errorf("collapsed digest should announce the elision with the count:\n%s", collapsed)
	}
	if strings.Contains(collapsed, "decision B") {
		t.Errorf("collapsed digest must not carry decision bodies:\n%s", collapsed)
	}
	idx := strings.Index(full, "## decisions")
	if idx < 0 {
		t.Fatalf("full digest missing the decisions heading:\n%s", full)
	}
	wantPrefix := full[:idx]
	if !strings.HasPrefix(collapsed, wantPrefix) {
		t.Errorf("collapsed digest must be byte-identical to the full digest above the decisions section:\n--- full ---\n%s\n--- collapsed ---\n%s", full, collapsed)
	}

	// No active decisions → nothing to collapse; compact == full.
	empty := Fold(nil)
	if DigestCompact(empty, "widget", mint(t)) != Digest(empty, "widget") {
		t.Errorf("compact of a decision-less projection should equal the full digest")
	}
}

// TestDigestCollapsedShort locks the LAST degradation rung: the all-collapsed
// digest with every open-item headline capped at openItemCompactRunes. Nothing
// is dropped (every open-item keeps its ULID, date tag and escalate tag), a
// body already under the compact cap renders byte-identically, and the handoff
// lines and the decisions section are exactly the all-collapsed digest's.
func TestDigestCollapsedShort(t *testing.T) {
	longOpen := strings.Repeat("open loop ", 29)  // 290 chars: under openItemBodyRunes, over openItemCompactRunes
	handoffBody := strings.Repeat("handoff ", 50) // 400 chars: between the compact cap and handoffBodyRunes
	longID, shortID, escID := mint(t), mint(t), mint(t)
	proj := Fold([]event.Event{
		{ID: longID, SchemaVersion: event.SchemaV1, Type: event.KindOpenItem, Workstream: "ws1", Status: event.StatusOpen, TS: "2026-09-30T12:00:00Z", Body: longOpen},
		{ID: shortID, SchemaVersion: event.SchemaV1, Type: event.KindOpenItem, Workstream: "ws1", Status: event.StatusOpen, TS: "2026-10-01T12:00:00Z", Body: "short loop"},
		{ID: escID, SchemaVersion: event.SchemaV1, Type: event.KindOpenItem, Workstream: "ws1", Status: event.StatusOpen, Risk: event.RiskEscalate, TS: "2026-10-02T12:00:00Z", Body: longOpen},
		{ID: mint(t), SchemaVersion: event.SchemaV1, Type: event.KindHandoff, Workstream: "ws1", Body: handoffBody},
		{ID: mint(t), SchemaVersion: event.SchemaV1, Type: event.KindDecision, Workstream: "ws1", Area: "hooks", Body: "decision body"},
	})
	collapsed := allCollapsed(proj, "widget")
	short := DigestCollapsedShort(proj, "widget")

	lineOf := func(d, id string) string {
		for _, l := range strings.Split(d, "\n") {
			if strings.HasPrefix(l, "- "+id) {
				return l
			}
		}
		t.Fatalf("digest lost %s:\n%s", id, d)
		return ""
	}
	for _, id := range []string{longID, escID} {
		l, base := lineOf(short, id), lineOf(collapsed, id)
		if !strings.HasSuffix(l, "…") {
			t.Errorf("over-compact-cap open-item must end with the cut marker:\n%s", l)
		}
		// The line is the collapsed line with only the headline text shortened:
		// everything up to the headline (ULID, date tag, escalate tag) matches.
		prefix := strings.TrimSuffix(base, strings.TrimSpace(longOpen))
		if !strings.HasPrefix(l, prefix) {
			t.Errorf("ULID/date/escalate prefix changed:\n got %s\nwant prefix %q", l, prefix)
		}
		if got, want := len([]rune(l)), len([]rune(prefix))+openItemCompactRunes+1; got > want {
			t.Errorf("open-item line exceeds the compact cap: %d runes > %d:\n%s", got, want, l)
		}
	}
	if !strings.Contains(lineOf(short, escID), "[risk:escalate]") {
		t.Errorf("escalate tag lost on the compact rung:\n%s", short)
	}
	// The date tag is rendered from TS and must ride through the shortening
	// untouched, on the shortened lines as much as the short one.
	for id, want := range map[string]string{longID: "(2026-09-30) ", shortID: "(2026-10-01) ", escID: "(2026-10-02) [risk:escalate] "} {
		if l := lineOf(short, id); !strings.HasPrefix(l, "- "+id+" "+want) {
			t.Errorf("open-item %s lost or changed its date/escalate tags, want prefix %q:\n%s", id, want, l)
		}
	}
	if lineOf(short, shortID) != lineOf(collapsed, shortID) {
		t.Errorf("a body under the compact cap must render byte-identically:\n%s", short)
	}

	// Everything outside the open-item section is the all-collapsed digest's, byte for byte.
	tail := func(d string) string { return d[strings.Index(d, "\n## handoffs"):] }
	if tail(short) != tail(collapsed) {
		t.Errorf("handoffs and decisions must be untouched by the compact rung:\n--- collapsed ---\n%s\n--- short ---\n%s", collapsed, short)
	}
	if !strings.Contains(short, strings.TrimSpace(handoffBody)) {
		t.Errorf("handoff body must survive whole (its cap is handoffBodyRunes):\n%s", short)
	}

	// Exact cut: space-free filler measures the cap precisely.
	filler := strings.Repeat("x", 1200)
	capped := DigestCollapsedShort(Fold([]event.Event{
		{ID: mint(t), SchemaVersion: event.SchemaV1, Type: event.KindOpenItem, Workstream: "ws1", Status: event.StatusOpen, Body: filler},
	}), "widget")
	for _, l := range strings.Split(capped, "\n") {
		if !strings.HasPrefix(l, "- ") {
			continue
		}
		if !strings.HasSuffix(l, strings.Repeat("x", openItemCompactRunes)+"…") || strings.HasSuffix(l, "x"+strings.Repeat("x", openItemCompactRunes)+"…") {
			t.Errorf("open-item line not cut at exactly openItemCompactRunes:\n%s", l)
		}
	}

	// No open-items → nothing to shorten.
	if DigestCollapsedShort(Fold(nil), "widget") != allCollapsed(Fold(nil), "widget") {
		t.Errorf("last rung of an open-item-less projection should equal the all-collapsed digest")
	}
}

// TestDigestCompactShort locks the MIDDLE degradation rung: DigestCompact's
// kept-newest band, unchanged, with only the open-item headlines capped at
// openItemCompactRunes. The unseen decisions stay visible, the handoffs are
// untouched, a body already under the cap makes the rung a no-op (the hook
// skips it on that byte-identity), and with nothing unseen it is the last
// rung's digest.
func TestDigestCompactShort(t *testing.T) {
	longOpen := strings.Repeat("open loop ", 29) // 290 chars: over openItemCompactRunes
	oldID, anchor, newID := mint(t), mint(t), mint(t)
	events := []event.Event{
		{ID: oldID, SchemaVersion: event.SchemaV1, Type: event.KindDecision, Workstream: "ws1", Area: "hooks", Body: "decision before the anchor"},
		{ID: anchor, SchemaVersion: event.SchemaV1, Type: event.KindHandoff, Workstream: "ws1", Body: "ws1 position"},
		{ID: newID, SchemaVersion: event.SchemaV1, Type: event.KindDecision, Workstream: "ws1", Area: "hooks", Body: "decision after the anchor"},
		{ID: mint(t), SchemaVersion: event.SchemaV1, Type: event.KindOpenItem, Workstream: "ws1", Status: event.StatusOpen, TS: "2026-09-30T12:00:00Z", Body: longOpen},
	}
	proj := Fold(events)
	compact := DigestCompact(proj, "widget", anchor)
	short := DigestCompactShort(proj, "widget", anchor)

	if !strings.Contains(short, "decision after the anchor") || strings.Contains(short, "decision before the anchor") {
		t.Errorf("the unseen band must stay exactly as DigestCompact renders it:\n%s", short)
	}
	if !strings.Contains(short, "(1 older decision(s) elided for size — the newest 1 follow") {
		t.Errorf("the band's elision line must be unchanged:\n%s", short)
	}
	if want := strings.TrimSpace(strings.Repeat("open loop ", 16)) + "…"; strings.Contains(short, strings.TrimSpace(longOpen)) || !strings.Contains(short, want) {
		t.Errorf("open-item headline should be cut at the compact cap:\n%s", short)
	}
	if !strings.Contains(short, "(2026-09-30) ") {
		t.Errorf("date tag lost:\n%s", short)
	}
	// Outside the open-items section the two digests are byte-identical.
	sections := func(d string) string { return d[strings.Index(d, "\n## handoffs"):] }
	if sections(short) != sections(compact) {
		t.Errorf("handoffs and decisions must match DigestCompact:\n--- compact ---\n%s\n--- short ---\n%s", compact, short)
	}

	// Nothing over the cap → the rung changes nothing.
	shortOnly := Fold([]event.Event{
		{ID: mint(t), SchemaVersion: event.SchemaV1, Type: event.KindOpenItem, Workstream: "ws1", Status: event.StatusOpen, Body: "short loop"},
		{ID: mint(t), SchemaVersion: event.SchemaV1, Type: event.KindDecision, Workstream: "ws1", Body: "a decision"},
	})
	if DigestCompactShort(shortOnly, "widget", "") != DigestCompact(shortOnly, "widget", "") {
		t.Errorf("with every open-item under the cap the rung must be byte-identical to DigestCompact")
	}

	// Nothing unseen → the band is empty, which is the last rung's digest.
	above := mint(t)
	if DigestCompactShort(proj, "widget", above) != DigestCollapsedShort(proj, "widget") {
		t.Errorf("with nothing unseen the middle rung should equal the last rung")
	}
}

// TestUnderBudgetRungsKeepFullOpenItemHeadlines: only the two Short rungs
// shorten open-items; Digest and DigestCompact (with or without an unseen
// band) keep the normal openItemBodyRunes headline, so the under-budget path
// and the first degradation rung are unchanged.
func TestUnderBudgetRungsKeepFullOpenItemHeadlines(t *testing.T) {
	body := strings.Repeat("open loop ", 29) // 290 chars
	proj := Fold([]event.Event{
		{ID: mint(t), SchemaVersion: event.SchemaV1, Type: event.KindOpenItem, Workstream: "ws1", Status: event.StatusOpen, Body: body},
	})
	for name, d := range map[string]string{
		"Digest":                     Digest(proj, "widget"),
		"DigestCompact":              DigestCompact(proj, "widget", ""),
		"DigestCompact, none unseen": DigestCompact(proj, "widget", mint(t)),
	} {
		if !strings.Contains(d, strings.TrimSpace(body)) || strings.Contains(d, "…") {
			t.Errorf("%s must keep the full %d-rune open-item headline:\n%s", name, openItemBodyRunes, d)
		}
	}
}

// TestDigestCompactKeepsNewestSinceAnchor locks the FIRST degradation rung: a
// decision newer than the anchor (the workstream's oldest surviving position —
// decided after it, so unseen by its author) survives as an
// index line, while the older tail collapses to the count-plus-pointer line.
// This is the incident-01KWW146C7 guarantee: the all-or-nothing collapse hid a
// sibling's course correction; the recency band must not.
func TestDigestCompactKeepsNewestSinceAnchor(t *testing.T) {
	events, ids := richSet(t)
	proj := Fold(events)
	// richSet's active decisions are decB then supersedeA (ULID-ascending);
	// handoffWS1b sits between them, making it a real anchor: supersedeA is
	// post-anchor news, decB is pre-anchor rationale.
	compact := DigestCompact(proj, "widget", ids.handoffWS1b)

	if !strings.Contains(compact, "supersedes A") {
		t.Errorf("decision newer than the anchor must survive as an index line:\n%s", compact)
	}
	if strings.Contains(compact, "decision B") {
		t.Errorf("decision older than the anchor must be elided:\n%s", compact)
	}
	if !strings.Contains(compact, "(1 older decision(s) elided for size — the newest 1 follow") {
		t.Errorf("partial elision must announce what was dropped and what follows:\n%s", compact)
	}
	// The actionable sections above ## decisions are untouched.
	full := Digest(proj, "widget")
	idx := strings.Index(full, "## decisions")
	if idx < 0 {
		t.Fatalf("full digest missing the decisions heading:\n%s", full)
	}
	if !strings.HasPrefix(compact, full[:idx]) {
		t.Errorf("compact digest must be byte-identical to the full digest above the decisions section:\n--- full ---\n%s\n--- compact ---\n%s", full, compact)
	}

	// An anchor newer than every decision keeps nothing — identical to the
	// full collapse.
	newest := mint(t)
	if DigestCompact(proj, "widget", newest) != allCollapsed(proj, "widget") {
		t.Errorf("an anchor above every decision should degrade to the full collapse")
	}

	// The boundary is STRICT: an anchor exactly equal to the newest decision's
	// own id keeps nothing — "newer" means after the anchor, never at it. A
	// regression to >= would slip past every other case in this suite.
	if DigestCompact(proj, "widget", ids.supersedeA) != allCollapsed(proj, "widget") {
		t.Errorf("an anchor equal to the newest decision id must not keep that decision")
	}

	// KeptDecisions is the rung-selection view of the same rule — it must agree
	// with what DigestCompact renders, since the hook trusts it to pick a rung.
	if got := KeptDecisions(proj, ids.handoffWS1b); got != 1 {
		t.Errorf("KeptDecisions(anchor between the two) = %d, want 1", got)
	}
	if got := KeptDecisions(proj, newest); got != 0 {
		t.Errorf("KeptDecisions(anchor above all) = %d, want 0", got)
	}

	// No anchor (workstream without a handoff): everything is unseen, so with
	// fewer decisions than the cap the compact digest equals the full one.
	if DigestCompact(proj, "widget", "") != Digest(proj, "widget") {
		t.Errorf("anchorless compact under the cap should equal the full digest")
	}
}

// TestDigestCompactCapsKeptBand: even when many decisions are newer than the
// anchor, at most recentDecisionsKept survive — the newest ones — so the kept
// band can re-add ~2KB at most to an over-budget payload.
func TestDigestCompactCapsKeptBand(t *testing.T) {
	n := recentDecisionsKept + 3
	events := make([]event.Event, 0, n)
	var lastBody string
	for i := 0; i < n; i++ {
		lastBody = fmt.Sprintf("decision number %d", i)
		events = append(events, event.Event{
			ID: mint(t), SchemaVersion: event.SchemaV1,
			Type: event.KindDecision, Workstream: "ws1", Body: lastBody,
		})
	}
	proj := Fold(events)
	compact := DigestCompact(proj, "widget", "")

	want := fmt.Sprintf("(3 older decision(s) elided for size — the newest %d follow", recentDecisionsKept)
	if !strings.Contains(compact, want) {
		t.Errorf("cap overflow must elide the oldest and say so; want %q in:\n%s", want, compact)
	}
	if !strings.Contains(compact, lastBody) {
		t.Errorf("the newest decision must survive the cap:\n%s", compact)
	}
	for i := 0; i < 3; i++ {
		if strings.Contains(compact, fmt.Sprintf("decision number %d\n", i)) {
			t.Errorf("decision %d is older than the cap window and must be elided:\n%s", i, compact)
		}
	}

	// Determinism holds on the compact form too: same set, any order, same bytes.
	for _, seed := range []int64{1, 7, 99} {
		if got := DigestCompact(Fold(shuffled(events, seed)), "widget", ""); got != compact {
			t.Fatalf("compact digest changed under input shuffle seed %d", seed)
		}
	}
}

// TestDigestPromotion pins the user-visible outcome of the promote ceremony at
// the digest level (not just the fold): promoted decisions' headlines leave the
// decisions section, the marker's doc-pointer line appears, and the pointer
// address survives the headline cap for realistic doc paths and URLs.
func TestDigestPromotion(t *testing.T) {
	d1 := mint(t)
	d2 := mint(t)
	m := mint(t)
	longDoc := "https://github.com/colinsurprenant/director/issues/4242"
	events := []event.Event{
		{ID: d1, SchemaVersion: event.SchemaV1, Type: event.KindDecision, Workstream: "ws1", Body: "aged rationale ONE"},
		{ID: d2, SchemaVersion: event.SchemaV1, Type: event.KindDecision, Workstream: "ws1", Body: "current decision TWO"},
		{ID: m, SchemaVersion: event.SchemaV1, Type: event.KindDecision, Workstream: "ws1",
			Status: event.StatusPromoted, PromotedTo: longDoc, Refs: []string{d1},
			Body: "promoted → " + longDoc + " (1 decision)"},
	}

	got := Digest(Fold(events), "widget")
	if strings.Contains(got, "aged rationale ONE") {
		t.Errorf("promoted decision's headline still in digest:\n%s", got)
	}
	if !strings.Contains(got, "current decision TWO") {
		t.Errorf("unpromoted decision missing from digest:\n%s", got)
	}
	if !strings.Contains(got, "promoted → "+longDoc) {
		t.Errorf("doc pointer (full address) missing from digest:\n%s", got)
	}
}

// TestDigestDates locks the staleness signal on the ground-truth sections: an
// open-item or handoff line carries its emission date derived from the event's
// own stamped ts (never the clock — determinism must hold), a decision index
// line carries none, and a missing or malformed ts renders no tag rather than
// a wrong one.
func TestDigestDates(t *testing.T) {
	events := []event.Event{
		{ID: mint(t), SchemaVersion: event.SchemaV1, Type: event.KindOpenItem, Workstream: "ws1", Status: event.StatusOpen, Body: "dated loop", TS: "2026-07-07T20:59:33Z"},
		{ID: mint(t), SchemaVersion: event.SchemaV1, Type: event.KindOpenItem, Workstream: "ws1", Status: event.StatusOpen, Risk: event.RiskEscalate, Body: "dated escalation", TS: "2026-07-08T09:00:00Z"},
		{ID: mint(t), SchemaVersion: event.SchemaV1, Type: event.KindOpenItem, Workstream: "ws1", Status: event.StatusOpen, Body: "undated loop"},
		{ID: mint(t), SchemaVersion: event.SchemaV1, Type: event.KindOpenItem, Workstream: "ws1", Status: event.StatusOpen, Body: "mangled loop", TS: "07-15 nonsense"},
		{ID: mint(t), SchemaVersion: event.SchemaV1, Type: event.KindOpenItem, Workstream: "ws1", Status: event.StatusOpen, Body: "impossible loop", TS: "2026-99-99T12:00:00Z"},
		{ID: mint(t), SchemaVersion: event.SchemaV1, Type: event.KindHandoff, Workstream: "ws1", Body: "dated handoff", TS: "2026-07-15T01:02:03Z"},
		{ID: mint(t), SchemaVersion: event.SchemaV1, Type: event.KindDecision, Workstream: "ws1", Body: "dated decision", TS: "2026-07-15T01:02:03Z"},
	}
	d := Digest(Fold(events), "widget")

	if !strings.Contains(d, "(2026-07-07) dated loop") {
		t.Errorf("open-item line missing its date tag:\n%s", d)
	}
	// The date sits between the ULID and the risk marker, so scanners keyed on
	// "[risk:escalate]" keep working and the escalate marker stays adjacent to
	// the body.
	if !strings.Contains(d, "(2026-07-08) [risk:escalate] dated escalation") {
		t.Errorf("escalated open-item must render date-then-risk-then-body:\n%s", d)
	}
	if !strings.Contains(d, "(2026-07-15) [ws1] dated handoff") {
		t.Errorf("handoff line missing its date tag:\n%s", d)
	}
	if !strings.Contains(d, " undated loop") || strings.Contains(d, ") undated loop") {
		t.Errorf("ts-less open-item must render without a date tag:\n%s", d)
	}
	if !strings.Contains(d, " mangled loop") || strings.Contains(d, ") mangled loop") {
		t.Errorf("malformed ts must render the line with no tag, not a wrong one (or drop it):\n%s", d)
	}
	// Shape-valid but calendar-impossible (corrupt/hand-edited log): no tag —
	// an authoritative-looking "(2026-99-99)" would weaken every real tag.
	if !strings.Contains(d, " impossible loop") || strings.Contains(d, ") impossible loop") {
		t.Errorf("impossible calendar date must render the line with no tag:\n%s", d)
	}
	if !strings.Contains(d, " dated decision") || strings.Contains(d, ") dated decision") {
		t.Errorf("decision index lines carry no date tag:\n%s", d)
	}
	// Boundary shapes the validator must keep accepting as-is: a date-only ts
	// (exactly 10 chars) tags, and a non-UTC RFC3339 offset tags its date
	// verbatim — the prefix is validated for calendar existence, never
	// normalized (no offset-to-UTC conversion; the bytes pass through as-is).
	dOnly := Digest(Fold([]event.Event{
		{ID: mint(t), SchemaVersion: event.SchemaV1, Type: event.KindOpenItem, Workstream: "ws1", Status: event.StatusOpen, Body: "date-only ts", TS: "2026-07-15"},
		{ID: mint(t), SchemaVersion: event.SchemaV1, Type: event.KindOpenItem, Workstream: "ws1", Status: event.StatusOpen, Body: "offset ts", TS: "2026-07-15T23:59:00+02:00"},
	}), "widget")
	if !strings.Contains(dOnly, "(2026-07-15) date-only ts") {
		t.Errorf("date-only ts (exactly 10 chars) must tag:\n%s", dOnly)
	}
	if !strings.Contains(dOnly, "(2026-07-15) offset ts") {
		t.Errorf("offset ts must tag its date verbatim, without normalization:\n%s", dOnly)
	}

	// Determinism holds with dates present: same set, any order, same bytes.
	for _, seed := range []int64{1, 7, 99} {
		if got := Digest(Fold(shuffled(events, seed)), "widget"); got != d {
			t.Fatalf("dated digest changed under input shuffle seed %d", seed)
		}
	}
}

// TestDigestConcludedHandoffs pins the user-visible outcome of conclusion at
// the digest and manifest levels (the fold rule itself is locked in
// fold_test.go): a concluded workstream's handoff line leaves ## handoffs, a
// live sibling's stays, the section degrades to "(none)" when every
// workstream is concluded, and the manifest records what was retired.
func TestDigestConcludedHandoffs(t *testing.T) {
	hDead := mint(t)
	hLive := mint(t)
	note := mint(t)
	events := []event.Event{
		{ID: hDead, SchemaVersion: event.SchemaV1, Type: event.KindHandoff, Workstream: "ws-dead", Body: "READY FOR MERGE, awaiting user go"},
		{ID: hLive, SchemaVersion: event.SchemaV1, Type: event.KindHandoff, Workstream: "ws-live", Body: "mid-task position"},
		{ID: note, SchemaVersion: event.SchemaV1, Type: event.KindNote, Workstream: "ws-dead", Refs: []string{hDead}, Body: "ws-dead complete — PR merged"},
	}
	proj := Fold(events)
	d := Digest(proj, "widget")

	if strings.Contains(d, "[ws-dead]") || strings.Contains(d, "READY FOR MERGE") {
		t.Errorf("concluded workstream's handoff still in the digest — the phantom resume point survives:\n%s", d)
	}
	if !strings.Contains(d, "[ws-live] mid-task position") {
		t.Errorf("live workstream's handoff missing from the digest:\n%s", d)
	}

	m := BuildManifest(proj, "widget", "/some/log.ndjson", events)
	if !reflect.DeepEqual(m.ConcludedHandoffs, []string{hDead}) {
		t.Errorf("manifest concluded_handoffs = %v, want [%s]", m.ConcludedHandoffs, hDead)
	}
	if !reflect.DeepEqual(m.Workstreams, []string{"ws-live"}) {
		t.Errorf("manifest workstreams = %v, want [ws-live]", m.Workstreams)
	}

	// Every workstream concluded → the section is an explicit "(none)", never
	// a missing header.
	all := Digest(Fold(events[:1:1]), "widget") // dead handoff alone, un-concluded control
	if !strings.Contains(all, "[ws-dead]") {
		t.Fatalf("control digest missing the un-concluded handoff:\n%s", all)
	}
	solo := Digest(Fold([]event.Event{events[0], events[2]}), "widget")
	if !strings.Contains(solo, "## handoffs\n(none)\n") {
		t.Errorf("fully concluded log must render an explicit empty handoffs section:\n%s", solo)
	}
}

// TestDigestParallelPositionsStack pins the multi-survivor digest shape (the
// fold rule itself is locked in fold_test.go): two parallel positions of
// ONE workstream render as two lines under the same [ws] tag, ULID-ascending,
// in the same line grammar as a single position — a reading session must see
// both, since neither superseded the other. The consumed position is gone from
// the section but recorded in the manifest.
func TestDigestParallelPositionsStack(t *testing.T) {
	shared, hA, hB, hSibling := mint(t), mint(t), mint(t), mint(t)
	events := []event.Event{
		handoffEvent(shared, "ws1", "position both sessions read"),
		handoffEvent(hA, "ws1", "session A position", shared),
		handoffEvent(hB, "ws1", "session B position", shared),
		handoffEvent(hSibling, "ws2", "sibling workstream position"),
	}
	proj := Fold(events)
	d := Digest(proj, "widget")

	lineA := "- " + hA + " [ws1] session A position\n"
	lineB := "- " + hB + " [ws1] session B position\n"
	atA, atB := strings.Index(d, lineA), strings.Index(d, lineB)
	if atA < 0 || atB < 0 {
		t.Fatalf("both parallel positions must render, in the single-position line grammar:\n%s", d)
	}
	if atA > atB {
		t.Errorf("a workstream's positions must render ULID-ascending (oldest first):\n%s", d)
	}
	// Workstreams stay sorted around the stack, and the consumed position is
	// gone: a superseded line resurfacing is the bug this rule exists to stop.
	if at := strings.Index(d, "[ws2] sibling workstream position"); at < atB {
		t.Errorf("ws2's line must follow ws1's whole stack (sorted keys):\n%s", d)
	}
	if strings.Contains(d, shared) {
		t.Errorf("the explicitly superseded position must leave the digest:\n%s", d)
	}

	// The stack marker: same sentence the brief uses (TestBriefParallelPositions),
	// indented under the workstream's lines so the digest's one-line-per-entry
	// grammar still reads, and emitted ONLY in the >1 state — repeated [ws1]
	// lines otherwise look like a duplicated render. It reports the state and
	// prescribes nothing.
	marker := "  (2 parallel positions on this workstream)\n"
	if at := strings.Index(d, marker); at < atB {
		t.Errorf("the marker line must follow the workstream's whole stack:\n%s", d)
	}
	if strings.Count(d, "parallel positions on this workstream") != 1 {
		t.Errorf("only the stacked workstream earns the marker (ws2 has one position):\n%s", d)
	}
	if strings.Contains(d, "un-consolidated") || strings.Contains(d, "consolidates") {
		t.Errorf("the retired marker wording must be gone:\n%s", d)
	}

	m := BuildManifest(proj, "widget", "/some/log.ndjson", events)
	if !reflect.DeepEqual(m.SupersededHandoffs, []string{shared}) {
		t.Errorf("manifest superseded_handoffs = %v, want [%s]", m.SupersededHandoffs, shared)
	}
	if !reflect.DeepEqual(m.Workstreams, []string{"ws1", "ws2"}) {
		t.Errorf("manifest workstreams = %v, want [ws1 ws2] (one entry per workstream, not per position)", m.Workstreams)
	}

	// Never nil, like concluded_handoffs: the §9 artifact is diffable, so the
	// first supersession must not flip the field null → [...].
	data, err := json.Marshal(BuildManifest(Fold(nil), "widget", "/some/log.ndjson", nil))
	if err != nil {
		t.Fatalf("marshal empty manifest: %v", err)
	}
	if !strings.Contains(string(data), `"superseded_handoffs":[]`) {
		t.Errorf("empty manifest must marshal superseded_handoffs as [], got:\n%s", data)
	}
}

// TestDigestNewerSchemaLine is C17(b) for the digest: a projection that counted
// events from a newer director says so on the line right after the heading, in
// every degradation rung, and says nothing otherwise (the digest of a log this
// build fully understands is byte-identical to what it was).
func TestDigestNewerSchemaLine(t *testing.T) {
	a, b := mint(t), mint(t)
	events := []event.Event{
		handoffEvent(a, "ws1", "an ordinary position"),
		{ID: b, SchemaVersion: 3, Type: event.KindDecision, Workstream: "ws1", Body: "from a newer binary"},
	}
	proj := Fold(events)
	if proj.NewerSchema != 1 {
		t.Fatalf("setup: NewerSchema = %d, want 1", proj.NewerSchema)
	}
	const line = "⚠ 1 event(s) from a newer director (schema ≥3): this view is approximate; upgrade director.\n"
	for name, d := range map[string]string{
		"Digest":             Digest(proj, "widget"),
		"DigestCompact":      DigestCompact(proj, "widget", ""),
		"DigestCompactShort": DigestCompactShort(proj, "widget", ""),
		"DigestCollapsed":    DigestCollapsedShort(proj, "widget"),
	} {
		if !strings.HasPrefix(d, "# director render — widget\n"+line+"\n## open-items\n") {
			t.Errorf("%s: the newer-schema line must follow the heading directly:\n%s", name, d)
		}
	}

	// N = 0: the digest carries no line at all.
	clean := Digest(Fold(events[:1]), "widget")
	if strings.Contains(clean, "newer director") || !strings.HasPrefix(clean, "# director render — widget\n\n## open-items\n") {
		t.Errorf("a digest with no newer-schema event must be unchanged:\n%s", clean)
	}
	// The count in the line is the projection's.
	more := Fold(append(events, event.Event{ID: mint(t), SchemaVersion: 9, Type: event.KindNote, Workstream: "ws1", Body: "n"}))
	if !strings.Contains(Digest(more, "widget"), "⚠ 2 event(s) from a newer director (schema ≥3)") {
		t.Errorf("the line must carry the projection's count:\n%s", Digest(more, "widget"))
	}
}

// TestListLinesHoldNoControlCharacters: a stored body is free text, and a terminal
// escape sequence in one must not get through any line that lists it. Each body has a
// name of its own, so a line that is missing shows.
func TestListLinesHoldNoControlCharacters(t *testing.T) {
	const raw = " one\r\ntwo\tthree\x1b[2J\u2028four"
	const flat = " one two three [2J four"
	ev := func(n int, kind event.Kind, ws, name string) event.Event {
		e := event.Event{ID: sid(n), SchemaVersion: event.SchemaVersion, Type: kind, Workstream: ws, Body: name + raw}
		if kind == event.KindOpenItem {
			e.Status = event.StatusOpen
		}
		return e
	}
	events := []event.Event{
		ev(1, event.KindOpenItem, "w", "item"),
		ev(2, event.KindDecision, "w", "decision"),
		ev(3, event.KindHandoff, "w", "handoff"),
		ev(4, event.KindOpenItem, "x", "related"),
	}
	proj := Fold(events)
	hub := t.TempDir()
	store := event.NewStore(hub, "k")
	for _, e := range events {
		if err := store.Append(e); err != nil {
			t.Fatalf("seed: %v", err)
		}
	}
	brief, err := BriefProject(hub, "k")
	if err != nil {
		t.Fatalf("BriefProject: %v", err)
	}
	for view, tc := range map[string]struct {
		out    string
		bodies []string
	}{
		"digest":           {Digest(proj, "k"), []string{"item", "decision", "handoff", "related"}},
		"brief":            {brief, []string{"item", "decision", "handoff", "related"}},
		"open-items":       {OpenItemsFor(proj, "w"), []string{"item"}},
		"open-items --all": {OpenItemsAll(proj), []string{"item", "related"}},
		"closeout":         {OpenItemsCloseout(events, proj, "w", "w"), []string{"item", "related"}},
		"one event's line": {EventLine(events[0], 100), []string{"item"}},
	} {
		if strings.ContainsAny(tc.out, "\x1b\t\r\u2028") {
			t.Errorf("%s passes a control character on: %q", view, tc.out)
		}
		for _, name := range tc.bodies {
			if !strings.Contains(tc.out, name+flat) {
				t.Errorf("%s lacks the %s's body flattened: %q", view, name, tc.out)
			}
		}
	}
}

// TestLifecycleErrorsHoldNoControlCharacters: search --json prints these errors, and
// the id in them comes from a log line nothing validated.
func TestLifecycleErrorsHoldNoControlCharacters(t *testing.T) {
	const id = "id\x1b[2J"
	reused := Projection{Retired: map[string]Retirement{id: {By: sid(1), Verb: VerbPromoted}}}
	for name, tc := range map[string]struct {
		proj Projection
		kind event.Kind
	}{
		"unknown kind":       {Projection{}, "odd"},
		"in no set":          {Projection{}, event.KindNote},
		"another kind's end": {reused, event.KindNote},
	} {
		_, err := LifecycleOf(tc.proj, event.Event{ID: id, Type: tc.kind, Workstream: "w"})
		if err == nil || strings.Contains(err.Error(), "\x1b") || !strings.Contains(err.Error(), "id [2J") {
			t.Errorf("%s: error %q, want one that names the id flattened", name, err)
		}
	}
}

// TestWriteManifestRefusesAKeyThatLeavesTheHub: the key is part of the file name,
// so one with a path in it could replace any .json file the user can write.
func TestWriteManifestRefusesAKeyThatLeavesTheHub(t *testing.T) {
	root := t.TempDir()
	hub := filepath.Join(root, "hub")
	settings := filepath.Join(root, ".claude", "settings.json")
	if err := os.MkdirAll(filepath.Dir(settings), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(settings, []byte("mine"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"x/../../../.claude/settings", "/../../../.claude/settings", "..", ""} {
		if err := WriteManifest(hub, Manifest{RepoKey: key}); err == nil {
			t.Errorf("key %q: manifest written, want a refusal", key)
		}
	}
	if b, err := os.ReadFile(settings); err != nil || string(b) != "mine" {
		t.Errorf("a file outside the hub changed: %q (%v)", b, err)
	}
	if _, err := os.Stat(hub); !os.IsNotExist(err) {
		t.Errorf("a refused key still created something under the hub: %v", err)
	}
}
