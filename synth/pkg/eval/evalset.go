// Package eval 提供面向应用开发者的 Agent 回归评测与基准门控能力。
//
// Stability: Experimental — P0 新增用户态评测子包，零重依赖（仅依赖标准库与 internal/agent/core）。
package eval

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"time"
)

// EvalSet 定义一组可重复执行的回归评测用例。
type EvalSet struct {
	// Name 评测集名称
	Name string `json:"name"`
	// Description 评测集描述
	Description string `json:"description,omitempty"`
	// Version 评测集版本
	Version string `json:"version,omitempty"`
	// MinPassRate 最低通过率阈值（0..1）；为 0 时不额外强制百分比门槛
	MinPassRate float64 `json:"min_pass_rate,omitempty"`
	// Cases 用例列表
	Cases []EvalCase `json:"cases"`
}

// EvalCase 定义单条评测用例及其确定性断言条件。
type EvalCase struct {
	// ID 用例唯一标识
	ID string `json:"id"`
	// Name 可读名称（可选，默认回退到 ID）
	Name string `json:"name,omitempty"`
	// Input 发送给 Agent 的用户输入
	Input string `json:"input"`
	// ExpectedContains 输出必须包含的子串（全部命中才通过）
	ExpectedContains []string `json:"expected_contains,omitempty"`
	// ExpectedNotContains 输出禁止包含的子串（命中任一即失败）
	ExpectedNotContains []string `json:"expected_not_contains,omitempty"`
	// ExpectedRegex 输出必须匹配的正则表达式列表（全部命中才通过）
	ExpectedRegex []string `json:"expected_regex,omitempty"`
	// ExpectedTools 期望调用的工具名列表
	ExpectedTools []string `json:"expected_tools,omitempty"`
	// OrderedTools 为 true 时要求 ExpectedTools 按有序子序列出现；否则仅校验集合覆盖
	OrderedTools bool `json:"ordered_tools,omitempty"`
	// Tags 分类标签
	Tags []string `json:"tags,omitempty"`
	// Timeout 单条用例超时（JSON 中可写纳秒或通过代码设置；0 表示使用 Runner 默认超时）
	Timeout time.Duration `json:"timeout,omitempty"`
	// Metadata 扩展元数据
	Metadata map[string]string `json:"metadata,omitempty"`
}

// Validate 校验 EvalSet 基本合法性。
func (s *EvalSet) Validate() error {
	if s == nil {
		return errors.New("eval: EvalSet 不能为空")
	}
	if len(s.Cases) == 0 {
		return errors.New("eval: EvalSet.Cases 不能为空")
	}
	if s.MinPassRate < 0 || s.MinPassRate > 1 {
		return fmt.Errorf("eval: MinPassRate 必须在 [0, 1] 范围内，当前为 %v", s.MinPassRate)
	}
	seen := make(map[string]struct{}, len(s.Cases))
	for i, tc := range s.Cases {
		if tc.ID == "" {
			return fmt.Errorf("eval: 第 %d 条用例缺少 ID", i)
		}
		if _, ok := seen[tc.ID]; ok {
			return fmt.Errorf("eval: 用例 ID %q 重复", tc.ID)
		}
		seen[tc.ID] = struct{}{}
	}
	return nil
}

// ParseEvalSetJSON 从 JSON 字节解析并校验 EvalSet。
func ParseEvalSetJSON(data []byte) (*EvalSet, error) {
	var set EvalSet
	if err := json.Unmarshal(data, &set); err != nil {
		return nil, fmt.Errorf("eval: 解析 EvalSet JSON 失败: %w", err)
	}
	if err := set.Validate(); err != nil {
		return nil, err
	}
	return &set, nil
}

// LoadEvalSet 从本地文件路径加载 EvalSet JSON。
func LoadEvalSet(path string) (*EvalSet, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("eval: 读取 %s 失败: %w", path, err)
	}
	return ParseEvalSetJSON(data)
}

// LoadEvalSetFS 从 fs.FS（支持 embed.FS / os.DirFS）加载 EvalSet JSON。
func LoadEvalSetFS(fsys fs.FS, path string) (*EvalSet, error) {
	if fsys == nil {
		return nil, errors.New("eval: fsys 不能为空")
	}
	data, err := fs.ReadFile(fsys, path)
	if err != nil {
		return nil, fmt.Errorf("eval: 从 FS 读取 %s 失败: %w", path, err)
	}
	return ParseEvalSetJSON(data)
}
