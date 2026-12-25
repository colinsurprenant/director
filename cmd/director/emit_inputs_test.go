package main

import (
	"flag"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/colinsurprenant/director/internal/event"
)

// emit_inputs_test.go covers the input checks of the write path and the read
// verbs that take a --project or --workstream: a flag value that is itself a
// flag, an oversize body on stdin, and which misuse exits 2 and which fault
// exits 1.

// emitStringFlags are the flags of `emit`; each takes a value.
var emitStringFlags = []string{"type", "area", "risk", "refs", "conclude", "workstream"}

// notFlagValues are the values every string flag refuses besides its command's
// own flags: the bare dashes and the help spellings.
var notFlagValues = []string{"-", "--", "-h", "-help", "--help"}

// emitArgsWith builds an emit command line that gives flag f the value v and
// then a body. --type is given too unless it is the flag under test.
func emitArgsWith(f, v string) []string {
	if f == "type" {
		return []string{"--type", v, "a body"}
	}
	return []string{"--type", "note", "--" + f, v, "a body"}
}

// TestEmitRefusesAFlagValueThatIsAFlag: `--workstream $W --refs P -` with W empty
// and unquoted hands "--refs" to --workstream as its value, swallows the rest as
// a body and never reads stdin, which would write a root handoff on a
// workstream named "--refs" with exit 0. A string flag whose value is one of
// the command's own flags, or a bare dash or a help spelling, is refused with
// exit 2, and the message names the flag whose value is missing.
func TestEmitRefusesAFlagValueThatIsAFlag(t *testing.T) {
	emitRepo(t)
	pos, _ := emitCapture(t, "--type", "handoff", "--area", "x", "the position")

	t.Run("the reproduced shape writes nothing and leaves stdin unread", func(t *testing.T) {
		orig := os.Stdin
		t.Cleanup(func() { os.Stdin = orig })
		r, w := mustPipe(t)
		if _, err := w.WriteString("a body that must not be read\n"); err != nil {
			t.Fatal(err)
		}
		w.Close()
		os.Stdin = r

		code, stderr := emitRefused(t, "--type", "handoff", "--workstream", "--refs", pos, "-")
		if code != 2 {
			t.Errorf("exit = %d, want 2", code)
		}
		if !strings.HasPrefix(stderr, "emit: --workstream is missing its value") || !strings.Contains(stderr, `"--refs"`) || strings.Count(stderr, "\n") != 1 {
			t.Errorf("stderr = %q, want one line naming --workstream and the value found", stderr)
		}
		rest, err := io.ReadAll(r)
		if err != nil || string(rest) != "a body that must not be read\n" {
			t.Errorf("stdin after the refusal = %q (%v), want it untouched", rest, err)
		}
	})

	// `resolve` and `promote` take --to and emit does not: stored as the body
	// "- --to x", it would replace the text on stdin.
	t.Run("a flag emit does not have, after the stdin dash", func(t *testing.T) {
		for _, tc := range []struct {
			args []string
			flag string
		}{
			{[]string{"-", "--to", "x"}, "--to"},
			{[]string{"-", "--to=x"}, "--to"},
			{[]string{"-", "-to", "x"}, "-to"},
			{[]string{"-", "--work_stream", "x"}, "--work_stream"},
			{[]string{"-", "--work.stream=x"}, "--work.stream"},
		} {
			code, stderr := emitRefused(t, append([]string{"--type", "note"}, tc.args...)...)
			if want := "emit: " + tc.flag + " after the stdin `-` is not a flag of emit; nothing was written\n"; code != 2 || stderr != want {
				t.Errorf("emit %q: exit %d stderr %q, want exit 2 and %q", tc.args, code, stderr, want)
			}
		}
		// Text that only begins with a dash is a body.
		for _, text := range []string{"a list item", "- a nested item", "-5 degrees = cold"} {
			id, _ := emitCapture(t, "--type", "note", "-", text)
			for _, e := range readLog(t) {
				if e.ID == id && e.Body != "- "+text {
					t.Errorf("stored body %q, want %q", e.Body, "- "+text)
				}
			}
		}
	})

	// Whatever put the words there, storing them would drop the text on stdin.
	t.Run("words before the stdin dash", func(t *testing.T) {
		for _, args := range [][]string{
			{"--area", "--to", "alice", "-"},
			{"--workstream", "--to", "alice", "-"},
			{"--area", "--bogus", "alice", "-"},
			{"some", "words", "-"},
			{"-", "-"},
		} {
			r, w := mustPipe(t)
			if _, err := w.WriteString("the real body\n"); err != nil {
				t.Fatal(err)
			}
			w.Close()
			orig := os.Stdin
			os.Stdin = r
			code, stderr := emitRefused(t, append([]string{"--type", "note"}, args...)...)
			os.Stdin = orig
			rest, err := io.ReadAll(r)
			if code != 2 || !strings.Contains(stderr, "stands before the stdin `-`") || strings.Count(stderr, "\n") != 1 {
				t.Errorf("emit %q: exit %d stderr %q, want exit 2 and one line", args, code, stderr)
			}
			if err != nil || string(rest) != "the real body\n" {
				t.Errorf("emit %q: stdin after the refusal = %q (%v), want it untouched", args, rest, err)
			}
		}
		// A dash inside a positional body is text.
		id, _ := emitCapture(t, "--type", "note", "one", "-", "two")
		for _, e := range readLog(t) {
			if e.ID == id && e.Body != "one - two" {
				t.Errorf("stored body %q, want the dash kept", e.Body)
			}
		}
	})

	t.Run("every string flag refuses every flag of emit and every bare value", func(t *testing.T) {
		var values []string
		for _, f := range emitStringFlags {
			values = append(values, "--"+f, "-"+f, "--"+f+"=x")
		}
		values = append(values, notFlagValues...)
		for _, f := range emitStringFlags {
			for _, v := range values {
				code, stderr := emitRefused(t, emitArgsWith(f, v)...)
				if code != 2 {
					t.Errorf("--%s %q: exit = %d, want 2", f, v, code)
				}
				want := "emit: --" + f + " is missing its value"
				if !strings.HasPrefix(stderr, want) || strings.Count(stderr, "\n") != 1 {
					t.Errorf("--%s %q: stderr = %q, want one line starting %q", f, v, stderr, want)
				}
			}
		}
	})

	t.Run("a leading dash that is not a flag stays a value", func(t *testing.T) {
		// A repository whose name holds no letter or digit derives a checkout
		// default that begins with a dash, and the remedy lines tell the user to
		// pass that name as --workstream.
		for _, name := range []string{"--abc12345", "-abc12345", "-x-1.2_3"} {
			id, _ := emitCapture(t, "--type", "note", "--area", "x", "--workstream", name, "a note on "+name)
			var got string
			for _, e := range readLog(t) {
				if e.ID == id {
					got = e.Workstream
				}
			}
			if got != name {
				t.Errorf("--workstream %q stored the event on %q", name, got)
			}
		}
		id, _ := emitCapture(t, "--type", "note", "--area", "-x", "a note with a dashed tag")
		for _, e := range readLog(t) {
			if e.ID == id && e.Area != "-x" {
				t.Errorf("stored area %q, want the dashed value kept", e.Area)
			}
		}
	})
}

