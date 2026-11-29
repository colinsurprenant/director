package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/colinsurprenant/director/internal/event"
	"github.com/colinsurprenant/director/internal/hook"
	"github.com/colinsurprenant/director/internal/install"
)

// doctornonregular_test.go covers how doctor reads: nothing it reads is opened
// before it is known to be a regular file (a FIFO would block the open forever),
// and what it reads of the plugin is bounded. A test that would hang on a
// regression runs its check behind withinTimeout, so the regression fails it.

// withinTimeout runs fn and fails the test, instead of hanging it, if fn has not
// returned in five seconds.
func withinTimeout(t *testing.T, what string, fn func()) {
	t.Helper()
	done := make(chan struct{})
	go func() {
		defer close(done)
		fn()
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatalf("%s did not return: it is blocked opening a file that is not a regular file", what)
	}
}

// TestDoctorRefusesAFIFOWhereItReads: a named pipe where doctor expects a file it
// reads (the hook health log, a project's log, an installed copy, the OpenCode
// plugin) is a warn row naming the path, not a hang in open(2).
func TestDoctorRefusesAFIFOWhereItReads(t *testing.T) {
	skipUnixOnlyDoctor(t)

	t.Run("health log", func(t *testing.T) {
		in := checkInputs(t)
		logPath := hook.HealthLogPath(in.hub)
		if err := os.MkdirAll(filepath.Dir(logPath), 0o755); err != nil {
			t.Fatal(err)
		}
		makeFIFO(t, logPath)
		var c check
		var ok bool
		withinTimeout(t, "the mutes check", func() { c, ok = mutesOf(t, in) })
		if !ok || c.level != levelWarn || !strings.HasPrefix(c.detail, "cannot read "+logPath+" (") || !strings.Contains(c.detail, logPath+" is not a regular file (p") {
			t.Errorf("mutes = %+v ok=%v, want a warning that names %s and says it is not a regular file", c, ok, logPath)
		}
	})

	t.Run("project log", func(t *testing.T) {
		in := checkInputs(t)
		logPath := event.NewStore(in.hub, "widget").Path()
		if err := os.MkdirAll(filepath.Dir(logPath), 0o755); err != nil {
			t.Fatal(err)
		}
		makeFIFO(t, logPath)
		var checks []check
		withinTimeout(t, "the schema scan", func() { checks = deepChecks(in) })
		got := titled(checks, "log lines")
		if len(got) != 1 || got[0].level != levelWarn || !strings.HasPrefix(got[0].detail, "cannot read the log of widget (") ||
			!strings.Contains(got[0].detail, logPath+" is not a regular file (p") {
			t.Errorf("log lines = %+v, want one warning that names %s and says it is not a regular file", got, logPath)
		}
	})

	t.Run("installed copy", func(t *testing.T) {
		in, _ := installAllInto(t)
		cmds, err := install.CommandFiles(in.commandsDir)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.Remove(cmds[0].Path); err != nil {
			t.Fatal(err)
		}
		makeFIFO(t, cmds[0].Path)
		var got []check
		withinTimeout(t, "the copies check", func() { got = titled(deepChecks(in), "copies") })
		if len(got) != 1 || got[0].level != levelWarn || !strings.HasPrefix(got[0].detail, cmds[0].Path+" is not a regular file (p") {
			t.Errorf("copies = %+v, want one warning that names %s and says it is not a regular file", got, cmds[0].Path)
		}
	})

	t.Run("plugin", func(t *testing.T) {
		in, _ := installAllInto(t)
		if err := os.Remove(in.opencodePlugin); err != nil {
			t.Fatal(err)
		}
		makeFIFO(t, in.opencodePlugin)
		var rep doctorReport
		withinTimeout(t, "doctor", func() { rep = diagnose(in) })
		oc := titled(rep.checks, "opencode hooks")
		if len(oc) != 1 || oc[0].level != levelWarn || !strings.HasPrefix(oc[0].detail, "cannot read "+in.opencodePlugin+" (") || !strings.Contains(oc[0].detail, in.opencodePlugin+" is not a regular file (p") {
			t.Errorf("opencode hooks = %+v, want a warning that names %s and says it is not a regular file", oc, in.opencodePlugin)
		}
		// The copies check leaves the path to the opencode hooks row, so it is
		// reported once.
		if copies := titled(rep.checks, "copies"); len(copies) != 0 {
			t.Errorf("copies = %+v, want nothing: the opencode hooks row already reports the path", copies)
		}
	})
}

