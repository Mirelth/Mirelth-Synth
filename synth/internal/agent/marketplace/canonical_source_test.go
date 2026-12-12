// canonical_source_test.go — marketplace 单一事实源守卫（Batch 6 收敛）
//
// 收敛结果：插件远程协议、cosign 验签、模板注册表与部署实现统一归属
// internal/marketplace；本包只保留类型别名与构造器转发，禁止再承载实现。
package marketplace

import (
	"reflect"
	"testing"
)

// canonicalMarketplacePath marketplace 实现包的导入路径。
const canonicalMarketplacePath = "github.com/Mirelth/Mirelth-Synth/v8/synth/internal/marketplace"

// TestShimAliasesCanonicalMarketplace 断言本包导出类型均为 canonicalMarketplacePath 的类型别名。
func TestShimAliasesCanonicalMarketplace(t *testing.T) {
	types := map[string]reflect.Type{
		"AgentTemplate":             reflect.TypeOf(AgentTemplate{}),
		"ValidationResult":          reflect.TypeOf(ValidationResult{}),
		"TemplateRegistry":          reflect.TypeOf(TemplateRegistry{}),
		"Deployer":                  reflect.TypeOf(Deployer{}),
		"DeployConfig":              reflect.TypeOf(DeployConfig{}),
		"DistributedDeployer":       reflect.TypeOf(DistributedDeployer{}),
		"DistributedDeployerConfig": reflect.TypeOf(DistributedDeployerConfig{}),
		"ClusterAdapter":            reflect.TypeOf(ClusterAdapter{}),
		"JSONFileStore":             reflect.TypeOf(JSONFileStore{}),
		"Catalog":                   reflect.TypeOf(Catalog{}),
	}
	for name, typ := range types {
		if got := typ.PkgPath(); got != canonicalMarketplacePath {
			t.Errorf("%s 应为 %s 的类型别名，实际归属 %s：本包不得再承载实现", name, canonicalMarketplacePath, got)
		}
	}
}
