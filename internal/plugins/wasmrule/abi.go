package wasmrule

import (
	"bytes"
	"context"
	"errors"

	"github.com/tetratelabs/wazero"
	"github.com/tetratelabs/wazero/api"

	"github.com/PanGan21/cloud-cost-detective/internal/analytics"
)

// The imports of ccd-rule/1.
const (
	abiModule      = "ccd"
	analyticsCall  = "analytics_call"
	analyticsReply = "analytics_result"
)

// session is the state of one evaluation. The imports find it in the context of the call.
type session struct {
	engine *analytics.Engine
	check  CheckRequest
	calls  int
	// pending is the response of the last analytics call, until analytics_result copies it.
	pending []byte
}

type sessionKey struct{}

var (
	errTooManyCalls = errors.New("the module made more than 1,000 analytics calls")
	errOutside      = errors.New("the module gave a buffer outside its memory")
)

func instantiateABI(ctx context.Context, r wazero.Runtime) error {
	_, err := r.NewHostModuleBuilder(abiModule).
		NewFunctionBuilder().WithFunc(callImport).Export(analyticsCall).
		NewFunctionBuilder().WithFunc(resultImport).Export(analyticsReply).
		Instantiate(ctx)
	return err
}

// callImport is ccd.analytics_call(req_ptr, req_len) → response length. A panic ends the evaluation with an error.
func callImport(ctx context.Context, m api.Module, ptr, n uint32) int64 {
	s := ctx.Value(sessionKey{}).(*session)
	s.calls++
	if s.calls > maxCalls {
		panic(errTooManyCalls)
	}
	req, ok := m.Memory().Read(ptr, n)
	if !ok {
		panic(errOutside)
	}
	s.pending = s.call(ctx, bytes.Clone(req))
	return int64(len(s.pending))
}

// resultImport is ccd.analytics_result(buf_ptr, buf_len) → 0, or 1 when buf_len is not the response length.
func resultImport(ctx context.Context, m api.Module, ptr, n uint32) int32 {
	s := ctx.Value(sessionKey{}).(*session)
	if int(n) != len(s.pending) {
		return 1
	}
	if !m.Memory().Write(ptr, s.pending) {
		panic(errOutside)
	}
	return 0
}
