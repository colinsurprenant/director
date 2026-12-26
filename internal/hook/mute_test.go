package hook

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/colinsurprenant/director/internal/event"
	"github.com/colinsurprenant/director/internal/id"
)

// mute_test.go pins the two stateless mutes (a subagent, a Claude Code
// print-mode run), the newer-schema preamble, and the cases of the identity
// spec's section 9.3 that state them: K4, K5, K15, K17, K18 and C17(d).
//
// Every test here starts from the environment TestMain left: DIRECTOR_DISABLE,
// the two attendance variables and the nudge settings cleared. A test that needs
// one sets it with t.Setenv, after seeding whatever must come from an attended
// session.

// --- helpers ----------------------------------------------------------------

// envVal is a variable that is either set to a value (the empty string
// included) or absent: the print-mode rule tells "absent" and "empty" apart in
// neither direction, and the cases say which they mean.
type envVal struct {
	v   string
	set bool
}

func val(v string) envVal { return envVal{v: v, set: true} }

var unset = envVal{}

// setEnv sets key for the rest of the test, or removes it for the rest of the
// test: t.Setenv registers the restore, os.Unsetenv then removes the variable.
func setEnv(t *testing.T, key string, e envVal) {
	t.Helper()
	t.Setenv(key, e.v)
	if !e.set {
		if err := os.Unsetenv(key); err != nil {
			t.Fatal(err)
		}
	}
}

// printPair sets the two variables of a Claude Code print-mode run.
func printPair(t *testing.T) {
	t.Helper()
	t.Setenv("CLAUDE_CODE_SESSION_ATTENDED", "0")
	t.Setenv("CLAUDE_CODE_ENTRYPOINT", "sdk-cli")
}

// payloadJSON builds a hook payload. An empty session omits session_id; each
// extra is one raw `"key":value` member.
func payloadJSON(hookEvent, session, cwd string, extra ...string) string {
	parts := []string{`"hook_event_name":` + jsonString(hookEvent), `"cwd":` + jsonString(cwd)}
	if session != "" {
		parts = append(parts, `"session_id":`+jsonString(session))
	}
	parts = append(parts, extra...)
	return "{" + strings.Join(parts, ",") + "}"
}

func startJSON(session, cwd, source string, extra ...string) string {
	return payloadJSON("SessionStart", session, cwd, append([]string{`"source":` + jsonString(source)}, extra...)...)
}

func toolJSON(session, cwd, transcript string, extra ...string) string {
	fields := append([]string{`"tool_name":"Bash"`}, extra...)
	if transcript != "" {
		fields = append(fields, `"transcript_path":`+jsonString(transcript))
	}
	return payloadJSON("PostToolUse", session, cwd, fields...)
}

func stopJSON(session, cwd, transcript string, active bool, extra ...string) string {
	flag := "false"
	if active {
		flag = "true"
	}
	fields := append([]string{`"stop_hook_active":` + flag}, extra...)
	if transcript != "" {
		fields = append(fields, `"transcript_path":`+jsonString(transcript))
	}
	return payloadJSON("Stop", session, cwd, fields...)
}

func endJSON(session, cwd string, extra ...string) string {
	return payloadJSON("SessionEnd", session, cwd, append([]string{`"reason":"prompt_input_exit"`}, extra...)...)
}

// muteFixture is a hub holding an adopted repo, so an unmuted SessionStart
// injects and registers a row, and a transcript that makes every unmuted hook
// act: its last assistant record is decision-like and reports ~200k context
// tokens, so the guard blocks and the handoff nudge fires.
type muteFixture struct {
	hub        string
	repo       string
	wsID       string
	transcript string
	plain      string // a transcript whose last turn the guard allows
}

func newMuteFixture(t *testing.T) muteFixture {
	t.Helper()
	hub := t.TempDir()
	repo := gitRepo(t, "widget", "main")
	ws := mustResolve(t, repo)
	adoptRepo(t, hub, ws.RepoKey)
	usage := `"usage":{"input_tokens":2,"cache_creation_input_tokens":3,"cache_read_input_tokens":199995}`
	loud := `{"type":"assistant","message":{"content":[{"type":"text","text":"I've decided to use NDJSON. The plan is to ship it next."}],` + usage + `}}`
	quiet := `{"type":"assistant","message":{"content":[{"type":"text","text":"Here is the file you asked for."}],` + usage + `}}`
	return muteFixture{
		hub: hub, repo: repo, wsID: ws.ID,
		transcript: writeTranscript(t, userLine("go"), loud),
		plain:      writeTranscript(t, userLine("go"), quiet),
	}
}

// seedAttended runs an unmuted SessionStart for session and checks that it
// registered the row.
func (f muteFixture) seedAttended(t *testing.T, session string) {
	t.Helper()
	var out bytes.Buffer
	if code := Dispatch(EventSessionStart, strings.NewReader(startJSON(session, f.repo, "startup")), &out, f.hub); code != 0 {
		t.Fatalf("seed: exit %d", code)
	}
	if out.Len() == 0 || !fleetRowExists(t, f.hub, f.wsID) {
		t.Fatalf("seed: an attended start must inject and register a row (out %d bytes)", out.Len())
	}
}

// run dispatches one payload and returns its output, failing on a non-zero exit.
func (f muteFixture) run(t *testing.T, hookEvent, payload string) string {
	t.Helper()
	var out bytes.Buffer
	if code := Dispatch(hookEvent, strings.NewReader(payload), &out, f.hub); code != 0 {
		t.Fatalf("%s: exit %d, want 0", hookEvent, code)
	}
	return out.String()
}

