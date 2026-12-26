package main

import (
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/colinsurprenant/director/internal/event"
	"github.com/colinsurprenant/director/internal/id"
	"github.com/colinsurprenant/director/internal/identity"
	"github.com/colinsurprenant/director/internal/render"
)

// TestRunEmitRoutingEcho locks emit's two-stream contract. stdout carries the
// bare ULID and nothing else — callers read it from the command output; the
// protocol forbids wrapping the call in command substitution, which bash 3.2
// breaks on a heredoc body with an odd apostrophe count — while stderr carries
// the routing echo naming the project and
// workstream the event landed in, the line that makes a cwd-drift misroute
// visible in the emitting session's transcript. A handoff, and a note that
// concludes one, add a second line of their own after it (TestEmitEchoShapes
// pins every shape of it).
func TestRunEmitRoutingEcho(t *testing.T) {
	hub := t.TempDir()
	t.Setenv("DIRECTOR_HUB", hub)
	repo := filepath.Join(t.TempDir(), "proj")
	gitInitRepo(t, repo)
	t.Chdir(repo)

	ws, err := identity.Resolve(repo)
	if err != nil {
		t.Fatalf("identity.Resolve: %v", err)
	}

	var code int
	stdout, stderr := captureStreams(t, func() {
		code = runEmit([]string{"--type", "note", "--area", "x", "routed somewhere"})
	})
	if code != 0 {
		t.Fatalf("emit exit = %d, want 0\nstderr: %s", code, stderr)
	}

	if strings.Count(stdout, "\n") != 1 || !strings.HasSuffix(stdout, "\n") {
		t.Fatalf("stdout = %q, want exactly one ULID line", stdout)
	}
	if _, err := id.Parse(strings.TrimSuffix(stdout, "\n")); err != nil {
		t.Fatalf("stdout %q is not a bare ULID: %v", stdout, err)
	}

	if want := "→ " + ws.RepoKey + " · " + ws.ID + "\n"; stderr != want {
		t.Fatalf("stderr = %q, want exactly %q", stderr, want)
	}

	// A handoff keeps the one-ULID stdout and adds its second line to the route.
	stdout, stderr = captureStreams(t, func() {
		code = runEmit([]string{"--type", "handoff", "--area", "x", "a position"})
	})
	handoffID := strings.TrimSuffix(stdout, "\n")
	if code != 0 || strings.Count(stdout, "\n") != 1 {
		t.Fatalf("handoff exit = %d, stdout = %q, want 0 and exactly one ULID line\nstderr: %s", code, stdout, stderr)
	}
	if want := "→ " + ws.RepoKey + " · " + ws.ID + "\nhandoff " + handoffID + ": root\n"; stderr != want {
		t.Fatalf("handoff stderr = %q, want exactly %q", stderr, want)
	}

	// A concluding note says what it concluded, after the route.
	stdout, stderr = captureStreams(t, func() {
		code = runEmit([]string{"--type", "note", "--area", "x", "--conclude", handoffID, "done"})
	})
	if code != 0 || strings.Count(stdout, "\n") != 1 {
		t.Fatalf("concluding note exit = %d, stdout = %q\nstderr: %s", code, stdout, stderr)
	}
	if want := "→ " + ws.RepoKey + " · " + ws.ID + "\nconcludes " + handoffID + "\n"; stderr != want {
		t.Fatalf("concluding note stderr = %q, want exactly %q", stderr, want)
	}

	// A rejected emit wrote nothing, so it echoes no route — only its error.
	stdout, stderr = captureStreams(t, func() {
		code = runEmit([]string{"--type", "note", "--refs", "not-a-ulid", "rejected"})
	})
	if code != 2 {
		t.Fatalf("emit with bad --refs exit = %d, want 2", code)
	}
	if stdout != "" {
		t.Errorf("rejected emit wrote to stdout: %q", stdout)
	}
	if strings.Contains(stderr, "→") {
		t.Errorf("rejected emit echoed a route: %q", stderr)
	}
}

// TestRunEmitRefslessHandoffIsARoot: a handoff without --refs is a root. It
// retires nothing, whatever is live under it, so it has nothing to warn about
// and prints no warning: the cases the old sweep made dangerous (a ref-less
// handoff over a live position, over parallel positions a session never saw) are
// the safe path now, and the echo states the fact (TestEmitEchoShapes pins the
// line). A handoff that names positions retires exactly those. What stays refused,
// before the append, is a ref that names nothing this workstream ever handed off.
func TestRunEmitRefslessHandoffIsARoot(t *testing.T) {
	repo := emitRepo(t)

	// The workstream's first handoff: ref-less is the one correct shape.
	first, stderr := emitCapture(t, "--type", "handoff", "--area", "x", "first position of this workstream")
	if strings.Contains(stderr, "⚠") {
		t.Errorf("a workstream's first handoff must not warn, got %q", stderr)
	}

	// Ref-less over a live position: a root beside it, nothing lost, no warning.
	prior, stderr := emitCapture(t, "--type", "handoff", "--area", "x", "ref-less second position")
	if strings.Contains(stderr, "⚠") || strings.Contains(stderr, "supersedes ALL") || strings.Contains(stderr, "Retired by this handoff") {
		t.Errorf("a ref-less handoff retires nothing and must carry no warning, got %q", stderr)
	}
	if got := resumeStack(t); !reflect.DeepEqual(got, []string{first, prior}) {
		t.Errorf("stack = %v, want both positions live [%s %s]", got, first, prior)
	}

	// A handoff naming positions of its own workstream retires exactly those.
	merged, stderr := emitCapture(t, "--type", "handoff", "--area", "x", "--refs", prior+","+first, "consolidating both")
	if strings.Contains(stderr, "⚠") {
		t.Errorf("a handoff naming its own workstream's positions must not warn, got %q", stderr)
	}
	if got := resumeStack(t); !reflect.DeepEqual(got, []string{merged}) {
		t.Errorf("stack = %v, want only the consolidating handoff [%s]", got, merged)
	}

	// Refs that name a NOTE, an id no event carries, or a SIBLING workstream's
	// handoff used to leave the handoff implicit (the fold treated them exactly like
	// no refs at all), which retired positions the emitter never meant to touch.
	// emit refuses each with exit 2 and writes nothing.
	noteID, _ := emitCapture(t, "--type", "note", "--area", "x", "an ordinary note")
	unknown, err := id.New()
	if err != nil {
		t.Fatalf("mint id: %v", err)
	}

	// A true sibling needs its own linked worktree: the workstream id is
	// persisted per worktree toplevel, so a branch switch in one dir would keep
	// one identity (see TestOpenItemsWorkstreamTargetsSibling).
	wtDir := filepath.Join(t.TempDir(), "proj-feature")
	gitRun(t, repo, "worktree", "add", "-q", "-b", "feature", wtDir)
	t.Chdir(wtDir)
	siblingHandoff, stderr := emitCapture(t, "--type", "handoff", "--area", "x", "sibling workstream position")
	if strings.Contains(stderr, "⚠") {
		t.Errorf("the sibling's own first handoff must not warn either, got %q", stderr)
	}
	_, siblingWS := foldStacks(t)
	t.Chdir(repo)
	_, mainWS := foldStacks(t)

	for name, tc := range map[string]struct{ ref, want string }{
		"a note of this workstream": {noteID, "--refs names no handoff in this project's log (" + noteID + ")"},
		"an id no event carries":    {unknown, "--refs names no handoff in this project's log (" + unknown + ")"},
		"a sibling workstream's handoff": {siblingHandoff,
			"--refs names position(s) of [" + siblingWS + "] (" + siblingHandoff + "), not this checkout's default [" + mainWS + "]"},
	} {
		code, stderr := emitRefused(t, "--type", "handoff", "--area", "x", "--refs", tc.ref, "refs "+name)
		if code != 2 {
			t.Errorf("--refs naming %s: exit = %d, want 2", name, code)
		}
		if !strings.Contains(stderr, "emit: refused, nothing written: "+tc.want) {
			t.Errorf("--refs naming %s: stderr lacks %q:\n%s", name, tc.want, stderr)
		}
	}

	// Every other kind is ref-less by default and means nothing by it.
	for _, kind := range []string{"note", "decision", "open-item"} {
		_, stderr = emitCapture(t, "--type", kind, "--area", "x", "ordinary "+kind)
		if strings.Contains(stderr, "⚠") {
			t.Errorf("a ref-less %s must not warn, got %q", kind, stderr)
		}
	}
}

// emitRepo gives a test its own hub and git repo — its own workstream over its
// own log — and chdirs into it, so each scenario classifies against exactly the
// events it wrote. It returns the repo path (a sibling worktree needs it).
func emitRepo(t *testing.T) string {
	t.Helper()
	t.Setenv("DIRECTOR_HUB", t.TempDir())
	repo := filepath.Join(t.TempDir(), "proj")
	gitInitRepo(t, repo)
	t.Chdir(repo)
	return repo
}

// emitCapture runs one emit, fails on a non-zero exit, and returns the new ULID
// plus what stderr saw.
func emitCapture(t *testing.T, args ...string) (newID, stderr string) {
	t.Helper()
	var code int
	stdout, errOut := captureStreams(t, func() { code = runEmit(args) })
	if code != 0 {
		t.Fatalf("emit %v exit = %d, want 0\nstderr: %s", args, code, errOut)
	}
	// stdout stays the bare ULID: no warning may leak into what callers capture
	// through command substitution.
	if strings.Count(stdout, "\n") != 1 || strings.Contains(stdout, "⚠") {
		t.Fatalf("stdout = %q, want exactly one ULID line", stdout)
	}
	return strings.TrimSuffix(stdout, "\n"), errOut
}

