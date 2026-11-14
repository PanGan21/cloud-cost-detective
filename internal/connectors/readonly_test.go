package connectors_test

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// scanRules are the rules of one package beyond the write calls of all packages (sections 5.12.8, 5.12.11, and 10.1, item 5).
type scanRules struct {
	// getOnly: the package sends only GET requests.
	getOnly bool
	// postQuery: each request is GET, except one http.MethodPost in the function postQuery. The guard permits only
	// the fixed request shapes of the package.
	postQuery bool
	// methodPrefixes are the name prefixes of SDK methods that write, for example Put of s3.Client.PutObject.
	methodPrefixes []string
	// sqlWords: the string literals contain no SQL word that writes.
	sqlWords bool
	// noImports are the import paths that the package must not use.
	noImports []string
	// noRequests: the package builds no net/http request. Its SDK builds the requests.
	noRequests bool
}

// packageRules are the rules of each package. "" is the package internal/connectors. The scan fails on a package that
// is not in the list. The fakes are servers, so their method checks do not send requests.
var packageRules = map[string]scanRules{
	"": {}, "fakes": {},
	"prometheus": {getOnly: true}, "opencost": {getOnly: true}, "kubernetes": {getOnly: true}, "docker": {getOnly: true},
	"httpclient": {getOnly: true}, "retry": {getOnly: true}, "daily": {getOnly: true}, "sourcefile": {getOnly: true},
	"billing": {getOnly: true}, "azureexport": {getOnly: true}, "azurecli": {getOnly: true}, "awsauth": {getOnly: true},
	"awsexport": {
		getOnly:        true,
		methodPrefixes: []string{"Put", "Delete", "Copy", "Create", "Upload", "Restore", "Abort", "Complete", "Write", "Select"},
		noImports:      []string{"github.com/aws/aws-sdk-go-v2/feature/s3/manager"},
	},
	"awscostapi":   {methodPrefixes: []string{"Create", "Update", "Delete", "Start", "Provide", "Tag", "Untag"}, noRequests: true},
	"azurecostapi": {postQuery: true},
	"bigquery":     {postQuery: true, sqlWords: true},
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

// noCredentialCalls are the calls that can read the credentials of the computer or of the metadata service
// (section 5.12.4). The value is the package of the call, or "" for each package.
var noCredentialCalls = map[string]string{
	"FindDefaultCredentials": "", "ComputeTokenSource": "", "DefaultTokenSource": "", "DefaultClient": "google",
}

// noImportsAll are the import paths that no package may use.
var noImportsAll = []string{"cloud.google.com/go/compute/metadata"}

// sqlWrite finds the SQL words in capitals that change data or tables (section 5.12.8).
var sqlWrite = regexp.MustCompile(`\b(INSERT|UPDATE|DELETE|MERGE|CREATE|DROP|ALTER|TRUNCATE|GRANT|REVOKE|CALL|EXPORT)\b`)

// TestNoWriteCalls searches the source of internal/connectors for calls that can change an external system
// (section 10.1, item 5). The guard of each connector enforces the same rule at run time.
func TestNoWriteCalls(t *testing.T) {
	fset := token.NewFileSet()
	files := 0
	posts := map[string]int{}
	err := filepath.WalkDir(".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") {
			return err
		}
		f, err := parser.ParseFile(fset, p, nil, 0)
		if err != nil {
			return err
		}
		files++
		pkg := ""
		if dir := filepath.ToSlash(filepath.Dir(p)); dir != "." {
			pkg = strings.Split(dir, "/")[0]
		}
		rules, known := packageRules[pkg]
		if !known {
			return fmt.Errorf("%s: add the package %s to packageRules", p, pkg)
		}
		problems, n := writeOperations(f, rules)
		posts[pkg] += n
		for _, problem := range problems {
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
	for pkg, n := range posts {
		if n > 1 {
			t.Errorf("%s: the function postQuery may send one POST request, not %d", pkg, n)
		}
	}
}

type finding struct {
	pos  token.Pos
	text string
}

// writeOperations returns the write operations of one file, and the number of POST requests that the function
// postQuery makes in a postQuery package.
func writeOperations(f *ast.File, rules scanRules) ([]finding, int) {
	var out []finding
	posts := 0
	packages := map[string]bool{}
	for _, imp := range f.Imports {
		p, _ := strconv.Unquote(imp.Path.Value)
		if slices.Contains(rules.noImports, p) || slices.Contains(noImportsAll, p) {
			out = append(out, finding{imp.Pos(), "the package must not import " + p})
		}
		name := path.Base(p)
		if imp.Name != nil {
			name = imp.Name.Name
		}
		packages[name] = true
	}
	implied := impliedTypes(f)
	for _, decl := range f.Decls {
		fn := ""
		if d, ok := decl.(*ast.FuncDecl); ok {
			fn = d.Name.Name
		}
		ast.Inspect(decl, func(n ast.Node) bool {
			switch n := n.(type) {
			case *ast.CallExpr:
				found, post := writeCall(n, rules, packages, fn)
				out = append(out, found...)
				posts += post
			case *ast.CompositeLit:
				out = append(out, requestLiteral(n, implied[n], rules, fn)...)
			case *ast.AssignStmt:
				for i, lhs := range n.Lhs {
					if sel, ok := lhs.(*ast.SelectorExpr); ok && sel.Sel.Name == "Method" && len(n.Rhs) == len(n.Lhs) &&
						!methodAllowed(n.Rhs[i], rules, fn) {
						out = append(out, finding{n.Pos(), "a request method must be http.MethodGet"})
					}
				}
			case *ast.SelectorExpr:
				if pkg, ok := n.X.(*ast.Ident); ok && pkg.Name == "http" && writeMethods[n.Sel.Name] &&
					(rules.getOnly || rules.postQuery && n.Sel.Name != "MethodPost") {
					out = append(out, finding{n.Pos(), "the package sends only GET requests, not http." + n.Sel.Name})
				}
			case *ast.BasicLit:
				v, err := strconv.Unquote(n.Value)
				if err != nil || n.Kind != token.STRING {
					return true
				}
				// The guard and the operations of a postQuery package name the method POST.
				if writeLiterals[v] && (rules.getOnly || rules.postQuery && v != "POST") {
					out = append(out, finding{n.Pos(), "the package sends only GET requests, not " + v})
				}
				if rules.sqlWords && sqlWrite.MatchString(v) {
					out = append(out, finding{n.Pos(), "the text has the SQL word " + sqlWrite.FindString(v)})
				}
			}
			return true
		})
	}
	return out, posts
}

// writeCall examines one call. post is 1 for the POST request of the function postQuery.
func writeCall(n *ast.CallExpr, rules scanRules, packages map[string]bool, fn string) (out []finding, post int) {
	sel, ok := n.Fun.(*ast.SelectorExpr)
	if !ok {
		return nil, 0
	}
	x, isIdent := sel.X.(*ast.Ident)
	// sourcefile.Create writes a local file of the fetch, not an external system.
	if isIdent && x.Name == "sourcefile" {
		return nil, 0
	}
	name := sel.Sel.Name
	if p, ok := noCredentialCalls[name]; ok && (p == "" || isIdent && x.Name == p) {
		out = append(out, finding{n.Pos(), "the call " + name + " can read the credentials of the computer or of the metadata service"})
	}
	if rules.noRequests && isIdent && x.Name == "http" && slices.Contains([]string{"NewRequest", "NewRequestWithContext", "Get", "Head", "Post", "PostForm"}, name) {
		out = append(out, finding{n.Pos(), "the package must not build a net/http request"})
	}
	if writeCalls[name] {
		out = append(out, finding{n.Pos(), "the call " + name + " can change an external system"})
	}
	if (rules.getOnly || rules.postQuery) && (name == "Post" || name == "PostForm") {
		out = append(out, finding{n.Pos(), "the call " + name + " sends a POST request"})
	}
	// A call on a value, not a function of a package, is a method call of an SDK client.
	if !isIdent || !packages[x.Name] {
		for _, prefix := range rules.methodPrefixes {
			if strings.HasPrefix(name, prefix) {
				out = append(out, finding{n.Pos(), "the method " + name + " can change an external system"})
				break
			}
		}
	}
	if !rules.postQuery || !isIdent || x.Name != "http" || (name != "NewRequest" && name != "NewRequestWithContext") {
		return out, 0
	}
	arg := n.Args[0]
	if name == "NewRequestWithContext" {
		arg = n.Args[1]
	}
	method, _ := arg.(*ast.SelectorExpr)
	switch {
	case method != nil && method.Sel.Name == "MethodGet":
		return out, 0
	case method != nil && method.Sel.Name == "MethodPost" && fn == "postQuery":
		return out, 1
	}
	return append(out, finding{n.Pos(), "only the function postQuery may send a POST request, and other requests use http.MethodGet"}), 0
}

// impliedTypes returns the type name of each composite literal with no type in a slice, an array, or a map, for
// example Operation for {Method: ..., Path: ...} in []connectors.Operation{...}.
func impliedTypes(f *ast.File) map[*ast.CompositeLit]string {
	out := map[*ast.CompositeLit]string{}
	ast.Inspect(f, func(n ast.Node) bool {
		lit, ok := n.(*ast.CompositeLit)
		if !ok {
			return true
		}
		var elem ast.Expr
		switch t := lit.Type.(type) {
		case *ast.ArrayType:
			elem = t.Elt
		case *ast.MapType:
			elem = t.Value
		}
		name := typeName(elem)
		if elem == nil {
			name = out[lit]
		}
		for _, e := range lit.Elts {
			if kv, ok := e.(*ast.KeyValueExpr); ok {
				e = kv.Value
			}
			if inner, ok := e.(*ast.CompositeLit); ok && inner.Type == nil {
				out[inner] = name
			}
		}
		return true
	})
	return out
}

func typeName(e ast.Expr) string {
	switch t := e.(type) {
	case *ast.Ident:
		return t.Name
	case *ast.SelectorExpr:
		return t.Sel.Name
	case *ast.StarExpr:
		return typeName(t.X)
	}
	return ""
}

// requestLiteral examines a composite literal with a field Method. The guard operations of a connector are not
// requests, so the type Operation can have each method.
func requestLiteral(lit *ast.CompositeLit, implied string, rules scanRules, fn string) []finding {
	var out []finding
	if sel, ok := lit.Type.(*ast.SelectorExpr); ok && rules.noRequests && typeName(sel.X) == "http" && sel.Sel.Name == "Request" {
		out = append(out, finding{lit.Pos(), "the package must not build a net/http request"})
	}
	name := typeName(lit.Type)
	if lit.Type == nil {
		name = implied
	}
	if name == "Operation" {
		return out
	}
	for _, e := range lit.Elts {
		kv, ok := e.(*ast.KeyValueExpr)
		if !ok {
			continue
		}
		if key, isIdent := kv.Key.(*ast.Ident); isIdent && key.Name == "Method" && !methodAllowed(kv.Value, rules, fn) {
			out = append(out, finding{kv.Pos(), "a request method must be http.MethodGet"})
		}
	}
	return out
}

// methodAllowed reports whether a package may set the method of a request to v: http.MethodGet, or http.MethodPost in
// the function postQuery of a postQuery package. A package with no GET rule may set each method.
func methodAllowed(v ast.Expr, rules scanRules, fn string) bool {
	if !rules.getOnly && !rules.postQuery {
		return true
	}
	sel, ok := v.(*ast.SelectorExpr)
	if !ok || typeName(sel.X) != "http" {
		return false
	}
	return sel.Sel.Name == "MethodGet" || rules.postQuery && fn == "postQuery" && sel.Sel.Name == "MethodPost"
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
	if got, _ := writeOperations(f, scanRules{getOnly: true}); len(got) != 5 {
		t.Fatalf("want 5 findings, got %+v", got)
	}
	if got, _ := writeOperations(f, scanRules{}); len(got) != 2 {
		t.Fatalf("outside the GET packages: want 2 findings, got %+v", got)
	}
}

func TestTheScanFindsTheWritesOfBillingPackages(t *testing.T) {
	cases := []struct {
		name  string
		rules scanRules
		src   string
		want  int
		posts int
	}{
		{"post in postQuery", packageRules["bigquery"], `package x
import "net/http"
var ops = []Operation{{Method: http.MethodPost, Path: "/queries"}, {Method: "POST", Path: "/token"}}
func postQuery() { http.NewRequestWithContext(ctx, http.MethodPost, u, nil) }
func get() { http.NewRequestWithContext(ctx, http.MethodGet, u, nil) }`, 0, 1},
		{"post outside postQuery", packageRules["azurecostapi"], `package x
import "net/http"
func other() { http.NewRequestWithContext(ctx, http.MethodPost, u, nil) }
func other2() { http.NewRequest("POST", u, nil) }
func put() { _ = http.MethodPut; _ = "DELETE"; c.Post(u, "", nil) }`, 5, 0},
		{"SQL words", packageRules["bigquery"], "package x\nconst q = `SELECT * FROM t`\nconst d = \"DROP TABLE t\"\nconst m = `MERGE INTO t`\nconst ok = \"Insert a row\"", 2, 0},
		{"S3 writes", packageRules["awsexport"], `package x
import (
	"io"
	"os"
	_ "github.com/aws/aws-sdk-go-v2/feature/s3/manager"
)
func f() {
	client.PutObject(ctx, in)
	client.CopyObject(ctx, in)
	client.ListObjectsV2(ctx, in)
	client.GetObject(ctx, in)
	io.Copy(f, body)
	os.OpenFile(p, flags, 0o600)
}`, 3, 0},
		{"Cost Explorer writes", packageRules["awscostapi"], `package x
func f() {
	client.CreateAnomalyMonitor(ctx, in)
	client.UpdateCostAllocationTagsStatus(ctx, in)
	client.StartCostAllocationTagBackfill(ctx, in)
	client.TagResource(ctx, in)
	client.GetCostAndUsage(ctx, in)
}`, 4, 0},
		{"request methods", packageRules["azureexport"], `package x
import "net/http"
func f(m string) {
	req := &http.Request{Method: m}
	req.Method = strings.ToUpper("post")
	ok := &http.Request{Method: http.MethodGet}
	ok.Method = http.MethodGet
}`, 2, 0},
		{"request methods outside postQuery", packageRules["bigquery"], `package x
import "net/http"
var ops = []Operation{{Method: m, Path: "/x"}}
func postQuery() { _ = &http.Request{Method: http.MethodPost} }
func other() {
	r := &http.Request{Method: http.MethodPost}
	r.Method = http.MethodPost
}`, 2, 0},
		{"requests of the AWS SDK only", packageRules["awscostapi"], `package x
import "net/http"
var ops = []connectors.Operation{{Method: http.MethodPost, Path: "/"}}
func f() {
	http.NewRequestWithContext(ctx, http.MethodPost, u, nil)
	_ = &http.Request{Method: http.MethodPost}
	http.Get(u)
}`, 3, 0},
		{"credentials of the computer", packageRules["fakes"], `package x
import _ "cloud.google.com/go/compute/metadata"
func f() {
	google.FindDefaultCredentials(ctx)
	google.ComputeTokenSource("")
	google.DefaultTokenSource(ctx)
	google.DefaultClient(ctx)
	http.DefaultClient.Do(req)
}`, 5, 0},
	}
	for _, c := range cases {
		f, err := parser.ParseFile(token.NewFileSet(), "x.go", c.src, 0)
		if err != nil {
			t.Fatal(err)
		}
		if got, posts := writeOperations(f, c.rules); len(got) != c.want || posts != c.posts {
			t.Errorf("%s: want %d findings and %d posts, got %+v and %d", c.name, c.want, c.posts, got, posts)
		}
	}
}
