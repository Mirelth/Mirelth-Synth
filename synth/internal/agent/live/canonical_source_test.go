// canonical_source_test.go — live 单一事实源守卫（Batch 6 收敛）
//
// 收敛结果：常驻运行时实现归属 internal/agent/realtime/live（实时/常驻运行时族
// 唯一归属树）；本包只保留类型别名、常量转发与构造器转发，禁止再承载实现。
//
// 守卫按 canonical 导出面逐项覆盖：类型（PkgPath）、常量（字面量值）、
// 函数（转发行为），并以源码解析断言三个面与 canonical 包双向一一对应——
// canonical 新增导出而未在转发层补齐、或转发层某符号改回本地实现，均红灯。
package live

import (
	"bytes"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"sort"
	"strings"
	"testing"
	"time"

	livelong "github.com/Mirelth/Mirelth-Synth/v8/synth/internal/agent/realtime/live"
)

// canonicalLivePath 常驻运行时实现包的导入路径。
const canonicalLivePath = "github.com/Mirelth/Mirelth-Synth/v8/synth/internal/agent/realtime/live"

// canonicalTypeSurface live 实现包的完整导出类型面（22 项）。
var canonicalTypeSurface = map[string]reflect.Type{
	"Budget":       reflect.TypeOf(Budget{}),
	"ChaosRunner":  reflect.TypeOf(ChaosRunner{}),
	"Clock":        reflect.TypeOf((*Clock)(nil)).Elem(),
	"IdleJob":      reflect.TypeOf(IdleJob{}),
	"RealClock":    reflect.TypeOf(RealClock{}),
	"Runner":       reflect.TypeOf((*Runner)(nil)).Elem(),
	"RunnerFunc":   reflect.TypeOf(RunnerFunc(nil)),
	"Runtime":      reflect.TypeOf(Runtime{}),
	"RuntimeStats": reflect.TypeOf(RuntimeStats{}),
	"Soak":         reflect.TypeOf(Soak{}),
	"SoakConfig":   reflect.TypeOf(SoakConfig{}),
	"SoakReport":   reflect.TypeOf(SoakReport{}),
	"SoakSample":   reflect.TypeOf(SoakSample{}),
	"SoakState":    reflect.TypeOf(SoakState{}),
	"SoakVerdict":  reflect.TypeOf(SoakVerdict{}),
	"TaskOutcome":  reflect.TypeOf(TaskOutcome{}),
	"TaskSpec":     reflect.TypeOf(TaskSpec{}),
	"TimeSegment":  reflect.TypeOf(TimeSegment{}),
	"WakeChannel":  reflect.TypeOf(WakeChannel(nil)),
	"WakeEvent":    reflect.TypeOf(WakeEvent{}),
	"WakeSource":   reflect.TypeOf(WakeSource("")),
	"Waker":        reflect.TypeOf(Waker{}),
}

// canonicalConstSurface 导出常量的期望字面量值（9 项：5 唤醒源 + 4 soak 判据）。
var canonicalConstSurface = map[string]any{
	"WakeTimer":         WakeSource("timer"),
	"WakeFile":          WakeSource("file"),
	"WakeWebhook":       WakeSource("webhook"),
	"WakeManual":        WakeSource("manual"),
	"WakeIdleTick":      WakeSource("idle_tick"),
	"SoakMinInjections": 75,
	"SoakMinHealRate":   0.99,
	"SoakMinWilsonLB":   0.95,
	"WilsonZ95":         1.959964,
}

// shimConstSurface 转发层实际导出的常量值（逐项对应 canonicalConstSurface）。
var shimConstSurface = map[string]any{
	"WakeTimer":         WakeTimer,
	"WakeFile":          WakeFile,
	"WakeWebhook":       WakeWebhook,
	"WakeManual":        WakeManual,
	"WakeIdleTick":      WakeIdleTick,
	"SoakMinInjections": SoakMinInjections,
	"SoakMinHealRate":   SoakMinHealRate,
	"SoakMinWilsonLB":   SoakMinWilsonLB,
	"WilsonZ95":         WilsonZ95,
}

