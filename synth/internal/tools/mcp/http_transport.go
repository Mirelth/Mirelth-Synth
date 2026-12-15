package mcp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

const (
	// streamableHTTPProtocolVersion Streamable HTTP 默认声明的 MCP 协议版本（2025-03-26 起引入 Streamable HTTP）
	streamableHTTPProtocolVersion = "2025-03-26"

	// headerMCPSessionID MCP Streamable HTTP 会话 ID 请求/响应头
	headerMCPSessionID = "Mcp-Session-Id"

	// headerMCPProtocolVersion MCP 协议版本请求头
	headerMCPProtocolVersion = "MCP-Protocol-Version"

	// defaultRetryDelay 瞬态错误默认重试间隔
	defaultRetryDelay = 100 * time.Millisecond

	// maxHTTPErrorBodyBytes 错误响应体最大读取字节数，避免内存放大
	maxHTTPErrorBodyBytes = 4096
)

// Transport 定义 MCP 客户端底层传输层接口（支持 stdio、Streamable HTTP 等传输方式）。
type Transport interface {
	// SendRequest 发送 JSON-RPC 请求并等待响应
	SendRequest(ctx context.Context, req jsonRPCRequest) (*jsonRPCResponse, error)
	// SendNotification 发送 JSON-RPC 通知（无需业务响应）
	SendNotification(ctx context.Context, notif jsonRPCNotification) error
	// Close 关闭传输连接并释放资源
	Close() error
}

// TokenProvider 动态获取认证令牌的回调函数（例如 OAuth 2.1 访问令牌刷新）。
// 返回非空 token 时，客户端会自动附加 `Authorization: Bearer <token>` 请求头。
type TokenProvider func(ctx context.Context) (string, error)

// StaticTokenProvider 返回固定 Bearer Token 的 TokenProvider 辅助构造器。
func StaticTokenProvider(token string) TokenProvider {
	return func(context.Context) (string, error) {
		return token, nil
	}
}

// HTTPTransportConfig MCP 2025/2026 Streamable HTTP 传输层配置。
type HTTPTransportConfig struct {
	Endpoint        string                                         // MCP HTTP 端点 URL（必填，http/https）
	Timeout         time.Duration                                  // 单次请求超时，0 使用默认值（30s）
	HTTPClient      *http.Client                                   // 可选自定义 HTTP 客户端
	BearerToken     string                                         // 静态 Bearer Token（与 TokenProvider 二选一，后者优先）
	TokenProvider   TokenProvider                                  // 动态令牌回调（支持 OAuth 2.1 刷新）
	Headers         map[string]string                              // 自定义请求头（如 X-API-Key、X-Tenant-ID）
	ProtocolVersion string                                         // 协议版本头，默认 2025-03-26
	MaxRetries      int                                            // 瞬态网络/5xx 错误最大重试次数（默认 0 不重试）
	RetryDelay      time.Duration                                  // 重试间隔，0 使用默认值（100ms）
	OnNotification  func(method string, params json.RawMessage)    // 可选：SSE 流中服务端推送通知回调
}

// HTTPTransport 实现 MCP 2025/2026 Streamable HTTP 传输层（基于 Go 标准库 net/http）。
// 支持 HTTP POST JSON-RPC、Accept: application/json, text/event-stream、
// Mcp-Session-Id 会话追踪、SSE 流式响应解析、DELETE 会话关闭与 401 令牌刷新重试。
type HTTPTransport struct {
	endpoint        string
	httpClient      *http.Client
	timeout         time.Duration
	tokenProvider   TokenProvider
	headers         map[string]string
	protocolVersion string
	maxRetries      int
	retryDelay      time.Duration
	onNotification  func(method string, params json.RawMessage)

	mu          sync.RWMutex
	sessionID   string
	lastEventID string
	closed      bool
}

// NewHTTPTransport 创建并校验 Streamable HTTP 传输层实例。
func NewHTTPTransport(cfg HTTPTransportConfig) (*HTTPTransport, error) {
	endpoint := strings.TrimSpace(cfg.Endpoint)
	if endpoint == "" {
		return nil, fmt.Errorf("HTTP transport config error: Endpoint must not be empty")
	}
	parsed, err := url.Parse(endpoint)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
		return nil, fmt.Errorf("HTTP transport config error: invalid Endpoint %q", cfg.Endpoint)
	}

	timeout := cfg.Timeout
	if timeout <= 0 {
		timeout = defaultTimeout
	}

	httpClient := cfg.HTTPClient
	if httpClient == nil {
		httpClient = &http.Client{Timeout: timeout}
	}

	tokenProvider := cfg.TokenProvider
	if tokenProvider == nil && cfg.BearerToken != "" {
		tokenProvider = StaticTokenProvider(cfg.BearerToken)
	}

	headers := make(map[string]string, len(cfg.Headers))
	for k, v := range cfg.Headers {
		headers[k] = v
	}

	protoVersion := strings.TrimSpace(cfg.ProtocolVersion)
	if protoVersion == "" {
		protoVersion = streamableHTTPProtocolVersion
	}

	retryDelay := cfg.RetryDelay
	if retryDelay <= 0 {
		retryDelay = defaultRetryDelay
	}

	maxRetries := cfg.MaxRetries
	if maxRetries < 0 {
		maxRetries = 0
	}

	return &HTTPTransport{
		endpoint:        endpoint,
		httpClient:      httpClient,
		timeout:         timeout,
		tokenProvider:   tokenProvider,
		headers:         headers,
		protocolVersion: protoVersion,
		maxRetries:      maxRetries,
		retryDelay:      retryDelay,
		onNotification:  cfg.OnNotification,
	}, nil
}

