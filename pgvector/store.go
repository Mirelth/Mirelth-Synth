// Package pgvector 实现 PostgreSQL + pgvector 向量存储。
package pgvector

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// 距离度量类型
type DistanceType string

const (
	CosineDistance DistanceType = "cosine"
	L2Distance     DistanceType = "l2"
	InnerProduct   DistanceType = "inner_product"
)

// 索引类型
type IndexType string

const (
	HNSWIndex    IndexType = "hnsw"
	IVFFlatIndex IndexType = "ivfflat"
)

// Config 配置
type Config struct {
	ConnString     string        // postgres://user:pass@host:5432/dbname
	TableName      string        // 表名（默认 agent_vectors）
	Dimensions     int           // 向量维度
	Distance       DistanceType  // 距离度量
	IndexType      IndexType     // 索引类型
	MaxConnections int           // 连接池大小（默认 5）
	Timeout        time.Duration // 超时（默认 30s）
}

// VectorEntry 向量条目
type VectorEntry struct {
	ID       string
	Vector   []float32
	Text     string
	Metadata map[string]string
}

// SearchResult 搜索结果
type SearchResult struct {
	ID       string
	Distance float32
	Text     string
	Metadata map[string]string
	Score    float32
}

// Store 是 pgvector 存储实例
type Store struct {
	db        *pgxpool.Pool
	table     string
	dim       int
	distance  DistanceType
	indexType IndexType
	timeout   time.Duration
}

var validTableIdentRe = regexp.MustCompile(`^[a-zA-Z_][a-zA-Z0-9_]*$`)

// New 创建 pgvector 存储
func New(ctx context.Context, cfg Config) (*Store, error) {
	if cfg.TableName == "" {
		cfg.TableName = "agent_vectors"
	}
	if !validTableIdentRe.MatchString(cfg.TableName) {
		return nil, fmt.Errorf("invalid table name %q: must match ^[a-zA-Z_][a-zA-Z0-9_]*$", cfg.TableName)
	}
	if cfg.Dimensions <= 0 {
		cfg.Dimensions = 16
	}
	if cfg.Distance == "" {
		cfg.Distance = CosineDistance
	}
	if cfg.IndexType == "" {
		cfg.IndexType = HNSWIndex
	}
	if cfg.MaxConnections <= 0 {
		cfg.MaxConnections = 5
	}
	if cfg.Timeout <= 0 {
		cfg.Timeout = 30 * time.Second
	}

	poolConfig, err := pgxpool.ParseConfig(cfg.ConnString)
	if err != nil {
		return nil, fmt.Errorf("parse config: %w", err)
	}
	poolConfig.MaxConns = int32(cfg.MaxConnections)

	db, err := pgxpool.NewWithConfig(ctx, poolConfig)
	if err != nil {
		return nil, fmt.Errorf("connect: %w", err)
	}

	store := &Store{
		db:        db,
		table:     cfg.TableName,
		dim:       cfg.Dimensions,
		distance:  cfg.Distance,
		indexType: cfg.IndexType,
		timeout:   cfg.Timeout,
	}

	if err := store.initSchema(ctx); err != nil {
		db.Close()
		return nil, fmt.Errorf("init schema: %w", err)
	}

	return store, nil
}

// initSchema 初始化数据库 schema
func (s *Store) initSchema(ctx context.Context) error {
	if _, hasDeadline := ctx.Deadline(); !hasDeadline && s.timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, s.timeout)
		defer cancel()
	}
	// 启用 pgvector 扩展
	if _, err := s.db.Exec(ctx, "CREATE EXTENSION IF NOT EXISTS vector;"); err != nil {
		return fmt.Errorf("create extension: %w", err)
	}

	// 创建向量表
	query := fmt.Sprintf(`
		CREATE TABLE IF NOT EXISTS %s (
			id TEXT PRIMARY KEY,
			text TEXT NOT NULL DEFAULT '',
			vector vector(%d) NOT NULL,
			metadata JSONB DEFAULT '{}',
			created_at TIMESTAMPTZ DEFAULT now()
		);
	`, s.table, s.dim)

	if _, err := s.db.Exec(ctx, query); err != nil {
		return fmt.Errorf("create table: %w", err)
	}

	// 创建索引
	if err := s.createIndex(ctx); err != nil {
		return fmt.Errorf("create index: %w", err)
	}

	return nil
}

// Dimensions 返回配置的向量维度。
func (s *Store) Dimensions() int {
	return s.dim
}

