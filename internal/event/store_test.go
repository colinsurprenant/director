package event

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
)

// skipIfNoSymlinks skips a test that must create a symlink: on Windows that
// needs privileges, so the symlink-classification branches are verified on unix
// only (the regular-file branch, which needs no symlink, still runs everywhere).
func skipIfNoSymlinks(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("symlink creation needs privileges on Windows")
	}
}

// newEvent builds a minimally-valid note event for store tests. It reuses the
// mustID helper defined in event_test.go (same package).
func newEvent(t *testing.T, body string) Event {
	t.Helper()
	return Event{
		ID:            mustID(t),
		SchemaVersion: SchemaV1,
		Type:          KindNote,
		Workstream:    "director-main-7f3a2b",
		Area:          "event",
		Body:          body,
	}
}

// TestAppendConcurrencySmoke is the test that retires the §4.1 loss fear for the
// Go writer (§13 t1): N goroutines each append M events to the SAME store at
// once; afterward exactly N*M valid lines must be present, none lost or torn.
// Run under -race.
func TestAppendConcurrencySmoke(t *testing.T) {
	const (
		goroutines = 50
		perG       = 20
	)
	store := NewStore(t.TempDir(), "concurrency-repo")

	// Pre-mint every event on the test goroutine: newEvent → mustID calls t.Fatalf,
	// and t's Fatal* family is only valid from the goroutine running the test. Workers
	// then race purely on Append — the thing under test — over pre-built events.
	batches := make([][]Event, goroutines)
	for g := range batches {
		batches[g] = make([]Event, perG)
		for i := range batches[g] {
			batches[g][i] = newEvent(t, "concurrent")
		}
	}

	var wg sync.WaitGroup
	wg.Add(goroutines)
	errs := make(chan error, goroutines*perG)
	for g := 0; g < goroutines; g++ {
		go func(evs []Event) {
			defer wg.Done()
			for _, ev := range evs {
				if err := store.Append(ev); err != nil {
					errs <- err
				}
			}
		}(batches[g])
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent Append: %v", err)
	}

	events, err := store.ReadAll()
	if err != nil {
		t.Fatalf("ReadAll: %v", err)
	}
	if want := goroutines * perG; len(events) != want {
		t.Fatalf("lost lines: got %d events, want %d", len(events), want)
	}
	// Every line round-tripped through Unmarshal in ReadAll; assert each is a
	// structurally valid, unique event so a torn write would also be caught.
	seen := make(map[string]struct{}, len(events))
	for _, ev := range events {
		if err := ev.Validate(); err != nil {
			t.Fatalf("invalid event in log: %v (%+v)", err, ev)
		}
		if _, dup := seen[ev.ID]; dup {
			t.Fatalf("duplicate id in log: %s", ev.ID)
		}
		seen[ev.ID] = struct{}{}
	}
}

// TestAppendReadAllRoundTrip locks that appended events come back in order and
// that the on-disk path matches the documented <hub>/projects/<repo>/log.ndjson.
func TestAppendReadAllRoundTrip(t *testing.T) {
	hub := t.TempDir()
	store := NewStore(hub, "round-trip-repo")

	want := []Event{
		newEvent(t, "first"),
		newEvent(t, "second"),
		newEvent(t, "third"),
	}
	for _, ev := range want {
		if err := store.Append(ev); err != nil {
			t.Fatalf("Append: %v", err)
		}
	}

	if got := store.Path(); got != filepath.Join(hub, "projects", "round-trip-repo", "log.ndjson") {
		t.Fatalf("Path() = %q, unexpected layout", got)
	}

	got, err := store.ReadAll()
	if err != nil {
		t.Fatalf("ReadAll: %v", err)
	}
	if len(got) != len(want) {
		t.Fatalf("ReadAll returned %d events, want %d", len(got), len(want))
	}
	for i := range want {
		if got[i].ID != want[i].ID || got[i].Body != want[i].Body {
			t.Fatalf("event %d out of order: got %s/%q want %s/%q",
				i, got[i].ID, got[i].Body, want[i].ID, want[i].Body)
		}
	}
}

