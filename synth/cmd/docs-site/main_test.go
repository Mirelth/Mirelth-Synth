package main

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func TestRenderMarkdown(t *testing.T) {
	input := strings.Join([]string{
		"---",
		"title: ignored",
		"---",
		"# 中文 标题 Test",
		"",
		"段落里有 `**not bold**` 和 `[not link](foo.md)` 以及 **加粗** 与 [链接](bar.md)。",
		"",
		"![架构图](synth-architecture.svg)",
		"",
		"> 第一行",
		"> 第二行",
		"",
		"- 无序项 1",
		"- 无序项 2",
		"",
		"1. 有序项 A",
		"2. 有序项 B",
		"",
		"| 列1 | 列2 |",
		"| --- | --- |",
		"| a | b |",
		"",
		"```go",
		"fmt.Println(\"hi\")",
		"```",
	}, "\n")

	html := renderMarkdown(input, func(href string) string {
		if strings.HasSuffix(href, ".md") {
			return strings.TrimSuffix(href, ".md") + ".html"
		}
		return href
	})

	wants := []string{
		`<h1 id="中文-标题-test">中文 标题 Test</h1>`,
		`<code>**not bold**</code>`,
		`<code>[not link](foo.md)</code>`,
		`<strong>加粗</strong>`,
		`<a href="bar.html">链接</a>`,
		`<img src="synth-architecture.svg" alt="架构图" loading="lazy">`,
		`<blockquote>第一行 第二行</blockquote>`,
		`<ul>`,
		`<li>无序项 1</li>`,
		`<ol>`,
		`<li>有序项 A</li>`,
		`<div class="table-wrap"><table><thead><tr><th>列1</th><th>列2</th></tr></thead><tbody>`,
		`<pre><code class="lang-go">fmt.Println(&#34;hi&#34;)</code></pre>`,
	}
	for _, w := range wants {
		if !strings.Contains(html, w) {
			t.Errorf("渲染结果缺少 %q\n实际:\n%s", w, html)
		}
	}
	if strings.Contains(html, "title: ignored") {
		t.Errorf("frontmatter 未被剥离:\n%s", html)
	}
}

func TestResolveHref(t *testing.T) {
	srcToOut := map[string]string{
		"synth/docs/index.md":             "index.html",
		"synth/docs/concepts/security.md": "concepts/security.html",
		"contrib/README.md":               "release/contrib.html",
	}
	assetToOut := map[string]string{
		"synth/docs/synth-architecture.svg": "synth-architecture.svg",
	}

	tests := []struct {
		name   string
		curSrc string
		href   string
		base   string
		want   string
	}{
		{
			name:   "外部链接透传",
			curSrc: "synth/docs/index.md",
			href:   "https://example.com/a",
			base:   "",
			want:   "https://example.com/a",
		},
		{
			name:   "页内锚点透传",
			curSrc: "synth/docs/index.md",
			href:   "#quickstart",
			base:   "",
			want:   "#quickstart",
		},
		{
			name:   "跨目录 md 并保留锚点",
			curSrc: "synth/docs/concepts/security.md",
			href:   "../../../contrib/README.md#cluster",
			base:   "../",
			want:   "../release/contrib.html#cluster",
		},
		{
			name:   "本地 SVG 资源",
			curSrc: "synth/docs/index.md",
			href:   "synth-architecture.svg",
			base:   "",
			want:   "synth-architecture.svg",
		},
		{
			name:   "未收录文件回退 GitHub blob",
			curSrc: "synth/docs/index.md",
			href:   "../../AGENTS.md#sec",
			base:   "",
			want:   "https://github.com/Mirelth/Mirelth-Synth/blob/main/AGENTS.md#sec",
		},
		{
			name:   "未收录目录回退 GitHub tree",
			curSrc: "synth/docs/index.md",
			href:   "../../docs/archive/",
			base:   "",
			want:   "https://github.com/Mirelth/Mirelth-Synth/tree/main/docs/archive",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := resolveHref(tc.curSrc, tc.href, tc.base, srcToOut, assetToOut)
			if got != tc.want {
				t.Errorf("resolveHref(%q, %q) = %q, want %q", tc.curSrc, tc.href, got, tc.want)
			}
		})
	}
}

var attrURLRe = regexp.MustCompile(`(?:href|src)="([^"]+)"`)

func TestBuildSiteRepo(t *testing.T) {
	wd, err := os.Getwd()
	if err != nil {
		t.Fatalf("获取工作目录失败: %v", err)
	}
	repoRoot := filepath.Clean(filepath.Join(wd, "..", "..", ".."))
	outDir := t.TempDir()

	pages, ver, err := buildSite(repoRoot, outDir)
	if err != nil {
		t.Fatalf("buildSite 失败: %v", err)
	}
	if len(pages) <= 50 {
		t.Fatalf("生成页面数 = %d, 期望 > 50", len(pages))
	}
	expectedVer := readVersion(repoRoot)
	if ver != expectedVer {
		t.Fatalf("站点版本 = %q, 期望 %q", ver, expectedVer)
	}

	for _, required := range []string{"index.html", "style.css", ".nojekyll", "synth-architecture.svg"} {
		if _, statErr := os.Stat(filepath.Join(outDir, required)); statErr != nil {
			t.Errorf("缺少必需输出文件 %s: %v", required, statErr)
		}
	}

	indexBytes, err := os.ReadFile(filepath.Join(outDir, "index.html"))
	if err != nil {
		t.Fatalf("读取 index.html 失败: %v", err)
	}
	if !strings.Contains(string(indexBytes), "v"+expectedVer) {
		t.Errorf("index.html 缺少版本徽章 v%s", expectedVer)
	}
	if !strings.Contains(string(indexBytes), "<title>Synth 文档</title>") {
		t.Errorf("index.html 标题应为 <title>Synth 文档</title>")
	}
	if strings.Contains(string(indexBytes), "Synth · Synth") {
		t.Errorf("index.html 不应包含重复标题 Synth · Synth")
	}

	// 检查每个生成 HTML 的本地 href/src 是否全部指向实际存在的输出文件
	for _, p := range pages {
		full := filepath.Join(outDir, filepath.FromSlash(p.OutRel))
		data, readErr := os.ReadFile(full)
		if readErr != nil {
			t.Fatalf("读取 %s 失败: %v", p.OutRel, readErr)
		}
		matches := attrURLRe.FindAllStringSubmatch(string(data), -1)
		for _, m := range matches {
			ref := m[1]
			if strings.HasPrefix(ref, "http://") || strings.HasPrefix(ref, "https://") ||
				strings.HasPrefix(ref, "mailto:") || strings.HasPrefix(ref, "#") ||
				strings.HasPrefix(ref, "data:") {
				continue
			}
			clean := ref
			if i := strings.IndexAny(clean, "#?"); i >= 0 {
				clean = clean[:i]
			}
			if clean == "" {
				continue
			}
			target := filepath.Clean(filepath.Join(filepath.Dir(full), filepath.FromSlash(clean)))
			if _, statErr := os.Stat(target); statErr != nil {
				t.Errorf("%s 包含悬空本地链接 %q (目标 %s 不存在)", p.OutRel, ref, target)
			}
		}
	}
}