// TestOpenItemsRefusesAFlagValueThatIsAFlag: `open-items --workstream $W --all`
// with W empty and unquoted made "--all" the workstream name and listed nothing
// under exit 0; --closeout was the same.
func TestOpenItemsRefusesAFlagValueThatIsAFlag(t *testing.T) {
	r := newRORepo(t)
	r.seed(t, roOpen(roID(t, 1), r.ws.ID, "an item on the default"))

	type flagCase struct {
		flag string
		args []string
	}
	var cases []flagCase
	for _, f := range []string{"workstream", "closeout"} {
		for _, v := range append([]string{"--all", "--workstream", "--closeout", "-all", "--all=true"}, notFlagValues...) {
			cases = append(cases, flagCase{f, []string{"--" + f, v}})
		}
	}
	// With a value after the shifted flag, as `--closeout $WS --workstream x`: the
	// refusal names the flag that lost its value, not the usage error that came
	// from the stray positional.
	cases = append(cases, flagCase{"closeout", []string{"--closeout", "--workstream", "x"}})

	for _, c := range cases {
		out, errOut, code := runCLI(t, append([]string{"open-items"}, c.args...)...)
		want := "open-items: --" + c.flag + " is missing its value"
		if code != 2 || out != "" || !strings.HasPrefix(errOut, want) || strings.Count(errOut, "\n") != 1 {
			t.Errorf("open-items %v: exit %d stdout %q stderr %q, want exit 2, no stdout, one line starting %q", c.args, code, out, errOut, want)
		}
	}

	// A workstream name that begins with a dash and is not a flag is a name.
	if out, errOut, code := runCLI(t, "open-items", "--workstream", "--abc12345"); code != 0 || out != "(none)\n" || errOut != "" {
		t.Errorf("--workstream --abc12345: exit %d stdout %q stderr %q, want a literal name listing (none)", code, out, errOut)
	}
}