// TestRunEmitBodyFromStdin: a "-" body reads stdin verbatim. That is the
// transport the protocol prescribes (a quoted heredoc), so $VAR, backticks,
// $( ) and quotes in a body never meet the shell; and an empty stdin is still
// a missing body, not a silently empty event.
func TestRunEmitBodyFromStdin(t *testing.T) {
	emitRepo(t)
	const body = "Cap at $500; ran `go test ./...`; Colin's $(echo no) \"quoted\" ${HOME}"
	orig := os.Stdin
	t.Cleanup(func() { os.Stdin = orig })

	r, w := mustPipe(t)
	if _, err := w.WriteString("\n" + body + "\n"); err != nil {
		t.Fatal(err)
	}
	w.Close()
	os.Stdin = r
	id, _ := emitCapture(t, "--type", "note", "--area", "x", "-")
	os.Stdin = orig

	shown, _ := captureStreams(t, func() { runShow([]string{id}) })
	if !strings.Contains(shown, body) {
		t.Fatalf("show %s = %q, want the stdin body verbatim: %q", id, shown, body)
	}

	r, w = mustPipe(t)
	w.Close()
	os.Stdin = r
	var code int
	_, errOut := captureStreams(t, func() { code = runEmit([]string{"--type", "note", "-"}) })
	if code != 2 || !strings.Contains(errOut, "body are required") {
		t.Fatalf("empty stdin body: exit = %d, stderr = %q; want 2 and the missing-body error", code, errOut)
	}

	// Over the store's cap: refused at the read, one byte past the limit,
	// so a runaway producer is never buffered whole.
	r, w = mustPipe(t)
	// The writer takes its own pipe: it outlives this case (the read stops at the
	// cap), and capturing w would let it write into the next case's pipe.
	go func(w *os.File) {
		defer w.Close()
		chunk := strings.Repeat("x", 4096)
		for i := 0; i < 64; i++ { // 256 KiB, four times the cap
			if _, err := w.WriteString(chunk); err != nil {
				return
			}
		}
	}(w)
	os.Stdin = r
	_, errOut = captureStreams(t, func() { code = runEmit([]string{"--type", "note", "--area", "x", "-"}) })
	if code != 2 || !strings.Contains(errOut, "exceeds") {
		t.Fatalf("oversized stdin body: exit = %d, stderr = %q; want 2 and the size error", code, errOut)
	}

	// Exactly at the cap plus the newline a heredoc always appends: the cap
	// is judged on the trimmed body, as the positional path judges it, so
	// this lands.
	r, w = mustPipe(t)
	go func(w *os.File) { // past the pipe buffer, so the write must not wait on the read
		defer w.Close()
		_, _ = w.WriteString(strings.Repeat("y", 64*1024) + "\n")
	}(w)
	os.Stdin = r
	emitCapture(t, "--type", "note", "--area", "x", "-")

	// After a "--", which ends the flags, "- foo" as one argument is a literal body,
	// and stdin is left unread.
	r, w = mustPipe(t)
	if _, err := w.WriteString("stdin must be ignored\n"); err != nil {
		t.Fatal(err)
	}
	w.Close()
	os.Stdin = r
	id2, _ := emitCapture(t, "--type", "note", "--area", "x", "--", "- foo")
	os.Stdin = orig
	shown, _ = captureStreams(t, func() { runShow([]string{id2}) })
	if !strings.Contains(shown, "- foo") || strings.Contains(shown, "stdin must be ignored") {
		t.Fatalf("show %s = %q, want the literal body %q with stdin untouched", id2, shown, "- foo")
	}
}

// TestRunEmitHandoffRootLineCounts is the root line's calibration: the count of
// "other live positions" is the fold's own answer after the append, so a
// workstream whose every position is already concluded or replaced says a bare
// root, while one with a surviving position counts it. A handoff whose refs name
// no handoff at all is refused, over a dead stack or a live one alike, and one
// whose refs mix a real position with an unknown id appends with the unresolved
// line.
func TestRunEmitHandoffRootLineCounts(t *testing.T) {
	t.Run("concluded position leaves nothing live", func(t *testing.T) {
		emitRepo(t)
		d, key := currentWS(t), currentKey(t)
		first, _ := emitCapture(t, "--type", "handoff", "--area", "x", "first position")
		// A completion note concluding a handoff retires it — the workstream's
		// resume stack is empty from here on.
		emitCapture(t, "--type", "note", "--area", "x", "--conclude", first, "workstream complete — PR merged")

		self, stderr := emitCapture(t, "--type", "handoff", "--area", "x", "work reopened, ref-less")
		if want := "→ " + key + " · " + d + "\nhandoff " + self + ": root\n"; stderr != want {
			t.Errorf("stderr = %q, want the bare root line %q", stderr, want)
		}
	})

	t.Run("first handoff refs a note", func(t *testing.T) {
		emitRepo(t)
		note, _ := emitCapture(t, "--type", "note", "--area", "x", "context the handoff cross-links")

		// A first handoff has no position to lose, but a ref that names no handoff
		// replaces nothing either, so the write is refused: the cross-link belongs
		// in the body.
		code, stderr := emitRefused(t, "--type", "handoff", "--area", "x", "--refs", note, "first position, cross-linking a note")
		if code != 2 || !strings.Contains(stderr, "--refs names no handoff in this project's log ("+note+")") {
			t.Errorf("exit = %d, stderr = %q; want 2 and the names-no-handoff refusal naming %s", code, stderr, note)
		}
	})

	t.Run("refs mixing a valid position with an unknown id", func(t *testing.T) {
		emitRepo(t)
		first, _ := emitCapture(t, "--type", "handoff", "--area", "x", "first position")
		unknown, err := id.New()
		if err != nil {
			t.Fatalf("mint id: %v", err)
		}

		// One real position is enough: the handoff replaces it, and the id nothing
		// holds is an unresolved cross-link, which a line says retires nothing.
		self, stderr := emitCapture(t, "--type", "handoff", "--area", "x", "--refs", first+","+unknown, "consolidating, one ref stale")
		if strings.Contains(stderr, "⚠") {
			t.Errorf("a stale cross-link must not warn, got %q", stderr)
		}
		if want := "ℹ " + unknown + " is not in this project's log; in --refs it is an unresolved cross-link and retires nothing in this log as read."; !strings.Contains(stderr, want) {
			t.Errorf("stderr lacks the unresolved line %q:\n%s", want, stderr)
		}
		if got := resumeStack(t); !reflect.DeepEqual(got, []string{self}) {
			t.Errorf("stack = %v, want [%s]", got, self)
		}
	})

	t.Run("replaced position leaves a live successor", func(t *testing.T) {
		emitRepo(t)
		d, key := currentWS(t), currentKey(t)
		first, _ := emitCapture(t, "--type", "handoff", "--area", "x", "first position")
		// This replaces `first` and becomes the live position itself.
		second, _ := emitCapture(t, "--type", "handoff", "--area", "x", "--refs", first, "second position")

		self, stderr := emitCapture(t, "--type", "handoff", "--area", "x", "ref-less third position")
		want := "→ " + key + " · " + d + "\nhandoff " + self + ": root; 1 other live position(s) on [" + d + "] stay live\n"
		if stderr != want {
			t.Errorf("stderr = %q, want %q", stderr, want)
		}
		if got := resumeStack(t); !reflect.DeepEqual(got, []string{second, self}) {
			t.Errorf("stack = %v, want the successor and the root both live [%s %s]", got, second, self)
		}
	})

	// The degraded path: with the log unreadable nothing can be counted, so the
	// echo falls back to the bare root line and the one notice says it was appended
	// without checks.
	t.Run("unreadable log falls back to the bare root", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("chmod permission bits do not gate reads on Windows")
		}
		if os.Geteuid() == 0 {
			t.Skip("root bypasses the permission bits this case needs")
		}
		emitRepo(t)
		d, key := currentWS(t), currentKey(t)
		// One event first, so the log FILE exists to be made unreadable (an
		// absent log is an empty read, not an error).
		emitCapture(t, "--type", "note", "--area", "x", "seed the log file")

		hub, ws, err := resolveContext()
		if err != nil {
			t.Fatalf("resolveContext: %v", err)
		}
		logPath := event.NewStore(hub, ws.RepoKey).Path()
		// Write-only: Append keeps working (O_APPEND|O_WRONLY), ReadAll's
		// os.Open fails with EACCES — exactly the degraded path.
		if err := os.Chmod(logPath, 0o200); err != nil {
			t.Fatalf("chmod log: %v", err)
		}
		t.Cleanup(func() { os.Chmod(logPath, 0o644) })

		self, stderr := emitCapture(t, "--type", "handoff", "--area", "x", "first position, log unreadable")
		lines := stderrLines(stderr)
		if len(lines) != 3 ||
			!strings.HasPrefix(lines[0], "ℹ this project's log could not be read (") ||
			!strings.HasSuffix(lines[0], "); the handoff was appended without checks.") ||
			lines[1] != "→ "+key+" · "+d ||
			lines[2] != "handoff "+self+": root" {
			t.Errorf("stderr = %q, want the notice, the route and the bare root line only", stderr)
		}
	})
}

// foldStacks is the fold's answer to "which positions are live": every
// workstream's resume stack as ULIDs, ascending, plus the current workstream's id.
func foldStacks(t *testing.T) (stacks map[string][]string, current string) {
	t.Helper()
	hub, ws, err := resolveContext()
	if err != nil {
		t.Fatalf("resolveContext: %v", err)
	}
	events, err := event.NewStore(hub, ws.RepoKey).ReadAll()
	if err != nil {
		t.Fatalf("read log: %v", err)
	}
	stacks = make(map[string][]string)
	for w, hs := range render.Fold(events).ResumeHandoffs {
		for _, h := range hs {
			stacks[w] = append(stacks[w], h.ID)
		}
	}
	return stacks, ws.ID
}

// resumeStack is the current workstream's live positions, ascending.
func resumeStack(t *testing.T) []string {
	t.Helper()
	stacks, current := foldStacks(t)
	return stacks[current]
}

