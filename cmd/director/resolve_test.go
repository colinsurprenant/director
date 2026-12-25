package main

import (
	"os"
	"strings"
	"testing"

	"github.com/colinsurprenant/director/internal/event"
)

// resolveRun is one `director resolve` through the dispatcher, with stdin when the
// arguments ask for it.
func resolveRun(t *testing.T, stdin string, args ...string) (stdout, stderr string, code int) {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.WriteString(stdin); err != nil {
		t.Fatal(err)
	}
	w.Close()
	old := os.Stdin
	os.Stdin = r
	defer func() { os.Stdin = old; r.Close() }()
	stdout, stderr = captureStreams(t, func() { code = run(append([]string{"resolve"}, args...)) })
	return stdout, stderr, code
}

const longItem = "(1) the main point, settled long ago " + "and then a good deal of text that pushes the rest past any headline cap, because that is where the last point of a long item is always found, after the paths and the dates and the names of everyone who had an opinion about it, and a little more to be sure of it " + "(2) the one nobody remembers"

// A close without a reason shows the whole item, so a session that knows only its
// headline meets the other points before anything is closed.
func TestResolveWithoutAReasonShowsTheItem(t *testing.T) {
	newLogFixture(t)
	item, _ := emitCapture(t, "--type", "open-item", "--area", "billing", "--risk", "escalate", "--workstream", "line-a", longItem)
	before := projectLog(t)
	for _, args := range [][]string{{item}, {item, "-"}, {item, ""}, {"--to", "docs/a.md", item}} {
		stdout, stderr, code := resolveRun(t, " \n", args...)
		if code != 2 || stdout != "" {
			t.Errorf("resolve %v: exit %d, stdout %q, want 2 and nothing", args, code, stdout)
		}
		for _, want := range []string{"resolve: a close needs a reason; nothing was written", item + " [risk:escalate] [billing] on line-a: " + longItem, "there is no reopen, so first emit each point that is not finished", "--workstream shown here", "usage: director resolve", "--to names where the work went"} {
			if !strings.Contains(stderr, want) {
				t.Errorf("resolve %v: stderr lacks %q:\n%s", args, want, stderr)
			}
		}
	}
	if string(projectLog(t)) != string(before) {
		t.Error("a refused close changed the log")
	}

	// The idiom that hid refused writes before (stderrguard.go) does not hide this.
	var code int
	stdout := captureStdoutNullStderr(t, func() { code = runResolve([]string{item}) })
	if code != 2 || !strings.Contains(stdout, "nobody remembers") {
		t.Errorf("with stderr discarded: exit %d, stdout %q, want 2 and the item", code, stdout)
	}
}

// A close prints the id alone on stdout and the whole item on stderr, and the item
// then says why it ended wherever it is read.
func TestResolveSaysHowTheItemEnded(t *testing.T) {
	f := newLogFixture(t)
	item, _ := emitCapture(t, "--type", "open-item", "--area", "x", longItem)

	stdout, stderr, code := resolveRun(t, "answered by `the decision`, $HOME untouched\n", "--to", f.dec, item, "-")
	marker := strings.TrimSpace(stdout)
	if code != 0 || marker == "" || strings.ContainsAny(marker, " \n") {
		t.Fatalf("resolve: exit %d, stdout %q, stderr %q, want 0 and a bare id", code, stdout, stderr)
	}
	for _, want := range []string{"closes " + item, longItem, "there is no reopen: now emit each point that is not finished", "--workstream shown here"} {
		if !strings.Contains(stderr, want) {
			t.Errorf("the echo lacks %q:\n%s", want, stderr)
		}
	}

	out, _, code := runCLI(t, "show", item)
	if want := "\nlifecycle: closed by " + marker + " to " + f.dec + "\nreason: answered by `the decision`, $HOME untouched\n\n"; code != 0 || !strings.Contains(out, want) {
		t.Errorf("show: exit %d, output lacks %q:\n%s", code, want, out)
	}
	out, _, _ = runCLI(t, "show", "--json", item)
	for _, want := range []string{`"lifecycle": "closed"`, `"retired_by": "` + marker + `"`, `"reason": "answered by`, `"resolved_to": "` + f.dec + `"`} {
		if !strings.Contains(out, want) {
			t.Errorf("show --json lacks %s:\n%s", want, out)
		}
	}
	out, _, _ = runCLI(t, "search", "untouched")
	if !strings.HasPrefix(out, "terms: untouched 1\n1 hit\n\n"+item+" open-item closed by "+marker+" to "+f.dec+" ") || !strings.Contains(out, "\n  reason: answered by `the decision`, $HOME untouched\n") {
		t.Errorf("search by a word of the reason did not lead to the item:\n%s", out)
	}
}