// TestRenderAndShowRefuseAProjectThatIsAFlag: `render --project "$K" --verify` with
// K empty and unquoted took "--verify" as the project and wrote a manifest file
// named after it; show took the next flag the same way.
func TestRenderAndShowRefuseAProjectThatIsAFlag(t *testing.T) {
	hub := t.TempDir()
	t.Setenv("DIRECTOR_HUB", hub)
	target := mintID(t)

	renderValues := append([]string{"--verify", "--json", "-verify", "--project", "--json=true"}, notFlagValues...)
	for _, v := range renderValues {
		var code int
		stdout, stderr := captureStreams(t, func() { code = runRender([]string{"--project", v, "--verify"}) })
		want := "render: --project is missing its value"
		if code != 2 || stdout != "" || !strings.HasPrefix(stderr, want) || strings.Count(stderr, "\n") != 1 {
			t.Errorf("render --project %q: exit %d stdout %q stderr %q, want exit 2, no stdout, one line starting %q", v, code, stdout, stderr, want)
		}
	}
	showValues := append([]string{"--json", "-json", "--project", "--json=true"}, notFlagValues...)
	for _, v := range showValues {
		var code int
		stdout, stderr := captureStreams(t, func() { code = runShow([]string{"--project", v, target}) })
		want := "show: --project is missing its value"
		if code != 2 || stdout != "" || !strings.HasPrefix(stderr, want) || strings.Count(stderr, "\n") != 1 {
			t.Errorf("show --project %q: exit %d stdout %q stderr %q, want exit 2, no stdout, one line starting %q", v, code, stdout, stderr, want)
		}
	}
	for _, v := range append([]string{"--project", "-project"}, notFlagValues...) {
		var code int
		stdout, stderr := captureStreams(t, func() { code = runBrief([]string{"--project", v}) })
		want := "brief: --project is missing its value"
		if code != 2 || stdout != "" || !strings.HasPrefix(stderr, want) || strings.Count(stderr, "\n") != 1 {
			t.Errorf("brief --project %q: exit %d stdout %q stderr %q, want exit 2, no stdout, one line starting %q", v, code, stdout, stderr, want)
		}
	}
	// The reproduced shape wrote health/render-manifest.--verify.json.
	if left, _ := filepath.Glob(filepath.Join(hub, "health", "*")); len(left) != 0 {
		t.Errorf("a refused render left files in the hub: %v", left)
	}
	if left, _ := filepath.Glob(filepath.Join(hub, "projects", "*")); len(left) != 0 {
		t.Errorf("a refused render or show created projects: %v", left)
	}
}

// emitWithStdin runs one emit whose stdin is input, and returns its exit code and
// streams. The writer goroutine ends when input is consumed or the reader closes.
func emitWithStdin(t *testing.T, input string, args ...string) (code int, stdout, stderr string) {
	t.Helper()
	orig := os.Stdin
	r, w := mustPipe(t)
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer w.Close()
		_, _ = w.WriteString(input)
	}()
	os.Stdin = r
	defer func() { os.Stdin = orig }()
	stdout, stderr = captureStreams(t, func() { code = runEmit(args) })
	r.Close()
	<-done
	return code, stdout, stderr
}

// lastBody is the body of the newest event of the current project's log.
func lastBody(t *testing.T) string {
	t.Helper()
	events := readLog(t)
	if len(events) == 0 {
		t.Fatal("the log is empty")
	}
	return events[len(events)-1].Body
}

