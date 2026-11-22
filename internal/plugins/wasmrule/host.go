// Package wasmrule runs WASM rules (section 5.11.5): the wazero sandbox, the ABI ccd-rule/1, the analytics
// functions that a module can call, the checks of the result, and the adapter into the detection runner.
package wasmrule

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/tetratelabs/wazero"
	"github.com/tetratelabs/wazero/imports/wasi_snapshot_preview1"

	"github.com/PanGan21/cloud-cost-detective/internal/analytics"
)

// Limits of section 5.11.5.
const (
	// memoryLimitPages is 256 MB in pages of 64 KB.
	memoryLimitPages = 4096
	timeLimit        = 10 * time.Second
	maxCalls         = 1000
	maxResponse      = 16 << 20
	maxResult        = 16 << 20
	stderrTail       = 4 << 10
)

// Reasons of a failed WASM rule (section 5.11.7).
const (
	ReasonTimeLimit = "The rule took more than 10 seconds."
	ReasonStopped   = "The rule stopped with an error."
	ReasonCalls     = "The rule made more than 1,000 analytics calls."
)

// Host runs WASM rules in one wazero runtime. It compiles each module once for each plugin hash.
type Host struct {
	runtime wazero.Runtime
	check   CheckRequest

	mu sync.Mutex
	// modules holds the compiled module of each plugin name, with the hash of its files.
	modules map[string]compiledModule
}

type compiledModule struct {
	hash   string
	module wazero.CompiledModule
}

// runtimeConfig has the limits of the sandbox. The module config adds no file system, arguments, or
// environment, and keeps the fake clocks and random source of wazero, so the same input gives the same result.
func runtimeConfig() wazero.RuntimeConfig {
	return wazero.NewRuntimeConfig().WithMemoryLimitPages(memoryLimitPages).WithCloseOnContextDone(true)
}

// NewHost makes the runtime with WASI and the imports of ccd-rule/1. check validates the requests of the
// analytics calls like the API (api.CheckQuery).
func NewHost(ctx context.Context, check CheckRequest) (*Host, error) {
	r := wazero.NewRuntimeWithConfig(ctx, runtimeConfig())
	if _, err := wasi_snapshot_preview1.Instantiate(ctx, r); err != nil {
		return nil, errors.Join(fmt.Errorf("start WASI for WASM rules: %w", err), r.Close(ctx))
	}
	if err := instantiateABI(ctx, r); err != nil {
		return nil, errors.Join(fmt.Errorf("start the imports of WASM rules: %w", err), r.Close(ctx))
	}
	return &Host{runtime: r, check: check, modules: map[string]compiledModule{}}, nil
}

// Close stops the runtime and frees the compiled modules.
func (h *Host) Close(ctx context.Context) error { return h.runtime.Close(ctx) }

// compile returns the compiled module of a plugin. It compiles the module again only when the hash changed.
func (h *Host) compile(ctx context.Context, name, hash string, wasm []byte) (wazero.CompiledModule, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	old, ok := h.modules[name]
	if ok && old.hash == hash {
		return old.module, nil
	}
	m, err := h.runtime.CompileModule(ctx, wasm)
	if err != nil {
		return nil, fmt.Errorf("compile the module of the plugin %s: %w", name, err)
	}
	if ok {
		// wazero allows a close while an instance of the module still runs.
		if err := old.module.Close(ctx); err != nil {
			return nil, errors.Join(fmt.Errorf("free the old module of the plugin %s: %w", name, err), m.Close(ctx))
		}
	}
	h.modules[name] = compiledModule{hash: hash, module: m}
	return m, nil
}

// failure is an evaluation that the module ended. Reason is the text of section 5.11.7 for the user. Cause goes only
// to the server log. Cause is nil when Reason tells all.
type failure struct {
	Reason string
	Cause  error
}

func (f *failure) Error() string {
	if f.Cause == nil {
		return f.Reason
	}
	return f.Reason + " " + f.Cause.Error()
}

// evaluate runs one evaluation in a new instance: _initialize, ccd_alloc with the input, and ccd_evaluate. It
// returns the result JSON. An error of the module is a *failure. A cancel of parent is an error of the run. stderr
// receives the standard error of the module.
func (h *Host) evaluate(parent context.Context, cm wazero.CompiledModule, engine *analytics.Engine, input []byte, stderr *tail) ([]byte, error) {
	ctx, cancel := context.WithTimeout(parent, timeLimit)
	defer cancel()
	s := &session{engine: engine, check: h.check}
	ctx = context.WithValue(ctx, sessionKey{}, s)
	fail := func(err error) error {
		if parent.Err() != nil {
			return parent.Err()
		}
		reason := ReasonStopped
		switch {
		case errors.Is(ctx.Err(), context.DeadlineExceeded):
			reason = ReasonTimeLimit
		case s.calls > maxCalls:
			reason = ReasonCalls
		}
		return &failure{Reason: reason, Cause: err}
	}
	config := wazero.NewModuleConfig().WithName("").WithStartFunctions().WithStderr(stderr)
	m, err := h.runtime.InstantiateModule(ctx, cm, config)
	if err != nil {
		return nil, fail(err)
	}
	// The instance can already be closed by the time limit. A second close does nothing.
	defer m.Close(context.Background())
	alloc, eval := m.ExportedFunction("ccd_alloc"), m.ExportedFunction("ccd_evaluate")
	if alloc == nil || eval == nil || m.Memory() == nil {
		return nil, fail(errors.New("the module does not export memory, ccd_alloc, and ccd_evaluate"))
	}
	if init := m.ExportedFunction("_initialize"); init != nil {
		if _, err := init.Call(ctx); err != nil {
			return nil, fail(err)
		}
	}
	res, err := alloc.Call(ctx, uint64(len(input)))
	if err != nil {
		return nil, fail(err)
	}
	if !m.Memory().Write(uint32(res[0]), input) {
		return nil, fail(errors.New("ccd_alloc gave an address outside the memory"))
	}
	res, err = eval.Call(ctx, uint64(len(input)))
	if err != nil {
		return nil, fail(err)
	}
	if res[0] == 0 {
		return nil, invalid("the module gave no result")
	}
	ptr, n := uint32(res[0]>>32), uint32(res[0])
	if n > maxResult {
		return nil, invalid("the result is larger than 16 MB")
	}
	out, ok := m.Memory().Read(ptr, n)
	if !ok {
		return nil, invalid("the address of the result is outside the memory")
	}
	return bytes.Clone(out), nil
}

// tail keeps the last 4 KB of the standard error of a module.
type tail struct{ b []byte }

func (t *tail) Write(p []byte) (int, error) {
	t.b = append(t.b, p...)
	if len(t.b) > stderrTail {
		t.b = t.b[len(t.b)-stderrTail:]
	}
	return len(p), nil
}

func (t *tail) String() string { return string(t.b) }
