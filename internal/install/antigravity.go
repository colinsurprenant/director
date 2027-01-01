// antigravity.go is the Antigravity CLI (`agy`) delivery target (spec:
// docs/specs/2026-12-25-antigravity-adapter-design.md). Director owns one plugin
// folder there, ~/.gemini/config/plugins/director: hooks.json, the three boundary
// commands as skills, and plugin.json. Nothing is merged into a file of the
// user's (~/.gemini/config/hooks.json and config.json are never written), so an
// install cannot damage anyone's hooks.
//
// The files are written and removed one at a time, so every step but the first
// and the last leaves one of two proofs that the folder is ours: hooks.json is
// written first and removed last, plugin.json the reverse. plugin.json is also
// what makes agy load the folder, so a new one goes live only when complete.
//
// As for Copilot, each command string carries DIRECTOR_HOOK_AGENT, which tells
// the hook which wire format to expect and tells this package the entry is ours.
package install

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/colinsurprenant/director/internal/event"
	"github.com/colinsurprenant/director/internal/shellquote"
)

// antigravityHooksPathEnv redirects the plugin's hooks.json; the folder's other
// files are its siblings. agy loads a plugin only from the folders it reads, so
// this is for tests.
const antigravityHooksPathEnv = "DIRECTOR_ANTIGRAVITY_HOOKS_PATH"

const (
	antigravityAgentMarker = "DIRECTOR_HOOK_AGENT=antigravity"

	antigravityHooksFile    = "hooks.json" // agy reads no other name
	antigravityManifestFile = "plugin.json"
	antigravitySkillsDir    = "skills"
	antigravitySkillFile    = "SKILL.md"

	// antigravityName is the plugin's name and the name of its one hook in
	// hooks.json.
	antigravityName = "director"
	// antigravityDescription is the marker of the manifest: a name and a
	// repository address alone prove nothing, since another plugin can carry both.
	antigravityDescription = "Managed by director install --antigravity, do not edit"
	antigravityRepository  = "https://github.com/colinsurprenant/director"

	antigravityHookTimeoutSec = 30

	// maxAntigravityBytes bounds what is read of the plugin's files and of agy's
	// config.json and settings.json, all of which are a few KB.
	maxAntigravityBytes = 1 << 20
)

// antigravityEntries is the managed set. An entry with a matcher is written as a
// group under it, the shape agy requires of PostToolUse alone; the other events
// are flat lists. There is no SessionStart (it never fires again, so
// PreInvocation is needed anyway) and agy has no session-end event.
var antigravityEntries = []managedEntry{
	{event: "PreInvocation", matcher: "", shim: "preinvocation.sh"},
	{event: "PostToolUse", matcher: "*", shim: "posttooluse.sh"},
	{event: "Stop", matcher: "", shim: "stop.sh"},
}

// antigravityWrittenFields is exactly what a Director-written command holds (see
// copilotWrittenFields for why the bar is the whole key set).
var antigravityWrittenFields = map[string]bool{"type": true, "command": true, "timeout": true}

// The writes and removals inside the plugin folder go through these, so a test
// can stop a run at any step.
var (
	antigravityWriteFile = writeFileAtomic
	antigravityRemove    = os.Remove
)

type antigravityHook struct {
	Type    string `json:"type"`
	Command string `json:"command"`
	Timeout int    `json:"timeout"`
}

type antigravityGroup struct {
	Matcher string            `json:"matcher"`
	Hooks   []antigravityHook `json:"hooks"`
}

// antigravityManifest is plugin.json. Disabled is the user's switch, kept by a
// reinstall.
type antigravityManifest struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Repository  string `json:"repository"`
	Disabled    *bool  `json:"disabled,omitempty"`
}

// StandardAntigravityHooksPath is the hooks.json agy loads,
// ~/.gemini/config/plugins/director/hooks.json, whatever the override says.
func StandardAntigravityHooksPath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("install: resolve home dir: %w", err)
	}
	return filepath.Join(home, ".gemini", "config", "plugins", antigravityName, antigravityHooksFile), nil
}

// DefaultAntigravityHooksPath resolves the plugin's hooks.json.
// DIRECTOR_ANTIGRAVITY_HOOKS_PATH overrides the location.
func DefaultAntigravityHooksPath() (string, error) {
	if p := os.Getenv(antigravityHooksPathEnv); p != "" {
		return AbsAntigravityHooksPath(p)
	}
	return StandardAntigravityHooksPath()
}

// AbsAntigravityHooksPath resolves a path given by hand. agy's config.json knows
// the plugin by its folder's name, which a relative path may not hold.
func AbsAntigravityHooksPath(path string) (string, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", fmt.Errorf("install: resolve %s: %w", path, err)
	}
	return abs, nil
}