func changedFiles(before, after map[string]string) []string {
	var names []string
	for k, v := range after {
		if old, ok := before[k]; !ok || old != v {
			names = append(names, k)
		}
	}
	for k := range before {
		if _, ok := after[k]; !ok {
			names = append(names, k)
		}
	}
	sort.Strings(names)
	return names
}

// causes are the two ways a hook is muted: the signal in the payload, or the
// environment pair the run carries.
var muteCauses = []struct {
	name   string
	reason string
	extra  []string // payload members carrying the signal
	pair   bool     // the print-mode pair is exported for the run
}{
	{"subagent", "subagent", []string{`"agent_id":"agent-7"`, `"agent_type":"general-purpose"`}, false},
	{"claude print mode", "claude print mode", nil, true},
}

// --- K4: the mutes gate every hook -------------------------------------------

// TestMutedHooksTouchNothing is K4: for each hook and each cause, a control run
// of the same payload without the signal acts (so the muted run is not vacuous),
// and the muted run exits 0, prints nothing and leaves the whole hub, fleet row,
// health log, tool counter and nudge marker included, byte for byte as it was.
// The one exception is a subagent's PostToolUse, which refreshes its parent's
// fleet row (subagentRefreshesRow): there that row may be rewritten, and nothing
// else in the hub may change, so no counter, nudge marker or health line appears.
func TestMutedHooksTouchNothing(t *testing.T) {
	const sid = "s-real"
	cases := []struct {
		name                 string
		event                string
		env                  map[string]string
		subagentRefreshesRow bool // a subagent's call may rewrite the parent's row, and only that
		payload              func(f muteFixture, extra []string) string
		control              func(t *testing.T, f muteFixture, out string, before, after map[string]string)
	}{
		{
			name: "posttooluse flush nudge", event: EventPostToolUse,
			env:                  map[string]string{"DIRECTOR_FLUSH_NUDGE_EVERY": "1"},
			subagentRefreshesRow: true,
			payload:              func(f muteFixture, extra []string) string { return toolJSON(sid, f.repo, "", extra...) },
			control: func(t *testing.T, f muteFixture, out string, before, after map[string]string) {
				if !strings.Contains(out, "director emit") {
					t.Errorf("control: want the flush nudge, got %q", out)
				}
				if _, ok := after[filepath.Join("health", "posttooluse."+sid+".count")]; !ok {
					t.Error("control: want the tool counter file")
				}
				var fleetChanged bool
				for _, n := range changedFiles(before, after) {
					fleetChanged = fleetChanged || strings.HasPrefix(n, "fleet"+string(filepath.Separator))
				}
				if !fleetChanged {
					t.Error("control: want the heartbeat to rewrite the fleet row")
				}
			},
		},
		{
			name: "posttooluse handoff nudge", event: EventPostToolUse,
			env:                  map[string]string{handoffNudgeEnv: "100000"},
			subagentRefreshesRow: true,
			payload:              func(f muteFixture, extra []string) string { return toolJSON(sid, f.repo, f.transcript, extra...) },
			control: func(t *testing.T, f muteFixture, out string, before, after map[string]string) {
				if !strings.Contains(out, "/director:handoff") {
					t.Errorf("control: want the handoff nudge, got %q", out)
				}
				if _, ok := after[filepath.Join("health", "handoffnudge."+sid+".mark")]; !ok {
					t.Error("control: want the nudge marker")
				}
			},
		},
		{
			name: "stop emit-guard block", event: EventStop,
			payload: func(f muteFixture, extra []string) string {
				return stopJSON(sid, f.repo, f.transcript, false, extra...)
			},
			control: func(t *testing.T, f muteFixture, out string, before, after map[string]string) {
				if !strings.Contains(out, `"decision":"block"`) {
					t.Errorf("control: want the guard to block, got %q", out)
				}
			},
		},
		{
			name: "stop allow archives", event: EventStop,
			payload: func(f muteFixture, extra []string) string { return stopJSON(sid, f.repo, f.plain, false, extra...) },
			control: func(t *testing.T, f muteFixture, out string, before, after map[string]string) {
				if fleetRowExists(t, f.hub, f.wsID) || !fleetArchivedRowExists(t, f.hub, f.wsID) {
					t.Error("control: want the row archived")
				}
			},
		},
		{
			name: "stop loop guard archives", event: EventStop,
			payload: func(f muteFixture, extra []string) string { return stopJSON(sid, f.repo, f.transcript, true, extra...) },
			control: func(t *testing.T, f muteFixture, out string, before, after map[string]string) {
				if fleetRowExists(t, f.hub, f.wsID) || !fleetArchivedRowExists(t, f.hub, f.wsID) {
					t.Error("control: want the row archived")
				}
			},
		},
		{
			name: "sessionend archives", event: EventSessionEnd,
			payload: func(f muteFixture, extra []string) string { return endJSON(sid, f.repo, extra...) },
			control: func(t *testing.T, f muteFixture, out string, before, after map[string]string) {
				if fleetRowExists(t, f.hub, f.wsID) || !fleetArchivedRowExists(t, f.hub, f.wsID) {
					t.Error("control: want the row archived")
				}
			},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			setup := func(t *testing.T) muteFixture {
				f := newMuteFixture(t)
				f.seedAttended(t, sid)
				for k, v := range c.env {
					t.Setenv(k, v)
				}
				return f
			}
			t.Run("control", func(t *testing.T) {
				f := setup(t)
				before := hubSnapshot(t, f.hub)
				out := f.run(t, c.event, c.payload(f, nil))
				after := hubSnapshot(t, f.hub)
				if maps.Equal(before, after) {
					t.Fatal("control: the unmuted hook changed nothing")
				}
				c.control(t, f, out, before, after)
			})
			for _, cause := range muteCauses {
				t.Run(cause.name, func(t *testing.T) {
					f := setup(t)
					if cause.pair {
						printPair(t)
					}
					before := hubSnapshot(t, f.hub)
					if out := f.run(t, c.event, c.payload(f, cause.extra)); out != "" {
						t.Errorf("muted hook wrote %q", out)
					}
					after := hubSnapshot(t, f.hub)
					if cause.reason == muteSubagent && c.subagentRefreshesRow {
						changed := changedFiles(before, after)
						if len(changed) == 0 {
							t.Error("a subagent's call must refresh its parent's fleet row")
						}
						for _, n := range changed {
							if filepath.Dir(n) != "fleet" {
								t.Errorf("a subagent's call changed %s: only the parent's live fleet row may change", n)
							}
						}
					} else if !maps.Equal(before, after) {
						t.Errorf("muted hook changed the hub: %v", changedFiles(before, after))
					}
				})
			}
		})
	}
}

