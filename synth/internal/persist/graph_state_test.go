package persist

import (
	"context"
	"encoding/json"
	"testing"
	"time"
)

// v8.x StateGraph 持久化 HITL：GraphState 字段必须可透传、可落盘、向后兼容。
func TestAgentStateGraphStateJSONRoundtrip(t *testing.T) {
	state := &AgentState{
		AgentID:    "run-1#000002",
		SessionID:  "run-1",
		Status:     "interrupted",
		GraphState: json.RawMessage(`{"version":1,"frontier":["deploy"]}`),
		SavedAt:    time.Now().Truncate(time.Second),
	}

	raw, err := state.Marshal()
	if err != nil {
		t.Fatalf("Marshal() error = %v", err)
	}
	restored, err := UnmarshalAgentState(raw)
	if err != nil {
		t.Fatalf("UnmarshalAgentState() error = %v", err)
	}
	if string(restored.GraphState) != string(state.GraphState) {
		t.Fatalf("GraphState = %s, want %s", restored.GraphState, state.GraphState)
	}
}

func TestSQLiteCheckpointStoreGraphStateRoundtrip(t *testing.T) {
	store, err := InMemoryCheckpointStore()
	if err != nil {
		t.Fatalf("InMemoryCheckpointStore: %v", err)
	}
	defer store.Close()

	ctx := context.Background()
	withGraph := &AgentState{
		AgentID:    "run-graph#000000",
		SessionID:  "run-graph",
		Status:     "running",
		GraphState: json.RawMessage(`{"version":1,"seq":0}`),
		SavedAt:    time.Now().Truncate(time.Second),
	}
	if err := store.Save(ctx, withGraph); err != nil {
		t.Fatalf("Save() error = %v", err)
	}
	loaded, err := store.Load(ctx, withGraph.AgentID)
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if string(loaded.GraphState) != string(withGraph.GraphState) {
		t.Fatalf("Load GraphState = %s, want %s", loaded.GraphState, withGraph.GraphState)
	}

	// 无 GraphState 的普通 Agent 检查点不得出现空 JSON 块或 ""。
	plain := &AgentState{
		AgentID: "agent-plain", SessionID: "session-plain", Status: "running",
		SavedAt: time.Now().Truncate(time.Second),
	}
	if err := store.Save(ctx, plain); err != nil {
		t.Fatalf("Save(plain) error = %v", err)
	}
	loaded, err = store.Load(ctx, plain.AgentID)
	if err != nil {
		t.Fatalf("Load(plain) error = %v", err)
	}
	if loaded.GraphState != nil {
		t.Fatalf("GraphState = %q, want nil", loaded.GraphState)
	}

	// List 也必须携带 GraphState。
	if err := store.Save(ctx, &AgentState{
		AgentID:    "run-graph#000001",
		SessionID:  "run-graph",
		Status:     "completed",
		GraphState: json.RawMessage(`{"version":1,"seq":1}`),
		SavedAt:    time.Now().Truncate(time.Second),
	}); err != nil {
		t.Fatalf("Save(second) error = %v", err)
	}
	list, err := store.List(ctx, "run-graph")
	if err != nil {
		t.Fatalf("List() error = %v", err)
	}
	if len(list) != 2 {
		t.Fatalf("len(list) = %d, want 2", len(list))
	}
	for _, s := range list {
		if len(s.GraphState) == 0 || !json.Valid(s.GraphState) {
			t.Fatalf("List GraphState = %q, want valid JSON", s.GraphState)
		}
	}
}

// 旧库迁移：历史行 graph_state 列为空串时 GraphState 保持 nil。
func TestSQLiteCheckpointStoreLegacyRowHasNilGraphState(t *testing.T) {
	store, err := InMemoryCheckpointStore()
	if err != nil {
		t.Fatalf("InMemoryCheckpointStore: %v", err)
	}
	defer store.Close()

	_, err = store.db.ExecContext(context.Background(), `
		INSERT INTO checkpoints (agent_id, session_id, status, messages, turn_count, metrics, plan, world_state, graph_state, saved_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		"legacy-agent", "legacy-session", "running", "[]", 0, "{}", "", "", "",
		time.Now().Format(time.RFC3339),
	)
	if err != nil {
		t.Fatalf("insert legacy row: %v", err)
	}

	loaded, err := store.Load(context.Background(), "legacy-agent")
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if loaded.GraphState != nil {
		t.Fatalf("GraphState = %q, want nil", loaded.GraphState)
	}

	// 旧行仍可被正常更新并带上 GraphState。
	loaded.GraphState = json.RawMessage(`{"version":1}`)
	if err := store.Save(context.Background(), loaded); err != nil {
		t.Fatalf("Save(legacy) error = %v", err)
	}
	again, err := store.Load(context.Background(), "legacy-agent")
	if err != nil {
		t.Fatalf("Load() again error = %v", err)
	}
	if string(again.GraphState) != `{"version":1}` {
		t.Fatalf("GraphState = %s", again.GraphState)
	}
}
