package a2a

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"
)

func generateTestCertPair(t *testing.T, dir string) (caFile, certFile, keyFile string) {
	t.Helper()
	priv, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "localhost"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(24 * time.Hour),
		KeyUsage:              x509.KeyUsageKeyEncipherment | x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth, x509.ExtKeyUsageClientAuth},
		BasicConstraintsValid: true,
		IsCA:                  true,
		IPAddresses:           []net.IP{net.ParseIP("127.0.0.1")},
		DNSNames:              []string{"localhost"},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &priv.PublicKey, priv)
	if err != nil {
		t.Fatal(err)
	}
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(priv)})

	caFile = filepath.Join(dir, "ca.pem")
	certFile = filepath.Join(dir, "cert.pem")
	keyFile = filepath.Join(dir, "key.pem")
	if err := os.WriteFile(caFile, certPEM, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(certFile, certPEM, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(keyFile, keyPEM, 0600); err != nil {
		t.Fatal(err)
	}
	return caFile, certFile, keyFile
}

func TestTLSManager_ServerTLSRequiresClientCert(t *testing.T) {
	caFile, certFile, keyFile := generateTestCertPair(t, t.TempDir())
	tm, err := NewTLSManager(TLSConfig{
		CertFile: certFile,
		KeyFile:  keyFile,
		CAFile:   caFile,
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tm.Close()

	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer lis.Close()

	gs := grpc.NewServer(grpc.Creds(tm.ServerTLS()))
	go func() { _ = gs.Serve(lis) }()
	defer gs.Stop()

	// 无客户端证书发起 TLS 握手必须被服务端 mTLS 拒绝
	caPEM, _ := os.ReadFile(caFile)
	pool := x509.NewCertPool()
	pool.AppendCertsFromPEM(caPEM)
	conn, err := tls.DialWithDialer(&net.Dialer{Timeout: 2 * time.Second}, "tcp", lis.Addr().String(), &tls.Config{
		RootCAs: pool,
	})
	if err == nil {
		// TLS 1.3 下服务端可能延迟到首条应用层读才发 alert，尝试 Read 验证
		_ = conn.SetReadDeadline(time.Now().Add(500 * time.Millisecond))
		buf := make([]byte, 1)
		_, readErr := conn.Read(buf)
		_ = conn.Close()
		if readErr == nil {
			t.Fatalf("expected mTLS server to reject client without certificate")
		}
	}

	// 验证 credentials.TransportCredentials 协议信息存在
	var creds credentials.TransportCredentials = tm.ServerTLS()
	if creds == nil {
		t.Fatalf("ServerTLS did not return TransportCredentials")
	}
}

type blockingInteropExecutor struct {
	calls   atomic.Int32
	started chan struct{}
	release chan struct{}
}

func (e *blockingInteropExecutor) Execute(_ context.Context, task *OpenTask) (*OpenTask, error) {
	if e.calls.Add(1) == 1 && e.started != nil {
		close(e.started)
	}
	if e.release != nil {
		<-e.release
	}
	res := cloneOpenTask(task)
	res.Status = OpenTaskStatus{State: OpenTaskCompleted, Timestamp: time.Now()}
	return res, nil
}

func (e *blockingInteropExecutor) Cancel(_ context.Context, _ string) error { return nil }

func TestOpenInteropServer_ResumeDedupAndCancelNotOverwritten(t *testing.T) {
	exec := &blockingInteropExecutor{
		started: make(chan struct{}),
		release: make(chan struct{}),
	}
	srv := NewOpenInteropServer(OpenAgentCard{Name: "test"}, DefaultInteropConfig()).WithExecutor(exec)
	srv.mu.Lock()
	srv.tasks["t-resume"] = &OpenTask{
		ID:     "t-resume",
		Status: OpenTaskStatus{State: OpenTaskWorking, Timestamp: time.Now()},
	}
	srv.mu.Unlock()

	n1 := srv.ResumePendingTasks()
	<-exec.started
	n2 := srv.ResumePendingTasks()
	if n1 != 1 || n2 != 0 {
		t.Fatalf("ResumePendingTasks() counts = (%d, %d), want (1, 0) due to in-flight dedup", n1, n2)
	}

	// 取消任务后放行 executor，任务状态必须保持 canceled 不被覆盖为 completed
	cancelBody := bytes.NewBufferString(`{"jsonrpc":"2.0","id":1,"method":"tasks/cancel","params":{"taskId":"t-resume"}}`)
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/a2a/v1", cancelBody))
	if rec.Code != http.StatusOK {
		t.Fatalf("cancel status = %d", rec.Code)
	}

	close(exec.release)
	time.Sleep(30 * time.Millisecond)

	srv.mu.RLock()
	st := srv.tasks["t-resume"].Status.State
	srv.mu.RUnlock()
	if st != OpenTaskCanceled {
		t.Fatalf("task state after cancel + late executor finish = %q, want %q", st, OpenTaskCanceled)
	}
	if exec.calls.Load() != 1 {
		t.Fatalf("executor called %d times, want 1", exec.calls.Load())
	}
}