// canonicalFuncSurface 导出函数的转发行为断言（6 项）。
var canonicalFuncSurface = map[string]func(t *testing.T){
	"NewRuntime": func(t *testing.T) {
		clock := RealClock{}
		rt := NewRuntime(RunnerFunc(func(TaskSpec) (string, int, error) {
			return "ok", 3, nil
		}), NewWaker(clock, time.Second), clock, &Budget{MaxTasks: 4})
		want := livelong.NewRuntime(livelong.RunnerFunc(func(livelong.TaskSpec) (string, int, error) {
			return "ok", 3, nil
		}), livelong.NewWaker(livelong.RealClock{}, time.Second), livelong.RealClock{}, &livelong.Budget{MaxTasks: 4})
		assertSameType(t, "NewRuntime", rt, want)
		out := rt.HandleWake(WakeEvent{Source: WakeManual, Payload: "run"})
		if out == nil || !out.Success || out.Output != "ok" {
			t.Fatalf("NewRuntime 转发后行为异常：outcome=%+v", out)
		}
	},
	"NewWaker": func(t *testing.T) {
		w := NewWaker(RealClock{}, 0)
		assertSameType(t, "NewWaker", w, livelong.NewWaker(livelong.RealClock{}, 0))
		w.Emit(WakeEvent{Source: WakeManual})
		select {
		case ev := <-w.Chan():
			if ev.Source != WakeManual {
				t.Fatalf("NewWaker 转发后事件通道异常：%+v", ev)
			}
		default:
			t.Fatal("NewWaker 转发后 Emit 未落入通道")
		}
	},
	"NewChaosRunner": func(t *testing.T) {
		chaos := NewChaosRunner(RunnerFunc(func(TaskSpec) (string, int, error) {
			return "ok", 1, nil
		}))
		assertSameType(t, "NewChaosRunner", chaos,
			livelong.NewChaosRunner(livelong.RunnerFunc(func(livelong.TaskSpec) (string, int, error) {
				return "ok", 1, nil
			})))
		if chaos.Injected() != 0 {
			t.Fatalf("NewChaosRunner 初始注入计数应为 0，实际 %d", chaos.Injected())
		}
		clock := RealClock{}
		rt := NewRuntime(chaos, NewWaker(clock, 0), clock, &Budget{MaxTasks: 1})
		chaos.Arm()
		out := rt.HandleWake(WakeEvent{Source: WakeManual, Payload: "boom"})
		if out == nil || !out.Crashed || chaos.Injected() != 1 {
			t.Fatalf("NewChaosRunner 未转发崩溃注入语义：outcome=%+v injected=%d", out, chaos.Injected())
		}
	},
	"NewSoak": func(t *testing.T) {
		clock := RealClock{}
		chaos := NewChaosRunner(RunnerFunc(func(TaskSpec) (string, int, error) { return "ok", 1, nil }))
		rt := NewRuntime(chaos, NewWaker(clock, 0), clock, &Budget{})
		s := NewSoak(rt, chaos, clock, SoakConfig{})
		want := livelong.NewSoak(livelong.NewRuntime(
			livelong.NewChaosRunner(livelong.RunnerFunc(func(livelong.TaskSpec) (string, int, error) { return "ok", 1, nil })),
			livelong.NewWaker(livelong.RealClock{}, 0), livelong.RealClock{}, &livelong.Budget{}),
			livelong.NewChaosRunner(livelong.RunnerFunc(func(livelong.TaskSpec) (string, int, error) { return "ok", 1, nil })),
			livelong.RealClock{}, livelong.SoakConfig{})
		assertSameType(t, "NewSoak", s, want)
	},
	"WriteSoakReport": func(t *testing.T) {
		rep := SoakReport{}
		shimPath := filepath.Join(t.TempDir(), "shim.json")
		canonicalPath := filepath.Join(t.TempDir(), "canonical.json")
		if err := WriteSoakReport(shimPath, rep); err != nil {
			t.Fatalf("转发层 WriteSoakReport 失败：%v", err)
		}
		if err := livelong.WriteSoakReport(canonicalPath, rep); err != nil {
			t.Fatalf("canonical WriteSoakReport 失败：%v", err)
		}
		shimData, err := os.ReadFile(shimPath)
		if err != nil {
			t.Fatalf("读取转发层报告失败：%v", err)
		}
		canonicalData, err := os.ReadFile(canonicalPath)
		if err != nil {
			t.Fatalf("读取 canonical 报告失败：%v", err)
		}
		if !bytes.Equal(shimData, canonicalData) {
			t.Fatalf("WriteSoakReport 转发后输出与 canonical 不一致：\n%s\n---\n%s", shimData, canonicalData)
		}
	},
	"WilsonLowerBound": func(t *testing.T) {
		for _, in := range [][2]int64{{75, 75}, {74, 75}, {1, 3}, {0, 1}} {
			got := WilsonLowerBound(in[0], in[1], WilsonZ95)
			want := livelong.WilsonLowerBound(in[0], in[1], livelong.WilsonZ95)
			if got != want {
				t.Errorf("WilsonLowerBound(%d,%d) 转发结果 %v，canonical %v", in[0], in[1], got, want)
			}
		}
	},
}

