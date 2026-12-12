package wasm

// signing.go — 签名单一事实源的薄转发（M3 收口）
//
// Ed25519 over SHA-256(工件) 的唯一实现在根 wasm 模块
// github.com/Mirelth/Mirelth-Synth/wasm/signing.go。本文件只做转发，
// 保持主模块原有函数签名与行为（A6 签名前置的判定口径不变）。

import (
	"crypto/ed25519"

	rootwasm "github.com/Mirelth/Mirelth-Synth/wasm"
)

// VerifySignature 验证 WASM 字节码的 Ed25519 签名（签名对象为 SHA-256 摘要）。
func VerifySignature(wasmBytes, signature, publicKey []byte) error {
	return rootwasm.VerifySignature(wasmBytes, signature, publicKey)
}

// SignWASM 使用 Ed25519 私钥对 WASM 字节码签名，返回签名与对应公钥。
func SignWASM(wasmBytes []byte, privateKey ed25519.PrivateKey) ([]byte, []byte, error) {
	return rootwasm.SignWASM(wasmBytes, privateKey)
}

// GenerateKeyPair 生成 Ed25519 密钥对。
func GenerateKeyPair() (ed25519.PrivateKey, ed25519.PublicKey, error) {
	return rootwasm.GenerateKeyPair()
}

// KeyFingerprint 计算公钥的指纹（SHA-256 前 4 字节的十六进制，8 个 hex 字符）。
func KeyFingerprint(publicKey []byte) string {
	return rootwasm.KeyFingerprint(publicKey)
}
