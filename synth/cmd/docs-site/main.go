// Command docs-site 将 Synth 精选现行文档编译为零依赖纯静态 HTML 文档站。
//
//	go run ./synth/cmd/docs-site -root . -out dist-docs
//
// 仅依赖 Go 标准库，支持标题、段落、无序/有序列表、围栏代码块、表格、引用块、
// 图片、行内代码/加粗/链接与分割线。站内 .md 链接自动重写为 .html，未收录的
// 仓库文件链接回退到 GitHub main 分支对应路径，避免产生站内死链。
package main

import (
	"flag"
	"fmt"
	"html"
	"io"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

const repoBlobBase = "https://github.com/Mirelth/Mirelth-Synth/blob/main/"
const repoTreeBase = "https://github.com/Mirelth/Mirelth-Synth/tree/main/"

// navGroup 定义侧边栏分组元信息。
type navGroup struct {
	ID    string
	Label string
}

var navGroups = []navGroup{
	{ID: "getting-started", Label: "快速上手"},
	{ID: "concepts", Label: "核心概念"},
	{ID: "api-reference", Label: "API 参考"},
	{ID: "guides", Label: "使用指南"},
	{ID: "cookbook", Label: "Cookbook"},
	{ID: "advanced", Label: "进阶主题"},
	{ID: "release", Label: "部署与版本"},
}

type pageSpec struct {
	SrcRel   string // 相对于仓库根的正斜杠路径
	OutRel   string // 相对于输出目录的正斜杠路径
	Group    string // "" 表示首页
	Optional bool
}

type page struct {
	SrcRel string
	OutRel string
	Title  string
	Group  string
	MD     string
	HTML   string
}

var (
	versionConstRe = regexp.MustCompile(`(?m)^\s*const\s+Version\s*=\s*"([^"]+)"`)
	headingLineRe  = regexp.MustCompile(`^#\s+(.*)$`)
	codeFenceRe    = regexp.MustCompile("^```")
	orderedRe      = regexp.MustCompile(`^\s*\d+\.\s+`)
	imageRe        = regexp.MustCompile(`!\[([^\]]*)\]\(([^)]+)\)`)
	linkRe         = regexp.MustCompile(`\[([^\]]+)\]\(([^)]+)\)`)
	boldRe         = regexp.MustCompile(`\*\*([^*]+)\*\*`)
	inlineCodeRe   = regexp.MustCompile("`([^`]+)`")
	tableSepRe     = regexp.MustCompile(`^\s*\|?[\s:|-]+\|[\s:|-]*$`)
	slugNonWordRe  = regexp.MustCompile(`[^\p{L}\p{N}]+`)
	placeholderRe  = regexp.MustCompile("\x00CODE(\\d+)\x00")
)

func main() {
	root := flag.String("root", ".", "repository root directory")
	out := flag.String("out", "dist-docs", "output directory")
	flag.Parse()

	pages, ver, err := buildSite(*root, *out)
	if err != nil {
		fmt.Fprintln(os.Stderr, "docs-site:", err)
		os.Exit(1)
	}
	fmt.Printf("docs-site: wrote %d pages (v%s) to %s\n", len(pages), ver, *out)
}

func readVersion(root string) string {
	data, err := os.ReadFile(filepath.Join(root, "synth", "pkg", "agent.go"))
	if err != nil {
		return "9"
	}
	if m := versionConstRe.FindStringSubmatch(string(data)); len(m) == 2 {
		return strings.TrimSpace(m[1])
	}
	return "9"
}

func collectSpecs(root string) ([]pageSpec, error) {
	specs := []pageSpec{
		{SrcRel: "synth/docs/index.md", OutRel: "index.html", Group: ""},
		// 快速上手
		{SrcRel: "docs/快速开始.md", OutRel: "getting-started/quickstart.html", Group: "getting-started", Optional: true},
	}
	addDir := func(srcDir, outDir, group string) error {
		absDir := filepath.Join(root, filepath.FromSlash(srcDir))
		entries, err := os.ReadDir(absDir)
		if err != nil {
			if os.IsNotExist(err) {
				return nil
			}
			return err
		}
		var names []string
		for _, e := range entries {
			if e.IsDir() || !strings.HasSuffix(e.Name(), ".md") {
				continue
			}
			names = append(names, e.Name())
		}
		sort.Strings(names)
		for _, name := range names {
			stem := strings.TrimSuffix(name, ".md")
			specs = append(specs, pageSpec{
				SrcRel: path.Join(srcDir, name),
				OutRel: path.Join(outDir, stem+".html"),
				Group:  group,
			})
		}
		return nil
	}

	if err := addDir("synth/docs/getting-started", "getting-started", "getting-started"); err != nil {
		return nil, err
	}

	// 核心概念
	specs = append(specs,
		pageSpec{SrcRel: "docs/架构图.md", OutRel: "concepts/architecture.html", Group: "concepts", Optional: true},
		pageSpec{SrcRel: "docs/Studio指南.md", OutRel: "concepts/studio.html", Group: "concepts", Optional: true},
	)
	if err := addDir("synth/docs/concepts", "concepts", "concepts"); err != nil {
		return nil, err
	}

	// API 参考
	specs = append(specs,
		pageSpec{SrcRel: "docs/API参考.md", OutRel: "api-reference/overview.html", Group: "api-reference", Optional: true},
	)
	if err := addDir("synth/docs/api-reference", "api-reference", "api-reference"); err != nil {
		return nil, err
	}

	// 使用指南 / Cookbook / 进阶主题
	if err := addDir("synth/docs/guides", "guides", "guides"); err != nil {
		return nil, err
	}
	if err := addDir("synth/docs/cookbook", "cookbook", "cookbook"); err != nil {
		return nil, err
	}
	if err := addDir("synth/docs/advanced", "advanced", "advanced"); err != nil {
		return nil, err
	}

	// 部署与版本
	specs = append(specs,
		pageSpec{SrcRel: "docs/部署指南.md", OutRel: "release/deploy.html", Group: "release", Optional: true},
		pageSpec{SrcRel: "synth/docs/版本规范.md", OutRel: "release/versioning.html", Group: "release", Optional: true},
		pageSpec{SrcRel: "docs/CHANGELOG.md", OutRel: "release/changelog.html", Group: "release", Optional: true},
		pageSpec{SrcRel: "synth/docs/CHANGELOG-v9.0.md", OutRel: "release/changelog-v9.0.html", Group: "release", Optional: true},
		pageSpec{SrcRel: "docs/文档权威索引.md", OutRel: "release/doc-index.html", Group: "release", Optional: true},
		pageSpec{SrcRel: "docs/benchmark-report-v8.md", OutRel: "release/benchmark.html", Group: "release", Optional: true},
		pageSpec{SrcRel: "docs/v9-migration-plan.md", OutRel: "release/v9-migration.html", Group: "release", Optional: true},
		pageSpec{SrcRel: "contrib/README.md", OutRel: "release/contrib.html", Group: "release", Optional: true},
	)
	return specs, nil
}

func buildSite(root, out string) ([]page, string, error) {
	specs, err := collectSpecs(root)
	if err != nil {
		return nil, "", err
	}
	var pages []page
	srcToOut := make(map[string]string, len(specs))

	for _, sp := range specs {
		abs := filepath.Join(root, filepath.FromSlash(sp.SrcRel))
		raw, readErr := os.ReadFile(abs)
		if readErr != nil {
			if sp.Optional && os.IsNotExist(readErr) {
				continue
			}
			return nil, "", fmt.Errorf("读取 %s 失败: %w", sp.SrcRel, readErr)
		}
		md := stripFrontmatter(string(raw))
		title := firstHeading(md)
		if title == "" {
			title = strings.TrimSuffix(path.Base(sp.SrcRel), ".md")
		}
		srcToOut[sp.SrcRel] = sp.OutRel
		pages = append(pages, page{
			SrcRel: sp.SrcRel,
			OutRel: sp.OutRel,
			Title:  title,
			Group:  sp.Group,
			MD:     md,
		})
	}
	if len(pages) == 0 {
		return nil, "", fmt.Errorf("未找到任何文档页面")
	}

	assetToOut := make(map[string]string)
	svgSrc := filepath.Join(root, "synth", "docs", "synth-architecture.svg")
	if _, statErr := os.Stat(svgSrc); statErr == nil {
		assetToOut["synth/docs/synth-architecture.svg"] = "synth-architecture.svg"
	}

	if err := os.MkdirAll(out, 0o755); err != nil {
		return nil, "", err
	}
	if dst, ok := assetToOut["synth/docs/synth-architecture.svg"]; ok {
		if err := copyFile(svgSrc, filepath.Join(out, dst)); err != nil {
			return nil, "", err
		}
	}

	ver := readVersion(root)
	for i := range pages {
		base := strings.Repeat("../", strings.Count(pages[i].OutRel, "/"))
		curSrc := pages[i].SrcRel
		pages[i].HTML = renderMarkdown(pages[i].MD, func(href string) string {
			return resolveHref(curSrc, href, base, srcToOut, assetToOut)
		})
	}

	for _, p := range pages {
		dest := filepath.Join(out, filepath.FromSlash(p.OutRel))
		if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
			return nil, "", err
		}
		if err := os.WriteFile(dest, []byte(renderLayout(p, pages, ver)), 0o644); err != nil {
			return nil, "", err
		}
	}
	if err := os.WriteFile(filepath.Join(out, "style.css"), []byte(siteCSS), 0o644); err != nil {
		return nil, "", err
	}
	if err := os.WriteFile(filepath.Join(out, ".nojekyll"), nil, 0o644); err != nil {
		return nil, "", err
	}
	return pages, ver, nil
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer func() { _ = in.Close() }()

	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		return err
	}
	return out.Close()
}

