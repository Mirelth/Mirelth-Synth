package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// ===== Streamable HTTP Transport TDD 测试 =====

// TestHTTPTransport_JSONResponse_FullLifecycle 验证 Streamable HTTP 的完整生命周期：
// initialize -> notifications/initialized -> tools/list -> tools/call -> resources -> prompts -> ping -> DELETE 关闭。
func TestHTTPTransport_JSONResponse_FullLifecycle(t *testing.T) {
	const wantSessionID = "sess-2025-abc123"
	var (
		mu             sync.Mutex
		methods        []string
		deleteCalled   atomic.Bool
		deleteSession  string
		gotAccepts     []string
		gotSessionHdrs []string
	)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodDelete {
			deleteCalled.Store(true)
			mu.Lock()
			deleteSession = r.Header.Get("Mcp-Session-Id")
			mu.Unlock()
			w.WriteHeader(http.StatusNoContent)
			return
		}

		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}

		mu.Lock()
		gotAccepts = append(gotAccepts, r.Header.Get("Accept"))
		gotSessionHdrs = append(gotSessionHdrs, r.Header.Get("Mcp-Session-Id"))
		mu.Unlock()

		body, err := io.ReadAll(r.Body)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}

		var raw map[string]any
		if err := json.Unmarshal(body, &raw); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}

		method, _ := raw["method"].(string)
		mu.Lock()
		methods = append(methods, method)
		mu.Unlock()

		// 通知请求（无 id）返回 202 Accepted
		if _, hasID := raw["id"]; !hasID {
			w.Header().Set("Mcp-Session-Id", wantSessionID)
			w.WriteHeader(http.StatusAccepted)
			return
		}

		idFloat, _ := raw["id"].(float64)
		id := int64(idFloat)

		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Mcp-Session-Id", wantSessionID)

		var result any
		switch method {
		case "initialize":
			result = map[string]any{
				"protocolVersion": "2025-03-26",
				"capabilities":    map[string]any{"tools": map[string]any{}},
				"serverInfo":      map[string]any{"name": "http-mock", "version": "2.0.0"},
			}
		case "tools/list":
			result = map[string]any{
				"tools": []map[string]any{
					{
						"name":        "echo",
						"description": "Echo input text",
						"inputSchema": map[string]any{"type": "object"},
					},
				},
			}
		case "tools/call":
			params, _ := raw["params"].(map[string]any)
			args, _ := params["arguments"].(map[string]any)
			msg, _ := args["text"].(string)
			result = map[string]any{
				"content": []map[string]any{
					{"type": "text", "text": "echo:" + msg},
				},
			}
		case "resources/list":
			result = map[string]any{
				"resources": []map[string]any{
					{"uri": "synth://docs/readme", "name": "readme", "mimeType": "text/plain"},
				},
			}
		case "resources/read":
			result = map[string]any{
				"contents": []map[string]any{
					{"uri": "synth://docs/readme", "mimeType": "text/plain", "text": "hello resource"},
				},
			}
		case "prompts/list":
			result = map[string]any{
				"prompts": []map[string]any{
					{"name": "summarize", "description": "Summarize text"},
				},
			}
		case "prompts/get":
			result = map[string]any{
				"messages": []map[string]any{
					{"role": "user", "content": map[string]any{"type": "text", "text": "prompt body"}},
				},
			}
		case "ping":
			result = map[string]any{}
		default:
			_ = json.NewEncoder(w).Encode(map[string]any{
				"jsonrpc": "2.0",
				"id":      id,
				"error":   map[string]any{"code": -32601, "message": "method not found"},
			})
			return
		}

		_ = json.NewEncoder(w).Encode(map[string]any{
			"jsonrpc": "2.0",
			"id":      id,
			"result":  result,
		})
	}))
	defer srv.Close()

	client, err := NewClient(Config{
		URL:     srv.URL,
		Timeout: 5 * time.Second,
	})
	if err != nil {
		t.Fatalf("NewClient(HTTP) 失败: %v", err)
	}

	ctx := context.Background()
	if err := client.Initialize(ctx); err != nil {
		t.Fatalf("Initialize 失败: %v", err)
	}

	if got := client.SessionID(); got != wantSessionID {
		t.Fatalf("SessionID() = %q, 期望 %q", got, wantSessionID)
	}
	if info := client.ServerInfo(); info.Name != "http-mock" {
		t.Fatalf("ServerInfo().Name = %q, 期望 %q", info.Name, "http-mock")
	}

	// 验证 Tool 调用
	callRes, err := client.CallTool(ctx, "echo", map[string]any{"text": "hi"})
	if err != nil {
		t.Fatalf("CallTool 失败: %v", err)
	}
	if len(callRes.Content) != 1 || callRes.Content[0].Text != "echo:hi" {
		t.Fatalf("CallTool 结果不符: %+v", callRes)
	}

	// 验证 Resources 发现与读取
	resources := client.Resources()
	if len(resources) != 1 || resources[0].URI != "synth://docs/readme" {
		t.Fatalf("Resources() 结果不符: %+v", resources)
	}
	resText, err := client.ReadResource(ctx, "synth://docs/readme")
	if err != nil || resText != "hello resource" {
		t.Fatalf("ReadResource = (%q, %v), 期望 (%q, nil)", resText, err, "hello resource")
	}

	// 验证 Prompts 发现与读取
	prompts := client.Prompts()
	if len(prompts) != 1 || prompts[0].Name != "summarize" {
		t.Fatalf("Prompts() 结果不符: %+v", prompts)
	}
	promptText, err := client.GetPrompt(ctx, "summarize", nil)
	if err != nil || promptText != "prompt body" {
		t.Fatalf("GetPrompt = (%q, %v), 期望 (%q, nil)", promptText, err, "prompt body")
	}

	// 验证 Ping
	if err := client.Ping(ctx); err != nil {
		t.Fatalf("Ping 失败: %v", err)
	}

	// 验证 Close 发送 DELETE 请求并携带 Mcp-Session-Id
	if err := client.Close(); err != nil {
		t.Fatalf("Close 失败: %v", err)
	}
	if !deleteCalled.Load() {
		t.Fatal("Close() 应发送 HTTP DELETE 关闭会话")
	}
	mu.Lock()
	defer mu.Unlock()
	if deleteSession != wantSessionID {
		t.Fatalf("DELETE Mcp-Session-Id = %q, 期望 %q", deleteSession, wantSessionID)
	}
	for i, acc := range gotAccepts {
		if !strings.Contains(acc, "application/json") || !strings.Contains(acc, "text/event-stream") {
			t.Errorf("请求 %d Accept=%q 缺少 application/json 或 text/event-stream", i, acc)
		}
	}
	// initialize 之后的请求必须携带 Mcp-Session-Id
	if len(gotSessionHdrs) < 2 || gotSessionHdrs[0] != "" || gotSessionHdrs[1] != wantSessionID {
		t.Errorf("Session ID 追踪异常: %v", gotSessionHdrs)
	}
}

