package testenv

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"
)

// pinned is the full list Clear unsets, restated here so that a change to it is a
// deliberate edit of two places (and of spec §9.9, which describes it).
var pinned = []string{
	"DIRECTOR_DISABLE",
	"CLAUDE_CODE_SESSION_ATTENDED",
	"CLAUDE_CODE_ENTRYPOINT",
	"CLAUDE_CODE_SESSION_ID",
	"CODEX_THREAD_ID",
	"OPENCODE_SESSION_ID",
	"DIRECTOR_HOOK_AGENT",
	"DIRECTOR_FLUSH_NUDGE_EVERY",
	"DIRECTOR_HANDOFF_NUDGE_TOKENS",
	"DIRECTOR_BIN",
	"DIRECTOR_SETTINGS_PATH",
	"DIRECTOR_HOOKS_DIR",
	"DIRECTOR_COMMANDS_DIR",
	"DIRECTOR_CODEX_HOOKS_PATH",
	"DIRECTOR_CODEX_SKILLS_DIR",
	"CODEX_HOME",
	"DIRECTOR_OPENCODE_PLUGIN_PATH",
	"DIRECTOR_OPENCODE_COMMANDS_DIR",
	"DIRECTOR_COPILOT_HOOKS_PATH",
}

// notCleared names every variable the code reads that Clear leaves alone, and why.
var notCleared = map[string]string{
	"DIRECTOR_HUB": "every test that needs a hub sets it; clearing it would send a test that forgets to $HOME/.director",
	"PATH":         "the tests that run git and the built binary need it; doctor reads it only to list the directories whose `director` it would probe, and a test that reaches doctorInputsFromEnv stubs both that list and the probe (doctorPathDirs, doctorDirectorVersion), so no test depends on its value",
}

func TestClearUnsetsExactlyThePinnedList(t *testing.T) {
	if got := Vars(); !reflect.DeepEqual(got, pinned) {
		t.Fatalf("Vars() = %v\nwant %v", got, pinned)
	}
	// t.Setenv restores each variable when the test ends, so Clear cannot leak
	// into a sibling test.
	for _, v := range pinned {
		t.Setenv(v, "hostile")
	}
	kept := map[string]string{"DIRECTOR_HUB": "kept-hub", "HOME": "kept-home", "PATH": os.Getenv("PATH")}
	for k, v := range kept {
		t.Setenv(k, v)
	}
	Clear()
	for _, v := range pinned {
		if val, ok := os.LookupEnv(v); ok {
			t.Errorf("%s is still set to %q after Clear", v, val)
		}
	}
	for k, v := range kept {
		if got := os.Getenv(k); got != v {
			t.Errorf("Clear touched %s: %q, want %q", k, got, v)
		}
	}
}

// TestEveryVariableTheCodeReadsIsAccountedFor is the drift guard behind the
// list: it finds every environment variable the non-test code under cmd/ and
// internal/ reads (os.Getenv and os.LookupEnv calls, resolving the constant they
// name, and any DIRECTOR_, CODEX_, OPENCODE_, COPILOT_ or CLAUDE_ name in the
// shell shims and the OpenCode plugin) and requires each to be cleared or
// excluded with a reason. A new read added without deciding which fails here.
func TestEveryVariableTheCodeReadsIsAccountedFor(t *testing.T) {
	root := filepath.Join("..", "..")
	consts := map[string]string{} // identifier -> string constant, across the scanned packages
	type call struct{ file, arg string }
	var calls []call
	tokens := map[string]string{} // name -> first file mentioning it (shims, plugin)
	nameRE := regexp.MustCompile(`\b(?:DIRECTOR|CODEX|OPENCODE|COPILOT|CLAUDE)_[A-Z0-9_]+\b`)

	for _, dir := range []string{"cmd", "internal"} {
		err := filepath.WalkDir(filepath.Join(root, dir), func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			base := d.Name()
			if d.IsDir() {
				if base == "testenv" {
					return filepath.SkipDir
				}
				return nil
			}
			if strings.HasSuffix(base, "_test.go") || strings.Contains(base, ".smoke.") {
				return nil
			}
			switch filepath.Ext(base) {
			case ".go":
				f, err := parser.ParseFile(token.NewFileSet(), path, nil, 0)
				if err != nil {
					return err
				}
				ast.Inspect(f, func(n ast.Node) bool {
					switch n := n.(type) {
					case *ast.ValueSpec:
						for i, name := range n.Names {
							if i < len(n.Values) {
								if lit, ok := n.Values[i].(*ast.BasicLit); ok && lit.Kind == token.STRING {
									if s, err := strconv.Unquote(lit.Value); err == nil {
										consts[name.Name] = s
									}
								}
							}
						}
					case *ast.CallExpr:
						sel, ok := n.Fun.(*ast.SelectorExpr)
						if !ok || len(n.Args) != 1 {
							return true
						}
						if pkg, isIdent := sel.X.(*ast.Ident); !isIdent || pkg.Name != "os" {
							return true
						}
						if sel.Sel.Name != "Getenv" && sel.Sel.Name != "LookupEnv" {
							return true
						}
						switch a := n.Args[0].(type) {
						case *ast.BasicLit:
							s, _ := strconv.Unquote(a.Value)
							calls = append(calls, call{path, s})
						case *ast.Ident:
							calls = append(calls, call{path, "const:" + a.Name})
						case *ast.SelectorExpr:
							calls = append(calls, call{path, "const:" + a.Sel.Name})
						default:
							calls = append(calls, call{path, "unresolvable"})
						}
					}
					return true
				})
			case ".sh", ".js":
				b, err := os.ReadFile(path)
				if err != nil {
					return err
				}
				for _, m := range nameRE.FindAllString(string(b), -1) {
					if _, ok := tokens[m]; !ok {
						tokens[m] = path
					}
				}
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}

	read := map[string]string{} // variable -> where it is read
	for _, c := range calls {
		name := c.arg
		if strings.HasPrefix(name, "const:") {
			v, ok := consts[strings.TrimPrefix(name, "const:")]
			if !ok {
				t.Errorf("%s: os.Getenv/LookupEnv of %s, which is not a string constant this guard can resolve", c.file, name)
				continue
			}
			name = v
		}
		if name == "unresolvable" {
			t.Errorf("%s: os.Getenv/LookupEnv of a computed name this guard cannot resolve", c.file)
			continue
		}
		read[name] = c.file
	}
	for name, file := range tokens {
		if _, ok := read[name]; !ok {
			read[name] = file
		}
	}
	if len(read) == 0 {
		t.Fatal("the guard found no environment reads at all: it is scanning the wrong place")
	}

	t.Logf("%d variables read by the non-test code, e.g. %s", len(read), read["DIRECTOR_HOOK_AGENT"])
	cleared := map[string]bool{}
	for _, v := range pinned {
		cleared[v] = true
	}
	var names []string
	for name := range read {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		if cleared[name] {
			continue
		}
		if why, ok := notCleared[name]; ok && why != "" {
			continue
		}
		t.Errorf("%s (read in %s) is neither cleared by testenv.Clear nor excluded with a reason in notCleared", name, read[name])
	}
	for name := range notCleared {
		if _, ok := read[name]; !ok {
			t.Errorf("notCleared lists %s, which no non-test code reads any more: drop it", name)
		}
		if cleared[name] {
			t.Errorf("%s is both cleared and excluded", name)
		}
	}
}
