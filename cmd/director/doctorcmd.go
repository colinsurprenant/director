package main

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/colinsurprenant/director/internal/event"
	"github.com/colinsurprenant/director/internal/hook"
	"github.com/colinsurprenant/director/internal/install"
	"github.com/colinsurprenant/director/internal/render"
)

// doctor answers the one question the silent-by-design hooks can't: will Director
// actually fire? The shims fail safe — if they can't resolve the binary they
// exit 0 and coordination just... doesn't happen, with no error anywhere. doctor
// walks the same resolution ladder the shims walk (DIRECTOR_BIN → director on
// PATH → the install symlink) plus the rest of the wiring, and turns that
// invisible dead state into a loud, checkable one.

type checkLevel int

const (
	levelOK checkLevel = iota
	levelWarn
	levelFail
)

func (l checkLevel) glyph() string {
	switch l {
	case levelOK:
		return "✓"
	case levelWarn:
		return "⚠"
	default:
		return "✗"
	}
}

type check struct {
	title  string
	level  checkLevel
	detail string
}

type doctorReport struct {
	checks  []check
	healthy bool // no fail-level checks
}

func (r doctorReport) hasDisabled() bool {
	for _, c := range r.checks {
		if c.title == disableCheckTitle {
			return true
		}
	}
	return false
}

// hooksFireDespiteFailures reports whether the report has a failing check, every
// failing check is one that leaves the hooks firing, and DIRECTOR_DISABLE is not
// switching them off. The checks that leave the hooks firing are the binaries
// check (an old binary that misreads schema-2 events) and the newer schema check
// (a log from a newer director). The closing line says "coordination will not
// fire" for any other failing check, so one such check among them keeps that
// sentence, and so does a report that carries the DIRECTOR_DISABLE warning: with
// every hook doing nothing, saying they fire would contradict it.
func (r doctorReport) hooksFireDespiteFailures() bool {
	if r.hasDisabled() {
		return false
	}
	failed := false
	for _, c := range r.checks {
		if c.level != levelFail {
			continue
		}
		if c.title != binariesCheckTitle && c.title != newerSchemaCheckTitle {
			return false
		}
		failed = true
	}
	return failed
}

func (r doctorReport) hasWarn() bool {
	for _, c := range r.checks {
		if c.level == levelWarn {
			return true
		}
	}
	return false
}

// doctorInputs is the resolved environment diagnose inspects. The paths and the
// PATH lookup are passed in (not read inside diagnose) so the whole assessment is
// unit-testable against temp dirs, with no dependency on the real ~/.claude
// layout or the ambient PATH.
type doctorInputs struct {
	directorBin             string                // effective DIRECTOR_BIN the shim will see ("" if unset)
	directorBinFromSettings bool                  // the value came from settings.json's env block, not the shell
	disableFromEnv          bool                  // DIRECTOR_DISABLE is truthy in the shell environment
	disableFromSettings     bool                  // DIRECTOR_DISABLE is pinned truthy in settings.json's env block
	lookDirector            func() (string, bool) // resolves `director` on PATH → (path, found)
	settingsPath            string                // ~/.claude/settings.json
	hooksDir                string                // where the shims live
	binPath                 string                // the install symlink tier (<hooks root>/bin/director)
	codexHooks              string                // ~/.codex/hooks.json
	codexRulesDir           string                // $CODEX_HOME/rules, else ~/.codex/rules: the user execpolicy dir Codex reads ("" skips the allow-rule check)
	codexExecpolicyCheck    execpolicyRunner      // stdout of `codex execpolicy check`, "" when unavailable; nil skips the allow-rule check
	opencodePlugin          string                // ~/.config/opencode/plugin/director.js
	opencodeVersion         func() string         // stdout of `opencode --version`, "" when unavailable; nil skips the OpenCode 2 shape check
	copilotHooks            string                // ~/.copilot/hooks/director.json
	antigravityHooks        string                // the Antigravity plugin's hooks.json ("" skips the Antigravity checks)
	antigravityStandard     string                // the hooks.json agy loads ("" skips the not-the-default-path warning)
	antigravityConfig       string                // ~/.gemini/config/config.json ("" reads as no file)
	antigravitySettings     string                // ~/.gemini/antigravity-cli/settings.json ("" skips the sandbox rule check)
	hub                     string                // the coordination hub root
	hubAllowWrite           string                // the hub form install grants in sandbox.filesystem.allowWrite

	// The inputs of the checks that look past the wiring (doctorchecks.go). An
	// empty path or a nil function skips the part of the check that needs it, so
	// a test states only what it exercises.
	settingsDirectorBin string                   // DIRECTOR_BIN pinned in settings.json's env block, whether or not the shell's value shadows it
	pathDirs            []string                 // the directories of PATH, in order
	workdir             string                   // doctor's working directory, which a relative PATH entry is resolved against ("" skips such entries)
	directorVersion     func(path string) string // stdout of `<path> version`, "" when it fails or times out; nil skips the binaries check
	commandsDir         string                   // ~/.claude/commands/director: the installed Claude Code commands
	codexSkillsDir      string                   // ~/.agents/skills: the installed Codex and Copilot skills
	opencodeCommandsDir string                   // ~/.config/opencode/command: the installed OpenCode commands
	now                 func() time.Time         // the wall clock; nil is time.Now

	// What a PATH entry that begins with a tilde expands to (resolvePathEntry).
	home     string                           // $HOME, used only when it is absolute
	userHome func(name string) (string, bool) // the home directory of the named user; nil expands no `~name` entry
}

const doctorUsage = `usage: director doctor
Checks that the install is wired and the hooks will fire, one line per check, each problem
with its remedy. Exits 1 when something is broken.
`

// runDoctor is the CLI wrapper: resolve the environment, diagnose, print, and
// return non-zero when the install is not healthy so it is usable in a script.
func runDoctor(args []string) int {
	fs := flag.NewFlagSet("doctor", flag.ContinueOnError)
	fs.Usage = func() { fmt.Fprint(fs.Output(), doctorUsage) }
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() != 0 {
		fmt.Fprint(os.Stderr, doctorUsage)
		return 2
	}

	// On native Windows the hooks are intentionally not wired (install refuses —
	// the shims are bash), so running the checks would report failures whose only
	// remedy, `director install`, also refuses: a dead-end loop. Report the real
	// state instead — CLI works, ambient layer needs WSL — and exit 0, since
	// nothing is broken; it's the platform limitation.
	if installGOOS == "windows" {
		fmt.Println("director doctor: native Windows is CLI-only — the hook shims are bash scripts, so the ambient layer (session-start injection, heartbeats, boundary nudges) is not wired here.")
		fmt.Println("  The manual verbs (emit, render, brief, show, search, resolve) work natively; run under WSL with the Linux binary for the full hook-driven layer.")
		fmt.Println("  Details: https://github.com/colinsurprenant/director/blob/main/docs/getting-started.md")
		return 0
	}

	in, err := doctorInputsFromEnv()
	if err != nil {
		fmt.Fprintf(os.Stderr, "doctor: %v\n", err)
		return 1
	}
	rep := diagnose(in)
	writeReport(os.Stdout, rep)
	if !rep.healthy {
		return 1
	}
	return 0
}

