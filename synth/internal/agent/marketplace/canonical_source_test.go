// canonical_source_test.go — marketplace 单一事实源守卫（Batch 6 收敛）
//
// 收敛结果：插件远程协议、cosign 验签、模板注册表与部署实现统一归属
// internal/marketplace；本包只保留类型别名、常量转发与构造器转发，禁止再承载实现。
//
// 守卫按 canonical 导出面逐项覆盖：类型（PkgPath）、常量（字面量值）、
// 函数（转发行为），并以源码解析断言三个面与 canonical 包双向一一对应。
package marketplace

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

	canonical "github.com/Mirelth/Mirelth-Synth/v8/synth/internal/marketplace"
)

// canonicalMarketplacePath marketplace 实现包的导入路径。
const canonicalMarketplacePath = "github.com/Mirelth/Mirelth-Synth/v8/synth/internal/marketplace"

// canonicalTypeSurface marketplace 实现包的完整导出类型面（24 项）。
var canonicalTypeSurface = map[string]reflect.Type{
	"AgentTemplate":             reflect.TypeOf(AgentTemplate{}),
	"Catalog":                   reflect.TypeOf(Catalog{}),
	"ClusterAdapter":            reflect.TypeOf(ClusterAdapter{}),
	"ClusterAdapterConfig":      reflect.TypeOf(ClusterAdapterConfig{}),
	"ClusterNode":               reflect.TypeOf(ClusterNode{}),
	"ClusterProvider":           reflect.TypeOf((*ClusterProvider)(nil)).Elem(),
	"DeployConfig":              reflect.TypeOf(DeployConfig{}),
	"DeployResult":              reflect.TypeOf(DeployResult{}),
	"DeployStatus":              reflect.TypeOf(DeployStatus("")),
	"Deployer":                  reflect.TypeOf(Deployer{}),
	"DeploymentRecord":          reflect.TypeOf(DeploymentRecord{}),
	"DistributedDeployer":       reflect.TypeOf(DistributedDeployer{}),
	"DistributedDeployerConfig": reflect.TypeOf(DistributedDeployerConfig{}),
	"HashRingProvider":          reflect.TypeOf((*HashRingProvider)(nil)).Elem(),
	"InstallResult":             reflect.TypeOf(InstallResult{}),
	"Installer":                 reflect.TypeOf(Installer{}),
	"JSONFileStore":             reflect.TypeOf(JSONFileStore{}),
	"LoadReporter":              reflect.TypeOf((*LoadReporter)(nil)).Elem(),
	"Manifest":                  reflect.TypeOf(Manifest{}),
	"RegistryOption":            reflect.TypeOf(RegistryOption(nil)),
	"StateProvider":             reflect.TypeOf((*StateProvider)(nil)).Elem(),
	"TemplateRegistry":          reflect.TypeOf(TemplateRegistry{}),
	"TemplateStore":             reflect.TypeOf((*TemplateStore)(nil)).Elem(),
	"ValidationResult":          reflect.TypeOf(ValidationResult{}),
}

// canonicalConstSurface 导出常量的期望字面量值（5 项 DeployStatus）。
var canonicalConstSurface = map[string]any{
	"DeployStatusPending":   DeployStatus("pending"),
	"DeployStatusDeploying": DeployStatus("deploying"),
	"DeployStatusRunning":   DeployStatus("running"),
	"DeployStatusFailed":    DeployStatus("failed"),
	"DeployStatusStopped":   DeployStatus("stopped"),
}

// shimConstSurface 转发层实际导出的常量值（逐项对应 canonicalConstSurface）。
var shimConstSurface = map[string]any{
	"DeployStatusPending":   DeployStatusPending,
	"DeployStatusDeploying": DeployStatusDeploying,
	"DeployStatusRunning":   DeployStatusRunning,
	"DeployStatusFailed":    DeployStatusFailed,
	"DeployStatusStopped":   DeployStatusStopped,
}

