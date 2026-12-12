// signing_test.go — 薄转发必须与运行时内核逐字节同口径（M3 收口）
package wasm

import (
	"bytes"
	"crypto/ed25519"
	"testing"

	rootwasm "github.com/Mirelth/Mirelth-Synth/wasm"
)

// TestSigningThinLayerDelegatesToKernel 主模块签名 API 产出的签名必须能被
// 根模块验签接受（同一 SHA-256 摘要口径），反之亦然；指纹同值。
func TestSigningThinLayerDelegatesToKernel(t *testing.T) {
	artifact := []byte("kernel-signing-parity")
	priv, pub, err := GenerateKeyPair()
	if err != nil {
		t.Fatalf("GenerateKeyPair: %v", err)
	}

	sig, sigPub, err := SignWASM(artifact, priv)
	if err != nil {
		t.Fatalf("SignWASM: %v", err)
	}
	if !bytes.Equal(sigPub, pub) {
		t.Fatal("SignWASM 返回公钥与生成公钥不一致")
	}
	if err := rootwasm.VerifySignature(artifact, sig, pub); err != nil {
		t.Fatalf("根模块验签应接受主模块产出的签名: %v", err)
	}

	rootSig, rootPub, err := rootwasm.SignWASM(artifact, priv)
	if err != nil {
		t.Fatalf("root wasm.SignWASM: %v", err)
	}
	if !bytes.Equal(sig, rootSig) || !bytes.Equal(sigPub, rootPub) {
		t.Fatal("签名/公钥口径漂移：主模块与根模块产出不一致（Ed25519 是确定性签名，同输入必须同字节）")
	}
	if err := VerifySignature(artifact, rootSig, pub); err != nil {
		t.Fatalf("主模块验签应接受根模块产出的签名: %v", err)
	}

	if got, want := KeyFingerprint(pub), rootwasm.KeyFingerprint(pub); got != want {
		t.Fatalf("KeyFingerprint 漂移: got %s want %s", got, want)
	}

	// 篡改任一字节即失败（A6 口径不变）
	tampered := append([]byte(nil), artifact...)
	tampered[0] ^= 0xFF
	if err := VerifySignature(tampered, sig, pub); err == nil {
		t.Fatal("篡改工件必须验签失败（A6）")
	}

	// 错误输入形态不变
	if err := VerifySignature(artifact, sig[:ed25519.SignatureSize-1], pub); err == nil {
		t.Fatal("签名长度非法必须报错")
	}
}
