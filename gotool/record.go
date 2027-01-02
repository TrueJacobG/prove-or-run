// Record mode: remember what each test package really ran, and skip it while none of that changed.
//
// The unit is a whole test binary, run exactly as `go test` runs it, so closures, interfaces,
// t.Run and package variables need no analysis. A package is skipped only when its last run
// passed, was repeatable, and every edit since is inside a function body it never executed.
package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
)

// Record is what one test package did the last time it passed.
type Record struct {
	Executed map[string]bool   // functions that ran, as "dir/file.go:Receiver.Name"
	Impure   string            // why the next run could differ with the same code, or ""
	Env      map[string]string // environment variables it read
}

const networkOnly = "needs the network"

// Outbound network is blocked; loopback stays open because httptest needs it.
const sandbox = `(version 1)(allow default)(deny network*)(allow network* (local ip "localhost:*"))(allow network* (remote ip "localhost:*"))`

// ---- the packages ----

type listed struct {
	Dir, ImportPath, Name     string
	ForTest                   string
	Standard                  bool
	Deps                      []string
	TestGoFiles, XTestGoFiles []string
	Error                     *struct{ Err string }
}

type testPkg struct {
	dir  string
	deps map[string]bool // module directories its test binary is built from
}

// packagesWithTests asks go which packages have tests, and what each test binary contains.
func packagesWithTests() (pkgs []testPkg, all []string, names map[string]string, err error) {
	root, err := os.Getwd()
	if err != nil {
		return nil, nil, nil, err
	}
	out, err := exec.Command("go", "list", "-test", "-deps", "-json=Dir,ImportPath,Name,ForTest,Standard,Deps,TestGoFiles,XTestGoFiles,Error", "./...").Output()
	if err != nil {
		return nil, nil, nil, err
	}
	byPath := map[string]listed{}
	names = map[string]string{}
	for dec := json.NewDecoder(bytes.NewReader(out)); ; {
		var p listed
		if err := dec.Decode(&p); err == io.EOF {
			break
		} else if err != nil {
			return nil, nil, nil, err
		}
		if p.Error != nil {
			return nil, nil, nil, fmt.Errorf("%s: %s", p.ImportPath, p.Error.Err)
		}
		byPath[p.ImportPath] = p
		names[p.ImportPath] = p.Name
	}
	local := func(p listed) (string, bool) {
		rel, err := filepath.Rel(root, p.Dir)
		return rel, err == nil && !p.Standard && rel != ".." && !strings.HasPrefix(rel, "../")
	}
	for _, path := range sortedKeys(byPath) {
		p := byPath[path]
		dir, ok := local(p)
		if !ok || p.ForTest != "" || strings.HasSuffix(path, ".test") {
			continue
		}
		all = append(all, path)
		binary, hasTests := byPath[path+".test"]
		if !hasTests || len(p.TestGoFiles)+len(p.XTestGoFiles) == 0 {
			continue
		}
		t := testPkg{dir: dir, deps: map[string]bool{dir: true}}
		for _, dep := range binary.Deps {
			if d, ok := local(byPath[dep]); ok {
				t.deps[d] = true
			}
		}
		pkgs = append(pkgs, t)
	}
	return pkgs, all, names, nil
}

// ---- functions ----

type function struct {
	key      string
	text     string
	empty    bool // no statements, so coverage cannot show that it ran
	from, to token.Position
	node     *ast.FuncDecl
}

func functions(name string, src []byte) (file *ast.File, result []function, err error) {
	set := token.NewFileSet()
	file, err = parser.ParseFile(set, name, src, parser.SkipObjectResolution)
	if err != nil {
		return nil, nil, err
	}
	seen := map[string]int{}
	for _, decl := range file.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Body == nil {
			continue
		}
		id := fn.Name.Name
		if fn.Recv != nil && len(fn.Recv.List) == 1 {
			t := fn.Recv.List[0].Type
			id = string(src[set.PositionFor(t.Pos(), false).Offset:set.PositionFor(t.End(), false).Offset]) + "." + id
		}
		seen[id]++ // init and _ may repeat
		from, to := set.PositionFor(fn.Body.Lbrace, false), set.PositionFor(fn.Body.Rbrace, false)
		result = append(result, function{
			key: fmt.Sprintf("%s:%s#%d", name, id, seen[id]), text: string(src[from.Offset : to.Offset+1]),
			empty: !slices.ContainsFunc(fn.Body.List, func(s ast.Stmt) bool { _, decl := s.(*ast.DeclStmt); return !decl }), from: from, to: to, node: fn,
		})
	}
	return file, result, nil
}