// canonicalFuncSurface 导出函数的转发行为断言（8 项）。
var canonicalFuncSurface = map[string]func(t *testing.T){
	"VerifyCosignSignature": func(t *testing.T) {
		got := VerifyCosignSignature(nil, "", "")
		want := canonical.VerifyCosignSignature(nil, "", "")
		if (got == nil) != (want == nil) {
			t.Fatalf("VerifyCosignSignature 空载荷结果分叉：转发层 %v，canonical %v", got, want)
		}
		if got != nil && got.Error() != want.Error() {
			t.Fatalf("VerifyCosignSignature 错误文本分叉：转发层 %q，canonical %q", got, want)
		}
	},
	"NewInstaller": func(t *testing.T) {
		in := NewInstaller()
		assertSameType(t, "NewInstaller", in, canonical.NewInstaller())
		if _, err := in.FetchManifest(context.Background(), "://bad"); err == nil {
			t.Fatal("NewInstaller 转发后 FetchManifest 非法 URL 未报错")
		}
	},
	"NewJSONFileStore": func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "templates.json")
		store := NewJSONFileStore(path)
		assertSameType(t, "NewJSONFileStore", store, canonical.NewJSONFileStore(path))
		empty, err := store.Load()
		if err != nil || len(empty) != 0 {
			t.Fatalf("NewJSONFileStore 空后端加载异常：%v %d", err, len(empty))
		}
		if err := store.Save([]*AgentTemplate{{ID: "saved"}}); err != nil {
			t.Fatalf("NewJSONFileStore 保存失败：%v", err)
		}
		loaded, err := store.Load()
		if err != nil || len(loaded) != 1 || loaded[0].ID != "saved" {
			t.Fatalf("NewJSONFileStore 往返异常：%v %+v", err, loaded)
		}
	},
	"WithStore": func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "registry.json")
		reg := NewTemplateRegistry(WithStore(NewJSONFileStore(path)))
		if err := reg.LoadError(); err != nil {
			t.Fatalf("WithStore 注入后 LoadError 非空：%v", err)
		}
		if err := reg.Register(validTemplate("store-1")); err != nil {
			t.Fatalf("WithStore 注入后登记失败：%v", err)
		}
		reloaded := NewTemplateRegistry(WithStore(NewJSONFileStore(path)))
		if _, ok := reloaded.Get("store-1"); !ok {
			t.Fatal("WithStore 注入后未持久化：重载读不到模板")
		}
	},
	"NewTemplateRegistry": func(t *testing.T) {
		reg := NewTemplateRegistry()
		assertSameType(t, "NewTemplateRegistry", reg, canonical.NewTemplateRegistry())
		if err := reg.Register(validTemplate("reg-1")); err != nil {
			t.Fatalf("NewTemplateRegistry 登记失败：%v", err)
		}
		if _, ok := reg.Get("reg-1"); !ok {
			t.Fatal("NewTemplateRegistry 登记后取不到模板")
		}
	},
	"NewDeployer": func(t *testing.T) {
		reg := NewTemplateRegistry()
		d := NewDeployer(reg)
		assertSameType(t, "NewDeployer", d, canonical.NewDeployer(canonical.NewTemplateRegistry()))
		res, err := d.Deploy(DeployConfig{TemplateID: "missing"})
		if err != nil {
			t.Fatalf("NewDeployer 部署未知模板返回错误：%v", err)
		}
		if res == nil || res.Success || res.Message != "template not found" {
			t.Fatalf("NewDeployer 转发后行为异常：%+v", res)
		}
	},
	"NewDistributedDeployer": func(t *testing.T) {
		dep := NewDeployer(NewTemplateRegistry())
		dd := NewDistributedDeployer(dep, stubCluster{}, DistributedDeployerConfig{})
		assertSameType(t, "NewDistributedDeployer", dd,
			canonical.NewDistributedDeployer(canonical.NewDeployer(canonical.NewTemplateRegistry()), stubCluster{}, canonical.DistributedDeployerConfig{}))
		if n := len(dd.ListDeployments()); n != 0 {
			t.Fatalf("NewDistributedDeployer 初始部署记录应为空，实际 %d", n)
		}
	},
	"NewClusterAdapter": func(t *testing.T) {
		a := NewClusterAdapter(ClusterAdapterConfig{
			LocalNodeID: "n1",
			IsLeaderFn:  func() bool { return true },
			ListNodesFn: func() []ClusterNode { return []ClusterNode{{ID: "n1"}} },
		})
		assertSameType(t, "NewClusterAdapter", a, canonical.NewClusterAdapter(canonical.ClusterAdapterConfig{}))
		if !a.IsLeader() {
			t.Fatal("NewClusterAdapter 未转发 IsLeaderFn")
		}
		if nodes := a.ListNodes(); len(nodes) != 1 || nodes[0].ID != "n1" {
			t.Fatalf("NewClusterAdapter 未转发 ListNodesFn：%+v", nodes)
		}
	},
}

