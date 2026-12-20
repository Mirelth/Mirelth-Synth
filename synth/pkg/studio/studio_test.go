package studio_test

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Mirelth/Mirelth-Synth/v8/synth/pkg/studio"
)

func TestPkgStudioDefaultHandlerWiresDevUI(t *testing.T) {
	h, cleanup := studio.BuildDefaultHandler(studio.ServerConfig{
		DataDir: t.TempDir(),
		EvalDir: t.TempDir(),
		WasmDir: t.TempDir(),
	})
	defer func() { _ = cleanup() }()

	// Playground
	req := httptest.NewRequest(http.MethodPost, "/api/v1/playground/run", bytes.NewBufferString(`{"prompt":"hello"}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || rec.Header().Get("X-Data-Source") == "demo" {
		t.Fatalf("playground 应接入真实适配器: code=%d source=%q body=%s", rec.Code, rec.Header().Get("X-Data-Source"), rec.Body.String())
	}

	// Graph / WASM / Eval
	for _, path := range []string{"/api/v1/graph/topology", "/api/v1/wasm/plugins", "/api/v1/eval/runs"} {
		r := httptest.NewRecorder()
		h.ServeHTTP(r, httptest.NewRequest(http.MethodGet, path, nil))
		if r.Code != http.StatusOK || r.Header().Get("X-Data-Source") == "demo" {
			t.Fatalf("%s 应接入真实适配器: code=%d source=%q body=%s", path, r.Code, r.Header().Get("X-Data-Source"), r.Body.String())
		}
	}
}
