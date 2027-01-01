package install

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/colinsurprenant/director/internal/shellquote"
)

// antigravity_test.go exercises the Antigravity delivery target: the plugin
// folder's content, the ownership table that decides whether either verb may
// touch a folder, runs stopped at every step, the user's switches and files, and
// what the shared shims are spared for.

// setupAntigravity isolates every default the install and uninstall paths
// resolve (writeFixture) and returns the plugin's hooks.json, its folder and the
// shared hooks dir. Nothing is installed.
func setupAntigravity(t *testing.T) (hooksPath, folder, hooksDir string) {
	t.Helper()
	_, hooksDir = writeFixture(t, "")
	hooksPath = os.Getenv(antigravityHooksPathEnv)
	return hooksPath, filepath.Dir(hooksPath), hooksDir
}

// pluginTree is everything under dir: file contents, "dir" for a directory, and
// the target of a symlink. A folder that is not there is nil.
func pluginTree(t *testing.T, dir string) map[string]string {
	t.Helper()
	if _, err := os.Lstat(dir); errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	tree := map[string]string{}
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || path == dir {
			return err
		}
		rel, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}
		switch {
		case d.IsDir():
			tree[rel] = "dir"
		case d.Type()&fs.ModeSymlink != 0:
			target, err := os.Readlink(path)
			tree[rel] = "-> " + target
			return err
		case d.Type().IsRegular():
			b, err := os.ReadFile(path)
			tree[rel] = string(b)
			return err
		default:
			tree[rel] = d.Type().String()
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return tree
}

func putFiles(t *testing.T, folder string, files map[string]string) {
	t.Helper()
	for rel, content := range files {
		path := filepath.Join(folder, rel)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		writeFile(t, path, content)
	}
}

func decodeJSONFile(t *testing.T, path string) any {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var v any
	if err := json.Unmarshal(b, &v); err != nil {
		t.Fatalf("%s: %v\n%s", path, err, b)
	}
	return v
}

func pathExists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

func TestInstallAntigravityWritesThePlugin(t *testing.T) {
	hooksPath, folder, hooksDir := setupAntigravity(t)
	if err := InstallAntigravity(hooksPath); err != nil {
		t.Fatalf("InstallAntigravity: %v", err)
	}

	// The two files of the spec's section 1, with <hooks dir> filled in.
	command := func(shim string) string {
		return "DIRECTOR_HOOK_AGENT=antigravity '" + filepath.Join(hooksDir, shim) + "'"
	}
	want := map[string]any{"director": map[string]any{
		"PreInvocation": []any{map[string]any{"type": "command", "command": command("preinvocation.sh"), "timeout": float64(30)}},
		"PostToolUse": []any{map[string]any{"matcher": "*", "hooks": []any{
			map[string]any{"type": "command", "command": command("posttooluse.sh"), "timeout": float64(30)},
		}}},
		"Stop": []any{map[string]any{"type": "command", "command": command("stop.sh"), "timeout": float64(30)}},
	}}
	if got := decodeJSONFile(t, hooksPath); !reflect.DeepEqual(got, any(want)) {
		t.Errorf("hooks.json = %v\nwant %v", got, want)
	}
	manifest := map[string]any{
		"name":        "director",
		"description": "Managed by director install --antigravity, do not edit",
		"repository":  "https://github.com/colinsurprenant/director",
	}
	if got := decodeJSONFile(t, filepath.Join(folder, "plugin.json")); !reflect.DeepEqual(got, any(manifest)) {
		t.Errorf("plugin.json = %v\nwant %v", got, manifest)
	}

	tree := pluginTree(t, folder)
	wantPaths := []string{"hooks.json", "plugin.json", "skills", "skills/adopt", "skills/adopt/SKILL.md", "skills/complete", "skills/complete/SKILL.md", "skills/handoff", "skills/handoff/SKILL.md"}
	var got []string
	for rel := range tree {
		got = append(got, filepath.ToSlash(rel))
	}
	slices.Sort(got)
	if !slices.Equal(got, wantPaths) {
		t.Errorf("the plugin folder holds %v, want %v", got, wantPaths)
	}
	// The skills are the embedded commands with a name: field and nothing
	// rewritten, so they run as /director:<name>.
	for _, name := range []string{"adopt", "complete", "handoff"} {
		src, err := commandsFS.ReadFile("commands/" + name + ".md")
		if err != nil {
			t.Fatal(err)
		}
		want := strings.Replace(string(src), "---\n", "---\nname: "+name+"\n", 1)
		if got := tree[filepath.Join("skills", name, "SKILL.md")]; got != want {
			t.Errorf("skill %s is not the command with its name added:\n%.200s", name, got)
		}
	}
	for _, shim := range AntigravityShims() {
		fi, err := os.Stat(filepath.Join(hooksDir, shim))
		if err != nil || (runtime.GOOS != "windows" && fi.Mode()&0o111 == 0) {
			t.Errorf("shim %s is not there or not executable: %v", shim, err)
		}
	}
	if runtime.GOOS != "windows" && !pathExists(binSymlinkPath(hooksDir)) {
		t.Errorf("no bin symlink at %s", binSymlinkPath(hooksDir))
	}

	if err := InstallAntigravity(hooksPath); err != nil {
		t.Fatalf("re-install: %v", err)
	}
	if after := pluginTree(t, folder); !reflect.DeepEqual(tree, after) {
		t.Errorf("a re-install changed the folder:\n%v\n%v", tree, after)
	}
}

// TestAntigravityCommandsRunThroughSh: agy runs a command with `sh -c`, so a
// hooks dir with a space or an apostrophe must reach the shim as one word, and
// such a command must still read as Director's, with its tag or without.
func TestAntigravityCommandsRunThroughSh(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the shims and the fake binary are POSIX shell scripts")
	}
	for name, dirName := range map[string]string{"a space": "my hooks", "an apostrophe": "o'brien's hooks"} {
		t.Run(name, func(t *testing.T) {
			hooksPath, folder, _ := setupAntigravity(t)
			hooksDir := filepath.Join(t.TempDir(), dirName, "hooks")
			t.Setenv(hooksDirEnv, hooksDir)
			if err := InstallAntigravity(hooksPath); err != nil {
				t.Fatal(err)
			}
			fake := filepath.Join(t.TempDir(), "director")
			if err := os.WriteFile(fake, []byte("#!/bin/sh\necho \"$DIRECTOR_HOOK_AGENT $*\"\n"), 0o755); err != nil {
				t.Fatal(err)
			}
			for event, shim := range map[string]string{"preinvocation": "preinvocation.sh", "posttooluse": "posttooluse.sh", "stop": "stop.sh"} {
				command := antigravityCommandFor(hooksDir, shim)
				cmd := exec.Command("sh", "-c", command)
				cmd.Env = []string{"PATH=/usr/bin:/bin", "DIRECTOR_BIN=" + fake}
				out, err := cmd.CombinedOutput()
				if got := strings.TrimSpace(string(out)); err != nil || got != "antigravity _hook "+event {
					t.Errorf("sh -c %q: %q, %v", command, got, err)
				}
			}
			if !antigravityWrittenCommand(shellquote.Single(filepath.Join(hooksDir, "stop.sh")), hooksDir) {
				t.Errorf("a quoted shim path without the tag is not recognized under %s", hooksDir)
			}
			if err := InstallAntigravity(hooksPath); err != nil {
				t.Errorf("re-install: %v", err)
			}
			if err := UninstallAntigravity(hooksPath); err != nil {
				t.Errorf("uninstall: %v", err)
			}
			if pathExists(folder) {
				t.Errorf("uninstall left the folder: %v", pluginTree(t, folder))
			}
		})
	}
}

