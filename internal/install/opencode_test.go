package install

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
)

// opencode_test.go exercises the OpenCode delivery target: the pure file drop
// (templated plugin + director-*.md commands, no config merge anywhere), the
// managed-marker discipline on uninstall, and the three-way bin-symlink reclaim
// (the plugin's fallback tier shares the symlink with the CC/Codex shims but
// not the shims themselves).

// setupOpenCode isolates every default the OpenCode install/uninstall paths
// resolve — its own plugin/commands targets plus the shared hooks dir and the
// other targets' probes (which UninstallOpenCode consults for the symlink
// reclaim) — so no test ever reads or writes the developer's real config.
func setupOpenCode(t *testing.T) (pluginPath, commandsDir, hooksDir string) {
	t.Helper()
	hooksDir = filepath.Join(t.TempDir(), "hooks")
	t.Setenv(hooksDirEnv, hooksDir)
	t.Setenv(settingsPathEnv, filepath.Join(t.TempDir(), "settings.json"))
	t.Setenv(commandsDirEnv, filepath.Join(t.TempDir(), "commands"))
	t.Setenv(codexHooksPathEnv, filepath.Join(t.TempDir(), "codex-hooks.json"))
	t.Setenv(codexSkillsDirEnv, filepath.Join(t.TempDir(), "skills"))
	t.Setenv(copilotHooksPathEnv, filepath.Join(t.TempDir(), "copilot", "director.json"))
	t.Setenv(antigravityHooksPathEnv, filepath.Join(t.TempDir(), "antigravity", "hooks.json"))
	pluginPath = filepath.Join(t.TempDir(), "plugin", "director.js")
	t.Setenv(opencodePluginPathEnv, pluginPath)
	commandsDir = filepath.Join(t.TempDir(), "oc-command")
	t.Setenv(opencodeCommandsDirEnv, commandsDir)
	return pluginPath, commandsDir, hooksDir
}

// TestInstallOpenCodeWritesTemplatedPlugin: the plugin materializes with the
// managed marker intact and the fallback-binary placeholder templated to this
// install's symlink path, and re-install is byte-idempotent.
func TestInstallOpenCodeWritesTemplatedPlugin(t *testing.T) {
	pluginPath, _, hooksDir := setupOpenCode(t)

	if err := InstallOpenCode(pluginPath); err != nil {
		t.Fatalf("InstallOpenCode: %v", err)
	}
	b, err := os.ReadFile(pluginPath)
	if err != nil {
		t.Fatalf("plugin not materialized: %v", err)
	}
	if !strings.Contains(string(b), opencodeManagedMarker) {
		t.Errorf("plugin lost the managed marker %q", opencodeManagedMarker)
	}
	if strings.Contains(string(b), opencodeBinPlaceholder) {
		t.Errorf("plugin still carries the untemplated placeholder %s", opencodeBinPlaceholder)
	}
	// Compare against the JSON-encoded literal, not the raw path: on Windows
	// the encoder escapes the backslashes, so the raw form never appears.
	wantBin, err := json.Marshal(filepath.Join(filepath.Dir(hooksDir), "bin", "director"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), string(wantBin)) {
		t.Errorf("plugin fallback path not templated to %s:\n%.400s", wantBin, b)
	}

	before := string(b)
	if err := InstallOpenCode(pluginPath); err != nil {
		t.Fatalf("re-InstallOpenCode: %v", err)
	}
	after, err := os.ReadFile(pluginPath)
	if err != nil {
		t.Fatal(err)
	}
	if before != string(after) {
		t.Errorf("re-install is not idempotent")
	}
}