// TestEmitStdinBodyIsNeverCut: the cap is judged on the whole body. The read used
// to stop one byte past the cap and trim before judging, so a body over the cap
// that began with whitespace, or had whitespace at the cap boundary, was cut to
// the cap and stored with exit 0, and a cut inside a multibyte character stored a
// replacement character.
func TestEmitStdinBodyIsNeverCut(t *testing.T) {
	const bodyCap = event.MaxBodyBytes
	args := []string{"--type", "note", "--area", "x", "-"}
	ws := func(n int) string { return strings.Repeat(" ", n) }

	refused := map[string]string{
		"leading space and an oversize body":                 " " + strings.Repeat("x", bodyCap+10),
		"a body at the cap, a newline and more text":         strings.Repeat("y", bodyCap) + "\nand more text after it",
		"a multibyte character across the cap boundary":      "\n" + strings.Repeat("a", bodyCap-1) + "€",
		"a multibyte character after the cap boundary":       " " + strings.Repeat("a", bodyCap-2) + "€€",
		"a body at the cap and more whitespace than allowed": strings.Repeat("y", bodyCap) + ws(4097),
		"only whitespace past the limit":                     ws(bodyCap + 4097),
	}
	for name, input := range refused {
		t.Run("refused: "+name, func(t *testing.T) {
			emitRepo(t)
			before := projectLog(t)
			code, stdout, stderr := emitWithStdin(t, input, args...)
			if code != 2 || stdout != "" || !strings.Contains(stderr, "emit: stdin") || !strings.Contains(stderr, "exceeds") {
				t.Errorf("exit = %d, stdout = %q, stderr = %q; want 2, no ULID and the size error", code, stdout, stderr)
			}
			if after := projectLog(t); string(after) != string(before) {
				t.Errorf("a refused body wrote to the log (%d bytes before, %d after)", len(before), len(after))
			}
		})
	}

	accepted := map[string]string{
		"a body at the cap and a trailing newline":                 strings.Repeat("y", bodyCap) + "\n",
		"leading and trailing whitespace around a body at the cap": "\n  " + strings.Repeat("y", bodyCap) + ws(100) + "\n",
		"a body at the cap and the most whitespace allowed":        strings.Repeat("y", bodyCap) + ws(4096),
	}
	for name, input := range accepted {
		t.Run("accepted: "+name, func(t *testing.T) {
			emitRepo(t)
			code, stdout, stderr := emitWithStdin(t, input, args...)
			if code != 0 || strings.Count(stdout, "\n") != 1 {
				t.Fatalf("exit = %d, stdout = %q, stderr = %q; want 0 and one ULID", code, stdout, stderr)
			}
			if got := lastBody(t); got != strings.TrimSpace(input) || len(got) != bodyCap {
				t.Errorf("stored a body of %d bytes, want the whole %d-byte body", len(got), bodyCap)
			}
		})
	}
}

// TestEmitMisuseExitsTwoWithOnePrefix: an unknown --type, a --risk on a note or a
// handoff, a bad --risk value and an oversize positional body are misuse, as the
// same oversize body on stdin is: exit 2, one `emit:` prefix, and the message
// itself with no second prefix before it.
func TestEmitMisuseExitsTwoWithOnePrefix(t *testing.T) {
	emitRepo(t)
	oversize := strings.Repeat("z", event.MaxBodyBytes+1)
	for name, tc := range map[string]struct {
		args []string
		want string
	}{
		"an unknown type":             {[]string{"--type", "bogus", "--area", "x", "a body"}, `emit: event: unknown type "bogus"`},
		"a risk on a note":            {[]string{"--type", "note", "--area", "x", "--risk", "low", "a body"}, `emit: event: risk not allowed on type "note"`},
		"a risk on a handoff":         {[]string{"--type", "handoff", "--area", "x", "--risk", "low", "a body"}, `emit: event: risk not allowed on type "handoff"`},
		"a bad risk value":            {[]string{"--type", "decision", "--area", "x", "--risk", "maybe", "a body"}, `emit: event: invalid risk "maybe"`},
		"an oversize positional body": {[]string{"--type", "note", "--area", "x", oversize}, "emit: event: body is 65537 bytes, exceeds the 65536-byte cap"},
	} {
		t.Run(name, func(t *testing.T) {
			code, stderr := emitRefused(t, tc.args...)
			if code != 2 {
				t.Errorf("exit = %d, want 2\nstderr: %s", code, stderr)
			}
			if lines := stderrLines(stderr); len(lines) != 1 || lines[0] != tc.want || strings.Count(stderr, "emit:") != 1 {
				t.Errorf("stderr = %q, want exactly %q", stderr, tc.want)
			}
		})
	}
}