// ---- what changed ----

type edits struct {
	all        string          // run everything, and why
	structural map[string]bool // directories changed outside function bodies
	bodies     []function
	dirs       map[string]bool // directories with any Go change
}

func compare(old, new map[string][]byte) edits {
	e := edits{structural: map[string]bool{}, dirs: map[string]bool{}}
	names := map[string]bool{}
	for n := range old {
		names[n] = true
	}
	for n := range new {
		names[n] = true
	}
	for _, name := range sortedKeys(names) {
		a, before := old[name]
		b, after := new[name]
		if before && after && bytes.Equal(a, b) {
			continue
		}
		dir := filepath.Dir(name)
		// Test data, go.mod and any other non-Go file can be read in ways nobody declares.
		if filepath.Ext(name) != ".go" || ignoredDir(dir) {
			e.all = name + " changed"
			return e
		}
		e.dirs[dir] = true
		skelA, _, _, errA := split(name, a)
		skelB, _, _, errB := split(name, b)
		if !before || !after || errA != nil || errB != nil || skelA != skelB {
			e.structural[dir] = true
			continue
		}
		_, fa, _ := functions(name, a)
		_, fb, _ := functions(name, b)
		// A //line directive moves coverage positions away from the real ones.
		lineDirective := bytes.Contains(b, []byte("//line ")) || bytes.Contains(b, []byte("/*line "))
		for i := range fb {
			if fa[i].text == fb[i].text {
				continue
			}
			if lineDirective || fa[i].empty || strings.Contains(fa[i].text+fb[i].text, "//go:") || strings.HasSuffix(name, "_test.go") {
				e.structural[dir] = true
			}
			e.bodies = append(e.bodies, fb[i])
		}
	}
	return e
}

// ---- is a run repeatable? ----

// Standard packages whose results depend only on their arguments.
var steadyStd = map[string]bool{
	"bufio": true, "bytes": true, "cmp": true, "container/heap": true, "container/list": true, "context": true,
	"crypto/ed25519": true, "crypto/md5": true, "crypto/sha1": true, "crypto/sha256": true, "crypto/sha512": true, "encoding": true,
	"encoding/base64": true, "encoding/binary": true, "encoding/hex": true, "encoding/json": true, "encoding/pem": true,
	"encoding/xml": true, "errors": true, "flag": true, "fmt": true, "go/ast": true, "go/build/constraint": true,
	"go/constant": true, "go/format": true, "go/parser": true, "go/printer": true, "go/scanner": true,
	"go/token": true, "hash": true, "hash/crc32": true, "hash/fnv": true, "io": true, "io/fs": true, "iter": true,
	"log": true, "maps": true, "math": true, "math/bits": true, "net/url": true, "path": true, "path/filepath": true,
	"reflect": true, "regexp": true, "slices": true, "sort": true, "strconv": true, "strings": true, "sync": true,
	"sync/atomic": true, "testing": true, "testing/fstest": true, "testing/iotest": true, "text/tabwriter": true,
	"text/template": true, "unicode": true, "unicode/utf16": true, "unicode/utf8": true, "unsafe": true,
	"archive/zip": true, "compress/gzip": true,
	// Third party, checked by hand.
	"golang.org/x/tools/txtar": true,
}

