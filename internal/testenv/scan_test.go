package testenv

// scan_test.go is the static scan behind the drift guard in testenv_test.go: it
// finds the environment variables the non-test code reads in the conventional
// forms listed below. It is best-effort: a read written in another form (a
// shadowed or build-tagged constant, a spaced or optional-chained process.env,
// shell arithmetic) is caught in review, not here. It is separate from the guard
// so that its own rules are tested on small synthetic trees
// (scan_selftest_test.go), not only trusted on the real one.

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

// envReaders are the functions whose first argument names the variable they read.
// A reference to one that is not a direct call hides which variable it reads, and
// is a problem.
var envReaders = map[string][]string{
	"os":      {"Getenv", "LookupEnv"},
	"syscall": {"Getenv"},
}

// implicitReaders are the functions that read fixed variables without naming
// them: each variable they read is a read, however the function is reached. A
// function that reads a different set on each platform lists the union. They are
// keyed by import path.
var implicitReaders = map[string]map[string][]string{
	"os": {
		"UserHomeDir":   {"HOME", "USERPROFILE"},
		"UserConfigDir": {"XDG_CONFIG_HOME", "HOME", "APPDATA"},
		"UserCacheDir":  {"XDG_CACHE_HOME", "HOME", "LocalAppData"},
		"TempDir":       {"TMPDIR", "TMP", "TEMP", "USERPROFILE"},
		"Getwd":         {"PWD"},
	},
	"os/exec": {
		"LookPath": {"PATH", "PATHEXT", "NoDefaultCurrentDirectoryInExePath"},
	},
}

// wholeEnvReaders are the functions that read the environment without naming any
// variable (a pass-through, or an expansion of names inside a string). The guard
// cannot say which variables they read, so a file that uses one needs a reasoned
// entry in wholeEnvUses.
var wholeEnvReaders = map[string][]string{
	"os":      {"Environ", "ExpandEnv", "Expand"},
	"syscall": {"Environ"},
}

// envScan is what scanEnvReads found.
type envScan struct {
	reads    map[string]string // variable -> where it is first read (file:line)
	whole    map[string]string // file (slash-separated, relative to the root) -> the whole-environment function it uses
	problems []string          // reads the scan cannot account for, each a complete message
}

type goFile struct {
	path    string // as reported
	rel     string // slash-separated, relative to the root
	syntax  *ast.File
	imports map[string]string // local name -> import path
	dots    []string          // import paths imported with a dot
}

type constDef struct {
	expr ast.Expr
	file *goFile
}

type goPackage struct {
	name   string
	files  []*goFile
	consts map[string]constDef
}

type scanner struct {
	root, module string
	fset         *token.FileSet
	pkgs         map[string]*goPackage // by directory
	out          envScan
}

// scanEnvReads scans the non-test code under dirs (relative to root, a module
// named module): Go files for the calls above, shell and JavaScript files for the
// variables they reference. A directory named testenv is skipped.
func scanEnvReads(root, module string, dirs []string) (envScan, error) {
	s := &scanner{
		root: root, module: module, fset: token.NewFileSet(),
		pkgs: map[string]*goPackage{},
		out:  envScan{reads: map[string]string{}, whole: map[string]string{}},
	}
	var goDirs []string
	for _, dir := range dirs {
		err := filepath.WalkDir(filepath.Join(root, dir), func(p string, d fs.DirEntry, err error) error {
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
				if pkgDir := filepath.Dir(p); len(goDirs) == 0 || goDirs[len(goDirs)-1] != pkgDir {
					goDirs = append(goDirs, pkgDir)
				}
			case ".sh":
				return s.scanText(p, scanShell)
			case ".js", ".mjs", ".cjs":
				return s.scanText(p, scanJS)
			}
			return nil
		})
		if err != nil {
			return envScan{}, err
		}
	}
	for _, dir := range goDirs {
		pkg, err := s.load(dir)
		if err != nil {
			return envScan{}, err
		}
		if pkg != nil {
			s.scanPackage(pkg)
		}
	}
	return s.out, nil
}

func (s *scanner) rel(p string) string {
	if r, err := filepath.Rel(s.root, p); err == nil {
		return filepath.ToSlash(r)
	}
	return filepath.ToSlash(p)
}

