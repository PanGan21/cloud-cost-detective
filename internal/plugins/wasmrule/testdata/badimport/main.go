// Command badimport is a test WASM rule that imports a function that is not part of ccd-rule/1 or WASI.
package main

import (
	"github.com/PanGan21/cloud-cost-detective/sdk/rule"
)

//go:wasmimport env http_get
func httpGet(ptr, n uint32) uint32

func init() {
	rule.Register(func(*rule.Context, rule.Input) (rule.Result, error) {
		httpGet(0, 0)
		return rule.Result{Status: rule.Evaluated}, nil
	})
}

func main() {}
