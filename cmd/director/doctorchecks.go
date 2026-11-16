package main

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/colinsurprenant/director/internal/event"
	"github.com/colinsurprenant/director/internal/hook"
	"github.com/colinsurprenant/director/internal/id"
	"github.com/colinsurprenant/director/internal/install"
)

// doctorchecks.go holds the doctor checks that look at the hub's logs, the
// installed copies and the hook health log, rather than at how the hooks are
// wired: which director binaries can misread schema-2 events (binaries), schema-1
// writes that arrived after a project's first schema-2 event (late schema-1
// writes), installed command, skill, plugin and shim copies that differ from what
// this binary installs (copies), logs holding events from a newer director (newer
// schema), and the SessionStarts Director stayed out of (mutes). Each returns
// nothing when there is nothing to say, except mutes, which is informational.

// firstSchemaV2Release is the first release that reads schema-2 events. A binary
// older than this misreads one: it folds a root handoff as retiring everything
// older, and a conclusion as retiring only up to the mark.
const firstSchemaV2Release = "v1.24.0"

const (
	// lateWriteWindow bounds the late schema-1 writes doctor reports. The log is
	// append-only, so without a bound one stale write would warn forever.
	lateWriteWindow = 14 * 24 * time.Hour

	// mutesWindow is how far back the mutes count looks, and mutesTailBytes how
	// much of the end of the hook health log it reads to do so.
	mutesWindow    = 7 * 24 * time.Hour
	mutesTailBytes = 4 << 20

	// maxListedIDs bounds how many event ids one warning names.
	maxListedIDs = 5
)

// versionProbeTimeout bounds `<bin> version`; a wedged binary must not hang
// doctor. A var so a test can shorten it.
var versionProbeTimeout = 2 * time.Second

// What doctorInputsFromEnv fills the inputs that reach a real executable from.
// They are variables so that a test that reaches doctorInputsFromEnv (directly
// or through runDoctor) swaps in stubs, the way installGOOS is swapped: no test
// may execute a `director` found on the developer's PATH or the Go test binary
// the shim fallback points at, nor a real `opencode` or `codex`, nor depend on
// which of them the developer's PATH holds. TestMain makes every default panic,
// and isolateDoctorHome (doctorcmd_test.go) is what a test calls to replace them.
var (
	doctorDirectorVersion                  = runDirectorVersion
	doctorPathDirs                         = func() []string { return filepath.SplitList(os.Getenv("PATH")) }
	doctorLookDirector                     = func() (string, bool) { p, e := exec.LookPath("director"); return p, e == nil }
	doctorOpenCodeVersion                  = runOpenCodeVersion
	doctorCodexExecpolicy execpolicyRunner = runCodexExecpolicyCheck
)

// runDirectorVersion returns stdout of `<path> version`, or "" when the binary
// fails or outlives versionProbeTimeout. WaitDelay makes the timeout hold even
// when a child keeps the stdout pipe open past the kill.
func runDirectorVersion(path string) string {
	ctx, cancel := context.WithTimeout(context.Background(), versionProbeTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, "version")
	cmd.WaitDelay = time.Second
	var stdout bytes.Buffer
	cmd.Stdout = &stdout
	if err := cmd.Run(); err != nil {
		return ""
	}
	return stdout.String()
}

// clock is the doctor's wall clock. Doctor may read it: it is a diagnostic, not a
// projection.
func (in doctorInputs) clock() time.Time {
	if in.now != nil {
		return in.now()
	}
	return time.Now()
}

// deepChecks runs the checks of this file, in report order. The hub's logs are
// read once.
func deepChecks(in doctorInputs) []check {
	scan := scanHubSchemas(in.hub, in.clock())
	var out []check
	out = append(out, binariesChecks(in, hubHoldsSchemaV2(scan))...)
	out = append(out, lateWriteChecks(scan)...)
	out = append(out, copiesChecks(in)...)
	out = append(out, newerSchemaChecks(scan)...)
	if c, ok := mutesCheck(in); ok {
		out = append(out, c)
	}
	return out
}

// projectSchema summarizes what one project log says about schema versions.
type projectSchema struct {
	key     string
	hasV2   bool     // some event is stamped schema 2 or newer
	newer   int      // events stamped with a version this build does not know
	lateV1  []string // ids of schema-1 events above the first schema-2 event, within lateWriteWindow, ascending
	unknown bool     // the log could not be read
}

