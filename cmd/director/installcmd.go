package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/colinsurprenant/director/internal/install"
)

// installGOOS is runtime.GOOS behind a var so the native-Windows install guard
// is testable from any platform.
var installGOOS = runtime.GOOS

// runInstall merges Director's `_managedBy`-tagged hook entries into the target
// agent's hooks file (idempotent; never touches other plugins' hooks — §5.4) AND
// materializes the embedded shims + boundary commands, so install is
// self-contained with no manual copy step. Default target is Claude Code
// (settings.json); --claude/--codex/--opencode/--copilot/--antigravity name
// targets additively and --all names all five. Each
// target installs independently: a failure is reported and the rest proceed,
// with a non-zero exit if any failed.
func runInstall(args []string) int {
	targets, code := installTargetFlags("install", args)
	if len(targets) == 0 {
		return code
	}

	// The shims install writes are bash scripts, which none of Claude Code,
	// Codex, Copilot, or Antigravity can execute on native Windows — installing would plant
	// hooks that can never fire (or worse, pop an editor at session start).
	// Copilot's hooks file does have a `powershell` sibling field for its command
	// entries, but Director does not write one: the shim indirection is bash, so
	// the target is refused here with the rest. The OpenCode plugin is JS (no
	// shims), but its fallback tier is the unix-only install symlink, so that
	// target is refused too until the Windows story exists.
	// Refuse before touching anything; the guard sits after flag parsing so
	// --help still works. Uninstall stays available as a cleanup path.
	if installGOOS == "windows" {
		if len(targets) == 1 && targets[0].name == "opencode" {
			fmt.Fprintln(os.Stderr, "install: native Windows is not supported yet — the install symlink the plugin's binary fallback probes is unix-only.")
		} else {
			fmt.Fprintln(os.Stderr, "install: native Windows is not supported yet — the hook shims are bash scripts, which Claude Code on Windows cannot execute.")
		}
		fmt.Fprintln(os.Stderr, "  Use WSL with the Linux binary for the full ambient layer (hooks included).")
		fmt.Fprintln(os.Stderr, "  The manual CLI verbs (emit, render, brief, show, search, resolve) all work natively without install.")
		fmt.Fprintln(os.Stderr, "  Details: https://github.com/colinsurprenant/director/blob/main/docs/getting-started.md")
		return 1
	}

	exit := code // non-zero when a default path failed to resolve for a dropped target
	for _, t := range targets {
		if installOne(t.name, t.path) != 0 {
			exit = 1
		}
	}
	return exit
}