// TestHTTPTransport_SSEResponse 验证 text/event-stream 响应解析（含前置通知事件、多行 data、>64KB 负载、event ID 追踪）。
func TestHTTPTransport_SSEResponse(t *testing.T) {
	largeText := strings.Repeat("x", 80*1024) // > 64KB，确保不触发 bufio.Scanner 限制
	var notifCount atomic.Int32

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var req jsonRPCRequest
		_ = json.Unmarshal(body, &req)

		w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
		w.Header().Set("Mcp-Session-Id", "sse-sess-1")
		w.WriteHeader(http.StatusOK)

		// 先发送一条 SSE 注释和服务端通知
		fmt.Fprint(w, ": keepalive\n\n")
		fmt.Fprint(w, "id: evt-1\nevent: message\ndata: {\"jsonrpc\":\"2.0\",\"method\":\"notifications/progress\",\"params\":{\"progress\":50}}\n\n")

		// 再发送多行 data 的 JSON-RPC 响应（按行缩进，模拟真实多行 SSE JSON）
		respPayload, _ := json.MarshalIndent(map[string]any{
			"jsonrpc": "2.0",
			"id":      req.ID,
			"result": map[string]any{
				"content": []map[string]any{
					{"type": "text", "text": largeText},
				},
			},
		}, "", "  ")
		fmt.Fprint(w, "id: evt-2\nevent: message\n")
		for _, line := range strings.Split(string(respPayload), "\n") {
			fmt.Fprintf(w, "data: %s\n", line)
		}
		fmt.Fprint(w, "\n")
	}))
	defer srv.Close()

	tr, err := NewHTTPTransport(HTTPTransportConfig{
		Endpoint: srv.URL,
		Timeout:  5 * time.Second,
		OnNotification: func(method string, params json.RawMessage) {
			if method == "notifications/progress" {
				notifCount.Add(1)
			}
		},
	})
	if err != nil {
		t.Fatalf("NewHTTPTransport 失败: %v", err)
	}
	defer tr.Close()

	client, err := NewClient(Config{Transport: tr})
	if err != nil {
		t.Fatalf("NewClient 失败: %v", err)
	}

	res, err := client.CallTool(context.Background(), "big", nil)
	if err != nil {
		t.Fatalf("SSE CallTool 失败: %v", err)
	}
	if len(res.Content) != 1 || res.Content[0].Text != largeText {
		t.Fatalf("SSE 返回文本长度 = %d, 期望 %d", len(res.Content[0].Text), len(largeText))
	}
	if notifCount.Load() != 1 {
		t.Fatalf("OnNotification 触发次数 = %d, 期望 1", notifCount.Load())
	}
	if tr.LastEventID() != "evt-2" {
		t.Fatalf("LastEventID() = %q, 期望 %q", tr.LastEventID(), "evt-2")
	}
}

