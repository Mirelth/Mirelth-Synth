package studio

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Mirelth/Mirelth-Synth/v8/synth/pkg/eval"
	"github.com/Mirelth/Mirelth-Synth/v8/synth/wasm"
)

func TestDevUIAdaptersRealBehavior(t *testing.T) {
	ctx := context.Background()

	// 1. Playground 真实 ReAct 运行（使用离线 DemoProvider）
	pg := NewAgentPlaygroundAdapter(nil, "")
	pgResp, err := pg.Run(ctx, PlaygroundRunRequest{Prompt: "ping", MaxTurns: 2})
	if err != nil {
		t.Fatalf("Playground Run 失败: %v", err)
	}
	if pgResp.Source != "agent" || pgResp.Output == "" {
		t.Fatalf("Playground 响应异常: %+v", pgResp)
	}

	// 2. Graph 适配器（空 store 也返回 runtime 而非 demo）
	gr := NewCheckpointGraphAdapter(nil)
	topo, err := gr.Topology(ctx)
	if err != nil || topo.Source != "runtime" || len(topo.Nodes) == 0 {
		t.Fatalf("Graph Topology 异常: topo=%+v err=%v", topo, err)
	}

	// 3. WASM 目录适配器（覆盖签名有效与签名篡改两个分支）
	wasmDir := t.TempDir()
	// 最小合法 WASM 模块（magic + version）
	minWasm := []byte{0x00, 0x61, 0x73, 0x6d, 0x01, 0x00, 0x00, 0x00}
	priv, pub, err := wasm.GenerateKeyPair()
	if err != nil {
		t.Fatalf("GenerateKeyPair: %v", err)
	}
	sig, _, err := wasm.SignWASM(minWasm, priv)
	if err != nil {
		t.Fatalf("SignWASM: %v", err)
	}
	write := func(name string, data []byte) {
		if werr := os.WriteFile(filepath.Join(wasmDir, name), data, 0o600); werr != nil {
			t.Fatal(werr)
		}
	}
	write("good.wasm", minWasm)
	write("good.wasm.sig", sig)
	write("good.wasm.pub", pub)
	badSig := append([]byte(nil), sig...)
	badSig[0] ^= 0xff
	write("bad.wasm", minWasm)
	write("bad.wasm.sig", badSig)
	write("bad.wasm.pub", pub)
	write("unsigned.wasm", minWasm)

	wSvc := NewLocalWasmPluginAdapter(wasmDir)
	wRep, err := wSvc.Plugins(ctx)
	if err != nil {
		t.Fatalf("WASM Plugins: %v", err)
	}
	if wRep.Source != "runtime" || len(wRep.Plugins) != 3 {
		t.Fatalf("WASM 报告异常: %+v", wRep)
	}
	stages := map[string]string{}
	for _, p := range wRep.Plugins {
		stages[p.ID] = p.Stage
	}
	if stages["good"] != "signed_registered" || stages["bad"] != "rejected" || stages["unsigned"] != "staged" {
		t.Fatalf("WASM 验签状态分类错误: %v", stages)
	}

	// 4. Eval 目录适配器（解析 pkg/eval.Report JSON）
	evalDir := t.TempDir()
	rep := eval.Report{
		SetName:  "smoke-eval",
		Total:    2,
		Passed:   1,
		Failed:   1,
		PassRate: 0.5,
		AvgScore: 0.5,
		Duration: 20 * time.Millisecond,
		Cases: []eval.CaseReport{
			{ID: "c1", Passed: true, Score: 1, Grades: []eval.GradeResult{{Grader: "contains", Passed: true, Score: 1}}},
			{ID: "c2", Passed: false, Score: 0, Grades: []eval.GradeResult{{Grader: "contains", Passed: false, Score: 0}}},
		},
	}
	raw, err := json.Marshal(rep)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(evalDir, "run1.json"), raw, 0o600); err != nil {
		t.Fatal(err)
	}
	eSvc := NewDirEvalAdapter(evalDir)
	runs, err := eSvc.Runs(ctx)
	if err != nil || len(runs) != 1 || runs[0].SetName != "smoke-eval" || len(runs[0].GraderBreakdown) != 1 {
		t.Fatalf("Eval Runs 异常: runs=%+v err=%v", runs, err)
	}
}