// cleanPlugin is what an install writes for the current hooks dir, read back
// from a throwaway folder.
func cleanPlugin(t *testing.T) map[string]string {
	t.Helper()
	hooksPath := filepath.Join(t.TempDir(), "clean", "hooks.json")
	if err := writeAntigravityFiles(hooksPath); err != nil {
		t.Fatal(err)
	}
	return pluginTree(t, filepath.Dir(hooksPath))
}

// writeAntigravityFiles writes the plugin's files without the shared pieces.
func writeAntigravityFiles(hooksPath string) error {
	hooksDir, err := DefaultHooksDir()
	if err != nil {
		return err
	}
	folder := filepath.Dir(hooksPath)
	if err := os.MkdirAll(folder, 0o755); err != nil {
		return err
	}
	if err := writeAntigravityHooks(hooksPath, hooksDir, nil); err != nil {
		return err
	}
	if err := writeAntigravitySkills(filepath.Join(folder, "skills")); err != nil {
		return err
	}
	return writeAntigravityManifest(filepath.Join(folder, "plugin.json"), nil)
}

// TestAntigravityOwnershipTable runs every row of the spec's table through both
// verbs. A refusal changes nothing, in the folder or outside it.
func TestAntigravityOwnershipTable(t *testing.T) {
	_, _, outerDir := setupAntigravity(t)
	clean := cleanPlugin(t)
	hooks, manifest := clean["hooks.json"], clean["plugin.json"]

	// edit returns a copy of a JSON document with fn applied to it.
	edit := func(doc string, fn func(root map[string]any)) string {
		var root map[string]any
		if err := json.Unmarshal([]byte(doc), &root); err != nil {
			t.Fatal(err)
		}
		fn(root)
		out, err := json.Marshal(root)
		if err != nil {
			t.Fatal(err)
		}
		return string(out)
	}
	director := func(root map[string]any) map[string]any { return root["director"].(map[string]any) }
	firstStop := func(root map[string]any) map[string]any { return director(root)["Stop"].([]any)[0].(map[string]any) }
	own := map[string]any{"type": "command", "command": "my-guard.sh"}
	const foreignHooks = `{"mine": {"Stop": [{"type": "command", "command": "my-guard.sh"}]}}`
	const foreignManifest = `{"name": "director", "repository": "https://github.com/colinsurprenant/director"}`
	const (
		neither  = "neither hooks.json nor plugin.json"
		content  = "holds content Director does not write"
		noCmd    = "holds no Director command"
		parse    = "cannot be read or parsed"
		notOurs  = "is not the manifest Director writes"
		notAFile = "is not a regular file"
	)

	cases := []struct {
		name   string
		files  map[string]string
		mkdir  string // a directory to create, relative to the folder
		refuse string // "" when both verbs go ahead
	}{
		{name: "no folder"},
		{name: "an empty folder", mkdir: "."},
		{name: "other files only", files: map[string]string{"notes.md": "x"}, refuse: neither},
		{name: "other files beside something in the skills' place", files: map[string]string{"notes.md": "x", "skills": "x"}, refuse: neither},
		{name: "skills without a proof", files: map[string]string{"skills/adopt/SKILL.md": "x"}, refuse: neither},
		{name: "an empty directory without a proof", mkdir: "rules", refuse: neither},
		{name: "our temp file inside a directory without a proof", files: map[string]string{"skills/adopt/.SKILL.md.tmp-1": "x"}, refuse: neither},
		{name: "our hooks.json alone", files: map[string]string{"hooks.json": hooks}},
		{name: "our plugin.json alone", files: map[string]string{"plugin.json": manifest}},
		{name: "both", files: map[string]string{"hooks.json": hooks, "plugin.json": manifest}},
		{name: "both with the user's switches", files: map[string]string{
			"hooks.json":  edit(hooks, func(r map[string]any) { director(r)["enabled"] = false }),
			"plugin.json": edit(manifest, func(r map[string]any) { r["disabled"] = true }),
		}},
		{name: "an empty hooks.json object", files: map[string]string{"hooks.json": "{}"}, refuse: noCmd},
		{name: "an empty object beside our manifest", files: map[string]string{"hooks.json": "{}", "plugin.json": manifest}, refuse: noCmd},
		{name: "somebody's hooks.json", files: map[string]string{"hooks.json": foreignHooks}, refuse: content},
		{name: "a hook of the user's beside ours", files: map[string]string{"plugin.json": manifest,
			"hooks.json": edit(hooks, func(r map[string]any) { r["mine"] = map[string]any{"Stop": []any{own}} })}, refuse: content},
		{name: "a command of the user's under our event", files: map[string]string{
			"hooks.json": edit(hooks, func(r map[string]any) { director(r)["Stop"] = append(director(r)["Stop"].([]any), own) })}, refuse: content},
		{name: "something of the user's after our command", files: map[string]string{
			"hooks.json": edit(hooks, func(r map[string]any) { firstStop(r)["command"] = firstStop(r)["command"].(string) + " && notify" })}, refuse: content},
		{name: "a field of the user's on our command", files: map[string]string{
			"hooks.json": edit(hooks, func(r map[string]any) { firstStop(r)["cwd"] = "/tmp" })}, refuse: content},
		{name: "an event Director does not write", files: map[string]string{
			"hooks.json": edit(hooks, func(r map[string]any) { director(r)["PreToolUse"] = []any{} })}, refuse: content},
		{name: "a switch that is not true or false", files: map[string]string{
			"hooks.json": edit(hooks, func(r map[string]any) { director(r)["enabled"] = "no" })}, refuse: content},
		{name: "a broken hooks.json", files: map[string]string{"hooks.json": "{", "plugin.json": manifest}, refuse: parse},
		{name: "a hooks.json that is null", files: map[string]string{"hooks.json": "null", "plugin.json": manifest}, refuse: parse},
		{name: "a plugin.json that is null", files: map[string]string{"hooks.json": hooks, "plugin.json": "null"}, refuse: parse},
		{name: "a broken plugin.json", files: map[string]string{"hooks.json": hooks, "plugin.json": "{"}, refuse: parse},
		{name: "a foreign plugin with our name and repository", files: map[string]string{"plugin.json": foreignManifest}, refuse: notOurs},
		{name: "our manifest with a field added", files: map[string]string{
			"plugin.json": edit(manifest, func(r map[string]any) { r["author"] = "me" })}, refuse: notOurs},
		{name: "our manifest with a disabled that is not true or false", files: map[string]string{
			"plugin.json": edit(manifest, func(r map[string]any) { r["disabled"] = nil })}, refuse: notOurs},
		{name: "our hooks.json beside a foreign plugin.json", files: map[string]string{"hooks.json": hooks, "plugin.json": foreignManifest}, refuse: notOurs},
		{name: "our plugin.json beside a foreign hooks.json", files: map[string]string{"hooks.json": foreignHooks, "plugin.json": manifest}, refuse: content},
		{name: "a directory where a skill goes", files: map[string]string{"hooks.json": hooks}, mkdir: "skills/adopt/SKILL.md", refuse: notAFile},
		{name: "a file where the skills go", files: map[string]string{"hooks.json": hooks, "skills": "x"}, refuse: "move it aside"},
	}

	for _, c := range cases {
		for _, verb := range []struct {
			name string
			run  func(string) error
		}{{"install", InstallAntigravity}, {"uninstall", UninstallAntigravity}} {
			t.Run(c.name+"/"+verb.name, func(t *testing.T) {
				hooksPath, folder, hooksDir := setupAntigravity(t)
				// The fixtures name the outer hooks dir; keep this run on it.
				from, to := strings.Trim(jsonText(t, outerDir), `"`), strings.Trim(jsonText(t, hooksDir), `"`)
				if !strings.Contains(hooks, from) {
					t.Fatalf("the fixture does not name %s: %s", from, hooks)
				}
				files := map[string]string{}
				for rel, content := range c.files {
					files[rel] = strings.ReplaceAll(content, from, to)
				}
				putFiles(t, folder, files)
				if c.mkdir != "" {
					if err := os.MkdirAll(filepath.Join(folder, c.mkdir), 0o755); err != nil {
						t.Fatal(err)
					}
				}
				before := pluginTree(t, folder)
				err := verb.run(hooksPath)

				if c.refuse != "" {
					if err == nil || !strings.Contains(err.Error(), c.refuse) {
						t.Fatalf("err = %v, want a refusal containing %q", err, c.refuse)
					}
					if after := pluginTree(t, folder); !reflect.DeepEqual(before, after) {
						t.Errorf("a refused %s changed the folder:\n%v\n%v", verb.name, before, after)
					}
					if pathExists(hooksDir) || pathExists(filepath.Join(filepath.Dir(hooksDir), "bin")) {
						t.Errorf("a refused %s wrote the shared pieces", verb.name)
					}
					return
				}
				if err != nil {
					t.Fatalf("%s: %v", verb.name, err)
				}
				after := pluginTree(t, folder)
				switch {
				case verb.name == "install":
					for rel, content := range cleanPlugin(t) {
						got := after[rel]
						// The switches are kept, which the fixtures that set them show.
						if (rel == "hooks.json" || rel == "plugin.json") && strings.Contains(before[rel], "abled\"") {
							continue
						}
						if got != content {
							t.Errorf("after install %s = %q, want %q", rel, got, content)
						}
					}
				case len(c.files) == 0:
					if !reflect.DeepEqual(before, after) {
						t.Errorf("uninstall had nothing to do and changed the folder: %v, %v", before, after)
					}
				default:
					if after != nil {
						t.Errorf("uninstall left %v", after)
					}
				}
			})
		}
	}

	t.Run("the folder is a file", func(t *testing.T) {
		hooksPath, folder, _ := setupAntigravity(t)
		putFiles(t, filepath.Dir(folder), map[string]string{filepath.Base(folder): "x"})
		for _, run := range []func(string) error{InstallAntigravity, UninstallAntigravity} {
			if err := run(hooksPath); err == nil || !strings.Contains(err.Error(), "is not a directory") {
				t.Errorf("err = %v, want a refusal", err)
			}
		}
	})
}