// TestOpenCodePluginIsTheDualShape pins the one-file contract (#89) on the text
// install writes: both OpenCode majors scan the same plugin dir and each rejects a
// file in the other's shape, so the plugin must default-export one object carrying
// BOTH entry points, and must export nothing else: a named export is dead weight
// on the loaders verified here (1.18.3 and later ignore it beside a default with
// server()), and would be a second plugin on any older loader that walks every
// export. The behavior behind the shape is executed by TestOpenCodePluginNodeSmoke;
// this runs everywhere.
func TestOpenCodePluginIsTheDualShape(t *testing.T) {
	pluginPath, _, _ := setupOpenCode(t)
	if err := InstallOpenCode(pluginPath); err != nil {
		t.Fatalf("InstallOpenCode: %v", err)
	}
	b, err := os.ReadFile(pluginPath)
	if err != nil {
		t.Fatal(err)
	}
	src := string(b)

	if first, _, _ := strings.Cut(src, "\n"); !strings.Contains(first, opencodeManagedMarker) {
		t.Errorf("the managed marker must sit on the first line, got %q", first)
	}
	m := regexp.MustCompile(`(?m)^export\s+default\s*\{([^}]*)\}`).FindStringSubmatch(src)
	if m == nil {
		t.Fatal("plugin has no `export default { ... }` object")
	}
	for _, field := range []string{"id: \"director\"", "setup", "server"} {
		if !strings.Contains(m[1], field) {
			t.Errorf("default export lacks %q: %s", field, m[1])
		}
	}
	// Every export statement in the file must be the one default export.
	for _, line := range regexp.MustCompile(`(?m)^export\b.*$`).FindAllString(src, -1) {
		if !strings.HasPrefix(line, "export default {") {
			t.Errorf("unexpected export (only the default export belongs here): %q", line)
		}
	}
	if strings.Contains(src, "export const DirectorPlugin") {
		t.Errorf("the v1 named export must be gone: the default's server() replaces it")
	}
}

// TestInstallOpenCodeWritesCommands: the boundary commands land flat as
// director-<name>.md with every CC-namespaced cross-reference rewritten to
// OpenCode's /director-<name> form (the filename IS the command name there, so
// no name: frontmatter transform is needed).
func TestInstallOpenCodeWritesCommands(t *testing.T) {
	pluginPath, commandsDir, _ := setupOpenCode(t)

	if err := InstallOpenCode(pluginPath); err != nil {
		t.Fatalf("InstallOpenCode: %v", err)
	}
	for _, name := range []string{"director-adopt.md", "director-complete.md", "director-handoff.md"} {
		b, err := os.ReadFile(filepath.Join(commandsDir, name))
		if err != nil {
			t.Fatalf("command %s not materialized: %v", name, err)
		}
		if strings.Contains(string(b), "/director:") {
			t.Errorf("%s still carries a CC-namespaced /director: reference", name)
		}
	}
	// complete's advice to use the handoff command must now be the flat form.
	b, err := os.ReadFile(filepath.Join(commandsDir, "director-complete.md"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), "/director-handoff") {
		t.Errorf("director-complete.md should cross-reference /director-handoff:\n%.400s", b)
	}
}

