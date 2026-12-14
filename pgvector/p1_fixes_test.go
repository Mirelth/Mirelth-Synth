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
