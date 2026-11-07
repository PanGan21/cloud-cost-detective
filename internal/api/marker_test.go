package api

import (
	"net/http"
	"regexp"
	"strings"
	"testing"

	"github.com/danielgtaylor/huma/v2"

	"github.com/PanGan21/cloud-cost-detective/internal/secrets"
)

var pathParam = regexp.MustCompile(`\{([^}]+)\}`)

// operations returns each operation of the OpenAPI document with its method and path.
func operations() map[string]*huma.Operation {
	out := map[string]*huma.Operation{}
	for path, item := range OpenAPI().Paths {
		for method, op := range map[string]*huma.Operation{
			http.MethodGet: item.Get, http.MethodPost: item.Post, http.MethodPut: item.Put, http.MethodDelete: item.Delete, http.MethodPatch: item.Patch,
		} {
			if op != nil {
				out[method+" "+path] = op
			}
		}
	}
	return out
}

func TestEachPathParameterIsDeclared(t *testing.T) {
	for route, op := range operations() {
		path := strings.SplitN(route, " ", 2)[1]
		for _, m := range pathParam.FindAllStringSubmatch(path, -1) {
			found := false
			for _, p := range op.Parameters {
				found = found || (p.In == "path" && p.Name == m[1])
			}
			if !found {
				t.Errorf("%s: the operation does not declare the path parameter %s", route, m[1])
			}
		}
	}
}

// The errors of each route never repeat a value of the path (section 10.4, item 10).
func TestErrorsDoNotRepeatThePath(t *testing.T) {
	t.Setenv(secrets.StoreEnvVar, "file")
	s := newTestServer(t, nil, true)
	const marker = "MARKER-77"
	for route := range operations() {
		method, path, _ := strings.Cut(route, " ")
		if !pathParam.MatchString(path) {
			continue
		}
		rec := s.do(t, method, pathParam.ReplaceAllString(path, marker), "application/json", strings.NewReader("{}"))
		if strings.Contains(rec.Body.String(), marker) {
			t.Errorf("%s: the answer repeats the path value: %s", route, rec.Body)
		}
	}
}