// DefaultAntigravityConfigPath is agy's own config.json, where it records which
// plugins the user switched on or off. Director reads it and never writes it.
func DefaultAntigravityConfigPath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("install: resolve home dir: %w", err)
	}
	return filepath.Join(home, ".gemini", "config", "config.json"), nil
}

// DefaultAntigravitySettingsPath is the Antigravity CLI's own settings.json, which
// holds the user's permission rules. Director reads it and never writes it.
func DefaultAntigravitySettingsPath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("install: resolve home dir: %w", err)
	}
	return filepath.Join(home, ".gemini", "antigravity-cli", "settings.json"), nil
}

// InstallAntigravity writes the plugin folder of hooksPath. The ownership
// preflight runs before anything is written (readAntigravityFolder); the shims
// and the bin symlink come next, so that a live plugin never points at a shim
// that is not there; then hooks.json, the skills, and last plugin.json.
func InstallAntigravity(hooksPath string) error {
	hooksDir, err := DefaultHooksDir()
	if err != nil {
		return err
	}
	// agy runs a hook in the plugin's folder, where a relative path to a shim would
	// name nothing.
	hooksDir = absHooksDir(hooksDir)
	folder, err := readAntigravityFolder(hooksPath, hooksDir)
	if err != nil {
		return fmt.Errorf("install: refusing to write into %s: %w", filepath.Dir(hooksPath), err)
	}
	if err := writeShims(hooksDir); err != nil {
		return err
	}
	if err := writeBinSymlink(hooksDir); err != nil {
		return err
	}
	if err := folder.removeLeftovers(); err != nil {
		return fmt.Errorf("install: %w", err)
	}
	if err := os.MkdirAll(folder.dir, 0o755); err != nil {
		return fmt.Errorf("install: create antigravity plugin dir %s: %w", folder.dir, err)
	}
	if err := writeAntigravityHooks(hooksPath, hooksDir, folder.plugin.hooksEnabled); err != nil {
		return err
	}
	if err := writeAntigravitySkills(filepath.Join(folder.dir, antigravitySkillsDir)); err != nil {
		return err
	}
	return writeAntigravityManifest(folder.plugin.ManifestPath, folder.plugin.manifestDisabled)
}

// UninstallAntigravity removes Director's files from the plugin folder of
// hooksPath: plugin.json, the skills, hooks.json, then the folder if it is empty.
// plugin.json stays when the folder holds files of the user's, since agy loads
// them only while it is there, and a later install takes the folder up again.
// Then the shared shims and the bin symlink are reclaimed, unless another install
// still needs them. A folder that is not there, or is empty, is left alone, and
// so is everything else.
func UninstallAntigravity(hooksPath string) error {
	// An unresolvable hooks dir degrades to tag-only ownership, as in Uninstall.
	hooksDir, hooksErr := DefaultHooksDir()
	if hooksErr != nil {
		hooksDir = ""
	}
	hooksDir = absHooksDir(hooksDir)
	folder, err := readAntigravityFolder(hooksPath, hooksDir)
	if err != nil {
		// No package prefix on the uninstall-path errors (see removeManagedEntries).
		return fmt.Errorf("refusing to remove %s: %w", filepath.Dir(hooksPath), err)
	}
	if err := folder.removeLeftovers(); err != nil {
		return err
	}
	if !folder.proven() {
		// Nothing to do. A folder that held only a killed first write is empty now.
		if len(folder.leftovers) > 0 {
			return removeEmptyDir(folder.dir)
		}
		return nil
	}
	if len(folder.users) == 0 {
		if err := removeFileIfThere(folder.plugin.ManifestPath); err != nil {
			return err
		}
	}
	skillsDir := filepath.Join(folder.dir, antigravitySkillsDir)
	skills, err := AntigravitySkillFiles(skillsDir)
	if err != nil {
		return err
	}
	for _, f := range skills {
		if err := removeFileIfThere(f.Path); err != nil {
			return err
		}
		if err := removeEmptyDir(filepath.Dir(f.Path)); err != nil {
			return err
		}
	}
	if err := removeEmptyDir(skillsDir); err != nil {
		return err
	}
	if err := removeFileIfThere(hooksPath); err != nil {
		return err
	}
	if err := removeEmptyDir(folder.dir); err != nil {
		return err
	}
	// The antigravity probe is the self-probe every target needs: a custom-path
	// uninstall must not strand the default plugin's shims.
	if !claudeInstallPresent() && !codexInstallPresent() && !copilotInstallPresent() && !antigravityInstallPresent() && hooksErr == nil {
		removeShims(hooksDir)
		if !opencodeInstallPresent() {
			removeBinSymlink(hooksDir)
		}
	}
	return nil
}

// antigravityInstallPresent reports whether the default hooks.json still holds a
// Director command, the signal the other uninstalls use to spare the shims and
// the bin symlink. Like copilotInstallPresent it asks liveness and not
// ownership, reads an unreadable file as "no install", and sees only the default
// path or the env override.
func antigravityInstallPresent() bool {
	hooksPath, err := DefaultAntigravityHooksPath()
	if err != nil {
		return false
	}
	return AntigravityHooksFilePresent(hooksPath)
}