// TestShimAliasesCanonicalMarketplace 断言本包导出类型均为 canonicalMarketplacePath 的类型别名。
func TestShimAliasesCanonicalMarketplace(t *testing.T) {
	for name, typ := range canonicalTypeSurface {
		if got := typ.PkgPath(); got != canonicalMarketplacePath {
			t.Errorf("%s 应为 %s 的类型别名，实际归属 %s：本包不得再承载实现", name, canonicalMarketplacePath, got)
		}
	}
}

// TestShimConstsForwardCanonicalMarketplace 断言常量值与 canonical 实现一致。
func TestShimConstsForwardCanonicalMarketplace(t *testing.T) {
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

// TestShimFuncsForwardCanonicalMarketplace 断言函数转发行为与 canonical 实现一致。
func TestShimFuncsForwardCanonicalMarketplace(t *testing.T) {
	for name, run := range canonicalFuncSurface {
		t.Run(name, run)
	}
}

// TestShimCoversCanonicalExportSurface 断言三个导出面与 canonical 包双向一一对应。
func TestShimCoversCanonicalExportSurface(t *testing.T) {
	types, consts, funcs, vars := parseCanonicalExports(t, canonicalMarketplaceDir(t))
	if len(vars) != 0 {
		t.Fatalf("canonical 出现导出变量 %v：转发层需显式覆盖", vars)
	}
	assertSurfaceMatches(t, "类型", types, keysOf(canonicalTypeSurface))
	assertSurfaceMatches(t, "常量", consts, keysOf(canonicalConstSurface))
	assertSurfaceMatches(t, "函数", funcs, keysOf(canonicalFuncSurface))
}

// stubCluster 最小 ClusterProvider 实现（守卫测试专用）。
type stubCluster struct{}

func (stubCluster) GetNodeForKey(string) (string, bool) { return "", false }
func (stubCluster) GetNodesForKey(string, int) []string { return nil }
func (stubCluster) ListNodes() []ClusterNode            { return nil }
func (stubCluster) GetState() StateProvider             { return nil }
func (stubCluster) IsLeader() bool                      { return false }
func (stubCluster) GetLocalNodeID() string              { return "stub" }

// validTemplate 构造可通过 Validate 的最小模板。
func validTemplate(id string) *AgentTemplate {
	return &AgentTemplate{
		ID:           id,
		Name:         "模板-" + id,
		Version:      "1.0.0",
		Author:       "b6a-dups",
		Category:     "coding",
		SystemPrompt: "你是测试模板。",
	}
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

// canonicalMarketplaceDir 定位 canonical 包源码目录（相对本测试文件）。
func canonicalMarketplaceDir(t *testing.T) string {
	t.Helper()
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("无法定位测试文件路径")
	}
	return filepath.Join(filepath.Dir(file), "..", "..", "marketplace")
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
