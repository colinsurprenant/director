package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/user"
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
// wired: which director binaries can misread schema-2 events or are too old for the
// Antigravity hooks (binaries), schema-1 writes that arrived after a project's
// first schema-2 event (late schema-1 writes), installed command, skill, plugin and
// shim copies that differ from what this binary installs (copies), logs holding
// events from a newer director (newer schema), and the session starts and
// Antigravity turns Director stayed out of (mutes). Each returns nothing when there
// is nothing to say, except mutes, which is informational.
//
// How these checks read, which holds for every file they open: the path is
// statted first and anything that is not a regular file (a FIFO, whose open would
// block forever, a device, a directory) is refused with a warning that names it
// (refuseNonRegular; the plugin's reader, install.ReadOpenCodePlugin, does the
// same); a file is read to a bound, never whole (the tail of the health log, the
// length of an expected copy plus one byte, the first maxPluginBytes of the
// plugin); and a project log is scanned event by event with
// event.Store.ScanTolerant, which keeps no event, so what is held is a summary
// and not the log. A read that fails is a row that says so, never an empty answer.

// firstSchemaV2Release is the first release that reads schema-2 events. A binary
// older than this misreads one: it folds a root handoff as retiring everything
// older, and a conclusion as retiring only up to the mark.
const firstSchemaV2Release = "v1.24.0"

// firstAntigravityRelease is the first release that knows the hooks of the
// Antigravity plugin. An older binary they reach logs an unknown event and sends
// nothing.
const firstAntigravityRelease = "v1.27.0"

// reinstallRemedy is the remedy every doctor line uses when a re-install repairs
// what it found. It does not say a bare --all: that wires all five harnesses, so
// a user who wired one and followed it would wire four more.
const reinstallRemedy = "run director install again with the targets you wired (--all only if you wired all five)"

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

// The titles of the two checks whose failure does not stop the hooks from firing:
// a binary that misreads schema-2 events, and a log from a newer director.
// writeReport keys its verdict on them (hooksFireDespiteFailures).
const (
	binariesCheckTitle    = "binaries"
	newerSchemaCheckTitle = "newer schema"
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
	doctorLookDirector                     = lookDirectorOnPath
	doctorOpenCodeVersion                  = runOpenCodeVersion
	doctorCodexExecpolicy execpolicyRunner = runCodexExecpolicyCheck
	doctorUserHome                         = lookupUserHome
)

// lookDirectorOnPath is the PATH tier of the hooks: the first executable regular
// file named director in an absolute PATH entry. A bare exec.LookPath stops at a
// hit in the working directory, which the shims and the OpenCode plugin skip.
func lookDirectorOnPath() (string, bool) {
	for _, dir := range filepath.SplitList(os.Getenv("PATH")) {
		if !filepath.IsAbs(dir) {
			continue
		}
		p, err := exec.LookPath(directorIn(dir))
		if err != nil {
			continue
		}
		if fi, err := os.Stat(p); err == nil && fi.Mode().IsRegular() {
			return p, true
		}
	}
	return "", false
}

// directorIn names the director of a PATH directory. The name is appended, not
// joined: filepath.Join would collapse a `link/..` in the entry, which names
// another directory than the one a PATH search opens.
func directorIn(dir string) string {
	return strings.TrimRight(dir, string(filepath.Separator)) + string(filepath.Separator) + "director"
}

// lookupUserHome is the home directory of the named user, for a `~name` PATH
// entry. It reads the user database and runs nothing.
func lookupUserHome(name string) (string, bool) {
	u, err := user.Lookup(name)
	if err != nil {
		return "", false
	}
	return u.HomeDir, true
}

// maxProbeOutput caps what the version probe keeps of a binary's stdout.
const maxProbeOutput = 64 << 10

// cappedWriter keeps the first max bytes written to it and discards the rest. It
// reports every write as complete, so the process writing to it is neither
// blocked nor broken by a closed pipe.
type cappedWriter struct {
	buf bytes.Buffer
	max int
}

func (w *cappedWriter) Write(p []byte) (int, error) {
	if room := w.max - w.buf.Len(); room > 0 {
		w.buf.Write(p[:min(len(p), room)])
	}
	return len(p), nil
}