// buildIndexSQL 构造向量索引 DDL（补充 vector 列名）。
func (s *Store) buildIndexSQL() string {
	indexName := fmt.Sprintf("idx_%s_vector", s.table)

	var op string
	switch s.distance {
	case CosineDistance:
		op = vectorOpCosine()
	case L2Distance:
		op = vectorOpL2()
	case InnerProduct:
		op = vectorOpIP()
	default:
		op = vectorOpCosine()
	}

	switch s.indexType {
	case IVFFlatIndex:
		return fmt.Sprintf(
			"CREATE INDEX IF NOT EXISTS %s ON %s USING ivfflat (vector %s) WITH (lists = 100)",
			indexName, s.table, op,
		)
	case HNSWIndex:
		fallthrough
	default:
		return fmt.Sprintf(
			"CREATE INDEX IF NOT EXISTS %s ON %s USING hnsw (vector %s)",
			indexName, s.table, op,
		)
	}
}

// createIndex 创建向量索引
func (s *Store) createIndex(ctx context.Context) error {
	_, err := s.db.Exec(ctx, s.buildIndexSQL())
	return err
}

// vectorOpCosine 返回余弦距离操作符
func vectorOpCosine() string { return "vector_cosine_ops" }

// vectorOpL2 返回 L2 距离操作符
func vectorOpL2() string { return "vector_l2_ops" }

// vectorOpIP 返回内积操作符
func vectorOpIP() string { return "vector_ip_ops" }

// Add 添加向量
func (s *Store) Add(ctx context.Context, id string, vector []float32, metadata map[string]string) error {
	return s.AddWithText(ctx, id, vector, "", metadata)
}

// AddWithText 添加向量（含文本字段）
func (s *Store) AddWithText(ctx context.Context, id string, vector []float32, text string, metadata map[string]string) error {
	if len(vector) != s.dim {
		return fmt.Errorf("dimension mismatch: expected %d, got %d", s.dim, len(vector))
	}

	vecStr := float32SliceToVectorString(vector)

	metaJSON := encodeMetadataJSON(metadata)

	query := fmt.Sprintf(
		"INSERT INTO %s (id, text, vector, metadata) VALUES ($1, $2, $3::vector, $4::jsonb) ON CONFLICT (id) DO UPDATE SET text = EXCLUDED.text, vector = EXCLUDED.vector, metadata = EXCLUDED.metadata",
		s.table,
	)

	_, err := s.db.Exec(ctx, query, id, text, vecStr, metaJSON)
	return err
}

// BatchInsert 批量插入向量记录
func (s *Store) BatchInsert(ctx context.Context, ids []string, vectors [][]float32, texts []string, metadatas []map[string]string) error {
	if len(ids) == 0 && len(vectors) == 0 {
		return nil
	}
	if len(ids) != len(vectors) {
		return fmt.Errorf("ids/vectors length mismatch: got %d ids and %d vectors", len(ids), len(vectors))
	}
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)

	query := fmt.Sprintf(
		"INSERT INTO %s (id, text, vector, metadata) VALUES ($1, $2, $3::vector, $4::jsonb) ON CONFLICT (id) DO UPDATE SET text = EXCLUDED.text, vector = EXCLUDED.vector, metadata = EXCLUDED.metadata",
		s.table,
	)

	for i := range ids {
		if len(vectors[i]) != s.dim {
			return fmt.Errorf("dimension mismatch at index %d: expected %d, got %d", i, s.dim, len(vectors[i]))
		}
		vecStr := float32SliceToVectorString(vectors[i])
		metaJSON := "{}"
		if metadatas != nil && i < len(metadatas) && len(metadatas[i]) > 0 {
			metaJSON = encodeMetadataJSON(metadatas[i])
		}
		text := ""
		if texts != nil && i < len(texts) {
			text = texts[i]
		}
		if _, err := tx.Exec(ctx, query, ids[i], text, vecStr, metaJSON); err != nil {
			return err
		}
	}

	return tx.Commit(ctx)
}

// Get 获取向量
func (s *Store) Get(ctx context.Context, id string) (*VectorEntry, error) {
	query := fmt.Sprintf("SELECT id, text, vector, metadata FROM %s WHERE id = $1", s.table)
	row := s.db.QueryRow(ctx, query, id)

	var entry VectorEntry
	var vecStr string
	var metaJSON string
	if err := row.Scan(&entry.ID, &entry.Text, &vecStr, &metaJSON); err != nil {
		if err == pgx.ErrNoRows {
			return nil, fmt.Errorf("vector %s not found", id)
		}
		return nil, err
	}

	vec, err := float32SliceToFloat32(vecStr)
	if err != nil {
		return nil, err
	}
	entry.Vector = vec

	entry.Metadata = decodeMetadataJSON(metaJSON)
	return &entry, nil
}