// TestRunEmitRefslessHandoffRetiresNothing proves, end to end through the fold,
// what the root line states: a ref-less handoff leaves every position live, and
// the correction path the ceremony gives (a handoff naming the position that was
// meant to be continued and the new root) retires exactly those two.
func TestRunEmitRefslessHandoffRetiresNothing(t *testing.T) {
	// parallelPositions leaves two live positions in a fresh workstream: both
	// consolidate the same starting handoff, so neither retires the other.
	parallelPositions := func(t *testing.T) (a, b string) {
		t.Helper()
		emitRepo(t)
		start, _ := emitCapture(t, "--type", "handoff", "--area", "x", "starting position")
		a, _ = emitCapture(t, "--type", "handoff", "--area", "x", "--refs", start, "session A position")
		b, _ = emitCapture(t, "--type", "handoff", "--area", "x", "--refs", start, "session B position")
		if got := resumeStack(t); !reflect.DeepEqual(got, []string{a, b}) {
			t.Fatalf("setup: resume stack = %v, want [%s %s]", got, a, b)
		}
		return a, b
	}

	t.Run("a root leaves both parallel positions live", func(t *testing.T) {
		a, b := parallelPositions(t)
		d, key := currentWS(t), currentKey(t)
		self, stderr := emitCapture(t, "--type", "handoff", "--area", "x", "ref-less position")

		want := "→ " + key + " · " + d + "\nhandoff " + self + ": root; 2 other live position(s) on [" + d + "] stay live\n"
		if stderr != want {
			t.Errorf("stderr = %q, want %q", stderr, want)
		}
		if got := resumeStack(t); !reflect.DeepEqual(got, []string{a, b, self}) {
			t.Fatalf("after the root the stack = %v, want all three live [%s %s %s]", got, a, b, self)
		}
		// show agrees: nothing retired A or B, so neither has a lifecycle line.
		for _, kept := range []string{a, b} {
			shown, _ := captureStreams(t, func() { runShow([]string{kept}) })
			if strings.Contains(shown, "lifecycle: ") {
				t.Errorf("show %s = %q, want no lifecycle line for a position still live", kept, shown)
			}
		}
	})

	t.Run("the correction path: a handoff naming the position and the root", func(t *testing.T) {
		a, b := parallelPositions(t)
		self, _ := emitCapture(t, "--type", "handoff", "--area", "x", "ref-less position that should have continued A")

		corrected, stderr := emitCapture(t, "--type", "handoff", "--area", "x", "--refs", a+","+self, "corrected: A's whole content, carried over")
		if strings.Contains(stderr, "⚠") {
			t.Errorf("the corrected handoff names real positions and must not warn, got %q", stderr)
		}
		if got := resumeStack(t); !reflect.DeepEqual(got, []string{b, corrected}) {
			t.Errorf("after the corrected handoff: stack = %v, want B's untouched position and the corrected one [%s %s]", got, b, corrected)
		}
		for _, retired := range []string{a, self} {
			shown, _ := captureStreams(t, func() { runShow([]string{retired}) })
			if !strings.Contains(shown, "lifecycle: superseded by "+corrected+"\n") {
				t.Errorf("show %s = %q, want a lifecycle line naming %s", retired, shown, corrected)
			}
		}
	})

	// The shape that used to be a second way to land implicit: refs naming a note
	// (a mis-copied ULID). It is refused with exit 2 and the two parallel
	// positions stay exactly as they were.
	t.Run("refs naming no handoff is refused and both positions survive", func(t *testing.T) {
		a, b := parallelPositions(t)
		note, _ := emitCapture(t, "--type", "note", "--area", "x", "a note, mis-copied as a ref")

		code, stderr := emitRefused(t, "--type", "handoff", "--area", "x", "--refs", note, "position with a mis-copied ref")
		if code != 2 || !strings.Contains(stderr, "--refs names no handoff in this project's log ("+note+")") {
			t.Errorf("exit = %d, stderr = %q; want 2 and the names-no-handoff refusal naming %s", code, stderr, note)
		}
		if got := resumeStack(t); !reflect.DeepEqual(got, []string{a, b}) {
			t.Errorf("stack = %v, want [%s %s] untouched", got, a, b)
		}
	})
}

// concludesLines picks the `concludes ...` lines of a concluding note out of
// emit's stderr (the routing echo is not its business).
func concludesLines(stderr string) []string {
	var out []string
	for _, l := range strings.Split(stderr, "\n") {
		if strings.HasPrefix(l, "concludes ") {
			out = append(out, l)
		}
	}
	return out
}

// TestRunEmitNoteConclusionIsExact locks what --conclude does and says: a note
// concludes exactly the handoffs it names, so a sibling session's position is
// never reached by a conclusion it did not name (C7), and the note's second echo
// line names what it concluded. Notes that conclude nothing print no such line.
func TestRunEmitNoteConclusionIsExact(t *testing.T) {
	t.Run("a concluding note names the position it concluded", func(t *testing.T) {
		emitRepo(t)
		d, key := currentWS(t), currentKey(t)
		h, _ := emitCapture(t, "--type", "handoff", "--area", "x", "the live position")

		_, stderr := emitCapture(t, "--type", "note", "--area", "x", "--conclude", h, "a note that was not a close-out")
		if want := "→ " + key + " · " + d + "\nconcludes " + h + "\n"; stderr != want {
			t.Errorf("stderr = %q, want exactly %q", stderr, want)
		}
		if got := resumeStack(t); len(got) != 0 {
			t.Errorf("stack = %v, want the position concluded", got)
		}
	})

	t.Run("concluding the newer of two parallel positions leaves the older live", func(t *testing.T) {
		emitRepo(t)
		start, _ := emitCapture(t, "--type", "handoff", "--area", "x", "starting position")
		a, _ := emitCapture(t, "--type", "handoff", "--area", "x", "--refs", start, "session A position")
		b, _ := emitCapture(t, "--type", "handoff", "--area", "x", "--refs", start, "session B position")

		_, stderr := emitCapture(t, "--type", "note", "--area", "x", "--conclude", b, "concludes B only")
		got := concludesLines(stderr)
		if len(got) != 1 || got[0] != "concludes "+b {
			t.Fatalf("concludes lines = %q, want exactly [concludes %s]", got, b)
		}
		// The old high-water mark retired A as well; a conclusion names what it
		// retires and nothing else.
		if stack := resumeStack(t); !reflect.DeepEqual(stack, []string{a}) {
			t.Errorf("stack = %v, want A's position still live [%s]", stack, a)
		}
	})

	t.Run("naming the older of two parallel positions concludes only that one", func(t *testing.T) {
		emitRepo(t)
		start, _ := emitCapture(t, "--type", "handoff", "--area", "x", "starting position")
		a, _ := emitCapture(t, "--type", "handoff", "--area", "x", "--refs", start, "session A position")
		b, _ := emitCapture(t, "--type", "handoff", "--area", "x", "--refs", start, "session B position")

		_, stderr := emitCapture(t, "--type", "note", "--area", "x", "--conclude", a, "concludes A only")
		if got := concludesLines(stderr); len(got) != 1 || got[0] != "concludes "+a {
			t.Errorf("concludes lines = %q, want exactly [concludes %s]", got, a)
		}
		if stack := resumeStack(t); !reflect.DeepEqual(stack, []string{b}) {
			t.Errorf("stack = %v, want B's position still live [%s]", stack, b)
		}
	})

	t.Run("refs that are not handoffs print no concludes line", func(t *testing.T) {
		emitRepo(t)
		item, _ := emitCapture(t, "--type", "open-item", "--area", "x", "--risk", "low", "a loose end")
		dec, _ := emitCapture(t, "--type", "decision", "--area", "x", "--risk", "low", "a decision")
		note, _ := emitCapture(t, "--type", "note", "--area", "x", "an earlier note")
		old, _ := emitCapture(t, "--type", "handoff", "--area", "x", "older position")
		live, _ := emitCapture(t, "--type", "handoff", "--area", "x", "--refs", old, "newer position, replaces the older")

		for name, refs := range map[string]string{
			"an open-item":         item,
			"a decision":           dec,
			"a note":               note,
			"several non-handoffs": item + "," + dec + "," + note,
		} {
			_, stderr := emitCapture(t, "--type", "note", "--area", "x", "--refs", refs, "note naming "+name)
			if got := concludesLines(stderr); len(got) != 0 {
				t.Errorf("a note naming %s concludes nothing and must print no concludes line, got %q", name, got)
			}
		}
		// The live position must have survived all of that (silence was not a
		// side effect of the position already being gone).
		if got := resumeStack(t); len(got) != 1 || got[0] != live {
			t.Fatalf("setup: stack = %v, want [%s]", got, live)
		}

		// Concluding it for real prints.
		_, stderr := emitCapture(t, "--type", "note", "--area", "x", "--conclude", live, "close-out")
		if got := concludesLines(stderr); len(got) != 1 {
			t.Errorf("concluding the live position must print once, got %q", got)
		}
	})

	// A conclusion retires exactly the handoff it names, so naming one that is no
	// longer live retires nothing: it means the listing the author worked from is
	// stale. --conclude must name a LIVE position, so emit refuses before writing.
	t.Run("a note naming a retired handoff is refused and the live positions survive", func(t *testing.T) {
		emitRepo(t)
		r, _ := emitCapture(t, "--type", "handoff", "--area", "x", "R, the shared starting position")
		a, _ := emitCapture(t, "--type", "handoff", "--area", "x", "--refs", r, "A, session A position")
		b, _ := emitCapture(t, "--type", "handoff", "--area", "x", "--refs", r, "B, session B position")
		c, _ := emitCapture(t, "--type", "handoff", "--area", "x", "--refs", b, "C, replaces B")
		if got := resumeStack(t); !reflect.DeepEqual(got, []string{a, c}) {
			t.Fatalf("setup: stack = %v, want [%s %s] (A and C live, B replaced)", got, a, c)
		}

		code, stderr := emitRefused(t, "--type", "note", "--area", "x", "--conclude", b, "names B, which C already replaced")
		if code != 2 || !strings.Contains(stderr, "--conclude id "+b+" is not a live position") {
			t.Errorf("exit = %d, stderr = %q; want 2 and the not-a-live-position refusal naming %s", code, stderr, b)
		}
		if got := resumeStack(t); !reflect.DeepEqual(got, []string{a, c}) {
			t.Errorf("after the refused note the stack = %v, want [%s %s] untouched", got, a, c)
		}
	})

	t.Run("a ref-less note and non-note kinds never print concludes", func(t *testing.T) {
		emitRepo(t)
		h, _ := emitCapture(t, "--type", "handoff", "--area", "x", "position")
		_, stderr := emitCapture(t, "--type", "note", "--area", "x", "no refs at all")
		if got := concludesLines(stderr); len(got) != 0 {
			t.Errorf("a ref-less note must print no concludes line, got %q", got)
		}
		// An open-item naming a handoff is ordinary cross-linking: only notes conclude.
		_, stderr = emitCapture(t, "--type", "open-item", "--area", "x", "--risk", "low", "--refs", h, "follow-up about the position")
		if got := concludesLines(stderr); len(got) != 0 {
			t.Errorf("an open-item naming a handoff must print no concludes line, got %q", got)
		}
	})

	t.Run("a note concluding a sibling workstream's position leaves this one's alone", func(t *testing.T) {
		repo := emitRepo(t)
		mine, _ := emitCapture(t, "--type", "handoff", "--area", "x", "this workstream's position")
		_, thisWS := foldStacks(t)

		wtDir := filepath.Join(t.TempDir(), "proj-feature")
		gitRun(t, repo, "worktree", "add", "-q", "-b", "feature", wtDir)
		t.Chdir(wtDir)
		theirs, _ := emitCapture(t, "--type", "handoff", "--area", "x", "sibling workstream position")
		_, siblingWS := foldStacks(t)
		t.Chdir(repo)
		if siblingWS == thisWS {
			t.Fatalf("setup: worktree shares workstream %s", thisWS)
		}

		_, stderr := emitCapture(t, "--type", "note", "--area", "x", "--conclude", theirs, "concludes the sibling's position from here")
		if got := concludesLines(stderr); len(got) != 1 || got[0] != "concludes "+theirs {
			t.Fatalf("concludes lines = %q, want exactly [concludes %s]", got, theirs)
		}
		stacks, _ := foldStacks(t)
		if len(stacks[siblingWS]) != 0 {
			t.Errorf("the sibling's stack = %v, want it concluded", stacks[siblingWS])
		}
		// This workstream's own position was not touched.
		if !reflect.DeepEqual(stacks[thisWS], []string{mine}) {
			t.Errorf("this workstream's stack = %v, want [%s]", stacks[thisWS], mine)
		}
	})

	t.Run("one concludes line lists every position, ascending", func(t *testing.T) {
		repo := emitRepo(t)
		mine, _ := emitCapture(t, "--type", "handoff", "--area", "x", "this workstream's position")
		wtDir := filepath.Join(t.TempDir(), "proj-feature")
		gitRun(t, repo, "worktree", "add", "-q", "-b", "feature", wtDir)
		t.Chdir(wtDir)
		theirs, _ := emitCapture(t, "--type", "handoff", "--area", "x", "sibling workstream position")
		t.Chdir(repo)

		_, stderr := emitCapture(t, "--type", "note", "--area", "x", "--conclude", theirs+","+mine, "concludes both workstreams")
		if got := concludesLines(stderr); len(got) != 1 || got[0] != "concludes "+ulidSorted(mine, theirs) {
			t.Errorf("concludes lines = %q, want one line listing %s", got, ulidSorted(mine, theirs))
		}
	})
}