func (s *scanner) read(name, where string) {
	if _, ok := s.out.reads[name]; !ok {
		s.out.reads[name] = where
	}
}

func (s *scanner) problem(format string, args ...any) {
	s.out.problems = append(s.out.problems, fmt.Sprintf(format, args...))
}

func (s *scanner) scanText(p string, scan func(text string) (names []string, problems []string)) error {
	b, err := os.ReadFile(p)
	if err != nil {
		return err
	}
	names, problems := scan(string(b))
	for _, n := range names {
		s.read(n, s.rel(p))
	}
	for _, pr := range problems {
		s.problem("%s: %s", s.rel(p), pr)
	}
	// The coarse scan the guard began with: any prefixed name mentioned anywhere in
	// the file, a comment or a string included, counts as read. A mention that is
	// not a read is excluded with a reason, which keeps the question asked.
	for _, m := range prefixedName.FindAllString(string(b), -1) {
		s.read(m, s.rel(p))
	}
	return nil
}

var prefixedName = regexp.MustCompile(`\b(?:DIRECTOR|CODEX|OPENCODE|COPILOT|CLAUDE)_[A-Z0-9_]+\b`)

var (
	shellRef      = regexp.MustCompile(`\$\{?([!#]?)([A-Za-z_][A-Za-z0-9_]*)`)
	jsEnvDot      = regexp.MustCompile(`\b(?:process|Bun)\.env\.([A-Za-z_$][A-Za-z0-9_$]*)`)
	jsEnvIndex    = regexp.MustCompile(`\b(?:process|Bun)\.env\[\s*(?:"([^"]*)"|'([^']*)')\s*\]`)
	jsEnvAnyIndex = regexp.MustCompile(`\b(?:process|Bun)\.env\b`)
)

// scanShell lists the variables a shell script references, as $NAME or ${NAME}
// (with the ${#NAME} length form), comment lines aside. It cannot tell a variable
// the script assigns itself from one it inherits, and does not try: every name
// must be accounted for, the script's locals included. An indirect expansion,
// ${!NAME}, reads a variable it does not name, and is a problem.
func scanShell(text string) (names, problems []string) {
	var code []string
	for _, line := range strings.Split(text, "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "#") {
			continue
		}
		code = append(code, line)
	}
	for _, m := range shellRef.FindAllStringSubmatch(strings.Join(code, "\n"), -1) {
		if m[1] == "!" {
			problems = append(problems, fmt.Sprintf("the indirect expansion ${!%s} reads a variable it does not name; read the variable directly", m[2]))
			continue
		}
		names = append(names, m[2])
	}
	return names, problems
}

// scanJS lists the variables a JavaScript file reads as process.env.NAME or
// process.env["NAME"] (Bun.env likewise). Any other use of process.env (a computed
// key, a spread, a destructuring, a pass-through) reads variables it does not name
// and is a problem.
func scanJS(text string) (names, problems []string) {
	rest := text
	for _, m := range jsEnvDot.FindAllStringSubmatch(text, -1) {
		names = append(names, m[1])
	}
	rest = jsEnvDot.ReplaceAllString(rest, "")
	for _, m := range jsEnvIndex.FindAllStringSubmatch(text, -1) {
		names = append(names, m[1]+m[2])
	}
	rest = jsEnvIndex.ReplaceAllString(rest, "")
	if jsEnvAnyIndex.MatchString(rest) {
		problems = append(problems, "process.env is used other than as process.env.NAME or process.env[\"NAME\"], which hides the variables read; read each variable directly by its name")
	}
	return names, problems
}

// load parses the non-test Go files of the directory, once.
func (s *scanner) load(dir string) (*goPackage, error) {
	if pkg, ok := s.pkgs[dir]; ok {
		return pkg, nil
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	pkg := &goPackage{consts: map[string]constDef{}}
	s.pkgs[dir] = pkg
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || filepath.Ext(name) != ".go" || strings.HasSuffix(name, "_test.go") || strings.Contains(name, ".smoke.") {
			continue
		}
		p := filepath.Join(dir, name)
		syntax, err := parser.ParseFile(s.fset, p, nil, 0)
		if err != nil {
			return nil, err
		}
		pkg.name = syntax.Name.Name
		pkg.files = append(pkg.files, &goFile{path: p, rel: s.rel(p), syntax: syntax})
	}
	if len(pkg.files) == 0 {
		return nil, nil
	}
	// Package-level constants first: imports are resolved (and their packages
	// loaded) after, because an unaliased import takes the name its package declares.
	for _, f := range pkg.files {
		for _, decl := range f.syntax.Decls {
			if gd, ok := decl.(*ast.GenDecl); ok && gd.Tok == token.CONST {
				addConsts(pkg.consts, gd, f)
			}
		}
	}
	for _, f := range pkg.files {
		if err := s.resolveImports(f); err != nil {
			return nil, err
		}
	}
	return pkg, nil
}

