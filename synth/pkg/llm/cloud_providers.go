package llm

import "github.com/Mirelth/Mirelth-Synth/v8/synth/internal/llm"

// ===== 云厂商托管 LLM Provider（AWS Bedrock / Google Vertex AI） =====

type (
	// BedrockConfig 是 AWS Bedrock Converse API 的配置。
	BedrockConfig = llm.BedrockConfig
	// BedrockProvider 实现基于 AWS Bedrock Converse / ConverseStream API 的纯标准库 Provider。
	BedrockProvider = llm.BedrockProvider

	// TokenProvider 动态获取 GCP OAuth2 Bearer Token 的回调函数。
	TokenProvider = llm.TokenProvider
	// VertexConfig 是 Google Vertex AI Gemini API 的配置。
	VertexConfig = llm.VertexConfig
	// VertexProvider 实现基于 Google Vertex AI Gemini REST API 的纯标准库 Provider。
	VertexProvider = llm.VertexProvider
)

var (
	// NewBedrockProvider 创建 AWS Bedrock Provider 实例。
	NewBedrockProvider = llm.NewBedrockProvider
	// NewVertexProvider 创建 Google Vertex AI Provider 实例。
	NewVertexProvider = llm.NewVertexProvider

	// ErrBedrockModelRequired 表示 Bedrock 配置缺少 ModelID。
	ErrBedrockModelRequired = llm.ErrBedrockModelRequired
	// ErrBedrockCredentialsRequired 表示 Bedrock 配置缺少 AWS 凭证。
	ErrBedrockCredentialsRequired = llm.ErrBedrockCredentialsRequired
	// ErrVertexProjectRequired 表示 Vertex AI 配置缺少 ProjectID。
	ErrVertexProjectRequired = llm.ErrVertexProjectRequired
	// ErrVertexCredentialsRequired 表示 Vertex AI 配置缺少 AccessToken 或 TokenProvider。
	ErrVertexCredentialsRequired = llm.ErrVertexCredentialsRequired
)