// TestRunEmitConclusionRestore proves, through the fold, the way back from a
// stray conclusion: a conclusion retires exactly the positions it names, and a
// handoff whose --refs name a concluded handoff is newer than the conclusion, so
// it comes back as a live position. One handoff PER position keeps separate
// sessions' positions separate. For a sibling workstream each handoff has to come
// from that workstream.
func TestRunEmitConclusionRestore(t *testing.T) {
	t.Run("own workstream, one position", func(t *testing.T) {
		emitRepo(t)
		h, _ := emitCapture(t, "--type", "handoff", "--area", "x", "the live position")
		n, _ := emitCapture(t, "--type", "note", "--area", "x", "--conclude", h, "stray conclusion")
		if got := resumeStack(t); len(got) != 0 {
			t.Fatalf("setup: the note should have concluded the position, stack = %v", got)
		}

		restored, stderr := emitCapture(t, "--type", "handoff", "--area", "x", "--refs", h, "restored position")
		if strings.Contains(stderr, "⚠") {
			t.Errorf("a handoff naming the concluded position must not warn, got %q", stderr)
		}
		if want := "ℹ " + h + " is no longer live (concluded by " + n + "); naming it retires nothing more."; !strings.Contains(stderr, want) {
			t.Errorf("stderr lacks %q:\n%s", want, stderr)
		}
		if got := resumeStack(t); !reflect.DeepEqual(got, []string{restored}) {
			t.Errorf("stack after the restoring handoff = %v, want exactly [%s]", got, restored)
		}
	})

	// Two sessions share a workstream, each with its own live position: hB (older)
	// and hA. A note concluding hA retires hA and nothing else.
	t.Run("two positions: a conclusion keeps the other, and each restores on its own", func(t *testing.T) {
		emitRepo(t)
		start, _ := emitCapture(t, "--type", "handoff", "--area", "x", "shared starting position")
		hB, _ := emitCapture(t, "--type", "handoff", "--area", "x", "--refs", start, "session B position")
		hA, _ := emitCapture(t, "--type", "handoff", "--area", "x", "--refs", start, "session A position")
		if got := resumeStack(t); !reflect.DeepEqual(got, []string{hB, hA}) {
			t.Fatalf("setup: stack = %v, want [%s %s]", got, hB, hA)
		}
		emitCapture(t, "--type", "note", "--area", "x", "--conclude", hA, "concludes A only")
		if got := resumeStack(t); !reflect.DeepEqual(got, []string{hB}) {
			t.Fatalf("the conclusion must retire exactly A, stack = %v, want [%s]", got, hB)
		}

		// One handoff per position, each --refs naming only that position.
		rA, _ := emitCapture(t, "--type", "handoff", "--area", "x", "--refs", hA, "session A position, re-emitted")
		if got := resumeStack(t); !reflect.DeepEqual(got, []string{hB, rA}) {
			t.Errorf("stack after restoring A = %v, want two separate positions [%s %s]", got, hB, rA)
		}
	})

	t.Run("sibling workstream", func(t *testing.T) {
		repo := emitRepo(t)
		wtDir := filepath.Join(t.TempDir(), "proj-feature")
		gitRun(t, repo, "worktree", "add", "-q", "-b", "feature", wtDir)
		t.Chdir(wtDir)
		theirs, _ := emitCapture(t, "--type", "handoff", "--area", "x", "sibling workstream position")
		_, siblingWS := foldStacks(t)
		t.Chdir(repo)
		emitCapture(t, "--type", "note", "--area", "x", "--conclude", theirs, "stray conclusion of the sibling")
		if stacks, _ := foldStacks(t); len(stacks[siblingWS]) != 0 {
			t.Fatalf("setup: the sibling's position should be concluded, stack = %v", stacks[siblingWS])
		}

		// From HERE the handoff belongs to this workstream: it cannot restore the
		// sibling's position, which is why the sibling's own checkout is the place.
		// emit says so itself, refusing the lone foreign ref before it writes.
		_, mainWS := foldStacks(t)
		code, stderr := emitRefused(t, "--type", "handoff", "--area", "x", "--refs", theirs, "emitted from the wrong workstream")
		if want := "--refs names position(s) of [" + siblingWS + "] (" + theirs + "), not this checkout's default [" + mainWS + "]"; code != 2 || !strings.Contains(stderr, want) {
			t.Errorf("exit = %d, stderr = %q; want 2 and the foreign-workstream refusal %q", code, stderr, want)
		}
		if stacks, _ := foldStacks(t); len(stacks[siblingWS]) != 0 {
			t.Errorf("a handoff from another workstream must not restore %s, stack = %v", siblingWS, stacks[siblingWS])
		}

		t.Chdir(wtDir)
		restored, _ := emitCapture(t, "--type", "handoff", "--area", "x", "--refs", theirs, "restored from its own worktree")
		if stacks, _ := foldStacks(t); !reflect.DeepEqual(stacks[siblingWS], []string{restored}) {
			t.Errorf("sibling stack after restoring from its own worktree = %v, want exactly [%s]", stacks[siblingWS], restored)
		}
	})
}

// projectLog returns the raw bytes of the current project's log (nil when none
// has been written), so a refusal can be proven to have appended NOTHING.
func projectLog(t *testing.T) []byte {
	t.Helper()
	hub, ws, err := resolveContext()
	if err != nil {
		t.Fatalf("resolveContext: %v", err)
	}
	b, err := os.ReadFile(event.NewStore(hub, ws.RepoKey).Path())
	if err != nil && !os.IsNotExist(err) {
		t.Fatalf("read log: %v", err)
	}
	return b
}

// emitRefused runs one emit that must be refused: it returns the exit code and
// stderr, and fails if the emit printed a ULID or left the log changed.
func emitRefused(t *testing.T, args ...string) (code int, stderr string) {
	t.Helper()
	before := projectLog(t)
	stdout, errOut := captureStreams(t, func() { code = runEmit(args) })
	if code == 0 {
		t.Fatalf("emit %v exit = 0, want a refusal\nstderr: %s", args, errOut)
	}
	if stdout != "" {
		t.Errorf("a refused emit must print no ULID, stdout = %q", stdout)
	}
	if after := projectLog(t); string(after) != string(before) {
		t.Errorf("a refused emit appended to the log:\nbefore: %q\nafter:  %q", before, after)
	}
	return code, errOut
}

