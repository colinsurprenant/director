package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/colinsurprenant/director/internal/hook"
	"github.com/colinsurprenant/director/internal/install"
)

// antigravityOnly is a machine with Antigravity wired at the path agy loads, its
// sandbox opened to the hub, and nothing else: a real install under a temp HOME, and
// the inputs doctor reads.
func antigravityOnly(t *testing.T) doctorInputs {
	t.Helper()
	skipUnixOnlyDoctor(t)
	root := t.TempDir()
	t.Setenv("HOME", filepath.Join(root, "home"))
	t.Setenv("DIRECTOR_HOOKS_DIR", filepath.Join(root, "hooks"))
	t.Setenv("DIRECTOR_ANTIGRAVITY_HOOKS_PATH", "")
	hooks, err := install.DefaultAntigravityHooksPath()
	if err != nil {
		t.Fatal(err)
	}
	config, err := install.DefaultAntigravityConfigPath()
	if err != nil {
		t.Fatal(err)
	}
	if err := install.InstallAntigravity(hooks); err != nil {
		t.Fatal(err)
	}
	settings, err := install.DefaultAntigravitySettingsPath()
	if err != nil {
		t.Fatal(err)
	}
	put(t, settings, fmt.Sprintf(`{"permissions": {"allow": [%q]}}`, install.AntigravityHubRule(root)))
	binPath, err := install.DefaultBinPath()
	if err != nil {
		t.Fatal(err)
	}
	return doctorInputs{
		lookDirector:        func() (string, bool) { return "", false },
		settingsPath:        filepath.Join(root, "no-settings.json"),
		hooksDir:            filepath.Join(root, "hooks"),
		binPath:             binPath,
		codexHooks:          filepath.Join(root, "no-codex.json"),
		opencodePlugin:      filepath.Join(root, "no-plugin.js"),
		copilotHooks:        filepath.Join(root, "no-copilot.json"),
		antigravityHooks:    hooks,
		antigravityStandard: hooks,
		antigravityConfig:   config,
		antigravitySettings: settings,
		hub:                 root,
	}
}

func manifestOf(in doctorInputs) string {
	return filepath.Join(filepath.Dir(in.antigravityHooks), "plugin.json")
}