// addConsts records the constants of one const declaration. A spec with no value
// repeats the previous one's, as the language does.
func addConsts(into map[string]constDef, gd *ast.GenDecl, f *goFile) {
	var prev []ast.Expr
	for _, spec := range gd.Specs {
		vs := spec.(*ast.ValueSpec)
		values := vs.Values
		if len(values) == 0 {
			values = prev
		}
		prev = values
		for i, name := range vs.Names {
			if i < len(values) && name.Name != "_" {
				into[name.Name] = constDef{values[i], f}
			}
		}
	}
}

func (s *scanner) importDir(importPath string) (string, bool) {
	if importPath == s.module {
		return s.root, true
	}
	if rest, ok := strings.CutPrefix(importPath, s.module+"/"); ok {
		return filepath.Join(s.root, filepath.FromSlash(rest)), true
	}
	return "", false
}

func (s *scanner) resolveImports(f *goFile) error {
	f.imports = map[string]string{}
	for _, spec := range f.syntax.Imports {
		p, err := strconv.Unquote(spec.Path.Value)
		if err != nil {
			return err
		}
		switch {
		case spec.Name != nil && spec.Name.Name == ".":
			f.dots = append(f.dots, p)
		case spec.Name != nil && spec.Name.Name == "_":
		case spec.Name != nil:
			f.imports[spec.Name.Name] = p
		default:
			name := path.Base(p)
			if dir, ok := s.importDir(p); ok {
				imported, err := s.load(dir)
				if err != nil {
					return err
				}
				if imported != nil {
					name = imported.name
				}
			}
			f.imports[name] = p
		}
	}
	return nil
}

// scanPackage looks at every top-level declaration of every file, with the
// constants a function declares itself in scope for the calls inside it.
func (s *scanner) scanPackage(pkg *goPackage) {
	for _, f := range pkg.files {
		for _, decl := range f.syntax.Decls {
			locals := map[string]constDef{}
			if fd, ok := decl.(*ast.FuncDecl); ok && fd.Body != nil {
				ast.Inspect(fd.Body, func(n ast.Node) bool {
					if ds, ok := n.(*ast.DeclStmt); ok {
						if gd, ok := ds.Decl.(*ast.GenDecl); ok && gd.Tok == token.CONST {
							addConsts(locals, gd, f)
						}
					}
					return true
				})
			}
			s.scanDecl(pkg, f, decl, locals)
		}
	}
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

// describes reports whether the tables above say something about function fn of
// the package at import path p.
func describes(p, fn string) bool {
	return contains(envReaders[p], fn) || implicitReaders[p][fn] != nil || contains(wholeEnvReaders[p], fn)
}

// scanDecl finds the uses of the functions the tables describe in one top-level
// declaration: through the package's import name, whatever it is (os, an alias),
// and by bare name where the file imports the package with a dot.
func (s *scanner) scanDecl(pkg *goPackage, f *goFile, decl ast.Decl, locals map[string]constDef) {
	callOf := map[ast.Expr]*ast.CallExpr{} // a function expression -> the call it is the function of
	ast.Inspect(decl, func(n ast.Node) bool {
		if c, ok := n.(*ast.CallExpr); ok {
			callOf[c.Fun] = c
		}
		return true
	})
	dotted := func(fn string) (string, bool) {
		for _, p := range f.dots {
			if describes(p, fn) {
				return p, true
			}
		}
		return "", false
	}
	// use decides what a use of function fn of the package at import path p means;
	// call is the call it is the function of, nil for any other reference.
	use := func(p, fn string, at token.Pos, call *ast.CallExpr) {
		here := fmt.Sprintf("%s:%d", f.rel, s.fset.Position(at).Line)
		if contains(envReaders[p], fn) {
			if call == nil || len(call.Args) != 1 {
				s.problem("%s: %s.%s is referenced without being called directly, which hides the variable it reads: read the variable directly, by a string constant the guard can resolve", here, p, fn)
			} else if name, why := s.eval(pkg, f, locals, call.Args[0], 0); why != "" {
				s.problem("%s: %s.%s of %s", here, p, fn, why)
			} else {
				s.read(name, here)
			}
		}
		for _, v := range implicitReaders[p][fn] {
			s.read(v, here)
		}
		if contains(wholeEnvReaders[p], fn) {
			if _, ok := s.out.whole[f.rel]; !ok {
				s.out.whole[f.rel] = p + "." + fn
			}
		}
	}
	rightSide := map[*ast.Ident]bool{} // identifiers that are a selector's right side
	ast.Inspect(decl, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.SelectorExpr:
			rightSide[n.Sel] = true
			if x, ok := n.X.(*ast.Ident); ok {
				if p, imported := f.imports[x.Name]; imported && describes(p, n.Sel.Name) {
					use(p, n.Sel.Name, n.Pos(), callOf[n])
				}
			}
		case *ast.Ident:
			if !rightSide[n] {
				if p, ok := dotted(n.Name); ok {
					use(p, n.Name, n.Pos(), callOf[n])
				}
			}
		}
		return true
	})
}