func stripFrontmatter(md string) string {
	norm := strings.ReplaceAll(md, "\r\n", "\n")
	if strings.HasPrefix(norm, "---\n") {
		if i := strings.Index(norm[4:], "\n---\n"); i >= 0 {
			return norm[4+i+5:]
		}
	}
	return norm
}

func firstHeading(md string) string {
	for _, line := range strings.Split(md, "\n") {
		if m := headingLineRe.FindStringSubmatch(strings.TrimSpace(line)); m != nil {
			return strings.TrimSpace(m[1])
		}
	}
	return ""
}

func resolveHref(curSrcRel, rawHref, base string, srcToOut, assetToOut map[string]string) string {
	href := html.UnescapeString(strings.TrimSpace(rawHref))
	if href == "" ||
		strings.HasPrefix(href, "http://") ||
		strings.HasPrefix(href, "https://") ||
		strings.HasPrefix(href, "mailto:") ||
		strings.HasPrefix(href, "data:") ||
		strings.HasPrefix(href, "#") {
		return href
	}

	target := href
	fragment := ""
	if idx := strings.IndexByte(href, '#'); idx >= 0 {
		target = href[:idx]
		fragment = href[idx:]
	}
	isDir := strings.HasSuffix(target, "/")
	resolved := path.Clean(path.Join(path.Dir(curSrcRel), target))
	if resolved == "." {
		resolved = ""
	}

	if outRel, ok := srcToOut[resolved]; ok {
		return base + outRel + fragment
	}
	if isDir && resolved != "" {
		if outRel, ok := srcToOut[resolved+"/index.md"]; ok {
			return base + outRel + fragment
		}
		if outRel, ok := srcToOut[resolved+"/README.md"]; ok {
			return base + outRel + fragment
		}
	}
	if assetOut, ok := assetToOut[resolved]; ok {
		return base + assetOut
	}
	if resolved == "" {
		return "https://github.com/Mirelth/Mirelth-Synth"
	}
	if isDir {
		return repoTreeBase + resolved
	}
	return repoBlobBase + resolved + fragment
}