func put(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func drop(t *testing.T, path string) {
	t.Helper()
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
}

// editJSON rewrites the JSON object at path with fn applied to it.
func editJSON(t *testing.T, path string, fn func(root map[string]any)) {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var root map[string]any
	if err := json.Unmarshal(b, &root); err != nil {
		t.Fatal(err)
	}
	fn(root)
	out, err := json.Marshal(root)
	if err != nil {
		t.Fatal(err)
	}
	put(t, path, string(out))
}

// followRemedy does what a row of the report says, to the letter: move what it
// names, run install, and look again.
func followRemedy(t *testing.T, in doctorInputs, detail string) {
	t.Helper()
	folder := filepath.Dir(in.antigravityHooks)
	switch {
	case strings.Contains(detail, "move "+folder+" out of "+filepath.Dir(folder)+" first"):
		if err := os.Rename(folder, filepath.Join(t.TempDir(), "moved")); err != nil {
			t.Fatal(err)
		}
	case strings.Contains(detail, " aside first"):
		_, named, _ := strings.Cut(detail, "move ")
		named, _, _ = strings.Cut(named, " aside first")
		for _, path := range strings.Split(named, " and ") {
			if err := os.Rename(path, filepath.Join(t.TempDir(), "moved")); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := install.InstallAntigravity(in.antigravityHooks); err != nil {
		t.Fatalf("the remedy leads into a refusal: %v\nrow: %s", err, detail)
	}
	if rep := diagnose(in); !rep.healthy || antigravityRow(t, rep).level != levelOK {
		t.Errorf("not healthy after the remedy: %+v", rep.checks)
	}
}

func directorHook(root map[string]any) map[string]any { return root["director"].(map[string]any) }

// usersHook adds a named hook of the user's to our hooks.json.
func usersHook(root map[string]any) {
	root["mine"] = map[string]any{"Stop": []any{map[string]any{"type": "command", "command": "mine.sh"}}}
}

const (
	usersHooksJSON   = `{"mine": {"Stop": [{"type": "command", "command": "mine.sh"}]}}`
	otherPluginJSON  = `{"name": "director", "repository": "https://github.com/colinsurprenant/director"}`
	antigravityAgain = "run `director install --antigravity`"
)

func antigravityRow(t *testing.T, rep doctorReport) check {
	t.Helper()
	got := titled(rep.checks, antigravityCheckTitle)
	if len(got) != 1 {
		t.Fatalf("antigravity rows = %+v, want one (%+v)", got, rep.checks)
	}
	return got[0]
}

// TestDoctorWithoutAHome: with no home directory the Antigravity default cannot be
// resolved, which must not keep doctor from the harnesses whose paths are set.
func TestDoctorWithoutAHome(t *testing.T) {
	skipUnixOnlyDoctor(t)
	stubDoctorProbes(t)
	dir := t.TempDir()
	for _, name := range []string{"DIRECTOR_SETTINGS_PATH", "DIRECTOR_HOOKS_DIR", "DIRECTOR_CODEX_HOOKS_PATH", "CODEX_HOME", "DIRECTOR_CODEX_SKILLS_DIR", "DIRECTOR_COMMANDS_DIR",
		"DIRECTOR_OPENCODE_PLUGIN_PATH", "DIRECTOR_OPENCODE_COMMANDS_DIR", "DIRECTOR_COPILOT_HOOKS_PATH"} {
		t.Setenv(name, filepath.Join(dir, name))
	}
	t.Setenv("HOME", "")
	in, err := doctorInputsFromEnv()
	if err != nil {
		t.Fatalf("doctor gives up: %v", err)
	}
	if in.antigravityHooks != "" || hasCheck(diagnose(in), antigravityCheckTitle) {
		t.Errorf("nothing to check for Antigravity, got %q", in.antigravityHooks)
	}
}

func TestDoctorAntigravityOnlyIsHealthy(t *testing.T) {
	in := antigravityOnly(t)
	rep := diagnose(in)
	if !rep.healthy || rep.hasWarn() {
		t.Fatalf("an Antigravity-only machine with the sandbox rule must be healthy with no warning: %+v", rep.checks)
	}
	want := check{antigravityCheckTitle, levelOK, "wired in " + in.antigravityHooks}
	if got := antigravityRow(t, rep); got != want {
		t.Errorf("row = %+v, want %+v", got, want)
	}
	if hasCheck(rep, "claude code hooks") {
		t.Error("the Claude Code check must stand down")
	}
}

// TestDoctorAntigravityFailures: the folder is our install, and something keeps
// it from working.
func TestDoctorAntigravityFailures(t *testing.T) {
	dropEvent := func(event string) func(*testing.T, doctorInputs) {
		return func(t *testing.T, in doctorInputs) {
			editJSON(t, in.antigravityHooks, func(r map[string]any) { delete(directorHook(r), event) })
		}
	}
	cases := map[string]struct {
		damage func(*testing.T, doctorInputs)
		want   string
		move   bool // the remedy says to move a file aside first
	}{
		"a broken hooks.json beside our manifest": {func(t *testing.T, in doctorInputs) { put(t, in.antigravityHooks, "{") }, "cannot read ", true},
		"no PreInvocation":                        {dropEvent("PreInvocation"), "does not carry Director's command for PreInvocation ", false},
		"no PostToolUse":                          {dropEvent("PostToolUse"), "does not carry Director's command for PostToolUse ", false},
		"no Stop":                                 {dropEvent("Stop"), "does not carry Director's command for Stop ", false},
		"the prefix is gone": {func(t *testing.T, in doctorInputs) {
			editJSON(t, in.antigravityHooks, func(r map[string]any) {
				entry := directorHook(r)["Stop"].([]any)[0].(map[string]any)
				entry["command"] = strings.TrimPrefix(entry["command"].(string), "DIRECTOR_HOOK_AGENT=antigravity ")
			})
		}, "does not carry Director's command for Stop ", false},
		"PostToolUse is not grouped": {func(t *testing.T, in doctorInputs) {
			editJSON(t, in.antigravityHooks, func(r map[string]any) {
				group := directorHook(r)["PostToolUse"].([]any)[0].(map[string]any)
				directorHook(r)["PostToolUse"] = group["hooks"]
			})
		}, "does not carry Director's command for PostToolUse ", false},
		"a hooks.json that is null beside our manifest": {func(t *testing.T, in doctorInputs) { put(t, in.antigravityHooks, "null") }, "null is not a JSON object", true},
		"a matcher that is no string": {func(t *testing.T, in doctorInputs) {
			editJSON(t, in.antigravityHooks, func(r map[string]any) {
				directorHook(r)["PostToolUse"].([]any)[0].(map[string]any)["matcher"] = 123
			})
		}, "does not carry Director's command for PostToolUse ", false},
		"a type that is no string": {func(t *testing.T, in doctorInputs) {
			editJSON(t, in.antigravityHooks, func(r map[string]any) {
				directorHook(r)["Stop"].([]any)[0].(map[string]any)["type"] = nil
			})
		}, "does not carry Director's command for Stop ", true},
		"no plugin.json":       {func(t *testing.T, in doctorInputs) { drop(t, manifestOf(in)) }, "plugin.json is missing", false},
		"a broken plugin.json": {func(t *testing.T, in doctorInputs) { put(t, manifestOf(in), "{") }, "plugin.json (", true},
		"a plugin.json without its name": {func(t *testing.T, in doctorInputs) {
			editJSON(t, manifestOf(in), func(r map[string]any) { delete(r, "name") })
		}, `does not name the plugin "director"`, true},
		"a shim of its own is gone": {func(t *testing.T, in doctorInputs) { drop(t, filepath.Join(in.hooksDir, "preinvocation.sh")) }, "shims are missing from ", false},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			in := antigravityOnly(t)
			c.damage(t, in)
			rep := diagnose(in)
			row := antigravityRow(t, rep)
			if row.level != levelFail || rep.healthy || !strings.Contains(row.detail, c.want) || !strings.Contains(row.detail, antigravityAgain) {
				t.Errorf("row = %+v, want a failure containing %q and the remedy", row, c.want)
			}
			if got := strings.Contains(row.detail, "aside first"); got != c.move {
				t.Errorf("says to move a file aside = %v, want %v: %s", got, c.move, row.detail)
			}
			defer followRemedy(t, in, row.detail)
			// It is our install, so it counts as wired.
			if hasCheck(rep, "claude code hooks") {
				t.Errorf("the Claude Code check must stand down: %+v", rep.checks)
			}
		})
	}

	t.Run("a shim of another harness is gone", func(t *testing.T) {
		in := antigravityOnly(t)
		drop(t, filepath.Join(in.hooksDir, "sessionstart.sh"))
		if row := antigravityRow(t, diagnose(in)); row.level != levelOK {
			t.Errorf("row = %+v, want OK: Antigravity does not run sessionstart.sh", row)
		}
	})
}

// TestDoctorAntigravityNotWired: the row warns, says which file, and does not
// stand in for the Claude Code check.
func TestDoctorAntigravityNotWired(t *testing.T) {
	cases := map[string]struct {
		damage func(*testing.T, doctorInputs)
		want   string
		file   bool // one file is in the way, and not the whole folder
	}{
		"our plugin.json beside the user's hooks.json": {func(t *testing.T, in doctorInputs) { put(t, in.antigravityHooks, usersHooksJSON) }, "holds no Director command", true},
		"a broken hooks.json alone": {func(t *testing.T, in doctorInputs) {
			drop(t, manifestOf(in))
			put(t, in.antigravityHooks, "{")
		}, "hooks.json (", false},
		"a hooks.json that is null, alone": {func(t *testing.T, in doctorInputs) {
			drop(t, manifestOf(in))
			put(t, in.antigravityHooks, "null")
		}, "hooks.json (", false},
		"a broken plugin.json alone": {func(t *testing.T, in doctorInputs) {
			drop(t, in.antigravityHooks)
			put(t, manifestOf(in), "{")
		}, "plugin.json (", false},
		"a broken plugin.json beside the user's hooks.json": {func(t *testing.T, in doctorInputs) {
			put(t, in.antigravityHooks, usersHooksJSON)
			put(t, manifestOf(in), "{")
		}, "plugin.json (", false},
		"a broken hooks.json beside somebody's plugin.json": {func(t *testing.T, in doctorInputs) {
			put(t, in.antigravityHooks, "{")
			put(t, manifestOf(in), otherPluginJSON)
		}, "hooks.json (", false},
		"the folder is a file": {func(t *testing.T, in doctorInputs) {
			folder := filepath.Dir(in.antigravityHooks)
			if err := os.RemoveAll(folder); err != nil {
				t.Fatal(err)
			}
			put(t, folder, "x")
		}, "cannot read ", false},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			in := antigravityOnly(t)
			c.damage(t, in)
			rep := diagnose(in)
			row := antigravityRow(t, rep)
			if row.level != levelWarn || !strings.Contains(row.detail, c.want) || !strings.Contains(row.detail, antigravityAgain) {
				t.Errorf("row = %+v, want a warning containing %q and the remedy", row, c.want)
			}
			if got := strings.Contains(row.detail, "aside first"); got != c.file {
				t.Errorf("says to move a file aside = %v, want %v: %s", got, c.file, row.detail)
			}
			defer followRemedy(t, in, row.detail)
			if levelOf(t, rep, "claude code hooks") != levelFail || rep.healthy {
				t.Errorf("nothing is wired, so the Claude Code check must fail: %+v", rep.checks)
			}
		})
	}
}