// doctorInputsFromEnv resolves the real install paths (honoring the DIRECTOR_*
// overrides) and the ambient PATH lookup.
func doctorInputsFromEnv() (doctorInputs, error) {
	settingsPath, err := install.DefaultSettingsPath()
	if err != nil {
		return doctorInputs{}, err
	}
	hooksDir, err := install.DefaultHooksDir()
	if err != nil {
		return doctorInputs{}, err
	}
	binPath, err := install.DefaultBinPath()
	if err != nil {
		return doctorInputs{}, err
	}
	codexHooks, err := install.DefaultCodexHooksPath()
	if err != nil {
		return doctorInputs{}, err
	}
	codexRulesDir, err := install.DefaultCodexRulesDir()
	if err != nil {
		return doctorInputs{}, err
	}
	opencodePlugin, err := install.DefaultOpenCodePluginPath()
	if err != nil {
		return doctorInputs{}, err
	}
	copilotHooks, err := install.DefaultCopilotHooksPath()
	if err != nil {
		return doctorInputs{}, err
	}
	antigravityHooks, err := install.DefaultAntigravityHooksPath()
	if err != nil {
		if os.Getenv("DIRECTOR_ANTIGRAVITY_HOOKS_PATH") != "" {
			return doctorInputs{}, err
		}
		// With no home directory there is no default to look at, which must not keep
		// doctor from the harnesses whose paths are set.
		antigravityHooks = ""
	}
	// These are under the home directory with no override. Without one they are
	// "", which skips what needs them.
	antigravityStandard, _ := install.StandardAntigravityHooksPath()
	antigravityConfig, _ := install.DefaultAntigravityConfigPath()
	antigravitySettings, _ := install.DefaultAntigravitySettingsPath()
	commandsDir, err := install.DefaultCommandsDir()
	if err != nil {
		return doctorInputs{}, err
	}
	codexSkillsDir, err := install.DefaultCodexSkillsDir()
	if err != nil {
		return doctorInputs{}, err
	}
	opencodeCommandsDir, err := install.DefaultOpenCodeCommandsDir()
	if err != nil {
		return doctorInputs{}, err
	}
	hub, err := hubRoot()
	if err != nil {
		return doctorInputs{}, err
	}
	// Resolve the DIRECTOR_BIN the shim will actually see. A value exported in the
	// current shell wins (a terminal-launched session inherits it), but the
	// DOCUMENTED way to pin it — for desktop-app launches that get a bare PATH — is
	// the "env" block in settings.json, which Claude Code injects into the hook and
	// the shim uses exclusively. Reading only the shell env would blind doctor to a
	// stale settings.json pin: it would fall through to PATH/symlink and report
	// healthy while the real hook no-ops on the dead pin.
	directorBin := os.Getenv("DIRECTOR_BIN")
	fromSettings := false
	if directorBin == "" {
		if pinned, ok := install.SettingsDirectorBin(settingsPath); ok {
			directorBin = pinned
			fromSettings = true
		}
	}
	// The binaries check wants the settings.json pin even when the shell's
	// DIRECTOR_BIN shadows it: both are candidates a session could run.
	settingsBin, _ := install.SettingsDirectorBin(settingsPath)
	workdir, _ := os.Getwd() // "" when it cannot be read: relative PATH entries are then skipped
	// DIRECTOR_DISABLE is read from both places like DIRECTOR_BIN, but disableCheck
	// reports the settings.json pin first: Claude Code injects that env into the
	// session, so a doctor run inside one sees the pin in its own environment too.
	disableFromEnv := hook.Disabled()
	disableFromSettings := false
	if pinned, ok := install.SettingsDirectorDisable(settingsPath); ok {
		disableFromSettings = hook.DisabledBy(pinned)
	}
	return doctorInputs{
		directorBin:             directorBin,
		directorBinFromSettings: fromSettings,
		disableFromEnv:          disableFromEnv,
		disableFromSettings:     disableFromSettings,
		lookDirector:            doctorLookDirector,
		settingsPath:            settingsPath,
		hooksDir:                hooksDir,
		binPath:                 binPath,
		codexHooks:              codexHooks,
		codexRulesDir:           codexRulesDir,
		codexExecpolicyCheck:    doctorCodexExecpolicy,
		opencodePlugin:          opencodePlugin,
		opencodeVersion:         doctorOpenCodeVersion,
		copilotHooks:            copilotHooks,
		antigravityHooks:        antigravityHooks,
		antigravityStandard:     antigravityStandard,
		antigravityConfig:       antigravityConfig,
		antigravitySettings:     antigravitySettings,
		hub:                     hub,
		hubAllowWrite:           install.HubAllowWriteValue(),
		settingsDirectorBin:     settingsBin,
		pathDirs:                doctorPathDirs(),
		workdir:                 workdir,
		home:                    os.Getenv("HOME"),
		userHome:                doctorUserHome,
		directorVersion:         doctorDirectorVersion,
		commandsDir:             commandsDir,
		codexSkillsDir:          codexSkillsDir,
		opencodeCommandsDir:     opencodeCommandsDir,
	}, nil
}

