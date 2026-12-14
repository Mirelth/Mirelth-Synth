package a2a

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestA2AServer_SSEEventsRequiresAuth(t *testing.T) {
	tm := NewTaskManager()
	defer tm.Cleanup()
	srv := NewA2AServer(tm, WithCard(NewAgentCard("test", "TestAgent")))

	req := httptest.NewRequest(http.MethodGet, "/tasks/t1/events", nil)
	req.RemoteAddr = "203.0.113.10:54321"
	rec := httptest.NewRecorder()

	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("non-loopback GET /tasks/t1/events status = %d, want 401 Unauthorized", rec.Code)
	}
}

func TestNewGRPCServer_TLSFailClosed(t *testing.T) {
	tm := NewTaskManager()
	defer tm.Cleanup()
	card := NewAgentCard("test", "TestAgent")
	svc := NewA2AService(card, tm)
	defer func() {
		if r := recover(); r == nil {
			t.Fatalf("NewGRPCServer with invalid TLSConfig did not fail closed (panicked=false)")
		}
	}()
	_ = NewGRPCServer(svc, WithGRPCTLS(TLSConfig{
		CertFile: "/nonexistent/cert.pem",
		KeyFile:  "/nonexistent/key.pem",
	}))
}
