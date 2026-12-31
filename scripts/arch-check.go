//go:build ignore

// Run from the module root via make go-arch-check.
package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"go/ast"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

type listedPackage struct {
	ImportPath, Name, Dir, Export, ForTest string
	Module                                 *struct {
		Path string
		Main bool
	}
	Match, GoFiles, CgoFiles, TestGoFiles, XTestGoFiles []string
	Error                                               *struct{ Err string }
	Incomplete                                          bool
}

var failed bool

func report(format string, args ...any) {
	fmt.Fprintf(os.Stderr, format+"\n", args...)
	failed = true
}

func main() {
	// Keep partial metadata on illegal internal imports so we can name the source edge.
	cmd := exec.Command("go", "list", "-mod=readonly", "-e", "-test", "-deps", "-export",
		"-json=ImportPath,Name,Dir,Export,ForTest,Module,Match,GoFiles,CgoFiles,TestGoFiles,XTestGoFiles,Error,Incomplete",
		"./pkg/...", "./services/...")
	cmd.Stderr = os.Stderr
	data, err := cmd.Output()
	if err != nil {
		report("go list: %v", err)
	}
	exports := map[string]string{}
	var roots []listedPackage
	dec := json.NewDecoder(bytes.NewReader(data))
	for dec.More() {
		var p listedPackage
		if err := dec.Decode(&p); err != nil {
			report("go list JSON: %v", err)
			break
		}
		if p.Error != nil {
			report("%s: %s", p.ImportPath, p.Error.Err)
		} else if p.Incomplete {
			report("%s: incomplete package", p.ImportPath)
		}
		if p.Export != "" {
			exports[p.ImportPath] = p.Export
		}
		if len(p.Match) > 0 && p.ForTest == "" && p.Module != nil && p.Module.Main {
			roots = append(roots, p)
		}
	}
	if len(roots) == 0 {
		report("go list: no matching packages in current module")
	}
	fset := token.NewFileSet()
	imp := importer.ForCompiler(fset, "gc", func(path string) (io.ReadCloser, error) {
		return os.Open(exports[path])
	})
	for _, p := range roots {
		p.check(fset, imp)
	}
	if failed {
		os.Exit(1)
	}
}

func service(path, module string) string {
	suffix, ok := strings.CutPrefix(path, module+"/services/")
	if !ok {
		return ""
	}
	name, _, _ := strings.Cut(suffix, "/")
	return name
}

func (p listedPackage) check(fset *token.FileSet, imp types.Importer) {
	owner := service(p.ImportPath, p.Module.Path)
	var files []*ast.File
	for _, name := range slices.Concat(p.GoFiles, p.CgoFiles, p.TestGoFiles, p.XTestGoFiles) {
		path := filepath.Join(strings.TrimPrefix(p.ImportPath, p.Module.Path+"/"), name)
		src, err := os.ReadFile(filepath.Join(p.Dir, name))
		if err != nil {
			report("%s: %v", path, err)
			continue
		}
		file, err := parser.ParseFile(fset, path, src, parser.SkipObjectResolution)
		if err != nil {
			report("%s: %v", path, err)
		}
		if file == nil {
			continue
		}
		for _, spec := range file.Imports {
			target, _ := strconv.Unquote(spec.Path.Value)
			other := service(target, p.Module.Path)
			if other == "" || owner == other {
				continue
			}
			rule := "ARCH-002"
			if owner == "" {
				rule = "ARCH-001"
			} else if other == "gateway" {
				rule = "ARCH-003"
			}
			report("%s: %s: forbidden import %s, use shared pkg or generated contracts", fset.PositionFor(spec.Pos(), false), rule, target)
		}
		if owner != "" && !strings.HasSuffix(name, "_test.go") {
			files = append(files, file)
		}
	}
	if len(files) == 0 {
		return
	}
	info := types.Info{Uses: map[*ast.Ident]types.Object{}}
	cfg := types.Config{Importer: imp, FakeImportC: true, Error: func(err error) { report("%v", err) }}
	_, _ = cfg.Check(p.ImportPath, fset, files, &info)
	for _, file := range files {
		for n := range ast.Preorder(file) {
			switch node := n.(type) {
			case *ast.Ident:
				if fn, ok := info.Uses[node].(*types.Func); ok && fn.Pkg() != nil {
					checkAPI(fset.PositionFor(node.Pos(), false), fn)
				}
			case *ast.FuncDecl:
				if p.Name == "main" && node.Recv == nil && node.Name.Name == "main" && !startsService(node.Body, info, p.Module.Path) {
					report("%s: ARCH-006: call pkg/service.Main directly in main", fset.PositionFor(node.Pos(), false))
				}
			}
		}
	}
}

func checkAPI(pos token.Position, fn *types.Func) {
	name := fn.Name()
	switch fn.Pkg().Path() {
	case "os", "syscall":
		switch name {
		case "Getenv", "LookupEnv", "Environ", "ExpandEnv", "GetEnvironmentVariable", "GetEnvironmentStrings":
			report("%s: ARCH-004: use pkg/config instead of %s", pos, fn.FullName())
		}
	case "net/http":
		if recv := fn.Signature().Recv(); recv != nil && recv.Type().String() != "*net/http.Client" {
			return
		}
		switch name {
		case "Get", "Head", "Post", "PostForm", "Do":
			report("%s: ARCH-005: use generated RPC clients instead of %s", pos, fn.FullName())
		}
	case "connectrpc.com/connect":
		switch strings.TrimSuffix(name, "Simple") {
		case "NewClient", "NewUnaryHandler", "NewClientStreamHandler", "NewServerStreamHandler", "NewBidiStreamHandler":
			report("%s: ARCH-005: use generated RPC contracts instead of %s", pos, fn.FullName())
		}
	}
}

func startsService(body *ast.BlockStmt, info types.Info, module string) bool {
	if body == nil {
		return false
	}
	found := false
	ast.Inspect(body, func(n ast.Node) bool {
		switch expr := n.(type) {
		case *ast.FuncLit:
			return false
		case *ast.CallExpr:
			callee := ast.Unparen(expr.Fun)
			if sel, ok := callee.(*ast.SelectorExpr); ok {
				callee = sel.Sel
			}
			id, _ := callee.(*ast.Ident)
			fn, ok := info.Uses[id].(*types.Func)
			found = ok && fn.Pkg() != nil && fn.Pkg().Path() == module+"/pkg/service" && fn.Name() == "Main" && fn.Signature().Recv() == nil
		}
		return !found
	})
	return found
}
