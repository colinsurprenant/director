package main

import (
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

// TestInstallTargetFlagsResolveFailureDropsOnlyThatTarget: a default path that
// cannot resolve (HOME unset, no env override) must drop only its own target
// and report code 1 — the resolvable targets still come back, mirroring the
// per-target independence of the install loop itself.
func TestInstallTargetFlagsResolveFailureDropsOnlyThatTarget(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("HOME-based default resolution is unix-shaped; windows uses USERPROFILE")
	}
	dir := t.TempDir()
	t.Setenv("DIRECTOR_SETTINGS_PATH", filepath.Join(dir, "settings.json"))
	t.Setenv("DIRECTOR_OPENCODE_PLUGIN_PATH", filepath.Join(dir, "director.js"))
	t.Setenv("HOME", "") // codex, copilot and antigravity have no override left to resolve through

	targets, code := installTargetFlags("install", []string{"--all"})
	if code != 1 {
		t.Errorf("--all with unresolvable codex/copilot/antigravity defaults: code = %d, want 1", code)
	}
	var got []string
	for _, tg := range targets {
		got = append(got, tg.name)
	}
	if !slices.Equal(got, []string{"claude", "opencode"}) {
		t.Errorf("targets = %v, want [claude opencode]", got)
	}
}

// TestInstallAllRoundTrip: `install --all` wires every agent in one run and
// `uninstall --all` unwinds them, with every default path redirected through
// the documented env overrides into a temp dir.
func TestInstallAllRoundTrip(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("install refuses native windows by design; the multi-target loop is exercised on unix")
	}
	dir := t.TempDir()
	settings := filepath.Join(dir, "settings.json")
	codexHooks := filepath.Join(dir, "hooks.json")
	plugin := filepath.Join(dir, "plugin", "director.js")
	copilotHooks := filepath.Join(dir, "copilot", "director.json")
	antigravityHooks := filepath.Join(dir, "antigravity", "hooks.json")
	t.Setenv("DIRECTOR_SETTINGS_PATH", settings)
	t.Setenv("DIRECTOR_CODEX_HOOKS_PATH", codexHooks)
	t.Setenv("DIRECTOR_OPENCODE_PLUGIN_PATH", plugin)
	t.Setenv("DIRECTOR_COPILOT_HOOKS_PATH", copilotHooks)
	t.Setenv("DIRECTOR_ANTIGRAVITY_HOOKS_PATH", antigravityHooks)
	t.Setenv("DIRECTOR_HOOKS_DIR", filepath.Join(dir, "shims"))
	t.Setenv("DIRECTOR_COMMANDS_DIR", filepath.Join(dir, "commands"))
	t.Setenv("DIRECTOR_CODEX_SKILLS_DIR", filepath.Join(dir, "skills"))
	t.Setenv("DIRECTOR_OPENCODE_COMMANDS_DIR", filepath.Join(dir, "occommands"))

	if code := runInstall([]string{"--all"}); code != 0 {
		t.Fatalf("install --all: exit = %d, want 0", code)
	}
	for _, p := range []string{settings, codexHooks, plugin, copilotHooks, antigravityHooks} {
		if _, err := os.Stat(p); err != nil {
			t.Errorf("install --all did not write %s: %v", p, err)
		}
	}

	if code := runUninstall([]string{"--all"}); code != 0 {
		t.Fatalf("uninstall --all: exit = %d, want 0", code)
	}
	// The OpenCode, Copilot and Antigravity forms remove their managed files
	// outright.
	for _, p := range []string{plugin, copilotHooks, filepath.Dir(antigravityHooks)} {
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Errorf("uninstall --all left the managed file at %s (err=%v)", p, err)
		}
	}
	// The claude/codex forms strip tagged entries from files that remain —
	// assert the tag is actually gone, not just that the verb exited 0.
	for _, p := range []string{settings, codexHooks} {
		b, err := os.ReadFile(p)
		if err != nil {
			continue // file removed entirely is fine too
		}
		if strings.Contains(string(b), "_managedBy") {
			t.Errorf("uninstall --all left managed entries in %s", p)
		}
	}
}