// --- K5: the muted SessionStart ---------------------------------------------

// TestMutedSessionStartLogsItsReasonAndNothingElse is K5: a muted SessionStart
// injects nothing, writes no fleet row, and leaves exactly one health line,
// `muted: <reason>`, at every source. The control (the same start unmuted)
// injects and registers a row.
func TestMutedSessionStartLogsItsReasonAndNothingElse(t *testing.T) {
	t.Run("control", func(t *testing.T) {
		f := newMuteFixture(t)
		if out := f.run(t, EventSessionStart, startJSON("s-real", f.repo, "startup")); out == "" || !fleetRowExists(t, f.hub, f.wsID) {
			t.Fatalf("control: an unmuted start must inject and register (out %d bytes)", len(out))
		}
	})
	for _, cause := range muteCauses {
		for _, source := range []string{"startup", "resume", "clear", "compact"} {
			t.Run(cause.name+"/"+source, func(t *testing.T) {
				f := newMuteFixture(t)
				if cause.pair {
					printPair(t)
				}
				if out := f.run(t, EventSessionStart, startJSON("s-real", f.repo, source, cause.extra...)); out != "" {
					t.Errorf("muted start injected %q", out)
				}
				for name := range hubSnapshot(t, f.hub) {
					if strings.HasPrefix(name, "fleet") {
						t.Errorf("muted start wrote a fleet file: %s", name)
					}
				}
				if fleetRowExists(t, f.hub, f.wsID) {
					t.Error("muted start registered a fleet row")
				}
				wantMuted(t, readHealth(t, f.hub), "s-real", cause.reason)
			})
		}
	}
	t.Run("the subagent signal wins when both apply", func(t *testing.T) {
		f := newMuteFixture(t)
		printPair(t)
		f.run(t, EventSessionStart, startJSON("s-real", f.repo, "startup", `"agent_id":"agent-7"`))
		wantMuted(t, readHealth(t, f.hub), "s-real", "subagent")
	})
	t.Run("a muted start never resolves identity", func(t *testing.T) {
		// Outside any repository an unmuted start logs a resolve failure; a muted
		// one must reach nothing but its own line.
		hub := t.TempDir()
		cwd := t.TempDir()
		var out bytes.Buffer
		Dispatch(EventSessionStart, strings.NewReader(startJSON("s-real", cwd, "startup", `"agent_id":"agent-7"`)), &out, hub)
		if out.Len() != 0 {
			t.Errorf("muted start wrote %q", out.String())
		}
		wantMuted(t, readHealth(t, hub), "s-real", "subagent")
	})
}

// wantMuted asserts the health log is exactly one SessionStart line, ok, for
// session, whose detail is `muted: <reason>`.
func wantMuted(t *testing.T, health, session, reason string) {
	t.Helper()
	lines := strings.Split(strings.TrimRight(health, "\n"), "\n")
	if len(lines) != 1 || lines[0] == "" {
		t.Fatalf("want exactly one health line, got %d:\n%s", len(lines), health)
	}
	_, ev, detail, ok := ParseHealthLine(lines[0])
	if !ok || ev != EventSessionStart || detail != MutedPrefix+reason {
		t.Errorf("health line = %q (parsed event %q, detail %q, ok %t), want a sessionstart line with detail %q", lines[0], ev, detail, ok, MutedPrefix+reason)
	}
	if !strings.Contains(lines[0], "\tok=true\tsession="+session+"\t") {
		t.Errorf("health line %q must be ok=true and name session %q", lines[0], session)
	}
}

// --- K15: the print-mode rule, decided per hook -------------------------------