// eval resolves the constant string an expression names: a literal, a constant of
// the function or the package (or of a package imported with a dot), a constant
// of an imported package of this module (pkg.Name), the concatenation of those, or
// a parenthesized or string(...)-converted one. Anything else is an error message
// saying why not.
func (s *scanner) eval(pkg *goPackage, f *goFile, locals map[string]constDef, e ast.Expr, depth int) (string, string) {
	if depth > 16 {
		return "", "a constant that refers to itself"
	}
	switch e := e.(type) {
	case *ast.BasicLit:
		if e.Kind == token.STRING {
			if v, err := strconv.Unquote(e.Value); err == nil {
				return v, ""
			}
		}
	case *ast.ParenExpr:
		return s.eval(pkg, f, locals, e.X, depth+1)
	case *ast.CallExpr:
		if id, ok := e.Fun.(*ast.Ident); ok && id.Name == "string" && len(e.Args) == 1 {
			return s.eval(pkg, f, locals, e.Args[0], depth+1)
		}
	case *ast.BinaryExpr:
		if e.Op == token.ADD {
			l, lerr := s.eval(pkg, f, locals, e.X, depth+1)
			r, rerr := s.eval(pkg, f, locals, e.Y, depth+1)
			if lerr != "" {
				return "", lerr
			}
			if rerr != "" {
				return "", rerr
			}
			return l + r, ""
		}
	case *ast.Ident:
		if def, ok := locals[e.Name]; ok {
			return s.eval(pkg, def.file, locals, def.expr, depth+1)
		}
		if def, ok := pkg.consts[e.Name]; ok {
			return s.eval(pkg, def.file, nil, def.expr, depth+1)
		}
		for _, p := range f.dots {
			if dir, ok := s.importDir(p); ok {
				if imported, err := s.load(dir); err == nil && imported != nil {
					if def, ok := imported.consts[e.Name]; ok {
						return s.eval(imported, def.file, nil, def.expr, depth+1)
					}
				}
			}
		}
		return "", fmt.Sprintf("%s, which is not a string constant this guard can resolve (a constant of its own package, or of an imported package of this module)", e.Name)
	case *ast.SelectorExpr:
		if x, ok := e.X.(*ast.Ident); ok {
			if p, ok := f.imports[x.Name]; ok {
				if dir, ok := s.importDir(p); ok {
					imported, err := s.load(dir)
					if err == nil && imported != nil {
						if def, ok := imported.consts[e.Sel.Name]; ok {
							return s.eval(imported, def.file, nil, def.expr, depth+1)
						}
					}
				}
				return "", fmt.Sprintf("%s.%s, which is not a string constant of an imported package of this module", x.Name, e.Sel.Name)
			}
		}
	}
	return "", "a computed name this guard cannot resolve: use a string constant"
}