// TestTail covers the ring: last-k in order, k larger than the log, and k<=0.
func TestTail(t *testing.T) {
	store := NewStore(t.TempDir(), "tail-repo")
	const total = 7
	ids := make([]string, total)
	for i := 0; i < total; i++ {
		ev := newEvent(t, "tail")
		ids[i] = ev.ID
		if err := store.Append(ev); err != nil {
			t.Fatalf("Append: %v", err)
		}
	}

	got, err := store.Tail(3)
	if err != nil {
		t.Fatalf("Tail(3): %v", err)
	}
	if len(got) != 3 {
		t.Fatalf("Tail(3) returned %d, want 3", len(got))
	}
	for i, ev := range got {
		if want := ids[total-3+i]; ev.ID != want {
			t.Fatalf("Tail(3)[%d] = %s, want %s (order broken)", i, ev.ID, want)
		}
	}

	// k larger than the log returns everything, in order.
	all, err := store.Tail(100)
	if err != nil {
		t.Fatalf("Tail(100): %v", err)
	}
	if len(all) != total {
		t.Fatalf("Tail(100) returned %d, want %d", len(all), total)
	}
	for i := range ids {
		if all[i].ID != ids[i] {
			t.Fatalf("Tail(100)[%d] = %s, want %s", i, all[i].ID, ids[i])
		}
	}

	if got, err := store.Tail(0); err != nil || len(got) != 0 {
		t.Fatalf("Tail(0) = (%v, %v), want ([], nil)", got, err)
	}
}

// TestReadMissingLog asserts an unwritten project reads as empty, not an error.
func TestReadMissingLog(t *testing.T) {
	store := NewStore(t.TempDir(), "never-written")

	all, err := store.ReadAll()
	if err != nil {
		t.Fatalf("ReadAll on missing log: %v", err)
	}
	if len(all) != 0 {
		t.Fatalf("ReadAll on missing log returned %d events, want 0", len(all))
	}

	tail, err := store.Tail(5)
	if err != nil {
		t.Fatalf("Tail on missing log: %v", err)
	}
	if len(tail) != 0 {
		t.Fatalf("Tail on missing log returned %d events, want 0", len(tail))
	}
}