// AntigravityHooksFilePresent reports whether the hooks.json at path holds ANY
// Director command, wherever in the file it sits.
func AntigravityHooksFilePresent(path string) bool {
	hooksDir, err := DefaultHooksDir()
	if err != nil {
		hooksDir = ""
	}
	return InspectAntigravity(path, hooksDir).Wired
}

// AntigravityPlugin is one reading of the two files that can prove a plugin
// folder is Director's. Install, uninstall, the sparing gates and doctor all work
// from this one reading, so they cannot disagree about what a folder holds. A
// refusal is a predicate to put after the file's path.
type AntigravityPlugin struct {
	ManifestPath string

	HooksPresent bool
	HooksErr     error    // hooks.json is there and cannot be read or is not a JSON object
	HooksRefusal string   // why install and uninstall refuse hooks.json; "" when absent, or Director's and no link
	Wired        bool     // hooks.json holds a Director command
	Unwired      []string // the events without their own command, as install writes it, in the shape agy needs

	ManifestPresent bool
	ManifestErr     error  // plugin.json is there and cannot be read or is not a JSON object
	ManifestRefusal string // why install and uninstall refuse plugin.json; "" when absent, or Director's and no link
	ManifestOurs    bool
	ManifestNamed   bool // it names the plugin "director"

	hooksEnabled     *bool // the user's "enabled" in hooks.json
	manifestDisabled *bool // the user's "disabled" in plugin.json
}

// InspectAntigravity reads hooks.json at hooksPath and the plugin.json beside it.
// hooksDir is where the commands' shims live; "" leaves only the agent tag to
// recognize a command by. Neither file is opened unless it is a regular file. A
// path with another file name reads as holding nothing, since agy reads no such file.
func InspectAntigravity(hooksPath, hooksDir string) AntigravityPlugin {
	p := AntigravityPlugin{ManifestPath: filepath.Join(filepath.Dir(hooksPath), antigravityManifestFile)}
	if filepath.Base(hooksPath) != antigravityHooksFile {
		return p
	}
	hooksDir = absHooksDir(hooksDir)
	p.inspectHooks(hooksPath, hooksDir)
	p.inspectManifest()
	// A link is read, so it is known what runs, and refused like a file that is not
	// ours, whatever it leads to: the link is the user's, and install would replace it
	// and uninstall remove it. The folder itself may be one.
	if p.HooksRefusal == "" && isSymlink(hooksPath) {
		p.HooksRefusal = symlinkRefusal
	}
	if p.ManifestRefusal == "" && isSymlink(p.ManifestPath) {
		p.ManifestRefusal = symlinkRefusal
	}
	return p
}

const symlinkRefusal = "is a symlink, which install would replace and uninstall remove"

func isSymlink(path string) bool {
	fi, err := os.Lstat(path)
	return err == nil && fi.Mode()&os.ModeSymlink != 0
}

// MoveFirst says what the user has to move before install takes the folder of
// hooksPath, or "" when neither file is in the way. It names the refused files
// while the other one still shows that the folder is Director's. When none would,
// install would refuse what is left as well, so then it names the whole folder.
func (p AntigravityPlugin) MoveFirst(hooksPath string) string {
	var refused []string
	proven := false
	for _, f := range []struct {
		path, refusal string
		present       bool
	}{{hooksPath, p.HooksRefusal, p.HooksPresent}, {p.ManifestPath, p.ManifestRefusal, p.ManifestPresent}} {
		if f.refusal != "" {
			refused = append(refused, f.path)
		} else if f.present {
			proven = true
		}
	}
	if len(refused) == 0 {
		return ""
	}
	if !proven {
		return moveFolderFirst(filepath.Dir(hooksPath))
	}
	return "move " + strings.Join(refused, " and ") + " aside first"
}

// moveFolderFirst names the place it has to leave, because agy loads every plugin
// folder it finds there, a renamed one too.
func moveFolderFirst(folder string) string {
	return fmt.Sprintf("move %s out of %s first", folder, filepath.Dir(folder))
}

