package main

import (
	"github.com/Mirelth/Mirelth-Synth/v9/synth/pkg/wasm"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"

	synth "github.com/Mirelth/Mirelth-Synth/v9/synth/pkg"
)

const (
	wasmDigestToolName = "wasm_report_digest"
	wasmDigestVersion  = "1.0.0"

	exportMemoryName = "memory"
	exportAllocName  = "alloc"
	exportExecute    = "tool_execute"
	exportFreeName   = "free"

	auditPayloadTemplate = `{"content":"wasm-audit-digest:checksum=__","is_error":false}`
	auditHexTable        = "0123456789abcdef"
	auditHexPlaceholder  = "__"
	auditAllocBase       = 256
)

// ===== Fail-Closed Ed25519 公钥钉扎验签门 =====

type pinnedKeyGate struct {
	pinned map[string]bool
}

func newPinnedKeyGate(pubKeys ...[]byte) *pinnedKeyGate {
	m := make(map[string]bool, len(pubKeys))
	for _, k := range pubKeys {
		if len(k) > 0 {
			m[string(k)] = true
		}
	}
	return &pinnedKeyGate{pinned: m}
}

// Verify 强制检查：签名/公钥非空 → 钉扎集合非空 → 公钥命中钉扎集合 → Ed25519 验签通过。
func (g *pinnedKeyGate) Verify(artifact, sig, pub []byte) error {
	if len(sig) == 0 || len(pub) == 0 {
		return fmt.Errorf("拒绝注册：WASM 插件缺少签名或公钥（INV-0 A6）")
	}
	if len(g.pinned) == 0 {
		return fmt.Errorf("拒绝注册：受信公钥钉扎集合为空（fail-closed）")
	}
	if !g.pinned[string(pub)] {
		return fmt.Errorf("拒绝注册：签名公钥指纹 %s 不在受信钉扎集合中", wasm.KeyFingerprint(pub))
	}
	if err := wasm.VerifySignature(artifact, sig, pub); err != nil {
		digest := sha256.Sum256(artifact)
		return fmt.Errorf("拒绝注册：Ed25519 验签失败（sha256=%s）: %w", hex.EncodeToString(digest[:8]), err)
	}
	return nil
}

// registerSignedWASMPlugin 先过 fail-closed 验签门，再在 wazero 沙箱中注册为 synth.Tool。
func registerSignedWASMPlugin(ctx context.Context, gate *pinnedKeyGate, artifact, sig, pub []byte) (*wasm.Sandbox, synth.Tool, error) {
	if err := gate.Verify(artifact, sig, pub); err != nil {
		return nil, nil, err
	}

	cfg := wasm.DefaultSandboxConfig()
	sandbox := wasm.NewSandbox(cfg)
	adapter := wasm.NewWASMToolAdapter(sandbox)

	meta := wasm.ToolMetadata{
		Name:        wasmDigestToolName,
		Description: "在 wazero 沙箱中对巡检结果载荷计算隔离校验摘要（Ed25519 签名校验通过）",
		Version:     wasmDigestVersion,
		Parameters:  json.RawMessage(`{"type":"object","properties":{"high":{"type":"integer"},"medium":{"type":"integer"},"files":{"type":"integer"}}}`),
		ExecuteFunc: exportExecute,
		Signature:   sig,
		PublicKey:   pub,
	}
	if err := adapter.RegisterTool(ctx, meta, artifact); err != nil {
		_ = sandbox.Close()
		return nil, nil, fmt.Errorf("WASM 沙箱注册失败: %w", err)
	}
	tool, err := adapter.AsTool(wasmDigestToolName)
	if err != nil {
		_ = sandbox.Close()
		return nil, nil, fmt.Errorf("转换 WASM 工具适配器失败: %w", err)
	}
	return sandbox, tool, nil
}

