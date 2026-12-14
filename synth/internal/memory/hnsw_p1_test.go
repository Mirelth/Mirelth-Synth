package memory

import (
	"context"
	"testing"
)

func TestHNSWIndex_TombstonesAndDimensionSafety(t *testing.T) {
	ctx := context.Background()
	idx := NewHNSWIndex(HNSWConfig{Dimensions: 3, MaxConnections: 8, EfConstruction: 32, EfSearch: 16})

	// 插入 4 个向量，删除最近的 2 个，仍应能检索到剩余 2 个（满足 k=2）
	idx.Insert(ctx, "v1", []float32{1, 0, 0}, nil)
	idx.Insert(ctx, "v2", []float32{0.99, 0.1, 0}, nil)
	idx.Insert(ctx, "v3", []float32{0.9, 0.2, 0}, nil)
	idx.Insert(ctx, "v4", []float32{0.8, 0.3, 0}, nil)
	idx.Delete("v1")
	idx.Delete("v2")

	res := idx.Search(ctx, []float32{1, 0, 0}, 2)
	if len(res) != 2 {
		t.Fatalf("Search(k=2) with tombstones returned %d results, want 2: %+v", len(res), res)
	}

	// 异维插入与搜索不应 panic
	idx.Insert(ctx, "bad", []float32{1, 0}, nil)
	if idx.Len() != 4 {
		t.Fatalf("expected dimension-mismatched Insert to be ignored, Len()=%d", idx.Len())
	}
	if badRes := idx.Search(ctx, []float32{1, 0}, 2); badRes != nil {
		t.Fatalf("expected dimension-mismatched Search to return nil, got %+v", badRes)
	}
	// 直接调用 hnswCosineDistance 也不应越界 panic
	_ = hnswCosineDistance([]float32{1, 2, 3}, []float32{1, 2})
}