// scanHubSchemas reads every project log under hub once. A log that cannot be
// read is skipped (marked unknown): these checks add findings on positive
// evidence only.
func scanHubSchemas(hub string, now time.Time) []projectSchema {
	entries, err := os.ReadDir(filepath.Join(hub, "projects"))
	if err != nil {
		return nil
	}
	var out []projectSchema
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		events, err := event.NewStore(hub, e.Name()).ReadAll()
		if err != nil {
			out = append(out, projectSchema{key: e.Name(), unknown: true})
			continue
		}
		out = append(out, summarizeSchemas(e.Name(), events, now))
	}
	sort.Slice(out, func(i, j int) bool { return out[i].key < out[j].key })
	return out
}

func summarizeSchemas(key string, events []event.Event, now time.Time) projectSchema {
	s := projectSchema{key: key}
	// firstV2 is the lowest id of a schema-2 or newer event whose id parses: an id
	// that does not parse has no place in the log's time order (reads never
	// validate ids), and one that happened to sort lowest would make every recent
	// schema-1 write look late. Such an event still counts as holding schema 2.
	firstV2 := ""
	for _, ev := range events {
		if era := event.Era(ev); era != 1 {
			s.hasV2 = true
			if era == event.EraNewer {
				s.newer++
			}
			if _, err := id.Time(ev.ID); err != nil {
				continue
			}
			if firstV2 == "" || ev.ID < firstV2 {
				firstV2 = ev.ID
			}
		}
	}
	if firstV2 == "" {
		return s
	}
	for _, ev := range events {
		if event.Era(ev) != 1 || ev.ID <= firstV2 {
			continue
		}
		at, err := id.Time(ev.ID)
		if err != nil {
			continue // an id that does not parse has no age to bound
		}
		if now.Sub(at) <= lateWriteWindow {
			s.lateV1 = append(s.lateV1, ev.ID)
		}
	}
	sort.Strings(s.lateV1)
	return s
}

// hubHoldsSchemaV2 reports whether any readable project log holds an event
// stamped schema 2 or newer.
func hubHoldsSchemaV2(scan []projectSchema) bool {
	for _, p := range scan {
		if p.hasV2 {
			return true
		}
	}
	return false
}

// --- binaries ---------------------------------------------------------------

var directorVersionLine = regexp.MustCompile(`^director v(\d+)\.(\d+)\.(\d+)(\S*)$`)

// parseDirectorVersion reads `director vX.Y.Z[suffix]` (a pseudo-version or a
// +dirty build keeps its suffix in version, and compares by its X.Y.Z). ok is
// false for "director dev" and for anything else.
func parseDirectorVersion(out string) (version string, nums [3]int, ok bool) {
	line := strings.TrimSpace(out)
	if i := strings.IndexByte(line, '\n'); i >= 0 {
		line = strings.TrimSpace(line[:i])
	}
	m := directorVersionLine.FindStringSubmatch(line)
	if m == nil {
		return "", nums, false
	}
	for i := 0; i < 3; i++ {
		n, err := strconv.Atoi(m[i+1])
		if err != nil {
			return "", nums, false
		}
		nums[i] = n
	}
	return "v" + m[1] + "." + m[2] + "." + m[3] + m[4], nums, true
}

func versionLess(a, b [3]int) bool {
	for i := range a {
		if a[i] != b[i] {
			return a[i] < b[i]
		}
	}
	return false
}

// binaryCandidates lists the director executables a session could run: the
// DIRECTOR_BIN of the environment and the one pinned in settings.json, every
// `director` on a PATH directory, and the shim fallback. A path is listed once
// (by its resolved file), under the spelling that came first.
func binaryCandidates(in doctorInputs) []string {
	var paths []string
	for _, v := range []string{in.directorBin, in.settingsDirectorBin} {
		if v == "" {
			continue
		}
		if strings.ContainsRune(v, filepath.Separator) || strings.Contains(v, "/") {
			paths = append(paths, v)
		} else if p, err := exec.LookPath(v); err == nil {
			paths = append(paths, p)
		}
	}
	for _, dir := range in.pathDirs {
		// A relative entry (including the empty one) names the hook's working
		// directory, which doctor cannot know: binResolves skips it for the same
		// reason.
		if filepath.IsAbs(dir) {
			paths = append(paths, filepath.Join(dir, "director"))
		}
	}
	if in.binPath != "" {
		paths = append(paths, in.binPath)
	}
	seen := map[string]bool{}
	var out []string
	for _, p := range paths {
		if !isExecutable(p) {
			continue // a dead DIRECTOR_BIN or fallback is the binary check's finding
		}
		real := p
		if r, err := filepath.EvalSymlinks(p); err == nil {
			real = r
		}
		if seen[real] {
			continue
		}
		seen[real] = true
		out = append(out, p)
	}
	return out
}