// TestPrintModePairMutesOnlyTheExactPair: with the pair the start is muted (K5
// covers every source); every other combination of the two variables leaves the
// hooks working, under no trim and no case fold, and the pair under another
// flavor is unmuted.
func TestPrintModePairMutesOnlyTheExactPair(t *testing.T) {
	// A start is unmuted when it injects, registers a row and logs no mute; the
	// SessionEnd that follows then archives it.
	unmuted := func(t *testing.T, f muteFixture, payload string) {
		t.Helper()
		if out := f.run(t, EventSessionStart, payload); out == "" {
			t.Error("an unmuted start must inject")
		}
		if !fleetRowExists(t, f.hub, f.wsID) {
			t.Error("an unmuted start must register the row")
		}
		if strings.Contains(readHealth(t, f.hub), MutedPrefix) {
			t.Errorf("an unmuted start must log no mute:\n%s", readHealth(t, f.hub))
		}
	}

	combos := []struct {
		name     string
		attended envVal
		entry    envVal
	}{
		{"0 with cli (the observed /fork side copy)", val("0"), val("cli")},
		{"0 with sdk-ts", val("0"), val("sdk-ts")},
		{"0 with the entrypoint absent", val("0"), unset},
		{"0 with the entrypoint empty", val("0"), val("")},
		{"1 with sdk-cli", val("1"), val("sdk-cli")},
		{"attendance absent with sdk-cli", unset, val("sdk-cli")},
		{"attendance empty with sdk-cli", val(""), val("sdk-cli")},
		{"both absent", unset, unset},
		{"both empty", val(""), val("")},
		{"attendance padded: no trim", val("0 "), val("sdk-cli")},
		{"entrypoint padded: no trim", val("0"), val(" sdk-cli")},
		{"entrypoint upper case: no case fold", val("0"), val("SDK-CLI")},
	}
	for _, c := range combos {
		t.Run("unmuted: "+c.name, func(t *testing.T) {
			f := newMuteFixture(t)
			setEnv(t, "CLAUDE_CODE_SESSION_ATTENDED", c.attended)
			setEnv(t, "CLAUDE_CODE_ENTRYPOINT", c.entry)
			unmuted(t, f, startJSON("s-real", f.repo, "startup"))
			f.run(t, EventSessionEnd, endJSON("s-real", f.repo))
			if fleetRowExists(t, f.hub, f.wsID) {
				t.Error("an unmuted SessionEnd must archive the row")
			}
		})
	}

	otherFlavors := []struct {
		name  string
		env   map[string]string
		extra func(f muteFixture) []string
	}{
		{"opencode (the agent field)", nil, func(muteFixture) []string { return []string{`"agent":"opencode"`} }},
		{"codex (a rollout transcript)", nil, func(muteFixture) []string {
			return []string{`"transcript_path":` + jsonString("/home/u/.codex/sessions/2026/11/26/rollout-2026-11-26T00-00-00-synthetic.jsonl")}
		}},
		{"codex (DIRECTOR_HOOK_AGENT)", map[string]string{hookAgentEnv: "codex"}, func(muteFixture) []string { return nil }},
		{"copilot (DIRECTOR_HOOK_AGENT)", map[string]string{hookAgentEnv: "copilot"}, func(muteFixture) []string { return nil }},
	}
	for _, c := range otherFlavors {
		t.Run("the pair under another flavor is unmuted: "+c.name, func(t *testing.T) {
			f := newMuteFixture(t)
			printPair(t)
			for k, v := range c.env {
				t.Setenv(k, v)
			}
			unmuted(t, f, startJSON("s-real", f.repo, "startup", c.extra(f)...))
		})
	}
}

// TestPrintModePairOneIDTwoProcesses is the last bullet of K15: an attended
// session and a `claude -p --resume` of it share one session id. The attended
// start registers the row; every hook of the print-mode process leaves the row
// neither re-registered nor archived, a SessionEnd included; and the next
// attended PostToolUse heartbeats as usual.
func TestPrintModePairOneIDTwoProcesses(t *testing.T) {
	const sid = "s-shared"
	f := newMuteFixture(t)
	f.seedAttended(t, sid)
	before := hubSnapshot(t, f.hub)

	t.Run("the print-mode process", func(t *testing.T) {
		printPair(t)
		t.Setenv("DIRECTOR_FLUSH_NUDGE_EVERY", "1")
		t.Setenv(handoffNudgeEnv, "100000")
		for _, source := range []string{"startup", "resume", "clear", "compact"} {
			if out := f.run(t, EventSessionStart, startJSON(sid, f.repo, source)); out != "" {
				t.Errorf("muted %s start injected %q", source, out)
			}
		}
		if out := f.run(t, EventPostToolUse, toolJSON(sid, f.repo, f.transcript)); out != "" {
			t.Errorf("muted PostToolUse wrote %q", out)
		}
		if out := f.run(t, EventStop, stopJSON(sid, f.repo, f.plain, false)); out != "" {
			t.Errorf("muted allowed Stop wrote %q", out)
		}
		if out := f.run(t, EventStop, stopJSON(sid, f.repo, f.transcript, false)); out != "" {
			t.Errorf("muted guard-armed Stop wrote %q", out)
		}
		if out := f.run(t, EventSessionEnd, endJSON(sid, f.repo)); out != "" {
			t.Errorf("muted SessionEnd wrote %q", out)
		}
	})

	after := hubSnapshot(t, f.hub)
	if changed := changedFiles(before, after); len(changed) != 1 || changed[0] != filepath.Join("health", "hook.log") {
		t.Fatalf("the print-mode process may only add its muted start lines to the health log; changed: %v", changed)
	}
	if got := strings.Count(after[filepath.Join("health", "hook.log")], MutedPrefix+"claude print mode"); got != 4 {
		t.Errorf("want 4 muted-start lines (one per source), got %d", got)
	}
	if !fleetRowExists(t, f.hub, f.wsID) || fleetArchivedRowExists(t, f.hub, f.wsID) {
		t.Fatal("the attended session's row must be live and unarchived after the print-mode hooks")
	}

	// The attended process is next: its heartbeat rewrites the row.
	rowBefore := hubSnapshot(t, f.hub)
	f.run(t, EventPostToolUse, toolJSON(sid, f.repo, ""))
	var heartbeat bool
	for _, n := range changedFiles(rowBefore, hubSnapshot(t, f.hub)) {
		heartbeat = heartbeat || strings.HasPrefix(n, "fleet"+string(filepath.Separator))
	}
	if !heartbeat {
		t.Error("the next attended PostToolUse must heartbeat the row")
	}
}