// runDirectorVersion returns stdout of `<path> version` (at most maxProbeOutput
// bytes of it), or "" when the binary fails or outlives versionProbeTimeout.
// WaitDelay makes the timeout hold even when a child keeps the stdout pipe open
// past the kill. A binary that exited successfully but left a descendant holding
// stdout open (a wrapper that backgrounds a helper) makes Run return
// exec.ErrWaitDelay after copying everything it printed: that output is its
// answer, not a missing one.
func runDirectorVersion(path string) string {
	ctx, cancel := context.WithTimeout(context.Background(), versionProbeTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, "version")
	cmd.WaitDelay = time.Second
	stdout := &cappedWriter{max: maxProbeOutput}
	cmd.Stdout = stdout
	if err := cmd.Run(); err != nil {
		exitedOK := errors.Is(err, exec.ErrWaitDelay) && cmd.ProcessState != nil && cmd.ProcessState.Success()
		if !exitedOK {
			return ""
		}
	}
	return stdout.buf.String()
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
	out = append(out, binariesChecks(in, hubHoldsSchemaV2(scan), hubScanIncomplete(scan))...)
	out = append(out, lateWriteChecks(scan)...)
	out = append(out, copiesChecks(in)...)
	out = append(out, newerSchemaChecks(scan)...)
	out = append(out, logReadChecks(scan)...)
	if c, ok := mutesCheck(in); ok {
		out = append(out, c)
	}
	return out
}

// projectSchema summarizes what one project log says about schema versions.
type projectSchema struct {
	key      string
	hasV2    bool     // some event is stamped schema 2 or newer
	newer    int      // events stamped with a version this build does not know
	lateV1   []string // ids of schema-1 events above the first schema-2 event, within lateWriteWindow, ascending
	badLines int      // lines that do not parse as events
	firstBad int      // the number of the first of them (1-based), 0 when there is none
	readErr  error    // the read of the log stopped early; the fields above cover what was read before it
	walkMsg  string   // not a project: the walk of the hub itself failed here (what could not be listed or statted)
}

// scanHubSchemas reads every project log under hub once. A project is a
// directory under projects/, a symlink to one included (the store follows a
// symlinked project dir, and so must this). A log is read with the store's
// tolerant scanner (event.Store.ScanTolerant), which counts the lines that do not
// parse and still visits every line that does, and everything read before an I/O
// error: doctor is a diagnostic, so one truncated append must not hide the
// schema-2 or schema-3 events around it. The events are folded into a project's
// summary as they are read and not kept (see schemaSummary). A log that is not a
// regular file (a FIFO, a device) is refused before it is opened, as a read
// error: opening a FIFO blocks until something writes to it. A walk that fails
// (the projects directory cannot be listed, a project cannot be statted) never
// reads as an empty hub: it comes back as an entry with walkMsg set, which the
// log-lines row reports as an incomplete scan. The binaries check treats such a
// scan (see hubScanIncomplete) that saw no schema-2 event as a hub that may hold
// one; the other checks work from what was seen, so the log-lines row is their
// signal.
func scanHubSchemas(hub string, now time.Time) []projectSchema {
	projects := filepath.Join(hub, "projects")
	entries, err := os.ReadDir(projects)
	var out []projectSchema
	if err != nil && !event.PathTrulyAbsent(projects, err) {
		out = append(out, projectSchema{walkMsg: fmt.Sprintf("cannot list %s (%v)", projects, err)})
	}
	for _, e := range entries {
		fi, err := os.Stat(filepath.Join(projects, e.Name()))
		if err != nil {
			out = append(out, projectSchema{key: e.Name(), walkMsg: fmt.Sprintf("cannot read project %s (%v)", e.Name(), err)})
			continue
		}
		if !fi.IsDir() {
			continue // not a project (a stray file, or a symlink to one)
		}
		store := event.NewStore(hub, e.Name())
		sum := newSchemaSummary(e.Name(), now)
		var scan event.TolerantScan
		err = refuseNonRegular(store.Path())
		if err == nil {
			scan, err = store.ScanTolerant(func(ev event.Event) error { sum.add(ev); return nil })
		}
		s := sum.finish()
		s.badLines, s.firstBad, s.readErr = scan.Bad, scan.FirstBad, err
		out = append(out, s)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].key < out[j].key })
	return out
}

