package api

import (
	"net/http"
	"strings"
	"testing"
)

// A request that the schema rejects gets the type request-invalid and a plain sentence for each field.
func TestRequestValidationProblems(t *testing.T) {
	s := newTestServer(t, nil, true)
	for _, c := range []struct{ method, path, body, message string }{
		{http.MethodPost, "/connections", `{}`, "Add the field connector."},
		{http.MethodPost, "/connections", `{"connector":"prometheus","interval_hours":"x9"}`, "interval_hours must be a whole number."},
		{http.MethodPost, "/connections", `{"connector":"prometheus","zfield9":1}`, "The request has a field that is not known."},
		{http.MethodPost, "/connections/x/fetch?trigger=zz9", ``, "trigger must be manual or cli."},
		{http.MethodGet, "/connections/x/fetches?limit=9999", ``, "limit must be 500 or less."},
	} {
		rec := s.do(t, c.method, Prefix+c.path, "application/json", strings.NewReader(c.body))
		p := decodeProblem(t, rec, http.StatusUnprocessableEntity)
		if p.Type != ProblemRequestInvalid || len(p.Errors) != 1 || p.Errors[0].Message != c.message || p.Detail != c.message {
			t.Fatalf("%s %s: got %+v %+v", c.method, c.path, p, p.Errors)
		}
		// An error never repeats a value of the request.
		for _, value := range []string{"x9", "zfield9", "zz9", "9999"} {
			if strings.Contains(rec.Body.String(), value) {
				t.Fatalf("%s %s: the answer repeats %q: %s", c.method, c.path, value, rec.Body)
			}
		}
	}
}