// TestEmitAppendFailureExitsOneWithOnePrefix: a fault of the system (the log
// cannot be written) is not misuse: it exits 1, with one `emit:` prefix. The hub's
// projects directory is made a regular file, so creating the project directory
// fails for every user on every platform, and a note without refs reads nothing
// first.
func TestEmitAppendFailureExitsOneWithOnePrefix(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the hub layout this case breaks is the same, but the path error text differs")
	}
	emitRepo(t)
	hub, _, err := resolveContext()
	if err != nil {
		t.Fatalf("resolveContext: %v", err)
	}
	if err := os.WriteFile(filepath.Join(hub, "projects"), []byte("not a directory\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	var code int
	stdout, stderr := captureStreams(t, func() {
		code = runEmit([]string{"--type", "note", "--area", "x", "a note that cannot be written"})
	})
	if code != 1 || stdout != "" {
		t.Fatalf("exit = %d, stdout = %q; want 1 and no ULID\nstderr: %s", code, stdout, stderr)
	}
	if lines := stderrLines(stderr); len(lines) != 1 || !strings.HasPrefix(lines[0], "emit: store: create project dir ") || strings.Count(stderr, "emit:") != 1 {
		t.Errorf("stderr = %q, want one line, `emit: store: create project dir ...`, one prefix", stderr)
	}
}

// TestFlagAsValueChecksEveryOccurrence: fs.Visit sees only the last value a flag
// was given, so `emit --area --risk --area api body` took "--risk" as the first
// --area's value, kept "api", and appended with exit 0; `render --project --json
// --project widget` wrote a manifest. Every value is checked, in command-line
// order, and the walk stops where flag parsing does.
func TestFlagAsValueChecksEveryOccurrence(t *testing.T) {
	t.Run("emit", func(t *testing.T) {
		emitRepo(t)
		for _, args := range [][]string{
			{"--type", "note", "--area", "--risk", "--area", "api", "a body"},
			{"--type", "note", "--area", "a", "--area", "-", "--area", "b", "a body"},
			{"--type", "note", "--area=--risk", "a body"},
			{"--type", "note", "--area=--", "a body"},
			{"--type", "note", "--area", "--", "a body"},
			{"--type", "note", "--risk", "x", "--area", "--help", "--risk", "y", "a body"},
		} {
			code, stderr := emitRefused(t, args...)
			if code != 2 || !strings.HasPrefix(stderr, "emit: --area is missing its value") || strings.Count(stderr, "\n") != 1 {
				t.Errorf("emit %q: exit %d stderr %q, want exit 2 and one line starting `emit: --area is missing its value`", args, code, stderr)
			}
		}
		// A flag repeated with ordinary values is not refused: the stdlib keeps the last.
		id, _ := emitCapture(t, "--type", "note", "--area", "a", "--area", "b", "a body")
		for _, e := range readLog(t) {
			if e.ID == id && e.Area != "b" {
				t.Errorf("--area a --area b stored area %q, want the last, b", e.Area)
			}
		}
	})

	t.Run("render, show and brief", func(t *testing.T) {
		hub := t.TempDir()
		t.Setenv("DIRECTOR_HUB", hub)
		target := mintID(t)
		for _, tc := range []struct {
			verb string
			run  func(args []string) int
			args []string
		}{
			{"render", runRender, []string{"--project", "--json", "--project", "widget"}},
			{"render", runRender, []string{"--project", "--verify", "--project", "widget", "--json"}},
			{"show", runShow, []string{"--project", "--json", "--project", "widget", target}},
			{"brief", runBrief, []string{"--project", "--project", "widget"}},
		} {
			var code int
			stdout, stderr := captureStreams(t, func() { code = tc.run(tc.args) })
			want := tc.verb + ": --project is missing its value"
			if code != 2 || stdout != "" || !strings.HasPrefix(stderr, want) || strings.Count(stderr, "\n") != 1 {
				t.Errorf("%s %q: exit %d stdout %q stderr %q, want exit 2, no stdout, one line starting %q", tc.verb, tc.args, code, stdout, stderr, want)
			}
		}
		if left, _ := filepath.Glob(filepath.Join(hub, "health", "*")); len(left) != 0 {
			t.Errorf("a refused render left files in the hub: %v", left)
		}
		if left, _ := filepath.Glob(filepath.Join(hub, "projects", "*")); len(left) != 0 {
			t.Errorf("a refused render, show or brief created projects: %v", left)
		}
	})

	t.Run("open-items", func(t *testing.T) {
		r := newRORepo(t)
		r.seed(t, roOpen(roID(t, 1), r.ws.ID, "an item on the default"))
		out, errOut, code := runCLI(t, "open-items", "--closeout", "--workstream", "--closeout", "x")
		want := "open-items: --closeout is missing its value"
		if code != 2 || out != "" || !strings.HasPrefix(errOut, want) || strings.Count(errOut, "\n") != 1 {
			t.Errorf("open-items --closeout --workstream --closeout x: exit %d stdout %q stderr %q, want exit 2, no stdout, one line starting %q", code, out, errOut, want)
		}
	})

	t.Run("the walk", func(t *testing.T) {
		newFS := func() *flag.FlagSet {
			fs := flag.NewFlagSet("t", flag.ContinueOnError)
			fs.String("a", "", "")
			fs.String("b", "", "")
			fs.Bool("v", false, "")
			return fs
		}
		for _, tc := range []struct {
			name string
			args []string
			bad  string // the flag named in the error, "" for none
		}{
			{"empty", nil, ""},
			{"one occurrence", []string{"--a", "x"}, ""},
			{"repeated with ordinary values", []string{"--a", "x", "--a", "y"}, ""},
			{"an earlier value is a flag", []string{"--a", "--b", "--a", "y"}, "a"},
			{"the last value is a flag", []string{"--a", "x", "--a", "--b"}, "a"},
			{"single dashes", []string{"-a", "-b", "-a", "y"}, "a"},
			{"name=value with a flag value", []string{"--a=--b"}, "a"},
			{"name=value with a dash", []string{"--a=-"}, "a"},
			{"name=value with a terminator", []string{"--a=--"}, "a"},
			{"name=value with an ordinary dashed value", []string{"--a=-x", "--b=--zzz"}, ""},
			{"the terminator as a value", []string{"--a", "--", "body"}, "a"},
			{"a bare dash as a value", []string{"--a", "-"}, "a"},
			{"a help spelling as a value", []string{"--a", "-h", "--b", "x"}, "a"},
			{"an empty value", []string{"--a", "", "--b="}, ""},
			{"a bool flag takes one token", []string{"--v", "--a", "x"}, ""},
			{"a bool flag with =value takes one token", []string{"--v=false", "--a", "--b"}, "a"},
			{"a bool flag does not shield the next flag", []string{"--v", "--a", "--b", "y"}, "a"},
			{"the walk ends at the first positional", []string{"--a", "x", "body", "--a", "--b"}, ""},
			{"the walk ends at a lone dash", []string{"--a", "x", "-", "--a", "--b"}, ""},
			{"the walk ends at the terminator", []string{"--a", "x", "--", "--a", "--b"}, ""},
			{"the second flag is the offender", []string{"--b", "ok", "--a", "--b"}, "a"},
		} {
			err := flagAsValue(newFS(), tc.args)
			switch {
			case tc.bad == "" && err != nil:
				t.Errorf("%s: %q refused: %v", tc.name, tc.args, err)
			case tc.bad != "" && (err == nil || !strings.HasPrefix(err.Error(), "--"+tc.bad+" is missing its value")):
				t.Errorf("%s: %q gave %v, want a refusal naming --%s", tc.name, tc.args, err, tc.bad)
			}
		}
	})
}