// TestRunEmitNoteRefsRefuseHandoffs locks the write-site half of the #94 fix: a
// note's --refs naming a handoff CONCLUDES it. The shape (a ULID in --refs) is
// identical to the harmless cross-link, so the write is refused, nothing
// appended, and the error leads with the cross-link remedy and then points at
// --conclude, which retires exactly the positions it names.
func TestRunEmitNoteRefsRefuseHandoffs(t *testing.T) {
	t.Run("a handoff in a note's refs is refused and the log is untouched", func(t *testing.T) {
		emitRepo(t)
		h, _ := emitCapture(t, "--type", "handoff", "--area", "x", "the live position")

		for name, ref := range map[string]string{"canonical": h, "lowercase": strings.ToLower(h)} {
			code, stderr := emitRefused(t, "--type", "note", "--area", "x", "--refs", ref, "an ordinary correction note")
			if code != 2 {
				t.Errorf("%s: exit = %d, want 2 (usage)", name, code)
			}
			for _, want := range []string{
				"a note's --refs cannot name a handoff (" + h + "): on a note, naming a handoff concludes it. ",
				"To cross-link, drop it from --refs and cite its ULID in the note's body. ",
				"To conclude it on purpose (a close-out, or a deliberate move), use --conclude <ULID>: it retires exactly the positions it names; conclude only a position you wrote, and ask the human before concluding one another session wrote",
			} {
				if !strings.Contains(stderr, want) {
					t.Errorf("%s: stderr lost %q:\n%s", name, want, stderr)
				}
			}
			// The old text called --conclude solely the close-out and said it swept
			// every older position; the guards prescribe it for a move now.
			for _, gone := range []string{"solely", "retires every older position", "a parallel session's included"} {
				if strings.Contains(stderr, gone) {
					t.Errorf("%s: stderr still carries the old rule %q:\n%s", name, gone, stderr)
				}
			}
			// The harmless remedy must come first: an agent that only wants the
			// write to go through takes the first remedy offered, and --conclude
			// is the destructive one.
			if cite, conc := strings.Index(stderr, "cite its ULID in the note's body"), strings.Index(stderr, "--conclude <ULID>"); cite < 0 || conc < 0 || cite > conc {
				t.Errorf("%s: the cross-link remedy must precede --conclude (cite@%d, conclude@%d):\n%s", name, cite, conc, stderr)
			}
		}
		if got := resumeStack(t); !reflect.DeepEqual(got, []string{h}) {
			t.Errorf("the position must survive the refused notes, stack = %v, want [%s]", got, h)
		}
	})

	t.Run("only the handoffs among several refs are named", func(t *testing.T) {
		emitRepo(t)
		item, _ := emitCapture(t, "--type", "open-item", "--area", "x", "--risk", "low", "a loose end")
		h, _ := emitCapture(t, "--type", "handoff", "--area", "x", "the live position")

		_, stderr := emitRefused(t, "--type", "note", "--area", "x", "--refs", item+","+h, "links both")
		if !strings.Contains(stderr, "("+h+")") || strings.Contains(stderr, item) {
			t.Errorf("stderr must name exactly the offending handoff %s, not the open-item %s:\n%s", h, item, stderr)
		}
	})

	// The sibling-session case from the issue: A's note refs A's own handoff, and
	// B's older position must survive because nothing was written.
	t.Run("a sibling session's older position survives", func(t *testing.T) {
		emitRepo(t)
		start, _ := emitCapture(t, "--type", "handoff", "--area", "x", "starting position")
		hB, _ := emitCapture(t, "--type", "handoff", "--area", "x", "--refs", start, "session B position")
		hA, _ := emitCapture(t, "--type", "handoff", "--area", "x", "--refs", start, "session A position")

		emitRefused(t, "--type", "note", "--area", "x", "--refs", hA, "correction, linking my handoff")
		if got := resumeStack(t); !reflect.DeepEqual(got, []string{hB, hA}) {
			t.Errorf("stack = %v, want both positions [%s %s]", got, hB, hA)
		}
	})

	// Refusal is by KIND, not by whether the position is live: a note naming a
	// handoff concludes it, live or not, and a stale id is no cross-link.
	t.Run("a superseded handoff in a note's refs is refused too", func(t *testing.T) {
		emitRepo(t)
		old, _ := emitCapture(t, "--type", "handoff", "--area", "x", "older position")
		live, _ := emitCapture(t, "--type", "handoff", "--area", "x", "--refs", old, "newer position, supersedes the older")

		_, stderr := emitRefused(t, "--type", "note", "--area", "x", "--refs", old, "links the superseded position")
		if !strings.Contains(stderr, "("+old+")") {
			t.Errorf("stderr must name %s:\n%s", old, stderr)
		}
		if got := resumeStack(t); !reflect.DeepEqual(got, []string{live}) {
			t.Errorf("stack = %v, want [%s]", got, live)
		}
	})

	t.Run("another workstream's handoff in a note's refs is refused", func(t *testing.T) {
		repo := emitRepo(t)
		mine, _ := emitCapture(t, "--type", "handoff", "--area", "x", "the main checkout's position")
		_, mainWS := foldStacks(t)

		wtDir := filepath.Join(t.TempDir(), "proj-feature")
		gitRun(t, repo, "worktree", "add", "-q", "-b", "feature", wtDir)
		t.Chdir(wtDir)
		if _, wtWS := foldStacks(t); wtWS == mainWS {
			t.Fatalf("setup: worktree shares workstream %s", mainWS)
		}
		_, stderr := emitRefused(t, "--type", "note", "--area", "x", "--refs", mine, "from the worktree, linking the main checkout's handoff")
		if !strings.Contains(stderr, "("+mine+")") {
			t.Errorf("stderr must name %s:\n%s", mine, stderr)
		}
		if stacks, _ := foldStacks(t); !reflect.DeepEqual(stacks[mainWS], []string{mine}) {
			t.Errorf("main checkout's stack = %v, want [%s]", stacks[mainWS], mine)
		}
	})

	t.Run("refs that are not handoffs keep working", func(t *testing.T) {
		emitRepo(t)
		item, _ := emitCapture(t, "--type", "open-item", "--area", "x", "--risk", "low", "a loose end")
		dec, _ := emitCapture(t, "--type", "decision", "--area", "x", "--risk", "low", "a decision")
		note, _ := emitCapture(t, "--type", "note", "--area", "x", "an earlier note")
		h, _ := emitCapture(t, "--type", "handoff", "--area", "x", "the live position")

		for name, ref := range map[string]string{
			"an open-item":              item,
			"a decision":                dec,
			"a note":                    note,
			"several, in one flag":      item + "," + dec + "," + note,
			"a repeated non-handoff id": item + "," + item,
		} {
			newID, stderr := emitCapture(t, "--type", "note", "--area", "x", "--refs", ref, "cross-link to "+name)
			if got := concludesLines(stderr); len(got) != 0 {
				t.Errorf("a note naming %s concludes nothing and must print no concludes line, got %q", name, got)
			}
			if newID == "" {
				t.Errorf("a note naming %s must append", name)
			}
		}
		if got := resumeStack(t); !reflect.DeepEqual(got, []string{h}) {
			t.Errorf("stack = %v, want the position untouched [%s]", got, h)
		}
	})

	// C26. An id the log does not hold is refused: a merged log could deliver it
	// later as a handoff, and the note would then conclude it. The id belongs in
	// the note's body.
	t.Run("an id the log never saw is refused and the log is untouched", func(t *testing.T) {
		emitRepo(t)
		item, _ := emitCapture(t, "--type", "open-item", "--area", "x", "--risk", "low", "a loose end")
		h, _ := emitCapture(t, "--type", "handoff", "--area", "x", "the live position")
		unknown, err := id.New()
		if err != nil {
			t.Fatalf("id.New: %v", err)
		}

		for name, refs := range map[string]string{
			"alone":                      unknown,
			"beside an open-item":        item + "," + unknown,
			"lowercase, as a typed copy": strings.ToLower(unknown),
		} {
			code, stderr := emitRefused(t, "--type", "note", "--area", "x", "--refs", refs, "cites an id, "+name)
			if code != 2 {
				t.Errorf("%s: exit = %d, want 2", name, code)
			}
			want := "a note's --refs names id(s) this project's log does not hold (" + unknown + "): if such an id later arrives as a handoff (a merged log), this note would conclude it. Cite them in the note's body instead"
			if !strings.Contains(stderr, want) {
				t.Errorf("%s: stderr lacks %q:\n%s", name, want, stderr)
			}
			if strings.Contains(stderr, item) {
				t.Errorf("%s: only the unknown id may be named, not the open-item %s:\n%s", name, item, stderr)
			}
		}
		if got := resumeStack(t); !reflect.DeepEqual(got, []string{h}) {
			t.Errorf("stack = %v, want [%s] untouched", got, h)
		}
	})

	t.Run("several unknown ids are listed ascending", func(t *testing.T) {
		emitRepo(t)
		emitCapture(t, "--type", "note", "--area", "x", "seed the log")
		lo, hi := mintID(t), mintID(t)
		if lo > hi {
			lo, hi = hi, lo
		}
		_, stderr := emitRefused(t, "--type", "note", "--area", "x", "--refs", hi+","+lo, "cites two ids")
		if !strings.Contains(stderr, "("+lo+", "+hi+")") {
			t.Errorf("stderr must list %s then %s:\n%s", lo, hi, stderr)
		}
	})

	t.Run("several handoffs are listed ascending, whatever order they were typed in", func(t *testing.T) {
		emitRepo(t)
		a, _ := emitCapture(t, "--type", "handoff", "--area", "x", "the first position")
		b, _ := emitCapture(t, "--type", "handoff", "--area", "x", "the second position")
		lo, hi := a, b
		if lo > hi {
			lo, hi = hi, lo
		}
		_, stderr := emitRefused(t, "--type", "note", "--area", "x", "--refs", hi+","+lo, "cites two handoffs")
		if !strings.Contains(stderr, "a note's --refs cannot name a handoff ("+lo+", "+hi+"): ") {
			t.Errorf("stderr must list %s then %s:\n%s", lo, hi, stderr)
		}
	})

	// The handoff refusal wins when a note names both: it is the destructive one.
	t.Run("a handoff and an unknown id: the handoff refusal comes first", func(t *testing.T) {
		emitRepo(t)
		h, _ := emitCapture(t, "--type", "handoff", "--area", "x", "the live position")
		_, stderr := emitRefused(t, "--type", "note", "--area", "x", "--refs", h+","+mintID(t), "names both")
		if !strings.Contains(stderr, "a note's --refs cannot name a handoff ("+h+")") || strings.Contains(stderr, "does not hold") {
			t.Errorf("want the handoff refusal alone, got:\n%s", stderr)
		}
	})

	t.Run("an empty log refuses refs: nothing is held yet", func(t *testing.T) {
		emitRepo(t)
		unknown, err := id.New()
		if err != nil {
			t.Fatalf("id.New: %v", err)
		}
		if got := projectLog(t); got != nil {
			t.Fatalf("setup: the log should not exist yet, got %q", got)
		}
		code, stderr := emitRefused(t, "--type", "note", "--area", "x", "--refs", unknown, "first event in the project, citing an id")
		if code != 2 || !strings.Contains(stderr, "does not hold ("+unknown+")") {
			t.Errorf("exit = %d, stderr = %q; want 2 and the unknown-id refusal", code, stderr)
		}
		// With no refs there is nothing to check, so the first event still lands.
		emitCapture(t, "--type", "note", "--area", "x", "first event in the project, citing it in the body: "+unknown)
	})

	t.Run("other kinds are unchanged", func(t *testing.T) {
		emitRepo(t)
		h, _ := emitCapture(t, "--type", "handoff", "--area", "x", "the live position")
		emitCapture(t, "--type", "open-item", "--area", "x", "--risk", "low", "--refs", h, "follow-up about the position")
		successor, _ := emitCapture(t, "--type", "handoff", "--area", "x", "--refs", h, "supersedes the position")
		if got := resumeStack(t); !reflect.DeepEqual(got, []string{successor}) {
			t.Errorf("stack = %v, want [%s]", got, successor)
		}
	})
}