// TestInstallTargetFlagsAdditive: the target flags mirror the curl|sh
// installer's wire flags — the first explicit flag replaces the Claude Code
// default, later ones add, --all names all five, and the resolved order is
// fixed claude → codex → opencode → copilot → antigravity. Default paths are redirected via
// the documented env overrides so no real config is touched.
func TestInstallTargetFlagsAdditive(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("DIRECTOR_SETTINGS_PATH", filepath.Join(dir, "settings.json"))
	t.Setenv("DIRECTOR_CODEX_HOOKS_PATH", filepath.Join(dir, "hooks.json"))
	t.Setenv("DIRECTOR_OPENCODE_PLUGIN_PATH", filepath.Join(dir, "director.js"))
	t.Setenv("DIRECTOR_COPILOT_HOOKS_PATH", filepath.Join(dir, "copilot", "director.json"))
	t.Setenv("DIRECTOR_ANTIGRAVITY_HOOKS_PATH", filepath.Join(dir, "antigravity", "hooks.json"))

	cases := []struct {
		args []string
		want []string
	}{
		{nil, []string{"claude"}},
		{[]string{"--claude"}, []string{"claude"}},
		{[]string{"--codex"}, []string{"codex"}},
		{[]string{"--opencode"}, []string{"opencode"}},
		{[]string{"--copilot"}, []string{"copilot"}},
		{[]string{"--codex", "--opencode"}, []string{"codex", "opencode"}},
		{[]string{"--opencode", "--claude"}, []string{"claude", "opencode"}},
		{[]string{"--copilot", "--codex"}, []string{"codex", "copilot"}},
		{[]string{"--antigravity"}, []string{"antigravity"}},
		{[]string{"--antigravity", "--claude"}, []string{"claude", "antigravity"}},
		{[]string{"--all"}, []string{"claude", "codex", "opencode", "copilot", "antigravity"}},
		{[]string{"--all", "--codex"}, []string{"claude", "codex", "opencode", "copilot", "antigravity"}},
	}
	for _, c := range cases {
		targets, code := installTargetFlags("install", c.args)
		if code != 0 {
			t.Errorf("%v: exit = %d, want 0", c.args, code)
			continue
		}
		var got []string
		for _, tg := range targets {
			got = append(got, tg.name)
			if tg.path == "" {
				t.Errorf("%v: empty path for %s", c.args, tg.name)
			}
		}
		if !slices.Equal(got, c.want) {
			t.Errorf("%v: targets = %v, want %v", c.args, got, c.want)
		}
	}
}

// TestInstallSettingsSingleTargetOnly: --settings overrides one target file,
// so combining it with more than one target must be a usage error (exit 2)
// for both verbs, before any path resolution or writing.
func TestInstallSettingsSingleTargetOnly(t *testing.T) {
	path := filepath.Join(t.TempDir(), "x.json")
	if code := runInstall([]string{"--codex", "--opencode", "--settings", path}); code != 2 {
		t.Errorf("install --codex --opencode --settings: exit = %d, want 2", code)
	}
	if code := runInstall([]string{"--all", "--settings", path}); code != 2 {
		t.Errorf("install --all --settings: exit = %d, want 2", code)
	}
	if code := runUninstall([]string{"--all", "--settings", path}); code != 2 {
		t.Errorf("uninstall --all --settings: exit = %d, want 2", code)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("usage error must not write the settings file")
	}
}