// diagnose assembles the health checks and the overall verdict. healthy is true
// when no check failed. Warnings don't sink it, though one of them (an active
// DIRECTOR_DISABLE) means hooks deliberately do nothing.
func diagnose(in doctorInputs) doctorReport {
	var r doctorReport
	r.checks = append(r.checks, binaryResolutionCheck(in))
	if c, on := disableCheck(in); on {
		r.checks = append(r.checks, c)
	}
	// Targets are assessed symmetrically: each installed agent gets its check,
	// and the Claude Code check — historically unconditional — is skipped only
	// when CC is genuinely absent (no managed entries AND no parse error, which
	// would hide a broken file) while another agent IS wired. A machine with no
	// target at all keeps the CC fail as its "run director install" guidance;
	// without this gate an OpenCode- or Codex-only install (documented as
	// standalone) would deterministically exit unhealthy. An OpenCode plugin path
	// that cannot be read still gets its row (opencodeShown) but is not wired, so it
	// does not stand in for the Claude Code check.
	codexCheck, codexPresent := codexHooksCheck(in)
	opencodeCheck, opencodeShown, opencodeWired := opencodeHooksCheck(in)
	copilotCheck, copilotPresent := copilotHooksCheck(in)
	antigravityCheck, antigravityShown, antigravityWired := antigravityHooksCheck(in)
	claudePresent := install.ManagedEntriesPresent(in.settingsPath, in.hooksDir)
	claudeAbsent := !claudePresent && install.SettingsParseError(in.settingsPath) == nil
	if !claudeAbsent || (!codexPresent && !opencodeWired && !copilotPresent && !antigravityWired) {
		r.checks = append(r.checks, claudeHooksCheck(in))
	}
	if codexPresent {
		r.checks = append(r.checks, codexCheck)
		if c, ok := codexRulesCheck(in); ok {
			r.checks = append(r.checks, c)
		}
	}
	if opencodeShown {
		r.checks = append(r.checks, opencodeCheck)
	}
	if copilotPresent {
		r.checks = append(r.checks, copilotCheck)
	}
	if antigravityShown {
		r.checks = append(r.checks, antigravityCheck)
	}
	if antigravityWired {
		if c, ok := antigravitySandboxCheck(in); ok {
			r.checks = append(r.checks, c)
		}
	}
	// The sandbox grant is a Claude Code setting, so it is only assessable where a
	// CC install actually exists: on an absent or malformed settings.json the
	// claude check above already carries the remedy, and a second warning about
	// the same file would just double-report it.
	if claudePresent {
		r.checks = append(r.checks, sandboxWriteCheck(in))
	}
	// The checks that read the hub's logs, the installed copies and the hook
	// health log (doctorchecks.go).
	r.checks = append(r.checks, deepChecks(in)...)
	r.checks = append(r.checks, hubCheck(in.hub))

	r.healthy = true
	for _, c := range r.checks {
		if c.level == levelFail {
			r.healthy = false
		}
	}
	return r
}

// binaryResolutionCheck walks the exact ladder the shims walk. This is the
// headline check: a miss here is precisely the silent-no-op doctor exists to
// surface.
func binaryResolutionCheck(in doctorInputs) check {
	// DIRECTOR_BIN, when set, is authoritative — the shims use it and nothing
	// else, so a stale value is worse than an unset one: it disables the fallback
	// tiers and coordination silently dies.
	if in.directorBin != "" {
		source := "the shell environment"
		if in.directorBinFromSettings {
			source = "settings.json env"
		}
		if binResolves(in.directorBin) {
			return check{"binary", levelOK, fmt.Sprintf("hooks use DIRECTOR_BIN=%s (from %s; it overrides the PATH and symlink tiers)", in.directorBin, source)}
		}
		return check{"binary", levelFail, fmt.Sprintf(
			"DIRECTOR_BIN=%s (from %s) is set but not executable — the shims use it and nothing else, so coordination silently no-ops. Unset it, or point it at a real director binary.", in.directorBin, source)}
	}

	// No DIRECTOR_BIN: the shim tries `director` on PATH FIRST, then falls back to
	// the install symlink. Mirror that order in what we report. The verdict:
	// resolvable everywhere (PATH covers a terminal, the symlink covers desktop-app
	// launches with their bare PATH) → OK; PATH-only, no symlink → WARN (a terminal
	// works but Dock/Launchpad launches miss it); symlink-only → OK (the shim falls
	// through to it in every launch context); neither → FAIL.
	pathBin, onPath := in.lookDirector()
	symOK := isExecutable(in.binPath)
	switch {
	case onPath && symOK:
		return check{"binary", levelOK, fmt.Sprintf(
			"director resolves on your PATH (%s), and the install symlink %s backs desktop-app (Dock/Launchpad) launches — both launch contexts covered", pathBin, in.binPath)}
	case onPath:
		return check{"binary", levelWarn, fmt.Sprintf(
			"director is on your PATH (%s) but the install symlink %s is missing or broken — desktop-app launches get a bare PATH and may not find it. Re-run `director install` to drop the symlink.", pathBin, in.binPath)}
	case symOK:
		return check{"binary", levelOK, fmt.Sprintf(
			"director is not on your PATH; the hooks resolve it via the install symlink %s — works from a terminal and from desktop-app (Dock/Launchpad) launches", in.binPath)}
	default:
		return check{"binary", levelFail, fmt.Sprintf(
			"director is not on your PATH and the install symlink %s is missing or broken — the hooks will silently no-op. Re-run `director install` (or put director on your PATH).", in.binPath)}
	}
}

// disableCheckTitle names the check disableCheck emits; writeReport keys its
// closing line on it.
const disableCheckTitle = "hooks disabled"

// disableCheck surfaces an active DIRECTOR_DISABLE. The switch is right for a
// sandbox or CI clone and for a dispatched agent, but it turns every hook into a
// silent no-op, which is the "installed and nothing happens" state doctor exists
// to explain. Warning-grade: nothing is broken, it is just rarely what a
// developer's own machine wants. Nothing is reported (false) when the switch is
// off, matching how doctor treats other optional config. The settings.json pin is
// checked first and gets sharper wording: it is invisible from the shell and
// silences every Claude Code session. Inside a Claude Code session the pin also
// appears in doctor's own environment, so reporting the shell too would blame an
// export that does not exist.
func disableCheck(in doctorInputs) (check, bool) {
	const effect = "every hook no-ops (no digest injection, no emit guard, no fleet rows)"
	switch {
	case in.disableFromSettings:
		return check{disableCheckTitle, levelWarn, fmt.Sprintf(
			"DIRECTOR_DISABLE is pinned in the \"env\" block of %s: %s in every Claude Code session. Remove it from that env block unless this machine is meant to run without Director.", in.settingsPath, effect)}, true
	case in.disableFromEnv:
		return check{disableCheckTitle, levelWarn, fmt.Sprintf(
			"DIRECTOR_DISABLE is set in the shell environment: %s. Unset it unless this shell is a sandbox or CI one.", effect)}, true
	}
	return check{}, false
}

