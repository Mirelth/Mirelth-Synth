package llm

import (
	"bytes"
	"encoding/hex"
	"net/http"
	"strings"
	"testing"
	"time"
)

// TestBedrockSigV4_DeriveSigningKey 使用 AWS 官方 SigV4 测试向量验证派生密钥的确定性。
func TestBedrockSigV4_DeriveSigningKey(t *testing.T) {
	// 来源：AWS Signature Version 4 Test Suite (iam / us-east-1 / 20150830)
	key := deriveSigV4SigningKey(
		"wJalrXUtnFEMI/K7MDENG+bPxRfiCYEXAMPLEKEY",
		"20150830",
		"us-east-1",
		"iam",
	)
	got := hex.EncodeToString(key)
	want := "c4afb1cc5771d871763a393e44b703571b55cc28424d1a5e86da6ed3c154a4b9"
	if got != want {
		t.Fatalf("派生密钥不匹配:\n got: %s\nwant: %s", got, want)
	}
}

// TestBedrockSigV4_DeterministicSigning 验证相同输入与时间戳下签名完全确定。
func TestBedrockSigV4_DeterministicSigning(t *testing.T) {
	fixedTime := time.Date(2026, 3, 15, 12, 30, 45, 0, time.UTC)
	body := []byte(`{"messages":[{"role":"user","content":[{"text":"hello"}]}]}`)

	signOnce := func(sessionToken string) (string, string, string) {
		req, err := http.NewRequest(http.MethodPost, "https://bedrock-runtime.us-east-1.amazonaws.com/model/anthropic.claude-3-5-sonnet-20241022-v2%3A0/converse", bytes.NewReader(body))
		if err != nil {
			t.Fatalf("NewRequest 失败: %v", err)
		}
		req.Header.Set("Content-Type", "application/json")

		err = signAWSV4(req, body, awsV4Credentials{
			AccessKeyID:     "AKIAIOSFODNN7EXAMPLE",
			SecretAccessKey: "wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY",
			SessionToken:    sessionToken,
		}, "us-east-1", "bedrock", fixedTime)
		if err != nil {
			t.Fatalf("signAWSV4 失败: %v", err)
		}
		return req.Header.Get("Authorization"), req.Header.Get("X-Amz-Date"), req.Header.Get("X-Amz-Content-Sha256")
	}

	auth1, date1, hash1 := signOnce("")
	auth2, date2, hash2 := signOnce("")

	if auth1 == "" || auth1 != auth2 {
		t.Fatalf("签名非确定性: auth1=%q auth2=%q", auth1, auth2)
	}
	if date1 != "20260315T123045Z" || date1 != date2 {
		t.Fatalf("X-Amz-Date 错误: %q", date1)
	}
	if hash1 == "" || hash1 != hash2 {
		t.Fatalf("X-Amz-Content-Sha256 错误: %q", hash1)
	}
	if !strings.HasPrefix(auth1, "AWS4-HMAC-SHA256 Credential=AKIAIOSFODNN7EXAMPLE/20260315/us-east-1/bedrock/aws4_request, SignedHeaders=") {
		t.Fatalf("Authorization 格式不符合 SigV4: %q", auth1)
	}
	if strings.Contains(auth1, "x-amz-security-token") {
		t.Fatalf("无 SessionToken 时不应签名 x-amz-security-token: %q", auth1)
	}

	// 携带 SessionToken 时，应签名 x-amz-security-token 且签名值不同
	authSTS, _, _ := signOnce("FwoGZXIvYXdzEBYaDTestSessionToken")
	if !strings.Contains(authSTS, "x-amz-security-token") {
		t.Fatalf("携带 SessionToken 时应包含 x-amz-security-token 于 SignedHeaders: %q", authSTS)
	}
	if authSTS == auth1 {
		t.Fatalf("携带 SessionToken 后签名应变化")
	}
}

// TestBedrockSigV4_CanonicalURIAndQuery 验证路径双重编码与查询参数排序。
func TestBedrockSigV4_CanonicalURIAndQuery(t *testing.T) {
	req, err := http.NewRequest(http.MethodGet, "https://example.amazonaws.com/model/anthropic.claude-v2%3A1/converse?b=2&a=1&a=0", nil)
	if err != nil {
		t.Fatalf("NewRequest 失败: %v", err)
	}
	canonURI := buildCanonicalURI(req.URL)
	if canonURI != "/model/anthropic.claude-v2%253A1/converse" {
		t.Fatalf("非 S3 服务的 CanonicalURI 应双重编码冒号: got=%q", canonURI)
	}
	canonQuery := buildCanonicalQuery(req.URL)
	if canonQuery != "a=0&a=1&b=2" {
		t.Fatalf("CanonicalQuery 排序错误: got=%q", canonQuery)
	}
}