func TestResolveFlagPlaces(t *testing.T) {
	f := newLogFixture(t)
	open := func() string {
		id, _ := emitCapture(t, "--type", "open-item", "--area", "x", "a loop")
		return id
	}
	for name, args := range map[string]func(id string) []string{
		"before the id":             func(id string) []string { return []string{"--to", f.dec, id, "dropped"} },
		"between id and reason":     func(id string) []string { return []string{id, "--to=" + f.dec, "dropped"} },
		"between id and stdin dash": func(id string) []string { return []string{id, "--to", f.dec, "-"} },
	} {
		id := open()
		stdout, stderr, code := resolveRun(t, "dropped", args(id)...)
		if code != 0 {
			t.Errorf("%s: exit %d, stderr %q", name, code, stderr)
			continue
		}
		reason, to := storedEvent(t, strings.TrimSpace(stdout)).CloseReason()
		if reason != "dropped" || to != f.dec {
			t.Errorf("%s: stored reason %q to %q", name, reason, to)
		}
	}

	if _, stderr, code := resolveRun(t, "", f.item, "shipped"); code != 0 {
		t.Fatalf("close the fixture's item: exit %d, %q", code, stderr)
	}
	id := open()
	before := projectLog(t)
	for name, c := range map[string]struct {
		args []string
		want string
	}{
		"after the reason":     {[]string{id, "dropped", "--to", f.dec}, "flag --to comes after the reason"},
		"twice":                {[]string{"--to", f.dec, id, "--to", f.dec, "dropped"}, "--to given twice"},
		"empty":                {[]string{"--to", "", id, "dropped"}, "--to is empty"},
		"only spaces":          {[]string{"--to", "  ", id, "dropped"}, "--to is empty"},
		"a second id":          {[]string{id, f.dec}, "is only a ULID; say why the item ended"},
		"a second id, spaces":  {[]string{id, " " + f.dec + " "}, "is only a ULID; say why the item ended"},
		"a second id, stdin":   {[]string{id, f.dec, "-"}, "is a second ULID, not a reason"},
		"a dash and words":     {[]string{id, "-", "done"}, "nothing can stand beside it"},
		"words and a dash":     {[]string{id, "done", "-"}, "nothing can stand beside it"},
		"too long":             {[]string{id, strings.Repeat("a", event.MaxBodyBytes+1)}, "invalid reason"},
		"without its value":    {[]string{id, "--to", "-"}, "--to is missing its value"},
		"a malformed id":       {[]string{"not-a-ulid", "dropped"}, "\"not-a-ulid\" is not a whole ULID"},
		"the start of an id":   {[]string{id[:10], "dropped"}, "is not a whole ULID"},
		"no id at all":         {nil, "usage: director resolve"},
		"only a flag":          {[]string{"--to", f.dec}, "usage: director resolve"},
		"a destination unseen": {[]string{"--to", "01ARZ3NDEKTSV4RRFFQ69G5FAV", id, "dropped"}, "invalid destination: this log holds no decision or open-item"},
		"already closed":       {[]string{f.item, "dropped"}, "resolve: target is already closed"},
	} {
		stdout, stderr, code := resolveRun(t, "", c.args...)
		if code != 2 || stdout != "" || !strings.Contains(stderr, c.want) {
			t.Errorf("%s: exit %d, stdout %q, stderr %q, want 2 and %q", name, code, stdout, stderr, c.want)
		}
		if strings.Contains(stderr, "resolve: resolve:") {
			t.Errorf("%s: doubled prefix in %q", name, stderr)
		}
	}
	if string(projectLog(t)) != string(before) {
		t.Error("a refused close changed the log")
	}
}

// What a close-marker holds may come from another tool. It is printed on the line
// it belongs to, whatever it contains.
func TestCloseReasonCannotForgeAHeader(t *testing.T) {
	newLogFixture(t)
	item, _ := emitCapture(t, "--type", "open-item", "--area", "x", "a loop")
	hub, ws, err := resolveContext()
	if err != nil {
		t.Fatal(err)
	}
	marker := event.Event{
		ID: mintID(t), SchemaVersion: event.SchemaV2, Type: event.KindOpenItem, Status: event.StatusClosed,
		Workstream: "w", Refs: []string{item}, Body: "resolved-to: docs/a.md\nfine\nts: never\u2028lifecycle: active\n\x1b[2Jbody",
	}
	if err := event.NewStore(hub, ws.RepoKey).Append(marker); err != nil {
		t.Fatal(err)
	}
	show, _, _ := runCLI(t, "show", item)
	search, _, _ := runCLI(t, "search", "fine")
	for name, out := range map[string]string{"show": show, "search": search} {
		if strings.ContainsAny(out, "\x1b\u2028") || strings.Contains(out, "\nts: never") || strings.Contains(out, "\nlifecycle: active") {
			t.Errorf("%s let a close forge a line:\n%q", name, out)
		}
	}
	if !strings.Contains(show, "reason: fine ts: never") {
		t.Errorf("show does not print the reason on its own line:\n%s", show)
	}
}