// claudeHooksCheck verifies the Claude Code side is wired: the FULL set of
// entries is in settings.json AND the shims those entries point at actually exist.
func claudeHooksCheck(in doctorInputs) check {
	if !install.ManagedEntriesPresent(in.settingsPath, in.hooksDir) {
		// ManagedEntriesPresent collapses a read/parse failure to the same false as
		// "no managed entries", but the remedies differ: a malformed settings.json
		// needs fixing (install would refuse to overwrite it), not a re-run. Split
		// the two so the message points at the real fix.
		if err := install.SettingsParseError(in.settingsPath); err != nil {
			return check{"claude code hooks", levelFail, fmt.Sprintf(
				"%s is unreadable or not valid JSON (%v) — fix the file, then re-run `director install`.", in.settingsPath, err)}
		}
		return check{"claude code hooks", levelFail, fmt.Sprintf("no Director hooks in %s — run `director install`.", in.settingsPath)}
	}
	// Present is not complete: a binary upgrade adds hook events an older install
	// never wrote, and the entries already there keep ManagedEntriesPresent true
	// while the new hook silently never fires.
	if missing := install.MissingManagedEvents(in.settingsPath, in.hooksDir); len(missing) > 0 {
		return check{"claude code hooks", levelFail, fmt.Sprintf(
			"%s carries Director hooks but is missing a managed entry for %s — a Director upgrade adds hook events an older install never wrote, and a missing one silently never fires. Re-run `director install`.",
			in.settingsPath, strings.Join(missing, ", "))}
	}
	if missing := missingShims(in.hooksDir, install.ClaudeShims()); len(missing) > 0 {
		return check{"claude code hooks", levelFail, fmt.Sprintf(
			"settings.json references Director hooks, but shims are missing from %s (%s) — re-run `director install`.", in.hooksDir, strings.Join(missing, ", "))}
	}
	// Wired but untagged: Claude Code sometimes rewrites settings.json without
	// unknown fields, taking `"_managedBy":"director"` with it. The hooks still
	// fire (the shim path is what CC runs) and install/uninstall still recognize
	// them by that path, so this is a warning, not a failure — but it is worth
	// surfacing, because a re-install is what puts the tag back.
	if untagged := install.UntaggedManagedEntries(in.settingsPath, in.hooksDir); len(untagged) > 0 {
		return check{"claude code hooks", levelWarn, fmt.Sprintf(
			"Director hooks in %s have lost their \"_managedBy\" tag (%s) — Claude Code rewrites settings.json without unknown fields. They still fire, and Director still recognizes them by their shim path; re-run `director install` to re-tag them.",
			in.settingsPath, strings.Join(untagged, ", "))}
	}
	return check{"claude code hooks", levelOK, fmt.Sprintf("wired in %s; shims present in %s", in.settingsPath, in.hooksDir)}
}

// sandboxWriteCheck verifies the hub is listed in settings.json's
// sandbox.filesystem.allowWrite. A sandboxed Claude Code session may write only
// its cwd and session tmp by default, so without the grant the first coordination
// write into the hub stops on a permission prompt — and from a hook, a blocked
// write reads as Director quietly doing nothing. Warning-grade: an unsandboxed
// session is unaffected, and the remedy is one re-install.
func sandboxWriteCheck(in doctorInputs) check {
	if install.SettingsAllowsHubWrite(in.settingsPath, in.hubAllowWrite) {
		return check{"sandbox write access", levelOK, fmt.Sprintf(
			"%s grants write access to the hub (%s)", in.settingsPath, in.hubAllowWrite)}
	}
	return check{"sandbox write access", levelWarn, fmt.Sprintf(
		"%s does not list the hub (%s) in sandbox.filesystem.allowWrite — in a sandboxed session, coordination writes will hit a permission prompt. Re-run `director install`.",
		in.settingsPath, in.hubAllowWrite)}
}

// antigravitySandboxTitle names the check antigravitySandboxCheck emits.
const antigravitySandboxTitle = "antigravity sandbox access"

// antigravitySandboxCheck is sandboxWriteCheck for Antigravity, whose terminal
// sandbox hides the hub from reads too: a `director` command an agent runs in it
// fails, while the hooks, which run outside it, make the install look whole. Auto
// mode turns the sandbox on, and `--mode auto` or `--sandbox` does so for one
// session, so the row does not depend on the mode that is set. The remedy is the
// user's to apply: install writes nothing into agy's own settings, and the rule also
// covers agy's file tools. A relative hub has no path a rule could name, so it gets
// no row.
func antigravitySandboxCheck(in doctorInputs) (check, bool) {
	if in.antigravitySettings == "" || !filepath.IsAbs(in.hub) {
		return check{}, false
	}
	const auto = "Auto mode turns the sandbox on; the hooks run outside it."
	const cost = "agy's file tools may then edit the hub without asking too"
	rule := install.AntigravityHubRule(in.hub)
	allowed, denies, err := install.AntigravityHubAccess(in.antigravitySettings, in.hub)
	switch {
	case err != nil:
		return check{antigravitySandboxTitle, levelWarn, fmt.Sprintf(
			"cannot read %s (%v), so whether it opens the hub (%s) to agy's terminal sandbox is unknown. %s Repair that file first, then make sure permissions.allow in it holds %q; %s. Ignore this if your sessions never use the sandbox.",
			in.antigravitySettings, err, in.hub, auto, rule, cost)}, true
	case len(denies) > 0:
		quoted := make([]string, len(denies))
		for i, d := range denies {
			quoted[i] = strconv.Quote(d)
		}
		return check{antigravitySandboxTitle, levelWarn, fmt.Sprintf(
			"permissions.deny of %s closes the hub (%s), or a part of it, to agy's terminal sandbox with %s, whatever permissions.allow says, so a `director` command an agent runs in it can fail. %s Narrow or remove each, minding what else it protects, and make sure permissions.allow holds %q; %s. Ignore this if your sessions never use the sandbox.",
			in.antigravitySettings, in.hub, strings.Join(quoted, " and "), auto, rule, cost)}, true
	case !allowed:
		return check{antigravitySandboxTitle, levelWarn, fmt.Sprintf(
			"%s has no rule that opens the hub (%s) to agy's terminal sandbox, so a `director` command an agent runs in it fails. %s Add %q to permissions.allow in that file; %s. Ignore this if the rule is in another scope of agy's /permissions, if the hub is inside the folder you open agy in, or if your sessions never use the sandbox.",
			in.antigravitySettings, in.hub, auto, rule, cost)}, true
	}
	return check{antigravitySandboxTitle, levelOK, fmt.Sprintf(
		"%s opens the hub (%s) to agy's terminal sandbox", in.antigravitySettings, in.hub)}, true
}

// codexHooksCheck reports the Codex side only when a Codex install is present, so
// it never nags a Claude-Code-only user. The bool is false when there is nothing
// to report.
func codexHooksCheck(in doctorInputs) (check, bool) {
	if !install.ManagedEntriesPresent(in.codexHooks, in.hooksDir) {
		return check{}, false
	}
	if missing := install.CodexMissingEvents(in.codexHooks, in.hooksDir); len(missing) > 0 {
		return check{"codex hooks", levelFail, fmt.Sprintf(
			"%s carries Director hooks but not the entry `director install --codex` writes for %s, so that hook may never fire. Re-run that command. If a Director command is still there under another matcher, delete it first, or the hook runs twice.",
			in.codexHooks, strings.Join(missing, ", "))}, true
	}
	if missing := missingShims(in.hooksDir, install.CodexShims()); len(missing) > 0 {
		return check{"codex hooks", levelFail, fmt.Sprintf(
			"%s references Director hooks, but shims are missing from %s (%s) — re-run `director install --codex`.", in.codexHooks, in.hooksDir, strings.Join(missing, ", "))}, true
	}
	return check{"codex hooks", levelOK, fmt.Sprintf("wired in %s", in.codexHooks)}, true
}