// SessionID 返回当前追踪到的 Mcp-Session-Id（线程安全）。
func (t *HTTPTransport) SessionID() string {
	t.mu.RLock()
	defer t.mu.RUnlock()
	return t.sessionID
}

// LastEventID 返回最近一次收到的 SSE 事件 ID（线程安全）。
func (t *HTTPTransport) LastEventID() string {
	t.mu.RLock()
	defer t.mu.RUnlock()
	return t.lastEventID
}

// SendRequest 发送 JSON-RPC 请求并解析 application/json 或 text/event-stream 响应。
func (t *HTTPTransport) SendRequest(ctx context.Context, req jsonRPCRequest) (*jsonRPCResponse, error) {
	if t.isClosed() {
		return nil, errors.New("HTTP transport is closed")
	}

	payload, err := json.Marshal(req)
	if err != nil {
		return nil, fmt.Errorf("failed to serialize request: %w", err)
	}

	resp, err := t.doPostWithRetry(ctx, payload, &req.ID)
	if err != nil {
		return nil, err
	}
	if resp == nil {
		return nil, fmt.Errorf("empty JSON-RPC response for method %q", req.Method)
	}
	return resp, nil
}

// SendNotification 发送 JSON-RPC 通知（期望 202 Accepted / 200 OK / 204 No Content）。
func (t *HTTPTransport) SendNotification(ctx context.Context, notif jsonRPCNotification) error {
	if t.isClosed() {
		return errors.New("HTTP transport is closed")
	}

	payload, err := json.Marshal(notif)
	if err != nil {
		return fmt.Errorf("failed to serialize notification: %w", err)
	}

	_, err = t.doPostWithRetry(ctx, payload, nil)
	return err
}

// Close 发送 HTTP DELETE 通知服务端销毁会话（若存在 Mcp-Session-Id），并标记传输关闭。
// 幂等操作：重复调用安全；服务端返回 405 Method Not Allowed 时按规范忽略。
func (t *HTTPTransport) Close() error {
	t.mu.Lock()
	if t.closed {
		t.mu.Unlock()
		return nil
	}
	t.closed = true
	sid := t.sessionID
	t.mu.Unlock()

	if sid == "" {
		return nil
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodDelete, t.endpoint, nil)
	if err != nil {
		return nil
	}
	if err := t.applyHeaders(ctx, httpReq, sid); err != nil {
		return nil
	}

	httpResp, err := t.httpClient.Do(httpReq)
	if err != nil {
		return nil
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(httpResp.Body, maxHTTPErrorBodyBytes))
	_ = httpResp.Body.Close()
	// 405 表示服务端不支持客户端主动 DELETE 会话，按 MCP 规范忽略
	return nil
}

func (t *HTTPTransport) isClosed() bool {
	t.mu.RLock()
	defer t.mu.RUnlock()
	return t.closed
}

// doPostWithRetry 执行带瞬态错误重试与 401 令牌刷新重试的 HTTP POST 请求。
func (t *HTTPTransport) doPostWithRetry(ctx context.Context, payload []byte, expectedID *int64) (*jsonRPCResponse, error) {
	reqCtx, cancel := t.withRequestTimeout(ctx)
	defer cancel()

	var lastErr error
	authRefreshed := false

	for attempt := 0; attempt <= t.maxRetries; attempt++ {
		if err := reqCtx.Err(); err != nil {
			return nil, err
		}

		rpcResp, statusCode, usedToken, retryable, err := t.doPostOnce(reqCtx, payload, expectedID)
		if err == nil {
			return rpcResp, nil
		}
		lastErr = err

		// 401 且配置了 TokenProvider 时，尝试刷新一次令牌并立即重试
		if statusCode == http.StatusUnauthorized && !authRefreshed && t.tokenProvider != nil {
			authRefreshed = true
			newToken, tokErr := t.tokenProvider(reqCtx)
			if tokErr != nil {
				return nil, fmt.Errorf("token refresh failed after 401: %w", tokErr)
			}
			if newToken != "" && newToken != usedToken {
				rpcResp, _, _, _, err2 := t.doPostOnceWithToken(reqCtx, payload, expectedID, newToken)
				if err2 == nil {
					return rpcResp, nil
				}
				return nil, err2
			}
			return nil, err
		}

		if !retryable || attempt == t.maxRetries {
			return nil, err
		}

		timer := time.NewTimer(t.retryDelay)
		select {
		case <-reqCtx.Done():
			timer.Stop()
			return nil, reqCtx.Err()
		case <-timer.C:
		}
	}
	return nil, lastErr
}

