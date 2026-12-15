package eval

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"sort"
	"time"
)

// Baseline 保存一次评测通过的基线快照，用于后续版本回归检测。
type Baseline struct {
	SetName   string          `json:"set_name"`
	PassRate  float64         `json:"pass_rate"`
	CasePass  map[string]bool `json:"case_pass"`
	UpdatedAt time.Time       `json:"updated_at"`
}

// RegressionReport 描述当前报告相对历史基线的回归情况。
type RegressionReport struct {
	Regressed      bool     `json:"regressed"`
	PassRateDelta  float64  `json:"pass_rate_delta"`
	RegressedCases []string `json:"regressed_cases,omitempty"`
	Summary        string   `json:"summary"`
}

// BuildBaseline 从评测报告构建基线快照。
func BuildBaseline(r *Report) *Baseline {
	if r == nil {
		return nil
	}
	casePass := make(map[string]bool, len(r.Cases))
	for _, c := range r.Cases {
		casePass[c.ID] = c.Passed
	}
	return &Baseline{
		SetName:   r.SetName,
		PassRate:  r.PassRate,
		CasePass:  casePass,
		UpdatedAt: time.Now().UTC(),
	}
}

// SaveBaseline 将基线保存为 JSON 文件。
func SaveBaseline(path string, b *Baseline) error {
	if b == nil {
		return errors.New("eval: baseline 不能为空")
	}
	data, err := json.MarshalIndent(b, "", "  ")
	if err != nil {
		return fmt.Errorf("eval: 序列化 baseline 失败: %w", err)
	}
	return os.WriteFile(path, data, 0o600)
}

// LoadBaseline 从 JSON 文件读取基线。
func LoadBaseline(path string) (*Baseline, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("eval: 读取 baseline %s 失败: %w", path, err)
	}
	var b Baseline
	if err := json.Unmarshal(data, &b); err != nil {
		return nil, fmt.Errorf("eval: 解析 baseline JSON 失败: %w", err)
	}
	if b.CasePass == nil {
		b.CasePass = make(map[string]bool)
	}
	return &b, nil
}

// CompareBaseline 对比当前报告与基线：
// 1. 若有原先通过的用例本次失败，计入 RegressedCases 并判定回归；
// 2. 若通过率下降超过 maxDrop，同样判定回归。
func CompareBaseline(r *Report, b *Baseline, maxDrop float64) *RegressionReport {
	if r == nil || b == nil {
		return &RegressionReport{Summary: "缺少报告或基线，跳过比对"}
	}
	delta := r.PassRate - b.PassRate
	var regressedCases []string
	for _, c := range r.Cases {
		if wasPass, ok := b.CasePass[c.ID]; ok && wasPass && !c.Passed {
			regressedCases = append(regressedCases, c.ID)
		}
	}
	sort.Strings(regressedCases)

	regressed := len(regressedCases) > 0 || (b.PassRate-r.PassRate) > maxDrop+1e-9
	summary := fmt.Sprintf("pass_rate %.1f%% (baseline %.1f%%, delta %+.1f%%), regressed_cases=%d",
		r.PassRate*100, b.PassRate*100, delta*100, len(regressedCases))
	return &RegressionReport{
		Regressed:      regressed,
		PassRateDelta:  delta,
		RegressedCases: regressedCases,
		Summary:        summary,
	}
}