// installOne wires a single target; the multi-target loop in runInstall keeps
// going past a failure so one broken agent config does not block the others.
// Exactly one branch runs per call: what a user sees across a multi-target run
// is ordered by the targets slice installTargetFlags returns, not by anything
// here. The branches are nonetheless WRITTEN in that same order (codex →
// opencode → copilot → antigravity, with Claude Code the trailing default) so a reader
// comparing two agents' confirmation text finds them adjacent, and in the order
// the output will actually appear. Each branch names every OTHER install that
// shares an artifact with it: the shared surfaces are exactly what a user needs
// to know before uninstalling one agent.
func installOne(target, path string) int {
	if target == "codex" {
		if err := install.InstallCodex(path); err != nil {
			fmt.Fprintf(os.Stderr, "install: %v\n", err)
			return 1
		}
		fmt.Printf("installed Director hooks into %s (set DIRECTOR_CODEX_HOOKS_PATH to override)\n", path)
		if hooksDir, err := install.DefaultHooksDir(); err == nil {
			fmt.Printf("  shims written to %s (shared with a Claude Code, Copilot CLI or Antigravity CLI install; set DIRECTOR_HOOKS_DIR to override)\n", hooksDir)
		}
		if skillsDir, err := install.DefaultCodexSkillsDir(); err == nil {
			fmt.Printf("  skills written to %s ($director-adopt, $director-complete, $director-handoff; shared with a Copilot CLI install; set DIRECTOR_CODEX_SKILLS_DIR to override)\n", skillsDir)
		}
		printBinLine()
		fmt.Println("  Codex will ask you to trust the three Director hooks at your next session start.")
		fmt.Println("  If you dismiss or interrupt that prompt (an Esc is enough), run /hooks in the session to review and trust them.")
		return 0
	}

	if target == "opencode" {
		if err := install.InstallOpenCode(path); err != nil {
			fmt.Fprintf(os.Stderr, "install: %v\n", err)
			return 1
		}
		fmt.Printf("installed Director plugin at %s (set DIRECTOR_OPENCODE_PLUGIN_PATH to override)\n", path)
		if commandsDir, err := install.DefaultOpenCodeCommandsDir(); err == nil {
			fmt.Printf("  commands written to %s (%s; set DIRECTOR_OPENCODE_COMMANDS_DIR to override)\n", commandsDir, install.OpenCodeCommandNames())
		}
		printBinLine()
		return 0
	}

	if target == "copilot" {
		if err := install.InstallCopilot(path); err != nil {
			fmt.Fprintf(os.Stderr, "install: %v\n", err)
			return 1
		}
		fmt.Printf("installed Director hooks into %s (set DIRECTOR_COPILOT_HOOKS_PATH to override)\n", path)
		if hooksDir, err := install.DefaultHooksDir(); err == nil {
			fmt.Printf("  shims written to %s (shared with a Claude Code, Codex or Antigravity CLI install; set DIRECTOR_HOOKS_DIR to override)\n", hooksDir)
		}
		if skillsDir, err := install.DefaultCodexSkillsDir(); err == nil {
			fmt.Printf("  skills written to %s ($director-adopt, $director-complete, $director-handoff; shared with a Codex install; set DIRECTOR_CODEX_SKILLS_DIR to override)\n", skillsDir)
		}
		printBinLine()
		// The contrast with the Codex branch above is the point: Copilot loads
		// every file in its hooks dir as-is, so there is no trust prompt to answer
		// and nothing to dismiss by accident.
		fmt.Println("  Copilot picks the file up on its own — the hooks fire at your next Copilot session, with no trust prompt to answer.")
		return 0
	}

	if target == "antigravity" {
		if err := install.InstallAntigravity(path); err != nil {
			fmt.Fprintf(os.Stderr, "install: %v\n", err)
			return 1
		}
		fmt.Printf("installed Director plugin in %s (set DIRECTOR_ANTIGRAVITY_HOOKS_PATH to move its hooks.json)\n", filepath.Dir(path))
		if hooksDir, err := install.DefaultHooksDir(); err == nil {
			fmt.Printf("  shims written to %s (shared with a Claude Code, Codex or Copilot CLI install; set DIRECTOR_HOOKS_DIR to override)\n", hooksDir)
		}
		fmt.Println("  skills written inside the plugin (/director:adopt, /director:complete, /director:handoff)")
		printBinLine()
		// The plugin is written whole either way; these say why agy might not run it.
		if standard, err := install.StandardAntigravityHooksPath(); err != nil || filepath.Clean(path) != standard {
			fmt.Printf("  warning: %s\n", antigravityPathNotice(path))
		}
		configPath, _ := install.DefaultAntigravityConfigPath() // "" reads as no config.json
		for _, w := range install.AntigravitySwitchWarnings(path, configPath) {
			fmt.Printf("  warning: %s\n", w)
		}
		return 0
	}

	if err := install.Install(path); err != nil {
		fmt.Fprintf(os.Stderr, "install: %v\n", err)
		return 1
	}
	fmt.Printf("installed Director hooks into %s (set DIRECTOR_SETTINGS_PATH to override)\n", path)
	hooksDir, err := install.DefaultHooksDir()
	if err != nil {
		// Install already resolved and wrote to this same dir, so this is unreachable
		// in practice — but degrade rather than print a misleading empty path.
		fmt.Fprintf(os.Stderr, "install: resolve hooks dir for confirmation: %v\n", err)
		return 0
	}
	fmt.Printf("  shims written to %s (set DIRECTOR_HOOKS_DIR to override)\n", hooksDir)
	commandsDir, err := install.DefaultCommandsDir()
	if err != nil {
		// Install already resolved and wrote to this same dir, so this is unreachable
		// in practice — degrade rather than print a misleading empty path.
		fmt.Fprintf(os.Stderr, "install: resolve commands dir for confirmation: %v\n", err)
		return 0
	}
	fmt.Printf("  commands written to %s (/director:adopt, /director:complete, /director:handoff; set DIRECTOR_COMMANDS_DIR to override)\n", commandsDir)
	fmt.Printf("  hub %s granted write access in settings.json (sandbox.filesystem.allowWrite, so sandboxed sessions can record coordination state; set DIRECTOR_HUB to override)\n", install.HubAllowWriteValue())
	printBinLine()
	return 0
}