// --- subagent(): agent_id alone ------------------------------------------------

// TestAgentTypeAloneDoesNotMute: `agent_type` is never read. A top-level
// session started with --agent carries it on every payload and no agent_id
// (O-CC7, O-CC19); it is no subagent and its hooks work.
func TestAgentTypeAloneDoesNotMute(t *testing.T) {
	f := newMuteFixture(t)
	if out := f.run(t, EventSessionStart, startJSON("s-real", f.repo, "startup", `"agent_type":"general-purpose"`)); out == "" {
		t.Error("a start carrying agent_type and no agent_id must inject")
	}
	if !fleetRowExists(t, f.hub, f.wsID) {
		t.Error("a start carrying agent_type and no agent_id must register the row")
	}
	if strings.Contains(readHealth(t, f.hub), MutedPrefix) {
		t.Errorf("no mute expected:\n%s", readHealth(t, f.hub))
	}
	before := hubSnapshot(t, f.hub)
	f.run(t, EventPostToolUse, toolJSON("s-real", f.repo, "", `"agent_type":"general-purpose"`))
	if maps.Equal(before, hubSnapshot(t, f.hub)) {
		t.Error("a PostToolUse carrying agent_type and no agent_id must heartbeat")
	}
}

// TestAgentIDIsLenient: agent_id is read leniently, so a value of another shape
// reads as absent and cannot fail the parse; only a non-empty string mutes.
func TestAgentIDIsLenient(t *testing.T) {
	for _, c := range []struct {
		name  string
		json  string
		agent string
		muted bool
	}{
		{"a string", `"agent_id":"a1"`, "a1", true},
		{"empty", `"agent_id":""`, "", false},
		{"null", `"agent_id":null`, "", false},
		{"a number", `"agent_id":7`, "", false},
		{"an object", `"agent_id":{"id":"a1"}`, "", false},
		{"absent", `"x":1`, "", false},
	} {
		t.Run(c.name, func(t *testing.T) {
			in, err := parseInput(strings.NewReader(`{"session_id":"s",` + c.json + `}`))
			if err != nil {
				t.Fatalf("parse: %v", err)
			}
			if string(in.AgentID) != c.agent || in.subagent() != c.muted {
				t.Errorf("AgentID = %q, subagent() = %t; want %q, %t", in.AgentID, in.subagent(), c.agent, c.muted)
			}
			if got := muteReason(in) == muteSubagent; got != c.muted {
				t.Errorf("muteReason says subagent = %t, want %t", got, c.muted)
			}
		})
	}
}

// --- K17: Codex child tool hooks ------------------------------------------------

// TestCodexChildToolHooksAreMutedBySubagent is K17, with fixtures in the
// observed shape from synthetic ids and paths: a child's PostToolUse carries the
// parent's session_id, a non-empty agent_id with agent_type default, and a
// rollout- transcript path. agent_id mutes it, so it never nudges and touches no
// counter; its one effect is to refresh the parent's fleet row. The same payload
// without agent_id is the parent's and heartbeats and nudges.
func TestCodexChildToolHooksAreMutedBySubagent(t *testing.T) {
	const parent = "019e0000-0000-7000-8000-000000000001"
	rollout := "/home/u/.codex/sessions/2026/11/26/rollout-2026-11-26T00-00-00-" + parent + ".jsonl"
	f := newMuteFixture(t)
	codexStart := payloadJSON("SessionStart", parent, f.repo, `"source":"startup"`, `"transcript_path":`+jsonString(rollout))
	if out := f.run(t, EventSessionStart, codexStart); out == "" || !fleetRowExists(t, f.hub, f.wsID) {
		t.Fatalf("seed: the parent's start must inject and register (out %d bytes)", len(out))
	}
	t.Setenv("DIRECTOR_FLUSH_NUDGE_EVERY", "1")
	child := func(extra ...string) string {
		fields := append([]string{`"tool_name":"Bash"`, `"tool_input":{"command":"ls"}`, `"tool_response":"ok"`, `"transcript_path":` + jsonString(rollout)}, extra...)
		return payloadJSON("PostToolUse", parent, f.repo, fields...)
	}

	before := hubSnapshot(t, f.hub)
	if out := f.run(t, EventPostToolUse, child(`"agent_id":"019e0000-0000-7000-8000-0000000000c1"`, `"agent_type":"default"`)); out != "" {
		t.Errorf("a muted child call wrote %q", out)
	}
	mid := hubSnapshot(t, f.hub)
	changed := changedFiles(before, mid)
	if len(changed) != 1 || filepath.Dir(changed[0]) != "fleet" {
		t.Errorf("a child's tool call must rewrite the parent's fleet row and nothing else (no counter, nudge marker or health line): %v", changed)
	}

	// Without agent_id the payload is the parent's own: it heartbeats and nudges.
	if out := f.run(t, EventPostToolUse, child()); !strings.Contains(out, "director emit") {
		t.Errorf("the same payload without agent_id must be treated as the parent's and nudge, got %q", out)
	}
	after := hubSnapshot(t, f.hub)
	var heartbeat, counter bool
	for _, n := range changedFiles(mid, after) {
		heartbeat = heartbeat || filepath.Dir(n) == "fleet"
		counter = counter || n == filepath.Join("health", "posttooluse."+parent+".count")
	}
	if !heartbeat {
		t.Error("the same payload without agent_id must heartbeat the parent's row")
	}
	if !counter {
		t.Error("the same payload without agent_id must bump the parent's counter")
	}
}