func (t *HTTPTransport) withRequestTimeout(ctx context.Context) (context.Context, context.CancelFunc) {
	if _, hasDeadline := ctx.Deadline(); hasDeadline {
		return ctx, func() {}
	}
	return context.WithTimeout(ctx, t.timeout)
}

func (t *HTTPTransport) doPostOnce(ctx context.Context, payload []byte, expectedID *int64) (*jsonRPCResponse, int, string, bool, error) {
	var token string
	if t.tokenProvider != nil {
		var err error
		token, err = t.tokenProvider(ctx)
		if err != nil {
			return nil, 0, "", false, fmt.Errorf("token provider failed: %w", err)
		}
	}
	return t.doPostOnceWithToken(ctx, payload, expectedID, token)
}

func (t *HTTPTransport) doPostOnceWithToken(ctx context.Context, payload []byte, expectedID *int64, token string) (*jsonRPCResponse, int, string, bool, error) {
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, t.endpoint, bytes.NewReader(payload))
	if err != nil {
		return nil, 0, token, false, fmt.Errorf("failed to create HTTP request: %w", err)
	}

	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Accept", "application/json, text/event-stream")
	httpReq.Header.Set(headerMCPProtocolVersion, t.protocolVersion)

	for k, v := range t.headers {
		httpReq.Header.Set(k, v)
	}
	if token != "" {
		httpReq.Header.Set("Authorization", "Bearer "+token)
	}
	if sid := t.SessionID(); sid != "" {
		httpReq.Header.Set(headerMCPSessionID, sid)
	}

	httpResp, err := t.httpClient.Do(httpReq)
	if err != nil {
		// 网络错误（非主动取消）允许按 maxRetries 重试
		retryable := ctx.Err() == nil
		return nil, 0, token, retryable, fmt.Errorf("HTTP POST failed: %w", err)
	}
	defer httpResp.Body.Close()

	// 追踪服务端返回的 Mcp-Session-Id
	if newSID := strings.TrimSpace(httpResp.Header.Get(headerMCPSessionID)); newSID != "" {
		t.mu.Lock()
		t.sessionID = newSID
		t.mu.Unlock()
	}

	// 404 表示会话已过期或被服务端销毁，清理本地 sessionID
	if httpResp.StatusCode == http.StatusNotFound {
		t.mu.Lock()
		t.sessionID = ""
		t.mu.Unlock()
		return nil, http.StatusNotFound, token, false, fmt.Errorf("MCP HTTP session expired or not found (404)")
	}

	if httpResp.StatusCode == http.StatusUnauthorized || httpResp.StatusCode == http.StatusForbidden {
		errBody, _ := io.ReadAll(io.LimitReader(httpResp.Body, maxHTTPErrorBodyBytes))
		return nil, httpResp.StatusCode, token, false, fmt.Errorf("MCP HTTP auth failed (%d): %s", httpResp.StatusCode, strings.TrimSpace(string(errBody)))
	}

	if httpResp.StatusCode == http.StatusBadGateway || httpResp.StatusCode == http.StatusServiceUnavailable || httpResp.StatusCode == http.StatusGatewayTimeout {
		errBody, _ := io.ReadAll(io.LimitReader(httpResp.Body, maxHTTPErrorBodyBytes))
		return nil, httpResp.StatusCode, token, true, fmt.Errorf("MCP HTTP transient error (%d): %s", httpResp.StatusCode, strings.TrimSpace(string(errBody)))
	}

	if httpResp.StatusCode < 200 || httpResp.StatusCode >= 300 {
		errBody, _ := io.ReadAll(io.LimitReader(httpResp.Body, maxHTTPErrorBodyBytes))
		return nil, httpResp.StatusCode, token, false, fmt.Errorf("MCP HTTP error (%d): %s", httpResp.StatusCode, strings.TrimSpace(string(errBody)))
	}

	// 通知类请求（expectedID == nil）在 202/204/200 时直接成功返回
	if expectedID == nil {
		_, _ = io.Copy(io.Discard, io.LimitReader(httpResp.Body, maxHTTPErrorBodyBytes))
		return nil, httpResp.StatusCode, token, false, nil
	}

	// 202/204 无响应体却期望 JSON-RPC 响应时视为异常
	if httpResp.StatusCode == http.StatusAccepted || httpResp.StatusCode == http.StatusNoContent {
		return nil, httpResp.StatusCode, token, false, fmt.Errorf("unexpected status %d with empty body for JSON-RPC request", httpResp.StatusCode)
	}

	mediaType, _, _ := mime.ParseMediaType(httpResp.Header.Get("Content-Type"))
	switch mediaType {
	case "text/event-stream":
		rpcResp, err := t.parseSSEResponse(httpResp.Body, *expectedID)
		if err != nil {
			return nil, httpResp.StatusCode, token, false, err
		}
		return rpcResp, httpResp.StatusCode, token, false, nil
	case "application/json", "":
		var rpcResp jsonRPCResponse
		if err := json.NewDecoder(httpResp.Body).Decode(&rpcResp); err != nil {
			return nil, httpResp.StatusCode, token, false, fmt.Errorf("failed to decode JSON-RPC response: %w", err)
		}
		return &rpcResp, httpResp.StatusCode, token, false, nil
	default:
		errBody, _ := io.ReadAll(io.LimitReader(httpResp.Body, maxHTTPErrorBodyBytes))
		return nil, httpResp.StatusCode, token, false, fmt.Errorf("unsupported Content-Type %q: %s", mediaType, strings.TrimSpace(string(errBody)))
	}
}