func renderLayout(cur page, pages []page, ver string) string {
	base := strings.Repeat("../", strings.Count(cur.OutRel, "/"))
	var nav strings.Builder
	nav.WriteString(`<div class="brand-row">`)
	nav.WriteString(`<a class="brand" href="` + base + `index.html">Synth 文档</a>`)
	nav.WriteString(`<span class="ver-pill">v` + html.EscapeString(ver) + `</span>`)
	nav.WriteString(`</div>`)
	nav.WriteString(`<input id="nav-filter" class="nav-search" type="search" placeholder="搜索文档…" aria-label="搜索文档">`)
	nav.WriteString(`<nav>`)

	grouped := make(map[string][]page)
	for _, p := range pages {
		if p.OutRel == "index.html" {
			continue
		}
		grouped[p.Group] = append(grouped[p.Group], p)
	}
	for _, g := range navGroups {
		items := grouped[g.ID]
		if len(items) == 0 {
			continue
		}
		nav.WriteString(`<div class="nav-group"><div class="nav-label">` + html.EscapeString(g.Label) + `</div>`)
		for _, p := range items {
			cls := ""
			if p.OutRel == cur.OutRel {
				cls = ` class="active"`
			}
			nav.WriteString(`<a` + cls + ` href="` + base + p.OutRel + `">` + html.EscapeString(p.Title) + `</a>`)
		}
		nav.WriteString(`</div>`)
	}
	nav.WriteString(`</nav>`)

	pageTitle := cur.Title + " · Synth"
	if cur.OutRel == "index.html" || cur.Title == "Synth" {
		pageTitle = "Synth 文档"
	}

	return `<!doctype html>
<html lang="zh-CN"><head><meta charset="utf-8">
<meta name="viewport" content="width=device-width,initial-scale=1">
<title>` + html.EscapeString(pageTitle) + `</title>
<link rel="stylesheet" href="` + base + `style.css">
</head><body>
<div class="shell">
<aside>` + nav.String() + `</aside>
<main>
<article>
` + cur.HTML + `
</article>
<footer>Synth 文档 v` + html.EscapeString(ver) + ` · 由 synth/cmd/docs-site 零依赖纯 Go 生成 · <a href="https://github.com/Mirelth/Mirelth-Synth">GitHub</a></footer>
</main>
</div>
<script>(function(){var q=document.getElementById('nav-filter');if(!q)return;q.addEventListener('input',function(){var v=q.value.trim().toLowerCase();document.querySelectorAll('.nav-group').forEach(function(g){var any=false;g.querySelectorAll('a').forEach(function(a){var ok=!v||a.textContent.toLowerCase().indexOf(v)!==-1;a.style.display=ok?'':'none';if(ok)any=true;});g.style.display=any?'':'none';});});})();</script>
</body></html>
`
}