// TestDoctorAntigravityBlockedSkills: install refuses the folder over what stands
// where a skill goes, so doctor has to name it and not only say to reinstall.
func TestDoctorAntigravityBlockedSkills(t *testing.T) {
	for name, block := range map[string]func(t *testing.T, folder string) string{
		"a file where the skills go": func(t *testing.T, folder string) string {
			path := filepath.Join(folder, "skills")
			if err := os.RemoveAll(path); err != nil {
				t.Fatal(err)
			}
			put(t, path, "x")
			return path
		},
		"a link that leads nowhere at a skill's path": func(t *testing.T, folder string) string {
			path := filepath.Join(folder, "skills", "adopt", "SKILL.md")
			drop(t, path)
			if err := os.Symlink(filepath.Join(folder, "gone"), path); err != nil {
				t.Fatal(err)
			}
			return path
		},
	} {
		t.Run(name, func(t *testing.T) {
			in := antigravityOnly(t)
			path := block(t, filepath.Dir(in.antigravityHooks))
			row := antigravityRow(t, diagnose(in))
			if row.level != levelWarn || !strings.Contains(row.detail, path) || !strings.Contains(row.detail, "move it aside first, because install and uninstall refuse") {
				t.Errorf("row = %+v, want %s named with what to do", row, path)
			}
			if err := os.Rename(path, filepath.Join(t.TempDir(), "moved")); err != nil {
				t.Fatal(err)
			}
			followRemedy(t, in, "")
		})
	}
}