// Parts of packages that are otherwise steady or watched.
var unsteadyNames = map[string]map[string]bool{
	"time":    {"Now": true, "Since": true, "Until": true, "Sleep": true, "After": true, "AfterFunc": true, "Tick": true, "NewTimer": true, "NewTicker": true},
	"os":      {"Environ": true, "Executable": true, "Getpid": true, "Getppid": true, "Hostname": true, "StartProcess": true, "FindProcess": true, "Pipe": true, "Stdin": true},
	"context": {"WithTimeout": true, "WithDeadline": true},
	"testing": {"AllocsPerRun": true, "Benchmark": true},
	// Signing is deterministic; making a key is not.
	"crypto/ed25519": {"GenerateKey": true},
}

// unsteady looks for sources of a different result in one piece of code.
func unsteady(node ast.Node, imports map[string]string, module string) (why string) {
	ast.Inspect(node, func(n ast.Node) bool {
		switch x := n.(type) {
		case *ast.GoStmt:
			why = "starts a goroutine"
		case *ast.SelectStmt:
			why = "uses select"
		case *ast.SelectorExpr:
			switch x.Sel.Name {
			case "Parallel":
				why = "may run tests in parallel"
			case "Go", "AfterFunc": // WaitGroup.Go and friends start goroutines without a go statement
				why = "may start a goroutine with " + x.Sel.Name
			}
			id, ok := x.X.(*ast.Ident)
			if !ok {
				return true
			}
			path, imported := imports[id.Name]
			switch {
			case !imported || path == module || strings.HasPrefix(path, module+"/"):
			case unsteadyNames[path][x.Sel.Name]:
				why = "uses " + path + "." + x.Sel.Name
			case path != "time" && path != "os" && !steadyStd[path]:
				why = "uses " + path
			}
		}
		return why == ""
	})
	return why
}

// importNames maps the name a file uses for each import to its path. A dot import has no name.
func importNames(file *ast.File, names map[string]string) (imports map[string]string, dot string) {
	imports = map[string]string{}
	for _, spec := range file.Imports {
		path, _ := strconv.Unquote(spec.Path.Value)
		name := names[path] // the package clause, which can differ from the path
		if spec.Name != nil {
			name = spec.Name.Name
		}
		if name == "." && !steadyStd[path] {
			dot = path
		}
		imports[name] = path
	}
	return imports, dot
}

// impurity reads the code that ran, the package's own tests and every package variable.
func impurity(t testPkg, executed map[string]bool, files map[string][]byte, module string, names map[string]string) string {
	for _, name := range sortedKeys(files) {
		dir := filepath.Dir(name)
		if filepath.Ext(name) != ".go" || !t.deps[dir] {
			continue
		}
		ownTest := strings.HasSuffix(name, "_test.go")
		if ownTest && dir != t.dir {
			continue
		}
		file, funcs, err := functions(name, files[name])
		if err != nil {
			return name + " does not parse"
		}
		imports, dot := importNames(file, names)
		// Names from a dot import cannot be told apart, so the whole import counts.
		if dot != "" && dot != module && !strings.HasPrefix(dot, module+"/") {
			return name + " dot-imports " + dot
		}
		for _, path := range imports {
			if path == "C" {
				return name + " uses cgo"
			}
		}
		for _, decl := range file.Decls {
			if gen, ok := decl.(*ast.GenDecl); ok && gen.Tok == token.VAR {
				if why := unsteady(gen, imports, module); why != "" {
					return name + " " + why
				}
			}
		}
		for _, f := range funcs {
			if ownTest || executed[f.key] {
				if why := unsteady(f.node.Body, imports, module); why != "" {
					return name + " " + why
				}
			}
		}
	}
	return ""
}

// ---- running one package ----

