// canonical_source_test.go — live 单一事实源守卫（Batch 6 收敛）
//
// 收敛结果：常驻运行时实现归属 internal/agent/realtime/live（实时/常驻运行时族
// 唯一归属树）；本包只保留类型别名与构造器转发，禁止再承载实现。
package live

import (
	"reflect"
	"testing"
)

// canonicalLivePath 常驻运行时实现包的导入路径。
const canonicalLivePath = "github.com/Mirelth/Mirelth-Synth/v8/synth/internal/agent/realtime/live"

// TestShimAliasesCanonicalLive 断言本包导出类型均为 canonicalLivePath 的类型别名。
func TestShimAliasesCanonicalLive(t *testing.T) {
	types := map[string]reflect.Type{
		"Runtime":      reflect.TypeOf(Runtime{}),
		"RuntimeStats": reflect.TypeOf(RuntimeStats{}),
		"Waker":        reflect.TypeOf(Waker{}),
		"Budget":       reflect.TypeOf(Budget{}),
		"WakeEvent":    reflect.TypeOf(WakeEvent{}),
		"TaskSpec":     reflect.TypeOf(TaskSpec{}),
		"TaskOutcome":  reflect.TypeOf(TaskOutcome{}),
		"IdleJob":      reflect.TypeOf(IdleJob{}),
		"Soak":         reflect.TypeOf(Soak{}),
		"SoakReport":   reflect.TypeOf(SoakReport{}),
	}
	for name, typ := range types {
		if got := typ.PkgPath(); got != canonicalLivePath {
			t.Errorf("%s 应为 %s 的类型别名，实际归属 %s：本包不得再承载实现", name, canonicalLivePath, got)
		}
	}
}