// copilotHooksCheck reports the Copilot side only when its managed hooks file
// holds at least one Director command, so it never nags a user on another agent.
// Copilot loads every file in its hooks dir with no registration and no trust
// ceremony (verified live on copilot 1.0.80), so unlike Codex there is no state
// where the file exists but the agent ignores it — which makes the FILE's own
// completeness the whole question, in five parts:
//
//   - missing events: a file written by an older binary (or hand-trimmed) still
//     reads present while the absent hook silently never fires — the Copilot
//     analog of MissingManagedEvents on the Claude Code side.
//   - missing tag: the one that most needs catching, because it is the quietest
//     to live with. A command that lost its DIRECTOR_HOOK_AGENT=copilot prefix
//     still runs, but the hook then resolves flavor "claude" and answers in CC's
//     hookSpecificOutput envelope, which Copilot ignores wholesale: ground-truth
//     injection dies with no error on any surface. Hence levelFail here, where
//     the CC untagged case is only a warning.
//   - missing shims: the commands name shims that are not on disk.
//   - foreign commands: someone else's command shares our file. Nothing of ours
//     stops working, so this is a warning — but install/uninstall refuse a file
//     they do not fully own, and this is the check that explains that refusal.
//   - document drift (an unexpected schema version, or a top-level field
//     Director never writes): same warning shape, same reason. The file still
//     fires; the two verbs refuse a document shape they cannot vouch for.
//
// The bool is false when there is nothing to report.
func copilotHooksCheck(in doctorInputs) (check, bool) {
	if !install.CopilotHooksFilePresent(in.copilotHooks) {
		return check{}, false
	}
	if missing := install.CopilotMissingEvents(in.copilotHooks); len(missing) > 0 {
		return check{"copilot hooks", levelFail, fmt.Sprintf(
			"%s carries Director hooks but has no command for %s — a Director upgrade adds hook events an older install never wrote, and a missing one silently never fires. Re-run `director install --copilot`.",
			in.copilotHooks, strings.Join(missing, ", "))}, true
	}
	if untagged := install.CopilotUntaggedEvents(in.copilotHooks); len(untagged) > 0 {
		return check{"copilot hooks", levelFail, fmt.Sprintf(
			"Director hooks in %s have lost their DIRECTOR_HOOK_AGENT=copilot prefix (%s) — they still run, but without it Director answers in Claude Code's output shape, which Copilot ignores: ground-truth injection silently stops reaching the session. Re-run `director install --copilot`.",
			in.copilotHooks, strings.Join(untagged, ", "))}, true
	}
	if missing := missingShims(in.hooksDir, install.CopilotShims()); len(missing) > 0 {
		return check{"copilot hooks", levelFail, fmt.Sprintf(
			"%s references Director hooks, but shims are missing from %s (%s) — re-run `director install --copilot`.", in.copilotHooks, in.hooksDir, strings.Join(missing, ", "))}, true
	}
	if foreign := install.CopilotForeignEvents(in.copilotHooks); len(foreign) > 0 {
		return check{"copilot hooks", levelWarn, fmt.Sprintf(
			"wired in %s, but it also carries commands Director does not own (under %s) — coordination fires normally; `director install --copilot` and `uninstall --copilot` refuse a file they do not fully own, so move those to another *.json in the same directory (Copilot loads them all) to restore both verbs.",
			in.copilotHooks, strings.Join(foreign, ", "))}, true
	}
	// Same shape, same reason as the foreign-command state: the hooks fire, so
	// nothing is broken, but both verbs refuse a document they cannot vouch for,
	// and meeting that refusal with a ✓ from doctor is the contradiction worth a
	// line.
	if drift := copilotDocumentDrift(in.copilotHooks); drift != "" {
		return check{"copilot hooks", levelWarn, fmt.Sprintf(
			"wired in %s and firing, but %s — `director install --copilot` and `uninstall --copilot` refuse a document shape they cannot vouch for, since rewriting it whole would drop what Director does not model. Upgrade Director if Copilot's hooks format has moved on; the hooks keep working meanwhile.",
			in.copilotHooks, drift)}, true
	}
	return check{"copilot hooks", levelOK, fmt.Sprintf("wired in %s", in.copilotHooks)}, true
}

// copilotDocumentDrift describes how a live hooks file departs from the document
// shape Director writes, or "" when it does not. Both states fold into one row
// because they have one cause (the format moved, or something else edited the
// file) and one remedy, and because a user reading two nearly identical warnings
// learns nothing from the second. The order matches the refusal's own precedence
// (see copilotRefusalReason): the declared version outranks an unknown key,
// since a document announcing another version most likely carries that key
// BECAUSE its schema defines it.
func copilotDocumentDrift(path string) string {
	if found, mismatch := install.CopilotVersionMismatch(path); mismatch {
		if found == "" {
			return "it carries no numeric \"version\" field"
		}
		return "it declares \"version\": " + found + " rather than the one Director writes"
	}
	if foreign := install.CopilotForeignRootFields(path); len(foreign) > 0 {
		return "it carries top-level field(s) Director never writes (" + strings.Join(foreign, ", ") + ")"
	}
	return ""
}

const antigravityCheckTitle = "antigravity hooks"

