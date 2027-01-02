// prove-or-run for Go. A test is skipped only when SSA shows that it cannot be affected.
//
// A test is "provable" when everything it can reach is a static call into this module
// or into a short list of pure standard library packages. Any other test always runs.
// A module with package-level state, init functions or inputs outside the tree is
// never narrowed at all.
package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/gob"
	"encoding/json"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"

	"golang.org/x/tools/go/packages"
	"golang.org/x/tools/go/ssa"
	"golang.org/x/tools/go/ssa/ssautil"
)

const stateFile = ".passes.gob"

type Test struct{ Dir, Name string }

type State struct {
	Env     string
	Files   map[string][]byte   // the last tree that passed
	Imports map[string][]string // package dir -> module package dirs it imports
	Global  string              // why this module can never be narrowed, or ""
	Module  string
	Passed  map[string][]Test // passing tree hash -> tests that must run even then
	Records map[string]Record // record mode: test package dir -> what it ran
}

func main() {
	if len(os.Args) != 2 || !slices.Contains([]string{"select", "slice", "record", "report"}, os.Args[1]) {
		fmt.Fprintln(os.Stderr, "usage: prove-or-run-go select|slice|record|report")
		os.Exit(2)
	}
	os.Exit(run(os.Args[1]))
}

// ---- inputs ----

