package api

import (
	"encoding/json"
	"net/http"
	"strings"
	"sync"

	"github.com/danielgtaylor/huma/v2"

	"github.com/PanGan21/cloud-cost-detective/internal/domain"
)

var openAPI = sync.OnceValue(OpenAPI)

// CheckQuery validates the request body of an analytics function against the schema of POST /query/<function>,
// with the texts of the API. WASM rules use it, so that rules and the API share one schema (section 5.11.5).
func CheckQuery(function domain.QueryFunction, body []byte) error {
	doc := openAPI()
	path := doc.Paths[Prefix+"/query/"+strings.ReplaceAll(string(function), "_", "-")]
	if !function.Valid() || path == nil || path.Post == nil || path.Post.RequestBody == nil {
		return NewProblem(http.StatusNotFound, "This analytics function does not exist.", fixFor(http.StatusNotFound))
	}
	var v any
	if err := json.Unmarshal(body, &v); err != nil {
		return NewProblem(http.StatusBadRequest, notJSON, fixFor(http.StatusBadRequest))
	}
	pb := huma.NewPathBuffer([]byte{}, 0)
	pb.Push("body")
	res := &huma.ValidateResult{}
	huma.Validate(doc.Components.Schemas, path.Post.RequestBody.Content["application/json"].Schema, pb, huma.ModeWriteToServer, v, res)
	if len(res.Errors) > 0 {
		return newHumaError(http.StatusUnprocessableEntity, "validation failed", res.Errors...)
	}
	return nil
}
