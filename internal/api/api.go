// Package api is the local HTTP server: the JSON API under /api/v1, its
// OpenAPI document, and the embedded web UI.
package api

import (
	"bytes"
	"context"
	"io"
	"io/fs"
	"net/http"
	"reflect"
	"strings"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humago"

	"github.com/PanGan21/cloud-cost-detective/internal/ai"
	"github.com/PanGan21/cloud-cost-detective/internal/analytics"
	"github.com/PanGan21/cloud-cost-detective/internal/connectors"
	"github.com/PanGan21/cloud-cost-detective/internal/domain"
	"github.com/PanGan21/cloud-cost-detective/internal/findings"
	"github.com/PanGan21/cloud-cost-detective/internal/ingest"
	"github.com/PanGan21/cloud-cost-detective/internal/jobs"
	"github.com/PanGan21/cloud-cost-detective/internal/plugins"
	"github.com/PanGan21/cloud-cost-detective/internal/reports"
	"github.com/PanGan21/cloud-cost-detective/internal/storage"
)

// Prefix is the path of API version 1. A breaking change needs a new prefix.
const Prefix = "/api/v1"

const (
	title   = "Cloud Cost Detective API"
	version = "1.0.0"
)

func init() {
	// huma reports its own errors, for example a body that is not valid, with this function.
	huma.NewError = newHumaError
	// Lists are never null in this API: handlers send an empty list, not a nil slice.
	huma.DefaultArrayNullable = false
}

// Deps are the core components that the API calls.
type Deps struct {
	Store     *storage.Store
	Ingest    *ingest.Ingester
	Analytics *analytics.Engine
	Findings  *findings.Service
	Reports   *reports.Service
	AI        *ai.Service
	Jobs      *jobs.Queue
	// Connections keeps the connections and their fetches (section 5.9).
	Connections *connectors.Service
	// Workspace is the name of the open workspace.
	Workspace string
	Version   string
	// LocalPathImports is false when the server binds to an address other than 127.0.0.1.
	LocalPathImports bool
	// Plugins is the plugin host of section 5.11.
	Plugins *plugins.Host
	// StartProgram starts a connector program after its enable and calls Info (section 5.11.2, step 5).
	StartProgram func(ctx context.Context, s plugins.Status) error
	// ProgramsChanged gets the programs after each scan and change of the plugins, so that a program that is no
	// longer on leaves the connectors.
	ProgramsChanged func(programs []plugins.Status)
}

// server holds the handlers of the API operations.
type server struct {
	Deps
}

// NewHandler returns the server handler. It serves the API under Prefix, and the
// web UI from ui for all other paths. The access checks of section 10.1 come first.
func NewHandler(ui fs.FS, deps Deps, access Access) http.Handler {
	mux := http.NewServeMux()
	newAPI(mux, &server{Deps: deps})
	mux.Handle(Prefix+"/", apiNotFound(mux))
	mux.Handle("/", uiHandler(ui))
	return secure(checkPeriods(mux), access)
}

// maxPeriodCheck is the largest JSON body that checkPeriods reads. A larger body goes to the operation unchanged.
const maxPeriodCheck = 1 << 20

