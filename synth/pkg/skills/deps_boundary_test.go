package skills_test

import (
	"encoding/json"
	"os/exec"
	"strings"
	"testing"
)

// TestPkgSkills_NoHeavyOptionalDeps 确定性守卫：pkg/skills 禁止传递拉入 grpc/protobuf/pgx/wazero/etcd/redis/yaml。
func TestPkgSkills_NoHeavyOptionalDeps(t *testing.T) {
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
	}
	for _, dep := range pkg.Deps {
		for _, bad := range forbidden {
			if dep == bad || strings.HasPrefix(dep, bad+"/") {
				t.Errorf("pkg/skills 违例传递导入重依赖 %q（命中禁止前缀 %q）", dep, bad)
			}
		}
	}
}