// expectedByteChecksumHex 宿主侧按 WASMToolAdapter 同一输入封装复算字节和（mod 256），
// 用于与 wazero 沙箱内计算结果做独立端到端对账。
func expectedByteChecksumHex(args []byte) string {
	wrapped, _ := json.Marshal(map[string]any{
		"tool_name": wasmDigestToolName,
		"args":      json.RawMessage(args),
	})
	var sum byte
	for _, b := range wrapped {
		sum += b
	}
	return fmt.Sprintf("%02x", sum)
}

// ===== 零外部工具链组装最小有效 WASM 校验插件模块 =====

func buildAuditDigestWASM() []byte {
	const (
		sectionType     = 0x01
		sectionFunction = 0x03
		sectionMemory   = 0x05
		sectionExport   = 0x07
		sectionCode     = 0x0a
		sectionData     = 0x0b

		valI32      = 0x7f
		exportFunc  = 0x00
		exportMem   = 0x02
		opBlock     = 0x02
		opLoop      = 0x03
		opEnd       = 0x0b
		opBr        = 0x0c
		opBrIf      = 0x0d
		opLocalGet  = 0x20
		opLocalSet  = 0x21
		opI32Const  = 0x41
		opI32Add    = 0x6a
		opI32And    = 0x71
		opI32ShrU   = 0x76
		opI32GeU    = 0x4f
		opI32Load8U = 0x2d
		opI32Store8 = 0x3a
		voidBlock   = 0x40
	)

	var buf []byte
	// WASM magic + version 1
	buf = append(buf, 0x00, 0x61, 0x73, 0x6d, 0x01, 0x00, 0x00, 0x00)

	appendSection := func(id byte, payload []byte) {
		buf = append(buf, id)
		buf = appendULEB(buf, uint32(len(payload)))
		buf = append(buf, payload...)
	}

	// type section:
	//   type 0: (i32, i32) -> (i32, i32)  tool_execute
	//   type 1: (i32) -> (i32)            alloc
	//   type 2: (i32, i32) -> ()          free
	appendSection(sectionType, []byte{
		0x03,
		0x60, 0x02, valI32, valI32, 0x02, valI32, valI32,
		0x60, 0x01, valI32, 0x01, valI32,
		0x60, 0x02, valI32, valI32, 0x00,
	})

	// function section: func0=alloc(type1), func1=tool_execute(type0), func2=free(type2)
	appendSection(sectionFunction, []byte{0x03, 0x01, 0x00, 0x02})

	// memory section: min 1 page (64KB)
	appendSection(sectionMemory, []byte{0x01, 0x00, 0x01})

	// export section
	exportEntry := func(name string, kind byte, idx uint32) []byte {
		var e []byte
		e = appendULEB(e, uint32(len(name)))
		e = append(e, name...)
		e = append(e, kind)
		return appendULEB(e, idx)
	}
	var exports []byte
	exports = append(exports, 0x04)
	exports = append(exports, exportEntry(exportMemoryName, exportMem, 0)...)
	exports = append(exports, exportEntry(exportAllocName, exportFunc, 0)...)
	exports = append(exports, exportEntry(exportExecute, exportFunc, 1)...)
	exports = append(exports, exportEntry(exportFreeName, exportFunc, 2)...)
	appendSection(sectionExport, exports)

	// code section
	codeEntry := func(body []byte) []byte {
		var e []byte
		e = appendULEB(e, uint32(len(body)))
		return append(e, body...)
	}

	// alloc: return constant auditAllocBase
	var allocBody []byte
	allocBody = append(allocBody, 0x00, opI32Const)
	allocBody = appendSLEB(allocBody, auditAllocBase)
	allocBody = append(allocBody, opEnd)

	// tool_execute(ptr, len) -> (0, len(auditPayloadTemplate))
	placeholderOffset := strings.Index(auditPayloadTemplate, auditHexPlaceholder)
	hexTableOffset := len(auditPayloadTemplate)
	var execBody []byte
	execBody = append(execBody, 0x01, 0x02, valI32) // local2=i, local3=sum
	execBody = append(execBody, opI32Const, 0x00, opLocalSet, 0x02)
	execBody = append(execBody, opI32Const, 0x00, opLocalSet, 0x03)
	execBody = append(execBody, opBlock, voidBlock, opLoop, voidBlock)
	execBody = append(execBody, opLocalGet, 0x02, opLocalGet, 0x01, opI32GeU, opBrIf, 0x01)
	execBody = append(execBody, opLocalGet, 0x03)
	execBody = append(execBody, opLocalGet, 0x00, opLocalGet, 0x02, opI32Add)
	execBody = append(execBody, opI32Load8U, 0x00, 0x00)
	execBody = append(execBody, opI32Add, opLocalSet, 0x03)
	execBody = append(execBody, opLocalGet, 0x02, opI32Const, 0x01, opI32Add, opLocalSet, 0x02)
	execBody = append(execBody, opBr, 0x00, opEnd, opEnd)

	// 写入高半字节 hex 字符到 placeholderOffset
	execBody = append(execBody, opI32Const)
	execBody = appendSLEB(execBody, int32(placeholderOffset))
	execBody = append(execBody, opI32Const)
	execBody = appendSLEB(execBody, int32(hexTableOffset))
	execBody = append(execBody, opLocalGet, 0x03, opI32Const, 0x04, opI32ShrU, opI32Const, 0x0f, opI32And)
	execBody = append(execBody, opI32Add, opI32Load8U, 0x00, 0x00, opI32Store8, 0x00, 0x00)

	// 写入低半字节 hex 字符到 placeholderOffset + 1
	execBody = append(execBody, opI32Const)
	execBody = appendSLEB(execBody, int32(placeholderOffset+1))
	execBody = append(execBody, opI32Const)
	execBody = appendSLEB(execBody, int32(hexTableOffset))
	execBody = append(execBody, opLocalGet, 0x03, opI32Const, 0x0f, opI32And)
	execBody = append(execBody, opI32Add, opI32Load8U, 0x00, 0x00, opI32Store8, 0x00, 0x00)

	// return (0, len(auditPayloadTemplate))
	execBody = append(execBody, opI32Const, 0x00, opI32Const)
	execBody = appendSLEB(execBody, int32(len(auditPayloadTemplate)))
	execBody = append(execBody, opEnd)

	// free: no-op
	freeBody := []byte{0x00, opEnd}

	var codes []byte
	codes = append(codes, 0x03)
	codes = append(codes, codeEntry(allocBody)...)
	codes = append(codes, codeEntry(execBody)...)
	codes = append(codes, codeEntry(freeBody)...)
	appendSection(sectionCode, codes)

	// data section: memory 0 offset 0 -> auditPayloadTemplate + auditHexTable
	dataBytes := append([]byte(auditPayloadTemplate), []byte(auditHexTable)...)
	var dataSec []byte
	dataSec = append(dataSec, 0x01, 0x00, opI32Const, 0x00, opEnd)
	dataSec = appendULEB(dataSec, uint32(len(dataBytes)))
	dataSec = append(dataSec, dataBytes...)
	appendSection(sectionData, dataSec)

	return buf
}

func appendULEB(dst []byte, v uint32) []byte {
	for {
		b := byte(v & 0x7f)
		v >>= 7
		if v != 0 {
			b |= 0x80
		}
		dst = append(dst, b)
		if v == 0 {
			return dst
		}
	}
}

func appendSLEB(dst []byte, v int32) []byte {
	for {
		b := byte(v & 0x7f)
		v >>= 7
		more := !((v == 0 && (b&0x40) == 0) || (v == -1 && (b&0x40) != 0))
		if more {
			b |= 0x80
		}
		dst = append(dst, b)
		if !more {
			return dst
		}
	}
}
