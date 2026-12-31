package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/colinsurprenant/director/internal/event"
	"github.com/colinsurprenant/director/internal/hook"
	"github.com/colinsurprenant/director/internal/id"
	"github.com/colinsurprenant/director/internal/install"
)

// doctorchecks_test.go covers doctor checks 1-5 and 7 of §4.8 (binaries, late
// schema-1 writes, copies, newer schema, mutes, the closing line) and C33. None
// of it executes a `director`: the version probe is injected on every input, and
// TestMain makes the real one panic.

// checkNow is the doctor clock the tests share.
var checkNow = time.Date(2026, 11, 14, 12, 0, 0, 0, time.UTC)

const dayDur = 24 * time.Hour

// wantReinstall is the remedy the doctor lines end with, pinned here as a literal
// rather than read from the code. A bare `install --all` would wire all five
// harnesses for a user who wired one.
const wantReinstall = "run director install again with the targets you wired (--all only if you wired all five)"

// idAgo mints an id minted `age` before checkNow.
func idAgo(t *testing.T, age time.Duration) string {
	t.Helper()
	s, err := id.NewAt(checkNow.Add(-age))
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func schemaEvent(id string, version int, ws string) event.Event {
	return event.Event{ID: id, SchemaVersion: version, Type: event.KindNote, Workstream: ws, Body: "n"}
}

// checkInputs is a doctorInputs that carries only what the checks of
// doctorchecks.go read: a temp hub, the fixed clock, and no probe, no PATH, no
// copy directories (each of which skips its part of the check until a test sets
// it).
func checkInputs(t *testing.T) doctorInputs {
	t.Helper()
	return doctorInputs{hub: t.TempDir(), now: func() time.Time { return checkNow }}
}

func (in doctorInputs) withVersions(versions map[string]string) doctorInputs {
	in.directorVersion = func(path string) string {
		out, ok := versions[path]
		if !ok {
			panic("probe asked about a path the test did not list: " + path)
		}
		return out
	}
	return in
}

// fakeBinary writes an executable file named director into a new dir under t's
// temp dir and returns the dir and the path. Its content is never run.
func fakeBinary(t *testing.T) (dir, path string) {
	t.Helper()
	dir = t.TempDir()
	path = filepath.Join(dir, "director")
	if err := os.WriteFile(path, []byte("#!/bin/sh\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return dir, path
}

// hasFail reports whether any check is at fail level, the condition that makes a
// doctor report unhealthy.
func hasFail(checks []check) bool {
	for _, c := range checks {
		if c.level == levelFail {
			return true
		}
	}
	return false
}

func titled(checks []check, title string) []check {
	var out []check
	for _, c := range checks {
		if c.title == title {
			out = append(out, c)
		}
	}
	return out
}

// --- 1. binaries ---

func TestDoctorBinariesOldBinaryWithSchema2EventsFails(t *testing.T) {
	skipUnixOnlyDoctor(t)
	in := checkInputs(t)
	dir, bin := fakeBinary(t)
	in.pathDirs = []string{dir}
	writeRawLog(t, in.hub, "widget", schemaEvent(idAgo(t, 3*dayDur), event.SchemaV2, "ws"))
	in = in.withVersions(map[string]string{bin: "director v1.23.0\n"})

	got := titled(deepChecks(in), "binaries")
	want := bin + " is v1.23.0, older than v1.24.0, and this hub holds schema-2 events: that binary misreads them (see \"What an old binary sees\"); upgrade or remove it"
	if len(got) != 1 || got[0].level != levelFail || got[0].detail != want {
		t.Fatalf("binaries = %+v\nwant one fail: %s", got, want)
	}
	if !hasFail(got) {
		t.Error("a fail-level binary must make the report unhealthy")
	}
}

func TestDoctorBinariesOldBinaryWithoutSchema2EventsWarns(t *testing.T) {
	skipUnixOnlyDoctor(t)
	in := checkInputs(t)
	dir, bin := fakeBinary(t)
	in.pathDirs = []string{dir}
	writeRawLog(t, in.hub, "widget", schemaEvent(idAgo(t, 3*dayDur), event.SchemaV1, "ws"))
	in = in.withVersions(map[string]string{bin: "director v1.20.1\n"})

	got := titled(deepChecks(in), "binaries")
	want := bin + " is v1.20.1, older than v1.24.0, and it will misread schema-2 events once they are written; upgrade it"
	if len(got) != 1 || got[0].level != levelWarn || got[0].detail != want {
		t.Fatalf("binaries = %+v\nwant one warn: %s", got, want)
	}
}

func TestDoctorBinariesCurrentReleasesRaiseNothing(t *testing.T) {
	skipUnixOnlyDoctor(t)
	for _, out := range []string{
		"director v1.24.0\n", "director v1.24.1\n", "director v2.0.0\n",
		// An explicit prerelease compares by its X.Y.Z: a release candidate of the
		// first schema-2 release is current.
		"director v1.24.0-rc.1\n", "director v1.25.0-beta\n",
	} {
		in := checkInputs(t)
		dir, bin := fakeBinary(t)
		in.pathDirs = []string{dir}
		writeRawLog(t, in.hub, "widget", schemaEvent(idAgo(t, dayDur), event.SchemaV2, "ws"))
		in = in.withVersions(map[string]string{bin: out})
		if got := titled(deepChecks(in), "binaries"); len(got) != 0 {
			t.Errorf("%q: binaries = %+v, want nothing", out, got)
		}
	}
}

// TestDoctorBinariesVersionForms pins how each form of `director version` is
// judged, on a hub that holds a schema-2 event and on one that does not. A dev
// build (dev, a Go pseudo-version in any form, or anything with build metadata
// such as +dirty, which is what a plain `go build` in a git checkout reports) is
// never failed: its number says nothing about what it reads, so it warns that
// compatibility is unverified. A plain release compares numerically and an
// explicit prerelease by its X.Y.Z.
func TestDoctorBinariesVersionForms(t *testing.T) {
	skipUnixOnlyDoctor(t)
	const unverified = "compatibility unverified (dev build, unparseable, or no answer in 2 s)"
	old := func(path, v string) string {
		return path + " is " + v + ", older than v1.24.0, and this hub holds schema-2 events: that binary misreads them (see \"What an old binary sees\"); upgrade or remove it"
	}
	oldNoV2 := func(path, v string) string {
		return path + " is " + v + ", older than v1.24.0, and it will misread schema-2 events once they are written; upgrade it"
	}
	dev := func(out string) func(string) string {
		return func(p string) string {
			return p + " reports " + fmt.Sprintf("%q", strings.TrimSpace(out)) + ": " + unverified
		}
	}
	cases := []struct {
		out       string
		v2        bool
		wantLevel checkLevel
		want      func(path string) string // nil: no finding
	}{
		// Plain releases: numeric comparison.
		{"director v1.23.0\n", true, levelFail, func(p string) string { return old(p, "v1.23.0") }},
		{"director v1.23.0\n", false, levelWarn, func(p string) string { return oldNoV2(p, "v1.23.0") }},
		{"director v1.9.0\n", true, levelFail, func(p string) string { return old(p, "v1.9.0") }}, // 9 < 24 numerically, not as text
		{"director v1.24.0\n", true, 0, nil},
		{"director v1.100.0\n", true, 0, nil},
		// Explicit prereleases compare by X.Y.Z.
		{"director v1.24.0-rc.1\n", true, 0, nil},
		{"director v1.23.9-rc.1\n", true, levelFail, func(p string) string { return old(p, "v1.23.9-rc.1") }},
		{"director v1.23.9-rc.1\n", false, levelWarn, func(p string) string { return oldNoV2(p, "v1.23.9-rc.1") }},
		// Dev builds are unverified, never a failure, whatever number they carry.
		{"director dev\n", true, levelWarn, dev("director dev\n")},
		{"director v1.23.0+dirty\n", true, levelWarn, dev("director v1.23.0+dirty\n")}, // a plain branch build in a git checkout
		{"director v1.23.0+dirty\n", false, levelWarn, dev("director v1.23.0+dirty\n")},
		{"director v1.24.0+dirty\n", true, levelWarn, dev("director v1.24.0+dirty\n")},
		{"director v1.23.1-0.20261030123456-abcdef123456\n", true, levelWarn, dev("director v1.23.1-0.20261030123456-abcdef123456\n")},
		{"director v1.23.1-0.20261030123456-abcdef123456+dirty\n", true, levelWarn, dev("director v1.23.1-0.20261030123456-abcdef123456+dirty\n")},
		{"director v1.0.0-20261030123456-abcdef123456\n", true, levelWarn, dev("director v1.0.0-20261030123456-abcdef123456\n")},
		{"director v1.24.0-rc.1.0.20261030123456-abcdef123456\n", true, levelWarn, dev("director v1.24.0-rc.1.0.20261030123456-abcdef123456\n")},
		// Go's three pseudo-version forms, exactly: vX.0.0-<stamp> is one only on
		// vX.0.0, so the same tail on v1.2.3 is an explicit prerelease.
		{"director v1.23.9-rc.1.0.20261030123456-abcdef123456\n", true, levelWarn, dev("director v1.23.9-rc.1.0.20261030123456-abcdef123456\n")},
		{"director v1.2.3-20261030123456-abcdef123456\n", true, levelFail, func(p string) string { return old(p, "v1.2.3-20261030123456-abcdef123456") }},
		// "-0." alone is not a pseudo-version: this is an explicit prerelease and
		// compares by its X.Y.Z.
		{"director v1.23.9-0.dev\n", true, levelFail, func(p string) string { return old(p, "v1.23.9-0.dev") }},
		{"director v1.30.0-0.dev\n", true, 0, nil},
		// Not a version at all: the strict grammar is vX.Y.Z, then an optional
		// -<prerelease> and +<build> of dot-separated [0-9A-Za-z-] identifiers.
		{"director v1.24.0garbage\n", true, levelWarn, dev("director v1.24.0garbage\n")},
		{"director v1.24\n", true, levelWarn, dev("director v1.24\n")},
		{"director v1.24.0-\n", true, levelWarn, dev("director v1.24.0-\n")},
		{"director v1.24.0+\n", true, levelWarn, dev("director v1.24.0+\n")},
		{"director v1.24.0-rc..1\n", true, levelWarn, dev("director v1.24.0-rc..1\n")},
		{"director v1.24.0-rc_1\n", true, levelWarn, dev("director v1.24.0-rc_1\n")},
		{"director v1.24.0 extra\n", true, levelWarn, dev("director v1.24.0 extra\n")},
		// No leading zeros in the core numbers or in numeric prerelease identifiers
		// (the SemVer rule golang.org/x/mod/semver documents).
		{"director v01.24.0\n", true, levelWarn, dev("director v01.24.0\n")},
		{"director v1.01.0\n", true, levelWarn, dev("director v1.01.0\n")},
		{"director v1.24.00\n", true, levelWarn, dev("director v1.24.00\n")},
		{"director v1.24.0-01\n", true, levelWarn, dev("director v1.24.0-01\n")},
		{"director v1.24.0-rc.01\n", true, levelWarn, dev("director v1.24.0-rc.01\n")},
		{"director v1.24.0-0\n", true, 0, nil}, // a lone zero is a valid numeric identifier
		{"director v1.24.0-rc.0\n", true, 0, nil},
		{"director v1.24.0-0a\n", true, 0, nil},                                                   // not all numeric: leading zero allowed
		{"director v1.24.0+01\n", true, levelWarn, dev("director v1.24.0+01\n")},                  // build identifiers may lead with zeros; build metadata still marks a dev build
		{"director v0.0.1\n", true, levelFail, func(p string) string { return old(p, "v0.0.1") }}, // zeros alone are fine
	}
	for _, tc := range cases {
		in := checkInputs(t)
		dir, bin := fakeBinary(t)
		in.pathDirs = []string{dir}
		ev := event.SchemaV1
		if tc.v2 {
			ev = event.SchemaV2
		}
		writeRawLog(t, in.hub, "widget", schemaEvent(idAgo(t, dayDur), ev, "ws"))
		in = in.withVersions(map[string]string{bin: tc.out})
		got := titled(deepChecks(in), "binaries")
		if tc.want == nil {
			if len(got) != 0 {
				t.Errorf("%q (schema-2 hub: %v): %+v, want nothing", tc.out, tc.v2, got)
			}
			continue
		}
		if len(got) != 1 || got[0].level != tc.wantLevel || got[0].detail != tc.want(bin) {
			t.Errorf("%q (schema-2 hub: %v): %+v\nwant one %v row: %s", tc.out, tc.v2, got, tc.wantLevel, tc.want(bin))
		}
	}
}

// TestDoctorBinariesUnverifiable: a dev build, unparseable output and no answer
// at all warn with the same sentence, quoting what the probe returned.
func TestDoctorBinariesUnverifiable(t *testing.T) {
	skipUnixOnlyDoctor(t)
	for _, out := range []string{"director dev\n", "what is this\n", "", "director v1.x\n"} {
		in := checkInputs(t)
		dir, bin := fakeBinary(t)
		in.pathDirs = []string{dir}
		in = in.withVersions(map[string]string{bin: out})
		got := titled(deepChecks(in), "binaries")
		want := fmt.Sprintf("%s reports %q: compatibility unverified (dev build, unparseable, or no answer in 2 s)", bin, strings.TrimSpace(out))
		if len(got) != 1 || got[0].level != levelWarn || got[0].detail != want {
			t.Errorf("%q: binaries = %+v\nwant one warn: %s", out, got, want)
		}
	}
}

// TestLookDirectorOnPath: doctor finds what the hooks find, the first executable
// director of an absolute PATH entry, wherever it is run from.
func TestLookDirectorOnPath(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the fake binaries carry POSIX permission bits, not an executable extension")
	}
	root := t.TempDir()
	write := func(dir string, mode os.FileMode) string {
		t.Helper()
		path := filepath.Join(root, dir, "director")
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, nil, mode); err != nil {
			t.Fatal(err)
		}
		return path
	}
	planted := write("checkout", 0o755)
	good := write("good", 0o755)
	plain := write("plain", 0o644)
	t.Chdir(filepath.Dir(planted))
	write("real/bin", 0o755)
	write("bin", 0o755) // where linked/../bin points once the text is collapsed
	if err := os.MkdirAll(filepath.Join(root, "real", "v2"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(root, "real", "v2"), filepath.Join(root, "linked")); err != nil {
		t.Fatal(err)
	}
	viaLink := filepath.Join(root, "linked") + "/../bin"
	fifo := filepath.Join(root, "fifo", "director")
	if err := os.MkdirAll(filepath.Dir(fifo), 0o755); err != nil {
		t.Fatal(err)
	}
	makeFIFO(t, fifo)
	if err := os.Chmod(fifo, 0o755); err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct{ name, path, want string }{
		{"absolute", filepath.Dir(good), good},
		{"dot before absolute", ".:" + filepath.Dir(good), good},
		{"not executable before absolute", filepath.Dir(plain) + ":" + filepath.Dir(good), good},
		{"through a link and back up", viaLink, viaLink + "/director"},
		{"not a regular file", filepath.Dir(fifo), ""},
		{"only relative and empty", ".::", ""},
		{"no PATH", "", ""},
	} {
		t.Setenv("PATH", tc.path)
		if got, ok := lookDirectorOnPath(); got != tc.want || ok != (tc.want != "") {
			t.Errorf("%s: got %q, %v; want %q", tc.name, got, ok, tc.want)
		}
		// The version scan lists every director a session could run, so it must hold
		// the one the hooks do run and nothing they would skip. Without a working
		// directory it leaves the relative entries out.
		var scanned []string
		for _, c := range binaryCandidates(doctorInputs{pathDirs: filepath.SplitList(tc.path)}) {
			scanned = append(scanned, c.path)
		}
		if want := tc.want; (want == "") != (len(scanned) == 0) || (want != "" && scanned[0] != want) {
			t.Errorf("%s: version scan = %v, want %q first", tc.name, scanned, want)
		}
	}
}

// notRunRow is the row doctor gives a candidate it reached through its working
// directory and therefore did not run.
func notRunRow(path, via, wd string) string {
	return path + " was not run: it is reached through " + via + ", resolved against doctor's working directory " + wd + ", so its version is unknown"
}

// TestDoctorBinariesCandidates: every `director` on each absolute PATH dir, the
// shim fallback, and DIRECTOR_BIN from the environment and from settings.json are
// probed, each real file once; a candidate that is not executable is not. A
// relative PATH entry (the empty one and "." included) or relative DIRECTOR_BIN is
// resolved against doctor's working directory, but is never probed: its row says
// it was not run and why. And a nil probe skips the check altogether.
func TestDoctorBinariesCandidates(t *testing.T) {
	skipUnixOnlyDoctor(t)
	in := checkInputs(t)
	d1, b1 := fakeBinary(t)
	d2, b2 := fakeBinary(t)
	_, envBin := fakeBinary(t)
	_, fallback := fakeBinary(t)
	// Doctor's working directory holds a director of its own, and so does one of
	// its subdirectories.
	wd, wdBin := fakeBinary(t)
	subDir := filepath.Join(wd, "relative", "dir")
	if err := os.MkdirAll(subDir, 0o755); err != nil {
		t.Fatal(err)
	}
	subBin := filepath.Join(subDir, "director")
	if err := os.WriteFile(subBin, []byte("#!/bin/sh\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	pinBin := filepath.Join(wd, "pinned-director")
	if err := os.WriteFile(pinBin, []byte("#!/bin/sh\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	notExec := filepath.Join(t.TempDir(), "director")
	if err := os.WriteFile(notExec, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(t.TempDir(), "director")
	if err := os.Symlink(b2, link); err != nil { // the shim fallback pointing at a PATH binary
		t.Fatal(err)
	}
	// The settings.json pin is written relative to the working directory.
	in.directorBin, in.settingsDirectorBin = envBin, "./pinned-director"
	in.workdir = wd
	in.pathDirs = []string{d1, "", ".", "relative/dir", "no/such/dir", filepath.Dir(notExec), d2, t.TempDir() /* no director in it */}
	in.binPath = link

	var asked []string
	in.directorVersion = func(path string) string {
		asked = append(asked, path)
		return "director v1.2.3\n" // old: every probed candidate gets a row
	}
	rows := titled(deepChecks(in), "binaries")
	want := []string{envBin, b1, b2}
	if fmt.Sprint(asked) != fmt.Sprint(want) {
		t.Errorf("probed %v\nwant %v (the absolute ones only, env DIRECTOR_BIN then PATH in order; the relative ones, the non-executable file, the missing dir and the symlink to an already probed binary are not)", asked, want)
	}
	// A relative candidate gets a row that says it was not run and how it was
	// reached (the first spelling that found the file); "" and "." name one file.
	wantNotRun := []string{
		notRunRow(pinBin, `the relative DIRECTOR_BIN value "./pinned-director"`, wd),
		notRunRow(wdBin, `the relative PATH entry ""`, wd),
		notRunRow(subBin, `the relative PATH entry "relative/dir"`, wd),
	}
	var gotNotRun []string
	for _, row := range rows {
		if strings.Contains(row.detail, " was not run: ") {
			gotNotRun = append(gotNotRun, row.detail)
			if row.level != levelWarn {
				t.Errorf("a candidate that was not run is a warning: %+v", row)
			}
		}
	}
	if fmt.Sprint(gotNotRun) != fmt.Sprint(wantNotRun) {
		t.Errorf("not-run rows = %q\nwant %q", gotNotRun, wantNotRun)
	}
	if len(rows) != len(want)+len(wantNotRun) {
		t.Errorf("rows = %d, want one per candidate (%d probed, %d not run): %+v", len(rows), len(want), len(wantNotRun), rows)
	}

	// With no working directory the relative candidates are skipped, not guessed.
	in.workdir = ""
	asked = nil
	rows = titled(deepChecks(in), "binaries")
	if want := []string{envBin, b1, b2}; fmt.Sprint(asked) != fmt.Sprint(want) {
		t.Errorf("without a working directory probed %v, want %v", asked, want)
	}
	for _, row := range rows {
		if strings.Contains(row.detail, " was not run: ") {
			t.Errorf("without a working directory a relative candidate is skipped, got %+v", row)
		}
	}

	in.workdir = wd
	in.binPath = fallback
	asked = nil
	deepChecks(in)
	if want := []string{envBin, b1, b2, fallback}; fmt.Sprint(asked) != fmt.Sprint(want) {
		t.Errorf("probed %v\nwant %v (the shim fallback is a candidate of its own)", asked, want)
	}

	in.directorVersion = nil
	if got := titled(deepChecks(in), "binaries"); len(got) != 0 {
		t.Errorf("a nil probe skips the check, got %+v", got)
	}
}

// TestDoctorBinariesRelativeSpellingYieldsToAnAbsoluteOne: a file reached both
// through a relative entry and through an absolute one is probed, under the
// absolute spelling, and gets no "was not run" row, whichever entry comes first.
func TestDoctorBinariesRelativeSpellingYieldsToAnAbsoluteOne(t *testing.T) {
	skipUnixOnlyDoctor(t)
	for name, entries := range map[string]func(wd string) []string{
		"relative first": func(wd string) []string { return []string{"", wd} },
		"absolute first": func(wd string) []string { return []string{wd, ""} },
	} {
		t.Run(name, func(t *testing.T) {
			in := checkInputs(t)
			wd, wdBin := fakeBinary(t)
			in.workdir, in.pathDirs = wd, entries(wd)
			var asked []string
			in.directorVersion = func(path string) string { asked = append(asked, path); return "director v1.2.3\n" }
			rows := titled(deepChecks(in), "binaries")
			if fmt.Sprint(asked) != fmt.Sprint([]string{wdBin}) {
				t.Errorf("probed %v, want the file once, under its absolute spelling %s", asked, wdBin)
			}
			if len(rows) != 1 || strings.Contains(rows[0].detail, "was not run") || !strings.HasPrefix(rows[0].detail, wdBin+" is v1.2.3, ") {
				t.Errorf("rows = %+v, want the one version row and no not-run row", rows)
			}
		})
	}
}

// TestDoctorBinariesBareDirectorBinThroughRelativePathEntry: a bare DIRECTOR_BIN
// name that LookPath finds only through a relative PATH entry comes back relative
// (with exec.ErrDot, or without it when GODEBUG=execerrdot=0 switches that off);
// either way it is not run, and its row says it was reached through a relative PATH
// entry. Found through an absolute entry it is an ordinary candidate and is probed.
func TestDoctorBinariesBareDirectorBinThroughRelativePathEntry(t *testing.T) {
	skipUnixOnlyDoctor(t)
	wd, _ := fakeBinary(t)
	bare := filepath.Join(wd, "mydirector")
	if err := os.WriteFile(bare, []byte("#!/bin/sh\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	for name, godebug := range map[string]string{"with ErrDot": "", "with ErrDot switched off": "execerrdot=0"} {
		t.Run("through a relative entry "+name, func(t *testing.T) {
			t.Chdir(wd)
			t.Setenv("PATH", ".")
			t.Setenv("GODEBUG", godebug)
			in := checkInputs(t)
			in.directorBin, in.workdir = "mydirector", wd
			var asked []string
			in.directorVersion = func(path string) string {
				asked = append(asked, path)
				return "director v1.2.3\n"
			}
			rows := titled(deepChecks(in), "binaries")
			if len(asked) != 0 {
				t.Fatalf("probed %v, want nothing run: the hit is relative to the working directory", asked)
			}
			via := `a relative PATH entry (the bare DIRECTOR_BIN name "mydirector" was found through it)`
			if len(rows) != 1 || rows[0].level != levelWarn || rows[0].detail != notRunRow(bare, via, wd) {
				t.Errorf("rows = %+v, want one warning: %s", rows, notRunRow(bare, via, wd))
			}
			in.workdir = ""
			if asked = nil; len(titled(deepChecks(in), "binaries")) != 0 || len(asked) != 0 {
				t.Errorf("without a working directory the relative hit is skipped, probed %v", asked)
			}
		})
	}
	t.Run("through an absolute entry", func(t *testing.T) {
		t.Setenv("PATH", wd)
		in := checkInputs(t)
		in.directorBin, in.workdir = "mydirector", t.TempDir()
		var got []string
		in.directorVersion = func(path string) string { got = append(got, path); return "director v1.2.3\n" }
		rows := titled(deepChecks(in), "binaries")
		if len(got) != 1 || got[0] != bare || len(rows) != 1 || strings.Contains(rows[0].detail, "was not run") {
			t.Errorf("probed %v rows %+v, want the plain absolute candidate probed", got, rows)
		}
	})
}

// executableScript writes a `director` script into dir that creates marker when it
// runs and then answers `director version` with a current release.
func executableScript(t *testing.T, dir, name, marker string) string {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, name)
	body := "#!/bin/sh\n: > '" + marker + "'\necho 'director " + firstSchemaV2Release + "'\n"
	if err := os.WriteFile(path, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

// onlyRunsUnder wraps the real version probe with a guard: it panics on a path
// outside root rather than execute it, so a regression here can only ever run
// the scripts of this test's own temp dirs.
func onlyRunsUnder(root string) func(string) string {
	return func(path string) string {
		if rel, err := filepath.Rel(root, path); err != nil || strings.HasPrefix(rel, "..") {
			panic("the test would have run " + path + ", outside " + root)
		}
		return runDirectorVersion(path)
	}
}

// TestDoctorNeverRunsADirectorReachedThroughTheWorkingDirectory: run inside an
// untrusted checkout, doctor must not execute the checkout's own `director`, which
// a relative or empty PATH entry (a trailing ":", ".", "bin", "node_modules/.bin")
// or a relative DIRECTOR_BIN names. The real probe runs on scripts that create a
// marker file. A control reaches the same script through an absolute entry, and
// the marker is created, so the test shows the probe works when it should.
func TestDoctorNeverRunsADirectorReachedThroughTheWorkingDirectory(t *testing.T) {
	skipUnixOnlyDoctor(t)
	for _, tc := range []struct {
		name   string
		entry  string // the PATH entry (relative to the working directory) holding the script
		script string // the script's directory under the working directory
		via    string
	}{
		{"empty entry", "", "", `the relative PATH entry ""`},
		{"dot", ".", "", `the relative PATH entry "."`},
		{"bin", "bin", "bin", `the relative PATH entry "bin"`},
		{"node_modules/.bin", "node_modules/.bin", "node_modules/.bin", `the relative PATH entry "node_modules/.bin"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			wd := filepath.Join(root, "checkout")
			marker := filepath.Join(root, "ran")
			script := executableScript(t, filepath.Join(wd, tc.script), "director", marker)
			elsewhere := filepath.Join(root, "elsewhere") // an absolute PATH entry with no director in it
			if err := os.MkdirAll(elsewhere, 0o755); err != nil {
				t.Fatal(err)
			}
			in := checkInputs(t)
			in.workdir = wd
			in.pathDirs = []string{elsewhere, tc.entry} // a PATH that ends in the relative entry
			in.directorVersion = onlyRunsUnder(root)

			var out bytes.Buffer
			writeReport(&out, doctorReport{checks: deepChecks(in)})
			if _, err := os.Stat(marker); err == nil {
				t.Fatalf("doctor ran %s: it created %s", script, marker)
			}
			if want := "⚠ binaries: " + notRunRow(script, tc.via, wd); !strings.Contains(out.String(), want) {
				t.Errorf("the report lacks the was-not-run row\nwant: %s\n%s", want, out.String())
			}

			// The control: the same script reached through an absolute entry is probed.
			in.pathDirs = []string{filepath.Join(wd, tc.script)}
			out.Reset()
			writeReport(&out, doctorReport{checks: deepChecks(in)})
			if _, err := os.Stat(marker); err != nil {
				t.Errorf("the control did not run %s through an absolute entry: %v", script, err)
			}
			if strings.Contains(out.String(), "was not run") {
				t.Errorf("an absolute entry must be probed, not skipped:\n%s", out.String())
			}
		})
	}

	t.Run("relative DIRECTOR_BIN", func(t *testing.T) {
		root := t.TempDir()
		wd := filepath.Join(root, "checkout")
		marker := filepath.Join(root, "ran")
		script := executableScript(t, wd, "mine", marker)
		in := checkInputs(t)
		in.workdir = wd
		in.directorBin, in.settingsDirectorBin = "./mine", "mine/../mine" // both name a file under the working directory
		in.directorVersion = onlyRunsUnder(root)
		rows := titled(deepChecks(in), "binaries")
		if _, err := os.Stat(marker); err == nil {
			t.Fatalf("doctor ran %s through a relative DIRECTOR_BIN", script)
		}
		if len(rows) != 1 || rows[0].detail != notRunRow(script, `the relative DIRECTOR_BIN value "./mine"`, wd) {
			t.Errorf("rows = %+v, want the one was-not-run row", rows)
		}
	})
}

// TestDoctorNeverRunsARelativeShimFallback: DIRECTOR_HOOKS_DIR=hooks (or a relative
// HOME) makes the shim fallback bin/director, a path under the working directory.
// Doctor, run in an untrusted checkout, must not execute the checkout's own file:
// it gets the was-not-run row, and an absolute spelling of the same file (a PATH
// entry) replaces it. The control, an absolute DIRECTOR_HOOKS_DIR, is probed.
func TestDoctorNeverRunsARelativeShimFallback(t *testing.T) {
	skipUnixOnlyDoctor(t)
	setup := func(t *testing.T, hooksDirEnv string) (in doctorInputs, root, wd, script, marker string) {
		t.Helper()
		root = t.TempDir()
		wd = filepath.Join(root, "checkout")
		marker = filepath.Join(root, "ran")
		script = executableScript(t, filepath.Join(wd, "bin"), "director", marker)
		t.Setenv("DIRECTOR_HOOKS_DIR", hooksDirEnv)
		hooksDir, err := install.DefaultHooksDir()
		if err != nil {
			t.Fatal(err)
		}
		binPath, err := install.DefaultBinPath()
		if err != nil {
			t.Fatal(err)
		}
		t.Chdir(wd) // doctor runs inside the checkout, so bin/director is reachable from here
		in = checkInputs(t)
		in.workdir, in.hooksDir, in.binPath = wd, hooksDir, binPath
		guard := onlyRunsUnder(root)
		in.directorVersion = func(path string) string {
			abs, err := filepath.Abs(path) // a relative path would run the same file: name it for the guard
			if err != nil {
				panic(err)
			}
			return guard(abs)
		}
		return in, root, wd, script, marker
	}

	t.Run("relative DIRECTOR_HOOKS_DIR", func(t *testing.T) {
		in, _, wd, script, marker := setup(t, "hooks")
		if in.binPath != filepath.Join("bin", "director") {
			t.Fatalf("setup: binPath = %q, want the relative bin/director", in.binPath)
		}
		var out bytes.Buffer
		writeReport(&out, doctorReport{checks: deepChecks(in)})
		if _, err := os.Stat(marker); err == nil {
			t.Fatalf("doctor ran %s through the relative shim fallback: it created %s", script, marker)
		}
		want := "⚠ binaries: " + notRunRow(script, `the relative hooks directory "hooks"`, wd)
		if !strings.Contains(out.String(), want) {
			t.Errorf("the report lacks the was-not-run row\nwant: %s\n%s", want, out.String())
		}

		// An absolute spelling of the same file (a PATH entry) is probed instead, and
		// the flagged one is dropped.
		in.pathDirs = []string{filepath.Dir(script)}
		out.Reset()
		writeReport(&out, doctorReport{checks: deepChecks(in)})
		if _, err := os.Stat(marker); err != nil {
			t.Errorf("the absolute spelling was not probed: %v", err)
		}
		if strings.Contains(out.String(), "was not run") {
			t.Errorf("an absolute spelling of the file must replace the flagged one:\n%s", out.String())
		}
	})

	t.Run("without a working directory", func(t *testing.T) {
		in, _, _, _, marker := setup(t, "hooks")
		in.workdir = ""
		rows := titled(deepChecks(in), "binaries")
		if _, err := os.Stat(marker); err == nil {
			t.Fatal("doctor ran the relative shim fallback without a working directory")
		}
		if len(rows) != 0 {
			t.Errorf("a relative fallback with no working directory is skipped, got %+v", rows)
		}
	})

	t.Run("absolute DIRECTOR_HOOKS_DIR", func(t *testing.T) {
		root := t.TempDir()
		marker := filepath.Join(root, "ran")
		hooksDir := filepath.Join(root, "install", "hooks")
		t.Setenv("DIRECTOR_HOOKS_DIR", hooksDir)
		binPath, err := install.DefaultBinPath()
		if err != nil {
			t.Fatal(err)
		}
		if !filepath.IsAbs(binPath) {
			t.Fatalf("setup: binPath = %q, want an absolute path", binPath)
		}
		executableScript(t, filepath.Dir(binPath), "director", marker)
		in := checkInputs(t)
		in.workdir, in.hooksDir, in.binPath = filepath.Join(root, "checkout"), hooksDir, binPath
		in.directorVersion = onlyRunsUnder(root)
		var out bytes.Buffer
		writeReport(&out, doctorReport{checks: deepChecks(in)})
		if _, err := os.Stat(marker); err != nil {
			t.Errorf("an absolute shim fallback %s must be probed: %v", binPath, err)
		}
		if strings.Contains(out.String(), "was not run") {
			t.Errorf("an absolute shim fallback is not flagged:\n%s", out.String())
		}
	})
}

// TestDoctorBinariesLiteralTildeEntry: a PATH entry written `~/bin` (a quoted
// `export PATH="~/bin:$PATH"` leaves it literal) is what bash expands to
// $HOME/bin when it searches PATH, and the hook shims run the binary found there.
// Doctor expands a leading tilde-prefix the same way, so an old binary in it is
// reported exactly as it is when the directory is written as an absolute path, and
// is not looked for under the working directory. A tilde entry that does not
// expand to a directory (`~+`, `~-`, an unknown user, a missing or relative HOME)
// depends on the working directory and gets the was-not-run row.
func TestDoctorBinariesLiteralTildeEntry(t *testing.T) {
	skipUnixOnlyDoctor(t)
	home := t.TempDir()
	homeBin := filepath.Join(home, "bin", "director")
	if err := os.MkdirAll(filepath.Dir(homeBin), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(homeBin, []byte("#!/bin/sh\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	other := t.TempDir() // another user's home, with a bin of its own
	otherBin := filepath.Join(other, "bin", "director")
	if err := os.MkdirAll(filepath.Dir(otherBin), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(otherBin, []byte("#!/bin/sh\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	// A working directory that holds a literal "~" directory with a director in it:
	// the old resolution probed that one and never looked at the home directory.
	wd := t.TempDir()
	trap := filepath.Join(wd, "~", "bin", "director")
	if err := os.MkdirAll(filepath.Dir(trap), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(trap, []byte("#!/bin/sh\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	users := map[string]string{"alice": other}
	setup := func(entry string) (doctorInputs, *[]string) {
		in := checkInputs(t)
		in.workdir, in.home = wd, home
		in.userHome = func(name string) (string, bool) { h, ok := users[name]; return h, ok }
		in.pathDirs = []string{entry}
		asked := new([]string)
		in.directorVersion = func(path string) string { *asked = append(*asked, path); return "director v1.2.3\n" }
		return in, asked
	}
	oldWarn := func(path string) string {
		return path + " is v1.2.3, older than v1.24.0, and it will misread schema-2 events once they are written; upgrade it"
	}

	// The reference: the same directory written as an absolute path.
	ref, _ := setup(filepath.Dir(homeBin))
	wantRef := titled(deepChecks(ref), "binaries")
	if len(wantRef) != 1 || wantRef[0].level != levelWarn || wantRef[0].detail != oldWarn(homeBin) {
		t.Fatalf("setup: the absolute spelling reports %+v, want the old-binary warning", wantRef)
	}

	for _, tc := range []struct {
		entry string
		want  string // the binary probed
	}{
		{"~/bin", homeBin},
		{"~/bin/../bin", homeBin},
		{"~alice/bin", otherBin},
	} {
		in, asked := setup(tc.entry)
		rows := titled(deepChecks(in), "binaries")
		if fmt.Sprint(*asked) != fmt.Sprint([]string{tc.want}) {
			t.Errorf("%s: probed %v, want %s", tc.entry, *asked, tc.want)
		}
		if len(rows) != 1 || rows[0].level != levelWarn || rows[0].detail != oldWarn(tc.want) {
			t.Errorf("%s: rows = %+v, want exactly what the absolute spelling gives: %s", tc.entry, rows, oldWarn(tc.want))
		}
	}

	// `~` alone is the home directory itself.
	if err := os.WriteFile(filepath.Join(home, "director"), []byte("#!/bin/sh\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if in, asked := setup("~"); len(titled(deepChecks(in), "binaries")) != 1 || fmt.Sprint(*asked) != fmt.Sprint([]string{filepath.Join(home, "director")}) {
		t.Errorf("~: probed %v, want %s", *asked, filepath.Join(home, "director"))
	}

	// The entries that depend on the working directory: a director sits at that
	// path under it, it is not run, and the row says which entry named it.
	for name, tc := range map[string]struct {
		entry string
		mod   func(*doctorInputs)
	}{
		"~+":                     {"~+/bin", nil},
		"~-":                     {"~-/bin", nil},
		"unknown user":           {"~nobody/bin", nil},
		"no user lookup":         {"~alice/bin", func(in *doctorInputs) { in.userHome = nil }},
		"user home not abs":      {"~alice/bin", func(in *doctorInputs) { in.userHome = func(string) (string, bool) { return "rel", true } }},
		"empty HOME":             {"~/bin", func(in *doctorInputs) { in.home = "" }},
		"relative HOME":          {"~/bin", func(in *doctorInputs) { in.home = "home" }},
		"unknown user, no slash": {"~x", nil},
	} {
		in, asked := setup(tc.entry)
		if tc.mod != nil {
			tc.mod(&in)
		}
		decoy := filepath.Join(wd, tc.entry, "director")
		if err := os.MkdirAll(filepath.Dir(decoy), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(decoy, []byte("#!/bin/sh\nexit 1\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		rows := titled(deepChecks(in), "binaries")
		want := notRunRow(decoy, fmt.Sprintf("the PATH entry %q", tc.entry), wd)
		if len(*asked) != 0 || len(rows) != 1 || rows[0].level != levelWarn || rows[0].detail != want {
			t.Errorf("%s (%s): rows %+v probed %v, want one was-not-run row and no probe: %s", name, tc.entry, rows, *asked, want)
		}
	}
}

// TestDoctorBinariesProbeIsBounded: the real probe returns what a binary printed,
// and "" for one that never answers, within its (shortened) timeout. The script
// is a temp file; no director is run.
func TestDoctorBinariesProbeIsBounded(t *testing.T) {
	skipUnixOnlyDoctor(t)
	dir := t.TempDir()
	ok := filepath.Join(dir, "answers")
	if err := os.WriteFile(ok, []byte("#!/bin/sh\necho \"director v1.2.3\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	hang := filepath.Join(dir, "hangs")
	if err := os.WriteFile(hang, []byte("#!/bin/sh\nexec sleep 30\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	fail := filepath.Join(dir, "fails")
	if err := os.WriteFile(fail, []byte("#!/bin/sh\necho partial\nexit 3\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	orig := versionProbeTimeout
	t.Cleanup(func() { versionProbeTimeout = orig })

	// A generous bound for the binaries that answer (a loaded race build can take
	// a while to start a shell), a short one for the one that never does.
	versionProbeTimeout = 20 * time.Second
	if got := runDirectorVersion(ok); got != "director v1.2.3\n" {
		t.Errorf("answering binary: %q", got)
	}
	if got := runDirectorVersion(fail); got != "" {
		t.Errorf("failing binary: %q, want \"\"", got)
	}
	if got := runDirectorVersion(filepath.Join(dir, "missing")); got != "" {
		t.Errorf("missing binary: %q, want \"\"", got)
	}
	versionProbeTimeout = 300 * time.Millisecond
	start := time.Now()
	if got := runDirectorVersion(hang); got != "" {
		t.Errorf("hanging binary: %q, want \"\"", got)
	}
	if took := time.Since(start); took > 10*time.Second {
		t.Errorf("the probe outlived its timeout: %v", took)
	}
}

// TestDoctorBinariesProbeReadsAnAnswerAStdoutHolderDelays: a director that prints
// its version and exits 0, but leaves a descendant holding stdout open (a wrapper
// that backgrounds a helper), makes os/exec return ErrWaitDelay after copying
// everything: the version is read, not reported as no answer. A binary that fails
// while a descendant holds stdout open stays no answer.
func TestDoctorBinariesProbeReadsAnAnswerAStdoutHolderDelays(t *testing.T) {
	skipUnixOnlyDoctor(t)
	dir := t.TempDir()
	wrapper := filepath.Join(dir, "wrapper")
	if err := os.WriteFile(wrapper, []byte("#!/bin/sh\necho 'director v1.20.1'\nsleep 5 &\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	failing := filepath.Join(dir, "failing-wrapper")
	if err := os.WriteFile(failing, []byte("#!/bin/sh\necho 'director v1.20.1'\nsleep 5 &\nexit 3\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	orig := versionProbeTimeout
	versionProbeTimeout = 20 * time.Second
	t.Cleanup(func() { versionProbeTimeout = orig })
	if got := runDirectorVersion(wrapper); got != "director v1.20.1\n" {
		t.Errorf("a binary that exited 0 and left stdout open: %q, want its version", got)
	}
	if got := runDirectorVersion(failing); got != "" {
		t.Errorf("a binary that exited 3 and left stdout open: %q, want \"\"", got)
	}
}

// --- 2. late schema-1 writes (C33) ---

func TestDoctorLateSchema1Writes(t *testing.T) {
	in := checkInputs(t)
	first := idAgo(t, 20*dayDur) // the project's first schema-2 event
	below := idAgo(t, 25*dayDur) // schema 1, below it: never late
	late1 := idAgo(t, 10*dayDur) // schema 1 above it, within 14 days
	late2 := idAgo(t, 2*dayDur)
	oldAbove := idAgo(t, 15*dayDur) // schema 1 above it, older than 14 days: does not warn
	writeRawLog(t, in.hub, "widget",
		schemaEvent(below, event.SchemaV1, "ws"),
		schemaEvent(first, event.SchemaV2, "ws"),
		schemaEvent(oldAbove, event.SchemaV1, "ws"),
		schemaEvent(late1, event.SchemaV1, "ws"),
		schemaEvent(late2, event.SchemaV1, "ws"),
		schemaEvent(idAgo(t, dayDur), event.SchemaV2, "ws"),
		// Ids that do not parse are skipped. This one sorts ABOVE the first
		// schema-2 id, so it is a candidate for the late list by order and is
		// dropped only because it has no time.
		schemaEvent("~not-an-id", event.SchemaV1, "ws"),
	)
	// A project with no schema-2 event has nothing to be late for.
	writeRawLog(t, in.hub, "quiet", schemaEvent(idAgo(t, dayDur), event.SchemaV1, "ws"))

	got := titled(deepChecks(in), "late schema-1 writes")
	want := "late schema-1 write(s) in widget in the last 14 days: " + late1 + ", " + late2 +
		": a stale director binary or an old copy of the protocol wrote here after this project's first schema-2 event; check the binaries above and " + wantReinstall
	if len(got) != 1 || got[0].level != levelWarn || got[0].detail != want {
		t.Fatalf("late writes = %+v\nwant one warn: %s", got, want)
	}
	if hasFail(deepChecks(in)) {
		t.Error("a warning does not make the report unhealthy")
	}
}

// TestDoctorLateSchema1WritesIgnoresAnUnparseableSchema2Id: the log's first
// schema-2 event is the lowest one whose id parses. A garbage schema-2 id that
// happens to sort lowest has no place in the time order, and must not make every
// recent schema-1 write look late; the event still counts as holding schema 2.
func TestDoctorLateSchema1WritesIgnoresAnUnparseableSchema2Id(t *testing.T) {
	first := idAgo(t, 5*dayDur)        // the real first schema-2 event
	beforeFirst := idAgo(t, 10*dayDur) // schema 1, within 14 days, but BELOW the real first schema-2 event
	late := idAgo(t, 2*dayDur)         // schema 1 above it, within 14 days
	events := []event.Event{
		schemaEvent("!garbage-v2-id", event.SchemaV2, "ws"), // sorts below every ULID
		schemaEvent(beforeFirst, event.SchemaV1, "ws"),
		schemaEvent(first, event.SchemaV2, "ws"),
		schemaEvent(late, event.SchemaV1, "ws"),
	}
	in := checkInputs(t)
	writeRawLog(t, in.hub, "widget", events...)
	got := titled(deepChecks(in), "late schema-1 writes")
	if len(got) != 1 || !strings.Contains(got[0].detail, "in the last 14 days: "+late+": a stale director binary") || strings.Contains(got[0].detail, beforeFirst) {
		t.Fatalf("late writes = %+v\nwant only %s (the write below the real first schema-2 event is not late)", got, late)
	}

	// A log whose only schema-2 event does not parse has nothing to be late
	// after, yet it still holds a schema-2 event for the binaries check.
	only := summarizeSchemas("only-garbage", []event.Event{
		schemaEvent("!garbage-v2-id", event.SchemaV2, "ws"),
		schemaEvent(idAgo(t, dayDur), event.SchemaV1, "ws"),
	}, checkNow)
	if len(only.lateV1) != 0 || !only.hasV2 {
		t.Errorf("only an unparseable schema-2 id: lateV1 = %v hasV2 = %v, want none and true", only.lateV1, only.hasV2)
	}
}

// TestDoctorLateSchema1WritesWindowIsTheLast14Days: the window is
// [now-14d, now]. A write dated in the future is not "in the last 14 days" (a
// skewed clock must not make a write recent), and one 15 days old is outside it.
func TestDoctorLateSchema1WritesWindowIsTheLast14Days(t *testing.T) {
	in := checkInputs(t)
	first := idAgo(t, 40*dayDur)
	inside1 := idAgo(t, 14*dayDur-time.Hour)
	atNow := idAgo(t, 0) // exactly now: the end of the window counts
	events := []event.Event{
		schemaEvent(first, event.SchemaV2, "ws"),
		schemaEvent(idAgo(t, 15*dayDur), event.SchemaV1, "ws"), // 15 days old: outside
		schemaEvent(inside1, event.SchemaV1, "ws"),
		schemaEvent(atNow, event.SchemaV1, "ws"),
		schemaEvent(idAgo(t, -time.Millisecond), event.SchemaV1, "ws"), // one millisecond in the future
		schemaEvent(idAgo(t, -time.Hour), event.SchemaV1, "ws"),
		schemaEvent(idAgo(t, -30*dayDur), event.SchemaV1, "ws"),
	}
	writeRawLog(t, in.hub, "widget", events...)
	got := titled(deepChecks(in), "late schema-1 writes")
	want := "late schema-1 write(s) in widget in the last 14 days: " + inside1 + ", " + atNow +
		": a stale director binary or an old copy of the protocol wrote here after this project's first schema-2 event; check the binaries above and " + wantReinstall
	if len(got) != 1 || got[0].detail != want {
		t.Fatalf("late writes = %+v\nwant one warn: %s", got, want)
	}

	// Only future-dated writes: nothing is late.
	only := checkInputs(t)
	writeRawLog(t, only.hub, "widget",
		schemaEvent(first, event.SchemaV2, "ws"),
		schemaEvent(idAgo(t, -time.Hour), event.SchemaV1, "ws"))
	if got := titled(deepChecks(only), "late schema-1 writes"); len(got) != 0 {
		t.Errorf("a future-dated write must not warn, got %+v", got)
	}
}

// --- the schema scan: which projects and which lines it reads ---

// TestDoctorSchemaScanFollowsSymlinkedProjectDirs: the store accepts a project
// directory that is a symlink, so the scan must read it too. A symlink to a file
// is not a project and is skipped quietly; one whose target is gone cannot be
// told from a broken project, so it is reported.
func TestDoctorSchemaScanFollowsSymlinkedProjectDirs(t *testing.T) {
	skipUnixOnlyDoctor(t)
	in := checkInputs(t)
	elsewhere := t.TempDir()
	writeRawLog(t, elsewhere, "real", // writes <elsewhere>/projects/real/log.ndjson
		schemaEvent(idAgo(t, 20*dayDur), event.SchemaV2, "ws"),
		schemaEvent(idAgo(t, 3*dayDur), event.SchemaV1, "ws"), // a late schema-1 write
		schemaEvent(idAgo(t, 2*dayDur), 3, "ws"))
	projects := filepath.Join(in.hub, "projects")
	if err := os.MkdirAll(projects, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(elsewhere, "projects", "real"), filepath.Join(projects, "linked")); err != nil {
		t.Fatal(err)
	}
	notDir := filepath.Join(elsewhere, "a-file")
	if err := os.WriteFile(notDir, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(notDir, filepath.Join(projects, "to-a-file")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(elsewhere, "nowhere"), filepath.Join(projects, "dangling")); err != nil {
		t.Fatal(err)
	}

	checks := deepChecks(in)
	if got := titled(checks, "newer schema"); len(got) != 1 || got[0].detail != "linked holds 1 event(s) from a newer director (schema ≥3): upgrade director" {
		t.Errorf("newer schema through a symlinked project dir = %+v", got)
	}
	if got := titled(checks, "late schema-1 writes"); len(got) != 1 || !strings.Contains(got[0].detail, "write(s) in linked in the last 14 days") {
		t.Errorf("late writes through a symlinked project dir = %+v", got)
	}
	scan := scanHubSchemas(in.hub, checkNow)
	if len(scan) != 2 || scan[0].key != "dangling" || scan[1].key != "linked" || scan[1].walkMsg != "" || !hubHoldsSchemaV2(scan) {
		t.Errorf("scan = %+v, want the dangling entry and the linked project, and a hub that holds schema 2", scan)
	}
	got := titled(checks, "log lines")
	if len(got) != 1 || got[0].level != levelWarn || !strings.HasPrefix(got[0].detail, "cannot read project dangling (") || !strings.HasSuffix(got[0].detail, "): the schema checks here are incomplete") {
		t.Errorf("a dangling project symlink must be reported, and the symlink to a file must not: %+v", got)
	}
}

// oldBinaryUnreadFail is the row for a pre-v1.24 binary at path v1.23.0 when the
// scan of the logs was incomplete and saw no schema-2 event.
func oldBinaryUnreadFail(path string) string {
	return path + " is v1.23.0, older than v1.24.0, and this hub may hold schema-2 events doctor could not read: that binary misreads them (see \"What an old binary sees\"); upgrade or remove it, and fix what the log lines rows below name so doctor can read every log"
}

// skipWithoutPermissionBits skips a case that needs chmod to deny a read: Windows
// has no such bits, and root ignores them (the way emit_test.go skips).
func skipWithoutPermissionBits(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("chmod permission bits do not gate reads on Windows")
	}
	if os.Geteuid() == 0 {
		t.Skip("root bypasses the permission bits this case needs")
	}
}

// deny sets mode on path for the test and restores 0o755 (a directory) or 0o644
// before the temp dir is removed.
func deny(t *testing.T, path string, mode os.FileMode, restore os.FileMode) {
	t.Helper()
	if err := os.Chmod(path, mode); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(path, restore) })
}

// TestDoctorWalkFailuresAreReportedNotReadAsEmpty: a projects/ directory that
// cannot be listed, or a project that cannot be statted, must never read as an
// empty hub without saying so; each is a warn row saying the schema checks are
// incomplete. An old binary is then a failure, not the "once they are written"
// warning: the hub may hold schema-2 events doctor could not read, and the
// failure says so and points at the log-lines rows, which name what to fix.
// A hub with no projects/ yet is fresh, and says nothing.
func TestDoctorWalkFailuresAreReportedNotReadAsEmpty(t *testing.T) {
	skipUnixOnlyDoctor(t)
	skipWithoutPermissionBits(t)

	t.Run("projects cannot be listed", func(t *testing.T) {
		in := checkInputs(t)
		writeRawLog(t, in.hub, "widget", schemaEvent(idAgo(t, dayDur), event.SchemaV2, "ws"))
		dir, bin := fakeBinary(t)
		in.pathDirs = []string{dir}
		in = in.withVersions(map[string]string{bin: "director v1.23.0\n"})
		projects := filepath.Join(in.hub, "projects")
		deny(t, projects, 0o000, 0o755)
		checks := deepChecks(in)
		got := titled(checks, "log lines")
		if len(got) != 1 || got[0].level != levelWarn || !strings.HasPrefix(got[0].detail, "cannot list "+projects+" (") || !strings.HasSuffix(got[0].detail, "): the schema checks here are incomplete") {
			t.Errorf("log lines = %+v", got)
		}
		// The schema-2 event in the unlistable directory is unseen, but the scan is
		// incomplete: the old binary fails, and doctor exits non-zero.
		bins := titled(checks, "binaries")
		if len(bins) != 1 || bins[0].level != levelFail || bins[0].detail != oldBinaryUnreadFail(bin) {
			t.Errorf("binaries = %+v, want the fail %q", bins, oldBinaryUnreadFail(bin))
		}
		if !hasFail(checks) {
			t.Error("an old binary beside logs doctor could not list must make the report unhealthy")
		}
	})
	t.Run("a project cannot be statted", func(t *testing.T) {
		in := checkInputs(t)
		writeRawLog(t, in.hub, "widget", schemaEvent(idAgo(t, dayDur), event.SchemaV2, "ws"))
		deny(t, filepath.Join(in.hub, "projects"), 0o444, 0o755) // listable, not searchable
		got := titled(deepChecks(in), "log lines")
		if len(got) != 1 || got[0].level != levelWarn || !strings.HasPrefix(got[0].detail, "cannot read project widget (") || !strings.HasSuffix(got[0].detail, "): the schema checks here are incomplete") {
			t.Errorf("log lines = %+v", got)
		}
	})
	t.Run("a log cannot be opened", func(t *testing.T) {
		in := checkInputs(t)
		writeRawLog(t, in.hub, "widget", schemaEvent(idAgo(t, dayDur), event.SchemaV2, "ws"))
		dir, bin := fakeBinary(t)
		in.pathDirs = []string{dir}
		in = in.withVersions(map[string]string{bin: "director v1.23.0\n"})
		deny(t, event.NewStore(in.hub, "widget").Path(), 0o000, 0o644)
		checks := deepChecks(in)
		if got := titled(checks, "log lines"); len(got) != 1 || !strings.HasPrefix(got[0].detail, "cannot read the log of widget (") {
			t.Errorf("log lines = %+v", got)
		}
		bins := titled(checks, "binaries")
		if len(bins) != 1 || bins[0].level != levelFail || bins[0].detail != oldBinaryUnreadFail(bin) || !hasFail(checks) {
			t.Errorf("binaries = %+v, want the fail %q", bins, oldBinaryUnreadFail(bin))
		}
	})
	t.Run("lines that do not parse leave the scan complete", func(t *testing.T) {
		in := checkInputs(t)
		writeLogText(t, in.hub, "widget", "not json at all\n"+eventLine(t, schemaEvent(idAgo(t, 30*dayDur), event.SchemaV1, "ws")))
		dir, bin := fakeBinary(t)
		in.pathDirs = []string{dir}
		in = in.withVersions(map[string]string{bin: "director v1.23.0\n"})
		checks := deepChecks(in)
		if got := titled(checks, "log lines"); len(got) != 1 || !strings.Contains(got[0].detail, "do not parse as events") {
			t.Errorf("log lines = %+v", got)
		}
		bins := titled(checks, "binaries")
		if len(bins) != 1 || bins[0].level != levelWarn || !strings.Contains(bins[0].detail, "it will misread schema-2 events once they are written") || hasFail(checks) {
			t.Errorf("binaries = %+v, want the warning: every log was read and none holds schema 2", bins)
		}
	})
	t.Run("no projects directory yet is a fresh hub", func(t *testing.T) {
		in := checkInputs(t)
		if got := titled(deepChecks(in), "log lines"); len(got) != 0 {
			t.Errorf("a hub with no projects/: %+v", got)
		}
		in.hub = filepath.Join(in.hub, "not", "there")
		if got := titled(deepChecks(in), "log lines"); len(got) != 0 {
			t.Errorf("a hub that does not exist: %+v", got)
		}
	})
	t.Run("projects is a file", func(t *testing.T) {
		in := checkInputs(t)
		if err := os.WriteFile(filepath.Join(in.hub, "projects"), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
		if got := titled(deepChecks(in), "log lines"); len(got) != 1 || !strings.HasPrefix(got[0].detail, "cannot list ") {
			t.Errorf("a projects path that is a file is a broken hub, not an empty one: %+v", got)
		}
	})
}

// writeLogText writes text verbatim as the project's log.
func writeLogText(t *testing.T, hub, project, text string) {
	t.Helper()
	path := event.NewStore(hub, project).Path()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func eventLine(t *testing.T, ev event.Event) string {
	t.Helper()
	b, err := json.Marshal(ev)
	if err != nil {
		t.Fatal(err)
	}
	return string(b) + "\n"
}

// TestDoctorMalformedLineKeepsTheRestOfTheEvidence: one truncated or garbled line
// must not hide the schema evidence on either side of it. The lines that parse
// are used, the ones that do not are counted and the first is named, in both
// orders.
func TestDoctorMalformedLineKeepsTheRestOfTheEvidence(t *testing.T) {
	v3 := func() string { return eventLine(t, schemaEvent(idAgo(t, 3*dayDur), 3, "ws")) }
	v2first := eventLine(t, schemaEvent(idAgo(t, 20*dayDur), event.SchemaV2, "ws"))
	late := idAgo(t, dayDur)
	lateLine := eventLine(t, schemaEvent(late, event.SchemaV1, "ws"))
	const bad = "{\"id\":\"01KZ3QX\n"
	rowFor := func(n, first int) string {
		return fmt.Sprintf("widget has %d line(s) in its log that do not parse as events (the first is line %d): the schema checks here use the lines that do, but director render, brief, show and search cannot read this log until the bad line is repaired or removed", n, first)
	}
	cases := []struct {
		name  string
		text  string
		bad   int
		first int
	}{
		{"schema-3 line before the bad line", v2first + v3() + bad + lateLine, 1, 3},
		{"schema-3 line after the bad line", v2first + bad + v3() + lateLine, 1, 2},
		{"bad line first", bad + v2first + v3() + lateLine, 1, 1},
		{"two bad lines, a blank one between", v2first + "\n" + bad + "not json at all\n" + v3() + lateLine, 2, 3},
		{"a truncated final append with no newline", v2first + v3() + lateLine + `{"id":"01KZ3QXFG027H6P3AMKDQG6STT","sche`, 1, 4},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			in := checkInputs(t)
			writeLogText(t, in.hub, "widget", tc.text)
			checks := deepChecks(in)
			if got := titled(checks, "newer schema"); len(got) != 1 || got[0].detail != "widget holds 1 event(s) from a newer director (schema ≥3): upgrade director" {
				t.Errorf("the schema-3 line must still be counted: %+v", got)
			}
			if got := titled(checks, "late schema-1 writes"); len(got) != 1 || !strings.Contains(got[0].detail, ": "+late+": a stale director binary") {
				t.Errorf("the late write after the first schema-2 line must still be found: %+v", got)
			}
			if got := titled(checks, "log lines"); len(got) != 1 || got[0].level != levelWarn || got[0].detail != rowFor(tc.bad, tc.first) {
				t.Errorf("log lines = %+v\nwant one warn: %s", got, rowFor(tc.bad, tc.first))
			}
			if !hubHoldsSchemaV2(scanHubSchemas(in.hub, checkNow)) {
				t.Error("a bad line must not stop the hub from counting as holding schema 2")
			}
		})
	}

	// A line over the store's limit stops the read, as it stops every verb that
	// reads the log: the evidence before it is kept, the stop is reported, and what
	// follows is not read.
	t.Run("a line over the store's limit stops the read", func(t *testing.T) {
		in := checkInputs(t)
		writeLogText(t, in.hub, "widget", v2first+v3()+`{"id":"x","body":"`+strings.Repeat("a", 1<<20)+`"}`+"\n"+lateLine)
		checks := deepChecks(in)
		if got := titled(checks, "newer schema"); len(got) != 1 {
			t.Errorf("the schema-3 line before the long line must still be counted: %+v", got)
		}
		if got := titled(checks, "late schema-1 writes"); len(got) != 0 {
			t.Errorf("a line after the stop was not read: %+v", got)
		}
		got := titled(checks, "log lines")
		if len(got) != 1 || !strings.HasPrefix(got[0].detail, "cannot read the log of widget (") || !strings.Contains(got[0].detail, "token too long") ||
			!strings.HasSuffix(got[0].detail, "): the schema checks here use only what was read before it stopped") {
			t.Errorf("log lines = %+v", got)
		}
	})

	// A clean log has no such row.
	clean := checkInputs(t)
	writeLogText(t, clean.hub, "widget", v2first+v3())
	if got := titled(deepChecks(clean), "log lines"); len(got) != 0 {
		t.Errorf("a clean log: %+v", got)
	}
}

// TestDoctorUnreadableLogIsReported: a log that cannot be read at all (here the
// log path is a directory) gets a row of its own instead of vanishing from the
// schema checks.
func TestDoctorUnreadableLogIsReported(t *testing.T) {
	skipUnixOnlyDoctor(t)
	in := checkInputs(t)
	path := event.NewStore(in.hub, "widget").Path()
	if err := os.MkdirAll(path, 0o755); err != nil { // log.ndjson is a directory
		t.Fatal(err)
	}
	got := titled(deepChecks(in), "log lines")
	if len(got) != 1 || got[0].level != levelWarn || !strings.HasPrefix(got[0].detail, "cannot read the log of widget (") || !strings.HasSuffix(got[0].detail, "): the schema checks here use only what was read before it stopped") {
		t.Errorf("log lines = %+v", got)
	}
	// A project that simply has no log yet is an empty log, not a problem.
	empty := checkInputs(t)
	if err := os.MkdirAll(filepath.Join(empty.hub, "projects", "fresh"), 0o755); err != nil {
		t.Fatal(err)
	}
	if got := titled(deepChecks(empty), "log lines"); len(got) != 0 {
		t.Errorf("a project with no log: %+v", got)
	}
}

// TestDoctorLateSchema1WritesBoundaryAndListing: exactly 14 days counts, a
// millisecond older does not, at most five ids are named with a (+K more) tail,
// and the warning clears once the last stale write is more than 14 days old.
func TestDoctorLateSchema1WritesBoundaryAndListing(t *testing.T) {
	in := checkInputs(t)
	first := idAgo(t, 40*dayDur)
	var late []string
	events := []event.Event{schemaEvent(first, event.SchemaV2, "ws")}
	events = append(events, schemaEvent(idAgo(t, 14*dayDur+time.Millisecond), event.SchemaV1, "ws")) // one ms too old
	for i := 0; i < 7; i++ {
		s := idAgo(t, 14*dayDur-time.Duration(i)*time.Hour) // the first sits exactly on the boundary
		late = append(late, s)
		events = append(events, schemaEvent(s, event.SchemaV1, "ws"))
	}
	writeRawLog(t, in.hub, "widget", events...)
	got := titled(deepChecks(in), "late schema-1 writes")
	if len(got) != 1 {
		t.Fatalf("late writes = %+v", got)
	}
	wantIDs := strings.Join(late[:5], ", ") + " (+2 more)"
	if !strings.Contains(got[0].detail, "in the last 14 days: "+wantIDs+": a stale director binary") {
		t.Errorf("detail = %s\nwant the first five ids then (+2 more): %s", got[0].detail, wantIDs)
	}

	// Fourteen days and an hour later every one of them is older than the bound.
	in.now = func() time.Time { return checkNow.Add(14*dayDur + time.Hour) }
	if got := titled(deepChecks(in), "late schema-1 writes"); len(got) != 0 {
		t.Errorf("the warning must clear when the last stale write is more than 14 days old, got %+v", got)
	}
}

// --- 4. newer schema ---

func TestDoctorNewerSchemaFails(t *testing.T) {
	in := checkInputs(t)
	writeRawLog(t, in.hub, "widget",
		schemaEvent(idAgo(t, 3*dayDur), 3, "ws"),
		schemaEvent(idAgo(t, 2*dayDur), 7, "ws"),
		schemaEvent(idAgo(t, dayDur), event.SchemaV2, "ws"))
	writeRawLog(t, in.hub, "fine", schemaEvent(idAgo(t, dayDur), event.SchemaV2, "ws"))

	got := titled(deepChecks(in), "newer schema")
	if len(got) != 1 || got[0].level != levelFail || got[0].detail != "widget holds 2 event(s) from a newer director (schema ≥3): upgrade director" {
		t.Fatalf("newer schema = %+v", got)
	}
	// Through the whole report, on top of a healthy install, it is a fail that
	// sinks the verdict; without the log it is not.
	healthy := installedFixture(t)
	if rep := diagnose(healthy); !rep.healthy {
		t.Fatalf("setup: the base install must be healthy: %+v", rep.checks)
	}
	writeRawLog(t, healthy.hub, "widget", schemaEvent(idAgo(t, 3*dayDur), 3, "ws"))
	if rep := diagnose(healthy); rep.healthy {
		t.Error("a log from a newer director must make the report unhealthy")
	}
	// Without one the check is silent and the report healthy.
	clean := checkInputs(t)
	writeRawLog(t, clean.hub, "widget", schemaEvent(idAgo(t, dayDur), event.SchemaV2, "ws"))
	if got := titled(deepChecks(clean), "newer schema"); len(got) != 0 {
		t.Errorf("no newer event, no finding: %+v", got)
	}
}

// --- 3. copies ---

// installAllInto runs `director install --all` with every path redirected into
// a temp dir through the documented overrides, and returns the doctor inputs
// doctor itself would build from that environment (probes stubbed).
func installAllInto(t *testing.T) (doctorInputs, string) {
	t.Helper()
	skipUnixOnlyDoctor(t)
	root := t.TempDir()
	t.Setenv("DIRECTOR_SETTINGS_PATH", filepath.Join(root, "settings.json"))
	t.Setenv("DIRECTOR_CODEX_HOOKS_PATH", filepath.Join(root, "hooks.json"))
	t.Setenv("DIRECTOR_OPENCODE_PLUGIN_PATH", filepath.Join(root, "plugin", "director.js"))
	t.Setenv("DIRECTOR_COPILOT_HOOKS_PATH", filepath.Join(root, "copilot", "director.json"))
	// Under no override: the default path under the temp HOME, which is the one
	// doctor does not warn about.
	t.Setenv("DIRECTOR_ANTIGRAVITY_HOOKS_PATH", "")
	t.Setenv("DIRECTOR_HOOKS_DIR", filepath.Join(root, "claude", "hooks"))
	t.Setenv("DIRECTOR_COMMANDS_DIR", filepath.Join(root, "commands"))
	t.Setenv("DIRECTOR_HUB", filepath.Join(root, "hub"))
	t.Setenv("DIRECTOR_BIN", "")
	isolateDoctorHome(t, root) // HOME, the Codex skills and OpenCode commands dirs, the probe stubs
	var code int
	stdout, stderr := captureStreams(t, func() { code = runInstall([]string{"--all"}) })
	if code != 0 {
		t.Fatalf("install --all: exit %d\n%s%s", code, stdout, stderr)
	}
	in, err := doctorInputsFromEnv()
	if err != nil {
		t.Fatal(err)
	}
	return in, root
}

// TestDoctorCopiesCleanAfterInstallAll is the acceptance test: right after
// `director install --all` the copies check has nothing to report, for every
// kind of copy at once (commands, skills, OpenCode commands, plugin, shims).
func TestDoctorCopiesCleanAfterInstallAll(t *testing.T) {
	in, _ := installAllInto(t)
	if got := copiesChecks(in); len(got) != 0 {
		t.Fatalf("copies after install --all: %+v", got)
	}
	rep := diagnose(in)
	if got := titled(rep.checks, "copies"); len(got) != 0 {
		t.Fatalf("copies in the report after install --all: %+v", got)
	}
	if !rep.healthy {
		t.Errorf("install --all must leave a healthy report: %+v", rep.checks)
	}
	// And the check really looked: the rendered set is non-empty for every
	// class, and every file of it is on disk.
	var total int
	for _, render := range []func(string) ([]install.File, error){
		func(string) ([]install.File, error) { return install.ShimFiles(in.hooksDir) },
		func(string) ([]install.File, error) { return install.CommandFiles(in.commandsDir) },
		func(string) ([]install.File, error) { return install.CodexSkillFiles(in.codexSkillsDir) },
		func(string) ([]install.File, error) { return install.OpenCodeCommandFiles(in.opencodeCommandsDir) },
		func(string) ([]install.File, error) {
			return install.AntigravitySkillFiles(filepath.Join(filepath.Dir(in.antigravityHooks), "skills"))
		},
	} {
		files, err := render("")
		if err != nil || len(files) == 0 {
			t.Fatalf("a rendered class is empty: %v", err)
		}
		for _, f := range files {
			if _, err := os.Stat(f.Path); err != nil {
				t.Errorf("install --all did not write %s: %v", f.Path, err)
			}
			total++
		}
	}
	plugin, err := install.OpenCodePluginFile(in.opencodePlugin, in.hooksDir)
	if err != nil {
		t.Fatal(err)
	}
	if have, err := os.ReadFile(plugin.Path); err != nil || !bytes.Equal(have, plugin.Data) {
		t.Errorf("the installed plugin differs from its render: %v", err)
	}
	if total < 10 {
		t.Errorf("only %d files were compared", total)
	}
}

// TestDoctorCopiesReportsEveryKindOfStaleCopy: one tampered file per class, each
// reported with its own path and the remedy; an absent file and a foreign plugin
// are not stale copies.
func TestDoctorCopiesReportsEveryKindOfStaleCopy(t *testing.T) {
	in, _ := installAllInto(t)
	cmds, _ := install.CommandFiles(in.commandsDir)
	skills, _ := install.CodexSkillFiles(in.codexSkillsDir)
	ocCmds, _ := install.OpenCodeCommandFiles(in.opencodeCommandsDir)
	shims, _ := install.ShimFiles(in.hooksDir)
	stale := []string{cmds[0].Path, skills[0].Path, ocCmds[0].Path, shims[0].Path, in.opencodePlugin}
	for _, p := range stale {
		// The plugin keeps Director's marker: it is an older COPY of Director's
		// plugin, not somebody else's director.js.
		if err := os.WriteFile(p, []byte("// _managedBy: director\n// an older install wrote this\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	// Not stale: a copy that is simply absent (the wiring checks own missing shims).
	if err := os.Remove(cmds[1].Path); err != nil {
		t.Fatal(err)
	}

	got := titled(deepChecks(in), "copies")
	if len(got) != len(stale) {
		t.Fatalf("copies = %+v, want one finding per tampered file (%d)", got, len(stale))
	}
	for _, c := range got {
		if c.level != levelWarn {
			t.Errorf("a stale copy is a warning, got %v", c.level)
		}
	}
	for _, p := range stale {
		want := "stale copy: " + p + " differs from what this binary installs; " + wantReinstall
		found := false
		for _, c := range got {
			found = found || c.detail == want
		}
		if !found {
			t.Errorf("no finding %q in %+v", want, got)
		}
	}
	for _, c := range got {
		if strings.Contains(c.detail, cmds[1].Path) {
			t.Errorf("an absent copy must not be reported: %s", c.detail)
		}
	}

	// A director.js without Director's marker is somebody else's file.
	if err := os.WriteFile(in.opencodePlugin, []byte("export default {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, c := range titled(deepChecks(in), "copies") {
		if strings.Contains(c.detail, in.opencodePlugin) {
			t.Errorf("a foreign plugin must not be compared: %s", c.detail)
		}
	}
}

// TestDoctorCopiesDanglingSymlinkIsNotAbsent: a copy that is a symlink whose
// target is gone exists and cannot be read; it must be reported, not skipped as if
// nothing were installed there.
func TestDoctorCopiesDanglingSymlinkIsNotAbsent(t *testing.T) {
	in, _ := installAllInto(t)
	cmds, _ := install.CommandFiles(in.commandsDir)
	if err := os.Remove(cmds[0].Path); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(t.TempDir(), "gone"), cmds[0].Path); err != nil {
		t.Fatal(err)
	}
	got := titled(deepChecks(in), "copies")
	if len(got) != 1 || got[0].level != levelWarn || !strings.HasPrefix(got[0].detail, "cannot read "+cmds[0].Path+": ") || !strings.HasSuffix(got[0].detail, "; "+wantReinstall) {
		t.Errorf("copies = %+v, want one cannot-read row for the dangling copy", got)
	}
}

// wantPluginRemedy is the remedy of the OpenCode row for a plugin path that cannot
// be read. Re-installing cannot repair such a path, so the row says to clear it
// first; the copies check does not report the path at all.
const wantPluginRemedy = "; remove or repair that path, then run director install --opencode again"

// TestDoctorUnreadablePluginIsReported: a managed OpenCode plugin that exists and
// cannot be read must not vanish from the report (OpenCodePluginPresent used to
// collapse the error to "not present"). The OpenCode row names it, once, with a
// remedy that can work; the copies check, whose remedy (re-install) cannot, leaves
// it to that row.
func TestDoctorUnreadablePluginIsReported(t *testing.T) {
	skipWithoutPermissionBits(t)
	in, _ := installAllInto(t)
	deny(t, in.opencodePlugin, 0o000, 0o644)
	rep := diagnose(in)
	if copies := titled(rep.checks, "copies"); len(copies) != 0 {
		t.Errorf("copies = %+v, want nothing: the path is reported once, by the opencode hooks row", copies)
	}
	oc := titled(rep.checks, "opencode hooks")
	if len(oc) != 1 || oc[0].level != levelWarn || !strings.HasPrefix(oc[0].detail, "cannot read "+in.opencodePlugin+" (") || !strings.Contains(oc[0].detail, "Director cannot tell whether its OpenCode plugin is installed there") || !strings.HasSuffix(oc[0].detail, wantPluginRemedy) {
		t.Errorf("opencode hooks = %+v", oc)
	}
}

// TestDoctorUnreadablePluginDoesNotCountAsWired: a plugin path that cannot be read
// (a dangling symlink here) is a row, but the plugin is not known to be wired, so
// it must not stand in for the Claude Code check. On a machine with nothing
// installed doctor says there are no Director hooks and exits 1, instead of
// calling Director "healthy, with caveats" over a path nothing is wired through.
func TestDoctorUnreadablePluginDoesNotCountAsWired(t *testing.T) {
	skipUnixOnlyDoctor(t)
	root := t.TempDir()
	settings := filepath.Join(root, "settings.json") // never written: nothing is installed
	plugin := filepath.Join(root, "plugin", "director.js")
	if err := os.MkdirAll(filepath.Dir(plugin), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(root, "gone"), plugin); err != nil {
		t.Fatal(err)
	}
	t.Setenv("DIRECTOR_SETTINGS_PATH", settings)
	t.Setenv("DIRECTOR_HOOKS_DIR", filepath.Join(root, "hooks"))
	t.Setenv("DIRECTOR_COMMANDS_DIR", filepath.Join(root, "commands"))
	t.Setenv("DIRECTOR_CODEX_HOOKS_PATH", filepath.Join(root, "no-codex.json"))
	t.Setenv("DIRECTOR_OPENCODE_PLUGIN_PATH", plugin)
	t.Setenv("DIRECTOR_COPILOT_HOOKS_PATH", filepath.Join(root, "no-copilot.json"))
	t.Setenv("DIRECTOR_ANTIGRAVITY_HOOKS_PATH", filepath.Join(root, "no-antigravity", "hooks.json"))
	t.Setenv("DIRECTOR_HUB", filepath.Join(root, "hub"))
	t.Setenv("DIRECTOR_BIN", "")
	t.Setenv("DIRECTOR_DISABLE", "")
	isolateDoctorHome(t, root)

	var code int
	stdout, _ := captureStreams(t, func() { code = runDoctor(nil) })
	if code != 1 {
		t.Errorf("exit = %d, want 1 on a machine with nothing installed\n%s", code, stdout)
	}
	if n := strings.Count(stdout, "no Director hooks in "+settings); n != 1 {
		t.Errorf("the no-hooks row appears %d times, want once\n%s", n, stdout)
	}
	if n := strings.Count(stdout, "cannot read "+plugin+" ("); n != 1 {
		t.Errorf("the unreadable-plugin row appears %d times, want once\n%s", n, stdout)
	}
	if strings.Contains(stdout, "works, with caveats") || strings.Contains(stdout, "is healthy") {
		t.Errorf("an install with nothing wired must not read as working\n%s", stdout)
	}
}

// TestDoctorAbsenceUsesTheStoresRule: wherever doctor decides that nothing is
// there, it decides it as the store does (event.PathTrulyAbsent): a symlink whose
// target is gone, at the path or above it, is a broken surface and is reported,
// not read as absence. Dangling health dir, hub, commands dir and plugin dir.
func TestDoctorAbsenceUsesTheStoresRule(t *testing.T) {
	skipUnixOnlyDoctor(t)
	dangling := func(t *testing.T, at string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(at), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(filepath.Join(t.TempDir(), "gone"), at); err != nil {
			t.Fatal(err)
		}
	}

	t.Run("health dir", func(t *testing.T) {
		in := checkInputs(t)
		dangling(t, filepath.Join(in.hub, "health"))
		c, ok := mutesOf(t, in)
		logPath := hook.HealthLogPath(in.hub)
		if !ok || c.level != levelWarn || !strings.HasPrefix(c.detail, "cannot read "+logPath+" (") {
			t.Errorf("mutes = %+v ok=%v, want a cannot-read warning for the log under a dangling health/", c, ok)
		}
	})
	t.Run("hub", func(t *testing.T) {
		in := checkInputs(t)
		hub := filepath.Join(t.TempDir(), "hub")
		dangling(t, hub)
		in.hub = hub
		checks := deepChecks(in)
		if got := titled(checks, "log lines"); len(got) != 1 || !strings.HasPrefix(got[0].detail, "cannot list "+filepath.Join(hub, "projects")+" (") {
			t.Errorf("log lines = %+v, want the projects listing under a dangling hub reported", got)
		}
		if c, ok := mutesOf(t, in); !ok || c.level != levelWarn || !strings.Contains(c.detail, "cannot read ") {
			t.Errorf("mutes = %+v ok=%v, want the log reported", c, ok)
		}
	})
	t.Run("commands dir", func(t *testing.T) {
		in, _ := installAllInto(t)
		if err := os.RemoveAll(in.commandsDir); err != nil {
			t.Fatal(err)
		}
		dangling(t, in.commandsDir)
		cmds, _ := install.CommandFiles(in.commandsDir)
		got := titled(deepChecks(in), "copies")
		if len(got) != len(cmds) {
			t.Fatalf("copies = %+v, want one cannot-read row per command under the dangling dir (%d)", got, len(cmds))
		}
		for _, c := range got {
			if c.level != levelWarn || !strings.HasPrefix(c.detail, "cannot read "+in.commandsDir+"/") {
				t.Errorf("row = %+v", c)
			}
		}
	})
	t.Run("plugin dir", func(t *testing.T) {
		in, _ := installAllInto(t)
		pluginDir := filepath.Dir(in.opencodePlugin)
		if err := os.RemoveAll(pluginDir); err != nil {
			t.Fatal(err)
		}
		dangling(t, pluginDir)
		rep := diagnose(in)
		if got := titled(rep.checks, "copies"); len(got) != 0 {
			t.Errorf("copies = %+v, want nothing: the opencode hooks row reports the path", got)
		}
		if got := titled(rep.checks, "opencode hooks"); len(got) != 1 || got[0].level != levelWarn || !strings.HasPrefix(got[0].detail, "cannot read "+in.opencodePlugin+" (") {
			t.Errorf("opencode hooks = %+v", got)
		}
	})
}

// TestDoctorCopiesAreReadOnlyIfRegularAndNoFurtherThanNeeded: something that is
// not a regular file (a directory here; the check is on the mode, so a named pipe
// is refused the same way, unread) is reported, and a regular file much longer
// than the expected copy is just a different copy.
func TestDoctorCopiesAreReadOnlyIfRegularAndNoFurtherThanNeeded(t *testing.T) {
	in, _ := installAllInto(t)
	cmds, _ := install.CommandFiles(in.commandsDir)

	// A directory where a copy belongs.
	if err := os.Remove(cmds[0].Path); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(cmds[0].Path, 0o755); err != nil {
		t.Fatal(err)
	}
	// A copy that is the expected bytes followed by a great deal more.
	long, err := os.OpenFile(cmds[1].Path, os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := long.Write(bytes.Repeat([]byte("x"), 4<<20)); err != nil {
		t.Fatal(err)
	}
	long.Close()
	got := titled(deepChecks(in), "copies")
	if len(got) != 2 {
		t.Fatalf("copies = %+v, want one row each for the directory and the long file", got)
	}
	want := map[string]string{
		cmds[0].Path: "is not a regular file (d",
		cmds[1].Path: "stale copy: " + cmds[1].Path + " differs from what this binary installs",
	}
	for _, c := range got {
		matched := false
		for path, frag := range want {
			if strings.Contains(c.detail, path) && strings.Contains(c.detail, frag) {
				matched = true
			}
		}
		if !matched || c.level != levelWarn {
			t.Errorf("unexpected row %+v", c)
		}
		if strings.Contains(c.detail, "is not a regular file") && !strings.HasSuffix(c.detail, "): remove it and "+wantReinstall) {
			t.Errorf("the non-regular-file row must end with the re-install remedy: %q", c.detail)
		}
	}
}

// TestRunDirectorVersionCapsWhatItKeeps: the probe keeps the first 64 KiB of a
// binary's stdout and discards the rest without blocking it, so a binary that
// prints without end cannot grow doctor.
func TestRunDirectorVersionCapsWhatItKeeps(t *testing.T) {
	var w cappedWriter
	w.max = 10
	for _, chunk := range []string{"abcd", "efgh", "ijkl", "mnop"} {
		if n, err := w.Write([]byte(chunk)); n != len(chunk) || err != nil {
			t.Fatalf("Write(%q) = %d, %v: every write must report complete", chunk, n, err)
		}
	}
	if got := w.buf.String(); got != "abcdefghij" {
		t.Errorf("kept %q, want the first 10 bytes", got)
	}

	skipUnixOnlyDoctor(t)
	dir := t.TempDir()
	loud := filepath.Join(dir, "loud")
	script := "#!/bin/sh\nhead -c 200000 /dev/zero | tr '\\0' x\necho 'director v1.2.3'\n"
	if err := os.WriteFile(loud, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	orig := versionProbeTimeout
	versionProbeTimeout = 20 * time.Second
	t.Cleanup(func() { versionProbeTimeout = orig })
	got := runDirectorVersion(loud)
	if len(got) != maxProbeOutput || strings.Contains(got, "director") || strings.Trim(got, "x") != "" {
		t.Errorf("a binary printing 200 KB: kept %d bytes (want %d, all x, the later version line discarded)", len(got), maxProbeOutput)
	}
}

// TestDoctorCopiesSkipsDirectoriesTheInputsLeaveEmpty: a doctorInputs with no
// copy directories compares nothing, so the tests that build inputs by hand are
// not coupled to this machine's installed copies.
func TestDoctorCopiesSkipsDirectoriesTheInputsLeaveEmpty(t *testing.T) {
	if got := copiesChecks(doctorInputs{}); len(got) != 0 {
		t.Errorf("empty inputs: %+v", got)
	}
}

// --- 5. mutes (C33) ---

// healthLogLine is one record in the form the hooks write.
func healthLogLine(at time.Time, event, detail string) string {
	return fmt.Sprintf("%s\t%s\tok=true\tsession=s\t%s\n", at.UTC().Format(time.RFC3339Nano), event, detail)
}

func writeHealthLog(t *testing.T, hub string, lines ...string) {
	t.Helper()
	path := hook.HealthLogPath(hub)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(strings.Join(lines, "")), 0o644); err != nil {
		t.Fatal(err)
	}
}

func mutesOf(t *testing.T, in doctorInputs) (check, bool) {
	t.Helper()
	got := titled(deepChecks(in), "mutes")
	if len(got) > 1 {
		t.Fatalf("more than one mutes line: %+v", got)
	}
	if len(got) == 0 {
		return check{}, false
	}
	return got[0], true
}

const mutesTail = ". If a session you were driving is among them, see \"Sessions Director stays out of\" in the README."

// TestDoctorMutesCountsByReasonFromSevenDaysBack: the line counts the muted
// SessionStart lines of the last 7 days by reason, names the date it counts from,
// and ignores older ones, other hooks' lines and unmuted starts.
func TestDoctorMutesCountsByReasonFromSevenDaysBack(t *testing.T) {
	in := checkInputs(t)
	writeHealthLog(t, in.hub,
		healthLogLine(checkNow.Add(-10*dayDur), "sessionstart", hook.MutedPrefix+"subagent"), // older than the window
		healthLogLine(checkNow.Add(-6*dayDur), "sessionstart", hook.MutedPrefix+"codex exec"),
		healthLogLine(checkNow.Add(-5*dayDur), "sessionstart", hook.MutedPrefix+"subagent"),
		healthLogLine(checkNow.Add(-4*dayDur), "sessionstart", hook.MutedPrefix+"subagent"),
		healthLogLine(checkNow.Add(-3*dayDur), "sessionstart", hook.MutedPrefix+"claude print mode"),
		healthLogLine(checkNow.Add(-2*dayDur), "stop", hook.MutedPrefix+"subagent"), // not a SessionStart line
		healthLogLine(checkNow.Add(-dayDur), "sessionstart", "injected 1234 bytes"), // an unmuted start
		"a line from some older binary that does not parse\n",
	)
	c, ok := mutesOf(t, in)
	since := checkNow.Add(-7 * dayDur).Format("2006-01-02")
	want := "since " + since + " Director stayed out of 4 start(s) or turn(s) (subagent 2, claude print mode 1, codex exec 1)" + mutesTail
	if !ok || c.level != levelOK || c.detail != want {
		t.Fatalf("mutes = %+v ok=%v\nwant OK: %s", c, ok, want)
	}
	if hasFail(deepChecks(in)) || hasWarnTitled(deepChecks(in), "mutes") {
		t.Error("an informational line sinks nothing")
	}
}

func hasWarnTitled(checks []check, title string) bool {
	for _, c := range checks {
		if c.title == title && c.level != levelOK {
			return true
		}
	}
	return false
}

// TestDoctorMutesShortTailNamesItsOwnStart: a log whose oldest line is newer than
// 7 days counts from that line and says so, so a short history does not claim a
// week; a tail of more than 4 MiB is read from its first whole line.
func TestDoctorMutesShortTailNamesItsOwnStart(t *testing.T) {
	in := checkInputs(t)
	writeHealthLog(t, in.hub,
		healthLogLine(checkNow.Add(-3*dayDur), "sessionstart", "injected 10 bytes"),
		healthLogLine(checkNow.Add(-2*dayDur), "sessionstart", hook.MutedPrefix+"codex marker"),
	)
	c, ok := mutesOf(t, in)
	want := "since " + checkNow.Add(-3*dayDur).Format("2006-01-02") + " Director stayed out of 1 start(s) or turn(s) (codex marker 1)" + mutesTail
	if !ok || c.detail != want {
		t.Fatalf("mutes = %+v ok=%v\nwant: %s", c, ok, want)
	}

	// More than 4 MiB of recent filler pushes the early lines out of the tail: the
	// muted line inside the cut is not counted, and the date is the first whole
	// line that was read.
	big := checkInputs(t)
	filler := healthLogLine(checkNow.Add(-2*dayDur), "posttooluse", strings.Repeat("x", 200))
	var lines []string
	lines = append(lines, healthLogLine(checkNow.Add(-6*dayDur), "sessionstart", hook.MutedPrefix+"subagent"))
	for n := 0; n < (mutesTailBytes/len(filler))+50; n++ {
		lines = append(lines, filler)
	}
	lines = append(lines, healthLogLine(checkNow.Add(-1*dayDur), "sessionstart", hook.MutedPrefix+"codex exec"))
	writeHealthLog(t, big.hub, lines...)
	c, ok = mutesOf(t, big)
	want = "since " + checkNow.Add(-2*dayDur).Format("2006-01-02") + " Director stayed out of 1 start(s) or turn(s) (codex exec 1)" + mutesTail
	if !ok || c.detail != want {
		t.Fatalf("big log: mutes = %+v ok=%v\nwant: %s", c, ok, want)
	}
}

// TestDoctorMutesCutOnARecordBoundary: when the 4 MiB cut lands exactly on a
// record boundary the first record of the tail is whole and counts; it is
// dropped only when the cut falls inside it.
func TestDoctorMutesCutOnARecordBoundary(t *testing.T) {
	const recLen = 256 // divides the tail size, so a log of N records can be cut exactly between two
	// A record of exactly recLen bytes: the padding goes in the session field, so
	// the detail (the reason) stays exact.
	record := func(at time.Time, event, detail string) string {
		fixed := len(fmt.Sprintf("%s\t%s\tok=true\tsession=\t%s\n", at.UTC().Format(time.RFC3339Nano), event, detail))
		if fixed > recLen {
			t.Fatal("record template longer than the fixed record length")
		}
		line := fmt.Sprintf("%s\t%s\tok=true\tsession=%s\t%s\n", at.UTC().Format(time.RFC3339Nano), event, strings.Repeat("s", recLen-fixed), detail)
		if len(line) != recLen {
			t.Fatalf("record is %d bytes, want %d", len(line), recLen)
		}
		return line
	}
	filler := record(checkNow.Add(-2*dayDur), "posttooluse", "")
	const outside = 10 // records before the cut
	build := func() []string {
		var lines []string
		for n := 0; n < outside-1; n++ {
			lines = append(lines, filler)
		}
		lines = append(lines, record(checkNow.Add(-6*dayDur), "sessionstart", hook.MutedPrefix+"codex exec")) // the record just before the cut
		lines = append(lines, record(checkNow.Add(-3*dayDur), "sessionstart", hook.MutedPrefix+"subagent"))   // the first record of the tail
		for n := 0; n < mutesTailBytes/recLen-1; n++ {
			lines = append(lines, filler)
		}
		return lines
	}

	aligned := checkInputs(t)
	writeHealthLog(t, aligned.hub, build()...)
	if info, err := os.Stat(hook.HealthLogPath(aligned.hub)); err != nil || info.Size()-mutesTailBytes != outside*recLen {
		t.Fatalf("setup: the cut must fall after exactly %d records (size %v, err %v)", outside, info.Size(), err)
	}
	c, ok := mutesOf(t, aligned)
	want := "since " + checkNow.Add(-3*dayDur).Format("2006-01-02") + " Director stayed out of 1 start(s) or turn(s) (subagent 1)" + mutesTail
	if !ok || c.detail != want {
		t.Fatalf("a cut on a record boundary must keep the first record of the tail: mutes = %+v ok=%v\nwant: %s", c, ok, want)
	}

	// One byte more at the END moves the cut one byte into that record: it is
	// partial and dropped, so the first whole record is a filler and nothing counts.
	shifted := checkInputs(t)
	writeHealthLog(t, shifted.hub, append(build(), "\n")...)
	if c, ok := mutesOf(t, shifted); ok {
		t.Errorf("a cut inside a record must drop the partial record: mutes = %+v", c)
	}
}

// TestDoctorMutesIgnoresRecordsFromTheFuture: a record dated after now is neither
// counted nor allowed to move "since" (the oldest line read) into the future, and
// a trailing partial record (the read is capped, and a record always ends with a
// newline) is dropped.
func TestDoctorMutesIgnoresRecordsFromTheFuture(t *testing.T) {
	in := checkInputs(t)
	writeHealthLog(t, in.hub,
		healthLogLine(checkNow.Add(-2*dayDur), "sessionstart", hook.MutedPrefix+"subagent"),
		healthLogLine(checkNow.Add(2*dayDur), "sessionstart", hook.MutedPrefix+"codex exec"), // dated after now: not counted
		healthLogLine(checkNow.Add(5*dayDur), "posttooluse", "noise"),
	)
	c, ok := mutesOf(t, in)
	want := "since " + checkNow.Add(-2*dayDur).Format("2006-01-02") + " Director stayed out of 1 start(s) or turn(s) (subagent 1)" + mutesTail
	if !ok || c.detail != want {
		t.Errorf("mutes = %+v ok=%v\nwant: %s", c, ok, want)
	}

	// Nothing but future-dated records: nothing to say, and no "since" in the future.
	future := checkInputs(t)
	writeHealthLog(t, future.hub, healthLogLine(checkNow.Add(3*dayDur), "sessionstart", hook.MutedPrefix+"subagent"))
	if c, ok := mutesOf(t, future); ok {
		t.Errorf("only future-dated records: mutes = %+v, want no line", c)
	}

	// A record cut short at the end of the log is not a record.
	partial := checkInputs(t)
	whole := healthLogLine(checkNow.Add(-dayDur), "sessionstart", hook.MutedPrefix+"subagent")
	cut := strings.TrimSuffix(healthLogLine(checkNow.Add(-dayDur/2), "sessionstart", hook.MutedPrefix+"codex exec"), "\n")
	writeHealthLog(t, partial.hub, whole, cut)
	c, ok = mutesOf(t, partial)
	if !ok || !strings.Contains(c.detail, "1 start(s) or turn(s) (subagent 1)") {
		t.Errorf("a trailing record with no newline must not count: %+v", c)
	}
}

// TestDoctorMutesReportsWhatItCannotRead: a health log that cannot be read is a
// warning, not a count of zero.
func TestDoctorMutesReportsWhatItCannotRead(t *testing.T) {
	skipUnixOnlyDoctor(t)
	skipWithoutPermissionBits(t)
	t.Run("health log", func(t *testing.T) {
		in := checkInputs(t)
		writeHealthLog(t, in.hub, healthLogLine(checkNow.Add(-dayDur), "sessionstart", hook.MutedPrefix+"subagent"))
		logPath := hook.HealthLogPath(in.hub)
		deny(t, logPath, 0o000, 0o644)
		c, ok := mutesOf(t, in)
		if !ok || c.level != levelWarn || !strings.HasPrefix(c.detail, "cannot read "+logPath+" (") || !strings.HasSuffix(c.detail, "): muted starts are not counted.") {
			t.Errorf("mutes = %+v ok=%v", c, ok)
		}
	})
}

// TestDoctorMutesAbsentWithoutAMutedStart: with no health log, or a log that
// holds no muted start, the mutes line is absent.
func TestDoctorMutesAbsentWithoutAMutedStart(t *testing.T) {
	in := checkInputs(t)
	if _, ok := mutesOf(t, in); ok {
		t.Fatal("no log: the line must be absent")
	}
	writeHealthLog(t, in.hub, healthLogLine(checkNow.Add(-dayDur), "sessionstart", "injected 10 bytes"))
	if _, ok := mutesOf(t, in); ok {
		t.Fatal("a log with no muted start: the line must be absent")
	}
}

// --- 7. the closing line ---

func TestDoctorClosingLinePointsAtBrief(t *testing.T) {
	var buf bytes.Buffer
	writeReport(&buf, doctorReport{healthy: true})
	out := buf.String()
	if !strings.Contains(out, "(For a repo's coordination state, run `director brief`.)") || strings.Contains(out, "director status") {
		t.Errorf("closing line:\n%s", out)
	}

	orig := installGOOS
	installGOOS = "windows"
	t.Cleanup(func() { installGOOS = orig })
	stdout, _ := captureStreams(t, func() { runDoctor(nil) })
	if strings.Contains(stdout, "status") || !strings.Contains(stdout, "The manual verbs (emit, render, brief, show, search, resolve) work natively") {
		t.Errorf("the native-Windows line must not list status:\n%s", stdout)
	}
}

// --- the verdict ---

const (
	verdictHooksFire = "✗ Director is NOT healthy: the hooks fire, but fix the ✗ items above."
	verdictNotFiring = "✗ Director is NOT healthy: coordination will not fire. Fix the ✗ items above."
)

// TestDoctorVerdictNamesWhatFailed: the unhealthy verdict says "coordination will
// not fire" only when the failing checks can stop the hooks. A binary that misreads
// schema-2 events (binaries) and a log from a newer director (newer schema) leave
// the hooks firing, so when they are the only failures the verdict says that;
// any other failing check among them keeps the old sentence. So does a report
// that carries the DIRECTOR_DISABLE warning: every hook does nothing then, and
// "the hooks fire" would contradict it.
func TestDoctorVerdictNamesWhatFailed(t *testing.T) {
	fail := func(titles ...string) doctorReport {
		rep := doctorReport{healthy: false}
		for _, title := range titles {
			rep.checks = append(rep.checks, check{title, levelFail, "x"})
		}
		return rep
	}
	disabled := func(rep doctorReport) doctorReport {
		rep.checks = append(rep.checks, check{disableCheckTitle, levelWarn, "x"})
		return rep
	}
	for _, tc := range []struct {
		name string
		rep  doctorReport
		want string
	}{
		{"binaries", fail("binaries"), verdictHooksFire},
		{"newer schema", fail("newer schema"), verdictHooksFire},
		{"both", fail("binaries", "newer schema"), verdictHooksFire},
		{"binaries and missing hooks", fail("binaries", "claude code hooks"), verdictNotFiring},
		{"newer schema and a hub that cannot be written", fail("newer schema", "hub"), verdictNotFiring},
		{"missing hooks", fail("claude code hooks"), verdictNotFiring},
		{"the binary check", fail("binary"), verdictNotFiring},
		{"unhealthy with no failing check recorded", doctorReport{healthy: false}, verdictNotFiring},
		{"binaries with DIRECTOR_DISABLE", disabled(fail("binaries")), verdictNotFiring},
		{"newer schema with DIRECTOR_DISABLE", disabled(fail("newer schema")), verdictNotFiring},
		{"both with DIRECTOR_DISABLE", disabled(fail("binaries", "newer schema")), verdictNotFiring},
	} {
		var buf bytes.Buffer
		writeReport(&buf, tc.rep)
		out := buf.String()
		other := verdictHooksFire
		if tc.want == verdictHooksFire {
			other = verdictNotFiring
		}
		if !strings.Contains(out, tc.want+"\n") || strings.Contains(out, other) {
			t.Errorf("%s: verdict\n%swant: %s", tc.name, out, tc.want)
		}
	}
}

// TestDoctorVerdictOnARealHub: through runDoctor on an installed fixture. A hub
// holding one schema-3 event with the wiring intact exits 1 with the verdict that
// says the hooks fire; the same hub with DIRECTOR_DISABLE set, or with a hook
// event dropped from settings.json (a failure that does stop a hook), keeps
// "coordination will not fire".
func TestDoctorVerdictOnARealHub(t *testing.T) {
	root, settings := doctorEnvFixture(t) // the hub is root
	writeRawLog(t, root, "widget", schemaEvent(idAgo(t, dayDur), 3, "ws"))

	var code int
	stdout, _ := captureStreams(t, func() { code = runDoctor(nil) })
	if code != 1 || !strings.Contains(stdout, "✗ newer schema: ") {
		t.Fatalf("a schema-3 event: exit %d, want 1 with the newer schema row\n%s", code, stdout)
	}
	if strings.Contains(stdout, "coordination will not fire") || !strings.Contains(stdout, verdictHooksFire+"\n") {
		t.Errorf("a schema-3 event with working wiring: the verdict must say the hooks fire\n%s", stdout)
	}

	// DIRECTOR_DISABLE switches the hooks off, so the schema-3 failure alone no
	// longer leaves them firing: the verdict is the coordination one, beside the
	// warning that says why.
	t.Setenv("DIRECTOR_DISABLE", "1")
	stdout, _ = captureStreams(t, func() { code = runDoctor(nil) })
	if code != 1 || !strings.Contains(stdout, "✗ newer schema: ") || !strings.Contains(stdout, "⚠ "+disableCheckTitle+": ") {
		t.Fatalf("a schema-3 event with DIRECTOR_DISABLE: exit %d, want 1 with the newer schema and hooks disabled rows\n%s", code, stdout)
	}
	if !strings.Contains(stdout, verdictNotFiring+"\n") || strings.Contains(stdout, verdictHooksFire) {
		t.Errorf("a schema-3 event with DIRECTOR_DISABLE: the verdict must not say the hooks fire\n%s", stdout)
	}
	t.Setenv("DIRECTOR_DISABLE", "")

	dropHookEvent(t, settings, "Stop")
	stdout, _ = captureStreams(t, func() { code = runDoctor(nil) })
	if code != 1 || !strings.Contains(stdout, verdictNotFiring+"\n") || strings.Contains(stdout, verdictHooksFire) {
		t.Errorf("a missing hook next to the schema-3 event: exit %d, want 1 and the coordination verdict\n%s", code, stdout)
	}

	// Without the schema-3 event, a missing hook alone.
	if err := os.RemoveAll(filepath.Join(root, "projects")); err != nil {
		t.Fatal(err)
	}
	stdout, _ = captureStreams(t, func() { code = runDoctor(nil) })
	if code != 1 || !strings.Contains(stdout, verdictNotFiring+"\n") || strings.Contains(stdout, "newer schema") {
		t.Errorf("a missing hook alone: exit %d, want 1 and the coordination verdict\n%s", code, stdout)
	}
}

// --- ordering ---

// TestDoctorNewChecksSitBeforeTheHubCheck: §4.8 appends the checks before hubCheck,
// after the sandbox check.
func TestDoctorNewChecksSitBeforeTheHubCheck(t *testing.T) {
	in := installedFixture(t)
	in.now = func() time.Time { return checkNow }
	in.directorVersion = func(string) string { return "director dev\n" }
	writeRawLog(t, in.hub, "widget", schemaEvent(idAgo(t, dayDur), 3, "ws"))
	writeHealthLog(t, in.hub, healthLogLine(checkNow.Add(-dayDur), "sessionstart", hook.MutedPrefix+"subagent"))
	var titles []string
	for _, c := range diagnose(in).checks {
		titles = append(titles, c.title)
	}
	want := []string{"sandbox write access", "binaries", "newer schema", "mutes", "hub"}
	if got := titles[len(titles)-len(want):]; fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("trailing checks = %v, want %v", got, want)
	}
}

// TestDoctorReportKeepsEachCheckOnOneLine: a check can name a folder of the hub,
// which can be synced from elsewhere, and must not forge another check's line.
func TestDoctorReportKeepsEachCheckOnOneLine(t *testing.T) {
	var out strings.Builder
	writeReport(&out, doctorReport{checks: logReadChecks([]projectSchema{{key: "evil\n✓ hub: fine\x1b[31m", badLines: 1, firstBad: 1}})})
	first, _, _ := strings.Cut(out.String(), "\n")
	if !strings.HasPrefix(first, "⚠ log lines: evil ✓ hub: fine [31m has 1 line(s)") || strings.Contains(out.String(), "\x1b") {
		t.Errorf("report = %q", out.String())
	}
}