// TestInstallRefusesAFlagAsTheSettingsValue: `install --settings "$S" --codex`
// with S empty and unquoted hands "--codex" to --settings as the file name, and
// the settings were written into ./--codex. A --settings value that is one of the
// command's own flags, or a bare dash or help spelling, is refused with exit 2
// before anything is read or written, for both verbs; an ordinary --settings path
// is unchanged.
func TestInstallRefusesAFlagAsTheSettingsValue(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("install refuses native windows by design; the settings write is exercised on unix")
	}
	dir := t.TempDir()
	t.Setenv("DIRECTOR_HOOKS_DIR", filepath.Join(dir, "shims"))
	t.Setenv("DIRECTOR_COMMANDS_DIR", filepath.Join(dir, "commands"))
	t.Setenv("DIRECTOR_SETTINGS_PATH", filepath.Join(dir, "default-settings.json"))
	t.Setenv("DIRECTOR_CODEX_HOOKS_PATH", filepath.Join(dir, "codex-hooks.json"))
	t.Setenv("DIRECTOR_CODEX_SKILLS_DIR", filepath.Join(dir, "skills"))
	cwd := filepath.Join(dir, "cwd")
	if err := os.MkdirAll(cwd, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Chdir(cwd)

	verbs := map[string]func([]string) int{"install": runInstall, "uninstall": runUninstall}
	for verb, run := range verbs {
		for _, v := range []string{"--codex", "-codex", "--settings", "--all", "--codex=true", "-", "--", "-h", "-help", "--help"} {
			var code int
			stdout, stderr := captureStreams(t, func() { code = run([]string{"--settings", v}) })
			want := verb + ": --settings is missing its value"
			if code != 2 || stdout != "" || !strings.HasPrefix(stderr, want) || strings.Count(stderr, "\n") != 1 {
				t.Errorf("%s --settings %q: exit %d stdout %q stderr %q, want exit 2, no stdout, one line starting %q", verb, v, code, stdout, stderr, want)
			}
		}
		// The reproduced shape, with a target flag after it.
		var code int
		_, stderr := captureStreams(t, func() { code = run([]string{"--settings", "--codex", "--opencode"}) })
		if code != 2 || !strings.HasPrefix(stderr, verb+": --settings is missing its value") {
			t.Errorf("%s --settings --codex --opencode: exit %d stderr %q, want exit 2 and the missing-value refusal", verb, code, stderr)
		}
	}
	left, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range left {
		names = append(names, e.Name())
	}
	if !slices.Equal(names, []string{"cwd"}) {
		t.Errorf("a refused install or uninstall left %v in the temp dir, want only cwd", names)
	}
	if entries, _ := os.ReadDir(cwd); len(entries) != 0 {
		t.Errorf("a refused install or uninstall created files in the working directory: %v", entries)
	}

	// An ordinary --settings path, and a dashed name that is not a flag, still work.
	for _, name := range []string{"settings.json", "-dashed.json"} {
		path := filepath.Join(dir, name)
		if name[0] == '-' {
			path = name // a relative name that begins with a dash and is not a flag
		}
		if code := runInstall([]string{"--settings", path}); code != 0 {
			t.Fatalf("install --settings %q: exit = %d, want 0", path, code)
		}
		if _, err := os.Stat(path); err != nil {
			t.Errorf("install --settings %q wrote nothing: %v", path, err)
		}
		if code := runUninstall([]string{"--settings", path}); code != 0 {
			t.Errorf("uninstall --settings %q: exit = %d, want 0", path, code)
		}
	}
}