func (p *AntigravityPlugin) inspectHooks(path, hooksDir string) {
	data, present, err := readAntigravityFile(path)
	p.HooksPresent = present
	if !present {
		return
	}
	var tree any
	var root map[string]json.RawMessage
	if err == nil {
		err = json.Unmarshal(bytes.TrimPrefix(data, []byte("\ufeff")), &tree)
	}
	if err == nil {
		p.Wired = antigravityHoldsCommand(tree, hooksDir)
		root, err = jsonObject(data)
	}
	if err != nil {
		p.HooksErr = err
		p.HooksRefusal = fmt.Sprintf("cannot be read or parsed (%v)", err)
		return
	}

	var foreign []string
	for name := range root {
		if name != antigravityName {
			foreign = append(foreign, name)
		}
	}
	var hook map[string]json.RawMessage
	if raw, ok := root[antigravityName]; ok && json.Unmarshal(raw, &hook) != nil {
		foreign = append(foreign, antigravityName)
	}
	owned := false
	for key, raw := range hook {
		where := antigravityName + "." + key
		switch {
		case key == "enabled":
			if b, ok := rawBool(raw); ok {
				p.hooksEnabled = &b
			} else {
				foreign = append(foreign, where)
			}
		case slices.ContainsFunc(antigravityEntries, func(e managedEntry) bool { return e.event == key }):
			ours, other := antigravityEventOwnership(raw, hooksDir)
			owned = owned || ours
			if other {
				foreign = append(foreign, where)
			}
		default:
			foreign = append(foreign, where)
		}
	}
	switch {
	case len(foreign) > 0:
		sort.Strings(foreign) // map iteration order is not a user-facing order
		p.HooksRefusal = fmt.Sprintf("holds content Director does not write (%s)", strings.Join(foreign, ", "))
	case !owned:
		p.HooksRefusal = "holds no Director command, so nothing shows it is Director's"
	}
	if hooksDir == "" {
		return
	}
	for _, e := range antigravityEntries {
		if !antigravityEventRuns(hook[e.event], e.matcher != "", antigravityCommandFor(hooksDir, e.shim)) {
			p.Unwired = append(p.Unwired, e.event)
		}
	}
}

func (p *AntigravityPlugin) inspectManifest() {
	data, present, err := readAntigravityFile(p.ManifestPath)
	p.ManifestPresent = present
	if !present {
		return
	}
	var root map[string]json.RawMessage
	if err == nil {
		root, err = jsonObject(data)
	}
	if err != nil {
		p.ManifestErr = err
		p.ManifestRefusal = fmt.Sprintf("cannot be read or parsed (%v)", err)
		return
	}
	p.ManifestNamed = copilotStringField(root, "name") == antigravityName
	ours := p.ManifestNamed &&
		copilotStringField(root, "description") == antigravityDescription &&
		copilotStringField(root, "repository") == antigravityRepository
	for key, raw := range root {
		switch key {
		case "name", "description", "repository":
		case "disabled":
			if b, ok := rawBool(raw); ok {
				p.manifestDisabled = &b
			} else {
				ours = false
			}
		default:
			ours = false
		}
	}
	p.ManifestOurs = ours
	if !ours {
		p.ManifestRefusal = "is not the manifest Director writes"
	}
}

// antigravityEventOwnership classifies the commands under one event: owned when
// one of them is Director's, foreign when anything there is something Director
// does not write. Flat entries and matcher groups are both read, so that a file
// of ours with an entry in the wrong shape can be rewritten.
func antigravityEventOwnership(raw json.RawMessage, hooksDir string) (owned, foreign bool) {
	var items []map[string]json.RawMessage
	if json.Unmarshal(raw, &items) != nil {
		return false, true
	}
	for _, item := range items {
		entries := []map[string]json.RawMessage{item}
		if nested, grouped := item["hooks"]; grouped {
			for key := range item {
				foreign = foreign || (key != "matcher" && key != "hooks")
			}
			entries = nil
			if json.Unmarshal(nested, &entries) != nil {
				foreign = true
			}
		}
		for _, e := range entries {
			if antigravityOwnedEntry(e, hooksDir) {
				owned = true
			} else {
				foreign = true
			}
		}
	}
	return owned, foreign
}

func antigravityOwnedEntry(e map[string]json.RawMessage, hooksDir string) bool {
	for key := range e {
		if !antigravityWrittenFields[key] {
			return false
		}
	}
	return copilotStringField(e, "type") == "command" && antigravityWrittenCommand(copilotStringField(e, "command"), hooksDir)
}

// antigravityWrittenCommand reports whether command is, whole, one Director writes:
// our tag and then one quoted path to one of our shims, in any directory, since an
// earlier install may have used another. The same without the tag is ours too when
// the path is under hooksDir, so that a reinstall can repair it. Anything around it
// is the user's, and both verbs would lose it.
func antigravityWrittenCommand(command, hooksDir string) bool {
	word, tagged := strings.CutPrefix(command, antigravityAgentMarker+" ")
	path := strings.ReplaceAll(strings.TrimSuffix(strings.TrimPrefix(word, "'"), "'"), `'\''`, "'")
	if shellquote.Single(path) != word && (tagged || path != word) {
		return false
	}
	return slices.ContainsFunc(ExpectedShims(), func(shim string) bool {
		if tagged {
			return filepath.Base(path) == shim
		}
		return hooksDir != "" && path == commandFor(hooksDir, shim)
	})
}

