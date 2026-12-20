// Package gateway implements a Go WASM edge gateway for Cloudflare Workers / Vercel Edge.
//
// Design goals:
//   - Edge entry: intercept Agent requests,就近缓存和负载均衡
//   - KV session affinity: route same Session to same backend Pod
//   - Zero dependencies: Go stdlib only, compiles to WASI P1
//
// Build:
//
//	GOOS=wasip1 GOARCH=wasm go build -o gateway.wasm .
//
// Environment:
//
//	GATEWAY_UPSTREAM     = http://agent-backend:8080  (default)
//	GATEWAY_KV_NAMESPACE = sessionAffinity             (Workers KV binding)
package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"
)

const defaultMaxBodyBytes int64 = 10 << 20 // 10 MiB

// backend tracks the liveness and stats of a backend Pod.
type backend struct {
	URL                 string        `json:"url"`
	Healthy             bool          `json:"healthy"`
	LastChecked         time.Time     `json:"last_checked"`
	SuccessCount        int64         `json:"success_count"`
	FailureCount        int64         `json:"failure_count"`
	consecutiveFailures int
	ResponseTime        time.Duration `json:"response_time_ms"`
}

// newBackend 创建一个健康的后端
func newBackend(rawURL string) *backend {
	return &backend{
		URL:         rawURL,
		Healthy:     true,
		LastChecked: time.Now(),
	}
}

// MarkSuccess 标记一次成功请求（须在 Handler.mu 写锁下调用）。
func (b *backend) MarkSuccess(rt time.Duration) {
	b.SuccessCount++
	b.consecutiveFailures = 0
	b.Healthy = true
	b.ResponseTime = rt
	b.LastChecked = time.Now()
}

// MarkFailure 标记一次失败（须在 Handler.mu 写锁下调用）。
func (b *backend) MarkFailure(maxFailures int) {
	if maxFailures <= 0 {
		maxFailures = 3
	}
	b.FailureCount++
	b.consecutiveFailures++
	b.LastChecked = time.Now()
	if b.consecutiveFailures >= maxFailures {
		b.Healthy = false
	}
}

// Handler 是边缘网关的请求处理器
type Handler struct {
	mu       sync.RWMutex
	backends map[string]*backend // keyed by URL // 活跃后端列表
	fetcher  Fetcher
	kv       KV
	client   *http.Client
	upstream string
	timeout  time.Duration

	maxBodyBytes int64

	// circuit breaker settings
	maxFailuresBeforeTripping int           // 连续失败多少次标记为不健康（默认 3）
	circuitResetTimeout       time.Duration // 不健康后等待多久允许半开重试（默认 30s）
}

// Route 定义路由规则
type Route struct {
	Path   string
	Method string
	Action string
}

// Fetcher 发起上游请求
type Fetcher interface {
	Fetch(ctx context.Context, url string, opts FetchOptions) (*http.Response, error)
}

// FetchOptions 请求选项
type FetchOptions struct {
	Method  string
	Headers map[string]string
	Body    []byte
}

// KV 是边缘 KV 存储接口（Cloudflare Workers KV / Deno KV）
type KV interface {
	Get(ctx context.Context, key string) (string, error)
	Put(ctx context.Context, key, value string, ttl time.Duration) error
	Delete(ctx context.Context, key string) error
}

// MemoryKV 是内存 KV 实现（本地测试用）
type MemoryKV struct {
	mu    sync.RWMutex
	store map[string]kvEntry
}

type kvEntry struct {
	value     string
	expiresAt time.Time
}

// NewMemoryKV 创建内存 KV
func NewMemoryKV() *MemoryKV {
	return &MemoryKV{
		store: make(map[string]kvEntry),
	}
}

func (m *MemoryKV) Get(_ context.Context, key string) (string, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	e, ok := m.store[key]
	if !ok {
		return "", fmt.Errorf("not found")
	}
	if !e.expiresAt.IsZero() && time.Now().After(e.expiresAt) {
		return "", fmt.Errorf("expired")
	}
	return e.value, nil
}