// TestDoctorAntigravityCopiesUseTheReportedHooksDir: the skills are checked when
// the row counts the plugin as wired, by the same hooks dir, whatever this process
// has in its environment.
func TestDoctorAntigravityCopiesUseTheReportedHooksDir(t *testing.T) {
	in := antigravityOnly(t)
	// No tag, so the shim path alone tells that the commands are Director's.
	data, err := os.ReadFile(in.antigravityHooks)
	if err != nil {
		t.Fatal(err)
	}
	put(t, in.antigravityHooks, strings.ReplaceAll(string(data), "DIRECTOR_HOOK_AGENT=antigravity ", ""))
	put(t, filepath.Join(filepath.Dir(in.antigravityHooks), "skills", "adopt", "SKILL.md"), "stale")
	t.Setenv("DIRECTOR_HOOKS_DIR", t.TempDir())
	if rep := diagnose(in); !hasCheck(rep, "copies") {
		t.Errorf("want the stale skill reported: %+v", rep.checks)
	}
}

// TestDoctorAntigravityLinkedProofs: a proof behind a link works, and both verbs
// refuse it. The row says so, with a remedy that holds beside a broken file too, and
// goes on reporting what else is wrong.
func TestDoctorAntigravityLinkedProofs(t *testing.T) {
	for _, broken := range []bool{false, true} {
		in := antigravityOnly(t)
		folder := filepath.Dir(in.antigravityHooks)
		target := filepath.Join(t.TempDir(), "hooks.json")
		if err := os.Rename(in.antigravityHooks, target); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(target, in.antigravityHooks); err != nil {
			t.Fatal(err)
		}
		drop(t, filepath.Join(folder, "skills", "complete", "SKILL.md"))
		level := levelWarn
		if broken {
			put(t, manifestOf(in), "{")
			level = levelFail
		}
		row := antigravityRow(t, diagnose(in))
		if row.level != level || !strings.Contains(row.detail, in.antigravityHooks+" is a symlink") || !strings.Contains(row.detail, "skills are missing from") {
			t.Errorf("broken manifest %v: row = %+v, want the link and the missing skill", broken, row)
		}
		followRemedy(t, in, row.detail)
	}
}

// TestDoctorAntigravityOtherFileName: install refuses the name and agy reads no
// such file, so the variable is what is wrong, whatever the file holds.
func TestDoctorAntigravityOtherFileName(t *testing.T) {
	in := antigravityOnly(t)
	other := filepath.Join(filepath.Dir(in.antigravityHooks), "director.json")
	if err := os.Rename(in.antigravityHooks, other); err != nil {
		t.Fatal(err)
	}
	in.antigravityHooks = other
	put(t, filepath.Join(filepath.Dir(other), "skills", "adopt", "SKILL.md"), "stale")
	rep := diagnose(in)
	if hasCheck(rep, "copies") {
		t.Errorf("nothing there is wired, so nothing there is a stale copy: %+v", rep.checks)
	}
	if row := antigravityRow(t, rep); row.level != levelWarn || !strings.Contains(row.detail, "DIRECTOR_ANTIGRAVITY_HOOKS_PATH") {
		t.Errorf("row = %+v, want a warning that names the variable", row)
	}
	if rep.healthy || !hasCheck(rep, "claude code hooks") {
		t.Errorf("it must not count as wired: %+v", rep.checks)
	}
}

