package install

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io/fs"
	"path/filepath"
	"strings"
)

// render.go renders every regular file an install writes as bytes, without
// touching the disk. The writers (writeShims, writeCommands, writeCodexSkills,
// writeOpenCodeCommands, writeOpenCodePlugin, writeAntigravitySkills) write
// exactly these bytes, and
// `director doctor` compares what is installed against them, so a transform
// lives in one place and the check can never drift from the install. Each
// function takes the directory its files are installed under and returns one
// File per embedded source, in the embedded (sorted) order. Settings and hooks
// files, which are merged rather than written whole, are not rendered here.

// File is one regular file an install writes: its destination and its bytes.
type File struct {
	Path string
	Data []byte
}

// ShimFiles renders the hook shims into hooksDir, byte for byte as embedded.
func ShimFiles(hooksDir string) ([]File, error) {
	entries, err := fs.ReadDir(shimFS, "shims")
	if err != nil {
		return nil, fmt.Errorf("install: read embedded shims: %w", err)
	}
	var files []File
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		data, err := shimFS.ReadFile("shims/" + e.Name())
		if err != nil {
			return nil, fmt.Errorf("install: read embedded shim %s: %w", e.Name(), err)
		}
		files = append(files, File{Path: filepath.Join(hooksDir, e.Name()), Data: data})
	}
	return files, nil
}

// CommandFiles renders the Claude Code slash commands into commandsDir, as
// embedded.
func CommandFiles(commandsDir string) ([]File, error) {
	return renderCommands(commandsDir, func(name string, data []byte) File {
		return File{Path: filepath.Join(commandsDir, name), Data: data}
	})
}

// CodexSkillFiles renders the boundary commands as agent skills under
// skillsDir: <skillsDir>/director-<name>/SKILL.md, with every `/director:<cmd>`
// reference rewritten to the skill mention `$director-<cmd>` and the required
// `name:` frontmatter field added.
func CodexSkillFiles(skillsDir string) ([]File, error) {
	return renderCommands(skillsDir, func(name string, data []byte) File {
		skill := codexSkillName(name)
		data = bytes.ReplaceAll(data, []byte("/director:"), []byte("$director-"))
		data = withSkillName(data, skill)
		return File{Path: filepath.Join(skillsDir, skill, "SKILL.md"), Data: data}
	})
}

// OpenCodeCommandFiles renders the boundary commands as OpenCode custom
// commands under commandsDir: <commandsDir>/director-<name>.md, with every
// `/director:<cmd>` reference rewritten to OpenCode's flat form
// `/director-<cmd>`.
func OpenCodeCommandFiles(commandsDir string) ([]File, error) {
	return renderCommands(commandsDir, func(name string, data []byte) File {
		data = bytes.ReplaceAll(data, []byte("/director:"), []byte("/director-"))
		return File{Path: filepath.Join(commandsDir, opencodeCommandFilename(name)), Data: data}
	})
}

// AntigravitySkillFiles renders the boundary commands as the skills of the
// Antigravity plugin, <skillsDir>/<name>/SKILL.md with the required `name:`
// field added. A skill <name> of the plugin `director` runs as
// /director:<name>, so the references inside them need no rewriting.
func AntigravitySkillFiles(skillsDir string) ([]File, error) {
	return renderCommands(skillsDir, func(name string, data []byte) File {
		skill := strings.TrimSuffix(name, ".md")
		return File{Path: filepath.Join(skillsDir, skill, antigravitySkillFile), Data: withSkillName(data, skill)}
	})
}

// OpenCodePluginFile renders the OpenCode plugin at pluginPath with the
// fallback-binary placeholder replaced by the install symlink path derived from
// hooksDir, as a complete JSON-encoded string literal (see writeOpenCodePlugin).
func OpenCodePluginFile(pluginPath, hooksDir string) (File, error) {
	data, err := opencodeFS.ReadFile("opencode/director.js")
	if err != nil {
		return File{}, fmt.Errorf("install: read embedded opencode plugin: %w", err)
	}
	binPath := filepath.Join(binDirFor(hooksDir), "director")
	literal, err := json.Marshal(binPath)
	if err != nil {
		return File{}, fmt.Errorf("install: encode fallback bin path: %w", err)
	}
	return File{Path: pluginPath, Data: bytes.ReplaceAll(data, []byte(opencodeBinPlaceholder), literal)}, nil
}

// renderCommands maps each embedded command (name, bytes) through place.
func renderCommands(dir string, place func(name string, data []byte) File) ([]File, error) {
	entries, err := fs.ReadDir(commandsFS, "commands")
	if err != nil {
		return nil, fmt.Errorf("install: read embedded commands: %w", err)
	}
	var files []File
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		data, err := commandsFS.ReadFile("commands/" + e.Name())
		if err != nil {
			return nil, fmt.Errorf("install: read embedded command %s: %w", e.Name(), err)
		}
		files = append(files, place(e.Name(), data))
	}
	return files, nil
}