// antigravityHooksCheck reports the Antigravity side. It returns the row,
// whether to show it, and whether Antigravity counts as wired; the first of
// these two that fits decides:
//
//   - it is our install: hooks.json holds any Director command, or it cannot be
//     read and plugin.json is ours. The row fails unless each of the three events
//     carries its own shim in the shape agy needs, plugin.json names the plugin,
//     and the shims are there.
//   - it is not wired: plugin.json is ours beside a hooks.json with no Director
//     command, or one of the two cannot be read and neither proves anything. The
//     row warns, and like an unreadable OpenCode plugin it does not stand in for
//     the Claude Code check.
//
// Anything else has no row: somebody else's plugin of the same name, and our
// plugin.json with no hooks.json beside it, which is what uninstall leaves in a
// folder that holds files of the user's.
// The row says "wired", never "running": an organization's policy can block
// plugins, and doctor cannot see that.
func antigravityHooksCheck(in doctorInputs) (c check, show, wired bool) {
	if in.antigravityHooks == "" {
		return check{}, false, false
	}
	if filepath.Base(in.antigravityHooks) != "hooks.json" {
		return check{antigravityCheckTitle, levelWarn, fmt.Sprintf("DIRECTOR_ANTIGRAVITY_HOOKS_PATH is %s, and agy reads no file but hooks.json in a plugin, so nothing there can be wired: correct the variable or unset it.", in.antigravityHooks)}, true, false
	}
	p := install.InspectAntigravity(in.antigravityHooks, in.hooksDir)
	remedy := "run `director install --antigravity`"
	if first := p.MoveFirst(in.antigravityHooks); first != "" {
		remedy = first + ", then " + remedy
	}
	folder := filepath.Dir(in.antigravityHooks)
	// Said wherever the remedy leaves the folder in its place: install refuses it
	// over what stands where a skill goes.
	blocked := ""
	if err := install.CheckAntigravitySkillPaths(folder); err != nil {
		blocked = fmt.Sprintf("%v, because install and uninstall refuse the folder over it", err)
	}
	// What keeps agy from running the plugin however good its files are. It is said
	// on every row about the files, since the remedy alone would not cure it.
	idle := install.AntigravitySwitchWarnings(in.antigravityHooks, in.antigravityConfig)
	if in.antigravityStandard != "" && filepath.Clean(in.antigravityHooks) != in.antigravityStandard {
		idle = append(idle, antigravityPathNotice(in.antigravityHooks))
	}

	if !p.Wired && !(p.HooksErr != nil && p.ManifestOurs) {
		var why string
		switch {
		case p.ManifestOurs && p.HooksPresent:
			why = fmt.Sprintf("%s is Director's, but %s holds no Director command, so Antigravity is not wired", p.ManifestPath, in.antigravityHooks)
		case p.HooksErr != nil || p.ManifestErr != nil:
			var unread []string
			if p.HooksErr != nil {
				unread = append(unread, fmt.Sprintf("cannot read %s (%v)", in.antigravityHooks, p.HooksErr))
			}
			if p.ManifestErr != nil {
				unread = append(unread, fmt.Sprintf("cannot read %s (%v)", p.ManifestPath, p.ManifestErr))
			}
			why = strings.Join(unread, "; ") + ": Director cannot tell whether its Antigravity plugin is installed there"
		default:
			return check{}, false, false
		}
		if blocked != "" && p.ManifestOurs {
			idle = append([]string{blocked}, idle...)
		}
		detail := why + "; " + remedy + "."
		if len(idle) > 0 {
			detail += " Also: " + strings.Join(idle, "; ") + "."
		}
		return check{antigravityCheckTitle, levelWarn, detail}, true, false
	}

	var failures, warnings []string
	switch {
	case p.HooksErr != nil:
		failures = append(failures, fmt.Sprintf("cannot read %s (%v)", in.antigravityHooks, p.HooksErr))
	case len(p.Unwired) > 0:
		failures = append(failures, fmt.Sprintf("%s does not carry Director's command for %s (each event needs its own shim under %s, with the DIRECTOR_HOOK_AGENT=antigravity prefix, in the shape agy reads)",
			in.antigravityHooks, strings.Join(p.Unwired, ", "), in.hooksDir))
	}
	switch {
	case !p.ManifestPresent:
		failures = append(failures, fmt.Sprintf("%s is missing, and agy does not load the plugin without it", p.ManifestPath))
	case p.ManifestErr != nil:
		failures = append(failures, fmt.Sprintf("cannot read %s (%v)", p.ManifestPath, p.ManifestErr))
	case !p.ManifestNamed:
		failures = append(failures, fmt.Sprintf("%s does not name the plugin \"director\"", p.ManifestPath))
	}
	if missing := missingShims(in.hooksDir, install.AntigravityShims()); len(missing) > 0 {
		failures = append(failures, fmt.Sprintf("shims are missing from %s (%s)", in.hooksDir, strings.Join(missing, ", ")))
	}

	// Content that is not ours does not stop the hooks, but both verbs refuse the
	// folder over it, and a ✓ would leave that refusal unexplained.
	if p.HooksRefusal != "" && p.HooksErr == nil {
		warnings = append(warnings, fmt.Sprintf("%s %s, so install and uninstall refuse the folder: %s", in.antigravityHooks, p.HooksRefusal, p.MoveFirst(in.antigravityHooks)))
	}
	if p.ManifestRefusal != "" && p.ManifestErr == nil {
		warnings = append(warnings, fmt.Sprintf("%s %s, so install and uninstall refuse the folder: %s", p.ManifestPath, p.ManifestRefusal, p.MoveFirst(in.antigravityHooks)))
	}
	skillsDir := filepath.Join(folder, "skills")
	if blocked != "" {
		warnings = append(warnings, blocked)
	} else if files, err := install.AntigravitySkillFiles(skillsDir); err != nil {
		warnings = append(warnings, fmt.Sprintf("cannot render the skills this binary installs: %v", err))
	} else {
		var missing []string
		for _, f := range files {
			// A skill that is there but stale is the copies check's.
			if _, err := os.Stat(f.Path); err != nil && event.PathTrulyAbsent(f.Path, err) {
				missing = append(missing, filepath.Base(filepath.Dir(f.Path)))
			}
		}
		if len(missing) > 0 {
			warnings = append(warnings, fmt.Sprintf("skills are missing from %s (%s); %s to restore them", skillsDir, strings.Join(missing, ", "), remedy))
		}
	}
	warnings = append(warnings, idle...)

	switch {
	case len(failures) > 0:
		detail := strings.Join(failures, "; ") + "; " + remedy + "."
		if len(warnings) > 0 {
			detail += " Also: " + strings.Join(warnings, "; ") + "."
		}
		return check{antigravityCheckTitle, levelFail, detail}, true, true
	case len(warnings) > 0:
		return check{antigravityCheckTitle, levelWarn, fmt.Sprintf("wired in %s, but %s.", in.antigravityHooks, strings.Join(warnings, "; "))}, true, true
	}
	return check{antigravityCheckTitle, levelOK, fmt.Sprintf("wired in %s", in.antigravityHooks)}, true, true
}