// checkPeriods refuses a JSON body with a period that ends before it starts, with a plain text. Without it, the
// decode of the period fails, and the answer says only that the body is not valid JSON.
func checkPeriods(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Body == nil || !strings.HasPrefix(r.URL.Path, Prefix+"/") || !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
			next.ServeHTTP(w, r)
			return
		}
		body, err := io.ReadAll(io.LimitReader(r.Body, maxPeriodCheck+1))
		if err != nil {
			writeProblem(w, NewProblem(http.StatusBadRequest, "The request body cannot be read.", "Send the request again."))
			return
		}
		r.Body = struct {
			io.Reader
			io.Closer
		}{io.MultiReader(bytes.NewReader(body), r.Body), r.Body}
		if len(body) <= maxPeriodCheck {
			if e, ok := domain.AsError(analytics.CheckPeriods(body)); ok {
				p := NewProblem(http.StatusUnprocessableEntity, e.Detail, e.Fix)
				p.Type = ProblemRequestInvalid
				writeProblem(w, p)
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

// OpenAPI returns the OpenAPI 3.1 document of the API.
func OpenAPI() *huma.OpenAPI {
	return newAPI(http.NewServeMux(), nil).OpenAPI()
}

// newAPI registers the operations. With a nil server, the handlers exist
// only for the OpenAPI document and must not run.
func newAPI(mux *http.ServeMux, s *server) huma.API {
	api := humago.New(mux, config())
	registerSchemas(api.OpenAPI().Components.Schemas)
	registerWorkspace(api, s)
	registerJobs(api, s)
	registerImports(api, s)
	registerMappings(api, s)
	registerResources(api, s)
	registerQuery(api, s)
	registerMetrics(api, s)
	registerViews(api, s)
	registerSettings(api, s)
	registerAnalysis(api, s)
	registerFindings(api, s)
	registerSavings(api, s)
	registerReports(api, s)
	registerAI(api, s)
	registerConnections(api, s)
	registerPlugins(api, s)
	addDefaultProblem(api)
	return api
}

func config() huma.Config {
	c := huma.DefaultConfig(title, version)
	// No "$schema" links in responses, no docs page that loads scripts from the internet, no schema endpoint.
	c.CreateHooks = nil
	c.DocsPath = ""
	c.SchemasPath = ""
	c.OpenAPIPath = Prefix + "/openapi"
	c.Info.Description = "The local API of Cloud Cost Detective. Money is always an object with a decimal string and a currency code. Errors use Problem Details (RFC 9457) with the extra field \"fix\"."
	c.Components.SecuritySchemes = map[string]*huma.SecurityScheme{
		"bearer": {Type: "http", Scheme: "bearer", Description: "The access token from server.json."},
		"cookie": {Type: "apiKey", In: "cookie", Name: "ccd_token", Description: "The access token that the UI receives at start."},
	}
	c.Security = []map[string][]string{{"bearer": {}}, {"cookie": {}}}
	return c
}

// operation describes one API operation. Each operation documents the errors
// in errs and a default Problem response for all other errors.
func operation(method, path, id, tag, summary, description string, errs []int) huma.Operation {
	return huma.Operation{
		OperationID: id,
		Method:      method,
		Path:        Prefix + path,
		Summary:     summary,
		Description: description,
		Tags:        []string{tag},
		Errors:      errs,
	}
}

// accepted marks an operation that starts a job and answers 202 Accepted.
func accepted(op huma.Operation) huma.Operation {
	op.DefaultStatus = http.StatusAccepted
	return op
}

// created marks an operation that makes a new item and answers 201 Created.
func created(op huma.Operation) huma.Operation {
	op.DefaultStatus = http.StatusCreated
	return op
}

// download documents a streamed file response of one media type.
func download(op huma.Operation, mediaType string) huma.Operation {
	op.Responses = map[string]*huma.Response{
		"200": {
			Description: "The file. The Content-Disposition header gives its name.",
			Headers: map[string]*huma.Header{
				"Content-Disposition": {Schema: &huma.Schema{Type: huma.TypeString}},
			},
			Content: map[string]*huma.MediaType{
				mediaType: {Schema: &huma.Schema{Type: huma.TypeString}},
			},
		},
	}
	return op
}

// addDefaultProblem documents a Problem response for the errors that an
// operation does not list, for example 401 or 500.
func addDefaultProblem(api huma.API) {
	ref := api.OpenAPI().Components.Schemas.Schema(reflect.TypeFor[Problem](), true, "Problem")
	for _, item := range api.OpenAPI().Paths {
		for _, op := range []*huma.Operation{item.Get, item.Post, item.Put, item.Delete} {
			if op == nil {
				continue
			}
			op.Responses["default"] = &huma.Response{
				Description: "Error",
				Content:     map[string]*huma.MediaType{"application/problem+json": {Schema: ref}},
			}
			// huma answers a request with no body with 400 before the handler runs.
			if op.RequestBody != nil && op.RequestBody.Required {
				op.Responses["400"] = &huma.Response{
					Description: "Bad Request: the request has no body.",
					Content:     map[string]*huma.MediaType{"application/problem+json": {Schema: ref}},
				}
			}
		}
	}
}
