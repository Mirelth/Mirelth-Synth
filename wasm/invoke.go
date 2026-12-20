package wasm

// invoke.go — WASM 内存 ABI 的唯一实现（M3 收口）
//
// 协议：alloc(size) -> ptr、memory 导出、目标函数 (ptr, len) -> (ret_ptr, ret_len)、
// 可选 free(ptr, len)。宿主写入参数并读取结果。
//
// Runtime.Call 与 Sandbox.ExecuteWithMemory 都必须经 invokeMemoryABI，
// 禁止任何包再写第二份 alloc→write→call→read：
// synth/internal/security/wasm_single_source_test.go 以确定性断言拦截漂移。

import (
	"context"
	"fmt"

	"github.com/tetratelabs/wazero/api"
)

// invokeMemoryABI 在已实例化的模块上执行一次内存 ABI 调用。
//
// label 用于错误信息定位调用方（如 module "echo"）；maxPages 是返回值读取
// 长度的硬上限（页 × 64KB），<=0 时取 256 页兜底。
func invokeMemoryABI(ctx context.Context, label string, inst api.Module, fn api.Function, input []byte, maxPages int) ([]byte, error) {
	alloc := inst.ExportedFunction(FuncAlloc)
	if alloc == nil {
		return nil, fmt.Errorf("wasm: %s does not export %s", label, FuncAlloc)
	}
	mem := inst.ExportedMemory(ExportMemory)
	if mem == nil {
		return nil, fmt.Errorf("wasm: %s does not export %s", label, ExportMemory)
	}

	// 分配并写入参数
	argLen := uint64(len(input))
	offset, err := alloc.Call(ctx, argLen)
	if err != nil {
		return nil, fmt.Errorf("wasm: alloc in %s: %w", label, err)
	}
	if len(offset) == 0 {
		return nil, fmt.Errorf("wasm: alloc in %s returned no offset", label)
	}
	if !mem.Write(uint32(offset[0]), input) {
		return nil, fmt.Errorf("wasm: memory write failed in %s", label)
	}

	// 调用工具函数：(ptr, len) -> (ret_ptr, ret_len)
	results, err := fn.Call(ctx, offset[0], argLen)
	if err != nil {
		return nil, fmt.Errorf("wasm: call %s: %w", label, err)
	}
	if len(results) < 2 {
		return nil, fmt.Errorf("wasm: %s must return (ptr, len), got %d results", label, len(results))
	}

	retPtr := uint32(results[0])
	retLen := uint32(results[1])
	if maxPages <= 0 {
		maxPages = 256
	}
	if uint64(retLen) > uint64(maxPages)*65536 {
		return nil, fmt.Errorf("wasm: memory read length %d exceeds sandbox limit in %s", retLen, label)
	}

	result, ok := mem.Read(retPtr, retLen)
	if !ok {
		return nil, fmt.Errorf("wasm: memory read failed in %s (ptr=%d, len=%d)", label, retPtr, retLen)
	}
	// 先拷贝到独立的 Go 切片再调用 free，防止线性内存复用篡改返回值或长期 pin 整块内存。
	out := append([]byte(nil), result...)

	// 释放返回的内存（可选导出）
	if free := inst.ExportedFunction(FuncFree); free != nil {
		_, _ = free.Call(ctx, uint64(retPtr), uint64(retLen))
	}

	return out, nil
}