// TestRunEmitConclude: --conclude is how a note concludes a handoff, and it
// concludes exactly the handoffs it names. The stored event is the shape --refs
// <handoff> always stored (no new field): the fold reads a note's refs naming a
// handoff as its conclusion.
func TestRunEmitConclude(t *testing.T) {
	t.Run("concludes the handoff and stores the refs shape", func(t *testing.T) {
		emitRepo(t)
		h, _ := emitCapture(t, "--type", "handoff", "--area", "x", "the live position")
		noteID, stderr := emitCapture(t, "--type", "note", "--area", "x", "--conclude", h, "ws complete: PR merged")
		if got := concludesLines(stderr); len(got) != 1 || got[0] != "concludes "+h {
			t.Errorf("concludes lines = %q, want exactly [concludes %s]", got, h)
		}

		events, err := func() ([]event.Event, error) {
			hub, ws, err := resolveContext()
			if err != nil {
				return nil, err
			}
			return event.NewStore(hub, ws.RepoKey).ReadAll()
		}()
		if err != nil {
			t.Fatalf("read log: %v", err)
		}
		got := events[len(events)-1]
		want := event.Event{
			ID: noteID, SchemaVersion: event.SchemaVersion, Type: event.KindNote,
			Workstream: got.Workstream, Area: "x", Refs: []string{h}, TS: got.TS, Body: "ws complete: PR merged",
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("stored event = %+v, want the --refs shape at schema 2 %+v", got, want)
		}
		wantLine, err := event.Marshal(want)
		if err != nil {
			t.Fatalf("marshal: %v", err)
		}
		if lines := strings.Split(strings.TrimSuffix(string(projectLog(t)), "\n"), "\n"); lines[len(lines)-1] != string(wantLine) {
			t.Errorf("stored line = %s, want %s", lines[len(lines)-1], wantLine)
		}

		proj := render.Fold(events)
		if r, ok := proj.Retired[h]; !ok || r.Verb != render.VerbConcluded || r.By != noteID {
			t.Errorf("fold Retired[%s] = %+v, want concluded by %s", h, proj.Retired[h], noteID)
		}
		if got := resumeStack(t); len(got) != 0 {
			t.Errorf("stack = %v, want the position concluded", got)
		}
	})

	t.Run("merges with --refs non-handoffs and de-duplicates", func(t *testing.T) {
		emitRepo(t)
		item, _ := emitCapture(t, "--type", "open-item", "--area", "x", "--risk", "low", "a loose end")
		h, _ := emitCapture(t, "--type", "handoff", "--area", "x", "the live position")
		emitCapture(t, "--type", "note", "--area", "x", "--refs", item, "--conclude", h+","+h, "ws complete")

		hub, ws, err := resolveContext()
		if err != nil {
			t.Fatalf("resolveContext: %v", err)
		}
		events, err := event.NewStore(hub, ws.RepoKey).ReadAll()
		if err != nil {
			t.Fatalf("read log: %v", err)
		}
		if got := events[len(events)-1].Refs; !reflect.DeepEqual(got, []string{item, h}) {
			t.Errorf("stored refs = %v, want [%s %s]", got, item, h)
		}
		if got := resumeStack(t); len(got) != 0 {
			t.Errorf("stack = %v, want the position concluded", got)
		}
	})

	// --conclude alone is the way: a handoff in --refs is refused even when
	// --conclude names it too, with the log untouched.
	t.Run("a ULID in both flags is refused", func(t *testing.T) {
		emitRepo(t)
		h, _ := emitCapture(t, "--type", "handoff", "--area", "x", "the live position")
		code, stderr := emitRefused(t, "--type", "note", "--area", "x", "--refs", h, "--conclude", h, "ws complete")
		if code != 2 || !strings.Contains(stderr, "a note's --refs cannot name a handoff ("+h+")") {
			t.Errorf("exit = %d, stderr = %q; want 2 and the --refs refusal naming %s", code, stderr, h)
		}
		if got := resumeStack(t); !reflect.DeepEqual(got, []string{h}) {
			t.Errorf("stack = %v, want [%s] untouched", got, h)
		}
	})

	t.Run("concludes a dead sibling workstream's handoff", func(t *testing.T) {
		repo := emitRepo(t)
		wtDir := filepath.Join(t.TempDir(), "proj-feature")
		gitRun(t, repo, "worktree", "add", "-q", "-b", "feature", wtDir)
		t.Chdir(wtDir)
		theirs, _ := emitCapture(t, "--type", "handoff", "--area", "x", "sibling workstream position")
		_, siblingWS := foldStacks(t)
		t.Chdir(repo)

		emitCapture(t, "--type", "note", "--area", "x", "--conclude", theirs, "sibling complete")
		if stacks, _ := foldStacks(t); len(stacks[siblingWS]) != 0 {
			t.Errorf("sibling stack = %v, want it concluded from here", stacks[siblingWS])
		}
	})

	// The target must be a handoff the digest still offers as a position. A
	// retired one is a stale or mis-copied ULID, or a close-out that already ran,
	// and concluding it would record a close-out that closed nothing.
	t.Run("a target that is not a live position is refused", func(t *testing.T) {
		emitRepo(t)
		old, _ := emitCapture(t, "--type", "handoff", "--area", "x", "older position")
		live, _ := emitCapture(t, "--type", "handoff", "--area", "x", "--refs", old, "newer position, replaces the older")
		wantMsg := "is not a live position (already concluded or replaced); list live positions with director render, or emit the note without --conclude if this close-out already ran"

		// Superseded.
		code, stderr := emitRefused(t, "--type", "note", "--area", "x", "--conclude", old, "superseded target")
		if code != 2 || !strings.Contains(stderr, "--conclude id "+old+" "+wantMsg) {
			t.Errorf("superseded: exit = %d, stderr = %q; want 2 and the refusal", code, stderr)
		}
		// One live and one retired in the same list: the whole note is refused.
		code, stderr = emitRefused(t, "--type", "note", "--area", "x", "--conclude", live+","+old, "mixed list")
		if code != 2 || !strings.Contains(stderr, "--conclude id "+old+" "+wantMsg) {
			t.Errorf("mixed list: exit = %d, stderr = %q; want 2 and the refusal naming %s", code, stderr, old)
		}
		if got := resumeStack(t); !reflect.DeepEqual(got, []string{live}) {
			t.Fatalf("setup: stack = %v, want [%s] after the refusals", got, live)
		}

		// Concluded: the close-out lands once, a second run is refused.
		emitCapture(t, "--type", "note", "--area", "x", "--conclude", live, "close-out")
		code, stderr = emitRefused(t, "--type", "note", "--area", "x", "--conclude", live, "the close-out again")
		if code != 2 || !strings.Contains(stderr, "--conclude id "+live+" "+wantMsg) {
			t.Errorf("concluded: exit = %d, stderr = %q; want 2 and the refusal", code, stderr)
		}
	})

	t.Run("misuse is refused and appends nothing", func(t *testing.T) {
		emitRepo(t)
		item, _ := emitCapture(t, "--type", "open-item", "--area", "x", "--risk", "low", "a loose end")
		dec, _ := emitCapture(t, "--type", "decision", "--area", "x", "--risk", "low", "a decision")
		n, _ := emitCapture(t, "--type", "note", "--area", "x", "an earlier note")
		h, _ := emitCapture(t, "--type", "handoff", "--area", "x", "the live position")
		unknown, err := id.New()
		if err != nil {
			t.Fatalf("id.New: %v", err)
		}

		for name, tc := range map[string]struct {
			args []string
			want string
		}{
			"on a decision":                     {[]string{"--type", "decision", "--risk", "low", "--conclude", h, "d"}, "--conclude is valid only with --type note"},
			"on an open-item":                   {[]string{"--type", "open-item", "--risk", "low", "--conclude", h, "o"}, "--conclude is valid only with --type note"},
			"on a handoff":                      {[]string{"--type", "handoff", "--conclude", h, "h"}, "--conclude is valid only with --type note"},
			"empty on a decision":               {[]string{"--type", "decision", "--risk", "low", "--conclude", "", "d"}, "--conclude is valid only with --type note"},
			"an open-item id":                   {[]string{"--type", "note", "--conclude", item, "n"}, "is not a handoff (kind: open-item)"},
			"a decision id":                     {[]string{"--type", "note", "--conclude", dec, "n"}, "is not a handoff (kind: decision)"},
			"a note id":                         {[]string{"--type", "note", "--conclude", n, "n"}, "is not a handoff (kind: note)"},
			"an unknown id":                     {[]string{"--type", "note", "--conclude", unknown, "n"}, "is not in this project's log"},
			"a good id and a bad":               {[]string{"--type", "note", "--conclude", h + "," + item, "n"}, "is not a handoff (kind: open-item)"},
			"a malformed id":                    {[]string{"--type", "note", "--conclude", "not-a-ulid", "n"}, `invalid --conclude id "not-a-ulid"`},
			"an empty value":                    {[]string{"--type", "note", "--conclude", "", "n"}, "--conclude needs at least one handoff ULID"},
			"only separators":                   {[]string{"--type", "note", "--conclude", " , ", "n"}, "--conclude needs at least one handoff ULID"},
			"after a stdin body":                {[]string{"--type", "note", "--area", "x", "-", "--conclude", h}, "flag --conclude comes after the body"},
			"after a positional body":           {[]string{"--type", "note", "--area", "x", "wrapped up", "--conclude=" + h}, "flag --conclude comes after the body"},
			"a single-dash flag after the body": {[]string{"--type", "note", "--area", "x", "wrapped up", "-refs", item}, "flag -refs comes after the body"},
		} {
			code, stderr := emitRefused(t, tc.args...)
			if code != 2 {
				t.Errorf("%s: exit = %d, want 2", name, code)
			}
			if !strings.Contains(stderr, tc.want) {
				t.Errorf("%s: stderr lacks %q:\n%s", name, tc.want, stderr)
			}
		}
		if got := resumeStack(t); !reflect.DeepEqual(got, []string{h}) {
			t.Errorf("stack = %v, want the position untouched [%s]", got, h)
		}
	})
}