// executed turns a coverage profile into the set of functions that ran.
func executed(profile, module string, files map[string][]byte) (map[string]bool, error) {
	f, err := os.Open(profile)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	parsed := map[string][]function{}
	ran := map[string]bool{}
	for lines := bufio.NewScanner(f); lines.Scan(); {
		var name, rest string
		var line, col, endLine, endCol, statements, count int
		i := strings.LastIndex(lines.Text(), ":")
		if i < 0 || strings.HasPrefix(lines.Text(), "mode:") {
			continue
		}
		name, rest = lines.Text()[:i], lines.Text()[i+1:]
		if _, err := fmt.Sscanf(rest, "%d.%d,%d.%d %d %d", &line, &col, &endLine, &endCol, &statements, &count); err != nil {
			return nil, err
		}
		if count == 0 {
			continue
		}
		name = filepath.FromSlash(strings.TrimPrefix(name, module+"/"))
		funcs, ok := parsed[name]
		if !ok {
			if _, funcs, err = functions(name, files[name]); err != nil {
				return nil, err
			}
			parsed[name] = funcs
		}
		for _, fn := range funcs {
			after := line > fn.from.Line || line == fn.from.Line && col >= fn.from.Column
			before := line < fn.to.Line || line == fn.to.Line && col <= fn.to.Column
			if after && before {
				ran[fn.key] = true
			}
		}
	}
	return ran, nil
}

// watch reads go's own test log: the environment variables and files the test asked for.
func watch(log, pkgDir, tmp string) (env map[string]string, impure string) {
	env = map[string]string{}
	f, err := os.Open(log)
	if err != nil {
		return env, "no test log"
	}
	defer f.Close()
	root, _ := os.Getwd()
	goroot := runtime.GOROOT()
	cwd := filepath.Join(root, pkgDir)
	within := func(path, dir string) bool {
		return path == dir || strings.HasPrefix(path, dir+string(filepath.Separator))
	}
	for lines := bufio.NewScanner(f); lines.Scan(); {
		op, arg, ok := strings.Cut(lines.Text(), " ")
		if !ok || strings.HasPrefix(op, "#") {
			continue
		}
		if op == "getenv" {
			if arg != "TMPDIR" {
				env[arg] = os.Getenv(arg)
			}
			continue
		}
		path := arg
		if !filepath.IsAbs(path) {
			path = filepath.Join(cwd, path)
		}
		if op == "chdir" {
			cwd = path
		}
		switch {
		case within(path, tmp) || within(path, goroot) || path == os.DevNull:
		case !within(path, root):
			return env, "reads " + arg
		case op == "open" && filepath.Ext(path) == ".go":
			return env, "reads Go source " + arg
		}
	}
	return env, ""
}

type result struct {
	record Record
	output []byte
	ok     bool
}

func runRecorded(t testPkg, module, coverpkg string, files map[string][]byte, names map[string]string, needsNetwork bool) result {
	work, err := os.MkdirTemp("", "prove-or-run-record-")
	if err != nil {
		return result{output: []byte(err.Error())}
	}
	defer os.RemoveAll(work)
	// A private temporary directory: anything else in the shared one is outside the project.
	tmp := filepath.Join(work, "tmp")
	if err := os.Mkdir(tmp, 0o755); err != nil {
		return result{output: []byte(err.Error())}
	}
	if real, err := filepath.EvalSymlinks(tmp); err == nil {
		tmp = real
	}
	profile, log := filepath.Join(work, "cover"), filepath.Join(work, "testlog")
	command := []string{"go", "test", "-count=1", "-covermode=atomic", "-coverprofile=" + profile, "-coverpkg=" + coverpkg,
		"./" + filepath.ToSlash(t.dir), "-args", "-test.testlogfile=" + log}
	run := func(args []string) ([]byte, error) {
		cmd := exec.Command(args[0], args[1:]...)
		cmd.Env = append(os.Environ(), "TMPDIR="+tmp)
		return cmd.CombinedOutput()
	}
	var out []byte
	if runtime.GOOS == "darwin" && !needsNetwork {
		if out, err = run(append([]string{"sandbox-exec", "-p", sandbox}, command...)); err != nil {
			// A test that only passes with the network can never be skipped.
			needsNetwork = true
			out, err = run(command)
		}
	} else {
		out, err = run(command)
	}
	if err != nil {
		return result{output: out}
	}
	ran, err := executed(profile, module, files)
	if err != nil {
		return result{record: Record{Impure: "no coverage: " + err.Error()}, output: out, ok: true}
	}
	env, impure := watch(log, t.dir, tmp)
	if why := impurity(t, ran, files, module, names); why != "" {
		impure = why
	}
	if needsNetwork {
		impure = networkOnly
	}
	return result{record: Record{Executed: ran, Impure: impure, Env: env}, output: out, ok: true}
}

