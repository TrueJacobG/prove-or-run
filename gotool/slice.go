package main

import (
	"bytes"
	"errors"
	"go/ast"
	"go/parser"
	"go/printer"
	"go/token"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// The checks `go test` runs, so a slice does not lose them.
var testVet = []string{"-atomic", "-bool", "-buildtags", "-directive", "-errorsas", "-ifaceassert", "-nilfunc", "-printf", "-stringintconv", "-tests"}

var errMethods = errors.New("methods")

// cut keeps every declaration of a file except the functions no planned test can reach.
func cut(name string, src []byte, needed map[body]bool) ([]byte, bool, error) {
	set := token.NewFileSet()
	file, err := parser.ParseFile(set, name, src, parser.SkipObjectResolution)
	if err != nil {
		return nil, false, err
	}
	// A method can be needed by an interface, and can call anything. Do not cut around one.
	if slices.ContainsFunc(file.Decls, func(d ast.Decl) bool { fn, ok := d.(*ast.FuncDecl); return ok && fn.Recv != nil }) {
		return nil, false, errMethods
	}
	kept := 0
	file.Decls = slices.DeleteFunc(file.Decls, func(d ast.Decl) bool {
		fn, ok := d.(*ast.FuncDecl)
		if ok && !needed[body{name, set.PositionFor(fn.Name.Pos(), false).Line}] {
			return true
		}
		if gen, ok := d.(*ast.GenDecl); !ok || gen.Tok != token.IMPORT {
			kept++
		}
		return false
	})
	used := map[string]bool{}
	ast.Inspect(file, func(n ast.Node) bool {
		if sel, ok := n.(*ast.SelectorExpr); ok {
			if id, ok := sel.X.(*ast.Ident); ok {
				used[id.Name] = true
			}
		}
		return true
	})
	for _, d := range file.Decls {
		if gen, ok := d.(*ast.GenDecl); ok && gen.Tok == token.IMPORT {
			for _, spec := range gen.Specs {
				imp := spec.(*ast.ImportSpec)
				p, _ := strconv.Unquote(imp.Path.Value)
				local := path.Base(p)
				if imp.Name != nil {
					local = imp.Name.Name
				}
				if !used[local] && local != "_" && local != "." {
					imp.Name = ast.NewIdent("_")
				}
			}
		}
	}
	file.Comments = nil
	var out bytes.Buffer
	// Build constraints are comments, so keep the lines above the package clause.
	head := src[:set.Position(file.Package).Offset]
	out.Write(head)
	err = printer.Fprint(&out, set, file)
	return out.Bytes(), kept > 0, err
}

// runSlice copies the planned tests and what they call into a temporary module, and tests that.
func runSlice(files map[string][]byte, imports map[string][]string, tests []Test, affected []string, needed map[body]bool) bool {
	vet := exec.Command("go", append(append([]string{"vet"}, testVet...), pkgArgs(affected)...)...)
	vet.Stdout, vet.Stderr = os.Stdout, os.Stderr
	if vet.Run() != nil {
		return false
	}
	dir, err := os.MkdirTemp("", "prove-or-run-cut-")
	if err != nil {
		return false
	}
	defer os.RemoveAll(dir)
	out := map[string][]byte{"go.mod": files["go.mod"]}
	if sum, ok := files["go.sum"]; ok {
		out["go.sum"] = sum
	}
	var testDirs []string
	for _, t := range tests {
		testDirs = append(testDirs, t.Dir)
	}
	slices.Sort(testDirs)
	testDirs = slices.Compact(testDirs)
	// Every package the tests import, even one with only types or constants.
	dirs := map[string]bool{}
	for _, d := range closure(imports, testDirs, false) {
		dirs[d] = true
	}
	for name, src := range files {
		if filepath.Ext(name) != ".go" || !dirs[filepath.Dir(name)] {
			continue
		}
		code, keep, err := cut(name, src, needed)
		if err != nil {
			return runTests(".", tests, affected)
		}
		if keep || !strings.HasSuffix(name, "_test.go") {
			out[name] = code
		}
	}
	for name, src := range out {
		target := filepath.Join(dir, name)
		if os.MkdirAll(filepath.Dir(target), 0o755) != nil || os.WriteFile(target, src, 0o644) != nil {
			return runTests(".", tests, affected)
		}
	}
	return runTests(dir, tests, testDirs)
}
