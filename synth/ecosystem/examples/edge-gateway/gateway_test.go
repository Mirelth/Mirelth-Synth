package gateway

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// MockFetcher 用于测试
type MockFetcher struct {
	FetchFunc func(ctx context.Context, url string, opts FetchOptions) (*http.Response, error)
}

func (m *MockFetcher) Fetch(ctx context.Context, url string, opts FetchOptions) (*http.Response, error) {
	return m.FetchFunc(ctx, url, opts)
}

func TestNewHandler(t *testing.T) {
	kv := NewMemoryKV()
	h := NewHandler("http://backend:8080", kv, nil)
	if h == nil {
		t.Fatal("expected handler")
	}
	if h.upstream != "http://backend:8080" {
		t.Errorf("upstream = %q", h.upstream)
	}
}

func TestHandler_ServeHTTP_DefaultRoute(t *testing.T) {
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("hello from backend"))
	}))
	defer backend.Close()

	kv := NewMemoryKV()
	h := NewHandler(backend.URL, kv, nil)

	req := httptest.NewRequest(http.MethodGet, "/test", nil)
	w := httptest.NewRecorder()

	h.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", w.Code)
	}
	if !strings.Contains(w.Body.String(), "hello from backend") {
		t.Errorf("unexpected body: %s", w.Body.String())
	}
}

func TestHandler_ServeHTTP_SessionAffinity(t *testing.T) {
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("affinity response"))
	}))
	defer backend.Close()

	kv := NewMemoryKV()
	h := NewHandler(backend.URL, kv, nil)

	req := httptest.NewRequest(http.MethodGet, "/test", nil)
	req.Header.Set("X-Session-Id", "sess_123")
	w := httptest.NewRecorder()

	h.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", w.Code)
	}

	val, err := kv.Get(context.Background(), "affinity:sess_123")
	if err != nil {
		t.Fatalf("expected affinity record: %v", err)
	}
	if val != backend.URL {
		t.Errorf("affinity = %q", val)
	}
}

func TestMemoryKV(t *testing.T) {
	kv := NewMemoryKV()
	ctx := context.Background()

	if err := kv.Put(ctx, "key1", "value1", 0); err != nil {
		t.Fatalf("Put: %v", err)
	}

	val, err := kv.Get(ctx, "key1")
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if val != "value1" {
		t.Errorf("value = %q", val)
	}

	if err := kv.Delete(ctx, "key1"); err != nil {
		t.Fatalf("Delete: %v", err)
	}

	_, err = kv.Get(ctx, "key1")
	if err == nil {
		t.Error("expected not found after delete")
	}
}

func TestMemoryKV_TTL(t *testing.T) {
	kv := NewMemoryKV()
	ctx := context.Background()

	if err := kv.Put(ctx, "ttl_key", "value", time.Millisecond); err != nil {
		t.Fatalf("Put: %v", err)
	}

	time.Sleep(5 * time.Millisecond)

	_, err := kv.Get(ctx, "ttl_key")
	if err == nil {
		t.Error("expected expired")
	}
}

func TestExtractSessionID_FromHeader(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set("X-Session-Id", "sess_abc")
	if got := extractSessionID(req); got != "sess_abc" {
		t.Errorf("got %q", got)
	}
}

func TestExtractSessionID_FromCookie(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.AddCookie(&http.Cookie{Name: "session_id", Value: "sess_cookie"})
	if got := extractSessionID(req); got != "sess_cookie" {
		t.Errorf("got %q", got)
	}
}

func TestExtractSessionID_None(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	if got := extractSessionID(req); got != "" {
		t.Errorf("got %q", got)
	}
}

func TestHandler_BackendFailure(t *testing.T) {
	kv := NewMemoryKV()
	h := NewHandler("http://localhost:1", kv, nil)

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	w := httptest.NewRecorder()

	h.ServeHTTP(w, req)

	if w.Code != http.StatusBadGateway {
		t.Errorf("expected 502, got %d", w.Code)
	}
}