// refuseNonRegular is the check doctor makes before it opens a file it reads: an
// error naming path when something is there that is not a regular file (a FIFO,
// whose open blocks until a writer appears, a device, a socket, a directory),
// after following symlinks as the open would. Nothing at the path, or a path that
// cannot be statted, is not refused here: the open that follows reports that by
// its own rules, and says it truthfully.
func refuseNonRegular(path string) error {
	if fi, err := os.Stat(path); err == nil && !fi.Mode().IsRegular() {
		return fmt.Errorf("%s is not a regular file (%s)", path, fi.Mode())
	}
	return nil
}

// schemaSummary folds the events of one project log into what doctor reports of
// it, one event at a time, without keeping them. What it does keep is the id of
// each schema-1 event dated within the late-write window: whether such a write is
// late depends on the first schema-2 event, which a later line may still lower, so
// the verdict is only given in finish.
type schemaSummary struct {
	key string
	now time.Time

	hasV2 bool
	newer int
	// firstV2 is the lowest id of a schema-2 or newer event whose id parses: an id
	// that does not parse has no place in the log's time order (reads never
	// validate ids), and one that happened to sort lowest would make every recent
	// schema-1 write look late. Such an event still counts as holding schema 2.
	firstV2 string
	// recentV1 holds the ids of schema-1 events whose id parses and whose date is
	// in [now-lateWriteWindow, now]: a write dated in the future is not "in the
	// last 14 days" (a skewed clock cannot make it recent).
	recentV1 []string
}

func newSchemaSummary(key string, now time.Time) *schemaSummary {
	return &schemaSummary{key: key, now: now}
}

func (s *schemaSummary) add(ev event.Event) {
	era := event.Era(ev)
	at, idErr := id.Time(ev.ID)
	switch {
	case era != 1:
		s.hasV2 = true
		if era == event.EraNewer {
			s.newer++
		}
		if idErr == nil && (s.firstV2 == "" || ev.ID < s.firstV2) {
			s.firstV2 = ev.ID
		}
	case idErr != nil:
		// an id that does not parse has no age to bound
	case at.After(s.now) || s.now.Sub(at) > lateWriteWindow:
	default:
		s.recentV1 = append(s.recentV1, ev.ID)
	}
}

// finish is the project's summary: the schema-1 events within the window that sort
// above the first schema-2 event are the late writes, ascending.
func (s *schemaSummary) finish() projectSchema {
	out := projectSchema{key: s.key, hasV2: s.hasV2, newer: s.newer}
	if s.firstV2 == "" {
		return out
	}
	for _, recent := range s.recentV1 {
		if recent > s.firstV2 {
			out.lateV1 = append(out.lateV1, recent)
		}
	}
	sort.Strings(out.lateV1)
	return out
}

// summarizeSchemas is the summary of events held in memory, for a caller that
// already has them.
func summarizeSchemas(key string, events []event.Event, now time.Time) projectSchema {
	sum := newSchemaSummary(key, now)
	for _, ev := range events {
		sum.add(ev)
	}
	return sum.finish()
}

// hubHoldsSchemaV2 reports whether any project log, as far as it was read, holds
// an event stamped schema 2 or newer. A log that was not read says nothing here:
// hubScanIncomplete reports that.
func hubHoldsSchemaV2(scan []projectSchema) bool {
	for _, p := range scan {
		if p.hasV2 {
			return true
		}
	}
	return false
}

// hubScanIncomplete reports whether the scan failed to list the hub's projects
// or to open or read a log (an entry with walkMsg or readErr set). Lines that did
// not parse do not make a scan incomplete: every log was read.
func hubScanIncomplete(scan []projectSchema) bool {
	for _, p := range scan {
		if p.walkMsg != "" || p.readErr != nil {
			return true
		}
	}
	return false
}

// --- binaries ---------------------------------------------------------------

// identifiers is a dot-separated run of semver identifiers.
const identifiers = `[0-9A-Za-z-]+(?:\.[0-9A-Za-z-]+)*`