// TestInstallRefusesToGuessItsTarget: `uninstall --settings "$S"` with S unset, and
// `uninstall codex` with the dashes forgotten, and `uninstall --codex=false`, were
// read as no target at all, and removed the hooks from the default files. Both verbs refuse such a line whole: an
// install on a clean machine writes nothing, and an uninstall changes nothing.
func TestInstallRefusesToGuessItsTarget(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("install refuses native windows by design; the settings write is exercised on unix")
	}
	const empty, stray = ": --settings is empty: ", ": unexpected argument "
	cases := []struct {
		args []string
		want string
	}{
		{[]string{"--settings", ""}, empty},
		{[]string{"--settings="}, empty},
		{[]string{"--settings", " "}, empty},
		{[]string{"--codex", "--settings", ""}, empty},
		{[]string{"--all", "--settings", ""}, empty},
		{[]string{"codex"}, stray + `"codex"`},
		{[]string{""}, stray + `""`},
		{[]string{"", "--codex"}, stray + `""`},
		{[]string{"", "--settings", "other.json"}, stray + `""`},
		{[]string{"--all", "", "--settings", ""}, stray + `""`},
		{[]string{"--codex=false"}, ": --codex is off "},
		{[]string{"--claude=0"}, ": --claude is off "},
		{[]string{"--all=false"}, ": --all is off "},
		{[]string{"--copilot", "--copilot=false"}, ": --copilot is off "},
		{[]string{"--antigravity=false"}, ": --antigravity is off "},
	}
	dir := t.TempDir()
	for env, name := range map[string]string{
		"DIRECTOR_SETTINGS_PATH":          "settings.json",
		"DIRECTOR_CODEX_HOOKS_PATH":       "hooks.json",
		"DIRECTOR_OPENCODE_PLUGIN_PATH":   "director.js",
		"DIRECTOR_COPILOT_HOOKS_PATH":     "copilot.json",
		"DIRECTOR_ANTIGRAVITY_HOOKS_PATH": "antigravity/hooks.json",
		"DIRECTOR_HOOKS_DIR":              "shims",
		"DIRECTOR_COMMANDS_DIR":           "commands",
		"DIRECTOR_CODEX_SKILLS_DIR":       "skills",
		"DIRECTOR_OPENCODE_COMMANDS_DIR":  "occommands",
	} {
		t.Setenv(env, filepath.Join(dir, name))
	}
	tree := func() map[string]string {
		t.Helper()
		files := map[string]string{}
		err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
			switch {
			case err != nil:
				return err
			case d.Type()&fs.ModeSymlink != 0: // the binary link
				target, err := os.Readlink(path)
				files[path] = "-> " + target
				return err
			case d.Type().IsRegular():
				b, err := os.ReadFile(path)
				files[path] = string(b)
				return err
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		return files
	}
	refuse := func(verb string, run func([]string) int) {
		t.Helper()
		before := tree()
		for _, tc := range cases {
			var code int
			stdout, stderr := captureStreams(t, func() { code = run(tc.args) })
			if code != 2 || stdout != "" || !strings.HasPrefix(stderr, verb+tc.want) || strings.Count(stderr, "\n") != 1 {
				t.Errorf("%s %q: exit %d stdout %q stderr %q, want exit 2, no stdout, one line starting %q", verb, tc.args, code, stdout, stderr, verb+tc.want)
			}
			if after := tree(); !maps.Equal(before, after) {
				t.Fatalf("%s %q changed files: %d before, %d after", verb, tc.args, len(before), len(after))
			}
		}
	}

	refuse("install", runInstall)
	if files := tree(); len(files) != 0 {
		t.Fatalf("a refused install wrote %d files", len(files))
	}
	if code := runInstall([]string{"--all"}); code != 0 {
		t.Fatalf("install --all: exit = %d, want 0", code)
	}
	linked := false
	for _, content := range tree() {
		linked = linked || strings.HasPrefix(content, "-> ")
	}
	if !linked {
		t.Fatal("install --all left no symlink in the snapshot, so a change to the binary link would not show")
	}
	refuse("uninstall", runUninstall)
}

// TestInstallAllPartialFailure: a failing target must not block the others —
// the loop keeps going and the run exits non-zero. Codex is sabotaged by
// pointing its hooks path under a regular file; claude and opencode must
// still install (and later uninstall), both verbs exiting 1.
func TestInstallAllPartialFailure(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("install refuses native windows by design; the multi-target loop is exercised on unix")
	}
	dir := t.TempDir()
	settings := filepath.Join(dir, "settings.json")
	plugin := filepath.Join(dir, "plugin", "director.js")
	blocker := filepath.Join(dir, "blocker")
	if err := os.WriteFile(blocker, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	copilotHooks := filepath.Join(dir, "copilot", "director.json")
	t.Setenv("DIRECTOR_SETTINGS_PATH", settings)
	t.Setenv("DIRECTOR_CODEX_HOOKS_PATH", filepath.Join(blocker, "hooks.json"))
	t.Setenv("DIRECTOR_OPENCODE_PLUGIN_PATH", plugin)
	t.Setenv("DIRECTOR_COPILOT_HOOKS_PATH", copilotHooks)
	antigravityHooks := filepath.Join(dir, "antigravity", "hooks.json")
	t.Setenv("DIRECTOR_ANTIGRAVITY_HOOKS_PATH", antigravityHooks)
	t.Setenv("DIRECTOR_HOOKS_DIR", filepath.Join(dir, "shims"))
	t.Setenv("DIRECTOR_COMMANDS_DIR", filepath.Join(dir, "commands"))
	t.Setenv("DIRECTOR_CODEX_SKILLS_DIR", filepath.Join(dir, "skills"))
	t.Setenv("DIRECTOR_OPENCODE_COMMANDS_DIR", filepath.Join(dir, "occommands"))

	if code := runInstall([]string{"--all"}); code != 1 {
		t.Fatalf("install --all with a failing target: exit = %d, want 1", code)
	}
	for _, p := range []string{settings, plugin, copilotHooks, antigravityHooks} {
		if _, err := os.Stat(p); err != nil {
			t.Errorf("failing codex target must not block %s: %v", p, err)
		}
	}

	if code := runUninstall([]string{"--all"}); code != 1 {
		t.Fatalf("uninstall --all with a failing target: exit = %d, want 1", code)
	}
	if _, err := os.Stat(plugin); !os.IsNotExist(err) {
		t.Errorf("failing codex target must not block plugin removal at %s", plugin)
	}
}