func renderMarkdown(md string, resolve func(string) string) string {
	lines := strings.Split(stripFrontmatter(md), "\n")
	var b strings.Builder
	var para []string
	var list []string
	var listTag string
	var quote []string

	flushPara := func() {
		if len(para) == 0 {
			return
		}
		b.WriteString("<p>" + inline(strings.Join(para, " "), resolve) + "</p>\n")
		para = nil
	}
	flushList := func() {
		if len(list) == 0 {
			return
		}
		tag := listTag
		if tag == "" {
			tag = "ul"
		}
		b.WriteString("<" + tag + ">\n")
		for _, item := range list {
			b.WriteString("<li>" + inline(item, resolve) + "</li>\n")
		}
		b.WriteString("</" + tag + ">\n")
		list = nil
		listTag = ""
	}
	flushQuote := func() {
		if len(quote) == 0 {
			return
		}
		b.WriteString("<blockquote>" + inline(strings.Join(quote, " "), resolve) + "</blockquote>\n")
		quote = nil
	}

	inCode := false
	var code []string
	codeLang := ""
	inTable := false

	for i := 0; i < len(lines); i++ {
		line := lines[i]
		trimmed := strings.TrimSpace(line)

		if codeFenceRe.MatchString(trimmed) {
			if inCode {
				b.WriteString(`<pre><code class="lang-` + html.EscapeString(codeLang) + `">` + html.EscapeString(strings.Join(code, "\n")) + "</code></pre>\n")
				code = nil
				inCode = false
			} else {
				flushPara()
				flushList()
				flushQuote()
				inCode = true
				codeLang = strings.TrimSpace(strings.TrimPrefix(trimmed, "```"))
			}
			continue
		}
		if inCode {
			code = append(code, line)
			continue
		}

		if !inTable && strings.Contains(line, "|") && i+1 < len(lines) && tableSepRe.MatchString(lines[i+1]) {
			flushPara()
			flushList()
			flushQuote()
			inTable = true
			header := splitRow(line)
			b.WriteString(`<div class="table-wrap"><table><thead><tr>`)
			for _, h := range header {
				b.WriteString("<th>" + inline(h, resolve) + "</th>")
			}
			b.WriteString("</tr></thead><tbody>\n")
			i++
			continue
		}
		if inTable {
			if strings.Contains(line, "|") && trimmed != "" {
				b.WriteString("<tr>")
				for _, c := range splitRow(line) {
					b.WriteString("<td>" + inline(c, resolve) + "</td>")
				}
				b.WriteString("</tr>\n")
				continue
			}
			b.WriteString("</tbody></table></div>\n")
			inTable = false
		}

		switch {
		case trimmed == "":
			flushPara()
			flushList()
			flushQuote()
		case strings.HasPrefix(trimmed, "#"):
			flushPara()
			flushList()
			flushQuote()
			level := 0
			for level < len(trimmed) && trimmed[level] == '#' {
				level++
			}
			text := strings.TrimSpace(trimmed[level:])
			if level > 6 {
				level = 6
			}
			fmt.Fprintf(&b, "<h%d id=\"%s\">%s</h%d>\n", level, slug(text), inline(text, resolve), level)
		case strings.HasPrefix(trimmed, ">"):
			flushPara()
			flushList()
			quote = append(quote, strings.TrimSpace(strings.TrimPrefix(trimmed, ">")))
		case strings.HasPrefix(trimmed, "- ") || strings.HasPrefix(trimmed, "* "):
			flushPara()
			flushQuote()
			if listTag != "ul" {
				flushList()
				listTag = "ul"
			}
			list = append(list, strings.TrimSpace(trimmed[2:]))
		case orderedRe.MatchString(line):
			flushPara()
			flushQuote()
			if listTag != "ol" {
				flushList()
				listTag = "ol"
			}
			list = append(list, orderedRe.ReplaceAllString(trimmed, ""))
		case trimmed == "---" || trimmed == "***":
			flushPara()
			flushList()
			flushQuote()
			b.WriteString("<hr>\n")
		default:
			flushList()
			flushQuote()
			para = append(para, trimmed)
		}
	}
	if inCode {
		b.WriteString("<pre><code>" + html.EscapeString(strings.Join(code, "\n")) + "</code></pre>\n")
	}
	if inTable {
		b.WriteString("</tbody></table></div>\n")
	}
	flushPara()
	flushList()
	flushQuote()
	return b.String()
}