func TestHandler_CustomFetcher(t *testing.T) {
	mock := &MockFetcher{
		FetchFunc: func(ctx context.Context, url string, opts FetchOptions) (*http.Response, error) {
			return &http.Response{
				StatusCode: http.StatusOK,
				Body:       io.NopCloser(bytes.NewReader([]byte("mocked"))),
				Header:     make(http.Header),
			}, nil
		},
	}

	h := NewHandler("unused", nil, mock)

	req := httptest.NewRequest(http.MethodGet, "/test", nil)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", w.Code)
	}
}

func TestHandler_PreservesRawQuery(t *testing.T) {
	var gotQuery string
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotQuery = r.URL.RawQuery
		w.WriteHeader(http.StatusOK)
	}))
	defer backend.Close()

	h := NewHandler(backend.URL, NewMemoryKV(), nil)
	req := httptest.NewRequest(http.MethodGet, "/search?q=synth&page=2", nil)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", w.Code)
	}
	if gotQuery != "q=synth&page=2" {
		t.Fatalf("RawQuery 丢失: got %q, want %q", gotQuery, "q=synth&page=2")
	}
}

func TestHandler_AffinityFallbackPreservesBody(t *testing.T) {
	var gotBody string
	healthy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		gotBody = string(b)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("from-healthy"))
	}))
	defer healthy.Close()

	kv := NewMemoryKV()
	_ = kv.Put(context.Background(), "affinity:sess_fallback", "http://127.0.0.1:1", time.Minute)
	h := NewHandler(healthy.URL, kv, nil)
	h.AddBackend("http://127.0.0.1:1")

	req := httptest.NewRequest(http.MethodPost, "/chat", strings.NewReader(`{"msg":"hello"}`))
	req.Header.Set("X-Session-Id", "sess_fallback")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)

	if w.Code != http.StatusOK || w.Body.String() != "from-healthy" {
		t.Fatalf("fallback 响应异常: code=%d body=%q", w.Code, w.Body.String())
	}
	if gotBody != `{"msg":"hello"}` {
		t.Fatalf("fallback 丢失请求体: got %q", gotBody)
	}
	if val, _ := kv.Get(context.Background(), "affinity:sess_fallback"); val != healthy.URL {
		t.Fatalf("fallback 成功后应更新 affinity，got %q want %q", val, healthy.URL)
	}
}

func TestHandler_CircuitBreakerTripsAndRecovers(t *testing.T) {
	h := NewHandler("http://127.0.0.1:1", NewMemoryKV(), nil)
	h.circuitResetTimeout = 30 * time.Millisecond

	for i := 0; i < 3; i++ {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/", nil))
		if w.Code != http.StatusBadGateway {
			t.Fatalf("第 %d 次请求期望 502，实际 %d", i+1, w.Code)
		}
	}
	if got := len(h.GetHealthyBackends()); got != 0 {
		t.Fatalf("连续失败 3 次后应触发熔断，实际健康后端数=%d", got)
	}

	// 未过重置窗口应直接拒绝
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/", nil))
	if !strings.Contains(w.Body.String(), "no healthy backend") {
		t.Fatalf("熔断窗口内应返回 no healthy backend，实际 %s", w.Body.String())
	}

	// 等待半开窗口到期后重新放行
	time.Sleep(40 * time.Millisecond)
	if got := len(h.GetHealthyBackends()); got != 1 {
		t.Fatalf("半开恢复窗口到期后应允许重试，实际健康后端数=%d", got)
	}
}

func TestHandler_BodyTooLarge(t *testing.T) {
	h := NewHandler("http://127.0.0.1:1", NewMemoryKV(), nil)
	h.maxBodyBytes = 10

	req := httptest.NewRequest(http.MethodPost, "/upload", strings.NewReader("0123456789ABCDEF"))
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)

	if w.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("超限请求体应返回 413，实际 %d", w.Code)
	}
}

func TestHandler_ReusesHTTPClient(t *testing.T) {
	h := NewHandler("http://backend:8080", NewMemoryKV(), nil)
	if h.client == nil {
		t.Fatal("NewHandler 应初始化可复用的共享 http.Client")
	}
	first := h.client
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer backend.Close()
	h.AddBackend(backend.URL)
	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/ping", nil))
	if h.client != first {
		t.Fatal("ServeHTTP 不应替换共享 http.Client")
	}
}