// TestHTTPTransport_AuthHooks 验证 BearerToken、OAuth 2.1 TokenProvider 401 刷新重试与自定义请求头。
func TestHTTPTransport_AuthHooks(t *testing.T) {
	t.Run("static_bearer_and_custom_headers", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Authorization") != "Bearer static-secret" {
				http.Error(w, "unauthorized", http.StatusUnauthorized)
				return
			}
			if r.Header.Get("X-Tenant-ID") != "tenant-42" {
				http.Error(w, "missing tenant header", http.StatusForbidden)
				return
			}
			var req jsonRPCRequest
			_ = json.NewDecoder(r.Body).Decode(&req)
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"jsonrpc": "2.0",
				"id":      req.ID,
				"result":  map[string]any{},
			})
		}))
		defer srv.Close()

		tr, err := NewHTTPTransport(HTTPTransportConfig{
			Endpoint:    srv.URL,
			BearerToken: "static-secret",
			Headers:     map[string]string{"X-Tenant-ID": "tenant-42"},
		})
		if err != nil {
			t.Fatalf("NewHTTPTransport 失败: %v", err)
		}
		defer tr.Close()

		client, err := NewClient(Config{Transport: tr})
		if err != nil {
			t.Fatalf("NewClient 失败: %v", err)
		}
		if err := client.Ping(context.Background()); err != nil {
			t.Fatalf("Ping 失败: %v", err)
		}
	})

	t.Run("oauth2_token_refresh_on_401", func(t *testing.T) {
		var tokenCalls atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			auth := r.Header.Get("Authorization")
			if auth == "Bearer expired-token" {
				w.WriteHeader(http.StatusUnauthorized)
				_, _ = w.Write([]byte(`{"error":"token expired"}`))
				return
			}
			if auth != "Bearer fresh-oauth-token" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			var req jsonRPCRequest
			_ = json.NewDecoder(r.Body).Decode(&req)
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"jsonrpc": "2.0",
				"id":      req.ID,
				"result":  map[string]any{},
			})
		}))
		defer srv.Close()

		tr, err := NewHTTPTransport(HTTPTransportConfig{
			Endpoint: srv.URL,
			TokenProvider: func(ctx context.Context) (string, error) {
				if tokenCalls.Add(1) == 1 {
					return "expired-token", nil
				}
				return "fresh-oauth-token", nil
			},
		})
		if err != nil {
			t.Fatalf("NewHTTPTransport 失败: %v", err)
		}
		defer tr.Close()

		client, err := NewClient(Config{Transport: tr})
		if err != nil {
			t.Fatalf("NewClient 失败: %v", err)
		}
		if err := client.Ping(context.Background()); err != nil {
			t.Fatalf("OAuth 2.1 刷新后 Ping 应成功，实际错误: %v", err)
		}
		if tokenCalls.Load() != 2 {
			t.Fatalf("TokenProvider 调用次数 = %d, 期望 2", tokenCalls.Load())
		}
	})

	t.Run("token_provider_error", func(t *testing.T) {
		wantErr := errors.New("oauth refresh failed")
		tr, err := NewHTTPTransport(HTTPTransportConfig{
			Endpoint: "http://127.0.0.1:1",
			TokenProvider: func(ctx context.Context) (string, error) {
				return "", wantErr
			},
		})
		if err != nil {
			t.Fatalf("NewHTTPTransport 失败: %v", err)
		}
		defer tr.Close()

		_, err = tr.SendRequest(context.Background(), jsonRPCRequest{JSONRPC: "2.0", ID: 1, Method: "ping"})
		if !errors.Is(err, wantErr) {
			t.Fatalf("期望返回 %v, 实际 %v", wantErr, err)
		}
	})
}