var errStopped = errors.New("stopped here")

// stopWriteAt makes the plugin's n-th write (from 0) fail, the way a killed run
// ends: before it wrote anything, or inside it with half a temporary file left.
// It returns the folder-relative files the writes were for.
func stopWriteAt(t *testing.T, folder string, n int, inside bool) *[]string {
	t.Helper()
	orig := antigravityWriteFile
	t.Cleanup(func() { antigravityWriteFile = orig })
	written := new([]string)
	antigravityWriteFile = func(path string, data []byte, perm os.FileMode) error {
		rel, err := filepath.Rel(folder, path)
		if err != nil {
			t.Fatal(err)
		}
		*written = append(*written, filepath.ToSlash(rel))
		if len(*written)-1 != n {
			return orig(path, data, perm)
		}
		if inside {
			tmp := filepath.Join(filepath.Dir(path), "."+filepath.Base(path)+".tmp-1234")
			writeFile(t, tmp, string(data[:len(data)/2]))
		}
		return errStopped
	}
	return written
}

// stopRemoveAt makes the plugin's n-th removal (from 0) fail.
func stopRemoveAt(t *testing.T, folder string, n int) *[]string {
	t.Helper()
	orig := antigravityRemove
	t.Cleanup(func() { antigravityRemove = orig })
	removed := new([]string)
	antigravityRemove = func(path string) error {
		rel, err := filepath.Rel(folder, path)
		if err != nil {
			t.Fatal(err)
		}
		*removed = append(*removed, filepath.ToSlash(rel))
		if len(*removed)-1 != n {
			return orig(path)
		}
		return errStopped
	}
	return removed
}

