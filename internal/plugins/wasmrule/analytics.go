package wasmrule

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"maps"
	"slices"
	"strings"

	"github.com/PanGan21/cloud-cost-detective/internal/analytics"
	"github.com/PanGan21/cloud-cost-detective/internal/domain"
)

// CheckRequest validates the request body of an analytics function against the schema of
// POST /query/<function>, with the texts of the API.
type CheckRequest func(function domain.QueryFunction, body []byte) error

// coverageFunction is the analytics function of GET /coverage. Its request is {}.
const coverageFunction = "coverage"

// function is an analytics function that a module can call, with the JSON of the API.
type function struct {
	// decode reads the request body into the request type of the function. It rejects unknown fields.
	decode func(body []byte) (any, error)
	run    func(ctx context.Context, e *analytics.Engine, req any) (any, error)
}

func query[Req, Res any](run func(*analytics.Engine, context.Context, Req) (Res, error)) function {
	return function{
		decode: func(body []byte) (any, error) {
			var req Req
			err := decodeStrict(body, &req)
			return req, err
		},
		run: func(ctx context.Context, e *analytics.Engine, req any) (any, error) { return run(e, ctx, req.(Req)) },
	}
}

// functions are the analytics functions of section 5.11.5, by name.
var functions = map[string]function{
	string(domain.QuerySummary):          query((*analytics.Engine).Summary),
	string(domain.QueryBreakdown):        query((*analytics.Engine).Breakdown),
	string(domain.QueryTrend):            query((*analytics.Engine).Trend),
	string(domain.QueryCompare):          query((*analytics.Engine).Compare),
	string(domain.QueryContributors):     query((*analytics.Engine).Contributors),
	string(domain.QueryRecords):          query((*analytics.Engine).Records),
	string(domain.QueryUnitCost):         query((*analytics.Engine).UnitCost),
	string(domain.QueryMetricSummary):    query((*analytics.Engine).MetricSummary),
	string(domain.QueryMetricSamples):    query((*analytics.Engine).MetricSamples),
	string(domain.QueryMetricDaily):      query((*analytics.Engine).MetricDaily),
	string(domain.QueryInventoryRecords): query((*analytics.Engine).InventoryRecords),
	coverageFunction: {
		decode: func(body []byte) (any, error) { return nil, decodeStrict(body, &struct{}{}) },
		run:    func(ctx context.Context, e *analytics.Engine, _ any) (any, error) { return e.Coverage(ctx) },
	},
}

// functionNames is the list of the functions for the error texts.
var functionNames = strings.Join(slices.Sorted(maps.Keys(functions)), ", ")

func decodeStrict(body []byte, v any) error {
	d := json.NewDecoder(bytes.NewReader(body))
	d.DisallowUnknownFields()
	if err := d.Decode(v); err != nil {
		return err
	}
	if d.More() {
		return errors.New("the JSON has more than one value")
	}
	return nil
}

// call runs one analytics call and returns the response JSON: {"result": ...} or {"error": "<text>"}.
func (s *session) call(ctx context.Context, body []byte) []byte {
	res, err := s.run(ctx, body)
	if err != nil {
		return errorResponse(err.Error())
	}
	out, err := json.Marshal(struct {
		Result any `json:"result"`
	}{res})
	if err != nil {
		slog.Warn("WASM rule: encode an analytics response", "error", err)
		return errorResponse("The tool could not encode the response.")
	}
	if len(out) > maxResponse {
		return errorResponse("The response is larger than 16 MB. Ask for less data, for example a shorter period or a lower limit.")
	}
	return out
}

// run validates the request like the API and runs the function. The text of each error is for the module.
func (s *session) run(ctx context.Context, body []byte) (any, error) {
	var req struct {
		Function string          `json:"function"`
		Request  json.RawMessage `json:"request"`
	}
	if err := decodeStrict(body, &req); err != nil {
		return nil, errors.New(`The request must be {"function": "<name>", "request": {...}}.`)
	}
	f, ok := functions[req.Function]
	if !ok {
		return nil, errors.New("The function is not an analytics function. Use one of " + functionNames + ".")
	}
	if req.Function != coverageFunction {
		if err := s.check(domain.QueryFunction(req.Function), req.Request); err != nil {
			return nil, err
		}
	}
	if err := analytics.CheckPeriods(req.Request); err != nil {
		e, _ := domain.AsError(err)
		return nil, errors.New(e.Detail)
	}
	in, err := f.decode(req.Request)
	if err != nil {
		return nil, errors.New("The request is not valid: " + err.Error())
	}
	res, err := f.run(ctx, s.engine, in)
	if err != nil {
		if e, ok := domain.AsError(err); ok {
			return nil, errors.New(e.Detail)
		}
		slog.Warn("WASM rule: an analytics call failed", "function", req.Function, "error", err)
		return nil, errors.New("The analytics function failed. The server log has the error.")
	}
	return res, nil
}

func errorResponse(text string) []byte {
	// A struct with one string field always marshals.
	out, _ := json.Marshal(struct {
		Error string `json:"error"`
	}{text})
	return out
}
