package fleet

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

const idleTTL = 5 * time.Minute

// registerAt is a test helper: register a row with an explicit heartbeat time.
func registerAt(t *testing.T, hub, ws, uuid, handle string, hb time.Time) {
	t.Helper()
	if err := Register(hub, Row{
		Workstream: ws,
		UUID:       uuid,
		Handle:     handle,
	}, hb); err != nil {
		t.Fatalf("Register(%s/%s): %v", ws, uuid, err)
	}
}

// TestLiveSessions locks the per-row view behind the SessionStart concurrency
// hint: only rows of the asked workstream with a heartbeat younger than the
// window, uuids sorted, adopt/manual rows skipped, archived rows skipped, corrupt
// rows skipped, missing fleet dir empty-not-error.
func TestLiveSessions(t *testing.T) {
	hub := t.TempDir()
	now := fixedTime
	registerAt(t, hub, "ws-shared", "u-b", "@b", now.Add(-1*time.Minute))
	registerAt(t, hub, "ws-shared", "u-a", "@a", now.Add(-2*time.Minute))
	registerAt(t, hub, "ws-shared", "u-stale", "@stale", now.Add(-20*time.Minute))
	registerAt(t, hub, "ws-other", "u-o", "@o", now.Add(-1*time.Minute))
	// Fresh adopt and manual rows are not sessions: they must not appear.
	registerAt(t, hub, "ws-shared", AdoptUUID, "@adopt", now.Add(-1*time.Minute))
	registerAt(t, hub, "ws-shared", ManualUUID, "@manual", now.Add(-1*time.Minute))
	// Neither is a session whose row was archived.
	registerAt(t, hub, "ws-shared", "u-done", "@done", now.Add(-1*time.Minute))
	if err := Done(hub, "ws-shared", "u-done", now); err != nil {
		t.Fatalf("Done: %v", err)
	}
	// A corrupt row must be skipped, never fail the listing.
	if err := os.WriteFile(filepath.Join(hub, "fleet", "corrupt.json"), []byte("{not json"), 0o644); err != nil {
		t.Fatal(err)
	}
	// So must a well-formed row whose heartbeat doesn't parse — the other
	// lenient-skip branch.
	if err := os.WriteFile(filepath.Join(hub, "fleet", "badhb.json"),
		[]byte(`{"workstream":"ws-shared","uuid":"u-badhb","heartbeat":"not-a-time"}`), 0o644); err != nil {
		t.Fatal(err)
	}

	got, err := LiveSessions(hub, "ws-shared", now, idleTTL)
	if err != nil {
		t.Fatalf("LiveSessions: %v", err)
	}
	if len(got) != 2 || got[0] != "u-a" || got[1] != "u-b" {
		t.Errorf("live sessions = %v, want [u-a u-b] (fresh session rows of ws-shared only, sorted)", got)
	}

	empty, err := LiveSessions(t.TempDir(), "ws-shared", now, idleTTL)
	if err != nil || len(empty) != 0 {
		t.Errorf("missing fleet dir should yield an empty result, got %v, %v", empty, err)
	}
}

// TestLiveSessionsWindowEdges: a heartbeat exactly as old as the window is no
// longer live, and one dated in the future (clock skew) is.
func TestLiveSessionsWindowEdges(t *testing.T) {
	hub := t.TempDir()
	now := fixedTime
	registerAt(t, hub, "ws", "u-at-ttl", "@a", now.Add(-idleTTL))
	registerAt(t, hub, "ws", "u-future", "@b", now.Add(10*time.Minute))

	got, err := LiveSessions(hub, "ws", now, idleTTL)
	if err != nil {
		t.Fatalf("LiveSessions: %v", err)
	}
	if len(got) != 1 || got[0] != "u-future" {
		t.Errorf("live sessions = %v, want [u-future]", got)
	}
}

// TestLiveSessionsFleetPathAsFileErrors: a <hub>/fleet that exists as a regular
// FILE is a broken surface, not an empty fleet: the caller fails open into health/,
// which a silent empty result would bypass. Pinned as its own test because the
// not-exist classification of ReadDir's error differs across platforms (unix
// ENOTDIR vs Windows ERROR_PATH_NOT_FOUND): only a genuinely absent dir may read
// as empty.
func TestLiveSessionsFleetPathAsFileErrors(t *testing.T) {
	hub := t.TempDir()
	if err := os.WriteFile(filepath.Join(hub, fleetDir), []byte("not a dir"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := LiveSessions(hub, "any", fixedTime, idleTTL); err == nil {
		t.Fatal("LiveSessions on a fleet path that is a regular file must error, not read as empty")
	}
}

// TestLiveSessionsBrokenAncestorErrors: a broken component above fleet/ is a broken
// surface too. A dangling hub link makes every path below it read as not-exist, on
// every platform.
func TestLiveSessionsBrokenAncestorErrors(t *testing.T) {
	root := t.TempDir()
	hub := filepath.Join(root, "hub")
	if err := os.Symlink(filepath.Join(root, "gone"), hub); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	if _, err := LiveSessions(hub, "any", fixedTime, idleTTL); err == nil {
		t.Fatal("LiveSessions under a dangling hub link must error, not read as empty")
	}
}