// --- K18: Copilot subagent payloads ---------------------------------------------

// TestCopilotSubagentHooksCreateNothing is K18, in the observed shape: agent_id
// set, session_id equal to it, parent_agent_id the parent's. PostToolUse with the
// flush cadence at 1, Stop and a SessionEnd create no fleet row and no
// health/posttooluse.* counter, and leave the parent session's fleet row
// unchanged.
func TestCopilotSubagentHooksCreateNothing(t *testing.T) {
	const parent, child = "parent-session-1", "agent-child-1"
	t.Setenv(hookAgentEnv, "copilot")
	f := newMuteFixture(t)
	f.seedAttended(t, parent)
	t.Setenv("DIRECTOR_FLUSH_NUDGE_EVERY", "1")
	before := hubSnapshot(t, f.hub)

	sub := []string{`"agent_id":` + jsonString(child), `"parent_agent_id":` + jsonString(parent)}
	for name, run := range map[string]func() string{
		"PostToolUse": func() string { return f.run(t, EventPostToolUse, toolJSON(child, f.repo, "", sub...)) },
		"Stop":        func() string { return f.run(t, EventStop, stopJSON(child, f.repo, f.plain, false, sub...)) },
		"SessionEnd":  func() string { return f.run(t, EventSessionEnd, endJSON(child, f.repo, sub...)) },
	} {
		if out := run(); out != "" {
			t.Errorf("muted Copilot subagent %s wrote %q", name, out)
		}
	}
	after := hubSnapshot(t, f.hub)
	if !maps.Equal(before, after) {
		t.Errorf("a Copilot subagent's hooks changed the hub: %v", changedFiles(before, after))
	}
	for name := range after {
		if strings.HasPrefix(name, filepath.Join("health", "posttooluse.")) {
			t.Errorf("a counter exists for a muted subagent: %s", name)
		}
	}
	if !fleetRowExists(t, f.hub, f.wsID) || fleetArchivedRowExists(t, f.hub, f.wsID) {
		t.Error("the parent's row must stay live and unarchived")
	}

	// Control: the same calls under the parent's own id (no agent_id) act.
	f.run(t, EventPostToolUse, toolJSON(parent, f.repo, ""))
	if _, ok := hubSnapshot(t, f.hub)[filepath.Join("health", "posttooluse."+parent+".count")]; !ok {
		t.Error("control: the parent's own PostToolUse must bump its counter")
	}
}

// --- subagent tool calls keep the parent's fleet row alive ------------------------

// parentRollout is a Codex transcript path in the observed shape, so a payload
// carrying it reads as Codex.
const parentRollout = "/home/u/.codex/sessions/2026/11/26/rollout-2026-11-26T00-00-00-parent.jsonl"

// archivedParent seeds session sid's row from an attended start, then lets a
// Stop archive it: the state a turn is in when it begins by dispatching a
// subagent, or after a background one outlives it.
func (f muteFixture) archivedParent(t *testing.T, sid string) {
	t.Helper()
	f.seedAttended(t, sid)
	f.run(t, EventStop, stopJSON(sid, f.repo, f.plain, false))
	if fleetRowExists(t, f.hub, f.wsID) || !fleetArchivedRowExists(t, f.hub, f.wsID) {
		t.Fatal("seed: the Stop must archive the parent's row")
	}
}

// TestSubagentToolCallRecreatesTheParentRow, on each harness whose subagent
// carries the parent's session_id: session A starts and stops (row archived), a
// PostToolUse with A's session_id and an agent_id arrives, then session B
// starts in the same checkout and gets the "Other sessions" note. Without the
// subagent's call B gets no note. The call itself prints nothing, counts
// nothing and leaves no nudge marker and no health line: the row is the only
// thing it writes.
func TestSubagentToolCallRecreatesTheParentRow(t *testing.T) {
	const note = "## Other sessions\n1 other session(s) were active in this checkout in the last 4 hours (mid-turn, or a subagent of theirs)"
	for _, c := range []struct {
		name       string
		transcript string
	}{
		{"claude", ""},
		{"codex", parentRollout},
	} {
		start := func(t *testing.T, f muteFixture) string {
			return injectedContext(t, f.run(t, EventSessionStart, startJSON("s-B", f.repo, "startup")))
		}
		t.Run(c.name+" control: no subagent call, no note", func(t *testing.T) {
			f := newMuteFixture(t)
			f.archivedParent(t, "s-A")
			if ctx := start(t, f); strings.Contains(ctx, "## Other sessions") {
				t.Errorf("with the parent's row archived B must get no note:\n%.1500s", ctx)
			}
		})
		t.Run(c.name, func(t *testing.T) {
			// Every nudge is armed, so an unmuted call would print and count.
			t.Setenv("DIRECTOR_FLUSH_NUDGE_EVERY", "1")
			t.Setenv(handoffNudgeEnv, "100000")
			f := newMuteFixture(t)
			f.archivedParent(t, "s-A")
			healthBefore := readHealth(t, f.hub)
			before := hubSnapshot(t, f.hub)

			transcript := f.transcript
			if c.transcript != "" {
				transcript = c.transcript
			}
			sub := toolJSON("s-A", f.repo, transcript, `"agent_id":"agent-7"`, `"agent_type":"general-purpose"`)
			if out := f.run(t, EventPostToolUse, sub); out != "" {
				t.Errorf("a subagent's call wrote %q", out)
			}
			if !fleetRowExists(t, f.hub, f.wsID) {
				t.Fatal("a subagent's call must recreate the parent's row")
			}
			after := hubSnapshot(t, f.hub)
			for _, n := range changedFiles(before, after) {
				if filepath.Dir(n) != "fleet" {
					t.Errorf("a subagent's call changed %s: only the parent's live row may change", n)
				}
			}
			if got := readHealth(t, f.hub); got != healthBefore {
				t.Errorf("a subagent's call left a health line:\n%s", strings.TrimPrefix(got, healthBefore))
			}
			for name := range after {
				base := filepath.Base(name)
				if strings.HasPrefix(base, "posttooluse.") || strings.HasPrefix(base, "handoffnudge.") {
					t.Errorf("a subagent's call left a counter or nudge marker: %s", name)
				}
			}

			if ctx := start(t, f); !strings.Contains(ctx, note) {
				t.Errorf("B must get the %q note after the subagent's call:\n%.1500s", note, ctx)
			}
		})
	}
}