// antigravityLiveCommand reports whether command would run one of our shims: it
// holds our tag as its own shell word, or one of our shim paths, plain or quoted. It
// is the generous one of the two, for asking whether anything still needs the shims.
func antigravityLiveCommand(command, hooksDir string) bool {
	if slices.Contains(strings.Fields(command), antigravityAgentMarker) {
		return true
	}
	if hooksDir == "" {
		return false
	}
	for _, shim := range ExpectedShims() {
		path := commandFor(hooksDir, shim)
		if strings.Contains(command, path) || strings.Contains(command, shellquote.Single(path)) {
			return true
		}
	}
	return false
}

// antigravityHoldsCommand reports whether any object in the decoded tree holds a
// Director command. It is the liveness walk, so it is as generous as it can be: a
// command under a hook the user added, or with something of theirs around it, still
// runs.
func antigravityHoldsCommand(node any, hooksDir string) bool {
	switch v := node.(type) {
	case map[string]any:
		if antigravityLiveCommand(stringAt(v, "command"), hooksDir) {
			return true
		}
		for _, child := range v {
			if antigravityHoldsCommand(child, hooksDir) {
				return true
			}
		}
	case []any:
		for _, child := range v {
			if antigravityHoldsCommand(child, hooksDir) {
				return true
			}
		}
	}
	return false
}

// antigravityEventRuns reports whether the event's list runs command in the shape
// agy needs: flat, or for a grouped event under a matcher that takes every tool.
func antigravityEventRuns(raw json.RawMessage, grouped bool, command string) bool {
	var items []map[string]json.RawMessage
	if json.Unmarshal(raw, &items) != nil {
		return false
	}
	for _, item := range items {
		entries := []map[string]json.RawMessage{item}
		if grouped {
			if matcher, ok := rawString(item["matcher"]); !ok || (matcher != "*" && matcher != "") {
				continue
			}
			entries = nil
			if json.Unmarshal(item["hooks"], &entries) != nil {
				continue
			}
		}
		for _, e := range entries {
			// agy reads an entry without a type as a command.
			kind := "command"
			if raw, there := e["type"]; there {
				kind, _ = rawString(raw)
			}
			if kind == "command" && copilotStringField(e, "command") == command {
				return true
			}
		}
	}
	return false
}

// jsonObject decodes data as a JSON object. A bare null is none, although
// json.Unmarshal takes it for an empty one. agy accepts a leading UTF-8 byte
// order mark, which encoding/json does not.
func jsonObject(data []byte) (map[string]json.RawMessage, error) {
	var root map[string]json.RawMessage
	if err := json.Unmarshal(bytes.TrimPrefix(data, []byte("\ufeff")), &root); err != nil {
		return nil, err
	}
	if root == nil {
		return nil, errors.New("null is not a JSON object")
	}
	return root, nil
}

// rawString reads a JSON string; null and every other value are none.
func rawString(raw json.RawMessage) (value string, ok bool) {
	var v *string
	if json.Unmarshal(raw, &v) != nil || v == nil {
		return "", false
	}
	return *v, true
}

// rawBool reads a JSON true or false; null and every other value are neither.
func rawBool(raw json.RawMessage) (value, ok bool) {
	switch strings.TrimSpace(string(raw)) {
	case "true":
		return true, true
	case "false":
		return false, true
	}
	return false, false
}

// readAntigravityFile reads one of the plugin's files, or agy's config.json or
// settings.json, by the rules of ReadOpenCodePlugin: present is false only when nothing is there
// (event.PathTrulyAbsent), and a path that is not a regular file is refused
// before it is opened, so a FIFO cannot hang the read.
func readAntigravityFile(path string) (data []byte, present bool, err error) {
	fi, err := os.Stat(path)
	if err != nil {
		if event.PathTrulyAbsent(path, err) {
			return nil, false, nil
		}
		return nil, true, err
	}
	if !fi.Mode().IsRegular() {
		return nil, true, fmt.Errorf("%s is not a regular file (%s)", path, fi.Mode())
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, true, err
	}
	defer f.Close()
	data, err = io.ReadAll(io.LimitReader(f, maxAntigravityBytes+1))
	if err != nil {
		return nil, true, err
	}
	if len(data) > maxAntigravityBytes {
		return nil, true, fmt.Errorf("%s is larger than %d bytes", path, maxAntigravityBytes)
	}
	return data, true, nil
}

// antigravityFolder is a plugin folder that install and uninstall may act on.
type antigravityFolder struct {
	dir       string
	plugin    AntigravityPlugin
	leftovers []string // temporary files a killed write left under our own file names
	users     []string // everything else there that is not Director's
}

// proven reports whether one of the two files that show the folder is ours is there.
func (f antigravityFolder) proven() bool {
	return f.plugin.HooksPresent || f.plugin.ManifestPresent
}

func (f antigravityFolder) removeLeftovers() error {
	for _, path := range f.leftovers {
		if err := removeFileIfThere(path); err != nil {
			return err
		}
	}
	return nil
}