var (
	// directorVersionLine is `director vX.Y.Z` with an optional `-<prerelease>` and
	// an optional `+<build>`; anything else is not a version.
	directorVersionLine = regexp.MustCompile(`^director v(\d+)\.(\d+)\.(\d+)(?:-(` + identifiers + `))?(?:\+(` + identifiers + `))?$`)

	// The three forms of a Go pseudo-version, as the prerelease part (after the
	// "-") they leave: vX.0.0-<stamp>, vX.Y.Z-pre.0.<stamp> and vX.Y.Z-0.<stamp>,
	// where <stamp> is a 14-digit UTC commit time, "-" and a 12-hex-digit hash.
	// The first is a pseudo-version only on vX.0.0.
	pseudoBare = regexp.MustCompile(`^\d{14}-[0-9a-f]{12}$`)
	pseudoPre  = regexp.MustCompile(`^` + identifiers + `\.0\.\d{14}-[0-9a-f]{12}$`)
	pseudoNext = regexp.MustCompile(`^0\.\d{14}-[0-9a-f]{12}$`)
)

// noLeadingZero reports whether the decimal number s has no extra leading zero
// ("0" is fine, "01" is not), the SemVer rule for the core numbers and for numeric
// prerelease identifiers (golang.org/x/mod/semver documents the same grammar).
func noLeadingZero(s string) bool { return s == "0" || s[0] != '0' }

// parseDirectorVersion reads the output of `director version` and decides
// whether it names a release whose schema support can be judged from its number.
// ok is false for everything that cannot:
//
//   - "director dev", and anything that is not `director vX.Y.Z` with an optional
//     `-<prerelease>` and `+<build>` (`v1.24.0garbage` is not a version, and
//     neither is `v01.24.0`, `v1.24.00` or `v1.24.0-01`: no leading zeros in the
//     numbers or in numeric prerelease identifiers);
//   - a dev build: one of Go's three pseudo-version forms, or any build carrying
//     `+` build metadata (`+dirty` and the like). A plain `go build` in a git
//     checkout reports such a version, some commit near a tag, and its number
//     says nothing about whether it reads schema 2.
//
// A plain vX.Y.Z is a release, and any other prerelease (`v1.24.0-rc.1`,
// `v1.23.9-0.dev`) compares by its X.Y.Z, so a release candidate of the first
// schema-2 release counts as current. version is the text after "director ".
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
		if err != nil || !noLeadingZero(m[i+1]) {
			return "", nums, false
		}
		nums[i] = n
	}
	pre, build := m[4], m[5]
	// A numeric prerelease identifier has no leading zero either (build
	// identifiers may).
	for _, ident := range strings.Split(pre, ".") {
		if ident != "" && strings.Trim(ident, "0123456789") == "" && !noLeadingZero(ident) {
			return "", nums, false
		}
	}
	if build != "" || pseudoPre.MatchString(pre) || pseudoNext.MatchString(pre) ||
		(nums[1] == 0 && nums[2] == 0 && pseudoBare.MatchString(pre)) {
		return "", nums, false
	}
	version = "v" + m[1] + "." + m[2] + "." + m[3]
	if pre != "" {
		version += "-" + pre
	}
	return version, nums, true
}

func versionLess(a, b [3]int) bool {
	for i := range a {
		if a[i] != b[i] {
			return a[i] < b[i]
		}
	}
	return false
}

// binaryCandidate is one director executable a session could run, and how doctor
// found it.
type binaryCandidate struct {
	path string
	// via says how a candidate that depends on doctor's working directory was
	// reached, as the phrase the row quotes (`the relative PATH entry "."`); "" for
	// one that does not. A candidate with a via is never executed (binariesChecks).
	via string
}