// jsonText is s as a JSON string literal, quotes included: a Windows path holds
// backslashes.
func jsonText(t *testing.T, s string) string {
	t.Helper()
	b, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func restoreAntigravitySeams() {
	antigravityWriteFile, antigravityRemove = writeFileAtomic, os.Remove
}

// liveOlderInstall is a working plugin an earlier binary could have left: an
// older set of commands and older skill text, under the same proofs.
func liveOlderInstall(t *testing.T, folder, hooksDir string) {
	t.Helper()
	old := antigravityCommandFor(hooksDir, "stop.sh")
	putFiles(t, folder, map[string]string{
		"hooks.json":              `{"director": {"Stop": [{"type": "command", "command": ` + jsonText(t, old) + `}]}}`,
		"plugin.json":             `{"name":"director","description":"` + antigravityDescription + `","repository":"` + antigravityRepository + `"}`,
		"skills/adopt/SKILL.md":   "old adopt",
		"skills/handoff/SKILL.md": "old handoff",
	})
}

var antigravityWriteOrder = []string{"hooks.json", "skills/adopt/SKILL.md", "skills/complete/SKILL.md", "skills/handoff/SKILL.md", "plugin.json"}

var antigravityRemoveOrder = []string{"plugin.json",
	"skills/adopt/SKILL.md", "skills/adopt", "skills/complete/SKILL.md", "skills/complete",
	"skills/handoff/SKILL.md", "skills/handoff", "skills", "hooks.json", "."}

// TestAntigravityInstallStoppedAtAnyStep: a run stopped after any file, or
// inside any write, is finished by the next install and undone by the next
// uninstall, on a fresh folder and on a live older one.
func TestAntigravityInstallStoppedAtAnyStep(t *testing.T) {
	for _, base := range []string{"fresh", "older"} {
		for n, file := range antigravityWriteOrder {
			for _, inside := range []bool{false, true} {
				for _, next := range []string{"install", "uninstall"} {
					name := base + "/before " + file + "/" + next
					if inside {
						name = base + "/inside " + file + "/" + next
					}
					t.Run(name, func(t *testing.T) {
						hooksPath, folder, hooksDir := setupAntigravity(t)
						if base == "older" {
							liveOlderInstall(t, folder, hooksDir)
						}
						written := stopWriteAt(t, folder, n, inside)
						if err := InstallAntigravity(hooksPath); !errors.Is(err, errStopped) {
							t.Fatalf("the stopped install returned %v", err)
						}
						if !slices.Equal(*written, antigravityWriteOrder[:n+1]) {
							t.Fatalf("writes = %v, want %v", *written, antigravityWriteOrder[:n+1])
						}
						restoreAntigravitySeams()
						if base == "fresh" && pathExists(filepath.Join(folder, "plugin.json")) {
							t.Error("a fresh folder went live before it was complete")
						}

						if next == "install" {
							if err := InstallAntigravity(hooksPath); err != nil {
								t.Fatalf("the next install: %v", err)
							}
							if got, want := pluginTree(t, folder), cleanPlugin(t); !reflect.DeepEqual(got, want) {
								t.Errorf("the next install left %v\nwant %v", got, want)
							}
							return
						}
						if err := UninstallAntigravity(hooksPath); err != nil {
							t.Fatalf("the next uninstall: %v", err)
						}
						// A folder that held nothing but the killed first write is gone
						// too; one that never held anything is left.
						tree := pluginTree(t, folder)
						if len(tree) != 0 || (base == "older" || n > 0 || inside) && pathExists(folder) {
							t.Errorf("the next uninstall left %v (folder there: %v)", tree, pathExists(folder))
						}
					})
				}
			}
		}
	}
}

// TestAntigravityUninstallStoppedAtAnyStep: a run stopped at any removal is
// finished by the next uninstall, or undone by the next install.
func TestAntigravityUninstallStoppedAtAnyStep(t *testing.T) {
	for _, base := range []string{"fresh", "older"} {
		for n, file := range antigravityRemoveOrder {
			for _, next := range []string{"install", "uninstall"} {
				t.Run(base+"/at "+file+"/"+next, func(t *testing.T) {
					hooksPath, folder, hooksDir := setupAntigravity(t)
					if base == "fresh" {
						if err := InstallAntigravity(hooksPath); err != nil {
							t.Fatal(err)
						}
					} else {
						liveOlderInstall(t, folder, hooksDir)
						// The older install has two of the three skills.
						putFiles(t, folder, map[string]string{"skills/complete/SKILL.md": "old complete"})
					}
					removed := stopRemoveAt(t, folder, n)
					if err := UninstallAntigravity(hooksPath); !errors.Is(err, errStopped) {
						t.Fatalf("the stopped uninstall returned %v", err)
					}
					if !slices.Equal(*removed, antigravityRemoveOrder[:n+1]) {
						t.Fatalf("removals = %v, want %v", *removed, antigravityRemoveOrder[:n+1])
					}
					restoreAntigravitySeams()
					proven := pathExists(hooksPath) || pathExists(filepath.Join(folder, "plugin.json"))
					if last := n == len(antigravityRemoveOrder)-1; proven == last {
						t.Errorf("a proof there = %v at step %d", proven, n)
					}

					if next == "install" {
						if err := InstallAntigravity(hooksPath); err != nil {
							t.Fatalf("the next install: %v", err)
						}
						if got, want := pluginTree(t, folder), cleanPlugin(t); !reflect.DeepEqual(got, want) {
							t.Errorf("the next install left %v\nwant %v", got, want)
						}
						return
					}
					if err := UninstallAntigravity(hooksPath); err != nil {
						t.Fatalf("the next uninstall: %v", err)
					}
					if tree := pluginTree(t, folder); len(tree) != 0 {
						t.Errorf("the next uninstall left %v", tree)
					}
				})
			}
		}
	}
}

// TestAntigravityUninstallKeepsAUsersFiles: with files of the user's in the
// folder, plugin.json stays (agy would stop loading them without it), a
// reinstall takes the folder up again, and a second uninstall changes nothing.
func TestAntigravityUninstallKeepsAUsersFiles(t *testing.T) {
	for name, users := range map[string]map[string]string{
		"beside our files":    {"notes.md": "mine", "skills/mine/SKILL.md": "my skill"},
		"inside our skill":    {"skills/adopt/extra.md": "mine"},
		"a temp not our name": {".notes.md.tmp-1": "mine"},
	} {
		t.Run(name, func(t *testing.T) {
			hooksPath, folder, hooksDir := setupAntigravity(t)
			if err := InstallAntigravity(hooksPath); err != nil {
				t.Fatal(err)
			}
			putFiles(t, folder, users)
			manifest := pluginTree(t, folder)["plugin.json"]

			kept := func() {
				t.Helper()
				tree := pluginTree(t, folder)
				if tree["plugin.json"] != manifest {
					t.Errorf("plugin.json = %q, want it kept", tree["plugin.json"])
				}
				for rel, content := range users {
					if tree[filepath.FromSlash(rel)] != content {
						t.Errorf("the user's %s = %q", rel, tree[filepath.FromSlash(rel)])
					}
				}
				for _, ours := range []string{"hooks.json", "skills/complete/SKILL.md", "skills/adopt/SKILL.md", "skills/handoff"} {
					if _, ok := tree[filepath.FromSlash(ours)]; ok {
						t.Errorf("%s is still there", ours)
					}
				}
			}
			if err := UninstallAntigravity(hooksPath); err != nil {
				t.Fatalf("uninstall: %v", err)
			}
			kept()
			if pathExists(filepath.Join(hooksDir, "preinvocation.sh")) {
				t.Error("the shims were not reclaimed")
			}
			if err := InstallAntigravity(hooksPath); err != nil {
				t.Fatalf("reinstall: %v", err)
			}
			for rel, content := range cleanPlugin(t) {
				if got := pluginTree(t, folder)[rel]; content != "dir" && got != content {
					t.Errorf("reinstall: %s = %q", rel, got)
				}
			}
			for i := 0; i < 2; i++ {
				if err := UninstallAntigravity(hooksPath); err != nil {
					t.Fatalf("uninstall %d: %v", i+1, err)
				}
				kept()
			}
		})
	}
}

// TestAntigravityLeftovers: a killed write's temporary files are deleted by both
// verbs, in a folder they may act on and nowhere else.
func TestAntigravityLeftovers(t *testing.T) {
	leftovers := map[string]string{".hooks.json.tmp-1": "x", ".plugin.json.tmp-2": "x", "skills/adopt/.SKILL.md.tmp-3": "x"}
	for name, verb := range map[string]func(string) error{"install": InstallAntigravity, "uninstall": UninstallAntigravity} {
		t.Run(name, func(t *testing.T) {
			hooksPath, folder, _ := setupAntigravity(t)
			if err := InstallAntigravity(hooksPath); err != nil {
				t.Fatal(err)
			}
			putFiles(t, folder, leftovers)
			if err := verb(hooksPath); err != nil {
				t.Fatal(err)
			}
			for rel := range leftovers {
				if pathExists(filepath.Join(folder, rel)) {
					t.Errorf("%s left %s", name, rel)
				}
			}
			if name == "uninstall" && pathExists(folder) {
				t.Errorf("uninstall left %v", pluginTree(t, folder))
			}
		})
		t.Run(name+" in somebody else's folder", func(t *testing.T) {
			hooksPath, folder, _ := setupAntigravity(t)
			putFiles(t, folder, leftovers)
			putFiles(t, folder, map[string]string{"plugin.json": `{"name": "director"}`})
			before := pluginTree(t, folder)
			if err := verb(hooksPath); err == nil {
				t.Fatal("want a refusal")
			}
			if after := pluginTree(t, folder); !reflect.DeepEqual(before, after) {
				t.Errorf("changed: %v, %v", before, after)
			}
		})
	}
}

// TestAntigravityLeavesASymlinkedFolder: os.Remove of a link would take the
// user's link whatever it points at, so only a real directory is removed.
func TestAntigravityLeavesASymlinkedFolder(t *testing.T) {
	skipIfNoSymlinks(t)
	hooksPath, folder, _ := setupAntigravity(t)
	target := t.TempDir()
	if err := os.MkdirAll(filepath.Dir(folder), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, folder); err != nil {
		t.Fatal(err)
	}
	if err := InstallAntigravity(hooksPath); err != nil {
		t.Fatal(err)
	}
	if err := UninstallAntigravity(hooksPath); err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Lstat(folder); err != nil || fi.Mode()&os.ModeSymlink == 0 {
		t.Errorf("the user's link is gone: %v", err)
	}
	if tree := pluginTree(t, target); len(tree) != 0 {
		t.Errorf("uninstall left %v behind the link", tree)
	}
}

// TestAntigravityNeverActsThroughALinkInside: a link where the skills go leads out
// of the folder, so install would overwrite the files behind it and uninstall
// delete them. Both refuse, and nothing changes on either side.
func TestAntigravityNeverActsThroughALinkInside(t *testing.T) {
	skipIfNoSymlinks(t)
	for _, link := range []string{"skills", filepath.Join("skills", "handoff"), filepath.Join("skills", "handoff", "SKILL.md")} {
		for name, verb := range map[string]func(string) error{"install": InstallAntigravity, "uninstall": UninstallAntigravity} {
			t.Run(name+" through "+filepath.ToSlash(link), func(t *testing.T) {
				hooksPath, folder, _ := setupAntigravity(t)
				if err := InstallAntigravity(hooksPath); err != nil {
					t.Fatal(err)
				}
				mine := t.TempDir()
				putFiles(t, mine, map[string]string{"SKILL.md": "mine", "handoff/SKILL.md": "mine"})
				if err := os.RemoveAll(filepath.Join(folder, link)); err != nil {
					t.Fatal(err)
				}
				target, refusal := mine, " is not a directory of the plugin's own"
				if filepath.Base(link) == "SKILL.md" {
					target, refusal = filepath.Join(mine, "SKILL.md"), " is not a regular file"
				}
				if err := os.Symlink(target, filepath.Join(folder, link)); err != nil {
					t.Fatal(err)
				}
				inside, outside := pluginTree(t, folder), pluginTree(t, mine)
				err := verb(hooksPath)
				if err == nil || !strings.Contains(err.Error(), filepath.Join(folder, link)+refusal) {
					t.Errorf("err = %v, want the link named and refused", err)
				}
				if got := pluginTree(t, mine); !reflect.DeepEqual(got, outside) {
					t.Errorf("the files behind the link changed: %v, want %v", got, outside)
				}
				if got := pluginTree(t, folder); !reflect.DeepEqual(got, inside) {
					t.Errorf("the folder changed: %v, want %v", got, inside)
				}
			})
		}
	}
}

// TestAntigravityRefusesLinkedProofs: hooks.json and plugin.json behind a link are
// read, so the folder is known as Director's, but the link is the user's and both
// verbs would replace or remove it. Doing what the refusal says lets install go on.
func TestAntigravityRefusesLinkedProofs(t *testing.T) {
	skipIfNoSymlinks(t)
	for name, c := range map[string]struct {
		linked []string
		broken string // a proof file that is no longer Director's
	}{
		"hooks.json":                       {linked: []string{"hooks.json"}},
		"plugin.json":                      {linked: []string{"plugin.json"}},
		"both":                             {linked: []string{"hooks.json", "plugin.json"}},
		"hooks.json beside a broken file":  {linked: []string{"hooks.json"}, broken: "plugin.json"},
		"plugin.json beside a broken file": {linked: []string{"plugin.json"}, broken: "hooks.json"},
	} {
		linked := c.linked
		t.Run(name, func(t *testing.T) {
			hooksPath, folder, _ := setupAntigravity(t)
			if err := InstallAntigravity(hooksPath); err != nil {
				t.Fatal(err)
			}
			mine := t.TempDir()
			for _, file := range linked {
				if err := os.Rename(filepath.Join(folder, file), filepath.Join(mine, file)); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(filepath.Join(mine, file), filepath.Join(folder, file)); err != nil {
					t.Fatal(err)
				}
			}
			if c.broken != "" {
				writeFile(t, filepath.Join(folder, c.broken), "{")
			}
			inside, outside := pluginTree(t, folder), pluginTree(t, mine)
			var err error
			for _, verb := range []func(string) error{UninstallAntigravity, InstallAntigravity} {
				if err = verb(hooksPath); err == nil || !strings.Contains(err.Error(), "; move ") {
					t.Fatalf("err = %v, want a refusal that says what to move", err)
				}
				if c.broken != "hooks.json" && !strings.Contains(err.Error(), filepath.Join(folder, linked[0])+" is a symlink") {
					t.Fatalf("err = %v, want the link named", err)
				}
			}
			if !reflect.DeepEqual(pluginTree(t, folder), inside) || !reflect.DeepEqual(pluginTree(t, mine), outside) {
				t.Error("a refusal changed something")
			}
			move := filepath.Join(folder, linked[0])
			if strings.Contains(err.Error(), "move "+folder+" out of") {
				move = folder
			}
			if (move == folder) != (len(linked) == 2 || c.broken != "") {
				t.Errorf("says to move %s with %v linked and %q broken: %v", move, linked, c.broken, err)
			}
			if err := os.Rename(move, filepath.Join(t.TempDir(), "moved")); err != nil {
				t.Fatal(err)
			}
			if err := InstallAntigravity(hooksPath); err != nil {
				t.Errorf("the remedy leads into a refusal: %v", err)
			}
		})
	}
}

// TestAntigravityWrittenCommand: ownership takes the whole command, because both
// verbs drop the whole command. Whatever a user put around ours is theirs.
func TestAntigravityWrittenCommand(t *testing.T) {
	const tag = antigravityAgentMarker
	dir := filepath.Join(string(filepath.Separator)+"home", "o'brien", "hooks")
	stop := shellquote.Single(filepath.Join(dir, "stop.sh"))
	for command, want := range map[string]bool{
		tag + " " + stop: true,
		tag + " " + shellquote.Single(filepath.Join("elsewhere", "stop.sh")): true,
		stop:                              true,
		filepath.Join(dir, "stop.sh"):     true,
		tag + " " + stop + " && notify":   false,
		"nice " + tag + " " + stop:        false,
		tag + " " + stop + " " + stop:     false,
		stop + " | tee /tmp/log":          false,
		filepath.Join(dir, "stop.sh.bak"): false,
		tag + " " + shellquote.Single(filepath.Join(dir, "stop.sh.bak")): false,
		tag + " " + shellquote.Single(filepath.Join(dir, "mine.sh")):     false,
		tag + " " + filepath.Join(dir, "stop.sh"):                        false,
		shellquote.Single(filepath.Join("elsewhere", "stop.sh")):         false,
		tag:       false,
		tag + " ": false,
		"":        false,
	} {
		if got := antigravityWrittenCommand(command, dir); got != want {
			t.Errorf("%q: written by Director = %v, want %v", command, got, want)
		}
	}
	if !antigravityLiveCommand(tag+" "+stop+" && notify", dir) {
		t.Error("the shims are still needed by a command with something added")
	}
}

// TestAntigravityRelativeHooksDir: agy runs the commands in the plugin's folder, so
// they have to name the shims by an absolute path.
func TestAntigravityRelativeHooksDir(t *testing.T) {
	for _, dir := range []string{"hooks", "."} {
		t.Run(dir, func(t *testing.T) {
			hooksPath, _, _ := setupAntigravity(t)
			work := filepath.Join(t.TempDir(), "work")
			if err := os.Mkdir(work, 0o755); err != nil {
				t.Fatal(err)
			}
			t.Chdir(work)
			t.Setenv(hooksDirEnv, dir)
			if err := InstallAntigravity(hooksPath); err != nil {
				t.Fatal(err)
			}
			abs, err := filepath.Abs(dir)
			if err != nil {
				t.Fatal(err)
			}
			shim, link := filepath.Join(abs, "preinvocation.sh"), binSymlinkPath(abs)
			if !pathExists(shim) {
				t.Errorf("no shim at %s", shim)
			}
			if runtime.GOOS != "windows" && !pathExists(link) { // writeBinSymlink no-ops on windows
				t.Errorf("no bin symlink at %s", link)
			}
			data, err := os.ReadFile(hooksPath)
			if err != nil {
				t.Fatal(err)
			}
			if want := jsonText(t, antigravityAgentMarker+" "+shellquote.Single(shim)); !strings.Contains(string(data), want) {
				t.Errorf("hooks.json does not run %s:\n%s", want, data)
			}
			if p := InspectAntigravity(hooksPath, dir); len(p.Unwired) != 0 {
				t.Errorf("doctor's reading, given the same variable, finds %v unwired", p.Unwired)
			}
			if err := UninstallAntigravity(hooksPath); err != nil {
				t.Error(err)
			}
			if pathExists(shim) || pathExists(link) {
				t.Errorf("uninstall left %s or %s", shim, link)
			}
		})
	}
}

// TestAntigravityRelativePath: agy's config.json knows the plugin by its folder's
// name, which has to be found from a path relative to the folder too.
func TestAntigravityRelativePath(t *testing.T) {
	hooksPath, folder, _ := setupAntigravity(t)
	if err := InstallAntigravity(hooksPath); err != nil {
		t.Fatal(err)
	}
	t.Chdir(folder)
	t.Setenv(antigravityHooksPathEnv, "hooks.json")
	got, err := DefaultAntigravityHooksPath()
	if err != nil {
		t.Fatal(err)
	}
	if !filepath.IsAbs(got) || filepath.Base(filepath.Dir(got)) != filepath.Base(folder) {
		t.Errorf("a relative override resolves to %q, want the file in %s", got, folder)
	}
}

func TestAntigravityRefusesAnotherFileName(t *testing.T) {
	_, folder, hooksDir := setupAntigravity(t)
	other := filepath.Join(folder, "director.json")
	for _, run := range []func(string) error{InstallAntigravity, UninstallAntigravity} {
		if err := run(other); err == nil || !strings.Contains(err.Error(), "is not named hooks.json") {
			t.Errorf("err = %v, want the file name refused", err)
		}
	}
	if pathExists(folder) || pathExists(hooksDir) {
		t.Error("a refused name wrote something")
	}
}

// TestAntigravitySwitches: the user's switches survive a reinstall in both
// positions, and each one that turns something off is reported.
func TestAntigravitySwitches(t *testing.T) {
	for _, on := range []bool{true, false} {
		for _, disabled := range []bool{true, false} {
			t.Run("", func(t *testing.T) {
				hooksPath, folder, hooksDir := setupAntigravity(t)
				if err := InstallAntigravity(hooksPath); err != nil {
					t.Fatal(err)
				}
				if err := writeAntigravityHooks(hooksPath, hooksDir, &on); err != nil {
					t.Fatal(err)
				}
				manifest := filepath.Join(folder, "plugin.json")
				if err := writeAntigravityManifest(manifest, &disabled); err != nil {
					t.Fatal(err)
				}
				before := pluginTree(t, folder)
				if err := InstallAntigravity(hooksPath); err != nil {
					t.Fatal(err)
				}
				if after := pluginTree(t, folder); !reflect.DeepEqual(before, after) {
					t.Errorf("a reinstall lost a switch:\n%v\n%v", before, after)
				}
				if got := decodeJSONFile(t, hooksPath).(map[string]any)["director"].(map[string]any)["enabled"]; got != on {
					t.Errorf("enabled = %v, want %v", got, on)
				}
				if got := decodeJSONFile(t, manifest).(map[string]any)["disabled"]; got != disabled {
					t.Errorf("disabled = %v, want %v", got, disabled)
				}
				warnings := strings.Join(AntigravitySwitchWarnings(hooksPath, ""), "\n")
				if strings.Contains(warnings, `"enabled": false`) == on || strings.Contains(warnings, `"disabled": true`) != disabled {
					t.Errorf("enabled %v, disabled %v: warnings = %q", on, disabled, warnings)
				}
			})
		}
	}
}

// TestAntigravitySwitchWarningsReadConfigFirst: agy's config.json wins wherever
// it has an entry under the folder's name; plugin.json counts only without one.
func TestAntigravitySwitchWarningsReadConfigFirst(t *testing.T) {
	const off = "switched off in "
	const manifestOff = `"disabled": true`
	const unknown = "is unknown"
	cases := []struct {
		name     string
		config   string // "" writes no file
		disabled bool
		want     string // "" wants no warning
	}{
		{name: "no config.json"},
		{name: "no config.json, disabled", disabled: true, want: manifestOff},
		{name: "off in config", config: `{"plugins": {"director": {"enabled": false}}}`, want: off},
		{name: "off in config, not disabled", config: `{"plugins": {"director": {"enabled": false}}}`, want: off},
		{name: "on in config beats disabled", config: `{"plugins": {"director": {"enabled": true}}}`, disabled: true},
		{name: "entry of another plugin", config: `{"plugins": {"other": {"enabled": false}}}`, disabled: true, want: manifestOff},
		{name: "no plugins map", config: `{"theme": "dark"}`},
		{name: "another plugin's entry is not an object", config: `{"plugins": {"other": true}}`},
		{name: "broken", config: `{`, want: unknown},
		{name: "broken and disabled", config: `{`, disabled: true, want: unknown},
		{name: "plugins is not a map", config: `{"plugins": []}`, want: unknown},
		{name: "entry without enabled", config: `{"plugins": {"director": {}}}`, want: unknown},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			hooksPath, _, _ := setupAntigravity(t)
			// The entry is under the folder's name, which the test path does not call
			// director.
			hooksPath = filepath.Join(filepath.Dir(hooksPath), "director", "hooks.json")
			if err := InstallAntigravity(hooksPath); err != nil {
				t.Fatal(err)
			}
			if err := writeAntigravityManifest(filepath.Join(filepath.Dir(hooksPath), "plugin.json"), &c.disabled); err != nil {
				t.Fatal(err)
			}
			config := filepath.Join(t.TempDir(), "config.json")
			if c.config != "" {
				writeFile(t, config, c.config)
			}
			got := AntigravitySwitchWarnings(hooksPath, config)
			switch {
			case c.want == "" && len(got) != 0:
				t.Errorf("warnings = %q, want none", got)
			case c.want != "" && (len(got) != 1 || !strings.Contains(got[0], c.want)):
				t.Errorf("warnings = %q, want one containing %q", got, c.want)
			}
			if b, err := os.ReadFile(config); c.config != "" && (err != nil || string(b) != c.config) {
				t.Errorf("config.json was written: %q, %v", b, err)
			}
		})
	}
}

