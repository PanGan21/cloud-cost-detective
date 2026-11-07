package connectors_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// m6Packages are the packages of the M6 connectors. They send only GET requests (section 10.1, item 5).
var m6Packages = map[string]bool{
	"prometheus": true, "opencost": true, "kubernetes": true, "docker": true, "httpclient": true,
	"retry": true, "daily": true, "sourcefile": true, "fakes": true,
}

// writeMethods are the HTTP methods other than GET and HEAD.
var writeMethods = map[string]bool{
	"MethodPost": true, "MethodPut": true, "MethodPatch": true, "MethodDelete": true,
	"MethodConnect": true, "MethodOptions": true, "MethodTrace": true,
}

var writeLiterals = map[string]bool{"POST": true, "PUT": true, "PATCH": true, "DELETE": true}

// writeCalls are the write calls of client-go and of other clients.
var writeCalls = map[string]bool{
	"Create": true, "Update": true, "UpdateStatus": true, "Patch": true, "Apply": true, "ApplyStatus": true,
	"Delete": true, "DeleteCollection": true,
}

// TestNoWriteCalls searches the source of internal/connectors for calls that can change an external system
// (section 10.1, item 5). The guard of each connector enforces the same rule at run time.
func TestNoWriteCalls(t *testing.T) {
	fset := token.NewFileSet()
	files := 0
	err := filepath.WalkDir(".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") {
			return err
		}
		f, err := parser.ParseFile(fset, p, nil, 0)
		if err != nil {
			return err
		}
		files++
		m6 := m6Packages[strings.Split(filepath.ToSlash(p), "/")[0]]
		for _, problem := range writeOperations(f, m6) {
			t.Errorf("%s: %s", fset.Position(problem.pos), problem.text)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if files == 0 {
		t.Fatal("the test found no source files")
	}
}

type finding struct {
	pos  token.Pos
	text string
}

// writeOperations returns the write operations of one file. m6 adds the HTTP rules of the M6 packages.
func writeOperations(f *ast.File, m6 bool) []finding {
	var out []finding
	ast.Inspect(f, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.CallExpr:
			sel, ok := n.Fun.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			// sourcefile.Create writes a local file of the fetch, not an external system.
			if pkg, ok := sel.X.(*ast.Ident); ok && pkg.Name == "sourcefile" {
				return true
			}
			if writeCalls[sel.Sel.Name] {
				out = append(out, finding{n.Pos(), "the call " + sel.Sel.Name + " can change an external system"})
			}
			if pkg, ok := sel.X.(*ast.Ident); ok && m6 && pkg.Name == "http" && (sel.Sel.Name == "Post" || sel.Sel.Name == "PostForm") {
				out = append(out, finding{n.Pos(), "the call http." + sel.Sel.Name + " sends a POST request"})
			}
		case *ast.SelectorExpr:
			if pkg, ok := n.X.(*ast.Ident); ok && m6 && pkg.Name == "http" && writeMethods[n.Sel.Name] {
				out = append(out, finding{n.Pos(), "the M6 connectors send only GET requests, not http." + n.Sel.Name})
			}
		case *ast.BasicLit:
			if v, err := strconv.Unquote(n.Value); err == nil && n.Kind == token.STRING && m6 && writeLiterals[v] {
				out = append(out, finding{n.Pos(), "the M6 connectors send only GET requests, not " + v})
			}
		}
		return true
	})
	return out
}

func TestTheScanFindsWriteCalls(t *testing.T) {
	src := `package x
import "net/http"
func f() {
	client.CoreV1().Nodes().Delete(ctx, "n", opts)
	pv.Patch(ctx)
	http.NewRequest(http.MethodPost, "/", nil)
	http.NewRequest("PUT", "/", nil)
	http.Post("/", "", nil)
	sourcefile.Create(dir, "x", start, kind, header)
	s.opts.Store.DeleteConnection(ctx, id, now)
}`
	f, err := parser.ParseFile(token.NewFileSet(), "x.go", src, 0)
	if err != nil {
		t.Fatal(err)
	}
	if got := writeOperations(f, true); len(got) != 5 {
		t.Fatalf("want 5 findings, got %+v", got)
	}
	if got := writeOperations(f, false); len(got) != 2 {
		t.Fatalf("outside the M6 packages: want 2 findings, got %+v", got)
	}
}