// TestInstallOpenCodeRefusesNativeWindows: the --opencode target is refused on
// native Windows too (its fallback tier is the unix-only symlink), with the
// refusal happening before any file is written.
func TestInstallOpenCodeRefusesNativeWindows(t *testing.T) {
	old := installGOOS
	installGOOS = "windows"
	t.Cleanup(func() { installGOOS = old })

	pluginPath := filepath.Join(t.TempDir(), "director.js")
	if code := runInstall([]string{"--opencode", "--settings", pluginPath}); code != 1 {
		t.Fatalf("install --opencode on native windows: exit = %d, want 1", code)
	}
	if _, err := os.Stat(pluginPath); !os.IsNotExist(err) {
		t.Fatal("refused install must not write the plugin file")
	}
}

// TestInstallRefusesNativeWindows: install must refuse on native Windows before
// touching anything — the shims are bash, so installing there plants hooks the
// agent can never execute. Both the Claude Code and Codex forms are guarded
// (the shims are shared). Uninstall stays available as a cleanup path.
func TestInstallRefusesNativeWindows(t *testing.T) {
	old := installGOOS
	installGOOS = "windows"
	t.Cleanup(func() { installGOOS = old })

	settings := filepath.Join(t.TempDir(), "settings.json")
	var code int
	_, stderr := captureStreams(t, func() { code = runInstall([]string{"--settings", settings}) })
	if code != 1 {
		t.Fatalf("install on native windows: exit = %d, want 1", code)
	}
	if _, err := os.Stat(settings); !os.IsNotExist(err) {
		t.Fatal("refused install must not write the settings file")
	}
	// `status` is a removed verb, so the refusal must not recommend it.
	if !strings.Contains(stderr, "(emit, render, brief, show, search, resolve) all work natively without install") || strings.Contains(stderr, "status") {
		t.Errorf("the refusal must list the live manual verbs and not status:\n%s", stderr)
	}

	hooks := filepath.Join(t.TempDir(), "hooks.json")
	if code := runInstall([]string{"--codex", "--settings", hooks}); code != 1 {
		t.Fatalf("codex install on native windows: exit = %d, want 1", code)
	}
	if _, err := os.Stat(hooks); !os.IsNotExist(err) {
		t.Fatal("refused codex install must not write the hooks file")
	}

	// Copilot rides the same bash shims, so it joins the same refusal.
	copilotHooks := filepath.Join(t.TempDir(), "director.json")
	if code := runInstall([]string{"--copilot", "--settings", copilotHooks}); code != 1 {
		t.Fatalf("copilot install on native windows: exit = %d, want 1", code)
	}
	if _, err := os.Stat(copilotHooks); !os.IsNotExist(err) {
		t.Fatal("refused copilot install must not write the hooks file")
	}

	// Uninstall of a never-installed target is a clean no-op even on Windows.
	if code := runUninstall([]string{"--settings", settings}); code != 0 {
		t.Fatalf("uninstall on native windows: exit = %d, want 0", code)
	}
}

