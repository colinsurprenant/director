package integration

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// antigravity_test.go closes the same seam copilot_test.go does, for a harness
// where more crosses it: the installer writes the env assignment, the event names
// and the quoted shim path into hooks.json, the shim passes the event on, and the
// adapter reads the payload in one dialect and answers in another. Each end has its
// own suite, and both would stay green if one of them drifted. So this test runs
// the installed command strings through `sh -c`, as agy does, on agy's payloads.

type agyRig struct {
	*harness
	t          *testing.T
	env        []string
	commands   map[string]string // event name in hooks.json -> its one command
	transcript string
}

func newAgyRig(t *testing.T) *agyRig {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("install refuses native windows by design (bash shims)")
	}
	r := &agyRig{harness: setup(t), t: t, commands: map[string]string{}}
	// A space and an apostrophe, the two that break an unquoted or a badly quoted path.
	root := filepath.Join(t.TempDir(), "o'brien dir")
	hooksPath := filepath.Join(root, "plugins", "director", "hooks.json")
	r.env = []string{
		"DIRECTOR_ANTIGRAVITY_HOOKS_PATH=" + hooksPath,
		"DIRECTOR_HOOKS_DIR=" + filepath.Join(root, "director", "hooks"),
		"DIRECTOR_CODEX_SKILLS_DIR=" + filepath.Join(root, "skills"),
		"DIRECTOR_SETTINGS_PATH=" + filepath.Join(root, "settings.json"),
		"DIRECTOR_CODEX_HOOKS_PATH=" + filepath.Join(root, "codex-hooks.json"),
		"DIRECTOR_COPILOT_HOOKS_PATH=" + filepath.Join(root, "copilot.json"),
		"DIRECTOR_OPENCODE_PLUGIN_PATH=" + filepath.Join(root, "director.js"),
	}
	if out, code := runEnv(t, r.harness, r.env, "", "install", "--antigravity"); code != 0 {
		t.Fatalf("install --antigravity exited %d:\n%s", code, out)
	}

	data, err := os.ReadFile(hooksPath)
	if err != nil {
		t.Fatalf("install did not write hooks.json: %v", err)
	}
	var file map[string]map[string][]struct {
		Command string `json:"command"`
		Hooks   []struct {
			Command string `json:"command"`
		} `json:"hooks"`
	}
	if err := json.Unmarshal(data, &file); err != nil {
		t.Fatalf("hooks.json: %v\n%s", err, data)
	}
	for event, entries := range file["director"] {
		if len(entries) != 1 {
			t.Fatalf("%s has %d entries, want 1:\n%s", event, len(entries), data)
		}
		command := entries[0].Command
		if len(entries[0].Hooks) == 1 {
			command = entries[0].Hooks[0].Command
		}
		if command == "" {
			t.Fatalf("%s has no command:\n%s", event, data)
		}
		r.commands[event] = command
	}
	if len(r.commands) != 3 {
		t.Fatalf("hooks.json registers %d events, want 3:\n%s", len(r.commands), data)
	}
	r.transcript = filepath.Join(root, "transcript_full.jsonl")
	return r
}

// fire runs the installed command of event on an agy payload and returns its output.
func (r *agyRig) fire(event, conversation, extra string) string {
	r.t.Helper()
	command, ok := r.commands[event]
	if !ok {
		r.t.Fatalf("hooks.json registers no %s", event)
	}
	payload, err := json.Marshal(map[string]any{
		"conversationId": conversation, "rootConversationId": "conv-1", "cwd": r.repo,
		"workspacePaths": []string{r.repo}, "transcriptPath": r.transcript,
		"hookEventName": event, "modelName": "auto", "lastUserInput": "go",
	})
	if err != nil {
		r.t.Fatal(err)
	}
	cmd := exec.Command("sh", "-c", command)
	cmd.Dir = r.t.TempDir() // agy does not run a hook in the session's directory
	cmd.Env = append(os.Environ(), "DIRECTOR_HUB="+r.hub, "DIRECTOR_BIN="+binPath)
	cmd.Stdin = strings.NewReader(strings.TrimSuffix(string(payload), "}") + extra + "}")
	out, err := cmd.Output()
	if err != nil {
		r.t.Fatalf("%s: sh -c %q: %v", event, command, err)
	}
	return string(out)
}

// record appends what agy writes to the transcript.
func (r *agyRig) record(kind, source, content string) {
	r.t.Helper()
	line, err := json.Marshal(map[string]string{"type": kind, "source": source, "created_at": "2026-12-26T09:00:00Z", "content": content})
	if err != nil {
		r.t.Fatal(err)
	}
	f, err := os.OpenFile(r.transcript, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		r.t.Fatal(err)
	}
	defer f.Close()
	if _, err := f.Write(append(line, '\n')); err != nil {
		r.t.Fatal(err)
	}
}

func TestAntigravitySeamInstallToHook(t *testing.T) {
	r := newAgyRig(t)
	block := func(raw string) string {
		t.Helper()
		var out struct {
			InjectSteps []struct {
				SystemMessage struct {
					SystemMessage string `json:"systemMessage"`
				} `json:"systemMessage"`
			} `json:"injectSteps"`
		}
		if err := json.Unmarshal([]byte(raw), &out); err != nil || len(out.InjectSteps) != 1 {
			t.Fatalf("not one injected step (%v): %.300q", err, raw)
		}
		return out.InjectSteps[0].SystemMessage.SystemMessage
	}

	r.record("USER_INPUT", "USER_EXPLICIT", "go")
	if got := r.fire("PreInvocation", "child", `,"invocationNum":0`); got != "" {
		t.Errorf("a subagent was sent %.200q", got)
	}
	first := block(r.fire("PreInvocation", "conv-1", `,"invocationNum":0`))
	if !strings.Contains(first, "authoritative current state") {
		t.Fatalf("the injected step does not carry the ground truth:\n%.400s", first)
	}

	// agy records what was injected, and the next call finds it there.
	r.record("SYSTEM_MESSAGE", "SYSTEM_SDK", "The following is a <SYSTEM_MESSAGE>\n"+first)
	r.record("PLANNER_RESPONSE", "MODEL", "")
	if got := r.fire("PostToolUse", "conv-1", `,"stepIdx":2,"toolCall":{"name":"read_file","args":{}}`); got != "" {
		t.Errorf("PostToolUse must print nothing, got %.200q", got)
	}
	if got := r.fire("PreInvocation", "conv-1", `,"invocationNum":1`); got != "" {
		t.Errorf("the block is in the transcript and was sent again: %.200q", got)
	}

	r.record("CHECKPOINT", "SYSTEM", "a summary")
	r.record("PLANNER_RESPONSE", "MODEL", "")
	if got := block(r.fire("PreInvocation", "conv-1", `,"invocationNum":2`)); got != first {
		t.Errorf("after a compaction the same block is due:\n%.400s", got)
	}
	if got := r.fire("Stop", "conv-1", `,"continuationActive":false`); got != "" {
		t.Errorf("Stop must print nothing, got %.200q", got)
	}
}
