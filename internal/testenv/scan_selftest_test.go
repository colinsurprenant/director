package testenv

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// scan_selftest_test.go holds the guard's scan to its own rules on small synthetic
// trees: what it must resolve, what it must see however it is spelled, and what
// it must refuse as unaccountable.

const selftestModule = "example.test/m"

// tree writes files (slash-separated paths under the root) into a new directory
// and scans its internal/ directory.
func tree(t *testing.T, files map[string]string) envScan {
	t.Helper()
	root := t.TempDir()
	for name, text := range files {
		p := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	scan, err := scanEnvReads(root, selftestModule, []string{"internal"})
	if err != nil {
		t.Fatal(err)
	}
	return scan
}

func readNames(scan envScan) string {
	var names []string
	for n := range scan.reads {
		names = append(names, n)
	}
	sort.Strings(names)
	return strings.Join(names, ",")
}

func wantReads(t *testing.T, scan envScan, want string) {
	t.Helper()
	if got := readNames(scan); got != want {
		t.Errorf("reads = %s, want %s", got, want)
	}
}

func wantProblems(t *testing.T, scan envScan, wants ...string) {
	t.Helper()
	if len(scan.problems) != len(wants) {
		t.Fatalf("problems = %q, want %d of them containing %q", scan.problems, len(wants), wants)
	}
	for i, w := range wants {
		if !strings.Contains(scan.problems[i], w) {
			t.Errorf("problem %d = %q, want it to contain %q", i, scan.problems[i], w)
		}
	}
}

// TestScanResolvesConstantsPerPackage: a constant name reused in another package
// is a different constant. Three packages each declare Name, and one reads another
// package's constant through its import (under its package name, under an alias,
// and by a package name that differs from its directory's).
func TestScanResolvesConstantsPerPackage(t *testing.T) {
	scan := tree(t, map[string]string{
		"internal/a/a.go": `package a
import "os"
const Name = "A_NAME"
const Exported = "A_EXPORTED"
func F() string { return os.Getenv(Name) }`,
		"internal/b/b.go": `package b
import "os"
const Name = "B_NAME"
func G() string { return os.Getenv(Name) }`,
		"internal/c/c.go": `package c
import (
	"os"
	"example.test/m/internal/a"
	alias "example.test/m/internal/b"
	"example.test/m/internal/d"
)
const Name = "C_NAME"
func H() []string { return []string{os.Getenv(Name), os.Getenv(a.Exported), os.Getenv(alias.Name), os.Getenv(dpkg.Name)} }`,
		"internal/d/d.go": `package dpkg
const Name = "D_NAME"`,
	})
	wantProblems(t, scan)
	wantReads(t, scan, "A_EXPORTED,A_NAME,B_NAME,C_NAME,D_NAME")
	if !strings.HasPrefix(scan.reads["B_NAME"], "internal/b/b.go:") || !strings.HasPrefix(scan.reads["A_NAME"], "internal/a/a.go:") {
		t.Errorf("each constant resolves in its own package: A_NAME at %s, B_NAME at %s", scan.reads["A_NAME"], scan.reads["B_NAME"])
	}
}

// TestScanResolvesTheFormsOfAConstant: a function's own constant, a constant built
// from others, a constant declared in another file of the package, a typed one,
// one repeated by an implicit spec, a conversion and a dot-imported package's.
func TestScanResolvesTheFormsOfAConstant(t *testing.T) {
	scan := tree(t, map[string]string{
		"internal/p/p.go": `package p
import (
	"os"
	. "example.test/m/internal/q"
)
type Env string
const prefix = "FORM_"
const (
	Built = prefix + "BUILT"
	Typed Env = "FORM_TYPED"
)
func F() {
	const local = "FORM_LOCAL"
	os.Getenv(local)
	os.Getenv(Built)
	os.Getenv(string(Typed))
	os.Getenv(Other)
	os.Getenv(FromDot)
	os.LookupEnv(("FORM_" + "PAREN"))
}`,
		"internal/p/other.go": `package p
const Other = "FORM_OTHER"`,
		"internal/q/q.go": `package q
const FromDot = "FORM_DOT"`,
	})
	wantProblems(t, scan)
	wantReads(t, scan, "FORM_BUILT,FORM_DOT,FORM_LOCAL,FORM_OTHER,FORM_PAREN,FORM_TYPED")
}

// TestScanSeesOsUnderAnyName: os.Getenv and os.LookupEnv count as reads whatever
// name os is imported under, and by their bare names where os is imported with a
// dot.
func TestScanSeesOsUnderAnyName(t *testing.T) {
	scan := tree(t, map[string]string{
		"internal/plain/x.go":     "package plain\nimport \"os\"\nfunc F() { os.Getenv(\"SEEN_PLAIN\") }",
		"internal/aliased/x.go":   "package aliased\nimport stdos \"os\"\nfunc F() { stdos.Getenv(\"SEEN_ALIASED\") }",
		"internal/dotted/x.go":    "package dotted\nimport . \"os\"\nfunc F() { Getenv(\"SEEN_DOT_GETENV\"); LookupEnv(\"SEEN_DOT_LOOKUP\") }",
		"internal/syscalled/x.go": "package syscalled\nimport sc \"syscall\"\nfunc F() { sc.Getenv(\"SEEN_SYSCALL\") }",
	})
	wantProblems(t, scan)
	wantReads(t, scan, "SEEN_ALIASED,SEEN_DOT_GETENV,SEEN_DOT_LOOKUP,SEEN_PLAIN,SEEN_SYSCALL")
}

// TestScanFailsOnAReadItCannotName: a reference to os.Getenv or os.LookupEnv that
// is not a direct call (a function value, under any spelling of os), and a call
// whose argument is not a constant it can resolve, fail as unaccountable, with a
// message telling the author to read the variable directly. A direct call beside
// them does not.
func TestScanFailsOnAReadItCannotName(t *testing.T) {
	scan := tree(t, map[string]string{
		"internal/a/x.go": `package a
import "os"
func F() {
	getenv := os.Getenv
	var lookup = os.LookupEnv
	use(os.Getenv)
	os.Getenv("FINE")
	_, _ = getenv, lookup
}
func use(func(string) string) {}`,
		"internal/b/x.go": "package b\nimport stdos \"os\"\nvar g = stdos.Getenv",
		"internal/c/x.go": "package c\nimport . \"os\"\nvar g = Getenv",
		"internal/d/x.go": "package d\nimport \"os\"\nfunc F(name string) { os.Getenv(\"P_\" + name) }",
	})
	wantProblems(t, scan,
		"internal/a/x.go:4: os.Getenv is referenced without being called directly",
		"internal/a/x.go:5: os.LookupEnv is referenced without being called directly",
		"internal/a/x.go:6: os.Getenv is referenced without being called directly",
		"internal/b/x.go:3: os.Getenv is referenced without being called directly",
		"internal/c/x.go:3: os.Getenv is referenced without being called directly",
		"internal/d/x.go:3: os.Getenv of name, which is not a string constant")
	for _, p := range scan.problems[:5] {
		if !strings.Contains(p, "read the variable directly") {
			t.Errorf("%q does not tell the author to read the variable directly", p)
		}
	}
	wantReads(t, scan, "FINE")
}

// TestScanCountsUserHomeDirAsReadingBothHomeVariables: every os.UserHomeDir call
// reads HOME and USERPROFILE, however os is imported, and so does a reference to
// it that is not a call. Its kin read theirs.
func TestScanCountsUserHomeDirAsReadingBothHomeVariables(t *testing.T) {
	for name, src := range map[string]string{
		"a call":      "package x\nimport \"os\"\nfunc F() { os.UserHomeDir() }",
		"an alias":    "package x\nimport stdos \"os\"\nfunc F() { stdos.UserHomeDir() }",
		"a dot":       "package x\nimport . \"os\"\nfunc F() { UserHomeDir() }",
		"a reference": "package x\nimport \"os\"\nvar home = os.UserHomeDir",
	} {
		t.Run(name, func(t *testing.T) {
			scan := tree(t, map[string]string{"internal/x/x.go": src})
			wantProblems(t, scan)
			wantReads(t, scan, "HOME,USERPROFILE")
		})
	}
	scan := tree(t, map[string]string{"internal/x/x.go": "package x\nimport \"os\"\nfunc F() { os.UserConfigDir(); os.UserCacheDir(); os.TempDir() }"})
	wantReads(t, scan, "APPDATA,HOME,LocalAppData,TEMP,TMP,TMPDIR,USERPROFILE,XDG_CACHE_HOME,XDG_CONFIG_HOME")
}

// TestScanCountsGetwdAndLookPathAsReadingTheirVariables: os.Getwd reads PWD on
// Unix, and exec.LookPath reads PATH and, on Windows, PATHEXT and
// NoDefaultCurrentDirectoryInExePath. Each counts however its package is imported
// and as a reference that is not a call, like os.UserHomeDir.
func TestScanCountsGetwdAndLookPathAsReadingTheirVariables(t *testing.T) {
	for name, c := range map[string]struct{ src, want string }{
		"Getwd call":      {"package x\nimport \"os\"\nfunc F() { os.Getwd() }", "PWD"},
		"Getwd alias":     {"package x\nimport stdos \"os\"\nfunc F() { stdos.Getwd() }", "PWD"},
		"Getwd dot":       {"package x\nimport . \"os\"\nfunc F() { Getwd() }", "PWD"},
		"Getwd reference": {"package x\nimport \"os\"\nvar wd = os.Getwd", "PWD"},
		"LookPath call":   {"package x\nimport \"os/exec\"\nfunc F() { exec.LookPath(\"git\") }", lookPathReads},
		"LookPath alias":  {"package x\nimport osexec \"os/exec\"\nfunc F() { osexec.LookPath(\"git\") }", lookPathReads},
		"LookPath dot":    {"package x\nimport . \"os/exec\"\nfunc F() { LookPath(\"git\") }", lookPathReads},
		"LookPath ref":    {"package x\nimport \"os/exec\"\nvar look = exec.LookPath", lookPathReads},
	} {
		t.Run(name, func(t *testing.T) {
			scan := tree(t, map[string]string{"internal/x/x.go": c.src})
			wantProblems(t, scan)
			wantReads(t, scan, c.want)
		})
	}
}

const lookPathReads = "NoDefaultCurrentDirectoryInExePath,PATH,PATHEXT"

// TestScanFlagsWholeEnvironmentUse: os.Environ and os.ExpandEnv read variables
// they do not name, so the file that uses one is reported, to be accounted for as
// a whole.
func TestScanFlagsWholeEnvironmentUse(t *testing.T) {
	scan := tree(t, map[string]string{
		"internal/x/x.go": "package x\nimport \"os\"\nfunc F() []string { return os.Environ() }",
		"internal/y/y.go": "package y\nimport stdos \"os\"\nfunc F() string { return stdos.ExpandEnv(\"$A\") }",
		"internal/z/z.go": "package z\nimport \"os\"\nfunc F() { os.Getenv(\"Z\") }",
	})
	if len(scan.whole) != 2 || scan.whole["internal/x/x.go"] != "os.Environ" || scan.whole["internal/y/y.go"] != "os.ExpandEnv" {
		t.Errorf("whole = %v, want x.go (os.Environ) and y.go (os.ExpandEnv) only", scan.whole)
	}
}

// TestScanLeavesTestFilesAndSmokeTestsOut: only the non-test code is the code the
// guard speaks for.
func TestScanLeavesTestFilesAndSmokeTestsOut(t *testing.T) {
	scan := tree(t, map[string]string{
		"internal/x/x.go":             "package x",
		"internal/x/x_test.go":        "package x\nimport \"os\"\nfunc init() { os.Getenv(\"IN_A_TEST\") }",
		"internal/x/plugin.smoke.mjs": "process.env.IN_A_SMOKE_TEST",
	})
	wantProblems(t, scan)
	wantReads(t, scan, "")
}

// TestScanListsEveryShellVariableAndPluginRead: the shell shims' $NAME and ${NAME}
// references (comment lines aside, the ${#NAME} length form included) and the
// plugin's process.env reads are listed, whatever their prefix; an indirect
// expansion and a use of process.env that names no variable are refused.
func TestScanListsEveryShellVariableAndPluginRead(t *testing.T) {
	scan := tree(t, map[string]string{
		"internal/x/shim.sh": `#!/usr/bin/env bash
# a comment that mentions $NOT_COUNTED
bin="${SHIM_BRACED:-}"
echo "$SHIM_PLAIN" ${#SHIM_LENGTH} "$(dirname "${BASH_SOURCE[0]}")"
exec "$bin" "$1" "$@" "$?"`,
		"internal/x/plugin.js": `const a = process.env.PLUGIN_DOT
const b = process.env["PLUGIN_DOUBLE"]
const c = process.env['PLUGIN_SINGLE']
const d = Bun.env.PLUGIN_BUN`,
	})
	wantProblems(t, scan)
	wantReads(t, scan, "BASH_SOURCE,PLUGIN_BUN,PLUGIN_DOT,PLUGIN_DOUBLE,PLUGIN_SINGLE,SHIM_BRACED,SHIM_LENGTH,SHIM_PLAIN,bin")

	refused := tree(t, map[string]string{
		"internal/x/shim.sh":     "#!/usr/bin/env bash\nvalue=\"${!name}\"\n",
		"internal/x/computed.js": "const v = process.env[name]\n",
		"internal/x/spread.js":   "const child = spawn(bin, { env: { ...process.env, X: \"1\" } })\n",
		"internal/x/clean.js":    "const v = process.env.CLEAN\n",
	})
	wantProblems(t, refused,
		"internal/x/computed.js: process.env is used other than as process.env.NAME",
		"internal/x/shim.sh: the indirect expansion ${!name}",
		"internal/x/spread.js: process.env is used other than as process.env.NAME")
}