// TestSubagentRefreshNeedsAllThreeConditions pins the three conditions under
// which a muted subagent PostToolUse refreshes the row, and that every other
// case creates nothing: the flavor is claude, codex or antigravity; session_id differs from
// agent_id (a Copilot child carries one value in both); the print-mode pair is
// not exported (muteReason answers subagent first, so it is checked on its own);
// and a payload with no session_id is a throwaway that never gets a row.
func TestSubagentRefreshNeedsAllThreeConditions(t *testing.T) {
	const agent = `"agent_id":"agent-7"`
	for _, c := range []struct {
		name       string
		session    string
		extra      string // the agent_id member
		transcript string
		flavorEnv  string // DIRECTOR_HOOK_AGENT
		agentField string // the payload's `agent` member, as the OpenCode plugin sets it
		pair       bool
		agyChild   string // sends Antigravity's payload instead, from this conversation
		wantRow    bool
	}{
		{name: "claude", session: "s-A", extra: agent, wantRow: true},
		{name: "codex", session: "s-A", extra: agent, transcript: parentRollout, wantRow: true},
		{name: "antigravity", session: "s-A", flavorEnv: "antigravity", agyChild: "agent-7", wantRow: true},
		{name: "print-mode pair on antigravity", session: "s-A", flavorEnv: "antigravity", agyChild: "agent-7", pair: true},
		{name: "copilot flavor with distinct ids", session: "s-A", extra: agent, flavorEnv: "copilot"},
		{name: "opencode flavor", session: "s-A", extra: agent, agentField: "opencode"},
		{name: "session_id equals agent_id", session: "agent-7", extra: agent},
		{name: "session_id equals agent_id on codex", session: "agent-7", extra: agent, transcript: parentRollout},
		{name: "print-mode pair on claude", session: "s-A", extra: agent, pair: true},
		{name: "print-mode pair on codex", session: "s-A", extra: agent, transcript: parentRollout, pair: true},
		{name: "no session_id", session: "", extra: agent},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newMuteFixture(t)
			f.archivedParent(t, "s-A")
			t.Setenv("DIRECTOR_FLUSH_NUDGE_EVERY", "1")
			if c.flavorEnv != "" {
				t.Setenv(hookAgentEnv, c.flavorEnv)
			}
			if c.pair {
				printPair(t)
			}
			extra := []string{c.extra}
			if c.agentField != "" {
				extra = append(extra, `"agent":`+jsonString(c.agentField))
			}
			payload := toolJSON(c.session, f.repo, c.transcript, extra...)
			if c.agyChild != "" {
				payload = agyPayload("PostToolUse", c.session, c.agyChild, f.repo, f.transcript, `"toolCall":{"name":"run_command"}`)
			}
			before := hubSnapshot(t, f.hub)
			if out := f.run(t, EventPostToolUse, payload); out != "" {
				t.Errorf("wrote %q", out)
			}
			if got := fleetRowExists(t, f.hub, f.wsID); got != c.wantRow {
				t.Errorf("a live row exists = %t, want %t", got, c.wantRow)
			}
			if after := hubSnapshot(t, f.hub); !c.wantRow && !maps.Equal(before, after) {
				t.Errorf("the call changed the hub: %v", changedFiles(before, after))
			}
		})
	}
}

// TestSubagentRefreshFailureLeavesNoHealthLine: a refresh that fails (the cwd is
// no repository, so no workstream resolves) is dropped, where the same payload
// without agent_id logs the failure.
func TestSubagentRefreshFailureLeavesNoHealthLine(t *testing.T) {
	hub := t.TempDir()
	notARepo := t.TempDir()
	run := func(extra ...string) string {
		var out bytes.Buffer
		if code := Dispatch(EventPostToolUse, strings.NewReader(toolJSON("s-A", notARepo, "", extra...)), &out, hub); code != 0 {
			t.Fatalf("exit %d, want 0", code)
		}
		return out.String()
	}

	if out := run(`"agent_id":"agent-7"`); out != "" {
		t.Errorf("a subagent's failing call wrote %q", out)
	}
	if got := hubSnapshot(t, hub); len(got) != 0 {
		t.Errorf("a subagent's failing call left files in the hub: %v", got)
	}

	// Control: the parent's own call logs the same failure.
	run()
	if got := readHealth(t, hub); !strings.Contains(got, "resolve workstream") {
		t.Errorf("control: the parent's call must log the failure, health log is %q", got)
	}
}

// --- C17(d): the newer-schema preamble ------------------------------------------

