package pgvectorstore

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	agentpgvector "github.com/Mirelth/Mirelth-Synth/pgvector"
	"github.com/Mirelth/Mirelth-Synth/v9/synth/internal/memory"
)

const defaultTopK = 10

// PgVectorVectorStore 是基于 PostgreSQL + pgvector 的向量存储实现。
// 适用于生产环境，支持大规模向量数据（>1M 文档）。
type PgVectorVectorStore struct {
	store *agentpgvector.Store
	dim   int
}

// PgVectorConfig pgvector 后端配置
type PgVectorConfig struct {
	// ConnString PostgreSQL 连接字符串
	// 格式: postgres://user:pass@host:5432/dbname
	ConnString string
	// TableName 表名（默认 agent_vectors）
	TableName string
	// Dimensions 向量维度（默认 1536，适用于 OpenAI text-embedding-3-small）
	Dimensions int
	// Distance 距离度量（默认 cosine）
	Distance agentpgvector.DistanceType
}

// NewPgVectorVectorStore 创建 pgvector 向量存储实例
func NewPgVectorVectorStore(ctx context.Context, cfg PgVectorConfig) (*PgVectorVectorStore, error) {
	if cfg.ConnString == "" {
		return nil, fmt.Errorf("pgvector: conn string is required")
	}
	if cfg.Dimensions <= 0 {
		cfg.Dimensions = 1536
	}
	if cfg.Distance == "" {
		cfg.Distance = agentpgvector.CosineDistance
	}

	store, err := agentpgvector.New(ctx, agentpgvector.Config{
		ConnString: cfg.ConnString,
		TableName:  cfg.TableName,
		Dimensions: cfg.Dimensions,
		Distance:   cfg.Distance,
	})
	if err != nil {
		return nil, fmt.Errorf("pgvector: create store: %w", err)
	}

	return &PgVectorVectorStore{store: store, dim: cfg.Dimensions}, nil
}

// Insert 插入向量记录
func (p *PgVectorVectorStore) Insert(ctx context.Context, collection string, records []*memory.VectorRecord) error {
	if len(records) == 0 {
		return nil
	}
	for _, r := range records {
		metadata := metadataToStringMap(r.Metadata)
		if err := p.store.AddWithText(ctx, r.ID, r.Vector, "", metadata); err != nil {
			return fmt.Errorf("pgvector: insert %s: %w", r.ID, err)
		}
	}
	return nil
}

// Delete 删除向量记录
func (p *PgVectorVectorStore) Delete(ctx context.Context, collection string, ids []string) error {
	for _, id := range ids {
		if err := p.store.Delete(ctx, id); err != nil {
			return fmt.Errorf("pgvector: delete %s: %w", id, err)
		}
	}
	return nil
}

// Search 向量搜索
func (p *PgVectorVectorStore) Search(ctx context.Context, collection string, query []float32, opts memory.VectorSearchOptions) ([]*memory.VectorMatch, error) {
	if opts.TopK <= 0 {
		opts.TopK = defaultTopK
	}

	results, err := p.store.Search(ctx, query, opts.TopK, nil)
	if err != nil {
		return nil, fmt.Errorf("pgvector: search: %w", err)
	}

	matches := make([]*memory.VectorMatch, 0, len(results))
	for _, r := range results {
		if opts.Threshold > 0 && r.Score < opts.Threshold {
			continue
		}
		md := make(map[string]any, len(r.Metadata))
		for k, v := range r.Metadata {
			md[k] = v
		}
		matches = append(matches, &memory.VectorMatch{
			ID:       r.ID,
			Score:    r.Score,
			Metadata: md,
		})
	}
	return matches, nil
}

// CreateCollection 创建向量集合
func (p *PgVectorVectorStore) CreateCollection(ctx context.Context, name string, dim int) error {
	if dim > 0 && dim != p.storeDim() {
		return fmt.Errorf("pgvector: dimension mismatch, store uses %d, requested %d", p.storeDim(), dim)
	}
	return nil
}

// DropCollection 删除向量集合
func (p *PgVectorVectorStore) DropCollection(ctx context.Context, name string) error {
	return fmt.Errorf("pgvector: DropCollection not yet implemented for table=%s", name)
}

// Close 关闭底层连接池
func (p *PgVectorVectorStore) Close() {
	p.store.Close()
}

// Count 返回向量记录总数
func (p *PgVectorVectorStore) Count() (int64, error) {
	return p.store.Count(context.Background())
}

// HealthCheck 检查连接是否正常
func (p *PgVectorVectorStore) HealthCheck(ctx context.Context) error {
	return p.store.HealthCheck(ctx)
}

func (p *PgVectorVectorStore) storeDim() int {
	if s, ok := any(p.store).(interface{ Dimensions() int }); ok {
		if d := s.Dimensions(); d > 0 {
			return d
		}
	}
	return p.dim
}

func metadataToStringMap(m map[string]any) map[string]string {
	if len(m) == 0 {
		return nil
	}
	result := make(map[string]string, len(m))
	for k, v := range m {
		if s, ok := v.(string); ok {
			result[k] = s
		} else {
			data, err := json.Marshal(v)
			if err == nil {
				result[k] = string(data)
			} else {
				result[k] = fmt.Sprintf("%v", v)
			}
		}
	}
	return result
}

var _ memory.VectorStore = (*PgVectorVectorStore)(nil)
var _ = strings.TrimSpace
