package main

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestStudioCLICommandHelpAndAuth(t *testing.T) {
	if err := runStudio([]string{"--help"}); err != nil {
		t.Fatalf("synth studio --help 失败: %v", err)
	}

	okHandler := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	wrapped := wrapStudioAuth(okHandler, "secret-tok")

	rec := httptest.NewRecorder()
	wrapped.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/eval/runs", nil))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("无令牌访问 API 应返回 401，实际 %d", rec.Code)
	}

	req := httptest.NewRequest(http.MethodGet, "/api/v1/eval/runs", nil)
	req.Header.Set("Authorization", "Bearer secret-tok")
	rec2 := httptest.NewRecorder()
	wrapped.ServeHTTP(rec2, req)
	if rec2.Code != http.StatusOK {
		t.Fatalf("携带合法令牌访问 API 应返回 200，实际 %d", rec2.Code)
	}

	rec3 := httptest.NewRecorder()
	wrapped.ServeHTTP(rec3, httptest.NewRequest(http.MethodGet, "/", nil))
	if rec3.Code != http.StatusOK {
		t.Fatalf("静态首页不受 API 鉴权拦截，实际 %d", rec3.Code)
	}
}
