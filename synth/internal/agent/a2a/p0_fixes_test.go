package a2a

import (
	"testing"
)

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