// TestReadProjectPathAsFileErrors: a <hub>/projects/<repoKey> path that exists as
// a regular FILE (where the project directory belongs) must surface as a real
// error, never as an empty log — a silently-empty read of the system-of-record
// is the §9/LIE-TEST failure class. Portable classification via logTrulyAbsent:
// unix Open hits ENOTDIR and fails loud already; Windows hits
// ERROR_PATH_NOT_FOUND and, without the parent-dir re-check, would misread it as
// "no log yet" (twin of fleet.TestDoneWorkstreamFleetPathAsFileErrors).
func TestReadProjectPathAsFileErrors(t *testing.T) {
	store := NewStore(t.TempDir(), "broken-repo")
	projectDir := filepath.Dir(store.Path()) // <hub>/projects/broken-repo
	if err := os.MkdirAll(filepath.Dir(projectDir), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(projectDir, []byte("not a dir"), 0o644); err != nil {
		t.Fatal(err)
	}

	if _, err := store.ReadAll(); err == nil {
		t.Fatal("ReadAll on a project path that is a regular file must error, not read as empty")
	}
	if _, err := store.Tail(5); err == nil {
		t.Fatal("Tail on a project path that is a regular file must error, not read as empty")
	}
}

// TestReadProjectDirWithoutLogIsEmpty guards the other side of logTrulyAbsent's
// parent-dir re-check: when the project directory exists but the log file has
// not been written yet, the read is empty, not an error. A real, empty project
// must not be misclassified as a broken surface.
func TestReadProjectDirWithoutLogIsEmpty(t *testing.T) {
	store := NewStore(t.TempDir(), "empty-project")
	if err := os.MkdirAll(filepath.Dir(store.Path()), 0o755); err != nil {
		t.Fatal(err)
	}

	all, err := store.ReadAll()
	if err != nil {
		t.Fatalf("ReadAll on an existing-but-empty project dir: %v", err)
	}
	if len(all) != 0 {
		t.Fatalf("ReadAll returned %d events, want 0", len(all))
	}
}

// TestReadProjectPathAsDanglingSymlinkErrors: a <hub>/projects/<repoKey> that is
// a symlink to a nonexistent target is a broken surface, not an absent log —
// it must error, never read as empty. os.Stat follows the link and reports
// not-exist; logTrulyAbsent's Lstat tiebreak keeps it failing loud (mirroring
// fleet.dirTrulyAbsent's dangling-symlink stance).
func TestReadProjectPathAsDanglingSymlinkErrors(t *testing.T) {
	skipIfNoSymlinks(t)
	store := NewStore(t.TempDir(), "dangling-repo")
	projectDir := filepath.Dir(store.Path())
	if err := os.MkdirAll(filepath.Dir(projectDir), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(t.TempDir(), "gone"), projectDir); err != nil {
		t.Fatal(err)
	}

	if _, err := store.ReadAll(); err == nil {
		t.Fatal("ReadAll on a project path that is a dangling symlink must error, not read as empty")
	}
	if _, err := store.Tail(5); err == nil {
		t.Fatal("Tail on a project path that is a dangling symlink must error, not read as empty")
	}
}

// TestReadProjectPathAsSymlinkedDirIsEmpty guards the valid-symlink branch: a
// project dir reached through a symlink to a REAL, empty directory is a fresh
// project and reads empty, not an error — the case a naive Lstat classification
// would wrongly fail loud.
func TestReadProjectPathAsSymlinkedDirIsEmpty(t *testing.T) {
	skipIfNoSymlinks(t)
	store := NewStore(t.TempDir(), "symlinked-repo")
	projectDir := filepath.Dir(store.Path())
	if err := os.MkdirAll(filepath.Dir(projectDir), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(t.TempDir(), projectDir); err != nil {
		t.Fatal(err)
	}

	all, err := store.ReadAll()
	if err != nil {
		t.Fatalf("ReadAll through a symlinked project dir: %v", err)
	}
	if len(all) != 0 {
		t.Fatalf("ReadAll returned %d events, want 0", len(all))
	}
}

// TestReadLogFileAsDanglingSymlinkErrors: the log file itself being a symlink to
// a nonexistent target is a broken surface, not an absent log. Open follows the
// link to a missing target (not-exist) and the parent is a real directory, so
// logTrulyAbsent must Lstat the log path itself to catch the dangling link and
// fail loud — parity with fleet.dirTrulyAbsent, which Lstats its exact target.
func TestReadLogFileAsDanglingSymlinkErrors(t *testing.T) {
	skipIfNoSymlinks(t)
	store := NewStore(t.TempDir(), "dangling-log-repo")
	logPath := store.Path()
	if err := os.MkdirAll(filepath.Dir(logPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(t.TempDir(), "gone"), logPath); err != nil {
		t.Fatal(err)
	}

	if _, err := store.ReadAll(); err == nil {
		t.Fatal("ReadAll on a log file that is a dangling symlink must error, not read as empty")
	}
	if _, err := store.Tail(5); err == nil {
		t.Fatal("Tail on a log file that is a dangling symlink must error, not read as empty")
	}
}

// TestReadAncestorAsFileErrors: a broken component ABOVE the project dir — here
// <hub>/projects existing as a regular file — must fail loud, not read as empty.
// logTrulyAbsent walks ancestors rather than checking only the immediate parent:
// unix fails loud at Open (ENOTDIR), but on Windows every broken ancestor
// collapses to ERROR_PATH_NOT_FOUND, so a one-level check would read the broken
// hub as an empty log.
func TestReadAncestorAsFileErrors(t *testing.T) {
	hub := t.TempDir()
	store := NewStore(hub, "repo")
	projectsDir := filepath.Dir(filepath.Dir(store.Path())) // <hub>/projects
	if err := os.WriteFile(projectsDir, []byte("not a dir"), 0o644); err != nil {
		t.Fatal(err)
	}

	if _, err := store.ReadAll(); err == nil {
		t.Fatal("ReadAll with an ancestor that is a regular file must error, not read as empty")
	}
	if _, err := store.Tail(5); err == nil {
		t.Fatal("Tail with an ancestor that is a regular file must error, not read as empty")
	}
}

// TestReadAncestorAsDanglingSymlinkErrors: an ancestor (<hub>/projects) that is a
// symlink to a missing target is a broken surface. Open and both re-checks
// report not-exist because the dangling ancestor cannot be traversed, so the
// ancestor walk must find the dangling link via Lstat at its own level and fail
// loud rather than folding it into "absent".
func TestReadAncestorAsDanglingSymlinkErrors(t *testing.T) {
	skipIfNoSymlinks(t)
	hub := t.TempDir()
	store := NewStore(hub, "repo")
	projectsDir := filepath.Dir(filepath.Dir(store.Path())) // <hub>/projects
	if err := os.Symlink(filepath.Join(t.TempDir(), "gone"), projectsDir); err != nil {
		t.Fatal(err)
	}

	if _, err := store.ReadAll(); err == nil {
		t.Fatal("ReadAll with a dangling-symlink ancestor must error, not read as empty")
	}
	if _, err := store.Tail(5); err == nil {
		t.Fatal("Tail with a dangling-symlink ancestor must error, not read as empty")
	}
}

// TestReadAncestorAsSymlinkedDirIsEmpty guards the valid side of the ancestor
// walk: an ancestor reached through a symlink to a REAL directory is fine, and a
// genuinely-absent log below it reads empty, not an error.
func TestReadAncestorAsSymlinkedDirIsEmpty(t *testing.T) {
	skipIfNoSymlinks(t)
	hub := t.TempDir()
	store := NewStore(hub, "repo")
	projectsDir := filepath.Dir(filepath.Dir(store.Path())) // <hub>/projects
	if err := os.Symlink(t.TempDir(), projectsDir); err != nil {
		t.Fatal(err)
	}

	all, err := store.ReadAll()
	if err != nil {
		t.Fatalf("ReadAll through a symlinked ancestor dir: %v", err)
	}
	if len(all) != 0 {
		t.Fatalf("ReadAll returned %d events, want 0", len(all))
	}
}

// TestAppendRejectsInvalid confirms the store validates before writing: an
// invalid event must surface the error and leave the log empty (no partial line).
func TestAppendRejectsInvalid(t *testing.T) {
	store := NewStore(t.TempDir(), "reject-repo")
	bad := newEvent(t, "bad")
	bad.Type = "blocker" // absorbed kind — rejected by Validate

	if err := store.Append(bad); err == nil {
		t.Fatal("Append(invalid) = nil, want error")
	}

	all, err := store.ReadAll()
	if err != nil {
		t.Fatalf("ReadAll: %v", err)
	}
	if len(all) != 0 {
		t.Fatalf("invalid event was written: log has %d events, want 0", len(all))
	}
}

// TestAppendRejectsDuplicateID locks the fold-determinism guard: a reused ULID
// is refused before it reaches the log (two events sharing an id have no total
// order), while distinct ids append freely around it.
func TestAppendRejectsDuplicateID(t *testing.T) {
	store := NewStore(t.TempDir(), "dup-repo")

	first := newEvent(t, "original")
	if err := store.Append(first); err != nil {
		t.Fatalf("Append(first): %v", err)
	}

	replay := newEvent(t, "replayed under the same id")
	replay.ID = first.ID
	if err := store.Append(replay); err == nil {
		t.Fatal("Append(duplicate id) = nil, want error")
	} else if !strings.Contains(err.Error(), first.ID) {
		t.Errorf("duplicate-id error does not name the id: %v", err)
	}

	other := newEvent(t, "distinct id still appends")
	if err := store.Append(other); err != nil {
		t.Fatalf("Append(other) after rejected duplicate: %v", err)
	}

	all, err := store.ReadAll()
	if err != nil {
		t.Fatalf("ReadAll: %v", err)
	}
	if len(all) != 2 {
		t.Fatalf("log has %d events, want 2 (duplicate must not be written)", len(all))
	}
	if all[0].Body != "original" || all[1].Body != "distinct id still appends" {
		t.Fatalf("log content wrong: %q / %q", all[0].Body, all[1].Body)
	}
}

// TestAppendSurvivesUnreadableLog locks the availability side of the
// duplicate-id guard: when the log cannot be READ, the check degrades and the
// append still lands — emission must survive a read-broken log rather than
// brick the write path on a defense-in-depth scan.
func TestAppendSurvivesUnreadableLog(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("chmod permission bits do not gate reads on Windows")
	}
	if os.Getuid() == 0 {
		t.Skip("chmod 0 does not bar root from reading")
	}
	store := NewStore(t.TempDir(), "unreadable-repo")
	if err := store.Append(newEvent(t, "seed")); err != nil {
		t.Fatalf("Append(seed): %v", err)
	}
	if err := os.Chmod(store.Path(), 0o200); err != nil { // write-only: append works, read denied
		t.Fatalf("chmod: %v", err)
	}
	defer os.Chmod(store.Path(), 0o644)

	if err := store.Append(newEvent(t, "landed while unreadable")); err != nil {
		t.Fatalf("Append on unreadable log: %v", err)
	}

	if err := os.Chmod(store.Path(), 0o644); err != nil {
		t.Fatalf("chmod back: %v", err)
	}
	all, err := store.ReadAll()
	if err != nil {
		t.Fatalf("ReadAll: %v", err)
	}
	if len(all) != 2 || all[1].Body != "landed while unreadable" {
		t.Fatalf("append did not land: %d events", len(all))
	}
}

// TestAppendBodySizeBound locks the M3 write/read invariant: a body at the cap
// appends AND reads back (the largest write-accepted line is always within the
// reader's scanner limit), while an over-cap body is rejected before any write.
func TestAppendBodySizeBound(t *testing.T) {
	store := NewStore(t.TempDir(), "bodysize-repo")

	// At the cap: write-accepted and fully readable back.
	if err := store.Append(newEvent(t, strings.Repeat("x", MaxBodyBytes))); err != nil {
		t.Fatalf("Append at-cap body: %v", err)
	}
	got, err := store.ReadAll()
	if err != nil {
		t.Fatalf("ReadAll after at-cap append: %v", err)
	}
	if len(got) != 1 || len(got[0].Body) != MaxBodyBytes {
		t.Fatalf("at-cap body did not round-trip: %d events, body len %d", len(got), len(got[0].Body))
	}

	// Over the cap: rejected before write, log unchanged.
	if err := store.Append(newEvent(t, strings.Repeat("x", MaxBodyBytes+1))); err == nil {
		t.Fatal("Append(over-cap) = nil, want error")
	}
	got, err = store.ReadAll()
	if err != nil {
		t.Fatalf("ReadAll after over-cap append: %v", err)
	}
	if len(got) != 1 {
		t.Fatalf("over-cap body must not be written: log has %d events, want 1", len(got))
	}
}

// TestAppendRejectsOversizedLine pins the writer/reader contract: a line the
// scanner would reject (> maxLineBytes) is refused at Append instead of being
// written — one oversized line would otherwise brick every projection over the
// log. Field caps make this unreachable via prose; unbounded refs are the vector.
func TestAppendRejectsOversizedLine(t *testing.T) {
	store := NewStore(t.TempDir(), "oversized-repo")
	one := mustID(t)
	refs := make([]string, 45000) // ~1.2 MB of refs on one line
	for i := range refs {
		refs[i] = one
	}
	ev := Event{
		ID: mustID(t), SchemaVersion: SchemaV1, Type: KindDecision,
		Workstream: "ws1", Refs: refs, Body: "oversized",
	}
	if err := ev.Validate(); err != nil {
		t.Fatalf("Validate: %v (the event itself is structurally valid; only the line is too long)", err)
	}

	if err := store.Append(ev); err == nil {
		t.Fatal("Append(oversized) = nil error, want refusal")
	}
	got, err := store.ReadAll()
	if err != nil {
		t.Fatalf("ReadAll after refused append: %v — the log must stay readable", err)
	}
	if len(got) != 0 {
		t.Fatalf("refused append still wrote %d events, want 0", len(got))
	}
}

// TestAppendLineLimitBoundary pins the exact writer/reader boundary: a framed
// line (JSON + '\n') of exactly maxLineBytes is the largest the scanner can
// tokenize mid-file — the buffer must hold the JSON AND its newline to find the
// token — so Append accepts exactly that and refuses one byte more. This is the
// contract TestAppendRejectsOversizedLine asserts at scale, pinned at the edge.
func TestAppendLineLimitBoundary(t *testing.T) {
	build := func(t *testing.T, framedLen int) Event {
		t.Helper()
		ref := mustID(t)
		ev := Event{
			ID: mustID(t), SchemaVersion: SchemaV1, Type: KindDecision,
			Workstream: "ws1", Body: "",
		}
		// Grow via refs to within a body's reach of the target, then land the
		// exact framed length with the body (1 byte per 'x', no JSON escaping).
		probe, err := Marshal(ev)
		if err != nil {
			t.Fatalf("Marshal probe: %v", err)
		}
		perRef := len(ref) + len(`"",`)
		refsBudget := framedLen - len(probe) - MaxBodyBytes/2
		nRefs := refsBudget/perRef + 1
		ev.Refs = make([]string, nRefs)
		for i := range ev.Refs {
			ev.Refs[i] = ref
		}
		withRefs, err := Marshal(ev)
		if err != nil {
			t.Fatalf("Marshal with refs: %v", err)
		}
		// Body is omitempty, so adding it costs field scaffolding beyond the
		// payload bytes — measure the overhead instead of assuming it.
		ev.Body = "x"
		withOne, err := Marshal(ev)
		if err != nil {
			t.Fatalf("Marshal with 1-byte body: %v", err)
		}
		overhead := len(withOne) - len(withRefs) - 1
		pad := framedLen - 1 - len(withRefs) - overhead // -1 for the '\n' Append adds
		if pad < 1 || pad > MaxBodyBytes {
			t.Fatalf("test arithmetic off: pad = %d", pad)
		}
		ev.Body = strings.Repeat("x", pad)
		framed, err := Marshal(ev)
		if err != nil {
			t.Fatalf("Marshal padded: %v", err)
		}
		if got := len(framed) + 1; got != framedLen {
			t.Fatalf("built framed length %d, want %d", got, framedLen)
		}
		if err := ev.Validate(); err != nil {
			t.Fatalf("Validate: %v", err)
		}
		return ev
	}

	t.Run("exactly at the limit round-trips", func(t *testing.T) {
		store := NewStore(t.TempDir(), "boundary-ok-repo")
		ev := build(t, maxLineBytes)
		if err := store.Append(ev); err != nil {
			t.Fatalf("Append(at limit) = %v, want success", err)
		}
		// A second, ordinary event proves the scanner tokenizes PAST the
		// max-size line mid-file, not just up to it.
		if err := store.Append(newEvent(t, "after the big one")); err != nil {
			t.Fatalf("Append(follow-up) = %v", err)
		}
		got, err := store.ReadAll()
		if err != nil {
			t.Fatalf("ReadAll: %v", err)
		}
		if len(got) != 2 || got[0].ID != ev.ID {
			t.Fatalf("read %d events, want 2 with the big line first", len(got))
		}
	})

	t.Run("one byte over is refused", func(t *testing.T) {
		store := NewStore(t.TempDir(), "boundary-over-repo")
		ev := build(t, maxLineBytes+1)
		if err := store.Append(ev); err == nil {
			t.Fatal("Append(one over) = nil error, want refusal")
		}
		if got, _ := store.ReadAll(); len(got) != 0 {
			t.Fatalf("refused append wrote %d events, want 0", len(got))
		}
	})
}

// TestStoreRefusesAKeyThatLeavesTheHub: whatever a caller forgot to check, the
// store neither reads nor writes a log outside <hub>/projects/<one folder>.
func TestStoreRefusesAKeyThatLeavesTheHub(t *testing.T) {
	root := t.TempDir()
	hub := filepath.Join(root, "hub")
	planted := NewStore(filepath.Join(root, "planted"), "p")
	ev, err := Emit(planted, "ws", EmitParams{Type: KindDecision, Area: "x", Body: "planted"})
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"../../planted/projects/p", "x/../../../planted/projects/p", "a/b", "p/", "..", ".", "", root} {
		s := NewStore(hub, key)
		if evs, err := s.ReadAll(); err == nil {
			t.Errorf("key %q: read %d event(s), want a refusal", key, len(evs))
		}
		if evs, err := s.Tail(1); err == nil {
			t.Errorf("key %q: Tail returned %d event(s), want a refusal", key, len(evs))
		}
		visited := 0
		if _, err := s.ScanTolerant(func(Event) error { visited++; return nil }); err == nil || visited != 0 {
			t.Errorf("key %q: ScanTolerant visited %d event(s), error %v; want a refusal", key, visited, err)
		}
		if err := s.Append(ev); err == nil {
			t.Errorf("key %q: appended, want a refusal", key)
		}
	}
	if _, err := os.Stat(hub); !os.IsNotExist(err) {
		t.Errorf("a refused key still created something under the hub: %v", err)
	}
	if evs, err := planted.ReadAll(); err != nil || len(evs) != 1 {
		t.Errorf("the log outside the hub changed: %d event(s), %v", len(evs), err)
	}
	// Unusual but inside the hub: the all-projects brief reads such folders.
	if _, err := NewStore(hub, "my project").ReadAll(); err != nil {
		t.Errorf("a folder name with a space is still in the hub: %v", err)
	}
}