// TestRefuseNonRegular: a regular file, nothing at the path and a path that cannot
// be statted are not refused (the open that follows says what is wrong); a
// directory, and a symlink to one, are.
func TestRefuseNonRegular(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "f")
	if err := os.WriteFile(file, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := refuseNonRegular(file); err != nil {
		t.Errorf("a regular file: %v", err)
	}
	if err := refuseNonRegular(filepath.Join(dir, "missing")); err != nil {
		t.Errorf("nothing at the path: %v", err)
	}
	err := refuseNonRegular(dir)
	if err == nil || !strings.HasPrefix(err.Error(), dir+" is not a regular file (") {
		t.Errorf("a directory: %v, want a refusal naming it", err)
	}
	if got, err := readAtMost(dir, 10); got != nil || err == nil {
		t.Errorf("readAtMost on a directory = %q, %v, want a refusal", got, err)
	}
}

// TestDoctorReadsThePluginThroughTheBound: doctor's OpenCode check reads the first
// maxPluginBytes of the plugin, once, the way the copies check and the presence
// test do, and not the whole file. A managed plugin whose baked fallback path lies
// past the bound therefore does not show it: the same text with the path near the
// top passes. (Reading the whole file, as os.ReadFile did, finds the path in both.)
func TestDoctorReadsThePluginThroughTheBound(t *testing.T) {
	skipUnixOnlyDoctor(t)
	in, pluginPath := opencodeFixture(t, "")
	in.directorBin, in.directorBinFromSettings = "", false
	in.lookDirector = func() (string, bool) { return "", false } // only the baked path can make the plugin resolve
	lit := `"` + in.binPath + `"`

	managed := "// Director OpenCode plugin (_managedBy: director — do not edit).\n"
	near := managed + "const fallback = " + lit + "\n" + strings.Repeat("// padding\n", 3<<17) // over the bound after it
	far := managed + strings.Repeat("// padding\n", 3<<17) + "const fallback = " + lit + "\n"
	if len(near) <= 1<<20 || strings.Index(far, lit) <= 1<<20 {
		t.Fatalf("setup: near is %d bytes, the path in far is at %d", len(near), strings.Index(far, lit))
	}
	if err := os.MkdirAll(filepath.Dir(in.binPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("/bin/sh", in.binPath); err != nil && !os.IsExist(err) {
		t.Fatal(err)
	}

	if err := os.WriteFile(pluginPath, []byte(near), 0o644); err != nil {
		t.Fatal(err)
	}
	c, ok, _ := opencodeHooksCheck(in)
	if !ok || c.level != levelOK {
		t.Fatalf("a plugin with the baked path inside the bound: %+v, want ok", c)
	}

	if err := os.WriteFile(pluginPath, []byte(far), 0o644); err != nil {
		t.Fatal(err)
	}
	c, ok, _ = opencodeHooksCheck(in)
	if !ok || c.level != levelFail || !strings.Contains(c.detail, "bakes a fallback path that is not the current") {
		t.Errorf("a plugin with the baked path past the bound: %+v, want the check to have read only the bound and found no baked path", c)
	}
}

// TestDoctorLateWritesAreJudgedAgainstTheLowestSchema2IdWhereverItIs: the summary
// is built as the log is read, but a schema-1 write is late only relative to the
// lowest schema-2 id, which a later line can lower. A log whose lowest schema-2
// event comes last must give the same answer as one that lists it first.
func TestDoctorLateWritesAreJudgedAgainstTheLowestSchema2IdWhereverItIs(t *testing.T) {
	early := idAgo(t, 9*dayDur)   // schema 1
	middle := idAgo(t, 6*dayDur)  // schema 2, the lowest one that comes first
	late := idAgo(t, 3*dayDur)    // schema 1
	lowest := idAgo(t, 12*dayDur) // schema 2, below everything above
	evs := func(ids ...string) []event.Event {
		var out []event.Event
		for _, i := range ids {
			v := event.SchemaV1
			if i == middle || i == lowest {
				v = event.SchemaV2
			}
			out = append(out, schemaEvent(i, v, "ws"))
		}
		return out
	}
	for name, order := range map[string][]string{
		"lowest first":         {lowest, early, middle, late},
		"lowest last":          {early, middle, late, lowest},
		"lowest in the middle": {early, lowest, late, middle},
	} {
		t.Run(name, func(t *testing.T) {
			in := checkInputs(t)
			writeRawLog(t, in.hub, "widget", evs(order...)...)
			scan := scanHubSchemas(in.hub, checkNow)
			if len(scan) != 1 || strings.Join(scan[0].lateV1, ",") != early+","+late {
				t.Errorf("late writes = %v, want %s and %s, both above the lowest schema-2 id %s", scan[0].lateV1, early, late, lowest)
			}
			if got := summarizeSchemas("widget", evs(order...), checkNow); strings.Join(got.lateV1, ",") != early+","+late {
				t.Errorf("summarizeSchemas disagrees: %v", got.lateV1)
			}
		})
	}
}