// readAntigravityFolder applies the ownership table, first match first, and
// returns an error for a folder that neither verb may touch:
//
//   - hooks.json or plugin.json is there and is not ours, or does not parse;
//   - the folder holds other files only;
//   - it is ours, and something other than a real directory stands where the skills
//     go: through a symlink, install would overwrite and uninstall delete files that
//     lie outside the folder;
//   - it is ours, and a skill's own path holds something that is not a regular file.
//
// Otherwise the folder is ours (one of the two proofs is there), or it is absent
// or empty. One proof never outweighs a foreign file beside it.
func readAntigravityFolder(hooksPath, hooksDir string) (antigravityFolder, error) {
	f := antigravityFolder{dir: filepath.Dir(hooksPath)}
	if filepath.Base(hooksPath) != antigravityHooksFile {
		return f, fmt.Errorf("%s is not named %s, the only hooks file agy reads in a plugin", hooksPath, antigravityHooksFile)
	}
	f.plugin.ManifestPath = filepath.Join(f.dir, antigravityManifestFile)
	switch fi, err := os.Stat(f.dir); {
	case err != nil && event.PathTrulyAbsent(f.dir, err):
		return f, nil
	case err != nil:
		return f, err
	case !fi.IsDir():
		return f, fmt.Errorf("%s is not a directory", f.dir)
	}
	f.plugin = InspectAntigravity(hooksPath, hooksDir)
	if reason := f.plugin.HooksRefusal; reason != "" {
		return f, fmt.Errorf("%s %s; %s", hooksPath, reason, f.plugin.MoveFirst(hooksPath))
	}
	if reason := f.plugin.ManifestRefusal; reason != "" {
		return f, fmt.Errorf("%s %s; %s", f.plugin.ManifestPath, reason, f.plugin.MoveFirst(hooksPath))
	}
	entries, err := os.ReadDir(f.dir)
	if err != nil {
		return f, err
	}
	skillsDir := filepath.Join(f.dir, antigravitySkillsDir)
	others, scan := 0, false // the entries of the folder itself that are not leftovers; whether one is skillsDir
	for _, e := range entries {
		path := filepath.Join(f.dir, e.Name())
		if antigravityLeftover(e, antigravityHooksFile) || antigravityLeftover(e, antigravityManifestFile) {
			f.leftovers = append(f.leftovers, path)
			continue
		}
		others++
		switch {
		case e.Name() == antigravityHooksFile || e.Name() == antigravityManifestFile:
		case path == skillsDir:
			scan = true
		default:
			f.users = append(f.users, path)
		}
	}
	if !f.proven() && others > 0 {
		return f, fmt.Errorf("it holds files, but neither %s nor %s to show that it is Director's; %s", antigravityHooksFile, antigravityManifestFile, moveFolderFirst(f.dir))
	}
	// Only for a folder that is ours, and before anything looks inside skillsDir.
	if err := CheckAntigravitySkillPaths(f.dir); err != nil {
		return f, err
	}
	if scan {
		skills, err := AntigravitySkillFiles(skillsDir)
		if err != nil {
			return f, err
		}
		if err := f.scanSkills(skillsDir, skills); err != nil {
			return f, err
		}
	}
	return f, nil
}

// CheckAntigravitySkillPaths reports what stands in the way of the skills in the
// plugin folder dir, and what to do about it: something other than a real
// directory where one goes, or other than a regular file at a skill's own path.
func CheckAntigravitySkillPaths(dir string) error {
	skillsDir := filepath.Join(dir, antigravitySkillsDir)
	skills, err := AntigravitySkillFiles(skillsDir)
	if err != nil {
		return err
	}
	dirs := []string{skillsDir} // before the ones inside it, so no check goes through a symlink
	for _, s := range skills {
		dirs = append(dirs, filepath.Dir(s.Path))
	}
	for _, d := range dirs {
		switch fi, err := os.Lstat(d); {
		case err != nil && !event.PathTrulyAbsent(d, err):
			return fmt.Errorf("%s cannot be read (%w); move it aside first", d, err)
		case err == nil && !fi.IsDir():
			return fmt.Errorf("%s is not a directory of the plugin's own (%s); move it aside first", d, fi.Mode())
		}
	}
	for _, s := range skills {
		// Lstat: what a link at this path leads to is not Director's to judge, and both
		// verbs would take the link.
		switch fi, err := os.Lstat(s.Path); {
		case err != nil && !event.PathTrulyAbsent(s.Path, err):
			return fmt.Errorf("%s cannot be read (%w); move it aside first", s.Path, err)
		case err == nil && !fi.Mode().IsRegular():
			return fmt.Errorf("%s is not a regular file (%s); move it aside first", s.Path, fi.Mode())
		}
	}
	return nil
}

