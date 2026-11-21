package wasmrule

import (
	"context"
	"fmt"
	"slices"

	"github.com/tetratelabs/wazero"
	"github.com/tetratelabs/wazero/api"
	"github.com/tetratelabs/wazero/imports/wasi_snapshot_preview1"

	"github.com/PanGan21/cloud-cost-detective/internal/plugins"
	"github.com/PanGan21/cloud-cost-detective/internal/plugins/pluginrule"
)

// signature is the parameter and result types of a function.
type signature struct{ params, results []api.ValueType }

var (
	i32 = api.ValueTypeI32
	i64 = api.ValueTypeI64
)

// The exports and the imports of ccd-rule/1 (section 5.11.5).
var (
	abiExports = map[string]signature{
		"ccd_alloc":    {[]api.ValueType{i32}, []api.ValueType{i32}},
		"ccd_evaluate": {[]api.ValueType{i32}, []api.ValueType{i64}},
	}
	initExport = signature{}
	abiImports = map[string]signature{
		analyticsCall:  {[]api.ValueType{i32, i32}, []api.ValueType{i64}},
		analyticsReply: {[]api.ValueType{i32, i32}, []api.ValueType{i32}},
	}
)

const fixSDK = "Build the module with the Go SDK sdk/rule, or use the exports and the imports of ccd-rule/1."

// Check validates the rule key and the module of a wasm_rule plugin (plugins.Check).
func Check(p plugins.Plugin) []plugins.Problem {
	_, problems := pluginrule.Decode(&p.Manifest.Rule, nil)
	return append(problems, CheckModule(context.Background(), p.Manifest.Module, p.Module)...)
}

// CheckModule compiles the module and checks its exports and imports. A compile runs no code of the module.
// file is the path of the module in the plugin folder, for example rule.wasm.
func CheckModule(ctx context.Context, file string, wasm []byte) []plugins.Problem {
	// The interpreter validates the module like the compiler, with less work.
	r := wazero.NewRuntimeWithConfig(ctx, wazero.NewRuntimeConfigInterpreter().WithMemoryLimitPages(memoryLimitPages))
	// The close frees only memory. It also closes the modules of the runtime.
	defer r.Close(ctx)
	_, err := wasi_snapshot_preview1.Instantiate(ctx, r)
	if err != nil {
		return []plugins.Problem{{Text: "The tool could not start WASI to check " + file + ".", Fix: "Try again. If the problem stays, report it."}}
	}
	m, err := r.CompileModule(ctx, wasm)
	if err != nil {
		return []plugins.Problem{{Text: file + " is not a valid WebAssembly module.",
			Fix: "Build the module for WASI, for example with GOOS=wasip1 GOARCH=wasm go build -buildmode=c-shared."}}
	}
	wasiFunctions := r.Module(wasi_snapshot_preview1.ModuleName).ExportedFunctionDefinitions()
	var problems []plugins.Problem
	for _, f := range m.ImportedFunctions() {
		module, name, _ := f.Import()
		problems = append(problems, checkImport(file, module, name, sigOf(f), wasiFunctions)...)
	}
	if len(m.ImportedMemories()) > 0 {
		problems = append(problems, plugins.Problem{Text: file + " imports a memory. A WASM rule must export its own memory.", Fix: fixSDK})
	}
	if _, ok := m.ExportedMemories()["memory"]; !ok {
		problems = append(problems, plugins.Problem{Text: file + " does not export memory.", Fix: fixSDK})
	}
	exports := m.ExportedFunctions()
	for _, name := range []string{"ccd_alloc", "ccd_evaluate"} {
		if f, ok := exports[name]; !ok || !sigOf(f).equal(abiExports[name]) {
			problems = append(problems, plugins.Problem{Text: fmt.Sprintf("%s does not export %s with the signature of ccd-rule/1.", file, name), Fix: fixSDK})
		}
	}
	if f, ok := exports["_initialize"]; ok && !sigOf(f).equal(initExport) {
		problems = append(problems, plugins.Problem{Text: file + " exports _initialize with parameters or results.", Fix: fixSDK})
	}
	return problems
}

func checkImport(file, module, name string, sig signature, wasi map[string]api.FunctionDefinition) []plugins.Problem {
	full := module + "." + name
	var want signature
	var ok bool
	switch module {
	case abiModule:
		want, ok = abiImports[name]
	case wasi_snapshot_preview1.ModuleName:
		var f api.FunctionDefinition
		if f, ok = wasi[name]; ok {
			want = sigOf(f)
		}
	}
	if !ok {
		return []plugins.Problem{{Text: file + " imports " + full + ". A WASM rule can import only the functions of ccd-rule/1 and WASI.", Fix: "Remove the import from the module."}}
	}
	if !sig.equal(want) {
		return []plugins.Problem{{Text: file + " imports " + full + " with the wrong signature.", Fix: fixSDK}}
	}
	return nil
}

func sigOf(f api.FunctionDefinition) signature {
	return signature{f.ParamTypes(), f.ResultTypes()}
}

func (s signature) equal(o signature) bool {
	return slices.Equal(s.params, o.params) && slices.Equal(s.results, o.results)
}