// TestUninstallOpenCodeRemovesOnlyItsOwn: uninstall removes the managed plugin
// and the director-*.md commands but never a foreign command in the shared dir.
// This is an opencode-only machine, so the bin symlink is reclaimed too.
func TestUninstallOpenCodeRemovesOnlyItsOwn(t *testing.T) {
	pluginPath, commandsDir, hooksDir := setupOpenCode(t)
	if err := InstallOpenCode(pluginPath); err != nil {
		t.Fatalf("InstallOpenCode: %v", err)
	}
	foreign := filepath.Join(commandsDir, "my-command.md")
	if err := os.WriteFile(foreign, []byte("mine"), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := UninstallOpenCode(pluginPath); err != nil {
		t.Fatalf("UninstallOpenCode: %v", err)
	}
	if _, err := os.Stat(pluginPath); !os.IsNotExist(err) {
		t.Errorf("managed plugin survived uninstall (err=%v)", err)
	}
	for _, name := range []string{"director-adopt.md", "director-complete.md", "director-handoff.md"} {
		if _, err := os.Stat(filepath.Join(commandsDir, name)); !os.IsNotExist(err) {
			t.Errorf("command %s survived uninstall (err=%v)", name, err)
		}
	}
	if _, err := os.Stat(foreign); err != nil {
		t.Errorf("foreign command removed by uninstall: %v", err)
	}
	if runtime.GOOS != "windows" { // the bin symlink is unix-only (writeBinSymlink no-ops on windows)
		if _, err := os.Lstat(filepath.Join(filepath.Dir(hooksDir), "bin", "director")); !os.IsNotExist(err) {
			t.Errorf("opencode-only machine: uninstall must reclaim the bin symlink (err=%v)", err)
		}
	}
}

// TestInstallOpenCodeRefusesForeignPlugin: an existing director.js without the
// managed marker is someone else's file — install must refuse BEFORE writing
// any artifact (preflight-first ordering), preserving the foreign bytes and
// leaving no commands or symlink behind.
func TestInstallOpenCodeRefusesForeignPlugin(t *testing.T) {
	pluginPath, commandsDir, hooksDir := setupOpenCode(t)
	if err := os.MkdirAll(filepath.Dir(pluginPath), 0o755); err != nil {
		t.Fatal(err)
	}
	foreign := []byte("export const Mine = async () => ({})")
	if err := os.WriteFile(pluginPath, foreign, 0o644); err != nil {
		t.Fatal(err)
	}

	if err := InstallOpenCode(pluginPath); err == nil {
		t.Fatal("InstallOpenCode over an unmarked plugin should refuse, got nil")
	}
	b, err := os.ReadFile(pluginPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(b) != string(foreign) {
		t.Errorf("foreign plugin bytes were changed by the refused install:\n%s", b)
	}
	if _, err := os.Stat(filepath.Join(commandsDir, "director-complete.md")); !os.IsNotExist(err) {
		t.Errorf("refused install still wrote command files (err=%v)", err)
	}
	if _, err := os.Lstat(filepath.Join(filepath.Dir(hooksDir), "bin", "director")); !os.IsNotExist(err) {
		t.Errorf("refused install still wrote the bin symlink (err=%v)", err)
	}
}

// TestInstallOpenCodeRefusesUnreadablePlugin: an existing plugin file the
// preflight cannot READ is neither absent nor provably ours — refuse with the
// inspect error (distinct from the unmarked refusal), never write through it.
func TestInstallOpenCodeRefusesUnreadablePlugin(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("0o000 does not make a file unreadable on windows")
	}
	if os.Getuid() == 0 {
		t.Skip("root ignores file modes")
	}
	pluginPath, _, _ := setupOpenCode(t)
	if err := os.MkdirAll(filepath.Dir(pluginPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(pluginPath, []byte("unreadable"), 0o000); err != nil {
		t.Fatal(err)
	}

	err := InstallOpenCode(pluginPath)
	if err == nil {
		t.Fatal("InstallOpenCode over an unreadable plugin should refuse, got nil")
	}
	if !strings.Contains(err.Error(), "inspect plugin path") {
		t.Errorf("unreadable plugin should get the inspect refusal, got: %v", err)
	}
}

// TestInstallOpenCodeTemplatesHostilePathSafely: a hooks-dir override carrying
// quote/backslash characters must still produce a syntactically valid plugin —
// the fallback path is substituted as a complete JSON-encoded string literal,
// never spliced raw into quotes.
func TestInstallOpenCodeTemplatesHostilePathSafely(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip(`" is not a legal path character on windows; the hostile-path scenario is unix-only`)
	}
	pluginPath, _, _ := setupOpenCode(t)
	hostile := filepath.Join(t.TempDir(), `bad"root\dir`, "hooks")
	t.Setenv(hooksDirEnv, hostile)

	if err := InstallOpenCode(pluginPath); err != nil {
		t.Fatalf("InstallOpenCode: %v", err)
	}
	b, err := os.ReadFile(pluginPath)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), opencodeBinPlaceholder) {
		t.Errorf("plugin still carries the untemplated placeholder")
	}
	wantLiteral, err := json.Marshal(filepath.Join(binDirFor(hostile), "director"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), "return "+string(wantLiteral)+"\n") {
		t.Errorf("fallback path not substituted as a JSON string literal; want %s in:\n%.400s", wantLiteral, b)
	}
}