// scanSkills sorts what the skills directory holds into leftovers and the user's
// files. The directories Director writes are known to be real ones here.
func (f *antigravityFolder) scanSkills(dir string, skills []File) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, e := range entries {
		path := filepath.Join(dir, e.Name())
		ours := slices.ContainsFunc(skills, func(s File) bool { return filepath.Dir(s.Path) == path })
		if !ours {
			f.users = append(f.users, path)
			continue
		}
		files, err := os.ReadDir(path)
		if err != nil {
			return err
		}
		for _, file := range files {
			switch inner := filepath.Join(path, file.Name()); {
			case file.Name() == antigravitySkillFile:
			case antigravityLeftover(file, antigravitySkillFile):
				f.leftovers = append(f.leftovers, inner)
			default:
				f.users = append(f.users, inner)
			}
		}
	}
	return nil
}

// antigravityLeftover reports whether e is a temporary file writeFileAtomic left
// for the file called name.
func antigravityLeftover(e fs.DirEntry, name string) bool {
	return e.Type().IsRegular() && strings.HasPrefix(e.Name(), "."+name+".tmp-")
}

func removeFileIfThere(path string) error {
	if err := antigravityRemove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("remove %s: %w", path, err)
	}
	return nil
}

// removeEmptyDir removes path only when it is a real directory with nothing in
// it: os.Remove of a symlink would take the user's link whatever it points at.
func removeEmptyDir(path string) error {
	fi, err := os.Lstat(path)
	if err != nil || !fi.IsDir() {
		return nil
	}
	if entries, err := os.ReadDir(path); err != nil || len(entries) > 0 {
		return nil
	}
	return removeFileIfThere(path)
}

// absHooksDir resolves a relative DIRECTOR_HOOKS_DIR against the working directory,
// for what install writes and uninstall removes: agy runs a hook in the plugin's
// folder, and the parent of a path such as "." is not found in its text. "" stays "",
// which stands for a hooks dir that cannot be resolved. DefaultBinPath keeps the
// path as given on purpose: doctor must see that it is relative, and not run what a
// checkout may have put there.
func absHooksDir(hooksDir string) string {
	if hooksDir == "" {
		return ""
	}
	if abs, err := filepath.Abs(hooksDir); err == nil {
		return abs
	}
	return hooksDir
}

// antigravityCommandFor builds the command for one shim: the agent tag, then the
// shim path quoted for the `sh -c` agy runs it through.
func antigravityCommandFor(hooksDir, shim string) string {
	return antigravityAgentMarker + " " + shellquote.Single(commandFor(hooksDir, shim))
}

// writeAntigravityHooks writes the whole hooks.json, keeping the user's switch.
func writeAntigravityHooks(path, hooksDir string, enabled *bool) error {
	hook := map[string]any{}
	if enabled != nil {
		hook["enabled"] = *enabled
	}
	for _, e := range antigravityEntries {
		command := antigravityHook{Type: "command", Command: antigravityCommandFor(hooksDir, e.shim), Timeout: antigravityHookTimeoutSec}
		if e.matcher == "" {
			hook[e.event] = []antigravityHook{command}
		} else {
			hook[e.event] = []antigravityGroup{{Matcher: e.matcher, Hooks: []antigravityHook{command}}}
		}
	}
	return writeAntigravityJSON(path, map[string]any{antigravityName: hook})
}

func writeAntigravityManifest(path string, disabled *bool) error {
	return writeAntigravityJSON(path, antigravityManifest{
		Name:        antigravityName,
		Description: antigravityDescription,
		Repository:  antigravityRepository,
		Disabled:    disabled,
	})
}

func writeAntigravityJSON(path string, v any) error {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return fmt.Errorf("install: marshal %s: %w", path, err)
	}
	return antigravityWriteFile(path, append(data, '\n'), 0o644)
}

func writeAntigravitySkills(skillsDir string) error {
	files, err := AntigravitySkillFiles(skillsDir)
	if err != nil {
		return err
	}
	for _, f := range files {
		dir := filepath.Dir(f.Path)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return fmt.Errorf("install: create skill dir %s: %w", dir, err)
		}
		if err := antigravityWriteFile(f.Path, f.Data, 0o644); err != nil {
			return err
		}
	}
	return nil
}

