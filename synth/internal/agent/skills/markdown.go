package skills

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

// SkillMarkdownFilename 是业界标准的技能清单文件名。
const SkillMarkdownFilename = "SKILL.md"

// ParseSkillMarkdown 解析标准 SKILL.md（YAML frontmatter + Markdown 指令正文）。
// 为保持零第三方 YAML 依赖，使用纯 Go 标准库解析常见标量与列表语法。
func ParseSkillMarkdown(data []byte) (*Skill, error) {
	text := strings.ReplaceAll(string(data), "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")
	trimmed := strings.TrimPrefix(text, "\ufeff") // 去除可选 UTF-8 BOM

	if !strings.HasPrefix(trimmed, "---\n") {
		return nil, errors.New("skills: SKILL.md 缺少起始 YAML frontmatter 分隔符 '---'")
	}
	rest := trimmed[len("---\n"):]
	endIdx := strings.Index(rest, "\n---")
	var frontmatter, body string
	if endIdx >= 0 {
		frontmatter = rest[:endIdx]
		after := rest[endIdx+len("\n---"):]
		if strings.HasPrefix(after, "\n") {
			after = after[1:]
		} else if after != "" {
			return nil, errors.New("skills: SKILL.md frontmatter 结束分隔符 '---' 后必须换行")
		}
		body = strings.TrimSpace(after)
	} else if strings.HasPrefix(rest, "---\n") || rest == "---" {
		frontmatter = ""
		body = strings.TrimSpace(strings.TrimPrefix(rest, "---"))
	} else {
		return nil, errors.New("skills: SKILL.md 缺少结束 YAML frontmatter 分隔符 '---'")
	}

	fields, lists, err := parseFrontmatter(frontmatter)
	if err != nil {
		return nil, err
	}

	name := strings.TrimSpace(fields["name"])
	if name == "" {
		return nil, errors.New("skills: SKILL.md frontmatter 缺少必填字段 name")
	}
	desc := strings.TrimSpace(fields["description"])
	if desc == "" {
		return nil, errors.New("skills: SKILL.md frontmatter 缺少必填字段 description")
	}

	ver := Version{Major: 1, Minor: 0, Patch: 0}
	if rawVer := strings.TrimSpace(fields["version"]); rawVer != "" {
		parsedVer, err := parseSemver(rawVer)
		if err != nil {
			return nil, fmt.Errorf("skills: 无效 version %q: %w", rawVer, err)
		}
		ver = parsedVer
	}

	status := SkillActive
	if rawStatus := strings.TrimSpace(fields["status"]); rawStatus != "" {
		switch SkillStatus(rawStatus) {
		case SkillDraft, SkillVerified, SkillActive, SkillDeprecated:
			status = SkillStatus(rawStatus)
		default:
			return nil, fmt.Errorf("skills: 无效 status %q", rawStatus)
		}
	}

	metadata := make(map[string]string)
	for k, v := range fields {
		switch k {
		case "name", "description", "version", "status":
		default:
			metadata[k] = v
		}
	}

	now := time.Now()
	return &Skill{
		ID:           deterministicSkillID(name),
		Name:         name,
		Description:  desc,
		Version:      ver,
		Status:       status,
		Input:        IOSchema{Fields: make(map[string]string)},
		Output:       IOSchema{Fields: make(map[string]string)},
		Tags:         lists["tags"],
		Instructions: body,
		AllowedTools: lists["allowed-tools"],
		Metadata:     metadata,
		CreatedAt:    now,
		UpdatedAt:    now,
	}, nil
}

// RenderSkillMarkdown 将 Skill 序列化为标准 SKILL.md，保证与 ParseSkillMarkdown 往返一致。
func RenderSkillMarkdown(s *Skill) string {
	if s == nil {
		return ""
	}
	var b strings.Builder
	b.WriteString("---\n")
	fmt.Fprintf(&b, "name: %s\n", formatYAMLScalar(s.Name))
	fmt.Fprintf(&b, "description: %s\n", formatYAMLScalar(s.Description))
	if s.Version.Major != 0 || s.Version.Minor != 0 || s.Version.Patch != 0 {
		fmt.Fprintf(&b, "version: %s\n", s.Version.String())
	}
	if s.Status != "" {
		fmt.Fprintf(&b, "status: %s\n", s.Status)
	}
	if len(s.Tags) > 0 {
		writeYAMLList(&b, "tags", s.Tags)
	}
	if len(s.AllowedTools) > 0 {
		writeYAMLList(&b, "allowed-tools", s.AllowedTools)
	}
	if len(s.Metadata) > 0 {
		keys := make([]string, 0, len(s.Metadata))
		for k := range s.Metadata {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			fmt.Fprintf(&b, "%s: %s\n", k, formatYAMLScalar(s.Metadata[k]))
		}
	}
	b.WriteString("---\n")
	if instr := strings.TrimSpace(s.Instructions); instr != "" {
		b.WriteByte('\n')
		b.WriteString(instr)
		b.WriteByte('\n')
	}
	return b.String()
}