// TestAntigravityUnwired: each event needs its own shim, with the tag, flat for
// PreInvocation and Stop and under a match-all matcher for PostToolUse.
func TestAntigravityUnwired(t *testing.T) {
	hooksPath, _, hooksDir := setupAntigravity(t)
	cmd := func(shim string) string {
		return `{"type":"command","command":` + jsonText(t, antigravityCommandFor(hooksDir, shim)) + `}`
	}
	group := func(matcher, shim string) string { return `{"matcher":"` + matcher + `","hooks":[` + cmd(shim) + `]}` }
	doc := func(pre, post, stop string) string {
		return `{"director":{"PreInvocation":[` + pre + `],"PostToolUse":[` + post + `],"Stop":[` + stop + `]}}`
	}
	pre, post, stop := cmd("preinvocation.sh"), group("*", "posttooluse.sh"), cmd("stop.sh")
	untagged := `{"type":"command","command":` + jsonText(t, shellquote.Single(filepath.Join(hooksDir, "stop.sh"))) + `}`
	longTag := `{"type":"command","command":"DIRECTOR_HOOK_AGENT=antigravityng /elsewhere.sh"}`
	cases := map[string]struct {
		doc  string
		want []string
	}{
		"as written":             {doc(pre, post, stop), nil},
		"an empty matcher":       {doc(pre, group("", "posttooluse.sh"), stop), nil},
		"a narrow matcher":       {doc(pre, group("run_command", "posttooluse.sh"), stop), []string{"PostToolUse"}},
		"PostToolUse flat":       {doc(pre, cmd("posttooluse.sh"), stop), []string{"PostToolUse"}},
		"PreInvocation grouped":  {doc(group("*", "preinvocation.sh"), post, stop), []string{"PreInvocation"}},
		"another event's shim":   {doc(cmd("stop.sh"), post, stop), []string{"PreInvocation"}},
		"the tag is gone":        {doc(pre, post, untagged), []string{"Stop"}},
		"a tag that is longer":   {doc(pre, post, longTag), []string{"Stop"}},
		"the user's hook beside": {doc(pre, post, stop+`,{"type":"command","command":"mine.sh"}`), nil},
	}
	if err := os.MkdirAll(filepath.Dir(hooksPath), 0o755); err != nil {
		t.Fatal(err)
	}
	for name, c := range cases {
		writeFile(t, hooksPath, c.doc)
		if got := InspectAntigravity(hooksPath, hooksDir).Unwired; !slices.Equal(got, c.want) {
			t.Errorf("%s: unwired = %v, want %v", name, got, c.want)
		}
	}
	writeFile(t, hooksPath, `{"director":{"Stop":[`+longTag+`]}}`)
	if AntigravityHooksFilePresent(hooksPath) {
		t.Error("a longer assignment that starts with our tag reads as ours")
	}
}