// TestUninstallOpenCodeRefusesForeignPlugin: a director.js without the managed
// marker is someone else's file — refuse rather than delete it, the file-drop
// analog of the merge's refuse-on-foreign-shape stance.
func TestUninstallOpenCodeRefusesForeignPlugin(t *testing.T) {
	pluginPath, _, _ := setupOpenCode(t)
	if err := os.MkdirAll(filepath.Dir(pluginPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(pluginPath, []byte("export const Mine = async () => ({})"), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := UninstallOpenCode(pluginPath); err == nil {
		t.Fatal("UninstallOpenCode on an unmarked plugin should refuse, got nil")
	}
	if _, err := os.Stat(pluginPath); err != nil {
		t.Errorf("foreign plugin was removed despite the refusal: %v", err)
	}
}

// TestUninstallOpenCodeMissingFileNoop: an absent plugin means no OpenCode
// install to undo — total no-op, commands included, mirroring the CC/Codex
// missing-file stance.
func TestUninstallOpenCodeMissingFileNoop(t *testing.T) {
	pluginPath, commandsDir, _ := setupOpenCode(t)
	if err := os.MkdirAll(commandsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	stale := filepath.Join(commandsDir, "director-complete.md")
	if err := os.WriteFile(stale, []byte("stale copy"), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := UninstallOpenCode(pluginPath); err != nil {
		t.Fatalf("UninstallOpenCode on missing plugin errored: %v", err)
	}
	if _, err := os.Stat(stale); err != nil {
		t.Errorf("UninstallOpenCode on missing plugin must not remove commands: %v", err)
	}
}

// TestUninstallOpenCodeSparesSymlinkWhenCCPresent: while the default CC
// settings.json still carries Director-managed entries, the opencode uninstall
// leaves the shared bin symlink — the CC shims' fallback tier probes it.
func TestUninstallOpenCodeSparesSymlinkWhenCCPresent(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("bin symlink is unix-only")
	}
	pluginPath, _, hooksDir := setupOpenCode(t)
	if err := Install(os.Getenv(settingsPathEnv)); err != nil {
		t.Fatalf("Install: %v", err)
	}
	if err := InstallOpenCode(pluginPath); err != nil {
		t.Fatalf("InstallOpenCode: %v", err)
	}

	if err := UninstallOpenCode(pluginPath); err != nil {
		t.Fatalf("UninstallOpenCode: %v", err)
	}
	if _, err := os.Lstat(filepath.Join(filepath.Dir(hooksDir), "bin", "director")); err != nil {
		t.Errorf("opencode uninstall removed the bin symlink a CC install still references: %v", err)
	}
}

// TestUninstallCodexSparesSymlinkWhenOpenCodePresent: a Codex uninstall on a
// machine where only an OpenCode install remains must reclaim the shims
// (nothing left uses them) but spare the bin symlink the plugin's fallback
// tier probes — the Codex twin of the CC-side test below.
func TestUninstallCodexSparesSymlinkWhenOpenCodePresent(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("bin symlink is unix-only")
	}
	pluginPath, _, hooksDir := setupOpenCode(t)
	codexHooks := os.Getenv(codexHooksPathEnv)
	if err := InstallCodex(codexHooks); err != nil {
		t.Fatalf("InstallCodex: %v", err)
	}
	if err := InstallOpenCode(pluginPath); err != nil {
		t.Fatalf("InstallOpenCode: %v", err)
	}

	if err := UninstallCodex(codexHooks); err != nil {
		t.Fatalf("UninstallCodex: %v", err)
	}
	if _, err := os.Stat(filepath.Join(hooksDir, "sessionstart.sh")); !os.IsNotExist(err) {
		t.Errorf("codex uninstall must reclaim the shims — OpenCode does not use them (err=%v)", err)
	}
	if _, err := os.Lstat(filepath.Join(filepath.Dir(hooksDir), "bin", "director")); err != nil {
		t.Errorf("codex uninstall removed the bin symlink the OpenCode plugin still probes: %v", err)
	}
}

// TestUninstallSparesSymlinkWhenOpenCodePresent is the mirror: a CC uninstall
// on a machine whose OpenCode install remains must reclaim the shims (nothing
// else uses them) but spare the bin symlink the plugin's fallback tier probes.
func TestUninstallSparesSymlinkWhenOpenCodePresent(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("bin symlink is unix-only")
	}
	pluginPath, _, hooksDir := setupOpenCode(t)
	settings := os.Getenv(settingsPathEnv)
	if err := Install(settings); err != nil {
		t.Fatalf("Install: %v", err)
	}
	if err := InstallOpenCode(pluginPath); err != nil {
		t.Fatalf("InstallOpenCode: %v", err)
	}

	if err := Uninstall(settings); err != nil {
		t.Fatalf("Uninstall: %v", err)
	}
	if _, err := os.Stat(filepath.Join(hooksDir, "sessionstart.sh")); !os.IsNotExist(err) {
		t.Errorf("CC uninstall must reclaim the shims — OpenCode does not use them (err=%v)", err)
	}
	if _, err := os.Lstat(filepath.Join(filepath.Dir(hooksDir), "bin", "director")); err != nil {
		t.Errorf("CC uninstall removed the bin symlink the OpenCode plugin still probes: %v", err)
	}
}

// TestUninstallOpenCodeSparesSharedWhenDefaultInstallPresent is the OpenCode
// half of the self-probe rule: a custom-path plugin uninstall while the DEFAULT
// plugin is still in place must leave the /director-* commands that install
// writes for it (and the bin symlink its fallback tier probes). Only the
// default-path uninstall, which removes that plugin first, reclaims.
func TestUninstallOpenCodeSparesSharedWhenDefaultInstallPresent(t *testing.T) {
	defaultPath, commandsDir, hooksDir := setupOpenCode(t)
	if err := InstallOpenCode(defaultPath); err != nil {
		t.Fatalf("InstallOpenCode (default path): %v", err)
	}
	customPath := filepath.Join(t.TempDir(), "custom", "director.js")
	if err := InstallOpenCode(customPath); err != nil {
		t.Fatalf("InstallOpenCode (custom path): %v", err)
	}

	if err := UninstallOpenCode(customPath); err != nil {
		t.Fatalf("UninstallOpenCode: %v", err)
	}
	if _, err := os.Stat(filepath.Join(commandsDir, "director-complete.md")); err != nil {
		t.Errorf("custom-path uninstall removed the commands the default plugin still provides: %v", err)
	}
	if _, err := os.Stat(defaultPath); err != nil {
		t.Errorf("custom-path uninstall removed the default plugin: %v", err)
	}
	if runtime.GOOS != "windows" { // the bin symlink is unix-only
		if _, err := os.Lstat(filepath.Join(filepath.Dir(hooksDir), "bin", "director")); err != nil {
			t.Errorf("custom-path uninstall removed the bin symlink the default plugin still probes: %v", err)
		}
	}

	// The default-path uninstall still reclaims once it is alone.
	if err := UninstallOpenCode(defaultPath); err != nil {
		t.Fatalf("UninstallOpenCode (default path): %v", err)
	}
	if _, err := os.Stat(filepath.Join(commandsDir, "director-complete.md")); !os.IsNotExist(err) {
		t.Errorf("default-path uninstall must reclaim the commands when nothing else provides them (err=%v)", err)
	}
	if runtime.GOOS != "windows" {
		if _, err := os.Lstat(filepath.Join(filepath.Dir(hooksDir), "bin", "director")); !os.IsNotExist(err) {
			t.Errorf("default-path uninstall must reclaim the bin symlink (err=%v)", err)
		}
	}
}

// TestOpenCodePluginPresentReportsWhatItCannotRead: nothing at the path is
// (false, nil); a managed plugin is (true, nil) and a file without the marker
// (false, nil); a file that exists but cannot be read, or a symlink whose target
// is gone, is (false, err) so that a caller reporting on the install (doctor)
// does not let it vanish.
func TestOpenCodePluginPresentReportsWhatItCannotRead(t *testing.T) {
	dir := t.TempDir()
	write := func(name, content string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}
	check := func(label, path string, wantPresent, wantErr bool) {
		t.Helper()
		present, err := OpenCodePluginPresent(path)
		if present != wantPresent || (err != nil) != wantErr {
			t.Errorf("%s: OpenCodePluginPresent = (%v, %v), want present=%v error=%v", label, present, err, wantPresent, wantErr)
		}
	}
	check("empty path", "", false, false)
	check("missing", filepath.Join(dir, "missing.js"), false, false)
	check("managed", write("managed.js", "// "+opencodeManagedMarker+"\n"), true, false)
	check("foreign", write("foreign.js", "export default {}\n"), false, false)

	if runtime.GOOS == "windows" {
		return // no symlinks or permission bits to exercise
	}
	dangling := filepath.Join(dir, "dangling.js")
	if err := os.Symlink(filepath.Join(dir, "gone.js"), dangling); err != nil {
		t.Fatal(err)
	}
	check("dangling symlink", dangling, false, true)
	// A symlink above the path whose target is gone is a broken surface too, as
	// the store reads it, not an absent plugin.
	danglingDir := filepath.Join(dir, "dangling-dir")
	if err := os.Symlink(filepath.Join(dir, "gone-dir"), danglingDir); err != nil {
		t.Fatal(err)
	}
	check("dangling plugin dir", filepath.Join(danglingDir, "director.js"), false, true)
	// An ancestor that is a file is not an absence either.
	check("ancestor is a file", filepath.Join(write("a-file", "x"), "director.js"), false, true)
	// Not a regular file: refused without a read.
	if err := os.Mkdir(filepath.Join(dir, "a-dir.js"), 0o755); err != nil {
		t.Fatal(err)
	}
	check("directory", filepath.Join(dir, "a-dir.js"), false, true)
	// Only the first maxPluginBytes are read: a managed plugin that is far larger
	// than the real one is still found by its marker at the top.
	check("large managed", write("large.js", "// "+opencodeManagedMarker+"\n"+strings.Repeat("x", 2*maxPluginBytes)), true, false)
	if os.Geteuid() != 0 {
		unreadable := write("unreadable.js", "// "+opencodeManagedMarker+"\n")
		if err := os.Chmod(unreadable, 0o000); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { os.Chmod(unreadable, 0o644) })
		check("unreadable", unreadable, false, true)
	}
}

// b41c438PluginPresent is OpenCodePluginPresent exactly as b41c438 wrote it, kept
// here as the reference the uninstall gate is held to: the whole file is read, and
// any error reads as "not present".
func b41c438PluginPresent(path string) bool {
	data, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	return strings.Contains(string(data), opencodeManagedMarker)
}

// TestOpenCodeInstallPresentDecidesAsB41c438Did pins the answer of the probe the
// uninstall gates use (opencodeInstallPresent) to b41c438's, on the inputs where
// the bounded, error-reporting probe doctor uses (OpenCodePluginPresent) answers
// differently: a managed plugin whose marker lies past the doctor bound must
// still read as present, or another target's uninstall removes the fallback
// binary that plugin uses; and a file that cannot be read, a dangling symlink, a
// directory and nothing at all must all read as absent, with no error to act on.
func TestOpenCodeInstallPresentDecidesAsB41c438Did(t *testing.T) {
	pluginPath, _, _ := setupOpenCode(t)
	dir := filepath.Dir(pluginPath)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	marker := "// " + opencodeManagedMarker + "\n"

	type input struct {
		name  string
		setup func(t *testing.T)
		want  bool
	}
	inputs := []input{
		{"marker at the top", func(t *testing.T) { writeFile(t, pluginPath, marker) }, true},
		{"marker after 1 MiB", func(t *testing.T) { writeFile(t, pluginPath, strings.Repeat("x", 1<<20)+"\n"+marker) }, true},
		{"marker after 2 MiB", func(t *testing.T) { writeFile(t, pluginPath, strings.Repeat("x", 2<<20)+"\n"+marker) }, true},
		{"foreign file", func(t *testing.T) { writeFile(t, pluginPath, "export default {}\n") }, false},
		{"absent", func(t *testing.T) {}, false},
		{"directory", func(t *testing.T) {
			if err := os.Mkdir(pluginPath, 0o755); err != nil {
				t.Fatal(err)
			}
		}, false},
	}
	if runtime.GOOS != "windows" {
		inputs = append(inputs, input{"dangling symlink", func(t *testing.T) {
			if err := os.Symlink(filepath.Join(dir, "gone.js"), pluginPath); err != nil {
				t.Fatal(err)
			}
		}, false})
		if os.Geteuid() != 0 {
			inputs = append(inputs, input{"unreadable file", func(t *testing.T) {
				writeFile(t, pluginPath, marker)
				if err := os.Chmod(pluginPath, 0o000); err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { os.Chmod(pluginPath, 0o644) })
			}, false})
		}
	}
	for _, in := range inputs {
		t.Run(in.name, func(t *testing.T) {
			if err := os.RemoveAll(pluginPath); err != nil {
				t.Fatal(err)
			}
			in.setup(t)
			if got := opencodeInstallPresent(); got != in.want {
				t.Errorf("opencodeInstallPresent() = %v, want %v", got, in.want)
			}
			if ref := b41c438PluginPresent(pluginPath); ref != in.want {
				t.Fatalf("the b41c438 reference answers %v here, the case's expectation %v is wrong", ref, in.want)
			}
		})
	}
}

