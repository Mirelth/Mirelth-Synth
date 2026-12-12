// signer_kernel_equivalence_test.go — lifecycle 签名器与 WASM 签名单一事实源
// 逐字节等价（M3 返工 P2）。
//
// 背景：Ed25519Signer 曾自带一份裸 ed25519.Sign(sha256(artifact))。M3 已把签名
// 实现收敛到根 wasm 模块（github.com/Mirelth/Mirelth-Synth/wasm/signing.go），
// 本测试钉住两点：
//  1. Ed25519Signer 产出与内核 SignWASM 逐字节一致（Ed25519 是确定性签名）；
//  2. 内核 VerifySignature（A6 注册门的判定算法）必须接受该签名——彩排链签出的
//     工件不会在注册门被误拒。
package lifecycle

import (
	"bytes"
	"testing"

	kernel "github.com/Mirelth/Mirelth-Synth/wasm"
)

func TestEd25519Signer_ByteIdenticalToKernel(t *testing.T) {
	priv, err := GenerateKeyPairEd25519()
	if err != nil {
		t.Fatalf("GenerateKeyPairEd25519: %v", err)
	}
	signer := &Ed25519Signer{Priv: priv}

	for _, artifact := range [][]byte{
		[]byte("\x00asm\x01\x00\x00\x00"),
		[]byte("tool-artifact-payload"),
		{},
	} {
		sig, pub, err := signer.Sign(artifact)
		if err != nil {
			t.Fatalf("Sign(len=%d): %v", len(artifact), err)
		}
		kernelSig, kernelPub, err := kernel.SignWASM(artifact, priv)
		if err != nil {
			t.Fatalf("kernel.SignWASM(len=%d): %v", len(artifact), err)
		}
		if !bytes.Equal(sig, kernelSig) {
			t.Fatalf("签名口径漂移（len=%d）：lifecycle=%x kernel=%x", len(artifact), sig, kernelSig)
		}
		if !bytes.Equal(pub, kernelPub) {
			t.Fatalf("公钥口径漂移（len=%d）", len(artifact))
		}
		if err := kernel.VerifySignature(artifact, sig, pub); err != nil {
			t.Fatalf("A6 注册门验签应接受 lifecycle 签名（len=%d）: %v", len(artifact), err)
		}
	}

	// 篡改工件必须被拒（A6 口径：任一字节即失败）。
	artifact := []byte("tamper-target")
	sig, pub, err := signer.Sign(artifact)
	if err != nil {
		t.Fatalf("Sign: %v", err)
	}
	tampered := append([]byte(nil), artifact...)
	tampered[0] ^= 0xFF
	if err := kernel.VerifySignature(tampered, sig, pub); err == nil {
		t.Fatal("篡改工件必须验签失败")
	}
}
