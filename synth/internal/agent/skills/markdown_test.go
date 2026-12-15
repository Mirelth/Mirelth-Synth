package skills

import (
	"strings"
	"testing"
	"testing/fstest"
)

func TestParseSkillMarkdownAndRoundTrip(t *testing.T) {
	raw := "---\r\n" +
		"name: go-security-audit\r\n" +
		"description: \"Audit Go code for injection and path traversal\"\r\n" +
		"version: 1.2.3\r\n" +
		"tags:\r\n" +
		"  - security\r\n" +
		"  - go\r\n" +
		"allowed-tools: [read_file, grep]\r\n" +
		"author: synth-team\r\n" +
		"---\r\n\r\n" +
		"## Checklist\n\n1. Check symlink jail.\n2. Check SQL parameters.\n"

	sk, err := ParseSkillMarkdown([]byte(raw))
	if err != nil {
		t.Fatalf("ParseSkillMarkdown 失败: %v", err)
	}
	if sk.Name != "go-security-audit" {
		t.Fatalf("Name=%q", sk.Name)
	}
	if sk.Description != "Audit Go code for injection and path traversal" {
		t.Fatalf("Description=%q", sk.Description)
	}
	if sk.Version.String() != "1.2.3" {
		t.Fatalf("Version=%s", sk.Version.String())
	}
	if sk.Status != SkillActive {
		t.Fatalf("默认 Status 应为 active，实际 %s", sk.Status)
	}
	if len(sk.Tags) != 2 || sk.Tags[0] != "security" || sk.Tags[1] != "go" {
		t.Fatalf("Tags=%v", sk.Tags)
	}
	if len(sk.AllowedTools) != 2 || sk.AllowedTools[0] != "read_file" {
		t.Fatalf("AllowedTools=%v", sk.AllowedTools)
	}
	if sk.Metadata["author"] != "synth-team" {
		t.Fatalf("Metadata=%v", sk.Metadata)
	}
	if !strings.Contains(sk.Instructions, "Check symlink jail") {
		t.Fatalf("Instructions=%q", sk.Instructions)
	}

	// Render -> Parse 往返一致性
	rendered := RenderSkillMarkdown(sk)
	sk2, err := ParseSkillMarkdown([]byte(rendered))
	if err != nil {
		t.Fatalf("往返解析失败: %v\nrendered:\n%s", err, rendered)
	}
	if sk2.Name != sk.Name || sk2.Description != sk.Description || sk2.Instructions != sk.Instructions {
		t.Fatalf("往返不一致: got=%+v want=%+v", sk2, sk)
	}
}

func TestParseSkillMarkdownValidationErrors(t *testing.T) {
	cases := []struct {
		name string
		raw  string
	}{
		{"missing frontmatter", "# No frontmatter"},
		{"unclosed frontmatter", "---\nname: a\ndescription: b\n"},
		{"missing name", "---\ndescription: b\n---\nhi"},
		{"missing description", "---\nname: a\n---\nhi"},
		{"invalid status", "---\nname: a\ndescription: b\nstatus: unknown\n---\nhi"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := ParseSkillMarkdown([]byte(tc.raw)); err == nil {
				t.Fatalf("期望 %s 返回错误", tc.name)
			}
		})
	}
}

func TestLoadSkillsFromFSAndStore(t *testing.T) {
	fsys := fstest.MapFS{
		"skills/audit/SKILL.md": {
			Data: []byte("---\nname: audit\ndescription: Audit repo\n---\nRun audit."),
		},
		"skills/nested/review/SKILL.md": {
			Data: []byte("---\nname: review\ndescription: Code review\ntags: [review]\n---\nRun review."),
		},
		"skills/ignored/README.md": {
			Data: []byte("not a skill"),
		},
	}

	store := NewStore()
	n, err := LoadSkillsIntoStore(fsys, "skills", store)
	if err != nil {
		t.Fatalf("LoadSkillsIntoStore 失败: %v", err)
	}
	if n != 2 {
		t.Fatalf("期望加载 2 个技能，实际 %d", n)
	}
	active := store.ListActive()
	if len(active) != 2 {
		t.Fatalf("Store.ListActive 期望 2，实际 %d", len(active))
	}
}