// TestDoctorAntigravityNotWiredAndIdle: the remedy alone would not make agy run a
// plugin that is switched off, or that is where agy does not look, and install
// would refuse one whose skills are a link.
func TestDoctorAntigravityNotWiredAndIdle(t *testing.T) {
	in := antigravityOnly(t)
	put(t, in.antigravityHooks, usersHooksJSON)
	editJSON(t, manifestOf(in), func(r map[string]any) { r["disabled"] = true })
	in.antigravityStandard = filepath.Join(t.TempDir(), "hooks.json")
	skills := filepath.Join(filepath.Dir(in.antigravityHooks), "skills")
	if err := os.RemoveAll(skills); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(t.TempDir(), skills); err != nil {
		t.Fatal(err)
	}
	row := antigravityRow(t, diagnose(in))
	for _, want := range []string{skills + " is not a directory of the plugin's own", "holds no Director command", `"disabled": true`, "agy may not load a plugin from"} {
		if !strings.Contains(row.detail, want) {
			t.Errorf("row lacks %q: %+v", want, row)
		}
	}
}

// TestDoctorAntigravityAfterUninstall: our plugin.json with no hooks.json is what
// uninstall leaves for the user's files, and not something to repair.
func TestDoctorAntigravityAfterUninstall(t *testing.T) {
	in := antigravityOnly(t)
	put(t, filepath.Join(filepath.Dir(in.antigravityHooks), "notes.md"), "mine")
	if err := install.UninstallAntigravity(in.antigravityHooks); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(manifestOf(in)); err != nil {
		t.Fatalf("fixture: plugin.json must stay: %v", err)
	}
	if rep := diagnose(in); hasCheck(rep, antigravityCheckTitle) || !hasCheck(rep, "claude code hooks") {
		t.Errorf("want no Antigravity row, and nothing wired: %+v", rep.checks)
	}
}

func TestDoctorAntigravitySomebodyElsesPluginHasNoRow(t *testing.T) {
	for name, files := range map[string]map[string]string{
		"both files":      {"plugin.json": otherPluginJSON, "hooks.json": usersHooksJSON},
		"a manifest":      {"plugin.json": otherPluginJSON},
		"a hooks.json":    {"hooks.json": usersHooksJSON},
		"an empty folder": {},
	} {
		t.Run(name, func(t *testing.T) {
			in := antigravityOnly(t)
			folder := filepath.Dir(in.antigravityHooks)
			if err := os.RemoveAll(folder); err != nil {
				t.Fatal(err)
			}
			if err := os.MkdirAll(folder, 0o755); err != nil {
				t.Fatal(err)
			}
			for file, content := range files {
				put(t, filepath.Join(folder, file), content)
			}
			rep := diagnose(in)
			if hasCheck(rep, antigravityCheckTitle) {
				t.Errorf("want no row: %+v", rep.checks)
			}
			if !hasCheck(rep, "claude code hooks") {
				t.Errorf("nothing is wired: %+v", rep.checks)
			}
		})
	}
}