func splitRow(line string) []string {
	line = strings.TrimSpace(line)
	line = strings.TrimPrefix(line, "|")
	line = strings.TrimSuffix(line, "|")
	parts := strings.Split(line, "|")
	for i := range parts {
		parts[i] = strings.TrimSpace(parts[i])
	}
	return parts
}

func slug(s string) string {
	s = strings.ToLower(s)
	s = strings.ReplaceAll(s, " ", "-")
	s = slugNonWordRe.ReplaceAllString(s, "-")
	return strings.Trim(s, "-")
}

func inline(s string, resolve func(string) string) string {
	s = html.EscapeString(s)

	// 先保护行内代码，避免反引号内容被粗体/链接规则误改写
	var codeSpans []string
	s = inlineCodeRe.ReplaceAllStringFunc(s, func(m string) string {
		inner := strings.TrimPrefix(strings.TrimSuffix(m, "`"), "`")
		idx := len(codeSpans)
		codeSpans = append(codeSpans, "<code>"+inner+"</code>")
		return fmt.Sprintf("\x00CODE%d\x00", idx)
	})

	s = imageRe.ReplaceAllStringFunc(s, func(m string) string {
		sub := imageRe.FindStringSubmatch(m)
		alt := sub[1]
		src := sub[2]
		if resolve != nil {
			src = html.EscapeString(resolve(src))
		}
		return `<img src="` + src + `" alt="` + alt + `" loading="lazy">`
	})
	s = linkRe.ReplaceAllStringFunc(s, func(m string) string {
		sub := linkRe.FindStringSubmatch(m)
		label := sub[1]
		href := sub[2]
		if resolve != nil {
			href = html.EscapeString(resolve(href))
		}
		return `<a href="` + href + `">` + label + `</a>`
	})
	s = boldRe.ReplaceAllString(s, `<strong>$1</strong>`)

	s = placeholderRe.ReplaceAllStringFunc(s, func(m string) string {
		sub := placeholderRe.FindStringSubmatch(m)
		var idx int
		_, _ = fmt.Sscanf(sub[1], "%d", &idx)
		if idx >= 0 && idx < len(codeSpans) {
			return codeSpans[idx]
		}
		return m
	})
	return s
}