// binaryCandidates lists the director executables a session could run: the
// DIRECTOR_BIN of the environment and the one pinned in settings.json, every
// `director` on a PATH directory, and the shim fallback. A relative PATH entry
// (the empty one and "." included), a PATH entry that begins with a tilde bash
// would not expand to an absolute directory (resolvePathEntry), a relative
// DIRECTOR_BIN path, and a relative shim fallback (a relative DIRECTOR_HOOKS_DIR,
// or a relative HOME, makes in.binPath relative) name the working directory of
// whatever process looks `director` up, so they are resolved against doctor's own
// (in.workdir) and flagged on the candidate with a via: a hook takes no relative
// PATH entry and resolves the other two against its own directory, but they are
// what a shell started where doctor runs would run. Without a working directory they are skipped, not guessed. A path
// is listed once (by its resolved file), under the spelling that came first,
// except that an absolute spelling replaces a flagged one: the file is then
// reached without the working directory, and its version can be asked for.
func binaryCandidates(in doctorInputs) []binaryCandidate {
	var cands []binaryCandidate
	for _, v := range []string{in.directorBin, in.settingsDirectorBin} {
		if v == "" {
			continue
		}
		if strings.ContainsRune(v, filepath.Separator) || strings.Contains(v, "/") {
			switch {
			case filepath.IsAbs(v):
				cands = append(cands, binaryCandidate{path: v})
			case in.workdir != "":
				cands = append(cands, binaryCandidate{path: filepath.Join(in.workdir, v), via: fmt.Sprintf("the relative DIRECTOR_BIN value %q", v)})
			}
		} else if p, err := exec.LookPath(v); err == nil || errors.Is(err, exec.ErrDot) {
			// A hit through a relative PATH entry is relative, and LookPath says so with
			// ErrDot, or does not at all when GODEBUG=execerrdot=0 switches that off. So
			// it is the path that decides, not the error.
			switch {
			case filepath.IsAbs(p):
				cands = append(cands, binaryCandidate{path: p})
			case in.workdir != "":
				cands = append(cands, binaryCandidate{path: filepath.Join(in.workdir, p), via: fmt.Sprintf("a relative PATH entry (the bare DIRECTOR_BIN name %q was found through it)", v)})
			}
		}
	}
	for _, entry := range in.pathDirs {
		dir, via, ok := in.resolvePathEntry(entry)
		if !ok {
			continue
		}
		cands = append(cands, binaryCandidate{path: directorIn(dir), via: via})
	}
	if in.binPath != "" {
		switch {
		case filepath.IsAbs(in.binPath):
			cands = append(cands, binaryCandidate{path: in.binPath})
		case in.workdir != "":
			cands = append(cands, binaryCandidate{path: filepath.Join(in.workdir, in.binPath), via: fmt.Sprintf("the relative hooks directory %q", in.hooksDir)})
		}
	}
	byReal := map[string]int{}
	var out []binaryCandidate
	for _, c := range cands {
		if !isExecutable(c.path) {
			continue // a dead DIRECTOR_BIN or fallback is the binary check's finding
		}
		real := c.path
		if r, err := filepath.EvalSymlinks(c.path); err == nil {
			real = r
		}
		if i, dup := byReal[real]; dup {
			if out[i].via != "" && c.via == "" {
				out[i] = c
			}
			continue
		}
		byReal[real] = len(out)
		out = append(out, c)
	}
	return out
}

// resolvePathEntry says which directory a PATH entry names, the way a shell
// started where doctor runs would take it. An absolute entry is itself. A leading
// tilde-prefix is expanded as bash does when it searches PATH, so a literal `~/bin`
// (what a quoted `export PATH="~/bin:$PATH"` leaves) is the home directory's bin:
// `~` and `~/rest` use in.home, and `~name/rest` the home of that user (in.userHome),
// each only when it is an absolute path. Anything else is relative to the working
// directory, and comes back joined onto it with a via that names it: a relative
// entry, the empty one and "." included, and a tilde entry that does not expand
// (`~+` and `~-` are the shell's own directories, an unknown user, or no usable
// home). ok is false for such an entry when doctor has no working directory.
func (in doctorInputs) resolvePathEntry(entry string) (dir, via string, ok bool) {
	if filepath.IsAbs(entry) {
		return entry, "", true
	}
	if strings.HasPrefix(entry, "~") {
		if dir, ok := in.expandTilde(entry); ok {
			return dir, "", true
		}
		via = fmt.Sprintf("the PATH entry %q", entry)
	} else {
		via = fmt.Sprintf("the relative PATH entry %q", entry)
	}
	if in.workdir == "" {
		return "", "", false
	}
	return filepath.Join(in.workdir, entry), via, true
}