// LoadSkillsFromFS 从任意 fs.FS（支持 embed.FS / os.DirFS）递归加载所有 SKILL.md。
func LoadSkillsFromFS(fsys fs.FS, root string) ([]*Skill, error) {
	if fsys == nil {
		return nil, errors.New("skills: fsys 不能为空")
	}
	if root == "" {
		root = "."
	}
	var paths []string
	err := fs.WalkDir(fsys, root, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			return nil
		}
		if d.Name() == SkillMarkdownFilename {
			paths = append(paths, p)
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("skills: 遍历 %q 失败: %w", root, err)
	}
	sort.Strings(paths)

	out := make([]*Skill, 0, len(paths))
	for _, p := range paths {
		data, err := fs.ReadFile(fsys, p)
		if err != nil {
			return nil, fmt.Errorf("skills: 读取 %s 失败: %w", p, err)
		}
		sk, err := ParseSkillMarkdown(data)
		if err != nil {
			return nil, fmt.Errorf("skills: 解析 %s 失败: %w", p, err)
		}
		if sk.Metadata == nil {
			sk.Metadata = make(map[string]string)
		}
		sk.Metadata["source_path"] = p
		out = append(out, sk)
	}
	return out, nil
}

// LoadSkillsDir 从本地目录递归加载所有 SKILL.md。
func LoadSkillsDir(dir string) ([]*Skill, error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	return LoadSkillsFromFS(os.DirFS(abs), ".")
}

// LoadSkillsIntoStore 从 fs.FS 加载所有 SKILL.md 并写入 Store，返回成功加载数量。
func LoadSkillsIntoStore(fsys fs.FS, root string, store *Store) (int, error) {
	if store == nil {
		return 0, errors.New("skills: store 不能为空")
	}
	loaded, err := LoadSkillsFromFS(fsys, root)
	if err != nil {
		return 0, err
	}
	for _, sk := range loaded {
		store.Save(sk)
	}
	return len(loaded), nil
}

func parseFrontmatter(raw string) (map[string]string, map[string][]string, error) {
	fields := make(map[string]string)
	lists := make(map[string][]string)

	lines := strings.Split(raw, "\n")
	currentListKey := ""
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		if strings.HasPrefix(trimmed, "- ") && currentListKey != "" {
			item := unquoteYAML(strings.TrimSpace(trimmed[2:]))
			if item != "" {
				lists[currentListKey] = append(lists[currentListKey], item)
			}
			continue
		}
		currentListKey = ""

		colon := strings.IndexByte(line, ':')
		if colon <= 0 {
			return nil, nil, fmt.Errorf("skills: frontmatter 第 %d 行语法无效: %q", i+1, line)
		}
		key := strings.TrimSpace(line[:colon])
		val := strings.TrimSpace(line[colon+1:])

		if val == "" {
			// 多行列表起始（例如 `tags:`）
			currentListKey = key
			continue
		}
		if strings.HasPrefix(val, "[") && strings.HasSuffix(val, "]") {
			inner := strings.TrimSpace(val[1 : len(val)-1])
			if inner == "" {
				lists[key] = nil
				continue
			}
			parts := strings.Split(inner, ",")
			items := make([]string, 0, len(parts))
			for _, p := range parts {
				if v := unquoteYAML(strings.TrimSpace(p)); v != "" {
					items = append(items, v)
				}
			}
			lists[key] = items
			continue
		}
		fields[key] = unquoteYAML(val)
	}
	return fields, lists, nil
}

func unquoteYAML(s string) string {
	if len(s) >= 2 {
		if (s[0] == '"' && s[len(s)-1] == '"') || (s[0] == '\'' && s[len(s)-1] == '\'') {
			return s[1 : len(s)-1]
		}
	}
	return s
}

func formatYAMLScalar(s string) string {
	if s == "" {
		return `""`
	}
	if strings.ContainsAny(s, ":#[]{}&*!|>'\"%@`\n") || strings.TrimSpace(s) != s {
		escaped := strings.ReplaceAll(s, `\`, `\\`)
		escaped = strings.ReplaceAll(escaped, `"`, `\"`)
		return `"` + escaped + `"`
	}
	return s
}

func writeYAMLList(b *strings.Builder, key string, items []string) {
	b.WriteString(key)
	b.WriteString(": [")
	for i, it := range items {
		if i > 0 {
			b.WriteString(", ")
		}
		b.WriteString(formatYAMLScalar(it))
	}
	b.WriteString("]\n")
}

func parseSemver(raw string) (Version, error) {
	raw = strings.TrimPrefix(strings.TrimSpace(raw), "v")
	parts := strings.Split(raw, ".")
	if len(parts) != 3 {
		return Version{}, errors.New("格式必须为 major.minor.patch")
	}
	maj, err := strconv.Atoi(parts[0])
	if err != nil {
		return Version{}, err
	}
	min, err := strconv.Atoi(parts[1])
	if err != nil {
		return Version{}, err
	}
	pat, err := strconv.Atoi(parts[2])
	if err != nil {
		return Version{}, err
	}
	return Version{Major: maj, Minor: min, Patch: pat}, nil
}

func deterministicSkillID(name string) string {
	sum := sha256.Sum256([]byte("skill-md:" + name))
	return "skill-" + hex.EncodeToString(sum[:8])
}