// otherTargets installs each of the other harnesses at its default path, and
// says how to uninstall it.
func otherTargets() map[string]struct {
	install, uninstall func() error
	shims              bool // runs the shared shims
} {
	at := func(env string, fn func(string) error) func() error {
		return func() error { return fn(os.Getenv(env)) }
	}
	return map[string]struct {
		install, uninstall func() error
		shims              bool
	}{
		"claude":   {at(settingsPathEnv, Install), at(settingsPathEnv, Uninstall), true},
		"codex":    {at(codexHooksPathEnv, InstallCodex), at(codexHooksPathEnv, UninstallCodex), true},
		"copilot":  {at(copilotHooksPathEnv, InstallCopilot), at(copilotHooksPathEnv, UninstallCopilot), true},
		"opencode": {at(opencodePluginPathEnv, InstallOpenCode), at(opencodePluginPathEnv, UninstallOpenCode), false},
	}
}

// TestAntigravitySharedPiecesAreSparedBothWays: the shims and the bin symlink
// survive either side's uninstall while the other is installed, and go with the
// last one.
func TestAntigravitySharedPiecesAreSparedBothWays(t *testing.T) {
	skipIfNoSymlinks(t)
	for name, other := range otherTargets() {
		for _, antigravityFirst := range []bool{true, false} {
			order := "/the other first"
			if antigravityFirst {
				order = "/antigravity first"
			}
			t.Run(name+order, func(t *testing.T) {
				hooksPath, _, hooksDir := setupAntigravity(t)
				if err := other.install(); err != nil {
					t.Fatal(err)
				}
				if err := InstallAntigravity(hooksPath); err != nil {
					t.Fatal(err)
				}
				shim := filepath.Join(hooksDir, "stop.sh")
				first, last := other.uninstall, func() error { return UninstallAntigravity(hooksPath) }
				if antigravityFirst {
					first, last = last, first
				}
				if err := first(); err != nil {
					t.Fatal(err)
				}
				// What the one that remains needs.
				if antigravityFirst && !other.shims {
					if pathExists(shim) {
						t.Error("the shims were kept for an install that does not run them")
					}
				} else if !pathExists(shim) {
					t.Error("the shims were reclaimed under a live install")
				}
				if !pathExists(binSymlinkPath(hooksDir)) {
					t.Error("the bin symlink was reclaimed under a live install")
				}
				if err := last(); err != nil {
					t.Fatal(err)
				}
				if pathExists(binSymlinkPath(hooksDir)) {
					t.Error("the last uninstall left the bin symlink")
				}
				// OpenCode never reclaims shims, so they stay when it goes last.
				if (other.shims || !antigravityFirst) && pathExists(shim) {
					t.Error("the last uninstall left the shims")
				}
			})
		}
	}
}