// TestRunEmitEmptyRiskOrAreaIsRefused: `--risk "$R"` with R unset stored an item
// without its risk and exited 0, so an escalate one never reached the human.
func TestRunEmitEmptyRiskOrAreaIsRefused(t *testing.T) {
	emitRepo(t)
	emitCapture(t, "--type", "note", "--area", "x", "so the log is not empty")
	healthBefore := healthLogText(t)
	for _, typ := range []string{"decision", "open-item", "handoff", "note"} {
		for flag, want := range map[string]string{
			"--risk": "emit: --risk is empty: give low or escalate on a decision or an open-item, or leave the flag out\n",
			"--area": "emit: --area is empty: give a tag, or leave the flag out\n",
		} {
			for _, given := range [][]string{{flag, ""}, {flag + "="}, {flag, " "}} {
				args := append(append([]string{"--type", typ}, given...), "a body")
				if code, stderr := emitRefused(t, args...); code != 2 || stderr != want {
					t.Errorf("emit %q: exit %d stderr %q, want 2 and %q", args, code, stderr, want)
				}
			}
		}
	}
	if got := healthLogText(t); got != healthBefore {
		t.Errorf("a refused emit wrote to the health log:\nbefore: %q\nafter:  %q", healthBefore, got)
	}
	id, _ := emitCapture(t, "--type", "open-item", "neither flag")
	if e := storedEvent(t, id); e.Risk != "" || e.Area != "" {
		t.Errorf("stored risk %q area %q, want none when the flags are left out", e.Risk, e.Area)
	}
}

// TestRunEmitEmptyRefsIsRefused: --refs passed with no id in it (an unset shell
// variable, `--refs "$POS"`) must fail loudly on every event type, as an empty
// --conclude and an empty --workstream do. Left alone it stores a root, or an
// event without its links, and exits 0 with the intent lost. Passing no --refs at
// all stays valid.
func TestRunEmitEmptyRefsIsRefused(t *testing.T) {
	types := map[string][]string{
		"handoff":   {"--type", "handoff", "--area", "x"},
		"decision":  {"--type", "decision", "--area", "x", "--risk", "low"},
		"open-item": {"--type", "open-item", "--area", "x", "--risk", "low"},
		"note":      {"--type", "note", "--area", "x"},
	}
	values := map[string]string{
		"empty":               "",
		"a space":             " ",
		"a comma":             ",",
		"commas and spaces":   " , ,, ",
		"a tab and a newline": "\t\n",
	}
	for typ, base := range types {
		for name, value := range values {
			t.Run(typ+", "+name, func(t *testing.T) {
				emitRepo(t)
				emitCapture(t, "--type", "handoff", "--area", "x", "a live position, so the log is not empty")
				healthBefore := healthLogText(t)

				args := append(append([]string(nil), base...), "--refs", value, "a body")
				code, stderr := emitRefused(t, args...)
				if code != 2 {
					t.Errorf("exit = %d, want 2 (usage)", code)
				}
				if want := "emit: --refs needs at least one ULID\n"; stderr != want {
					t.Errorf("stderr = %q, want %q", stderr, want)
				}
				if got := healthLogText(t); got != healthBefore {
					t.Errorf("a refused emit wrote to the health log:\nbefore: %q\nafter:  %q", healthBefore, got)
				}
			})
		}
	}

	t.Run("an empty --refs beside a --conclude is refused as well", func(t *testing.T) {
		emitRepo(t)
		h, _ := emitCapture(t, "--type", "handoff", "--area", "x", "the live position")
		code, stderr := emitRefused(t, "--type", "note", "--area", "x", "--refs", "", "--conclude", h, "ws complete")
		if code != 2 || stderr != "emit: --refs needs at least one ULID\n" {
			t.Errorf("exit = %d, stderr = %q; want 2 and the --refs refusal", code, stderr)
		}
		if got := resumeStack(t); !reflect.DeepEqual(got, []string{h}) {
			t.Errorf("stack = %v, want the position untouched [%s]", got, h)
		}
	})

	t.Run("no --refs at all is still a root", func(t *testing.T) {
		emitRepo(t)
		newID, _ := emitCapture(t, "--type", "handoff", "--area", "x", "new work")
		if got := storedEvent(t, newID).Refs; len(got) != 0 {
			t.Errorf("stored refs = %v, want none", got)
		}
	})
}

// TestRunEmitNoteRefsFailClosed: with the log unreadable, a note's refs cannot be
// told from a conclusion, and a wrong guess silently destroys positions, so a
// note whose --refs or --conclude names any ULID is refused (exit 1) instead of
// appended.
// Everything else about the write path stays available.
func TestRunEmitNoteRefsFailClosed(t *testing.T) {
	t.Run("a corrupt log", func(t *testing.T) {
		emitRepo(t)
		h, _ := emitCapture(t, "--type", "handoff", "--area", "x", "the live position")
		hub, ws, err := resolveContext()
		if err != nil {
			t.Fatalf("resolveContext: %v", err)
		}
		f, err := os.OpenFile(event.NewStore(hub, ws.RepoKey).Path(), os.O_APPEND|os.O_WRONLY, 0o644)
		if err != nil {
			t.Fatalf("open log: %v", err)
		}
		if _, err := f.WriteString("this line is not an event\n"); err != nil {
			t.Fatalf("corrupt log: %v", err)
		}
		f.Close()

		for name, flags := range map[string][]string{
			"--conclude": {"--conclude", h},
			"--refs":     {"--refs", h},
		} {
			code, stderr := emitRefused(t, append([]string{"--type", "note", "--area", "x"}, append(flags, "note over a corrupt log")...)...)
			if code != 1 {
				t.Errorf("%s: exit = %d, want 1", name, code)
			}
			if !strings.Contains(stderr, "cannot read this project's log to vet the note's "+name) {
				t.Errorf("%s: stderr must say the log could not be read:\n%s", name, stderr)
			}
			// The refusal must leave a way forward: the harmless option, and the one
			// that needs the log fixed first.
			for _, want := range []string{"drop " + name + " and cite the ULIDs in its body", "to conclude, fix what the read error reports first"} {
				if !strings.Contains(stderr, want) {
					t.Errorf("%s: stderr lacks the next step %q:\n%s", name, want, stderr)
				}
			}
		}

		// A note with no refs has nothing to vet, and still lands.
		emitCapture(t, "--type", "note", "--area", "x", "no refs, nothing to vet")
	})

	t.Run("a log without read permission", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("chmod permission bits do not gate reads on Windows")
		}
		if os.Geteuid() == 0 {
			t.Skip("root bypasses the permission bits this case needs")
		}
		emitRepo(t)
		h, _ := emitCapture(t, "--type", "handoff", "--area", "x", "the live position")
		hub, ws, err := resolveContext()
		if err != nil {
			t.Fatalf("resolveContext: %v", err)
		}
		logPath := event.NewStore(hub, ws.RepoKey).Path()
		before, err := os.ReadFile(logPath)
		if err != nil {
			t.Fatalf("read log: %v", err)
		}
		if err := os.Chmod(logPath, 0o200); err != nil {
			t.Fatalf("chmod log: %v", err)
		}
		t.Cleanup(func() { os.Chmod(logPath, 0o644) })

		var code int
		stdout, stderr := captureStreams(t, func() {
			code = runEmit([]string{"--type", "note", "--area", "x", "--conclude", h, "concluding with the log unreadable"})
		})
		if code != 1 || stdout != "" || !strings.Contains(stderr, "cannot read this project's log") {
			t.Errorf("exit = %d, stdout = %q, stderr = %q; want exit 1, no ULID, the unreadable-log refusal", code, stdout, stderr)
		}
		os.Chmod(logPath, 0o644)
		if after, err := os.ReadFile(logPath); err != nil || string(after) != string(before) {
			t.Errorf("the refused note appended to the log (err = %v):\nbefore: %q\nafter:  %q", err, before, after)
		}
	})
}