const siteCSS = `:root{--bg:#f6f7f9;--panel:#fff;--ink:#18202b;--muted:#5c6675;--line:#dce1e8;--accent:#0f766e;--code:#eef1f5}
@media(prefers-color-scheme:dark){:root{--bg:#0f1216;--panel:#161b22;--ink:#e6ebf2;--muted:#9aa5b4;--line:#28313c;--accent:#5eead4;--code:#1b222b}}
*{box-sizing:border-box}
body{margin:0;background:var(--bg);color:var(--ink);font:16px/1.7 Inter,"Noto Sans SC",system-ui,-apple-system,"Segoe UI",sans-serif}
.shell{display:grid;grid-template-columns:268px minmax(0,1fr);min-height:100vh}
aside{position:sticky;top:0;height:100vh;overflow:auto;padding:20px 14px;border-right:1px solid var(--line);background:var(--panel)}
.brand-row{display:flex;align-items:center;justify-content:space-between;gap:8px;padding:0 6px;margin-bottom:12px}
.brand{font-weight:800;letter-spacing:-.02em;font-size:1.05rem;color:var(--ink);text-decoration:none}
.ver-pill{font-size:11px;font-weight:600;padding:2px 7px;border-radius:999px;background:color-mix(in srgb,var(--accent) 14%,transparent);color:var(--accent);white-space:nowrap}
.nav-search{width:100%;padding:7px 10px;margin:0 0 14px;border:1px solid var(--line);border-radius:8px;background:var(--bg);color:var(--ink);font:inherit;font-size:13px;outline:none}
.nav-search:focus{border-color:var(--accent)}
nav a{display:block;padding:5px 10px;border-radius:8px;color:var(--muted);text-decoration:none;font-size:14px;line-height:1.45}
nav a:hover{background:var(--code);color:var(--ink)}
nav a.active{background:color-mix(in srgb,var(--accent) 14%,transparent);color:var(--accent);font-weight:700}
.nav-group{margin-bottom:14px}
.nav-label{font-size:11px;letter-spacing:.12em;text-transform:uppercase;color:var(--muted);margin:6px 10px}
main{padding:34px clamp(18px,5vw,64px) 60px;max-width:920px}
article h1{font-size:2rem;letter-spacing:-.02em;line-height:1.2;margin:0 0 1rem}
article h2{margin-top:2.2rem;font-size:1.35rem;border-bottom:1px solid var(--line);padding-bottom:.35rem}
article h3{margin-top:1.6rem;font-size:1.1rem}
article img{max-width:100%;height:auto;border:1px solid var(--line);border-radius:10px;background:var(--panel);margin:.8rem 0;display:block}
p{margin:.75rem 0;color:var(--ink)}
ul,ol{margin:.6rem 0;padding-left:1.5rem}
li{margin:.25rem 0}
code{background:var(--code);padding:1px 5px;border-radius:5px;font:.88em ui-monospace,SFMono-Regular,Consolas,monospace}
pre{background:var(--panel);border:1px solid var(--line);border-radius:10px;padding:14px 16px;overflow:auto}
pre code{background:none;padding:0;font-size:13px;line-height:1.65}
.table-wrap{overflow:auto}
table{width:100%;border-collapse:collapse;margin:1rem 0;font-size:14px}
th,td{border:1px solid var(--line);padding:8px 10px;text-align:left;vertical-align:top}
th{background:var(--code)}
blockquote{margin:1rem 0;padding:.6rem 1rem;border-left:3px solid var(--accent);background:var(--panel);color:var(--muted)}
a{color:var(--accent)}
hr{border:none;border-top:1px solid var(--line);margin:2rem 0}
footer{margin-top:3rem;padding-top:1rem;border-top:1px solid var(--line);color:var(--muted);font-size:12px}
@media(max-width:820px){.shell{grid-template-columns:1fr}aside{position:static;height:auto;border-right:none;border-bottom:1px solid var(--line)}}
`
