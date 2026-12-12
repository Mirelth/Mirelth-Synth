// canonical_source_test.go — agent 评估执行面单一事实源守卫（Batch 6 收敛）
//
// 收敛结果：Agent 行为评估器实现归属 internal/eval/agentkit（评估框架
// internal/eval 的评估执行面子包）；本包只保留类型别名、常量转发、构造器转发
// 与 core.Agent 适配胶水，禁止再承载评估实现。
//
// 守卫按 canonical 导出面逐项覆盖：类型（PkgPath）、常量（字面量值）、
// 函数（转发行为），并以源码解析断言三个面与 canonical 包双向一一对应。
package eval

import (
	"context"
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

	agentkit "github.com/Mirelth/Mirelth-Synth/v8/synth/internal/eval/agentkit"
)

// canonicalEvalKitPath 评估执行面实现包的导入路径。
const canonicalEvalKitPath = "github.com/Mirelth/Mirelth-Synth/v8/synth/internal/eval/agentkit"

// canonicalTypeSurface 评估执行面实现包的完整导出类型面（18 项）。
var canonicalTypeSurface = map[string]reflect.Type{
	"Agent":               reflect.TypeOf((*Agent)(nil)).Elem(),
	"CaseResult":          reflect.TypeOf(CaseResult{}),
	"CompositeEvaluator":  reflect.TypeOf(CompositeEvaluator{}),
	"CompositeMode":       reflect.TypeOf(CompositeMode(0)),
	"ContainsEvaluator":   reflect.TypeOf(ContainsEvaluator{}),
	"CriterionResult":     reflect.TypeOf(CriterionResult{}),
	"EvalCase":            reflect.TypeOf(EvalCase{}),
	"EvalInput":           reflect.TypeOf(EvalInput{}),
	"EvalResult":          reflect.TypeOf(EvalResult{}),
	"EvalRunner":          reflect.TypeOf(EvalRunner{}),
	"EvalSuiteResult":     reflect.TypeOf(EvalSuiteResult{}),
	"Evaluator":           reflect.TypeOf((*Evaluator)(nil)).Elem(),
	"ExactMatchEvaluator": reflect.TypeOf(ExactMatchEvaluator{}),
	"LLMEvaluator":        reflect.TypeOf(LLMEvaluator{}),
	"Response":            reflect.TypeOf(Response{}),
	"ToolCall":            reflect.TypeOf(ToolCall{}),
	"ToolUsageEvaluator":  reflect.TypeOf(ToolUsageEvaluator{}),
	"WeightedEvaluator":   reflect.TypeOf(WeightedEvaluator{}),
}

// canonicalConstSurface 导出常量的期望字面量值（组合模式 3 项）。
var canonicalConstSurface = map[string]any{
	"CompositeAll":      CompositeMode(0),
	"CompositeAny":      CompositeMode(1),
	"CompositeWeighted": CompositeMode(2),
}

// shimConstSurface 转发层实际导出的常量值（逐项对应 canonicalConstSurface）。
var shimConstSurface = map[string]any{
	"CompositeAll":      CompositeAll,
	"CompositeAny":      CompositeAny,
	"CompositeWeighted": CompositeWeighted,
}

// canonicalFuncSurface 导出函数的转发行为断言（1 项）。
var canonicalFuncSurface = map[string]func(t *testing.T){
	"NewEvalRunner": func(t *testing.T) {
		cases := []EvalCase{{Task: "算术", Input: "2+2", Expected: "4"}}
		agent := stubAgent{out: "4"}

		shimRes, err := NewEvalRunner(&ExactMatchEvaluator{}).RunSuite(context.Background(), agent, cases)
		if err != nil {
			t.Fatalf("转发层 RunSuite 失败：%v", err)
		}
		canonicalRes, err := agentkit.NewEvalRunner(&agentkit.ExactMatchEvaluator{}).RunSuite(context.Background(), agent, cases)
		if err != nil {
			t.Fatalf("canonical RunSuite 失败：%v", err)
		}
		if shimRes.Total != canonicalRes.Total || shimRes.Passed != canonicalRes.Passed ||
			shimRes.Failed != canonicalRes.Failed || shimRes.PassRate != canonicalRes.PassRate {
			t.Fatalf("NewEvalRunner 转发结果分叉：转发层 %+v，canonical %+v", shimRes, canonicalRes)
		}
		if shimRes.Total != 1 || shimRes.Passed != 1 {
			t.Fatalf("NewEvalRunner 转发后判定异常：%+v", shimRes)
		}
	},
}

// TestShimAliasesCanonicalEvalKit 断言本包导出类型均为 canonicalEvalKitPath 的类型别名。
func TestShimAliasesCanonicalEvalKit(t *testing.T) {
	for name, typ := range canonicalTypeSurface {
		if got := typ.PkgPath(); got != canonicalEvalKitPath {
			t.Errorf("%s 应为 %s 的类型别名，实际归属 %s：本包不得再承载实现", name, canonicalEvalKitPath, got)
		}
	}
}

// TestShimConstsForwardCanonicalEvalKit 断言常量值与 canonical 实现一致。
func TestShimConstsForwardCanonicalEvalKit(t *testing.T) {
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

// TestShimFuncsForwardCanonicalEvalKit 断言函数转发行为与 canonical 实现一致。
func TestShimFuncsForwardCanonicalEvalKit(t *testing.T) {
	for name, run := range canonicalFuncSurface {
		t.Run(name, run)
	}
}

// TestShimCoversCanonicalExportSurface 断言三个导出面与 canonical 包双向一一对应。
func TestShimCoversCanonicalExportSurface(t *testing.T) {
	types, consts, funcs, vars := parseCanonicalExports(t, canonicalEvalKitDir(t))
	if len(vars) != 0 {
		t.Fatalf("canonical 出现导出变量 %v：转发层需显式覆盖", vars)
	}
	assertSurfaceMatches(t, "类型", types, keysOf(canonicalTypeSurface))
	assertSurfaceMatches(t, "常量", consts, keysOf(canonicalConstSurface))
	assertSurfaceMatches(t, "函数", funcs, keysOf(canonicalFuncSurface))
}

// stubAgent 固定输出的 Agent 窄投影实现（守卫测试专用）。
type stubAgent struct{ out string }

// Run 返回固定输出。
func (a stubAgent) Run(context.Context, string) (*Response, error) {
	return &Response{Content: a.out}, nil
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

// canonicalEvalKitDir 定位 canonical 包源码目录（相对本测试文件）。
func canonicalEvalKitDir(t *testing.T) string {
	t.Helper()
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("无法定位测试文件路径")
	}
	return filepath.Join(filepath.Dir(file), "..", "..", "eval", "agentkit")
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

// keysOf 取 map 键名（升序）。
func keysOf[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