// opencodeHooksCheck reports the OpenCode side only when its managed plugin is
// present, so it never nags a user on another agent. Presence alone is NOT the
// whole check: the plugin resolves the director binary itself (process env →
// PATH → the fallback path BAKED into it at install time), and its ladder
// deliberately differs from the shims' in two ways doctor must model — a
// DIRECTOR_BIN pinned in settings.json "env" is injected by Claude Code into
// hook processes but never reaches the OpenCode server, and the baked
// fallback is absolute, so a DIRECTOR_HOOKS_DIR move leaves the plugin
// probing the OLD path while binaryResolutionCheck happily verifies the new
// one. Without this, a settings-pinned machine with a dead PATH/symlink reads
// all-healthy while OpenCode coordination is silently dead.
//
// The plugin's SHAPE is checked first, because nothing downstream matters when
// the host refuses to load it: see opencodePluginShapeFailure.
//
// It returns the row, whether to show it, and whether OpenCode counts as wired.
// The two differ for a plugin path that exists and cannot be read: its row is
// always shown, but the plugin is not known to be wired, so it must not stand in
// for the Claude Code check (diagnose).
func opencodeHooksCheck(in doctorInputs) (c check, show, wired bool) {
	// One bounded read of a regular file serves the presence test and the text the
	// checks below look at: nothing is read twice, and a file that is not a regular
	// file is refused before it is opened (a FIFO there must not hang doctor).
	data, present, perr := install.ReadOpenCodePlugin(in.opencodePlugin)
	if perr != nil {
		// A plugin file that exists and cannot be read must not vanish from the
		// report: whether it is Director's, and whether OpenCode can load it, is
		// unknown. Re-installing cannot repair it, so the remedy is to clear the path
		// first.
		return check{"opencode hooks", levelWarn, fmt.Sprintf(
			"cannot read %s (%v): Director cannot tell whether its OpenCode plugin is installed there or whether OpenCode can load it; remove or repair that path, then run director install --opencode again", in.opencodePlugin, perr)}, true, false
	}
	if !present {
		return check{}, false, false
	}
	if msg := opencodePluginShapeFailure(in, data); msg != "" {
		return check{"opencode hooks", levelFail, msg}, true, true
	}
	baked := false
	if lit, err := json.Marshal(in.binPath); err == nil {
		baked = bytes.Contains(data, lit)
	}
	envBin := in.directorBin != "" && !in.directorBinFromSettings
	_, pathHit := in.lookDirector()
	// Same executability bar as the main ladder: a present-but-non-executable
	// fallback dies with EACCES in the plugin's spawn, and it is the LAST
	// candidate — nothing behind it to degrade to.
	symlinkOK := isExecutable(in.binPath)
	switch {
	case envBin || pathHit || (baked && symlinkOK):
		return check{"opencode hooks", levelOK, fmt.Sprintf("plugin present at %s", in.opencodePlugin)}, true, true
	case !baked:
		return check{"opencode hooks", levelFail, fmt.Sprintf(
			"plugin at %s bakes a fallback path that is not the current %s (hooks dir moved, or the file is untemplated) — re-run `director install --opencode`.", in.opencodePlugin, in.binPath)}, true, true
	default:
		return check{"opencode hooks", levelFail, fmt.Sprintf(
			"plugin present at %s but its binary ladder resolves nothing: no DIRECTOR_BIN in the environment (a settings.json env pin does NOT reach the OpenCode server), `director` not on PATH, and the fallback %s is missing — re-run `director install --opencode`.", in.opencodePlugin, in.binPath)}, true, true
	}
}

// opencodeVersionLine matches a line that is ENTIRELY an OpenCode version:
// OpenCode 1 prints a bare semver, OpenCode 2 prints "opencode v2.1.0". Anchoring
// the whole line (not searching for a semver anywhere) keeps wrapper and error
// output from being misread: `node v22.0.0` ahead of the real line, or "requires
// runtime >=20.0.0", carry versions that are not OpenCode's. A pre-release or
// build suffix is allowed so a beta still reads as its major.
var opencodeVersionLine = regexp.MustCompile(`(?i)^(?:opencode\s+)?v?(\d+)\.(\d+)\.(\d+)(?:[-+][0-9a-z.+-]*)?$`)

// parseOpenCodeVersion extracts the version and its major from `opencode
// --version` output: the first line that is entirely a version wins. ok is false
// when no line is, which callers treat as "cannot tell" rather than as a failure.
func parseOpenCodeVersion(out string) (version string, major int, ok bool) {
	for _, line := range strings.Split(out, "\n") {
		m := opencodeVersionLine.FindStringSubmatch(strings.TrimSpace(line))
		if m == nil {
			continue
		}
		major, err := strconv.Atoi(m[1])
		if err != nil {
			return "", 0, false
		}
		return m[1] + "." + m[2] + "." + m[3], major, true
	}
	return "", 0, false
}

// opencodeDefaultExport matches a default export at the start of a line, the form
// OpenCode 2 loads. The bare phrase is not enough: it also appears in comments
// and string literals, and the baked install path is embedded in the file. The
// plugin is Director's own managed file and the dual-shape plugin that fixes #89
// declares `export default {`, so `export { x as default }` is deliberately not
// accepted: a form Director never writes is not evidence the plugin loads. A test
// holds the embedded plugin to this pattern, so the two cannot drift apart.
var opencodeDefaultExport = regexp.MustCompile(`(?m)^export\s+default\b`)

// opencodeVersionTimeout bounds the `opencode --version` probe. doctor is off the
// hot path, but a wedged binary must not hang it; a var so a test can shorten it.
var opencodeVersionTimeout = 3 * time.Second

// runOpenCodeVersion returns stdout of `opencode --version`, or "" when opencode
// is not on PATH, the call fails, or it outlives the timeout. WaitDelay makes the
// timeout hold even when a child keeps the stdout pipe open past the kill.
func runOpenCodeVersion() string {
	path, err := exec.LookPath("opencode")
	if err != nil {
		return ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), opencodeVersionTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, "--version")
	cmd.WaitDelay = time.Second
	var stdout bytes.Buffer
	cmd.Stdout = &stdout
	if err := cmd.Run(); err != nil {
		return ""
	}
	return stdout.String()
}

// opencodePluginShapeFailure returns the failure text when the installed OpenCode
// is major 2 or newer and Director's managed plugin lacks the default-export shape
// it requires, and "" otherwise. OpenCode 2 refuses a plugin without
// `export default { id, setup }`, so a v1-shaped plugin (what Director installed
// before the dual-shape one) never loads there and Director silently does nothing
// while every other check reads healthy (#89). The check is the managed file's own
// text (a default export at the start of a line, opencodeDefaultExport), not a
// version pin on Director: the plugin this binary embeds carries that export, so a
// re-install is the fix and the check passes once it has run.
// Any inability to tell (no probe, opencode missing or unparsable) skips the check:
// it adds failures only on positive evidence.
func opencodePluginShapeFailure(in doctorInputs, plugin []byte) string {
	if in.opencodeVersion == nil {
		return ""
	}
	version, major, ok := parseOpenCodeVersion(in.opencodeVersion())
	if !ok || major < 2 || opencodeDefaultExport.Match(plugin) {
		return ""
	}
	return fmt.Sprintf(
		"OpenCode %s cannot load Director's plugin at %s: OpenCode 2 requires a default-export plugin (`export default { id, setup }`) and this one is the v1 shape, so Director does not fire in OpenCode sessions (#89). OpenCode 1 still works; re-run `director install --opencode` to replace it with the plugin that loads on both OpenCode 1 and 2.",
		version, in.opencodePlugin)
}