// snapshot reads every file under the module. Anything it cannot read as a plain file is an error.
func snapshot() (map[string][]byte, error) {
	files := map[string][]byte{}
	err := filepath.WalkDir(".", func(path string, d fs.DirEntry, err error) error {
		switch {
		case err != nil:
			return err
		case d.IsDir() && d.Name() == ".git":
			return filepath.SkipDir
		case d.IsDir() || strings.HasPrefix(d.Name(), stateFile):
			return nil
		case !d.Type().IsRegular():
			return fmt.Errorf("%s is not a regular file", path)
		}
		files[path], err = os.ReadFile(path)
		return err
	})
	return files, err
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// environment covers the toolchain, every `go env` setting and the GO*/CGO* variables.
func environment() (string, map[string]string, error) {
	out, err := exec.Command("go", "env", "-json").Output()
	if err != nil {
		return "", nil, err
	}
	env := map[string]string{}
	if err := json.Unmarshal(out, &env); err != nil {
		return "", nil, err
	}
	delete(env, "GOGCCFLAGS") // holds a random temporary directory
	h := sha256.New()
	for _, k := range sortedKeys(env) {
		fmt.Fprintf(h, "%s=%q\n", k, env[k])
	}
	// The time package reads TZ without telling go's test log.
	fmt.Fprintf(h, "TZ=%q\n", os.Getenv("TZ"))
	vars := os.Environ()
	sort.Strings(vars)
	for _, v := range vars {
		if strings.HasPrefix(v, "GO") || strings.HasPrefix(v, "CGO") {
			fmt.Fprintf(h, "%q\n", v)
		}
	}
	return fmt.Sprintf("%x", h.Sum(nil)), env, nil
}

func treeHash(env string, files map[string][]byte) string {
	h := sha256.New()
	fmt.Fprintln(h, env)
	for _, name := range sortedKeys(files) {
		fmt.Fprintf(h, "%q %x\n", name, sha256.Sum256(files[name]))
	}
	return fmt.Sprintf("%x", h.Sum(nil))
}

// ---- module-wide rules ----

func ignoredDir(dir string) bool {
	for _, part := range strings.Split(dir, string(filepath.Separator)) {
		if part != "." && (part == "testdata" || part == "vendor" || strings.HasPrefix(part, "_") || strings.HasPrefix(part, ".")) {
			return true
		}
	}
	return false
}

var testName = regexp.MustCompile(`^(Test|Example|Fuzz)($|[^a-z])`)

// outsideInputs reads the module path, and finds inputs that are not files under this directory.
func outsideInputs(files map[string][]byte, env map[string]string) (module, why string) {
	// Flags such as -overlay, -modfile or -toolexec pull in files this tool does not hash.
	for _, flag := range strings.Fields(env["GOFLAGS"]) {
		if !strings.HasPrefix(flag, "-tags=") && flag != "-race" {
			return "", "GOFLAGS has " + flag
		}
	}
	if env["GOWORK"] != "" {
		return "", "a go.work file is in use"
	}
	for _, line := range strings.Split(string(files["go.mod"]), "\n") {
		f := strings.Fields(line)
		if len(f) == 2 && f[0] == "module" {
			module = strings.Trim(f[1], `"`)
		}
		if i := slices.Index(f, "=>"); i >= 0 && i+1 < len(f) && (strings.HasPrefix(f[i+1], ".") || strings.HasPrefix(f[i+1], "/")) {
			return module, "go.mod replaces a module with a local directory"
		}
	}
	return module, ""
}

// inspectModule finds reasons to never narrow, and the import graph between packages.
func inspectModule(files map[string][]byte, env map[string]string) (reason, module string, imports map[string][]string) {
	imports = map[string][]string{}
	module, why := outsideInputs(files, env)
	if why != "" {
		return why, module, imports
	}
	if module == "" {
		return "no go.mod here", "", imports
	}
	for _, name := range sortedKeys(files) {
		dir := filepath.Dir(name)
		if ignoredDir(dir) {
			continue
		}
		switch filepath.Ext(name) {
		case ".s", ".c", ".cc", ".cpp", ".h", ".m", ".syso", ".f", ".swig":
			return name + " is not Go code", module, imports
		}
		if filepath.Base(name) == "go.mod" && name != "go.mod" {
			return "nested module " + dir, module, imports
		}
		if filepath.Ext(name) != ".go" {
			continue
		}
		file, err := parser.ParseFile(token.NewFileSet(), name, files[name], parser.SkipObjectResolution)
		if err != nil {
			return name + " does not parse", module, imports
		}
		for _, spec := range file.Imports {
			path := strings.Trim(spec.Path.Value, "`\"")
			if path == "C" || path == "unsafe" {
				return name + " imports " + path, module, imports
			}
			if path == module {
				imports[dir] = append(imports[dir], ".")
			} else if rest, ok := strings.CutPrefix(path, module+"/"); ok {
				imports[dir] = append(imports[dir], rest)
			}
		}
		for _, decl := range file.Decls {
			switch d := decl.(type) {
			case *ast.GenDecl:
				if d.Tok != token.VAR {
					continue
				}
				for _, spec := range d.Specs {
					// `var _ = f()` runs f when the package loads. `var _ I = (*T)(nil)` does not.
					if runsCode(spec) {
						return name + " runs code in a package-level variable", module, imports
					}
					for _, id := range spec.(*ast.ValueSpec).Names {
						if id.Name != "_" {
							return name + " has package-level variable " + id.Name, module, imports
						}
					}
				}
			case *ast.FuncDecl:
				n := d.Name.Name
				switch {
				case d.Body == nil:
					return name + " declares " + n + " without a body", module, imports
				case d.Recv == nil && n == "init":
					return name + " has an init function", module, imports
				case strings.HasSuffix(name, "_test.go") && d.Recv == nil && (n == "TestMain" || testName.MatchString(n) && !strings.HasPrefix(n, "Test")):
					return name + " has " + n, module, imports
				}
			}
		}
		if bytes.Contains(files[name], []byte("//go:linkname")) {
			return name + " uses go:linkname", module, imports
		}
	}
	return "", module, imports
}

func runsCode(spec ast.Spec) (found bool) {
	ast.Inspect(spec, func(n ast.Node) bool {
		if call, ok := n.(*ast.CallExpr); ok {
			_, conversion := call.Fun.(*ast.ParenExpr)
			found = found || !conversion
		}
		return !found
	})
	return found
}

// ---- what changed ----

type body struct {
	file string
	line int // line of the function name
}

// split cuts every function body out of a file.
func split(name string, src []byte) (skeleton string, bodies []string, lines []int, err error) {
	set := token.NewFileSet()
	file, err := parser.ParseFile(set, name, src, parser.SkipObjectResolution)
	if err != nil {
		return "", nil, nil, err
	}
	var out bytes.Buffer
	last := 0
	for _, decl := range file.Decls {
		if fn, ok := decl.(*ast.FuncDecl); ok && fn.Body != nil {
			from, to := set.Position(fn.Body.Lbrace).Offset, set.Position(fn.Body.Rbrace).Offset+1
			out.Write(src[last:from])
			out.WriteString("{}")
			last = to
			bodies = append(bodies, string(src[from:to]))
			lines = append(lines, set.PositionFor(fn.Name.Pos(), false).Line)
		}
	}
	out.Write(src[last:])
	return out.String(), bodies, lines, nil
}

// changedBodies succeeds only when the two trees differ inside Go function bodies and nowhere else.
func changedBodies(old, new map[string][]byte) ([]body, error) {
	if !slices.Equal(sortedKeys(old), sortedKeys(new)) {
		return nil, fmt.Errorf("files were added or removed")
	}
	var changed []body
	for _, name := range sortedKeys(new) {
		if bytes.Equal(old[name], new[name]) {
			continue
		}
		if filepath.Ext(name) != ".go" || ignoredDir(filepath.Dir(name)) {
			return nil, fmt.Errorf("%s changed", name)
		}
		skelOld, before, _, err1 := split(name, old[name])
		skelNew, after, lines, err2 := split(name, new[name])
		if err1 != nil || err2 != nil || skelOld != skelNew {
			return nil, fmt.Errorf("%s changed outside function bodies", name)
		}
		for i := range after {
			if before[i] != after[i] {
				if strings.Contains(after[i], "//go:") || strings.Contains(before[i], "//go:") {
					return nil, fmt.Errorf("%s changed a compiler directive", name)
				}
				changed = append(changed, body{name, lines[i]})
			}
		}
	}
	return changed, nil
}

// ---- proof ----

var pureStd = map[string]bool{"math": true, "math/bits": true, "strings": true, "strconv": true, "unicode": true, "unicode/utf8": true, "unicode/utf16": true}

var testingMethods = map[string]bool{"Fatal": true, "Fatalf": true, "Error": true, "Errorf": true, "Log": true, "Logf": true, "Fail": true, "FailNow": true, "Helper": true}

type analysis struct {
	module string
	memo   map[*ssa.Function]*facts
}

type facts struct {
	callees []*ssa.Function
	unknown string // why this function's behavior is not provable
}

func (a *analysis) local(pkg *types.Package) bool {
	return pkg != nil && (pkg.Path() == a.module || strings.HasPrefix(pkg.Path(), a.module+"/") || strings.HasPrefix(pkg.Path(), a.module+"_test"))
}

func allowed(obj types.Object) bool {
	fn, ok := obj.(*types.Func)
	if !ok || fn.Pkg() == nil {
		return false
	}
	switch path := fn.Pkg().Path(); {
	case pureStd[path]:
		return true
	case path == "errors":
		return fn.Name() == "New"
	case path == "testing":
		return testingMethods[fn.Name()]
	}
	return false
}

// direct lists what one function calls, and gives up on anything it does not recognise.
func (a *analysis) direct(fn *ssa.Function) *facts {
	if f := a.memo[fn]; f != nil {
		return f
	}
	f := &facts{}
	a.memo[fn] = f
	unknown := func(why string) {
		if f.unknown == "" {
			f.unknown = fn.Name() + ": " + why
		}
	}
	var pkg *types.Package
	if obj := fn.Object(); obj != nil {
		pkg = obj.Pkg()
	} else if fn.Pkg != nil {
		pkg = fn.Pkg.Pkg
	} else if o := fn.Origin(); o != nil && o.Pkg != nil {
		pkg = o.Pkg.Pkg
	}
	if pkg != nil && !a.local(pkg) {
		if !allowed(fn.Object()) {
			unknown("calls " + fn.String())
		}
		return f
	}
	if len(fn.Blocks) == 0 {
		unknown("has no body to inspect")
		return f
	}
	var operands []*ssa.Value
	for _, block := range fn.Blocks {
		for _, instr := range block.Instrs {
			var callee ssa.Value // the one operand that may be a function
			switch in := instr.(type) {
			case ssa.CallInstruction:
				if _, ok := in.(*ssa.Go); ok {
					unknown("starts a goroutine")
				}
				call := in.Common()
				if _, builtin := call.Value.(*ssa.Builtin); builtin {
					callee = call.Value
				} else if target := call.StaticCallee(); target != nil && !call.IsInvoke() {
					callee = call.Value
					f.callees = append(f.callees, target)
				} else {
					unknown("calls through a function value or interface")
				}
			case *ssa.MakeClosure:
				unknown("creates a closure")
			case *ssa.Select, *ssa.Send, *ssa.MakeChan:
				unknown("uses channels")
			case *ssa.UnOp:
				if in.Op == token.ARROW {
					unknown("receives from a channel")
				}
			case *ssa.Range:
				if _, isMap := in.X.Type().Underlying().(*types.Map); isMap {
					unknown("ranges over a map, which has random order")
				}
			case *ssa.MakeInterface:
				// An interface can carry methods (String, Error) that std code calls back.
				t := in.X.Type()
				if _, basic := t.Underlying().(*types.Basic); !basic || types.NewMethodSet(t).Len() > 0 {
					unknown("puts a non-basic value into an interface")
				}
			}
			operands = instr.Operands(operands[:0])
			for _, op := range operands {
				switch v := (*op).(type) {
				case *ssa.Global:
					unknown("reads package variable " + v.Name())
				case *ssa.Function:
					if v != callee {
						unknown("uses " + v.Name() + " as a value")
					}
				}
			}
		}
	}
	return f
}

// reach returns everything a test can call, and the first reason it cannot be proven.
func (a *analysis) reach(root *ssa.Function) (seen map[*ssa.Function]bool, why string) {
	seen = map[*ssa.Function]bool{}
	todo := []*ssa.Function{root}
	for len(todo) > 0 {
		fn := todo[len(todo)-1]
		todo = todo[:len(todo)-1]
		if seen[fn] {
			continue
		}
		seen[fn] = true
		f := a.direct(fn)
		if why == "" {
			why = f.unknown
		}
		todo = append(todo, f.callees...)
	}
	return seen, why
}

type proof struct {
	tests    []Test // every test in the analysed packages
	affected []Test
	unproven []Test
	needed   map[body]bool // functions a slice must keep
	why      map[Test]string
}

func isTest(fn *ast.FuncDecl, info *types.Info) bool {
	if fn.Recv != nil || !testName.MatchString(fn.Name.Name) || !strings.HasPrefix(fn.Name.Name, "Test") {
		return false
	}
	sig, ok := info.Defs[fn.Name].Type().(*types.Signature)
	return ok && sig.Params().Len() == 1 && sig.Params().At(0).Type().String() == "*testing.T"
}

// prove type-checks the given package dirs and decides, per test, whether the change can reach it.
func prove(module string, dirs []string, changed []body) (*proof, error) {
	root, err := os.Getwd()
	if err != nil {
		return nil, err
	}
	patterns := make([]string, len(dirs))
	for i, d := range dirs {
		patterns[i] = "./" + filepath.ToSlash(d)
	}
	cfg := &packages.Config{Tests: true, Mode: packages.NeedName | packages.NeedFiles | packages.NeedCompiledGoFiles |
		packages.NeedImports | packages.NeedSyntax | packages.NeedTypes | packages.NeedTypesInfo | packages.NeedTypesSizes | packages.NeedForTest}
	loaded, err := packages.Load(cfg, patterns...)
	if err != nil {
		return nil, err
	}
	var pkgs []*packages.Package
	for _, p := range loaded {
		if strings.HasSuffix(p.ID, ".test") {
			continue // the generated test main
		}
		if len(p.Errors) > 0 {
			return nil, fmt.Errorf("does not type-check: %s", p.Errors[0])
		}
		pkgs = append(pkgs, p)
	}
	prog, built := ssautil.Packages(pkgs, ssa.InstantiateGenerics)
	prog.Build()
	a := &analysis{module: module, memo: map[*ssa.Function]*facts{}}
	where := func(fn *ssa.Function) body {
		if o := fn.Origin(); o != nil {
			fn = o
		}
		if !fn.Pos().IsValid() {
			return body{}
		}
		pos := prog.Fset.PositionFor(fn.Pos(), false)
		rel, err := filepath.Rel(root, pos.Filename)
		if err != nil {
			return body{}
		}
		return body{rel, pos.Line}
	}
	isChanged := map[body]bool{}
	for _, c := range changed {
		isChanged[c] = true
	}
	found := map[body]bool{}
	done := map[Test]bool{}
	result := &proof{needed: map[body]bool{}, why: map[Test]string{}}
	for i, p := range pkgs {
		if built[i] == nil {
			return nil, fmt.Errorf("no SSA for %s", p.ID)
		}
		for _, file := range p.Syntax {
			name := prog.Fset.PositionFor(file.Pos(), false).Filename
			rel, err := filepath.Rel(root, name)
			if err != nil {
				return nil, err
			}
			for _, c := range changed {
				if c.file == rel {
					found[c] = true
				}
			}
			if !strings.HasSuffix(rel, "_test.go") {
				continue
			}
			for _, decl := range file.Decls {
				fn, ok := decl.(*ast.FuncDecl)
				if !ok || !isTest(fn, p.TypesInfo) {
					continue
				}
				test := Test{filepath.Dir(rel), fn.Name.Name}
				if done[test] {
					continue
				}
				done[test] = true
				value := prog.FuncValue(p.TypesInfo.Defs[fn.Name].(*types.Func))
				if value == nil {
					return nil, fmt.Errorf("no SSA for %s", fn.Name.Name)
				}
				seen, why := a.reach(value)
				result.tests = append(result.tests, test)
				hit := why != ""
				if why != "" {
					result.unproven = append(result.unproven, test)
					result.why[test] = why
				}
				for f := range seen {
					hit = hit || isChanged[where(f)]
				}
				if hit {
					result.affected = append(result.affected, test)
					for f := range seen {
						result.needed[where(f)] = true
					}
				}
			}
		}
	}
	for _, c := range changed {
		if !found[c] {
			return nil, fmt.Errorf("%s is not part of the build on this platform", c.file)
		}
	}
	return result, nil
}

// ---- running ----

func goTest(dir string, args ...string) bool {
	cmd := exec.Command("go", append([]string{"test", "-count=1"}, args...)...)
	cmd.Dir, cmd.Stdout, cmd.Stderr = dir, os.Stdout, os.Stderr
	return cmd.Run() == nil
}

func pkgArgs(dirs []string) []string {
	args := make([]string, len(dirs))
	for i, d := range dirs {
		args[i] = "./" + filepath.ToSlash(d)
	}
	return args
}

// runTests runs the named tests, and compiles and vets every package in dirs.
func runTests(root string, tests []Test, dirs []string) bool {
	names := map[string]bool{}
	all := map[string]bool{}
	for _, d := range dirs {
		all[d] = true
	}
	for _, t := range tests {
		names[t.Name] = true
		all[t.Dir] = true
	}
	args := []string{"-run", "^(" + strings.Join(sortedKeys(names), "|") + ")$"}
	if len(names) <= 50 {
		args = append(args, "-v")
	}
	return goTest(root, append(args, pkgArgs(sortedKeys(all))...)...)
}

// reverse returns the changed dirs and everything that imports them; forward adds what those import.
func closure(imports map[string][]string, start []string, reverse bool) []string {
	seen := map[string]bool{}
	todo := slices.Clone(start)
	back := map[string][]string{}
	for from, tos := range imports {
		for _, to := range tos {
			back[to] = append(back[to], from)
		}
	}
	for len(todo) > 0 {
		d := todo[len(todo)-1]
		todo = todo[:len(todo)-1]
		if seen[d] {
			continue
		}
		seen[d] = true
		if reverse {
			todo = append(todo, back[d]...)
		} else {
			todo = append(todo, imports[d]...)
		}
	}
	return sortedKeys(seen)
}

func load() (*State, bool) {
	f, err := os.Open(stateFile)
	if err != nil {
		return nil, false
	}
	defer f.Close()
	s := &State{}
	return s, gob.NewDecoder(f).Decode(s) == nil
}

func save(s *State) {
	var buf bytes.Buffer
	if err := gob.NewEncoder(&buf).Encode(s); err != nil {
		return
	}
	if os.WriteFile(stateFile+".new", buf.Bytes(), 0o644) == nil {
		_ = os.Rename(stateFile+".new", stateFile)
	}
}

func run(mode string) int {
	envHash, env, err := environment()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 2
	}
	files, err := snapshot()
	if err != nil {
		fmt.Println("all:", err)
		if goTest(".", "./...") {
			return 0
		}
		return 1
	}
	hash := treeHash(envHash, files)
	state, ok := load()
	if !ok {
		state = &State{Passed: map[string][]Test{}}
	}
	// record remembers a passing tree, unless a file moved while the tests ran.
	record := func(unproven []Test) {
		after, err := snapshot()
		if err != nil || treeHash(envHash, after) != hash {
			return
		}
		state.Env, state.Files = envHash, files
		state.Passed[hash] = unproven
		save(state)
	}

	if mode == "record" {
		return runRecord(envHash, env, files, state)
	}
	if mode != "report" {
		if unproven, hit := state.Passed[hash]; hit && state.Global == "" {
			// This tree passed before, so it is the one to compare the next edit with.
			if len(unproven) == 0 {
				fmt.Println("cache hit")
				record(unproven)
				return 0
			}
			fmt.Printf("planned=%d unproven=%d (same files, but these cannot be cached)\n", len(unproven), len(unproven))
			if runTests(".", unproven, nil) {
				record(unproven)
				return 0
			}
			return 1
		}
	}

	var changed []body
	reason := "first run"
	if state.Files != nil && mode != "report" {
		reason = state.Global
		if state.Env != envHash {
			reason = "toolchain or build settings changed"
		}
		if reason == "" {
			changed, err = changedBodies(state.Files, files)
			if err != nil {
				reason = err.Error()
			}
		}
	}

	// everything runs the whole suite, then re-learns the module for next time.
	everything := func(why string) int {
		fmt.Println("all:", why)
		if !goTest(".", "./...") {
			return 1
		}
		global, module, imports := inspectModule(files, env)
		var unproven []Test
		if global == "" {
			p, err := prove(module, closure(imports, packageDirs(files), false), nil)
			if err != nil {
				global = err.Error()
			} else {
				unproven = p.unproven
			}
		}
		state.Global, state.Module, state.Imports = global, module, imports
		state.Passed = map[string][]Test{}
		record(unproven)
		return 0
	}

	if mode == "report" {
		global, module, imports := inspectModule(files, env)
		if global != "" {
			fmt.Println("module-wide:", global)
		}
		p, err := prove(module, closure(imports, packageDirs(files), false), nil)
		if err != nil {
			fmt.Println(err)
			return 1
		}
		reasons := map[string]int{}
		for _, why := range p.why {
			_, what, _ := strings.Cut(why, ": ")
			if strings.HasPrefix(what, "calls ") && !strings.HasPrefix(what, "calls through") {
				what = "calls a function outside the allowed list"
			} else if strings.HasPrefix(what, "uses ") && strings.HasSuffix(what, " as a value") {
				what = "uses a function as a value"
			} else if strings.HasPrefix(what, "reads package variable") {
				what = "reads a package variable"
			}
			reasons[what]++
		}
		fmt.Printf("tests=%d provable=%d\n", len(p.tests), len(p.tests)-len(p.unproven))
		for _, what := range sortedKeys(reasons) {
			fmt.Printf("  %d %s\n", reasons[what], what)
		}
		return 0
	}

	if reason != "" {
		return everything(reason)
	}
	dirSet := map[string]bool{}
	for _, c := range changed {
		dirSet[filepath.Dir(c.file)] = true
	}
	affectedDirs := closure(state.Imports, sortedKeys(dirSet), true)
	previous := state.Passed[treeHash(envHash, state.Files)]
	p, err := prove(state.Module, closure(state.Imports, affectedDirs, false), changed)
	if err != nil {
		return everything(err.Error())
	}
	// Unproven tests outside the analysed packages keep their old verdict: their code did not change.
	analysed := map[Test]bool{}
	for _, t := range p.tests {
		analysed[t] = true
	}
	planned, unproven := slices.Clone(p.affected), slices.Clone(p.unproven)
	for _, t := range previous {
		if !analysed[t] {
			planned, unproven = append(planned, t), append(unproven, t)
		}
	}
	fmt.Printf("planned=%d packages=%d unproven=%d\n", len(planned), len(affectedDirs), len(unproven))
	var good bool
	switch {
	case len(planned) > 2000:
		good = goTest(".", "./...")
	case mode == "slice" && len(unproven) == 0 && len(planned) > 0:
		good = runSlice(files, state.Imports, planned, affectedDirs, p.needed)
	default:
		good = runTests(".", planned, affectedDirs)
	}
	if !good {
		return 1
	}
	record(unproven)
	return 0
}

func packageDirs(files map[string][]byte) []string {
	dirs := map[string]bool{}
	for name := range files {
		if filepath.Ext(name) == ".go" && !ignoredDir(filepath.Dir(name)) {
			dirs[filepath.Dir(name)] = true
		}
	}
	return sortedKeys(dirs)
}
