package pgvector

import (
	"context"
	"strings"
	"testing"
)

func TestStore_ValidatesTableNameAndIndexDDL(t *testing.T) {
	if _, err := New(context.Background(), Config{
		ConnString: "postgres://localhost/db",
		TableName:  "vectors; DROP TABLE users;--",
	}); err == nil {
		t.Fatalf("expected SQL injection table name to be rejected")
	}

	s := &Store{table: "agent_vectors", dim: 128, distance: CosineDistance, indexType: HNSWIndex}
	if s.Dimensions() != 128 {
		t.Fatalf("Dimensions() = %d, want 128", s.Dimensions())
	}
	ddl := s.buildIndexSQL()
	if !strings.Contains(ddl, "USING hnsw (vector vector_cosine_ops)") {
		t.Fatalf("invalid pgvector HNSW DDL (missing vector column): %s", ddl)
	}

	s.indexType = IVFFlatIndex
	ddlIVF := s.buildIndexSQL()
	if !strings.Contains(ddlIVF, "USING ivfflat (vector vector_cosine_ops)") {
		t.Fatalf("invalid pgvector IVFFlat DDL (missing vector column): %s", ddlIVF)
	}

	meta := decodeMetadataJSON(`{"env":"prod","count":"3"}`)
	if meta["env"] != "prod" || meta["count"] != "3" {
		t.Fatalf("decodeMetadataJSON failed: %+v", meta)
	}
}

func TestStore_BatchInsertValidation(t *testing.T) {
	s := &Store{table: "agent_vectors", dim: 2, distance: CosineDistance}
	if err := s.BatchInsert(context.Background(), nil, nil, nil, nil); err != nil {
		t.Fatalf("empty BatchInsert should succeed, got %v", err)
	}
	if err := s.BatchInsert(context.Background(), []string{"a", "b"}, [][]float32{{1, 2}}, nil, nil); err == nil {
		t.Fatal("expected mismatch error for len(ids) != len(vectors)")
	}
}

func TestStore_BuildSearchSQLAndScore(t *testing.T) {
	s := &Store{table: "agent_vectors", dim: 3}
	sqlStr, args := s.buildSearchSQL("[1,2,3]", 0, map[string]string{"z": "last", "a": "first", "m": "mid"})
	if !strings.Contains(sqlStr, "vector <=> $1::vector") {
		t.Fatalf("default distance operator missing: %s", sqlStr)
	}
	if got := args[1]; got != 10 {
		t.Fatalf("topK clamp = %v, want 10", got)
	}
	idxA := strings.Index(sqlStr, "metadata->>$3 = $4")
	idxM := strings.Index(sqlStr, "metadata->>$5 = $6")
	idxZ := strings.Index(sqlStr, "metadata->>$7 = $8")
	if idxA < 0 || idxM < idxA || idxZ < idxM {
		t.Fatalf("filter predicates not sorted deterministically: %s", sqlStr)
	}
	if args[2] != "a" || args[4] != "m" || args[6] != "z" {
		t.Fatalf("filter args not sorted deterministically: %v", args)
	}

	if got := distanceToScore(0.25, CosineDistance); got != 0.75 {
		t.Fatalf("cosine score = %v, want 0.75", got)
	}
	if got := distanceToScore(-0.8, InnerProduct); got != 0.8 {
		t.Fatalf("inner product score = %v, want 0.8", got)
	}
	if got := distanceToScore(1.0, L2Distance); got != 0.5 {
		t.Fatalf("L2 score = %v, want 0.5", got)
	}
	if got := distanceToScore(-0.1, L2Distance); got != 1.0 {
		t.Fatalf("negative L2 score = %v, want 1.0", got)
	}
}
