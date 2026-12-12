package main

import (
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// skipDirs 是不参与文档死链扫描的目录。
// sdk/ 与 extensions/ 为归档的多语言资产（Batch 2 起由 A2A/MCP/AG-UI 网络协议替代），
// 其中的历史文档不构成主仓库文档链路的真值。
var skipDirs = map[string]bool{
	".git":         true,
	".tower":       true,
	".claude":      true,
	".zcode":       true,
	".qoder":       true,
	".aelacli":     true,
	".pdf-build":   true,
	".promo-build": true,
	"node_modules": true,
	"dist":         true,
	"vendor":       true,
	"deliverables": true,
	"sdk":          true,
	"extensions":   true,
}

// markdownLinkRe 匹配行内 Markdown 链接与图片链接，捕获目标部分。
var markdownLinkRe = regexp.MustCompile(`!?\[[^\]]*\]\(\s*(<[^>]*>|[^)\s]+)(?:\s+"[^"]*")?\s*\)`)

// inlineCodeRe 用于剔除行内代码，避免把示例链接当作真实链接。
var inlineCodeRe = regexp.MustCompile("`[^`]*`")

var externalPrefixes = []string{
	"http://", "https://", "mailto:", "tel:", "data:", "ftp://",
	"skill://", "rule://", "javascript:", "mcp://",
}

// checkLinksAt 扫描 root 下全部 Markdown 文件的相对链接。
func checkLinksAt(root string) (Report, error) {
	report := Report{}
	files, err := collectMarkdown(root)
	if err != nil {
		return report, err
	}
	report.MarkdownFiles = len(files)
	for _, file := range files {
		content, readErr := os.ReadFile(file)
		if readErr != nil {
			return report, fmt.Errorf("读取 %s: %w", file, readErr)
		}
		for _, target := range extractRelativeLinks(string(content)) {
			report.LinksChecked++
			abs := filepath.Join(filepath.Dir(file), filepath.FromSlash(target))
			if existsExact(abs) {
				continue
			}
			relFile := relativeTo(root, file)
			report.addFailure("%s → %s（目标不存在）", relFile, target)
		}
	}
	report.Checks += report.LinksChecked
	if report.OK() {
		report.addInfo("%d 个 Markdown 文件的 %d 条相对链接全部可达", report.MarkdownFiles, report.LinksChecked)
	}
	return report, nil
}

// collectMarkdown 递归收集 *.md 文件，跳过 skipDirs 与所有以 . 开头的目录（仓库根除外）。
func collectMarkdown(root string) ([]string, error) {
	var files []string
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() {
			if path == root {
				return nil
			}
			name := entry.Name()
			if skipDirs[name] {
				return filepath.SkipDir
			}
			if strings.HasPrefix(name, ".") {
				return filepath.SkipDir
			}
			return nil
		}
		if strings.EqualFold(filepath.Ext(entry.Name()), ".md") {
			files = append(files, path)
		}
		return nil
	})
	return files, err
}

// extractRelativeLinks 从 Markdown 文本中提取需要做文件存在性校验的相对目标。
// 代码块、行内代码、外链、纯锚点与站内绝对路径都会被忽略。
func extractRelativeLinks(content string) []string {
	content = stripFencedCode(content)
	content = inlineCodeRe.ReplaceAllString(content, "")

	var targets []string
	for _, match := range markdownLinkRe.FindAllStringSubmatch(content, -1) {
		raw := strings.TrimSpace(match[1])
		raw = strings.Trim(raw, "<>")
		if raw == "" {
			continue
		}
		if shouldSkipTarget(raw) {
			continue
		}
		target := raw
		if idx := strings.IndexAny(target, "#?"); idx >= 0 {
			target = target[:idx]
		}
		if target == "" {
			continue
		}
		if strings.HasPrefix(target, "/") {
			continue
		}
		if decoded, err := url.PathUnescape(target); err == nil {
			target = decoded
		}
		target = filepath.ToSlash(filepath.Clean(filepath.FromSlash(target)))
		if target == "." {
			continue
		}
		targets = append(targets, target)
	}
	return targets
}

// stripFencedCode 移除 ``` / ~~~ 围栏代码块内的内容。
func stripFencedCode(content string) string {
	lines := strings.Split(content, "\n")
	var b strings.Builder
	inFence := false
	var fenceMarker string
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		marker := ""
		switch {
		case strings.HasPrefix(trimmed, "```"):
			marker = "```"
		case strings.HasPrefix(trimmed, "~~~"):
			marker = "~~~"
		}
		if marker != "" {
			if !inFence {
				inFence = true
				fenceMarker = marker
			} else if marker == fenceMarker {
				inFence = false
				fenceMarker = ""
			}
			b.WriteString("\n")
			continue
		}
		if inFence {
			b.WriteString("\n")
			continue
		}
		b.WriteString(line)
		b.WriteString("\n")
	}
	return b.String()
}

func shouldSkipTarget(raw string) bool {
	if strings.HasPrefix(raw, "#") {
		return true
	}
	for _, prefix := range externalPrefixes {
		if strings.HasPrefix(strings.ToLower(raw), prefix) {
			return true
		}
	}
	return strings.Contains(raw, "://")
}

// existsExact 按大小写精确校验路径是否存在。
// Windows 文件系统大小写不敏感，直接 os.Stat 会让 Linux CI 才暴露的大小写死链在本机漏过，
// 因此逐级比对目录项名称。
func existsExact(abs string) bool {
	abs = filepath.Clean(abs)
	volume := filepath.VolumeName(abs)
	rest := strings.TrimPrefix(abs, volume)
	rest = strings.TrimPrefix(rest, string(filepath.Separator))

	current := volume + string(filepath.Separator)
	if current == string(filepath.Separator) {
		current = string(filepath.Separator)
	}
	parts := strings.Split(rest, string(filepath.Separator))
	for _, part := range parts {
		if part == "" || part == "." {
			continue
		}
		if part == ".." {
			current = filepath.Dir(current)
			continue
		}
		entries, err := os.ReadDir(current)
		if err != nil {
			return false
		}
		found := false
		for _, entry := range entries {
			if entry.Name() == part {
				found = true
				break
			}
		}
		if !found {
			return false
		}
		current = filepath.Join(current, part)
	}
	_, err := os.Stat(current)
	return err == nil
}

// relativeTo 返回以 / 分隔的仓库相对路径，便于报告在不同平台一致。
func relativeTo(root, path string) string {
	rel, err := filepath.Rel(root, path)
	if err != nil {
		return filepath.ToSlash(path)
	}
	return filepath.ToSlash(rel)
}
