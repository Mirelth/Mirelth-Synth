package wasm

import (
	"context"
	"strings"
	"testing"
	"time"
)

func TestNewRuntime(t *testing.T) {
	ctx := context.Background()
	cfg := DefaultConfig()

	rt, err := NewRuntime(ctx, cfg)
	if err != nil {
		t.Fatalf("NewRuntime: %v", err)
	}
	defer rt.Close(ctx)

	if rt == nil {
		t.Fatal("expected runtime")
	}
}

func TestRuntime_CloseMultiple(t *testing.T) {
	ctx := context.Background()
	cfg := DefaultConfig()

	rt, err := NewRuntime(ctx, cfg)
	if err != nil {
		t.Fatalf("NewRuntime: %v", err)
	}

	if err := rt.Close(ctx); err != nil {
		t.Errorf("Close 1: %v", err)
	}
	if err := rt.Close(ctx); err != nil {
		t.Errorf("Close 2: %v", err)
	}
}

func TestRuntime_CompileEmptyBytes(t *testing.T) {
	ctx := context.Background()
	cfg := DefaultConfig()

	rt, err := NewRuntime(ctx, cfg)
	if err != nil {
		t.Fatalf("NewRuntime: %v", err)
	}
	defer rt.Close(ctx)

	err = rt.CompileModule(ctx, "empty", nil)
	if err == nil {
		t.Fatal("expected error for empty bytes")
	}

	err = rt.CompileModule(ctx, "empty", []byte{})
	if err == nil {
		t.Fatal("expected error for empty bytes")
	}
}

func TestRuntime_IsCompiled(t *testing.T) {
	ctx := context.Background()
	cfg := DefaultConfig()

	rt, err := NewRuntime(ctx, cfg)
	if err != nil {
		t.Fatalf("NewRuntime: %v", err)
	}
	defer rt.Close(ctx)

	if rt.IsCompiled("notexist") {
		t.Error("module should not be compiled")
	}
}

func TestRuntime_Call_ModuleNotFound(t *testing.T) {
	ctx := context.Background()
	cfg := DefaultConfig()

	rt, err := NewRuntime(ctx, cfg)
	if err != nil {
		t.Fatalf("NewRuntime: %v", err)
	}
	defer rt.Close(ctx)

	_, err = rt.Call(ctx, "nonexistent", "execute", nil)
	if err == nil {
		t.Error("expected module not found error")
	}
}

func TestDefaultConfig(t *testing.T) {
	cfg := DefaultConfig()
	if cfg.MemoryLimitPages != 10 {
		t.Errorf("MemoryLimitPages = %d", cfg.MemoryLimitPages)
	}
	if cfg.ExecutionTimeout != 30*time.Second {
		t.Errorf("ExecutionTimeout = %v", cfg.ExecutionTimeout)
	}
}

func TestGetConfig(t *testing.T) {
	ctx := context.Background()
	cfg := DefaultConfig()
	cfg.MemoryLimitPages = 20

	rt, err := NewRuntime(ctx, cfg)
	if err != nil {
		t.Fatalf("NewRuntime: %v", err)
	}
	defer rt.Close(ctx)

	got := rt.GetConfig()
	if got.MemoryLimitPages != 20 {
		t.Errorf("GetConfig MemoryLimitPages = %d", got.MemoryLimitPages)
	}
}

// TestRuntime_ExecutionTimeout_TerminatesInfiniteLoop A5：无限循环模块必须在
// ExecutionTimeout 内被真实终止。
//
// 历史缺陷（M3 返工整改）：旧用例用 testdata/infinite_loop.wasm（只导出 _start，
// 无 alloc/memory），Call 在"缺 alloc"处提前返回错误——断言因此恒真（假绿），
// CPU 配额从未被验证。现改用带 alloc/memory 的 spin 模块（kernelSpinWasm），
// 确保进入执行面后再由 ctx 取消终止，并显式排除"缺 alloc"这一短路。
func TestRuntime_ExecutionTimeout_TerminatesInfiniteLoop(t *testing.T) {
	rt, err := NewRuntime(context.Background(), Config{
		MemoryLimitPages: 2,
		ExecutionTimeout: 300 * time.Millisecond,
	})
	if err != nil {
		t.Fatalf("NewRuntime: %v", err)
	}
	defer rt.Close(context.Background())

	if err := rt.CompileModule(context.Background(), "spin", kernelSpinWasm()); err != nil {
		t.Fatalf("CompileModule: %v", err)
	}

	start := time.Now()
	_, err = rt.Call(context.Background(), "spin", "spin", []byte("x"))
	elapsed := time.Since(start)
	if err == nil {
		t.Fatal("无限循环应被 ExecutionTimeout 终止")
	}
	if strings.Contains(err.Error(), "alloc") {
		t.Fatalf("A5 假绿：错误来自缺 ABI 而非超时终止: %v", err)
	}
	if elapsed > 5*time.Second {
		t.Fatalf("超时终止耗时过长: %v（CPU 配额未生效？）", elapsed)
	}
	t.Logf("无限循环在 %v 内被终止（ExecutionTimeout=300ms），CPU 配额生效", elapsed)
}
