package wasm

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestSandboxConfig_Defaults(t *testing.T) {
	cfg := DefaultSandboxConfig()
	if cfg.MaxMemoryPages != 256 {
		t.Errorf("expected 256 pages, got %d", cfg.MaxMemoryPages)
	}
}

func TestSandbox_CreateAndClose(t *testing.T) {
	s := NewSandbox(DefaultSandboxConfig())
	if s == nil {
		t.Fatal("expected non-nil sandbox")
	}
	err := s.Close()
	if err != nil {
		t.Errorf("Close error: %v", err)
	}
}

func TestSandbox_ListModulesEmpty(t *testing.T) {
	s := NewSandbox(DefaultSandboxConfig())
	defer s.Close()

	modules := s.ListModules()
	if len(modules) != 0 {
		t.Errorf("expected 0 modules, got %d", len(modules))
	}
}

func TestSandbox_SetLimits(t *testing.T) {
	s := NewSandbox(DefaultSandboxConfig())
	defer s.Close()

	s.SetMemoryLimit(512)
	s.SetTimeLimit(60)
}

// allocVoidWasm 构造 alloc 不返回值的恶意/损坏 WASM 模块，验证不触发越界 panic。
func allocVoidWasm(t *testing.T) []byte {
	t.Helper()
	out := append([]byte(nil), wasmHeader...)
	// type0: (i64)->(), type1: (i64,i64)->(i64,i64)
	types := []byte{0x02,
		0x60, 0x01, 0x7E, 0x00,
		0x60, 0x02, 0x7E, 0x7E, 0x02, 0x7E, 0x7E}
	out = append(out, section(0x01, types)...)
	out = append(out, section(0x03, []byte{0x02, 0x00, 0x01})...)
	out = append(out, section(0x05, []byte{0x01, 0x00, 0x01})...)
	exports := []byte{0x03,
		0x06, 'm', 'e', 'm', 'o', 'r', 'y', 0x02, 0x00,
		0x05, 'a', 'l', 'l', 'o', 'c', 0x00, 0x00,
		0x0C, 't', 'o', 'o', 'l', '_', 'e', 'x', 'e', 'c', 'u', 't', 'e', 0x00, 0x01}
	out = append(out, section(0x07, exports)...)
	body0 := []byte{0x00, 0x0B}
	body1 := []byte{0x00, 0x20, 0x00, 0x20, 0x01, 0x0B}
	code := []byte{0x02}
	code = append(code, lebU32(uint32(len(body0)))...)
	code = append(code, body0...)
	code = append(code, lebU32(uint32(len(body1)))...)
	code = append(code, body1...)
	out = append(out, section(0x0A, code)...)
	return out
}

// growMemWasm 构造初始 1 页内存并尝试 memory.grow(1) 的模块（成功返回 1，被限制返回 -1）。
func growMemWasm(t *testing.T) []byte {
	t.Helper()
	out := append([]byte(nil), wasmHeader...)
	out = append(out, section(0x01, []byte{0x01, 0x60, 0x00, 0x01, 0x7E})...)
	out = append(out, section(0x03, []byte{0x01, 0x00})...)
	out = append(out, section(0x05, []byte{0x01, 0x00, 0x01})...) // min=1 page
	out = append(out, section(0x07, []byte{0x01, 0x04, 'g', 'r', 'o', 'w', 0x00, 0x00})...)
	out = append(out, section(0x0A, []byte{0x01, 0x07, 0x00, 0x41, 0x01, 0x40, 0x00, 0xAC, 0x0B})...)
	return out
}

