package install

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestRenderersMatchWhatTheWritersWrite: every file an install writes is the
// bytes its renderer returns, at the path it returns, so `director doctor` can
// compare an installed copy with a render and the writers cannot drift from it.
func TestRenderersMatchWhatTheWritersWrite(t *testing.T) {
	root := t.TempDir()
	hooksDir := filepath.Join(root, "claude", "hooks")
	commandsDir := filepath.Join(root, "commands")
	skillsDir := filepath.Join(root, "skills")
	ocCommands := filepath.Join(root, "occommands")
	plugin := filepath.Join(root, "plugin", "director.js")
	for _, err := range []error{
		writeShims(hooksDir),
		writeCommands(commandsDir),
		writeCodexSkills(skillsDir),
		writeOpenCodeCommands(ocCommands),
		writeOpenCodePlugin(plugin, hooksDir),
	} {
		if err != nil {
			t.Fatal(err)
		}
	}

	var rendered []File
	for _, r := range []struct {
		files func() ([]File, error)
		min   int
	}{
		{func() ([]File, error) { return ShimFiles(hooksDir) }, 4},
		{func() ([]File, error) { return CommandFiles(commandsDir) }, 3},
		{func() ([]File, error) { return CodexSkillFiles(skillsDir) }, 3},
		{func() ([]File, error) { return OpenCodeCommandFiles(ocCommands) }, 3},
	} {
		files, err := r.files()
		if err != nil {
			t.Fatal(err)
		}
		if len(files) < r.min {
			t.Fatalf("a renderer returned %d files, want at least %d", len(files), r.min)
		}
		rendered = append(rendered, files...)
	}
	pf, err := OpenCodePluginFile(plugin, hooksDir)
	if err != nil {
		t.Fatal(err)
	}
	rendered = append(rendered, pf)

	for _, f := range rendered {
		got, err := os.ReadFile(f.Path)
		if err != nil {
			t.Errorf("the writer did not produce %s: %v", f.Path, err)
			continue
		}
		if !bytes.Equal(got, f.Data) {
			t.Errorf("%s differs from its render", f.Path)
		}
	}

	// The transforms the renders carry, so a change to one is deliberate.
	skill, err := os.ReadFile(filepath.Join(skillsDir, "director-complete", "SKILL.md"))
	if err != nil || !strings.HasPrefix(string(skill), "---\nname: director-complete\n") || bytes.Contains(skill, []byte("/director:")) {
		t.Errorf("a Codex skill must start with its name and carry no /director: reference (err %v)", err)
	}
	ocCmd, err := os.ReadFile(filepath.Join(ocCommands, "director-complete.md"))
	if err != nil || bytes.Contains(ocCmd, []byte("/director:")) {
		t.Errorf("an OpenCode command must carry no /director: reference (err %v)", err)
	}
	// The plugin holds the path as a JSON-encoded string literal, which doubles
	// the backslashes of a Windows path, so compare against the encoded form.
	wantBin, err := json.Marshal(filepath.Join(root, "claude", "bin", "director"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(pf.Data, wantBin) || bytes.Contains(pf.Data, []byte(opencodeBinPlaceholder)) {
		t.Errorf("the plugin must carry the baked fallback path %s and no placeholder", wantBin)
	}
}
