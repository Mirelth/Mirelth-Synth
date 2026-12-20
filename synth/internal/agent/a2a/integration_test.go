package a2a

import (
	"encoding/json"
	"testing"
)

func TestIntegration_MultiAgentDiscovery(t *testing.T) {
	disc := NewLocalDiscovery()

	agent1Card := NewAgentCard("analyst", "DataAnalyst")
	agent1Card.Description = "数据分析Agent"
	agent1Card.Capabilities.OutputModes = []string{"text", "application/pdf"}

	agent2Card := NewAgentCard("writer", "ReportWriter")
	agent2Card.Description = "报告撰写Agent"
	agent2Card.Capabilities.OutputModes = []string{"text", "application/docx"}

	_ = disc.Register(agent1Card)
	_ = disc.Register(agent2Card)

	agents := disc.List()
	if len(agents) != 2 {
		t.Fatalf("应有 2 个 Agent, got %d", len(agents))
	}

	analyst, err := disc.Resolve("analyst")
	if err != nil {
		t.Fatalf("Resolve analyst 失败: %v", err)
	}
	if analyst.Card.Name != "DataAnalyst" {
		t.Errorf("analyst Name 不匹配: got %s", analyst.Card.Name)
	}

	writer, err := disc.Resolve("writer")
	if err != nil {
		t.Fatalf("Resolve writer 失败: %v", err)
	}
	if writer.Card.Name != "ReportWriter" {
		t.Errorf("writer Name 不匹配: got %s", writer.Card.Name)
	}
}

func TestIntegration_MessageBridgeEndToEnd(t *testing.T) {
	bridge := NewMessageBridge()

	userMsg := &A2AMessage{
		Role: "user",
		Parts: []Part{
			NewTextPart("请分析以下数据"),
			NewDataPart(json.RawMessage(`{"dataset":"sales_2026"}`)),
		},
	}

	text := bridge.ExtractText(userMsg)
	if text != "请分析以下数据" {
		t.Errorf("提取文本不匹配: got %q", text)
	}

	dataParts := bridge.FilterPartsByType(userMsg, "data")
	if len(dataParts) != 1 {
		t.Errorf("应有 1 个 data Part, got %d", len(dataParts))
	}

	statusMsg := bridge.TaskToStatusMessage(&Task{
		ID:     "bridge-001",
		State:  TaskCompleted,
		Status: &TaskStatus{State: TaskCompleted, ErrorMessage: "分析完成"},
	})
	statusText := bridge.ExtractText(statusMsg)
	if statusText != "completed: 分析完成" {
		t.Errorf("状态消息不匹配: got %q", statusText)
	}
}
