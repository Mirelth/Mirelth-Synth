package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// writeFixture 在 t.TempDir() 下写入一组文件，返回根目录。
func writeFixture(t *testing.T, files map[string]string) string {
	t.Helper()
	root := t.TempDir()
	for rel, content := range files {
		path := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatalf("创建目录 %s: %v", rel, err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatalf("写入 %s: %v", rel, err)
		}
	}
	return root
}

func TestCheckLinksDetectsDeadRelativeLink(t *testing.T) {
	root := writeFixture(t, map[string]string{
		"docs/a.md": "# A\n\n[存在](./b.md)\n[缺失](./missing.md)\n",
		"docs/b.md": "# B\n",
	})

	report, err := checkLinksAt(root)
	if err != nil {
		t.Fatalf("checkLinksAt: %v", err)
	}
	if report.OK() {
		t.Fatal("应报告死链，但结果为通过")
	}
	if report.LinksChecked != 2 {
		t.Fatalf("LinksChecked = %d，期望 2", report.LinksChecked)
	}
	if !strings.Contains(report.Failures[0], "missing.md") {
		t.Fatalf("失败项未指向 missing.md: %v", report.Failures)
	}
}

func TestCheckLinksIgnoresExternalsAnchorsAndCode(t *testing.T) {
	content := strings.Join([]string{
		"# 标题",
		"",
		"[外链](https://example.com/x.md)",
		"[锚点](#section)",
		"[同文件锚点](./b.md#usage)",
		"[站内绝对路径](/api/x.md)",
		"[mail](mailto:a@b.c)",
		"[目录](./sub/)",
		"",
		"```markdown",
		"[代码块里的示例](./not-real.md)",
		"```",
		"",
		"行内示例：`[inline](./also-not-real.md)`",
	}, "\n")
	root := writeFixture(t, map[string]string{
		"docs/a.md":         content,
		"docs/b.md":         "# B\n",
		"docs/sub/index.md": "# Sub\n",
	})

	report, err := checkLinksAt(root)
	if err != nil {
		t.Fatalf("checkLinksAt: %v", err)
	}
	if !report.OK() {
		t.Fatalf("不应报告死链，实际: %v", report.Failures)
	}
	if report.LinksChecked != 2 {
		t.Fatalf("LinksChecked = %d，期望 2（./b.md#usage 与 ./sub/）", report.LinksChecked)
	}
}

func TestCheckLinksIsCaseSensitive(t *testing.T) {
	root := writeFixture(t, map[string]string{
		"docs/a.md":     "[大小写](./B.md)\n",
		"docs/b.md":     "# B\n",
		"docs/sub/c.md": "[目录大小写](../Sub/b.md)\n",
	})

	report, err := checkLinksAt(root)
	if err != nil {
		t.Fatalf("checkLinksAt: %v", err)
	}
	if report.OK() {
		t.Fatal("大小写不匹配的链接应被判定为死链（Linux CI 同样会失败）")
	}
	if len(report.Failures) != 2 {
		t.Fatalf("期望 2 条大小写死链，实际: %v", report.Failures)
	}
}

func TestCheckLinksRelativeParentTraversal(t *testing.T) {
	root := writeFixture(t, map[string]string{
		"docs/sub/a.md": "[上级](../b.md)\n",
		"docs/b.md":     "# B\n",
	})

	report, err := checkLinksAt(root)
	if err != nil {
		t.Fatalf("checkLinksAt: %v", err)
	}
	if !report.OK() {
		t.Fatalf("合法的 ../ 相对链接不应报错，实际: %v", report.Failures)
	}
}

func TestCheckLinksSkipsArchivedDirs(t *testing.T) {
	root := writeFixture(t, map[string]string{
		"docs/a.md":         "[ok](./b.md)\n",
		"docs/b.md":         "# B\n",
		"deliverables/r.md": "[dead](./nowhere.md)\n",
	})

	report, err := checkLinksAt(root)
	if err != nil {
		t.Fatalf("checkLinksAt: %v", err)
	}
	if !report.OK() {
		t.Fatalf("归档目录不应参与扫描，实际失败: %v", report.Failures)
	}
	if report.MarkdownFiles != 2 {
		t.Fatalf("MarkdownFiles = %d，期望 2", report.MarkdownFiles)
	}
}

func TestCheckLinksScansFormerSDKDir(t *testing.T) {
	root := writeFixture(t, map[string]string{
		"docs/a.md":        "[ok](./b.md)\n",
		"docs/b.md":        "# B\n",
		"sdk/ts/README.md": "[dead](./nowhere.md)\n",
	})

	report, err := checkLinksAt(root)
	if err != nil {
		t.Fatalf("checkLinksAt: %v", err)
	}
	if report.OK() {
		t.Fatal("sdk/ 已从仓库删除，不应再被 skipDirs 跳过；其死链应被报告")
	}
	if report.MarkdownFiles != 3 {
		t.Fatalf("MarkdownFiles = %d，期望 3", report.MarkdownFiles)
	}
}

func TestExtractRelativeLinksPatterns(t *testing.T) {
	cases := []struct {
		name    string
		content string
		want    int
	}{
		{"plain", "[a](./x.md)", 1},
		{"image", "![alt](./img.png)", 1},
		{"title", `[a](./x.md "标题")`, 1},
		{"angle", "[a](<./x y.md>)", 1},
		{"encoded", "[a](./%E4%B8%AD%E6%96%87.md)", 1},
		{"fence", "```\n[a](./x.md)\n```", 0},
		{"tilde-fence", "~~~\n[a](./x.md)\n~~~", 0},
		{"inline", "`[a](./x.md)`", 0},
		{"empty", "[]()", 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := extractRelativeLinks(tc.content)
			if len(got) != tc.want {
				t.Fatalf("got %v，期望 %d 条", got, tc.want)
			}
		})
	}
}

func TestResolveRootFindsRepoRootFromSubdirectory(t *testing.T) {
	root := writeFixture(t, map[string]string{
		"go.mod":             "module example.com/test\n",
		"synth/pkg/agent.go": "package pkg\n\nconst Version = \"1.2.3\"\n",
	})
	sub := filepath.Join(root, "synth", "docs")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Chdir(sub)

	got, err := resolveRoot(".")
	if err != nil {
		t.Fatalf("resolveRoot: %v", err)
	}
	gotInfo, err := os.Stat(got)
	if err != nil || !gotInfo.IsDir() {
		t.Fatalf("resolveRoot 返回无效目录: %v", err)
	}
	if filepath.Base(got) != filepath.Base(root) {
		t.Fatalf("resolveRoot = %s，期望 %s", got, root)
	}
}

func TestResolveRootFailsOutsideRepo(t *testing.T) {
	root := t.TempDir()
	t.Chdir(root)
	if _, err := resolveRoot("."); err == nil {
		t.Fatal("非仓库目录应返回错误")
	}
}