// TestAntigravityUsersHookStillSparesTheShims: a file the user added a hook to is
// no longer ours to rewrite, but Director's commands in it still run.
func TestAntigravityUsersHookStillSparesTheShims(t *testing.T) {
	_, _, hooksDir := setupAntigravity(t)
	hooksPath := os.Getenv(antigravityHooksPathEnv)
	if err := InstallAntigravity(hooksPath); err != nil {
		t.Fatal(err)
	}
	tree := decodeJSONFile(t, hooksPath).(map[string]any)
	tree["mine"] = map[string]any{"Stop": []any{map[string]any{"type": "command", "command": "mine.sh"}}}
	writeTree(t, hooksPath, tree)
	codex := os.Getenv(codexHooksPathEnv)
	if err := InstallCodex(codex); err != nil {
		t.Fatal(err)
	}
	if err := UninstallCodex(codex); err != nil {
		t.Fatal(err)
	}
	if !pathExists(filepath.Join(hooksDir, "stop.sh")) {
		t.Error("the shims were reclaimed under Director's live commands")
	}
}

// TestUninstallAntigravityAtACustomPathSparesTheDefault: the self-probe.
func TestUninstallAntigravityAtACustomPathSparesTheDefault(t *testing.T) {
	hooksPath, _, hooksDir := setupAntigravity(t)
	custom := filepath.Join(t.TempDir(), "director", "hooks.json")
	for _, p := range []string{hooksPath, custom} {
		if err := InstallAntigravity(p); err != nil {
			t.Fatal(err)
		}
	}
	if err := UninstallAntigravity(custom); err != nil {
		t.Fatal(err)
	}
	if !pathExists(filepath.Join(hooksDir, "stop.sh")) {
		t.Error("a custom-path uninstall took the default plugin's shims")
	}
}

func TestDefaultAntigravityHooksPath(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv(antigravityHooksPathEnv, "")
	want := filepath.Join(home, ".gemini", "config", "plugins", "director", "hooks.json")
	if got, err := DefaultAntigravityHooksPath(); err != nil || got != want {
		t.Errorf("default = %q, %v, want %q", got, err, want)
	}
	elsewhere := filepath.Join(t.TempDir(), "hooks.json")
	t.Setenv(antigravityHooksPathEnv, elsewhere)
	if got, err := DefaultAntigravityHooksPath(); err != nil || got != elsewhere {
		t.Errorf("override = %q, %v", got, err)
	}
	if got, err := StandardAntigravityHooksPath(); err != nil || got != want {
		t.Errorf("standard = %q, %v, want %q whatever the override says", got, err, want)
	}
}

