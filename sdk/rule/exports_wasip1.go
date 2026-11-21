//go:build wasip1

package rule

import (
	"runtime"
	"unsafe"
)

// input and output stay alive until the next call, because the tool reads and writes them.
var input, output []byte

//go:wasmimport ccd analytics_call
func analyticsCall(ptr, n uint32) int64

//go:wasmimport ccd analytics_result
func analyticsResult(ptr, n uint32) int32

//go:wasmexport ccd_alloc
func alloc(size uint32) uint32 {
	input = make([]byte, size)
	return address(input)
}

//go:wasmexport ccd_evaluate
func evaluateExport(n uint32) uint64 {
	output = evaluate(input[:n], call)
	input = nil
	return uint64(address(output))<<32 | uint64(len(output))
}

func call(req []byte) []byte {
	n := analyticsCall(address(req), uint32(len(req)))
	runtime.KeepAlive(req)
	res := make([]byte, n)
	if analyticsResult(address(res), uint32(n)) != 0 {
		panic("ccd.analytics_result did not copy the response")
	}
	return res
}

func address(b []byte) uint32 {
	if len(b) == 0 {
		return 0
	}
	return uint32(uintptr(unsafe.Pointer(&b[0])))
}
