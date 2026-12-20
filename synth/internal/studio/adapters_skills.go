// adapters_skills.go — SkillsStore 到 studio.SkillService 的真实适配器。
package studio

import (
	"context"

	"github.com/Mirelth/Mirelth-Synth/v9/synth/internal/agent/skills"
)

// SkillServiceAdapter 将 skills.Store 适配为 studio.SkillService。
type SkillServiceAdapter struct {
	store *skills.Store
}

// NewSkillServiceAdapter 创建技能库适配器。
func NewSkillServiceAdapter(store *skills.Store) *SkillServiceAdapter {
	return &SkillServiceAdapter{store: store}
}

// List 返回技能库中的全部技能条目。
func (a *SkillServiceAdapter) List(_ context.Context) ([]SkillEntry, error) {
	if a.store == nil {
		return []SkillEntry{}, nil
	}
	list := a.store.List()
	out := make([]SkillEntry, 0, len(list))
	for _, s := range list {
		out = append(out, SkillEntry{
			ID:          s.ID,
			Name:        s.Name,
			Description: s.Description,
			Version:     s.Version.String(),
			Status:      string(s.Status),
			Tags:        s.Tags,
		})
	}
	return out, nil
}