// expandTilde expands the tilde-prefix of entry, which is everything up to the
// first slash. It reports false for a prefix bash would leave alone or expand to
// something that depends on the working directory.
func (in doctorInputs) expandTilde(entry string) (string, bool) {
	prefix, rest := entry, ""
	if i := strings.IndexByte(entry, '/'); i >= 0 {
		prefix, rest = entry[:i], entry[i:]
	}
	var home string
	switch name := prefix[1:]; name {
	case "":
		home = in.home
	case "+", "-": // $PWD and $OLDPWD
		return "", false
	default:
		if in.userHome != nil {
			home, _ = in.userHome(name)
		}
	}
	if !filepath.IsAbs(home) {
		return "", false
	}
	return filepath.Join(home, rest), true
}

// binariesChecks probes each candidate with `<bin> version` and reports the ones
// that cannot be trusted with a log that may hold schema-2 events: a build whose
// number cannot be judged (a warning, see parseDirectorVersion) and a release
// older than firstSchemaV2Release (a failure when the hub already holds a
// schema-2 event, or when the scan of the logs was incomplete and so may have
// missed one: hubScanIncomplete; a warning only when every log was read and none
// holds one). Where the Antigravity plugin is wired, a release older than
// firstAntigravityRelease is a warning too, whichever candidate it is: agy may run
// its hooks in another environment than doctor's, so which one they reach is not
// known here. Nothing is reported for any other release. A candidate reached
// through doctor's working directory is never run: the directory may be an
// untrusted checkout, and the file its relative PATH entry names is the checkout's
// own. It is a warning that says so. A nil probe skips the check.
func binariesChecks(in doctorInputs, hubHasV2, scanIncomplete bool) []check {
	if in.directorVersion == nil {
		return nil
	}
	first, firstNums, _ := parseDirectorVersion("director " + firstSchemaV2Release)
	firstAgy, firstAgyNums, _ := parseDirectorVersion("director " + firstAntigravityRelease)
	agyWired := in.antigravityHooks != "" && install.InspectAntigravity(in.antigravityHooks, in.hooksDir).Wired
	var out []check
	for _, c := range binaryCandidates(in) {
		if c.via != "" {
			out = append(out, check{binariesCheckTitle, levelWarn, fmt.Sprintf(
				"%s was not run: it is reached through %s, resolved against doctor's working directory %s, so its version is unknown", c.path, c.via, in.workdir)})
			continue
		}
		raw := in.directorVersion(c.path)
		version, nums, ok := parseDirectorVersion(raw)
		var msg string
		var level checkLevel
		switch {
		case !ok:
			level = levelWarn
			msg = fmt.Sprintf("%s reports %q: compatibility unverified (dev build, unparseable, or no answer in 2 s)", c.path, abbreviate(raw))
		case versionLess(nums, firstNums) && hubHasV2:
			level = levelFail
			msg = fmt.Sprintf("%s is %s, older than %s, and this hub holds schema-2 events: that binary misreads them (see \"What an old binary sees\"); upgrade or remove it", c.path, version, first)
		case versionLess(nums, firstNums) && scanIncomplete:
			level = levelFail
			msg = fmt.Sprintf("%s is %s, older than %s, and this hub may hold schema-2 events doctor could not read: that binary misreads them (see \"What an old binary sees\"); upgrade or remove it, and fix what the log lines rows below name so doctor can read every log", c.path, version, first)
		case versionLess(nums, firstNums):
			level = levelWarn
			msg = fmt.Sprintf("%s is %s, older than %s, and it will misread schema-2 events once they are written; upgrade it", c.path, version, first)
		case agyWired && versionLess(nums, firstAgyNums):
			level = levelWarn
			msg = fmt.Sprintf("%s is %s, older than %s, the first release that knows the Antigravity CLI hooks: an agy session whose hooks reach it gets no ground truth; upgrade or remove it", c.path, version, firstAgy)
		default:
			continue
		}
		out = append(out, check{binariesCheckTitle, level, msg})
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
			"late schema-1 write(s) in %s in the last 14 days: %s: a stale director binary or an old copy of the protocol wrote here after this project's first schema-2 event; check the binaries above and "+reinstallRemedy,
			p.key, listIDs(p.lateV1))})
	}
	return out
}