// appendRawEvents appends events to the project's log as written, with no
// validation: the writer refuses a schema it does not know, a newer binary does
// not.
func appendRawEvents(t *testing.T, hub, repoKey string, events ...event.Event) {
	t.Helper()
	path := event.NewStore(hub, repoKey).Path()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	for _, ev := range events {
		line, err := json.Marshal(ev)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.Write(append(line, '\n')); err != nil {
			t.Fatal(err)
		}
	}
}

func newerEvent(t *testing.T, wsID string, body string) event.Event {
	t.Helper()
	newID, err := id.New()
	if err != nil {
		t.Fatal(err)
	}
	return event.Event{ID: newID, SchemaVersion: 3, Type: event.KindNote, Workstream: wsID, Body: body}
}

// TestSessionStartPreambleSwapsWhenTheLogHoldsNewerEvents is C17(d): with a
// schema-3 event in the log the injected block's first sentence becomes the
// newer-director warning with the count, the DELIVERY CHECK sentence stays, and
// the swap survives every rung of the size ladder. A log with no newer event
// keeps the usual first sentence.
func TestSessionStartPreambleSwapsWhenTheLogHoldsNewerEvents(t *testing.T) {
	const warning = "⚠ This log holds %d event(s) written by a newer director (schema ≥3): the state below is an approximation, not authoritative; tell the human to upgrade director.\n"
	start := func(t *testing.T, hub, repo string) string {
		t.Helper()
		var out bytes.Buffer
		if code := Dispatch(EventSessionStart, strings.NewReader(startJSON("s-real", repo, "startup")), &out, hub); code != 0 {
			t.Fatalf("exit %d", code)
		}
		return injectedContext(t, out.String())
	}
	type seeded struct {
		hub, repo, repoKey, wsID string
		store                    *event.Store
	}
	seed := func(t *testing.T) seeded {
		hub := t.TempDir()
		repo := gitRepo(t, "widget", "main")
		ws := mustResolve(t, repo)
		store := event.NewStore(hub, ws.RepoKey)
		if _, err := event.Emit(store, ws.ID, event.EmitParams{Type: event.KindNote, Area: "x", Body: "managed"}); err != nil {
			t.Fatalf("seed note: %v", err)
		}
		return seeded{hub: hub, repo: repo, repoKey: ws.RepoKey, wsID: ws.ID, store: store}
	}

	t.Run("no newer event: the usual first sentence", func(t *testing.T) {
		w := seed(t)
		ctx := start(t, w.hub, w.repo)
		if !strings.HasPrefix(ctx, groundTruthPreamble) || strings.Contains(ctx, "newer director") {
			t.Errorf("want the usual preamble and no warning:\n%.600s", ctx)
		}
	})

	for _, n := range []int{1, 3} {
		t.Run("newer events: the count is in the first sentence", func(t *testing.T) {
			w := seed(t)
			var evs []event.Event
			for i := 0; i < n; i++ {
				evs = append(evs, newerEvent(t, w.wsID, "from a newer binary"))
			}
			appendRawEvents(t, w.hub, w.repoKey, evs...)
			ctx := start(t, w.hub, w.repo)
			want := fmt.Sprintf(warning, n) + groundTruthDeliveryCheck
			if !strings.HasPrefix(ctx, want) {
				t.Errorf("preamble:\n%.700s\nwant it to start with:\n%s", ctx, want)
			}
			if strings.Contains(ctx, groundTruthLead) {
				t.Error("the usual first sentence must be replaced, not kept beside the warning")
			}
			if !strings.Contains(ctx, "DELIVERY CHECK") {
				t.Error("the DELIVERY CHECK sentence must stay")
			}
		})
	}

	t.Run("every ladder rung carries the swap", func(t *testing.T) {
		w := seed(t)
		hub, store, wsID := w.hub, w.store, w.wsID
		body := strings.Repeat("rationale ", 30)
		for i := 0; i < 120; i++ {
			if _, err := event.Emit(store, wsID, event.EmitParams{Type: event.KindDecision, Area: "hooks", Body: body}); err != nil {
				t.Fatalf("seed decision %d: %v", i, err)
			}
		}
		if _, err := event.Emit(store, wsID, event.EmitParams{Type: event.KindHandoff, Area: "hooks", Body: "resume point"}); err != nil {
			t.Fatalf("seed handoff: %v", err)
		}
		if _, err := event.Emit(store, wsID, event.EmitParams{Type: event.KindDecision, Area: "hooks", Body: "newest"}); err != nil {
			t.Fatalf("seed decision: %v", err)
		}
		// Open-items that stay over budget after the first rung, so a second and a
		// third rung run too.
		for i := 0; i < 80; i++ {
			if _, err := event.Emit(store, wsID, event.EmitParams{Type: event.KindOpenItem, Area: "sync", Body: strings.Repeat("keep ", 40)}); err != nil {
				t.Fatalf("seed open-item %d: %v", i, err)
			}
		}
		appendRawEvents(t, hub, w.repoKey, newerEvent(t, wsID, "from a newer binary"))
		ctx := start(t, hub, w.repo)
		_, steps := healthUnitSteps(t, readHealth(t, hub))
		if len(steps) < 2 {
			t.Fatalf("fixture ran %d rung(s) with units, want at least 2 so that a later rung is covered:\n%s", len(steps), readHealth(t, hub))
		}
		if want := fmt.Sprintf(warning, 1) + groundTruthDeliveryCheck; !strings.HasPrefix(ctx, want) {
			t.Errorf("a degraded payload lost the swap:\n%.700s", ctx)
		}
	})
}
