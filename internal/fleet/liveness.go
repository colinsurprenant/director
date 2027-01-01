package fleet

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"time"

	"github.com/colinsurprenant/director/internal/event"
)

// IdleAfter is how long a session counts as live after its last heartbeat. The
// cutover is age >= IdleAfter: a heartbeat exactly that old is no longer live.
const IdleAfter = 4 * time.Hour

// LiveSessions returns the session UUIDs of workstream's rows whose heartbeat is
// younger than within, sorted for a stable result. The SessionStart hook uses it to
// count the OTHER sessions live on this checkout (excluding its own uuid), so the
// signal stays precise even for a session that never registered a row (a
// throwaway's uuid simply matches nothing). The adopt and manual rows are skipped: they are
// not sessions (IsSessionUUID), so a fresh one must not read as a sibling.
// A row's lifetime bounds what "live" can mean here: Stop archives it at each
// allowed turn end and SessionEnd reaps it when the session exits, so a fresh
// row is a session mid-turn or a recent ungraceful death — never a sibling
// idling at its prompt.
// Corrupt rows and unparseable heartbeats are skipped, where the event log's scan
// reports a torn line: a row is ephemeral, and a concurrency hint must never fail
// a session start. A missing fleet dir yields an empty result, not an error.
func LiveSessions(hub, workstream string, now time.Time, within time.Duration) ([]string, error) {
	dir := filepath.Join(hub, fleetDir)
	files, err := os.ReadDir(dir)
	if err != nil {
		if event.PathTrulyAbsent(dir, err) {
			return nil, nil
		}
		return nil, fmt.Errorf("fleet: read fleet dir: %w", err)
	}
	var uuids []string
	for _, e := range files {
		if e.IsDir() || filepath.Ext(e.Name()) != rowExt {
			continue
		}
		row, err := readRow(filepath.Join(dir, e.Name()))
		if err != nil || row.Workstream != workstream || !IsSessionUUID(row.UUID) {
			continue
		}
		hb, err := time.Parse(heartbeatLayout, row.Heartbeat)
		if err != nil {
			continue
		}
		if now.Sub(hb) < within {
			uuids = append(uuids, row.UUID)
		}
	}
	sort.Strings(uuids)
	return uuids, nil
}