// antigravityPathNotice is what install and doctor say of a hooks.json other
// than the one agy loads.
func antigravityPathNotice(path string) string {
	return fmt.Sprintf("agy may not load a plugin from %s: it reads them from its own plugin folders, ~/.gemini/config/plugins among them", filepath.Dir(path))
}

// printBinLine reports what install left at the shim-fallback binary path
// (install.DefaultBinPath — `<hooks root>/bin/director`, which follows a
// DIRECTOR_HOOKS_DIR override). Normally that is the symlink to the
// running binary, which keeps the hooks working when Claude Code desktop is
// launched from the Dock and its launchd PATH misses `director`
// (anthropics/claude-code#44649). Install deliberately never clobbers a
// regular file already at that path (a binary the user placed there), so that
// case is called out instead — with the DIRECTOR_BIN env var as the explicit
// way to pin a different binary.
func printBinLine() {
	binPath, err := install.DefaultBinPath()
	if err != nil {
		return // install already succeeded against this same root; nothing useful to add
	}
	fi, err := os.Lstat(binPath)
	if err != nil {
		return // nothing materialized (e.g. non-default GOOS seam); stay quiet
	}
	if fi.Mode()&os.ModeSymlink == 0 {
		fmt.Printf("  note: %s already exists and is not a symlink — left in place; the hook shims will run it if it is executable.\n", binPath)
		fmt.Println("        To pin a specific binary instead, set the DIRECTOR_BIN env var (e.g. via \"env\" in settings.json).")
		return
	}
	fmt.Printf("  binary symlinked at %s (hook fallback when director is not on PATH, e.g. desktop app launches)\n", binPath)
}

// runUninstall removes only Director's tagged hook entries, leaving hand-rolled
// and other-plugin (GSD) hooks intact (§5.4), plus the Director-owned shims
// (CC) or skill directories (--codex/--copilot/--antigravity). The shared shims survive an
// uninstall form only while ANOTHER agent's install still references them; once
// none does, they are reclaimed. Targets combine like install's: --all or
// several flags uninstall each in turn.
func runUninstall(args []string) int {
	targets, code := installTargetFlags("uninstall", args)
	if len(targets) == 0 {
		return code
	}
	exit := code // non-zero when a default path failed to resolve for a dropped target
	for _, t := range targets {
		if uninstallOne(t.name, t.path) != 0 {
			exit = 1
		}
	}
	return exit
}

func uninstallOne(target, path string) int {
	var err error
	switch target {
	case "opencode":
		err = install.UninstallOpenCode(path)
	case "codex":
		err = install.UninstallCodex(path)
	case "copilot":
		err = install.UninstallCopilot(path)
	case "antigravity":
		err = install.UninstallAntigravity(path)
	default:
		err = install.Uninstall(path)
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "uninstall: %v\n", err)
		return 1
	}
	// The CC/Codex forms strip tagged entries FROM the target file; the
	// OpenCode/Copilot/Antigravity forms remove the managed files themselves —
	// say what actually happened.
	switch target {
	case "opencode":
		fmt.Printf("removed Director plugin %s and its /director-* commands\n", path)
	case "copilot":
		fmt.Printf("removed Director hooks file %s\n", path)
	case "antigravity":
		folder := filepath.Dir(path)
		if _, err := os.Stat(filepath.Join(folder, "plugin.json")); err == nil {
			fmt.Printf("removed Director's hooks and skills from %s; plugin.json stays, because the folder holds files that are not Director's and agy loads them only while it is there\n", folder)
			break
		}
		fmt.Printf("removed Director plugin from %s\n", folder)
	default:
		fmt.Printf("removed Director hooks from %s\n", path)
	}
	return 0
}

// installTarget is one resolved wire target: its agent name ("claude",
// "codex", "opencode", "copilot", or "antigravity") and the file the verb
// operates on.
type installTarget struct {
	name string
	path string
}