// logReadChecks reports what the scan could not read whole: a walk that failed, a
// log whose read stopped early, and a log with lines that do not parse (a
// truncated append, a hand edit). Doctor uses the lines that parse, but the verbs
// that fold a log (render, brief, show, search, the SessionStart digest) refuse it, which
// is worth a line of its own.
func logReadChecks(scan []projectSchema) []check {
	var out []check
	for _, p := range scan {
		if p.walkMsg != "" {
			out = append(out, check{"log lines", levelWarn, p.walkMsg + ": the schema checks here are incomplete"})
			continue
		}
		if p.readErr != nil {
			out = append(out, check{"log lines", levelWarn, fmt.Sprintf(
				"cannot read the log of %s (%v): the schema checks here use only what was read before it stopped", p.key, p.readErr)})
		}
		if p.badLines > 0 {
			out = append(out, check{"log lines", levelWarn, fmt.Sprintf(
				"%s has %d line(s) in its log that do not parse as events (the first is line %d): the schema checks here use the lines that do, but director render, brief, show and search cannot read this log until the bad line is repaired or removed",
				p.key, p.badLines, p.firstBad)})
		}
	}
	return out
}

func newerSchemaChecks(scan []projectSchema) []check {
	var out []check
	for _, p := range scan {
		if p.newer == 0 {
			continue
		}
		out = append(out, check{newerSchemaCheckTitle, levelFail, fmt.Sprintf(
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
	// The Antigravity plugin's skills are copies of ours when its hooks.json holds
	// a Director command.
	if in.antigravityHooks != "" && install.InspectAntigravity(in.antigravityHooks, in.hooksDir).Wired {
		out = append(out, add(install.AntigravitySkillFiles(filepath.Join(filepath.Dir(in.antigravityHooks), "skills")))...)
	}
	// Only a plugin that carries Director's marker is Director's copy; a foreign
	// director.js in OpenCode's plugin dir is not ours to compare. A plugin path
	// that exists and cannot be read is not reported here: re-installing cannot
	// repair it, and the opencode hooks check names it once, with the remedy that
	// can (opencodeHooksCheck).
	if in.opencodePlugin != "" && in.hooksDir != "" {
		if present, perr := install.OpenCodePluginPresent(in.opencodePlugin); perr == nil && present {
			f, err := install.OpenCodePluginFile(in.opencodePlugin, in.hooksDir)
			out = append(out, add([]install.File{f}, err)...)
		}
	}
	for _, f := range want {
		fi, err := os.Stat(f.Path)
		if err != nil {
			// Nothing at the path, by the store's rule, is a copy never installed (the
			// wiring checks own missing shims). A dangling symlink at the path or
			// above it, an ancestor that is a file, or an error that is not "not
			// found" is a copy that exists and cannot be read.
			if !event.PathTrulyAbsent(f.Path, err) {
				out = append(out, check{"copies", levelWarn, fmt.Sprintf("cannot read %s: %v; %s", f.Path, err, reinstallRemedy)})
			}
			continue
		}
		if !fi.Mode().IsRegular() {
			out = append(out, check{"copies", levelWarn, fmt.Sprintf("%s is not a regular file (%s): remove it and %s", f.Path, fi.Mode(), reinstallRemedy)})
			continue
		}
		// At most one byte more than the expected copy, so a longer file is read
		// no further than it takes to show that it differs.
		have, err := readAtMost(f.Path, int64(len(f.Data))+1)
		switch {
		case err != nil:
			out = append(out, check{"copies", levelWarn, fmt.Sprintf("cannot read %s: %v; %s", f.Path, err, reinstallRemedy)})
		case !bytes.Equal(have, f.Data):
			out = append(out, check{"copies", levelWarn, fmt.Sprintf(
				"stale copy: %s differs from what this binary installs; %s", f.Path, reinstallRemedy)})
		}
	}
	return out
}

// readAtMost returns the first n bytes of the file at path (fewer if it is
// shorter). Anything there that is not a regular file is refused before it is
// opened (refuseNonRegular).
func readAtMost(path string, n int64) ([]byte, error) {
	if err := refuseNonRegular(path); err != nil {
		return nil, err
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(io.LimitReader(f, n))
}

// --- mutes ------------------------------------------------------------------

// mutesCheck reports how often Director stayed out of a session recently, from
// the lines of the hook health log that carry hook.MutedPrefix, written at a
// session start or, on Antigravity, at a subagent's turn (countMutes). It
// reads at most the last mutesTailBytes of the log and counts from the later of
// mutesWindow ago and the oldest line it read, and it names that date, so a tail
// shorter than the window does not claim the whole week. It is informational
// (OK) and silent when there is nothing to say, except that a count it could not
// make (the health log cannot be read) is a warning that says so, not a zero.
func mutesCheck(in doctorInputs) (check, bool) {
	now := in.clock()
	logPath := hook.HealthLogPath(in.hub)
	since, byReason, total, logErr := countMutes(logPath, now)
	if logErr != nil {
		// A count that could not be made says so, as a warning, instead of reading
		// as zero.
		return check{"mutes", levelWarn, fmt.Sprintf("cannot read %s (%v): muted starts are not counted.", logPath, logErr)}, true
	}
	if total == 0 {
		return check{}, false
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
	detail := fmt.Sprintf("since %s Director stayed out of %d start(s) or turn(s) (%s). If a session you were driving is among them, see \"Sessions Director stays out of\" in the README.",
		since.UTC().Format("2006-01-02"), total, strings.Join(parts, ", "))
	return check{"mutes", levelOK, detail}, true
}

// countMutes reads the tail of the health log at path and counts the muted
// SessionStart and PreInvocation lines by reason from since, the later of now-mutesWindow and the
// oldest line read. A log that is not there counts nothing; one that cannot be
// read, or that is not a regular file (a FIFO would block the open), is an error.
func countMutes(path string, now time.Time) (since time.Time, byReason map[string]int, total int, err error) {
	if err := refuseNonRegular(path); err != nil {
		return time.Time{}, nil, 0, err
	}
	f, err := os.Open(path)
	if err != nil {
		if event.PathTrulyAbsent(path, err) {
			return time.Time{}, nil, 0, nil
		}
		return time.Time{}, nil, 0, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return time.Time{}, nil, 0, err
	}
	truncated := info.Size() > mutesTailBytes
	if truncated {
		// Start one byte before the cut. Dropping through the first newline then
		// does the right thing both ways: when the byte before the cut is a newline
		// the cut is a record boundary and only that newline goes, so the first
		// record of the tail stays; otherwise the cut is inside a record, and the
		// partial one goes with its newline.
		if _, err := f.Seek(info.Size()-mutesTailBytes-1, io.SeekStart); err != nil {
			return time.Time{}, nil, 0, err
		}
	}
	// Read at most the tail and one byte before it, so an append that lands
	// meanwhile cannot grow the read; the cap can then end inside a record, and a
	// record always ends with a newline, so what follows the last one is dropped.
	data, err := io.ReadAll(io.LimitReader(f, mutesTailBytes+1))
	if err != nil {
		return time.Time{}, nil, 0, err
	}
	data = data[:bytes.LastIndexByte(data, '\n')+1]
	if truncated {
		i := bytes.IndexByte(data, '\n')
		if i < 0 {
			return time.Time{}, nil, 0, nil
		}
		data = data[i+1:]
	}

	type muted struct {
		at     time.Time
		reason string
	}
	var found []muted
	var oldest time.Time
	for _, line := range strings.Split(string(data), "\n") {
		at, ev, detail, ok := hook.ParseHealthLine(line)
		if !ok || at.After(now) {
			continue // a record dated after now is not evidence of the past week, nor of how far back the log goes
		}
		if oldest.IsZero() || at.Before(oldest) {
			oldest = at
		}
		if (ev == hook.EventSessionStart || ev == hook.EventPreInvocation) && strings.HasPrefix(detail, hook.MutedPrefix) {
			found = append(found, muted{at, strings.TrimSpace(strings.TrimPrefix(detail, hook.MutedPrefix))})
		}
	}
	if oldest.IsZero() {
		return time.Time{}, nil, 0, nil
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
	return since, byReason, total, nil
}