// binariesChecks probes each candidate with `<bin> version` and reports the ones
// that cannot be trusted with a log that may hold schema-2 events. Nothing is
// reported for a binary at or past firstSchemaV2Release. A nil probe skips the
// check.
func binariesChecks(in doctorInputs, hubHasV2 bool) []check {
	if in.directorVersion == nil {
		return nil
	}
	first, firstNums, _ := parseDirectorVersion("director " + firstSchemaV2Release)
	var out []check
	for _, path := range binaryCandidates(in) {
		raw := in.directorVersion(path)
		version, nums, ok := parseDirectorVersion(raw)
		switch {
		case !ok:
			out = append(out, check{"binaries", levelWarn, fmt.Sprintf(
				"%s reports %q: compatibility unverified (dev build, unparseable, or no answer in 2 s)", path, abbreviate(raw))})
		case versionLess(nums, firstNums) && hubHasV2:
			out = append(out, check{"binaries", levelFail, fmt.Sprintf(
				"%s is %s, older than %s, and this hub holds schema-2 events: that binary misreads them (see \"What an old binary sees\"); upgrade or remove it", path, version, first)})
		case versionLess(nums, firstNums):
			out = append(out, check{"binaries", levelWarn, fmt.Sprintf(
				"%s is %s, older than %s, and it will misread schema-2 events once they are written; upgrade it", path, version, first)})
		}
	}
	return out
}

// abbreviate flattens a probe's output to one short line for a message.
func abbreviate(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > 80 {
		return string(r[:80]) + "…"
	}
	return s
}

// --- late schema-1 writes and newer schema ----------------------------------

func listIDs(ids []string) string {
	shown := ids
	if len(shown) > maxListedIDs {
		shown = shown[:maxListedIDs]
	}
	s := strings.Join(shown, ", ")
	if more := len(ids) - len(shown); more > 0 {
		s += fmt.Sprintf(" (+%d more)", more)
	}
	return s
}

func lateWriteChecks(scan []projectSchema) []check {
	var out []check
	for _, p := range scan {
		if len(p.lateV1) == 0 {
			continue
		}
		out = append(out, check{"late schema-1 writes", levelWarn, fmt.Sprintf(
			"late schema-1 write(s) in %s in the last 14 days: %s: a stale director binary or an old copy of the protocol wrote here after this project's first schema-2 event; check the binaries above and run director install --all",
			p.key, listIDs(p.lateV1))})
	}
	return out
}

func newerSchemaChecks(scan []projectSchema) []check {
	var out []check
	for _, p := range scan {
		if p.newer == 0 {
			continue
		}
		out = append(out, check{"newer schema", levelFail, fmt.Sprintf(
			"%s holds %d event(s) from a newer director (schema ≥3): upgrade director", p.key, p.newer)})
	}
	return out
}

// --- copies -----------------------------------------------------------------

// copiesChecks compares every installed command, skill, plugin and shim present
// on disk, byte for byte, with what this binary's install renders. A directory
// the inputs leave empty is not looked at, and a file that is absent is not a
// stale copy (the wiring checks report missing shims). A stale installed command
// is the one upgrade failure the binary cannot see from the log: the session
// follows old ceremony text through a new binary.
func copiesChecks(in doctorInputs) []check {
	var want []install.File
	add := func(files []install.File, err error) []check {
		if err != nil {
			return []check{{"copies", levelWarn, fmt.Sprintf("cannot render what this binary installs: %v", err)}}
		}
		want = append(want, files...)
		return nil
	}
	var out []check
	if in.hooksDir != "" {
		out = append(out, add(install.ShimFiles(in.hooksDir))...)
	}
	if in.commandsDir != "" {
		out = append(out, add(install.CommandFiles(in.commandsDir))...)
	}
	if in.codexSkillsDir != "" {
		out = append(out, add(install.CodexSkillFiles(in.codexSkillsDir))...)
	}
	if in.opencodeCommandsDir != "" {
		out = append(out, add(install.OpenCodeCommandFiles(in.opencodeCommandsDir))...)
	}
	// Only a plugin that carries Director's marker is Director's copy; a foreign
	// director.js in OpenCode's plugin dir is not ours to compare.
	if in.opencodePlugin != "" && in.hooksDir != "" && install.OpenCodePluginPresent(in.opencodePlugin) {
		f, err := install.OpenCodePluginFile(in.opencodePlugin, in.hooksDir)
		out = append(out, add([]install.File{f}, err)...)
	}
	for _, f := range want {
		have, err := os.ReadFile(f.Path)
		switch {
		case os.IsNotExist(err):
			continue
		case err != nil:
			out = append(out, check{"copies", levelWarn, fmt.Sprintf("cannot read %s: %v; run director install --all", f.Path, err)})
		case !bytes.Equal(have, f.Data):
			out = append(out, check{"copies", levelWarn, fmt.Sprintf(
				"stale copy: %s differs from what this binary installs; run director install --all", f.Path)})
		}
	}
	return out
}