// TestDoctorAntigravityWarnings: the install is wired and something about it
// needs saying.
func TestDoctorAntigravityWarnings(t *testing.T) {
	config := func(doc string) func(*testing.T, doctorInputs) {
		return func(t *testing.T, in doctorInputs) { put(t, in.antigravityConfig, doc) }
	}
	disabled := func(value bool, more func(*testing.T, doctorInputs)) func(*testing.T, doctorInputs) {
		return func(t *testing.T, in doctorInputs) {
			editJSON(t, manifestOf(in), func(r map[string]any) { r["disabled"] = value })
			if more != nil {
				more(t, in)
			}
		}
	}
	const on, off = `{"plugins":{"director":{"enabled":true}}}`, `{"plugins":{"director":{"enabled":false}}}`
	cases := map[string]struct {
		change func(*testing.T, doctorInputs)
		want   string // "" wants an OK row
	}{
		"no config.json":                       {func(*testing.T, doctorInputs) {}, ""},
		"off in config.json":                   {config(off), "switched off in "},
		"config.json is null":                  {config("null"), "switched on is unknown"},
		"disabled in plugin.json":              {disabled(true, nil), `"disabled": true`},
		"config.json on beats plugin.json off": {disabled(true, config(on)), ""},
		"config.json off beats plugin.json on": {disabled(false, config(off)), "switched off in "},
		"a broken config.json":                 {config("{"), "whether the plugin is switched on is unknown"},
		"the hooks are off": {func(t *testing.T, in doctorInputs) {
			editJSON(t, in.antigravityHooks, func(r map[string]any) { directorHook(r)["enabled"] = false })
		}, `"enabled": false`},
		"the user's hook in our hooks.json": {func(t *testing.T, in doctorInputs) { editJSON(t, in.antigravityHooks, usersHook) }, "holds content Director does not write (mine), so install and uninstall refuse the folder: move "},
		"a field of the user's in plugin.json": {func(t *testing.T, in doctorInputs) {
			editJSON(t, manifestOf(in), func(r map[string]any) { r["author"] = "me" })
		}, "is not the manifest Director writes"},
		"a skill is gone": {func(t *testing.T, in doctorInputs) {
			drop(t, filepath.Join(filepath.Dir(in.antigravityHooks), "skills", "complete", "SKILL.md"))
		}, "skills are missing from "},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			in := antigravityOnly(t)
			c.change(t, in)
			rep := diagnose(in)
			row := antigravityRow(t, rep)
			if !rep.healthy {
				t.Errorf("a warning must not sink the report: %+v", rep.checks)
			}
			switch {
			case c.want == "":
				if row.level != levelOK {
					t.Errorf("row = %+v, want OK", row)
				}
			case row.level != levelWarn || !strings.HasPrefix(row.detail, "wired in ") || !strings.Contains(row.detail, c.want):
				t.Errorf("row = %+v, want a warning containing %q", row, c.want)
			}
		})
	}

	t.Run("a path that is not the default", func(t *testing.T) {
		in := antigravityOnly(t)
		other := filepath.Join(t.TempDir(), "director", "hooks.json")
		if err := install.InstallAntigravity(other); err != nil {
			t.Fatal(err)
		}
		in.antigravityHooks = other
		if row := antigravityRow(t, diagnose(in)); row.level != levelWarn || !strings.Contains(row.detail, "agy may not load a plugin from "+filepath.Dir(other)) {
			t.Errorf("row = %+v", row)
		}
	})

	t.Run("a failure and a warning", func(t *testing.T) {
		in := antigravityOnly(t)
		put(t, in.antigravityConfig, off)
		drop(t, filepath.Join(in.hooksDir, "stop.sh"))
		if row := antigravityRow(t, diagnose(in)); row.level != levelFail || !strings.Contains(row.detail, "shims are missing") || !strings.Contains(row.detail, "switched off in ") {
			t.Errorf("row = %+v, want both", row)
		}
	})
}

// TestDoctorAntigravityStaleSkill: the plugin's skills are copies, compared
// with what this binary installs while hooks.json holds a Director command.
func TestDoctorAntigravityStaleSkill(t *testing.T) {
	in := antigravityOnly(t)
	skill := filepath.Join(filepath.Dir(in.antigravityHooks), "skills", "handoff", "SKILL.md")
	put(t, skill, "older text")
	got := titled(diagnose(in).checks, "copies")
	if len(got) != 1 || got[0].level != levelWarn || !strings.HasPrefix(got[0].detail, "stale copy: "+skill+" differs") {
		t.Errorf("copies = %+v, want the stale skill", got)
	}
	// Without a Director command it is not ours to compare.
	put(t, in.antigravityHooks, usersHooksJSON)
	if got := titled(diagnose(in).checks, "copies"); len(got) != 0 {
		t.Errorf("copies = %+v, want nothing", got)
	}
}

// TestDoctorAntigravityFIFOs: a named pipe where doctor expects one of these
// files is reported, not opened.
func TestDoctorAntigravityFIFOs(t *testing.T) {
	skipUnixOnlyDoctor(t)
	for name, pipeAt := range map[string]func(doctorInputs) string{
		"hooks.json":    func(in doctorInputs) string { return in.antigravityHooks },
		"plugin.json":   manifestOf,
		"config.json":   func(in doctorInputs) string { return in.antigravityConfig },
		"settings.json": func(in doctorInputs) string { return in.antigravitySettings },
		"a skill": func(in doctorInputs) string {
			return filepath.Join(filepath.Dir(in.antigravityHooks), "skills", "adopt", "SKILL.md")
		},
	} {
		t.Run(name, func(t *testing.T) {
			in := antigravityOnly(t)
			path := pipeAt(in)
			if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
				t.Fatal(err)
			}
			makeFIFO(t, path)
			var rep doctorReport
			withinTimeout(t, "doctor", func() { rep = diagnose(in) })
			var said bool
			for _, c := range rep.checks {
				said = said || c.level != levelOK && strings.Contains(c.detail, path+" is not a regular file (p")
			}
			if !said {
				t.Errorf("no row names the pipe %s: %+v", path, rep.checks)
			}
		})
	}
}