// TestShimAliasesCanonicalLive 断言本包导出类型均为 canonicalLivePath 的类型别名。
func TestShimAliasesCanonicalLive(t *testing.T) {
	for name, typ := range canonicalTypeSurface {
		if got := typ.PkgPath(); got != canonicalLivePath {
			t.Errorf("%s 应为 %s 的类型别名，实际归属 %s：本包不得再承载实现", name, canonicalLivePath, got)
		}
	}
}

// TestShimConstsForwardCanonicalLive 断言常量值与 canonical 实现一致（字面量口径）。
func TestShimConstsForwardCanonicalLive(t *testing.T) {
	for name, want := range canonicalConstSurface {
		got, ok := shimConstSurface[name]
		if !ok {
			t.Errorf("常量 %s 未在转发层导出", name)
			continue
		}
		if got != want {
			t.Errorf("常量 %s 值漂移：转发层 %v，期望 %v", name, got, want)
		}
	}
}

// TestShimFuncsForwardCanonicalLive 断言函数转发行为与 canonical 实现一致。
func TestShimFuncsForwardCanonicalLive(t *testing.T) {
	for name, run := range canonicalFuncSurface {
		t.Run(name, run)
	}
}

// TestShimCoversCanonicalExportSurface 断言三个导出面与 canonical 包双向一一对应。
func TestShimCoversCanonicalExportSurface(t *testing.T) {
	types, consts, funcs, vars := parseCanonicalExports(t, canonicalLiveDir(t))
	if len(vars) != 0 {
		t.Fatalf("canonical 出现导出变量 %v：转发层需显式覆盖", vars)
	}
	assertSurfaceMatches(t, "类型", types, keysOf(canonicalTypeSurface))
	assertSurfaceMatches(t, "常量", consts, keysOf(canonicalConstSurface))
	assertSurfaceMatches(t, "函数", funcs, keysOf(canonicalFuncSurface))
}

// assertSameType 断言转发层返回值类型与 canonical 完全一致。
func assertSameType(t *testing.T, name string, got, want any) {
	t.Helper()
	if got == nil {
		t.Fatalf("%s 转发返回 nil", name)
	}
	if reflect.TypeOf(got) != reflect.TypeOf(want) {
		t.Fatalf("%s 转发返回类型 %s，canonical 为 %s", name, reflect.TypeOf(got), reflect.TypeOf(want))
	}
}

// canonicalLiveDir 定位 canonical 包源码目录（相对本测试文件）。
func canonicalLiveDir(t *testing.T) string {
	t.Helper()
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("无法定位测试文件路径")
	}
	return filepath.Join(filepath.Dir(file), "..", "realtime", "live")
}

// parseCanonicalExports 解析 canonical 包源码（排除测试文件）的顶层导出标识符。
func parseCanonicalExports(t *testing.T, dir string) (types, consts, funcs, vars []string) {
	t.Helper()
	fset := token.NewFileSet()
	pkgs, err := parser.ParseDir(fset, dir, func(fi os.FileInfo) bool {
		return !strings.HasSuffix(fi.Name(), "_test.go")
	}, 0)
	if err != nil {
		t.Fatalf("解析 canonical 包 %s 失败：%v", dir, err)
	}
	for _, pkg := range pkgs {
		for _, f := range pkg.Files {
			for _, decl := range f.Decls {
				switch d := decl.(type) {
				case *ast.FuncDecl:
					if d.Recv == nil && ast.IsExported(d.Name.Name) {
						funcs = append(funcs, d.Name.Name)
					}
				case *ast.GenDecl:
					for _, spec := range d.Specs {
						switch s := spec.(type) {
						case *ast.TypeSpec:
							if ast.IsExported(s.Name.Name) {
								types = append(types, s.Name.Name)
							}
						case *ast.ValueSpec:
							for _, n := range s.Names {
								if !ast.IsExported(n.Name) {
									continue
								}
								if d.Tok == token.CONST {
									consts = append(consts, n.Name)
								} else {
									vars = append(vars, n.Name)
								}
							}
						}
					}
				}
			}
		}
	}
	return types, consts, funcs, vars
}

// assertSurfaceMatches 断言 canonical 导出面与转发层覆盖集合双向一致。
func assertSurfaceMatches(t *testing.T, kind string, canonical, shim []string) {
	t.Helper()
	sortedCanonical := append([]string(nil), canonical...)
	sortedShim := append([]string(nil), shim...)
	sort.Strings(sortedCanonical)
	sort.Strings(sortedShim)
	if strings.Join(sortedCanonical, ",") != strings.Join(sortedShim, ",") {
		t.Fatalf("%s导出面不一致：canonical=%v 转发层=%v", kind, sortedCanonical, sortedShim)
	}
}

// keysOf 取 map 键名（升序）。
func keysOf[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