// TestInstallAntigravityOutput: a path agy does not load from and every switch
// that keeps the plugin off are warned about, and the install still succeeds.
// An uninstall says when plugin.json stays.
func TestInstallAntigravityOutput(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("install refuses native windows by design")
	}
	root := t.TempDir()
	home := filepath.Join(root, "home")
	t.Setenv("HOME", home)
	t.Setenv("DIRECTOR_HOOKS_DIR", filepath.Join(root, "shims"))
	standard := filepath.Join(home, ".gemini", "config", "plugins", "director", "hooks.json")
	config := filepath.Join(home, ".gemini", "config", "config.json")

	run := func(fn func([]string) int, args ...string) (int, string, string) {
		t.Helper()
		var code int
		stdout, stderr := captureStreams(t, func() { code = fn(args) })
		return code, stdout, stderr
	}

	code, stdout, stderr := run(runInstall, "--antigravity")
	if code != 0 || strings.Contains(stdout, "warning:") {
		t.Fatalf("install at the default path: exit %d, want 0 and no warning\n%s%s", code, stdout, stderr)
	}
	if _, err := os.Stat(standard); err != nil {
		t.Errorf("the default path was not written: %v", err)
	}
	if _, err := os.Stat(config); !os.IsNotExist(err) {
		t.Errorf("install wrote config.json: %v", err)
	}

	if err := os.WriteFile(config, []byte("{"), 0o644); err != nil {
		t.Fatal(err)
	}
	code, stdout, stderr = run(runInstall, "--antigravity")
	if code != 0 || !strings.Contains(stdout, "warning: cannot read "+config) || !strings.Contains(stdout, "is unknown") {
		t.Errorf("a broken config.json warns and does not stop the install: exit %d\n%s%s", code, stdout, stderr)
	}
	if err := os.WriteFile(config, []byte(`{"plugins":{"director":{"enabled":false}}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	code, stdout, _ = run(runInstall, "--antigravity")
	if code != 0 || !strings.Contains(stdout, "warning: the plugin is switched off in "+config) {
		t.Errorf("a switched-off plugin: exit %d\n%s", code, stdout)
	}

	other := filepath.Join(root, "elsewhere", "hooks.json")
	code, stdout, stderr = run(runInstall, "--antigravity", "--settings", other)
	if code != 0 || !strings.Contains(stdout, "warning: agy may not load a plugin from "+filepath.Dir(other)) {
		t.Errorf("another path: exit %d\n%s%s", code, stdout, stderr)
	}
	code, _, stderr = run(runInstall, "--antigravity", "--settings", filepath.Join(root, "elsewhere", "director.json"))
	if code != 1 || !strings.Contains(stderr, "is not named hooks.json") {
		t.Errorf("another file name: exit %d, stderr %q", code, stderr)
	}

	code, stdout, _ = run(runUninstall, "--antigravity", "--settings", other)
	if code != 0 || stdout != "removed Director plugin from "+filepath.Dir(other)+"\n" {
		t.Errorf("uninstall: exit %d, stdout %q", code, stdout)
	}
	if err := os.WriteFile(filepath.Join(filepath.Dir(standard), "notes.md"), []byte("mine"), 0o644); err != nil {
		t.Fatal(err)
	}
	code, stdout, _ = run(runUninstall, "--antigravity")
	if code != 0 || !strings.Contains(stdout, "plugin.json stays") {
		t.Errorf("uninstall beside a user's file: exit %d, stdout %q", code, stdout)
	}
}

// TestUnresolvablePathIsNotTheDefault: with the working directory gone, a relative
// --settings is an error on Linux, while macOS still resolves it. Either way it is
// never the default path, which would uninstall an install nobody named.
func TestUnresolvablePathIsNotTheDefault(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("windows keeps a working directory from being removed")
	}
	byDefault := filepath.Join(t.TempDir(), "director", "hooks.json")
	t.Setenv("DIRECTOR_ANTIGRAVITY_HOOKS_PATH", byDefault)
	gone := filepath.Join(t.TempDir(), "gone")
	if err := os.Mkdir(gone, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Chdir(gone)
	if err := os.Remove(gone); err != nil {
		t.Fatal(err)
	}
	targets, code := installTargetFlags("uninstall", []string{"--antigravity", "--settings", "hooks.json"})
	if len(targets) == 0 && code == 0 {
		t.Error("nothing was targeted and nothing was reported")
	}
	for _, target := range targets {
		if target.path == byDefault || filepath.Base(filepath.Dir(target.path)) != "gone" {
			t.Errorf("target %+v: want the path that was named, or none", target)
		}
	}
}

// TestAntigravitySettingsPathIsResolved: the plugin's name in agy's config.json is
// its folder's, which a path given relative to that folder does not hold.
func TestAntigravitySettingsPathIsResolved(t *testing.T) {
	folder := filepath.Join(t.TempDir(), "director")
	if err := os.Mkdir(folder, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Chdir(folder)
	targets, code := installTargetFlags("install", []string{"--antigravity", "--settings", "hooks.json"})
	if code != 0 || len(targets) != 1 || !filepath.IsAbs(targets[0].path) || filepath.Base(filepath.Dir(targets[0].path)) != "director" {
		t.Errorf("targets = %+v, code %d; want hooks.json in %s", targets, code, folder)
	}
}