// TestDoctorMutesCountsAntigravityTurns: a muted subagent writes its line under
// PreInvocation, once per turn, and doctor counts it beside the session starts.
func TestDoctorMutesCountsAntigravityTurns(t *testing.T) {
	in := checkInputs(t)
	writeHealthLog(t, in.hub,
		healthLogLine(checkNow.Add(-2*dayDur), hook.EventSessionStart, hook.MutedPrefix+"subagent"),
		healthLogLine(checkNow.Add(-dayDur), hook.EventPreInvocation, hook.MutedPrefix+"subagent"),
		healthLogLine(checkNow.Add(-dayDur), hook.EventPreInvocation, "injected 1234 bytes"),
		healthLogLine(checkNow.Add(-dayDur), "stop", hook.MutedPrefix+"subagent"),
	)
	c, ok := mutesOf(t, in)
	want := "Director stayed out of 2 start(s) or turn(s) (subagent 2)"
	if !ok || !strings.Contains(c.detail, want) {
		t.Errorf("mutes = %+v ok=%v, want %q", c, ok, want)
	}
}

// TestDoctorAntigravityOldDirector: a director older than the first release that
// knows agy's hooks answers them with nothing, so doctor names every one it finds,
// and only where the plugin is wired.
func TestDoctorAntigravityOldDirector(t *testing.T) {
	rows := func(t *testing.T, in doctorInputs, version string) []check {
		t.Helper()
		dir, path := fakeBinary(t)
		in.pathDirs, in.binPath = []string{dir}, ""
		return titled(diagnose(in.withVersions(map[string]string{path: version})).checks, binariesCheckTitle)
	}
	for version, old := range map[string]bool{
		"director v1.24.0\n":      true,
		"director v1.26.0\n":      true,
		"director v1.27.0-rc.1\n": false,
		"director v1.27.0\n":      false,
		"director v2.0.0\n":       false,
	} {
		t.Run(strings.TrimSpace(version), func(t *testing.T) {
			got := rows(t, antigravityOnly(t), version)
			if !old {
				if len(got) != 0 {
					t.Errorf("rows = %+v, want none", got)
				}
				return
			}
			if len(got) != 1 || got[0].level != levelWarn || !strings.Contains(got[0].detail, "older than v1.27.0") || !strings.Contains(got[0].detail, "Antigravity CLI") {
				t.Errorf("rows = %+v, want one warning that names v1.27.0 and Antigravity CLI", got)
			}
		})
	}

	t.Run("every old one, by its path", func(t *testing.T) {
		in := antigravityOnly(t)
		currentDir, current := fakeBinary(t)
		oldDir, old := fakeBinary(t)
		_, fallback := fakeBinary(t)
		in.pathDirs, in.binPath = []string{currentDir, oldDir}, fallback
		got := titled(diagnose(in.withVersions(map[string]string{
			current: "director v1.27.0\n", old: "director v1.26.0\n", fallback: "director v1.25.0\n",
		})).checks, binariesCheckTitle)
		if len(got) != 2 || !strings.HasPrefix(got[0].detail, old+" is v1.26.0") || !strings.HasPrefix(got[1].detail, fallback+" is v1.25.0") {
			t.Errorf("rows = %+v, want one for %s and one for %s", got, old, fallback)
		}
	})

	for name, unwire := range map[string]func(t *testing.T, in doctorInputs){
		"not wired": func(t *testing.T, in doctorInputs) {
			if err := install.UninstallAntigravity(in.antigravityHooks); err != nil {
				t.Fatal(err)
			}
		},
		"a hooks.json that is not ours": func(t *testing.T, in doctorInputs) {
			put(t, in.antigravityHooks, usersHooksJSON)
		},
	} {
		t.Run(name, func(t *testing.T) {
			in := antigravityOnly(t)
			unwire(t, in)
			if got := rows(t, in, "director v1.26.0\n"); len(got) != 0 {
				t.Errorf("rows = %+v, want none: v1.26.0 serves the other agents", got)
			}
		})
	}

	t.Run("older than schema 2 as well", func(t *testing.T) {
		got := rows(t, antigravityOnly(t), "director v1.23.0\n")
		if len(got) != 1 || got[0].level != levelWarn || !strings.Contains(got[0].detail, "older than "+firstSchemaV2Release) {
			t.Errorf("rows = %+v, want the schema warning alone: its remedy covers both", got)
		}
	})

	for _, version := range []string{"director dev\n", "director v1.26.0+dirty\n"} {
		t.Run("a build with no number to judge, "+strings.TrimSpace(version), func(t *testing.T) {
			got := rows(t, antigravityOnly(t), version)
			if len(got) != 1 || !strings.Contains(got[0].detail, "compatibility unverified") {
				t.Errorf("rows = %+v, want the unverified row alone", got)
			}
		})
	}
}