// AntigravitySwitchWarnings says why agy would not run the plugin of hooksPath
// although it is installed, one sentence per switch, or that this cannot be told.
// agy looks first for the folder's name under "plugins" in its config.json,
// wherever the plugin is, and at "disabled" in plugin.json only when there is no
// entry. "enabled": false in hooks.json is a third switch. An empty configPath
// reads as no config.json.
func AntigravitySwitchWarnings(hooksPath, configPath string) []string {
	p := InspectAntigravity(hooksPath, "")
	name := filepath.Base(filepath.Dir(hooksPath))
	var out []string
	enabled, listed, err := antigravityConfigEntry(configPath, name)
	switch {
	case err != nil:
		out = append(out, fmt.Sprintf("cannot read %s (%v), so whether the plugin is switched on is unknown", configPath, err))
	case listed && !enabled:
		out = append(out, fmt.Sprintf("the plugin is switched off in %s (plugins.%s.enabled is false), so agy loads none of it; `agy plugin enable %s` turns it on", configPath, name, name))
	case !listed && p.manifestDisabled != nil && *p.manifestDisabled:
		out = append(out, fmt.Sprintf("the plugin is switched off by \"disabled\": true in %s, so agy loads none of it; `agy plugin enable %s` turns it on", p.ManifestPath, name))
	}
	if p.hooksEnabled != nil && !*p.hooksEnabled {
		out = append(out, fmt.Sprintf("the hooks are switched off by \"enabled\": false in %s; a reinstall keeps that switch, so change it there", hooksPath))
	}
	return out
}

// antigravityConfigEntry reads plugins.<name>.enabled from agy's config.json.
// listed is false when there is no file or no entry.
func antigravityConfigEntry(path, name string) (enabled, listed bool, err error) {
	if path == "" {
		return false, false, nil
	}
	data, present, err := readAntigravityFile(path)
	if err != nil || !present {
		return false, false, err
	}
	config, err := jsonObject(data)
	if err != nil {
		return false, false, err
	}
	// Only our entry is decoded further: another plugin's says nothing about ours.
	var plugins map[string]json.RawMessage
	if raw, ok := config["plugins"]; ok {
		if err := json.Unmarshal(raw, &plugins); err != nil {
			return false, false, err
		}
	}
	raw, ok := plugins[name]
	if !ok {
		return false, false, nil
	}
	var entry map[string]json.RawMessage
	if err := json.Unmarshal(raw, &entry); err != nil {
		return false, false, fmt.Errorf("plugins.%s: %w", name, err)
	}
	enabled, ok = rawBool(entry["enabled"])
	if !ok {
		return false, false, fmt.Errorf("plugins.%s has no \"enabled\" true or false", name)
	}
	return enabled, true, nil
}

// AntigravityHubRule is the permission rule that lets the commands agy runs in its
// terminal sandbox read and write hub.
func AntigravityHubRule(hub string) string { return "write_file(" + hub + ")" }

// AntigravityHubAccess reports what the permission rules in agy's settings.json say
// about its sandbox and hub, which must be absolute. allowed is true when
// permissions.allow has a write_file rule that covers hub and no rule takes it back.
// denies are the rules in permissions.deny that do, for hub or a part of it: agy lets
// a deny win, and to deny the read denies the write. A rule in permissions.ask changes
// nothing for the sandbox. No file and no rule are the zero values.
//
// These are the rules of agy's Global scope. Those of its Project and Shared scopes
// are in other files, in a form agy does not document, and are not read.
func AntigravityHubAccess(settingsPath, hub string) (allowed bool, denies []string, err error) {
	data, present, err := readAntigravityFile(settingsPath)
	if err != nil || !present {
		return false, nil, err
	}
	root, err := jsonObject(data)
	if err != nil {
		return false, nil, err
	}
	// Decoded one level at a time: nothing else in the file says anything about
	// these rules.
	var permissions map[string]json.RawMessage
	if raw, ok := root["permissions"]; ok {
		if err := json.Unmarshal(raw, &permissions); err != nil {
			return false, nil, fmt.Errorf("permissions: %w", err)
		}
	}
	// matching is the rules of a list with one of actions and a target that matches.
	matching := func(list string, matches func(target string) bool, actions ...string) ([]string, error) {
		var rules []json.RawMessage
		if raw, ok := permissions[list]; ok {
			if err := json.Unmarshal(raw, &rules); err != nil {
				return nil, fmt.Errorf("permissions.%s: %w", list, err)
			}
		}
		var out []string
		for _, raw := range rules {
			rule, _ := rawString(raw)
			action, target, _ := strings.Cut(rule, "(")
			target, closed := strings.CutSuffix(target, ")")
			if closed && slices.Contains(actions, action) && matches(target) {
				out = append(out, rule)
			}
		}
		return out, nil
	}
	covers := func(target string) bool { return target == "*" || isOrHolds(target, hub) }
	closes := func(target string) bool { return covers(target) || isOrHolds(hub, target) }
	denies, err = matching("deny", closes, "write_file", "read_file")
	if err != nil {
		return false, nil, err
	}
	allows, err := matching("allow", covers, "write_file")
	if err != nil {
		return false, nil, err
	}
	return len(allows) > 0 && len(denies) == 0, denies, nil
}

// isOrHolds reports whether dir is path or a folder above it, by name: symlinks are
// not followed. One absolute and one relative path are neither, because filepath.Rel
// refuses them: agy's sandbox takes no relative or `~` target.
func isOrHolds(dir, path string) bool {
	rel, err := filepath.Rel(dir, path)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}