// hubCheck confirms coordination state can actually be written. A not-yet-created
// hub is fine (it is made on first write) — but only if the nearest existing
// ancestor is writable, else the first write's MkdirAll fails and coordination is
// dead while doctor would otherwise call it healthy. An existing-but-unwritable
// hub is fatal, and so is a hub that is itself a dangling symlink (Stat follows
// it to not-exist, but MkdirAll cannot create through it).
func hubCheck(hub string) check {
	fi, err := os.Stat(hub)
	if os.IsNotExist(err) {
		anc, ancErr := nearestExistingAncestor(hub)
		if ancErr != nil {
			// anc is the path the error is about: the one to remove or repair.
			return check{"hub", levelFail, fmt.Sprintf(
				"%s cannot be created — %v; the first coordination write (MkdirAll) will fail; remove or repair %s", hub, ancErr, anc)}
		}
		if !dirWritable(anc) {
			return check{"hub", levelFail, fmt.Sprintf(
				"%s does not exist and its nearest existing ancestor %s is not writable — the first coordination write (MkdirAll) will fail.", hub, anc)}
		}
		return check{"hub", levelOK, fmt.Sprintf("%s does not exist yet — it is created on first write", hub)}
	}
	if err != nil {
		return check{"hub", levelFail, fmt.Sprintf("cannot access hub %s: %v", hub, err)}
	}
	if !fi.IsDir() {
		return check{"hub", levelFail, fmt.Sprintf("hub %s exists but is not a directory", hub)}
	}
	if !dirWritable(hub) {
		return check{"hub", levelFail, fmt.Sprintf("hub %s is not writable — coordination state cannot be recorded", hub)}
	}
	return check{"hub", levelOK, fmt.Sprintf("%s is present and writable", hub)}
}

// writeReport prints one line per check and a closing verdict. A detail can hold a
// folder name of the hub, a path or a mute reason, so it is flattened here, once,
// and no check can forge the line of another.
func writeReport(w io.Writer, rep doctorReport) {
	for _, c := range rep.checks {
		fmt.Fprintf(w, "%s %s: %s\n", c.level.glyph(), c.title, render.NoControl(c.detail))
	}
	fmt.Fprintln(w)
	switch {
	case !rep.healthy && rep.hooksFireDespiteFailures():
		fmt.Fprintln(w, "✗ Director is NOT healthy: the hooks fire, but fix the ✗ items above.")
	case !rep.healthy:
		fmt.Fprintln(w, "✗ Director is NOT healthy: coordination will not fire. Fix the ✗ items above.")
	case rep.hasDisabled():
		fmt.Fprintln(w, "⚠ Director is installed, but DIRECTOR_DISABLE switches hooks off; see the ⚠ items above.")
	case rep.hasWarn():
		fmt.Fprintln(w, "⚠ Director works, with caveats — see the ⚠ items above.")
	default:
		fmt.Fprintln(w, "✓ Director is healthy: the hooks will fire and coordination is live.")
	}
	fmt.Fprintln(w, "  (For a repo's coordination state, run `director brief`.)")
}

// binResolves models how the shims resolve DIRECTOR_BIN (`[ -x "$bin" ] ||
// command -v "$bin"`): a value with a path separator must be an executable file;
// a bare name must be on PATH. It deliberately does NOT replicate the shims'
// cwd-relative `-x` for a bare name — that resolves against the HOOK's working
// directory (Claude Code's, the project dir), which doctor, run from a different
// cwd, cannot know; matching it here would probe the wrong directory and could
// report healthy when the hook is dead. Depending on a cwd-relative binary for a
// hook is unsupportable anyway (it breaks under every other cwd), and Go's
// exec.LookPath excludes cwd for exactly that footgun. PATH is the portable,
// cwd-independent contract.
func binResolves(v string) bool {
	if strings.ContainsRune(v, filepath.Separator) || strings.Contains(v, "/") {
		return isExecutable(v)
	}
	_, err := exec.LookPath(v)
	return err == nil
}

// isExecutable reports whether path is a regular (or symlinked-to) executable
// file. os.Stat follows symlinks, matching the shims' `-x` test against the
// install symlink.
func isExecutable(path string) bool {
	if path == "" {
		return false
	}
	fi, err := os.Stat(path)
	return err == nil && fi.Mode().IsRegular() && fi.Mode()&0o111 != 0
}

// missingShims returns which of expected (a target's own shim set, from install)
// are absent or non-executable in hooksDir. The set is per-target on purpose: the
// hooks dir is shared, so it holds every embedded shim, but faulting a target for a
// shim its entries never reference would fail a Codex-only machine over the
// SessionEnd shim, which only the Claude Code and Copilot entries call.
func missingShims(hooksDir string, expected []string) []string {
	var missing []string
	for _, name := range expected {
		if !isExecutable(filepath.Join(hooksDir, name)) {
			missing = append(missing, name)
		}
	}
	return missing
}

// nearestExistingAncestor returns the nearest ancestor of p (inclusive) that
// exists as a real directory MkdirAll could create p under. It applies the same
// not-exist-vs-broken discipline as event.logTrulyAbsent: a plain not-exist is
// safe to climb past, but a stat error that is NOT not-exist (EACCES, ENOTDIR,
// ELOOP), a dangling symlink (Stat follows it to not-exist while Lstat still finds
// the link), or an existing non-directory is a broken surface MkdirAll cannot
// cross — returned as an error rather than silently skipped, which would let
// doctor report an uncreatable hub as healthy.
func nearestExistingAncestor(p string) (string, error) {
	for {
		info, statErr := os.Stat(p)
		if statErr == nil {
			if info.IsDir() {
				return p, nil
			}
			return p, fmt.Errorf("%s exists but is not a directory", p)
		}
		if !os.IsNotExist(statErr) {
			return p, statErr // inaccessible/broken (EACCES, ENOTDIR, ELOOP, …)
		}
		if _, lerr := os.Lstat(p); lerr == nil {
			return p, fmt.Errorf("%s is a dangling symlink", p)
		} else if !os.IsNotExist(lerr) {
			return p, lerr
		}
		parent := filepath.Dir(p)
		if parent == p {
			return p, fmt.Errorf("no existing ancestor of %s", p) // unreachable: the root exists
		}
		p = parent
	}
}

// dirWritable probes write access by creating and removing a temp file — the
// only reliable check across platforms and permission models.
func dirWritable(dir string) bool {
	f, err := os.CreateTemp(dir, ".director-doctor-*")
	if err != nil {
		return false
	}
	name := f.Name()
	f.Close()
	os.Remove(name)
	return true
}