func TestSandbox_ConcurrentExecuteSameModule(t *testing.T) {
	s := NewSandbox(DefaultSandboxConfig())
	defer s.Close()

	if err := s.Load("tool", toolWasm(t)); err != nil {
		t.Fatalf("Load tool failed: %v", err)
	}
	if err := s.Load("grow", growMemWasm(t)); err != nil {
		t.Fatalf("Load grow failed: %v", err)
	}

	const workers = 20
	var wg sync.WaitGroup
	errs := make(chan error, workers*2)
	for i := 0; i < workers; i++ {
		wg.Add(2)
		go func() {
			defer wg.Done()
			payload := []byte(`{"ok":true}`)
			out, err := s.ExecuteWithMemory(context.Background(), "tool", "tool_execute", payload)
			if err != nil {
				errs <- err
				return
			}
			if string(out) != string(payload) {
				errs <- context.DeadlineExceeded
			}
		}()
		go func() {
			defer wg.Done()
			v, err := s.Execute(context.Background(), "grow", "grow")
			if err != nil {
				errs <- err
				return
			}
			if int64(v) != 1 {
				errs <- context.DeadlineExceeded
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent execution failed: %v", err)
	}
}

func TestSandbox_SetMemoryLimitEffective(t *testing.T) {
	s := NewSandbox(DefaultSandboxConfig())
	defer s.Close()

	if err := s.Load("grow", growMemWasm(t)); err != nil {
		t.Fatalf("Load failed: %v", err)
	}
	if v, err := s.Execute(context.Background(), "grow", "grow"); err != nil || int64(v) != 1 {
		t.Fatalf("expected grow=1 before limit tighten, got v=%d err=%v", int64(v), err)
	}

	// 将内存限制收紧到 1 页，memory.grow(1) 必须被 wazero 运行时拒绝（返回 -1）
	s.SetMemoryLimit(1)
	if v, err := s.Execute(context.Background(), "grow", "grow"); err != nil || int64(v) != -1 {
		t.Fatalf("expected memory.grow=-1 when MaxMemoryPages=1, got v=%d err=%v", int64(v), err)
	}

	// 放宽回 4 页后恢复正常扩容（返回 1）
	s.SetMemoryLimit(4)
	if v, err := s.Execute(context.Background(), "grow", "grow"); err != nil || int64(v) != 1 {
		t.Fatalf("expected grow=1 after widening limit to 4 pages, got v=%d err=%v", int64(v), err)
	}
}

func TestSandbox_AllocEmptyReturnNoPanic(t *testing.T) {
	s := NewSandbox(DefaultSandboxConfig())
	defer s.Close()

	if err := s.Load("badalloc", allocVoidWasm(t)); err != nil {
		t.Fatalf("Load failed: %v", err)
	}
	_, err := s.ExecuteWithMemory(context.Background(), "badalloc", "tool_execute", []byte("hi"))
	if err == nil {
		t.Fatal("expected error when alloc returns no offset")
	}
}

func TestSandbox_WithFuelAppliesTimeout(t *testing.T) {
	cfg := DefaultSandboxConfig()
	cfg.MaxExecutionTime = 50 * time.Millisecond
	s := NewSandbox(cfg)
	defer s.Close()

	ctx, cancel := s.WithFuelTimeout(context.Background())
	defer cancel()
	if _, ok := ctx.Deadline(); !ok {
		t.Fatal("expected WithFuelTimeout to attach deadline")
	}

	// 保留兼容方法 WithFuel(ctx) 也必须附带 deadline 而非无操作返回原 ctx
	legacyCtx := s.WithFuel(context.Background())
	if _, ok := legacyCtx.Deadline(); !ok {
		t.Fatal("expected WithFuel to attach deadline")
	}
}

func TestInspectWASM(t *testing.T) {
	info, err := InspectWASM(toolWasm(t))
	if err != nil {
		t.Fatalf("InspectWASM(toolWasm) failed: %v", err)
	}
	if !info.HasMemory || !info.HasAlloc {
		t.Fatalf("expected HasMemory=true and HasAlloc=true, got %+v", info)
	}
	if len(info.Imports) != 0 {
		t.Fatalf("expected 0 imports, got %v", info.Imports)
	}

	wasiInfo, err := InspectWASM(wasiImportWasm(t))
	if err != nil {
		t.Fatalf("InspectWASM(wasiImportWasm) failed: %v", err)
	}
	if len(wasiInfo.Imports) != 1 || !strings.Contains(wasiInfo.Imports[0], "wasi_snapshot_preview1.fd_write") {
		t.Fatalf("expected wasi import, got %v", wasiInfo.Imports)
	}
}