// Search KNN 搜索
func (s *Store) Search(ctx context.Context, query []float32, topK int, filters map[string]string) ([]SearchResult, error) {
	if len(query) != s.dim {
		return nil, fmt.Errorf("dimension mismatch: expected %d, got %d", s.dim, len(query))
	}

	vecStr := float32SliceToVectorString(query)
	sqlQuery, args := s.buildSearchSQL(vecStr, topK, filters)

	rows, err := s.db.Query(ctx, sqlQuery, args...)
	if err != nil {
		return nil, fmt.Errorf("query: %w", err)
	}
	defer rows.Close()

	var results []SearchResult
	for rows.Next() {
		var r SearchResult
		var metaJSON string
		if err := rows.Scan(&r.ID, &r.Text, &r.Distance, &metaJSON); err != nil {
			return nil, err
		}
		r.Metadata = decodeMetadataJSON(metaJSON)
		r.Score = distanceToScore(r.Distance, s.distance)
		results = append(results, r)
	}
	return results, rows.Err()
}

// buildSearchSQL 构造确定性 KNN 查询 SQL 与参数（过滤键排序、topK 兜底、默认度量保护）。
func (s *Store) buildSearchSQL(vecStr string, topK int, filters map[string]string) (string, []any) {
	if topK <= 0 {
		topK = 10
	}

	whereClause := ""
	args := []any{vecStr, topK}
	argIdx := 3

	if len(filters) > 0 {
		keys := make([]string, 0, len(filters))
		for k := range filters {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		conds := make([]string, 0, len(keys))
		for _, k := range keys {
			conds = append(conds, fmt.Sprintf("metadata->>$%d = $%d", argIdx, argIdx+1))
			args = append(args, k, filters[k])
			argIdx += 2
		}
		whereClause = "WHERE " + strings.Join(conds, " AND ")
	}

	var distanceOp string
	switch s.distance {
	case L2Distance:
		distanceOp = "<->"
	case InnerProduct:
		distanceOp = "<#>"
	case CosineDistance:
		fallthrough
	default:
		distanceOp = "<=>"
	}

	sqlQuery := fmt.Sprintf(`
		SELECT id, text, vector %s $1::vector AS distance, metadata
		FROM %s
		%s
		ORDER BY distance
		LIMIT $2
	`, distanceOp, s.table, whereClause)
	return sqlQuery, args
}

// distanceToScore 将 pgvector 距离换算为越大越相关的相似度分数。
func distanceToScore(distance float32, metric DistanceType) float32 {
	switch metric {
	case InnerProduct:
		// pgvector 的 <#> 返回负内积，取反还原内积相似度。
		return -distance
	case L2Distance:
		if distance < 0 {
			return 1.0
		}
		return 1.0 / (1.0 + distance)
	case CosineDistance:
		fallthrough
	default:
		return 1.0 - distance
	}
}

func encodeMetadataJSON(m map[string]string) string {
	if len(m) == 0 {
		return "{}"
	}
	b, err := json.Marshal(m)
	if err != nil {
		return "{}"
	}
	return string(b)
}

func decodeMetadataJSON(raw string) map[string]string {
	if raw == "" || raw == "{}" {
		return map[string]string{}
	}
	var out map[string]string
	if err := json.Unmarshal([]byte(raw), &out); err == nil && out != nil {
		return out
	}
	return map[string]string{"raw": raw}
}

// Delete 删除向量
func (s *Store) Delete(ctx context.Context, id string) error {
	query := fmt.Sprintf("DELETE FROM %s WHERE id = $1", s.table)
	_, err := s.db.Exec(ctx, query, id)
	return err
}

// Close 关闭连接池
func (s *Store) Close() {
	s.db.Close()
}

// float32SliceToFloat32 转换
func float32SliceToFloat32(s string) ([]float32, error) {
	// pgvector 返回格式: [0.1,0.2,0.3]
	s = strings.TrimPrefix(s, "[")
	s = strings.TrimSuffix(s, "]")
	if s == "" {
		return []float32{}, nil
	}
	parts := strings.Split(s, ",")
	result := make([]float32, 0, len(parts))
	for _, p := range parts {
		var v float32
		if _, err := fmt.Sscanf(strings.TrimSpace(p), "%f", &v); err != nil {
			return nil, fmt.Errorf("parse float %q: %w", p, err)
		}
		result = append(result, v)
	}
	return result, nil
}

// float32SliceToVectorString 将 []float32 转为 pgvector 文本格式
func float32SliceToVectorString(v []float32) string {
	parts := make([]string, len(v))
	for i, f := range v {
		parts[i] = fmt.Sprintf("%g", f)
	}
	return "[" + strings.Join(parts, ",") + "]"
}

// Ensure interface
// Count 返回向量记录总数
func (s *Store) Count(ctx context.Context) (int64, error) {
	query := fmt.Sprintf("SELECT COUNT(*) FROM %s", s.table)
	var count int64
	err := s.db.QueryRow(ctx, query).Scan(&count)
	return count, err
}

// HealthCheck 检查连接是否正常
func (s *Store) HealthCheck(ctx context.Context) error {
	timeout := s.timeout
	if timeout <= 0 || timeout > 5*time.Second {
		timeout = 5 * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	return s.db.Ping(ctx)
}

// Ensure interface
var _ = (*Store)(nil)
var _ = sql.ErrNoRows