func (t *HTTPTransport) applyHeaders(ctx context.Context, req *http.Request, sid string) error {
	for k, v := range t.headers {
		req.Header.Set(k, v)
	}
	if t.tokenProvider != nil {
		token, err := t.tokenProvider(ctx)
		if err != nil {
			return err
		}
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
	}
	if sid != "" {
		req.Header.Set(headerMCPSessionID, sid)
	}
	req.Header.Set(headerMCPProtocolVersion, t.protocolVersion)
	return nil
}

// parseSSEResponse 解析 text/event-stream 响应流，提取匹配 expectedID 的 JSON-RPC 响应。
// 使用 readStdioLineLimited 避免 bufio.Scanner 64KB 单行上限，支持 >64KB 响应与服务端推送通知。
func (t *HTTPTransport) parseSSEResponse(r io.Reader, expectedID int64) (*jsonRPCResponse, error) {
	br := bufio.NewReader(r)
	var (
		eventType string
		dataLines []string
	)

	dispatch := func() (*jsonRPCResponse, bool, error) {
		if len(dataLines) == 0 {
			eventType = ""
			return nil, false, nil
		}
		payload := strings.Join(dataLines, "\n")
		dataLines = nil
		evt := eventType
		eventType = ""

		if evt != "" && evt != "message" {
			return nil, false, nil
		}

		// 先探测是否为服务端通知（含 method 且无 id）
		var probe struct {
			ID     *int64          `json:"id"`
			Method string          `json:"method"`
			Params json.RawMessage `json:"params"`
		}
		if err := json.Unmarshal([]byte(payload), &probe); err != nil {
			return nil, false, fmt.Errorf("failed to parse SSE JSON-RPC payload: %w", err)
		}
		if probe.ID == nil && probe.Method != "" {
			if t.onNotification != nil {
				t.onNotification(probe.Method, probe.Params)
			}
			return nil, false, nil
		}

		var resp jsonRPCResponse
		if err := json.Unmarshal([]byte(payload), &resp); err != nil {
			return nil, false, fmt.Errorf("failed to decode SSE JSON-RPC response: %w", err)
		}
		if resp.ID == expectedID {
			return &resp, true, nil
		}
		return nil, false, nil
	}

	for {
		rawLine, err := readStdioLineLimited(br, maxStdioLineBytes)
		if err != nil && !errors.Is(err, io.EOF) {
			return nil, fmt.Errorf("failed to read SSE stream: %w", err)
		}

		line := strings.TrimRight(string(rawLine), "\r\n")
		if line == "" {
			if resp, done, derr := dispatch(); derr != nil {
				return nil, derr
			} else if done {
				return resp, nil
			}
			if errors.Is(err, io.EOF) {
				break
			}
			continue
		}

		if strings.HasPrefix(line, ":") {
			// SSE 注释行，忽略
		} else if field, val, ok := strings.Cut(line, ":"); ok {
			val = strings.TrimPrefix(val, " ")
			switch field {
			case "event":
				eventType = val
			case "data":
				dataLines = append(dataLines, val)
			case "id":
				t.mu.Lock()
				t.lastEventID = val
				t.mu.Unlock()
			}
		}

		if errors.Is(err, io.EOF) {
			if resp, done, derr := dispatch(); derr != nil {
				return nil, derr
			} else if done {
				return resp, nil
			}
			break
		}
	}

	return nil, fmt.Errorf("SSE stream ended before receiving response for request id %d", expectedID)
}