// TestUninstallSparesSymlinkForAManagedPluginPastTheDoctorBound is the failure the
// bounded probe caused when the uninstall gates used it: a managed plugin with
// more than 1 MiB before its marker read as absent, so another target's uninstall
// removed the fallback binary that plugin still uses.
func TestUninstallSparesSymlinkForAManagedPluginPastTheDoctorBound(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("bin symlink is unix-only")
	}
	pluginPath, _, hooksDir := setupOpenCode(t)
	codexHooks := os.Getenv(codexHooksPathEnv)
	if err := InstallCodex(codexHooks); err != nil {
		t.Fatalf("InstallCodex: %v", err)
	}
	if err := InstallOpenCode(pluginPath); err != nil {
		t.Fatalf("InstallOpenCode: %v", err)
	}
	// The managed plugin, grown past the bound with the marker line pushed beyond it.
	body, err := os.ReadFile(pluginPath)
	if err != nil {
		t.Fatal(err)
	}
	grown := strings.Replace(string(body), opencodeManagedMarker, strings.Repeat("x", 2*maxPluginBytes)+"\n// "+opencodeManagedMarker, 1)
	if strings.Index(grown, opencodeManagedMarker) <= maxPluginBytes {
		t.Fatal("setup: the marker must lie past the doctor bound")
	}
	writeFile(t, pluginPath, grown)

	if err := UninstallCodex(codexHooks); err != nil {
		t.Fatalf("UninstallCodex: %v", err)
	}
	if _, err := os.Lstat(filepath.Join(filepath.Dir(hooksDir), "bin", "director")); err != nil {
		t.Errorf("codex uninstall removed the bin symlink a managed OpenCode plugin (marker past 1 MiB) still probes: %v", err)
	}
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}