// --- mutes ------------------------------------------------------------------

// mutesCheck reports how often Director stayed out of a session recently, from
// the SessionStart lines of the hook health log that carry hook.MutedPrefix, and
// how many Codex mute markers are kept. It reads at most the last mutesTailBytes
// of the log and counts from the later of mutesWindow ago and the oldest line it
// read, and it names that date, so a tail shorter than the window does not claim
// the whole week. It is informational (OK) and silent when there is nothing to
// say.
func mutesCheck(in doctorInputs) (check, bool) {
	now := in.clock()
	since, byReason, total := countMutes(hook.HealthLogPath(in.hub), now)
	markers := countMuteMarkers(filepath.Join(in.hub, "sessions"))
	if total == 0 && markers == 0 {
		return check{}, false
	}
	markerText := ""
	if markers > 0 {
		markerText = fmt.Sprintf("%d Codex mute marker(s) are kept under %s (empty files; safe to delete when no headless Codex run is in progress).",
			markers, filepath.Join(in.hub, "sessions")+string(filepath.Separator))
	}
	if total == 0 {
		return check{"mutes", levelOK, markerText}, true
	}
	type reasonCount struct {
		reason string
		n      int
	}
	var counts []reasonCount
	for r, n := range byReason {
		counts = append(counts, reasonCount{r, n})
	}
	sort.Slice(counts, func(i, j int) bool {
		if counts[i].n != counts[j].n {
			return counts[i].n > counts[j].n
		}
		return counts[i].reason < counts[j].reason
	})
	parts := make([]string, len(counts))
	for i, c := range counts {
		parts[i] = fmt.Sprintf("%s %d", c.reason, c.n)
	}
	detail := fmt.Sprintf("since %s Director stayed out of %d session start(s) (%s). If a session you were driving is among them, see \"Sessions Director stays out of\" in the README.",
		since.UTC().Format("2006-01-02"), total, strings.Join(parts, ", "))
	if markerText != "" {
		detail += " " + markerText
	}
	return check{"mutes", levelOK, detail}, true
}

// countMutes reads the tail of the health log at path and counts the muted
// SessionStart lines by reason from since, the later of now-mutesWindow and the
// oldest line read. A missing or unreadable log counts nothing.
func countMutes(path string, now time.Time) (since time.Time, byReason map[string]int, total int) {
	f, err := os.Open(path)
	if err != nil {
		return time.Time{}, nil, 0
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return time.Time{}, nil, 0
	}
	truncated := info.Size() > mutesTailBytes
	if truncated {
		if _, err := f.Seek(info.Size()-mutesTailBytes, io.SeekStart); err != nil {
			return time.Time{}, nil, 0
		}
	}
	data, err := io.ReadAll(f)
	if err != nil {
		return time.Time{}, nil, 0
	}
	if truncated {
		// The cut can fall mid-line: drop through the first newline.
		if i := bytes.IndexByte(data, '\n'); i >= 0 {
			data = data[i+1:]
		} else {
			return time.Time{}, nil, 0
		}
	}

	type muted struct {
		at     time.Time
		reason string
	}
	var found []muted
	var oldest time.Time
	for _, line := range strings.Split(string(data), "\n") {
		at, ev, detail, ok := hook.ParseHealthLine(line)
		if !ok {
			continue
		}
		if oldest.IsZero() || at.Before(oldest) {
			oldest = at
		}
		if ev == hook.EventSessionStart && strings.HasPrefix(detail, hook.MutedPrefix) {
			found = append(found, muted{at, strings.TrimSpace(strings.TrimPrefix(detail, hook.MutedPrefix))})
		}
	}
	if oldest.IsZero() {
		return time.Time{}, nil, 0
	}
	since = now.Add(-mutesWindow)
	if oldest.After(since) {
		since = oldest
	}
	byReason = map[string]int{}
	for _, m := range found {
		if !m.at.Before(since) {
			byReason[m.reason]++
			total++
		}
	}
	return since, byReason, total
}

// countMuteMarkers counts the Codex mute markers (`<sid>.muted`, empty files)
// kept under the sessions directory.
func countMuteMarkers(dir string) int {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return 0
	}
	n := 0
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".muted") {
			n++
		}
	}
	return n
}