// TestDoctorAntigravitySandbox: agy's sandbox hides the hub from the commands an
// agent runs, and only a rule of the user's opens it, so doctor names that rule
// until it is there.
func TestDoctorAntigravitySandbox(t *testing.T) {
	row := func(t *testing.T, in doctorInputs) check {
		t.Helper()
		rep := diagnose(in)
		got := titled(rep.checks, antigravitySandboxTitle)
		if len(got) != 1 || !rep.healthy {
			t.Fatalf("healthy = %v, sandbox rows = %+v, want one on a healthy machine", rep.healthy, got)
		}
		// Every warning asks for the rule, so every one says what the rule costs, what
		// turns the sandbox on, and when none of it matters.
		for _, said := range []string{"edit the hub without asking", "Auto mode turns the sandbox on", "if your sessions never use the sandbox"} {
			if got[0].level == levelWarn && !strings.Contains(got[0].detail, said) {
				t.Errorf("the row does not say %q: %+v", said, got[0])
			}
		}
		return got[0]
	}

	// The others fill in the inputs themselves, so this one shows that the command
	// does too.
	t.Run("from the environment", func(t *testing.T) {
		fixture := antigravityOnly(t)
		isolateDoctorHome(t, fixture.hub)
		t.Setenv("DIRECTOR_HUB", fixture.hub)
		in, err := doctorInputsFromEnv()
		if err != nil {
			t.Fatal(err)
		}
		if got := row(t, in); got.level != levelOK || !strings.HasPrefix(got.detail, fixture.antigravitySettings) {
			t.Errorf("row = %+v", got)
		}
	})

	t.Run("the remedy, to the letter", func(t *testing.T) {
		in := antigravityOnly(t)
		drop(t, in.antigravitySettings)
		got := row(t, in)
		_, quoted, _ := strings.Cut(got.detail, "Add ")
		quoted, _, found := strings.Cut(quoted, " to permissions.allow in that file")
		if got.level != levelWarn || !found || !strings.HasPrefix(got.detail, in.antigravitySettings+" has no rule") {
			t.Fatalf("row = %+v", got)
		}
		put(t, in.antigravitySettings, `{"permissions": {"allow": [`+quoted+`]}}`)
		if got := row(t, in); got.level != levelOK || !strings.Contains(got.detail, in.hub) {
			t.Errorf("row after the remedy = %+v", got)
		}
	})

	t.Run("settings that do not parse", func(t *testing.T) {
		in := antigravityOnly(t)
		put(t, in.antigravitySettings, "{")
		if got := row(t, in); got.level != levelWarn || !strings.HasPrefix(got.detail, "cannot read "+in.antigravitySettings) || !strings.Contains(got.detail, "Repair that file first") {
			t.Errorf("row = %+v", got)
		}
	})

	t.Run("denies that win, all of them named", func(t *testing.T) {
		in := antigravityOnly(t)
		inside := "write_file(" + filepath.Join(in.hub, "projects") + ")"
		editJSON(t, in.antigravitySettings, func(root map[string]any) {
			root["permissions"].(map[string]any)["deny"] = []string{"read_file(*)", inside}
		})
		if got := row(t, in); got.level != levelWarn || !strings.Contains(got.detail, fmt.Sprintf("with %q and %q, whatever", "read_file(*)", inside)) {
			t.Errorf("row = %+v", got)
		}
	})

	for name, skip := range map[string]func(*testing.T, *doctorInputs){
		"not wired":      func(t *testing.T, in *doctorInputs) { put(t, in.antigravityHooks, usersHooksJSON) },
		"a relative hub": func(_ *testing.T, in *doctorInputs) { in.hub = "hub" },
	} {
		t.Run(name, func(t *testing.T) {
			in := antigravityOnly(t)
			skip(t, &in)
			if rep := diagnose(in); hasCheck(rep, antigravitySandboxTitle) {
				t.Errorf("want no sandbox row: %+v", rep.checks)
			}
		})
	}
}