func (m *MemoryKV) Put(_ context.Context, key, value string, ttl time.Duration) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	var exp time.Time
	if ttl > 0 {
		exp = time.Now().Add(ttl)
	}
	m.store[key] = kvEntry{value: value, expiresAt: exp}
	return nil
}

func (m *MemoryKV) Delete(_ context.Context, key string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.store, key)
	return nil
}

// NewHandler 创建网关处理器
func NewHandler(upstream string, kv KV, fetcher Fetcher) *Handler {
	timeout := 30 * time.Second
	h := &Handler{
		upstream:                  upstream,
		kv:                        kv,
		fetcher:                   fetcher,
		client:                    &http.Client{Timeout: timeout},
		timeout:                   timeout,
		maxBodyBytes:              defaultMaxBodyBytes,
		maxFailuresBeforeTripping: 3,
		circuitResetTimeout:       30 * time.Second,
		backends:                  make(map[string]*backend),
	}
	h.addBackend(upstream)
	return h
}

// AddBackend 并发安全地注册一个新的上游后端地址。
func (h *Handler) AddBackend(rawURL string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.addBackend(rawURL)
}

// addBackend 添加后端（须持锁；已存在则忽略）
func (h *Handler) addBackend(rawURL string) {
	if _, exists := h.backends[rawURL]; exists {
		return
	}
	h.backends[rawURL] = newBackend(rawURL)
}

func (h *Handler) isAvailableLocked(b *backend, now time.Time) bool {
	if b.Healthy {
		return true
	}
	return h.circuitResetTimeout > 0 && now.Sub(b.LastChecked) >= h.circuitResetTimeout
}

func (h *Handler) recordSuccess(backendURL string, rt time.Duration) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if b, ok := h.backends[backendURL]; ok {
		b.MarkSuccess(rt)
	}
}

func (h *Handler) recordFailure(backendURL string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if b, ok := h.backends[backendURL]; ok {
		b.MarkFailure(h.maxFailuresBeforeTripping)
	}
}

// GetHealthyBackends 返回健康或已满足半开恢复窗口的后端列表
func (h *Handler) GetHealthyBackends() []*backend {
	h.mu.RLock()
	defer h.mu.RUnlock()

	now := time.Now()
	keys := make([]string, 0, len(h.backends))
	for k := range h.backends {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	out := make([]*backend, 0, len(keys))
	for _, k := range keys {
		b := h.backends[k]
		if h.isAvailableLocked(b, now) {
			out = append(out, &backend{
				URL:          b.URL,
				Healthy:      b.Healthy,
				LastChecked:  b.LastChecked,
				SuccessCount: b.SuccessCount,
				FailureCount: b.FailureCount,
				ResponseTime: b.ResponseTime,
			})
		}
	}
	return out
}

func buildUpstreamURL(base string, reqURL *url.URL) string {
	target := strings.TrimRight(base, "/") + reqURL.Path
	if reqURL.RawQuery != "" {
		target += "?" + reqURL.RawQuery
	}
	return target
}

// ServeHTTP 实现 http.Handler 接口
func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), h.timeout)
	defer cancel()

	// 统一只读取一次请求体并施加大小上限，避免 affinity 失败回退时丢失请求体。
	var body []byte
	if r.Body != nil {
		limit := h.maxBodyBytes
		if limit <= 0 {
			limit = defaultMaxBodyBytes
		}
		var err error
		body, err = io.ReadAll(io.LimitReader(r.Body, limit+1))
		if err != nil {
			h.writeError(w, fmt.Errorf("read body: %w", err))
			return
		}
		if int64(len(body)) > limit {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusRequestEntityTooLarge)
			_ = json.NewEncoder(w).Encode(map[string]string{
				"error":   "request_too_large",
				"message": fmt.Sprintf("request body exceeds %d bytes", limit),
			})
			return
		}
	}

	sessionID := extractSessionID(r)
	affinityUsed := false
	failedAffinity := ""

	if sessionID != "" && h.kv != nil {
		backendURL, err := h.kv.Get(ctx, "affinity:"+sessionID)
		if err == nil && backendURL != "" {
			targetURL := buildUpstreamURL(backendURL, r.URL)
			start := time.Now()
			if err := h.forward(ctx, w, r, targetURL, body); err == nil {
				h.recordSuccess(backendURL, time.Since(start))
				affinityUsed = true
			} else {
				h.recordFailure(backendURL)
				failedAffinity = backendURL
			}
		}
	}

	if !affinityUsed {
		targetBase := h.selectBackend(failedAffinity)
		if targetBase == "" {
			h.writeError(w, fmt.Errorf("no healthy backend available"))
			return
		}

		targetURL := buildUpstreamURL(targetBase, r.URL)
		start := time.Now()
		if err := h.forward(ctx, w, r, targetURL, body); err != nil {
			h.recordFailure(targetBase)
			h.writeError(w, err)
			return
		}
		h.recordSuccess(targetBase, time.Since(start))

		if sessionID != "" && h.kv != nil {
			_ = h.kv.Put(ctx, "affinity:"+sessionID, targetBase, 5*time.Minute)
		}
	}
}

