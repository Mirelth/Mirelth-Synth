package wasm

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestWASMToolAdapter_TrustedKeyringAndUploadTool(t *testing.T) {
	wasmPath := filepath.Join("..", "..", "wasm", "testdata", "echo.wasm")
	wasmBytes, err := os.ReadFile(wasmPath)
	if err != nil {
		t.Skipf("echo.wasm fixture not found (%v)", err)
	}

	trustedPriv, trustedPub, err := GenerateKeyPair()
	if err != nil {
		t.Fatal(err)
	}
	untrustedPriv, untrustedPub, err := GenerateKeyPair()
	if err != nil {
		t.Fatal(err)
	}

	sb := NewSandbox(DefaultSandboxConfig())
	defer sb.Close()
	origMem := sb.Config().MaxMemoryPages
	origTime := sb.Config().MaxExecutionTime

	adapter := NewWASMToolAdapter(sb)
	adapter.SetTrustedPublicKeys(trustedPub)

	// 1. 自签但不在信任列表中的公钥必须被拒绝
	untrustedSig, _, err := SignWASM(wasmBytes, untrustedPriv)
	if err != nil {
		t.Fatal(err)
	}
	err = adapter.RegisterTool(context.Background(), ToolMetadata{
		Name:        "untrusted_tool",
		ExecuteFunc: "execute",
		Signature:   untrustedSig,
		PublicKey:   untrustedPub,
	}, wasmBytes)
	if err == nil {
		t.Fatalf("RegisterTool should reject self-signed WASM from untrusted public key")
	}

	// 2. UploadTool 验签失败不得篡改全局沙箱限额
	resp, err := adapter.UploadTool(context.Background(), UploadRequest{
		ToolName:         "bad_upload",
		ExecuteFunc:      "execute",
		WasmBytes:        wasmBytes,
		Signature:        untrustedSig,
		PublicKey:        untrustedPub,
		MaxMemoryPages:   origMem + 50,
		MaxExecutionTime: origTime + 10*time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	if resp.Success {
		t.Fatalf("UploadTool with untrusted key should fail")
	}
	if sb.Config().MaxMemoryPages != origMem || sb.Config().MaxExecutionTime != origTime {
		t.Fatalf("UploadTool mutated sandbox limits before registration succeeded: mem=%d (want %d), time=%v (want %v)",
			sb.Config().MaxMemoryPages, origMem, sb.Config().MaxExecutionTime, origTime)
	}

	// 3. UploadTool 携带受信任签名应透传签名并成功注册
	trustedSig, _, err := SignWASM(wasmBytes, trustedPriv)
	if err != nil {
		t.Fatal(err)
	}
	resp, err = adapter.UploadTool(context.Background(), UploadRequest{
		ToolName:    "good_upload",
		ExecuteFunc: "execute",
		WasmBytes:   wasmBytes,
		Signature:   trustedSig,
		PublicKey:   trustedPub,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !resp.Success {
		t.Fatalf("UploadTool with trusted key failed: %s", resp.Message)
	}
}
