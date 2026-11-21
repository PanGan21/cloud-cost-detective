package rule

import (
	"errors"
	"testing"
)

func TestEvaluate(t *testing.T) {
	call := func(req []byte) []byte {
		if string(req) != `{"function":"summary","request":{"period":"x"}}` {
			t.Errorf("request %s", req)
		}
		return []byte(`{"error":"period is not valid."}`)
	}
	Register(func(ctx *Context, in Input) (Result, error) {
		var out map[string]any
		if err := ctx.Analytics("summary", map[string]string{"period": "x"}, &out); err != nil {
			return Result{}, err
		}
		return Result{Status: Evaluated}, nil
	})
	t.Cleanup(func() { registered = nil })
	for _, tc := range []struct{ input, want string }{
		{`{"abi":"ccd-rule/1"}`, `{"error":"period is not valid."}`},
		{`{"abi":"ccd-rule/2"}`, `{"error":"the module needs the ABI ccd-rule/1"}`},
		{`not json`, `{"error":"the input is not valid JSON"}`},
	} {
		if got := string(evaluate([]byte(tc.input), call)); got != tc.want {
			t.Errorf("input %s: got %s, want %s", tc.input, got, tc.want)
		}
	}
}

func TestAnalyticsResult(t *testing.T) {
	ctx := &Context{call: func([]byte) []byte { return []byte(`{"result":{"total":"12.50"}}`) }}
	var out struct{ Total string }
	if err := ctx.Analytics("summary", struct{}{}, &out); err != nil || out.Total != "12.50" {
		t.Errorf("got %+v, %v", out, err)
	}
	Register(func(*Context, Input) (Result, error) { return Result{}, errors.New("no data") })
	t.Cleanup(func() { registered = nil })
	if got := string(evaluate([]byte(`{"abi":"ccd-rule/1"}`), nil)); got != `{"error":"no data"}` {
		t.Errorf("got %s", got)
	}
}