// selectBackend 按 URL 排序确定性地选择一个健康（或可半开重试）的后端。
func (h *Handler) selectBackend(excludeURL string) string {
	h.mu.RLock()
	defer h.mu.RUnlock()

	now := time.Now()
	keys := make([]string, 0, len(h.backends))
	for k := range h.backends {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	for _, k := range keys {
		if k == excludeURL {
			continue
		}
		b := h.backends[k]
		if h.isAvailableLocked(b, now) {
			return b.URL
		}
	}
	return ""
}

// forward 执行实际转发（复用共享 *http.Client，并按需重放已读取的 body）。
func (h *Handler) forward(ctx context.Context, w http.ResponseWriter, r *http.Request, targetURL string, body []byte) error {
	if h.fetcher != nil {
		resp, err := h.fetcher.Fetch(ctx, targetURL, FetchOptions{
			Method:  r.Method,
			Headers: headersToMap(r.Header),
			Body:    body,
		})
		if err != nil {
			return err
		}
		h.writeResponse(w, resp)
		return nil
	}

	var bodyReader io.Reader
	if len(body) > 0 {
		bodyReader = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, r.Method, targetURL, bodyReader)
	if err != nil {
		return err
	}
	for k, vs := range r.Header {
		for _, v := range vs {
			req.Header.Add(k, v)
		}
	}

	client := h.client
	if client == nil {
		client = http.DefaultClient
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}

	h.writeResponse(w, resp)
	return nil
}

func (h *Handler) writeResponse(w http.ResponseWriter, resp *http.Response) {
	if resp == nil {
		h.writeError(w, fmt.Errorf("nil response"))
		return
	}
	defer resp.Body.Close()

	for k, vs := range resp.Header {
		for _, v := range vs {
			w.Header().Add(k, v)
		}
	}
	w.WriteHeader(resp.StatusCode)
	_, _ = io.Copy(w, resp.Body)
}

func (h *Handler) writeError(w http.ResponseWriter, err error) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusBadGateway)
	_ = json.NewEncoder(w).Encode(map[string]string{
		"error":   "gateway_error",
		"message": err.Error(),
	})
}

// extractSessionID 提取会话 ID
func extractSessionID(r *http.Request) string {
	if sid := r.Header.Get("X-Session-Id"); sid != "" {
		return sid
	}
	c, err := r.Cookie("session_id")
	if err == nil && c.Value != "" {
		return c.Value
	}
	auth := r.Header.Get("Authorization")
	if strings.HasPrefix(auth, "Bearer sess_") {
		return auth[7:]
	}
	return ""
}

func headersToMap(h http.Header) map[string]string {
	out := make(map[string]string, len(h))
	for k, vs := range h {
		if len(vs) > 0 {
			out[k] = vs[0]
		}
	}
	return out
}

var DefaultHandler = NewHandler(
	"http://localhost:8080",
	NewMemoryKV(),
	nil,
)

var _ = (*Handler)(nil)