// installTargetFlags parses the shared install/uninstall flags. The target
// flags are additive: naming any of
// --claude/--codex/--opencode/--copilot/--antigravity selects exactly the named
// set, --all selects all five, and no target flag defaults to Claude Code. --settings
// overrides the target file and is therefore single-target only. Parse/usage
// errors return (nil, 2). A default path that fails to resolve drops only ITS
// target and sets code 1 — the rest still come back, so one unresolvable default
// (e.g. HOME unset with partial DIRECTOR_* overrides) cannot block viable
// targets; callers must fold the returned code into their exit. Targets come
// back in fixed claude → codex → opencode → copilot → antigravity order for
// deterministic output.
func installTargetFlags(name string, args []string) (targets []installTarget, code int) {
	var claude, codex, opencode, copilot, antigravity, all bool
	var path string
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.StringVar(&path, "settings", "", "target file, single target only (default: ~/.claude/settings.json, ~/.codex/hooks.json with --codex, the plugin file with --opencode, ~/.copilot/hooks/director.json with --copilot, or the plugin's hooks.json with --antigravity)")
	fs.BoolVar(&claude, "claude", false, "target Claude Code (the default when no target flag is given)")
	fs.BoolVar(&codex, "codex", false, "target Codex (hooks.json + $director-* agent skills)")
	fs.BoolVar(&opencode, "opencode", false, "target OpenCode (managed plugin + /director-* custom commands)")
	fs.BoolVar(&copilot, "copilot", false, "target GitHub Copilot CLI (managed hooks file + $director-* agent skills)")
	fs.BoolVar(&antigravity, "antigravity", false, "target Antigravity CLI (a Director plugin: hooks + /director:* skills)")
	fs.BoolVar(&all, "all", false, "target all five agents (target flags combine: --codex --opencode targets exactly those two)")
	if err := fs.Parse(args); err != nil {
		return nil, 2
	}
	// `--settings $S --codex` with S empty and unquoted would otherwise take
	// "--codex" as the file name and write the settings into ./--codex.
	if err := flagAsValue(fs, args); err != nil {
		fmt.Fprintf(os.Stderr, "%s: %v\n", name, err)
		return nil, 2
	}
	// Quoted, the same empty variable is an empty value. Read as no flag, it would
	// install into, or uninstall from, the default files.
	if flagPassed(fs, "settings") && strings.TrimSpace(path) == "" {
		fmt.Fprintf(os.Stderr, "%s: --settings is empty: name the target file, or leave the flag out for the default one\n", name)
		return nil, 2
	}
	// Flag parsing stops at the first word that is not a flag, so `uninstall codex`,
	// or `uninstall "$X" --codex` with X unset, would act on the default files.
	if fs.NArg() != 0 {
		fmt.Fprintf(os.Stderr, "%s: unexpected argument %q: name the agent with a flag (--claude, --codex, --opencode, --copilot, --antigravity or --all), or a file with --settings <path>\n", name, fs.Arg(0))
		return nil, 2
	}
	if all {
		claude, codex, opencode, copilot, antigravity = true, true, true, true, true
	}
	if !claude && !codex && !opencode && !copilot && !antigravity {
		// `--codex="$WANT"` with WANT=false names no agent; Claude Code is the default
		// only when no target flag is given.
		for _, t := range []string{"claude", "codex", "opencode", "copilot", "antigravity", "all"} {
			if flagPassed(fs, t) {
				fmt.Fprintf(os.Stderr, "%s: --%s is off and no other agent is named: turn one on, or leave the target flags out for Claude Code\n", name, t)
				return nil, 2
			}
		}
		claude = true
	}
	var names []string
	for _, t := range []struct {
		on   bool
		name string
	}{{claude, "claude"}, {codex, "codex"}, {opencode, "opencode"}, {copilot, "copilot"}, {antigravity, "antigravity"}} {
		if t.on {
			names = append(names, t.name)
		}
	}
	if path != "" && len(names) > 1 {
		fmt.Fprintf(os.Stderr, "%s: --settings overrides a single target file — name exactly one target with it\n", name)
		return nil, 2
	}
	for _, t := range names {
		p := path
		var err error
		if path != "" {
			// Never falls through to a default path: a path that cannot be resolved is
			// an error, not a request for the default install.
			if t == "antigravity" {
				p, err = install.AbsAntigravityHooksPath(path)
			}
		} else {
			switch t {
			case "codex":
				p, err = install.DefaultCodexHooksPath()
			case "opencode":
				p, err = install.DefaultOpenCodePluginPath()
			case "copilot":
				p, err = install.DefaultCopilotHooksPath()
			case "antigravity":
				p, err = install.DefaultAntigravityHooksPath()
			default:
				p, err = install.DefaultSettingsPath()
			}
		}
		if err != nil {
			fmt.Fprintf(os.Stderr, "%s: %v\n", name, err)
			code = 1
			continue
		}
		targets = append(targets, installTarget{name: t, path: p})
	}
	return targets, code
}