// TestRunEmitFlagAfterBody: Go's flag parsing stops at the first non-flag, so a
// flag written after the body used to be swallowed into it ("- --conclude H"
// became the literal body, stdin was left unread, the exit was 0, and nothing
// was concluded). A positional token that IS one of emit's flags is refused;
// a body that merely contains flag text is one token and stays a body.
func TestRunEmitFlagAfterBody(t *testing.T) {
	emitRepo(t)
	for name, tc := range map[string]struct {
		words []string
		body  string
	}{
		"flags inside a quoted body":           {[]string{"ran with --refs and --conclude in prose"}, "ran with --refs and --conclude in prose"},
		"a dashed word after the body starts":  {[]string{"dropped to", "-5", "degrees"}, "dropped to -5 degrees"},
		"an undefined flag-like word after it": {[]string{"output was", "--verbose"}, "output was --verbose"},
	} {
		newID, _ := emitCapture(t, append([]string{"--type", "note", "--area", "x"}, tc.words...)...)
		shown, _ := captureStreams(t, func() { runShow([]string{newID}) })
		if !strings.Contains(shown, tc.body) {
			t.Errorf("%s: show = %q, want the body %q verbatim", name, shown, tc.body)
		}
	}
}

// TestRunEmitRepeatedFlag: the stdlib string flag keeps the LAST value, so a
// repeated --conclude silently concluded only the final handoff. Both list flags
// fail at parse instead.
func TestRunEmitRepeatedFlag(t *testing.T) {
	emitRepo(t)
	item, _ := emitCapture(t, "--type", "open-item", "--area", "x", "--risk", "low", "a loose end")
	h1, _ := emitCapture(t, "--type", "handoff", "--area", "x", "one position")
	h2, _ := emitCapture(t, "--type", "handoff", "--area", "x", "--refs", h1, "another position")

	for name, args := range map[string][]string{
		"--conclude": {"--type", "note", "--area", "x", "--conclude", h1, "--conclude", h2, "twice"},
		"--refs":     {"--type", "note", "--area", "x", "--refs", item, "--refs", item, "twice"},
	} {
		code, stderr := emitRefused(t, args...)
		if code != 2 {
			t.Errorf("%s: exit = %d, want 2", name, code)
		}
		if want := name + " given twice; pass one comma-separated list"; !strings.Contains(stderr, want) {
			t.Errorf("%s: stderr lacks %q:\n%s", name, want, stderr)
		}
	}
	if got := resumeStack(t); !reflect.DeepEqual(got, []string{h2}) {
		t.Errorf("stack = %v, want [%s] untouched", got, h2)
	}
}

// TestRunEmitNoteRefsClassifyLikeTheFold: an id is a handoff if ANY line
// carrying it is one (fold.go:268), and the fold tolerates a reused id. The
// gate follows that rule, not the kind of the id's last line, so a note cannot
// slip a handoff past it through a duplicate-id log.
func TestRunEmitNoteRefsClassifyLikeTheFold(t *testing.T) {
	emitRepo(t)
	h, _ := emitCapture(t, "--type", "handoff", "--area", "x", "the live position")
	hub, ws, err := resolveContext()
	if err != nil {
		t.Fatalf("resolveContext: %v", err)
	}
	store := event.NewStore(hub, ws.RepoKey)
	// A later NOTE line reusing the handoff's id (a hand-edited log, or one
	// written before Append's duplicate guard).
	dup, err := event.Marshal(event.Event{ID: h, SchemaVersion: event.SchemaV1, Type: event.KindNote, Workstream: ws.ID, Area: "x", Body: "reuses the handoff's id"})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	f, err := os.OpenFile(store.Path(), os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		t.Fatalf("open log: %v", err)
	}
	if _, err := f.Write(append(dup, '\n')); err != nil {
		t.Fatalf("append duplicate: %v", err)
	}
	f.Close()

	// The premise: the fold still reads that id as a handoff a note concludes.
	events, err := store.ReadAll()
	if err != nil {
		t.Fatalf("read log: %v", err)
	}
	probe, err := id.New()
	if err != nil {
		t.Fatalf("id.New: %v", err)
	}
	folded := render.Fold(append(events, event.Event{ID: probe, SchemaVersion: event.SchemaV1, Type: event.KindNote, Workstream: ws.ID, Refs: []string{h}, Body: "probe"}))
	if r := folded.Retired[h]; r.Verb != render.VerbConcluded {
		t.Fatalf("premise: fold Retired[%s] = %+v, want concluded", h, r)
	}

	if _, stderr := emitRefused(t, "--type", "note", "--area", "x", "--refs", h, "links the duplicated id"); !strings.Contains(stderr, "("+h+")") {
		t.Errorf("--refs on the duplicated id must be refused naming %s:\n%s", h, stderr)
	}
	emitCapture(t, "--type", "note", "--area", "x", "--conclude", h, "concludes the duplicated id")
	if got := resumeStack(t); len(got) != 0 {
		t.Errorf("stack = %v, want the handoff concluded", got)
	}
}

// TestCompleteCommandTemplateIsAcceptedByEmit (C22) runs the two note shapes
// the embedded /director:complete command tells an agent to emit, with and
// without --conclude, through emit's real flag parsing and gate, with their
// placeholders filled. If a later edit makes either shape something emit
// refuses (the way a handoff in a note's --refs is), the close-out would break
// for every harness at once, and only a model would notice. The embedded file
// is read from its source path: it is the single source the four harness
// renderings copy. The without-conclude shape is the first with its
// --conclude flag taken out ("the same note without --conclude" in the text).
func TestCompleteCommandTemplateIsAcceptedByEmit(t *testing.T) {
	src, err := os.ReadFile(filepath.Join("..", "..", "internal", "install", "commands", "complete.md"))
	if err != nil {
		t.Fatalf("read complete.md: %v", err)
	}
	var tmpl string
	for _, span := range strings.Split(string(src), "`") {
		if strings.HasPrefix(span, "director emit --type note") {
			tmpl = span
			break
		}
	}
	if tmpl == "" {
		t.Fatal("complete.md has no `director emit --type note ...` template line")
	}
	const concludeFlag = " --conclude <those live ULIDs>"
	if !strings.Contains(tmpl, concludeFlag) || !strings.Contains(tmpl, "--workstream <target>") {
		t.Fatalf("template %q must name --workstream <target> and%s", tmpl, concludeFlag)
	}
	shapes := []struct {
		name, tmpl string
		concludes  bool
	}{
		{"with --conclude", tmpl, true},
		{"without --conclude", strings.Replace(tmpl, concludeFlag, "", 1), false},
	}

	const target = "closeout-target"
	for _, sh := range shapes {
		t.Run(sh.name, func(t *testing.T) {
			emitRepo(t)
			h, _ := emitCapture(t, "--type", "handoff", "--area", "x", "--workstream", target, "the live position")
			other, _ := emitCapture(t, "--type", "handoff", "--area", "x", "--workstream", "another-line", "another line's position")

			filled := strings.NewReplacer("<subsystem>", "x", "<target>", target, "<those live ULIDs>", h).Replace(sh.tmpl)
			fields := strings.Fields(filled)
			if len(fields) < 4 || fields[0] != "director" || fields[1] != "emit" || fields[len(fields)-1] != "-" {
				t.Fatalf("template %q is not `director emit <flags> -`", filled)
			}
			if strings.Contains(filled, "<") {
				t.Fatalf("template %q has a placeholder this test does not fill", filled)
			}

			orig := os.Stdin
			t.Cleanup(func() { os.Stdin = orig })
			r, w := mustPipe(t)
			if _, err := w.WriteString(target + " complete: PR #1 merged\n"); err != nil {
				t.Fatal(err)
			}
			w.Close()
			os.Stdin = r
			emitCapture(t, fields[2:]...)

			stacks, _ := foldStacks(t)
			want := []string{h}
			if sh.concludes {
				want = nil
			}
			if got := stacks[target]; !slices.Equal(got, want) {
				t.Errorf("[%s] positions after the note = %v, want %v", target, got, want)
			}
			if got := stacks["another-line"]; !slices.Equal(got, []string{other}) {
				t.Errorf("another workstream's position must stay live, got %v", got)
			}
		})
	}
}

// captureStreams runs fn with BOTH os.Stdout and os.Stderr redirected to pipes
// and returns what each received. The CLI verbs print with fmt.Print/Fprint to
// the real fds, so tests asserting on output need them swapped, not a passed
// writer — and emit splits its output across the two, so both must be swapped at
// once to see the split.
func captureStreams(t *testing.T, fn func()) (stdout, stderr string) {
	t.Helper()
	origOut, origErr := os.Stdout, os.Stderr
	outR, outW := mustPipe(t)
	errR, errW := mustPipe(t)
	os.Stdout, os.Stderr = outW, errW
	outDone, errDone := drainPipe(outR), drainPipe(errR)
	// Deferred so the fds are restored, the writers closed, and the drain
	// goroutines collected even when fn panics mid-capture.
	defer func() {
		os.Stdout, os.Stderr = origOut, origErr
		outW.Close()
		errW.Close()
		stdout, stderr = <-outDone, <-errDone
	}()
	fn()
	return
}

func mustPipe(t *testing.T) (*os.File, *os.File) {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	return r, w
}

// drainPipe reads r to EOF in the background so a writer that fills the pipe
// buffer never blocks fn.
func drainPipe(r *os.File) <-chan string {
	done := make(chan string, 1)
	go func() {
		var b strings.Builder
		buf := make([]byte, 4096)
		for {
			n, err := r.Read(buf)
			b.Write(buf[:n])
			if err != nil {
				break
			}
		}
		r.Close()
		done <- b.String()
	}()
	return done
}
