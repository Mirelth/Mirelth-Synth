// {{.ProjectName}} — Agent with RAG template
// 展示如何在 Agent 上启用知识库检索 (RAG)，让 Agent 在回答前
// 自动查询相关文档并注入上下文。
//
// 前置条件：
//
//	set SYNTH_LLM_API_KEY=sk-xxx
//	准备 ./knowledge/*.txt 知识库文件
//
// 跑法：
//
//	cd {{.ProjectName}}
//	go mod tidy
//	go run .
package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"path/filepath"

	core "github.com/Mirelth/Mirelth-Synth/v9/synth/pkg/core"
)

func main() {
	cfg := core.ConfigFromEnv("")
	if cfg.APIKey == "" {
		log.Fatal("set SYNTH_LLM_API_KEY env var")
	}
	provider, err := core.NewOpenAIProvider(cfg)
	if err != nil {
		log.Fatalf("create provider failed: %v", err)
	}

	// 加载本地知识库
	knowledgeDir := "./knowledge"
	docs, err := loadKnowledge(knowledgeDir)
	if err != nil {
		log.Fatalf("load knowledge base failed: %v", err)
	}
	fmt.Printf("Loaded %d knowledge documents\n", len(docs))

	// 构造 RAG 配置
	ragConfig := core.RAGConfig{
		Provider: newSimpleRAG(docs),
		Mode:     core.RAGModeAuto, // 每一轮都检索
		TopK:     3,
		MinScore: 0.3,
	}

	agt, err := core.NewAgent("{{.ProjectName}}", "你是一个基于知识库回答问题的助手", provider,
		core.WithMaxTurns(10),
		core.WithRAG(ragConfig),
	)
	if err != nil {
		log.Fatalf("create agent failed: %v", err)
	}

	// 用户提问
	question := "知识库里有什么内容?"
	fmt.Printf("\nQuestion: %s\n", question)

	resp, err := agt.Run(context.Background(), core.UserMessage(question))
	if err != nil {
		log.Fatalf("call failed: %v", err)
	}
	fmt.Printf("Reply: %s\n", resp.Content)
}

func loadKnowledge(dir string) ([]string, error) {
	var docs []string
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	for _, entry := range entries {
		if entry.IsDir() || filepath.Ext(entry.Name()) != ".txt" {
			continue
		}
		data, err := os.ReadFile(filepath.Join(dir, entry.Name()))
		if err != nil {
			return nil, err
		}
		docs = append(docs, string(data))
	}
	return docs, nil
}

// simpleRAG 是极简 RAG provider 演示；生产环境可替换为向量检索。
type simpleRAG struct {
	docs []string
}

func newSimpleRAG(docs []string) *simpleRAG {
	return &simpleRAG{docs: docs}
}

func (r *simpleRAG) Search(_ context.Context, _ string, topK int) ([]*core.RAGDocument, error) {
	var results []*core.RAGDocument
	for i, doc := range r.docs {
		results = append(results, &core.RAGDocument{
			ID:      fmt.Sprintf("doc-%d", i),
			Content: doc,
			Score:   1.0,
		})
		if len(results) >= topK {
			break
		}
	}
	return results, nil
}
