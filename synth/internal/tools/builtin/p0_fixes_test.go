package builtin

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestDatabase_ReadOnlyEnforcesQueryOnly(t *testing.T) {
	dbTool, err := NewDatabase(":memory:", WithReadOnly(true))
	if err != nil {
		t.Fatalf("NewDatabase failed: %v", err)
	}
	defer dbTool.Close()

	var queryOnly int
	if err := dbTool.db.QueryRow("PRAGMA query_only").Scan(&queryOnly); err != nil || queryOnly != 1 {
		t.Fatalf("PRAGMA query_only = %d (err=%v), want 1", queryOnly, err)
	}

	// PRAGMA writable_schema=ON 在只读模式下必须被拒绝
	raw1, _ := json.Marshal(map[string]any{
		"action": "query",
		"sql":    "PRAGMA writable_schema = ON",
	})
	res, err := dbTool.Execute(context.Background(), raw1)
	if err == nil && res != nil && !res.IsError {
		t.Fatalf("read-only database allowed PRAGMA writable_schema = ON")
	}

	// VACUUM INTO 也必须被拒绝
	raw2, _ := json.Marshal(map[string]any{
		"action": "query",
		"sql":    "VACUUM INTO 'escape.db'",
	})
	res, err = dbTool.Execute(context.Background(), raw2)
	if err == nil && res != nil && !res.IsError {
		t.Fatalf("read-only database allowed VACUUM INTO")
	}
}

func TestFileSystem_MultiLevelNonExistentSymlinkAndSensitiveSymlink(t *testing.T) {
	base := t.TempDir()
	rootDir := filepath.Join(base, "root")
	outsideDir := filepath.Join(base, "outside")
	if err := os.MkdirAll(rootDir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(outsideDir, 0755); err != nil {
		t.Fatal(err)
	}

	// 1. 多级不存在子目录软链越狱：root/link_out -> outside
	linkOut := filepath.Join(rootDir, "link_out")
	if err := os.Symlink(outsideDir, linkOut); err != nil {
		t.Skipf("symlink requires elevated privileges on Windows: %v", err)
	}

	fsTool, err := NewFileSystem(rootDir)
	if err != nil {
		t.Fatal(err)
	}
	rawWrite, _ := json.Marshal(map[string]any{
		"action":  "write",
		"path":    "link_out/newdir/pwn.txt",
		"content": "pwned",
	})
	res, _ := fsTool.Execute(context.Background(), rawWrite)
	if res == nil || !res.IsError {
		t.Fatalf("multi-level symlink escape write succeeded: %+v", res)
	}
	if _, statErr := os.Stat(filepath.Join(outsideDir, "newdir")); !os.IsNotExist(statErr) {
		t.Fatalf("outsideDir/newdir was created despite jail check!")
	}

	// 2. 狱内软链指向敏感文件：root/safe.txt -> root/.env
	envFile := filepath.Join(rootDir, ".env")
	if err := os.WriteFile(envFile, []byte("SECRET=123"), 0600); err != nil {
		t.Fatal(err)
	}
	safeLink := filepath.Join(rootDir, "safe.txt")
	if err := os.Symlink(envFile, safeLink); err != nil {
		t.Skipf("symlink requires elevated privileges on Windows: %v", err)
	}
	rawRead, _ := json.Marshal(map[string]any{
		"action": "read",
		"path":   "safe.txt",
	})
	res, _ = fsTool.Execute(context.Background(), rawRead)
	if res == nil || !res.IsError {
		t.Fatalf("reading symlink to .env succeeded: %+v", res)
	}
}
