package llm_test

import (
	"encoding/json"
	"os/exec"
	"strings"
	"testing"
)

// TestPkgLLM_ZeroHeavyThirdPartyDeps 确定性守卫：pkg/llm 必须保持纯标准库零重依赖。
func TestPkgLLM_ZeroHeavyThirdPartyDeps(t *testing.T) {
	cmd := exec.Command("go", "list", "-json", ".")
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("go list -json failed: %v", err)
	}
	var pkg struct {
		Deps []string `json:"Deps"`
	}
	if err := json.Unmarshal(out, &pkg); err != nil {
		t.Fatalf("unmarshal go list output: %v", err)
	}

	forbidden := []string{
		"google.golang.org/grpc",
		"google.golang.org/protobuf",
		"github.com/jackc/pgx",
		"github.com/tetratelabs/wazero",
		"go.etcd.io/etcd",
		"github.com/redis/go-redis",
		"gopkg.in/yaml.v3",
		"modernc.org/sqlite",
	}
	for _, dep := range pkg.Deps {
		for _, bad := range forbidden {
			if dep == bad || strings.HasPrefix(dep, bad+"/") {
				t.Errorf("pkg/llm 违例引入重依赖 %q（命中禁止前缀 %q）", dep, bad)
			}
		}
	}
}