// ---- the mode ----

func countTests(dir string, files map[string][]byte) (n int) {
	for name, src := range files {
		if filepath.Dir(name) != dir || !strings.HasSuffix(name, "_test.go") {
			continue
		}
		_, funcs, _ := functions(name, src)
		for _, f := range funcs {
			if f.node.Recv == nil && testName.MatchString(f.node.Name.Name) && strings.HasPrefix(f.node.Name.Name, "Test") {
				n++
			}
		}
	}
	return n
}

func runRecord(envHash string, env map[string]string, files map[string][]byte, state *State) int {
	fail := func(why string) int {
		fmt.Println("all:", why)
		if goTest(".", "./...") {
			return 0
		}
		return 1
	}
	module, why := outsideInputs(files, env)
	if why != "" {
		return fail(why)
	}
	if module == "" {
		return fail("no go.mod here")
	}
	pkgs, all, names, err := packagesWithTests()
	if err != nil {
		return fail(err.Error())
	}
	var changed edits
	if state.Records != nil && state.Env == envHash {
		changed = compare(state.Files, files)
	} else {
		changed = edits{all: "no record for this toolchain and settings"}
	}
	records := map[string]Record{}
	var todo []testPkg
	total, running := 0, 0
	for _, t := range pkgs {
		tests := countTests(t.dir, files)
		total += tests
		record, known := state.Records[t.dir]
		why := changed.all
		switch {
		case why != "":
		case !known:
			why = "new"
		case record.Impure != "":
			why = record.Impure
		default:
			for name, value := range record.Env {
				if os.Getenv(name) != value {
					why = "environment variable " + name
				}
			}
			for dir := range t.deps {
				if changed.structural[dir] {
					why = "changed outside function bodies in " + dir
				}
			}
			for _, f := range changed.bodies {
				if record.Executed[f.key] {
					why = "ran " + f.key
				}
			}
		}
		if why == "" {
			records[t.dir] = record
			continue
		}
		fmt.Printf("run %s: %s\n", t.dir, why)
		todo = append(todo, t)
		running += tests
	}
	fmt.Printf("packages=%d/%d tests=%d/%d\n", len(todo), len(pkgs), running, total)

	// A skipped package must not hide a compile or vet error in what changed.
	var vet []string
	for _, dir := range sortedKeys(changed.dirs) {
		for name := range files {
			if filepath.Dir(name) == dir && filepath.Ext(name) == ".go" {
				vet = append(vet, dir)
				break
			}
		}
	}
	if len(vet) > 0 {
		cmd := exec.Command("go", append(append([]string{"vet"}, testVet...), pkgArgs(vet)...)...)
		cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
		if cmd.Run() != nil {
			return 1
		}
	}

	good := true
	var lock sync.Mutex
	var group sync.WaitGroup
	slots := make(chan struct{}, max(1, runtime.NumCPU()/2))
	coverpkg := strings.Join(all, ",")
	for _, t := range todo {
		group.Add(1)
		slots <- struct{}{}
		go func() {
			defer group.Done()
			r := runRecorded(t, module, coverpkg, files, names, state.Records[t.dir].Impure == networkOnly)
			lock.Lock()
			defer lock.Unlock()
			os.Stdout.Write(r.output)
			good = good && r.ok
			// A package that failed gets no record, so it runs again next time.
			if r.ok {
				records[t.dir] = r.record
			}
			<-slots
		}()
	}
	group.Wait()
	for _, dir := range sortedKeys(records) {
		if why := records[dir].Impure; why != "" {
			fmt.Printf("always %s: %s\n", dir, why)
		}
	}
	after, err := snapshot()
	if err == nil && treeHash(envHash, after) == treeHash(envHash, files) {
		state.Env, state.Files, state.Records = envHash, files, records
		save(state)
	}
	if !good {
		return 1
	}
	return 0
}