// TestAntigravityHubAccess: only an absolute write_file rule for the hub or a
// folder above it, or the wildcard, opens the hub to agy's sandbox, and a deny for
// the hub, or for a part of it, closes that again.
func TestAntigravityHubAccess(t *testing.T) {
	root := t.TempDir()
	hub := filepath.Join(root, "home", ".director")
	settings := func(permissions map[string]any) string {
		b, err := json.Marshal(map[string]any{"theme": "dark", "permissions": permissions})
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	allow := func(rules ...any) string { return settings(map[string]any{"allow": rules}) }
	// lists is the rule doctor names, with more rules in another list.
	lists := func(list string, rules ...string) string {
		return settings(map[string]any{"allow": []string{AntigravityHubRule(hub)}, list: rules})
	}
	cases := []struct {
		name     string
		settings string // "" writes no file
		want     bool
		denies   []string
		wantErr  bool
	}{
		{name: "no settings.json"},
		{name: "no permissions", settings: `{"theme": "dark"}`},
		{name: "null permissions", settings: `{"permissions": null}`},
		{name: "no allow list", settings: `{"permissions": {"deny": []}}`},
		{name: "the rule doctor names", settings: allow("command(git)", AntigravityHubRule(hub)), want: true},
		{name: "after a byte order mark", settings: "\ufeff" + allow(AntigravityHubRule(hub)), want: true},
		{name: "a trailing slash", settings: allow("write_file(" + hub + string(filepath.Separator) + ")"), want: true},
		{name: "a folder above", settings: allow("write_file(" + filepath.Dir(hub) + ")"), want: true},
		{name: "every path", settings: allow("write_file(*)"), want: true},
		{name: "beside an entry that is no string", settings: allow(7, AntigravityHubRule(hub)), want: true},
		{name: "a folder inside", settings: allow("write_file(" + filepath.Join(hub, "projects") + ")")},
		{name: "a sibling with the same prefix", settings: allow("write_file(" + hub + "-old)")},
		{name: "a sibling the hub's name begins with", settings: allow("write_file(" + strings.TrimSuffix(hub, "or") + ")")},
		{name: "home as a tilde", settings: allow("write_file(~/.director)")},
		{name: "a relative path", settings: allow("write_file(.director)")},
		{name: "an empty path", settings: allow("write_file()")},
		{name: "read only", settings: allow("read_file(" + hub + ")")},
		{name: "not closed", settings: allow("write_file(" + hub)},
		{name: "denied, not allowed", settings: `{"permissions": {"deny": ["write_file(*)"]}}`, denies: []string{"write_file(*)"}},
		{name: "a denied write beats the allow", settings: lists("deny", AntigravityHubRule(hub)), denies: []string{AntigravityHubRule(hub)}},
		{name: "a denied read beats the allow", settings: lists("deny", "read_file("+filepath.Dir(hub)+")"), denies: []string{"read_file(" + filepath.Dir(hub) + ")"}},
		{name: "a deny for a part of the hub", settings: lists("deny", "write_file("+filepath.Join(hub, "projects")+")"), denies: []string{"write_file(" + filepath.Join(hub, "projects") + ")"}},
		{name: "every deny that closes it", settings: lists("deny", "write_file(*)", "command(rm)", "read_file("+hub+")"), denies: []string{"write_file(*)", "read_file(" + hub + ")"}},
		{name: "a deny for a relative path", settings: lists("deny", "read_file(.env)"), want: true},
		{name: "a deny for another path", settings: lists("deny", "write_file("+hub+"-old)"), want: true},
		{name: "an ask leaves the sandbox open", settings: lists("ask", "write_file(*)"), want: true},
		{name: "broken", settings: `{`, wantErr: true},
		{name: "null", settings: `null`, wantErr: true},
		{name: "permissions is not a map", settings: `{"permissions": []}`, wantErr: true},
		{name: "deny is not a list", settings: `{"permissions": {"allow": ["write_file(*)"], "deny": "x"}}`, wantErr: true},
		{name: "allow is not a list, beside a deny", settings: `{"permissions": {"allow": "x", "deny": ["write_file(*)"]}}`, wantErr: true},
		{name: "allow is not a list", settings: `{"permissions": {"allow": "write_file(*)"}}`, wantErr: true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "settings.json")
			if c.settings != "" {
				writeFile(t, path, c.settings)
			}
			got, denies, err := AntigravityHubAccess(path, hub)
			if got != c.want || !slices.Equal(denies, c.denies) || (err != nil) != c.wantErr {
				t.Errorf("= %v, %q, %v; want %v, %q, error %v", got, denies, err, c.want, c.denies, c.wantErr)
			}
		})
	}
}

func TestAntigravityLeadingBOM(t *testing.T) {
	hooksPath, _, hooksDir := setupAntigravity(t)
	hooksPath = filepath.Join(filepath.Dir(hooksPath), "director", "hooks.json")
	if err := InstallAntigravity(hooksPath); err != nil {
		t.Fatal(err)
	}
	manifest := filepath.Join(filepath.Dir(hooksPath), "plugin.json")
	off, on := false, true
	if err := writeAntigravityHooks(hooksPath, hooksDir, &off); err != nil {
		t.Fatal(err)
	}
	if err := writeAntigravityManifest(manifest, &on); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{hooksPath, manifest} {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		writeFile(t, path, "\ufeff"+string(data))
	}
	config := filepath.Join(t.TempDir(), "config.json")
	const configData = "\ufeff" + `{"plugins":{"director":{"enabled":true}}}`
	writeFile(t, config, configData)
	p := InspectAntigravity(hooksPath, hooksDir)
	if p.HooksErr != nil || p.ManifestErr != nil || p.HooksRefusal != "" || p.ManifestRefusal != "" || !p.Wired || !p.ManifestOurs || len(p.Unwired) != 0 {
		t.Errorf("BOM-prefixed managed plugin not recognized: %+v", p)
	}
	warnings := AntigravitySwitchWarnings(hooksPath, config)
	if len(warnings) != 1 || !strings.Contains(warnings[0], `"enabled": false`) {
		t.Errorf("warnings = %q, want only hooks disabled (config enables plugin)", warnings)
	}
	if err := InstallAntigravity(hooksPath); err != nil {
		t.Fatalf("reinstall: %v", err)
	}
	if got := decodeJSONFile(t, hooksPath).(map[string]any)["director"].(map[string]any)["enabled"]; got != false {
		t.Errorf("reinstall changed the hook switch: %v", got)
	}
	if got := decodeJSONFile(t, manifest).(map[string]any)["disabled"]; got != true {
		t.Errorf("reinstall changed the plugin switch: %v", got)
	}
	if data, err := os.ReadFile(config); err != nil || string(data) != configData {
		t.Errorf("config was changed: %q, %v", data, err)
	}
}

func TestAntigravityLeadingBOMDoesNotProveOwnership(t *testing.T) {
	hooksPath, folder, _ := setupAntigravity(t)
	putFiles(t, folder, map[string]string{
		"hooks.json":  "\ufeff" + `{"another-plugin":{}}`,
		"plugin.json": "\ufeff" + `{"name":"another-plugin"}`,
	})
	before := pluginTree(t, folder)
	if err := InstallAntigravity(hooksPath); err == nil {
		t.Fatal("install accepted a foreign BOM-prefixed plugin")
	}
	if err := UninstallAntigravity(hooksPath); err == nil {
		t.Fatal("uninstall accepted a foreign BOM-prefixed plugin")
	}
	if after := pluginTree(t, folder); !reflect.DeepEqual(before, after) {
		t.Errorf("a refused operation changed the foreign plugin: %v", after)
	}
}