// TestHTTPTransport_RetryAndTimeout 验证瞬态 503 重试、404 会话失效清理、405 DELETE 忽略以及请求超时。
func TestHTTPTransport_RetryAndTimeout(t *testing.T) {
	t.Run("retry_on_503", func(t *testing.T) {
		var attempts atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if attempts.Add(1) < 3 {
				http.Error(w, "service unavailable", http.StatusServiceUnavailable)
				return
			}
			var req jsonRPCRequest
			_ = json.NewDecoder(r.Body).Decode(&req)
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"jsonrpc": "2.0",
				"id":      req.ID,
				"result":  map[string]any{},
			})
		}))
		defer srv.Close()

		tr, err := NewHTTPTransport(HTTPTransportConfig{
			Endpoint:   srv.URL,
			MaxRetries: 3,
			RetryDelay: 10 * time.Millisecond,
		})
		if err != nil {
			t.Fatalf("NewHTTPTransport 失败: %v", err)
		}
		defer tr.Close()

		resp, err := tr.SendRequest(context.Background(), jsonRPCRequest{JSONRPC: "2.0", ID: 1, Method: "ping"})
		if err != nil || resp.Error != nil {
			t.Fatalf("重试后应成功: resp=%+v, err=%v", resp, err)
		}
		if attempts.Load() != 3 {
			t.Fatalf("尝试次数 = %d, 期望 3", attempts.Load())
		}
	})

	t.Run("session_expired_404_clears_session", func(t *testing.T) {
		var step atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodDelete {
				w.WriteHeader(http.StatusMethodNotAllowed) // 405 应被忽略
				return
			}
			if step.Add(1) == 1 {
				w.Header().Set("Content-Type", "application/json")
				w.Header().Set("Mcp-Session-Id", "old-sess")
				_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":1,"result":{}}`))
				return
			}
			w.WriteHeader(http.StatusNotFound)
		}))
		defer srv.Close()

		tr, err := NewHTTPTransport(HTTPTransportConfig{Endpoint: srv.URL})
		if err != nil {
			t.Fatalf("NewHTTPTransport 失败: %v", err)
		}
		if _, err := tr.SendRequest(context.Background(), jsonRPCRequest{JSONRPC: "2.0", ID: 1, Method: "ping"}); err != nil {
			t.Fatalf("首次请求失败: %v", err)
		}
		if tr.SessionID() != "old-sess" {
			t.Fatalf("SessionID() = %q, 期望 old-sess", tr.SessionID())
		}
		if _, err := tr.SendRequest(context.Background(), jsonRPCRequest{JSONRPC: "2.0", ID: 2, Method: "ping"}); err == nil {
			t.Fatal("404 应返回会话失效错误")
		}
		if tr.SessionID() != "" {
			t.Fatalf("404 后 SessionID 应被清空，实际 %q", tr.SessionID())
		}
		if err := tr.Close(); err != nil {
			t.Fatalf("DELETE 返回 405 时 Close() 不应报错，实际: %v", err)
		}
	})

	t.Run("request_timeout", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			select {
			case <-time.After(500 * time.Millisecond):
			case <-r.Context().Done():
			}
		}))
		defer srv.Close()

		tr, err := NewHTTPTransport(HTTPTransportConfig{
			Endpoint: srv.URL,
			Timeout:  50 * time.Millisecond,
		})
		if err != nil {
			t.Fatalf("NewHTTPTransport 失败: %v", err)
		}
		defer tr.Close()

		_, err = tr.SendRequest(context.Background(), jsonRPCRequest{JSONRPC: "2.0", ID: 1, Method: "ping"})
		if err == nil {
			t.Fatal("超时请求应返回错误")
		}
	})
}

// TestHTTPTransport_ConcurrencySafety 并发安全测试：多 goroutine 并发调用 CallTool 与 SessionID 读取。
func TestHTTPTransport_ConcurrencySafety(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodDelete {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		var req jsonRPCRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Mcp-Session-Id", "concurrent-sess")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"jsonrpc": "2.0",
			"id":      req.ID,
			"result": map[string]any{
				"content": []map[string]any{
					{"type": "text", "text": fmt.Sprintf("ok-%d", req.ID)},
				},
			},
		})
	}))
	defer srv.Close()

	client, err := NewClient(Config{URL: srv.URL, Timeout: 5 * time.Second})
	if err != nil {
		t.Fatalf("NewClient 失败: %v", err)
	}
	defer client.Close()

	const workers = 16
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			res, err := client.CallTool(context.Background(), "work", nil)
			if err != nil {
				errs <- err
				return
			}
			if len(res.Content) == 0 {
				errs <- errors.New("empty content")
				return
			}
			_ = client.SessionID()
		}()
	}
	wg.Wait()
	close(errs)

	for err := range errs {
		t.Fatalf("并发请求失败: %v", err)
	}
}
