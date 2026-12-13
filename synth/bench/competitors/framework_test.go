package competitors

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"go/build"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func TestScenarioValidate(t *testing.T) {
	if err := ReferenceScenario().Validate(); err != nil {
		t.Fatalf("参考场景应合法: %v", err)
	}
	cases := []Scenario{
		{ConcurrentSessions: 0, TurnsPerSession: 1, Prompt: "x"},
		{ConcurrentSessions: 1, TurnsPerSession: 0, Prompt: "x"},
		{ConcurrentSessions: 1, TurnsPerSession: 1},
	}
	for _, sc := range cases {
		if err := sc.Validate(); err == nil {
			t.Errorf("非法场景未被拒绝: %+v", sc)
		}
	}
}

func TestMarshalResultFixedOrderAndDeterminism(t *testing.T) {
	result := Result{
		SchemaVersion: SchemaVersion,
		Framework:     "synth",
		Scenario:      Scenario{ConcurrentSessions: 2, TurnsPerSession: 1, Prompt: "p"},
		Metrics: Metrics{
			ColdStartUS:            100,
			ColdStartScope:         ColdStartScope,
			PeakRSSBytes:           1024,
			RSSSource:              "test",
			ReActOverheadUSPerTurn: 10,
			WASMInstantiateUS:      5,
			WASMInstantiateSamples: 100,
			BinaryBytes:            4096,
			WallTimeUS:             200,
			Sessions:               2,
			Turns:                  2,
			SessionsPerSecond:      10,
		},
		Notes: []string{"n1", "n2"},
	}
	first, err := MarshalResult(result)
	if err != nil {
		t.Fatal(err)
	}
	second, err := MarshalResult(result)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(first, second) {
		t.Fatal("同一结果的序列化输出不稳定")
	}

	keys := []string{`"schema_version"`, `"framework"`, `"scenario"`, `"metrics"`, `"notes"`}
	last := -1
	for _, key := range keys {
		idx := strings.Index(string(first), key)
		if idx < 0 {
			t.Fatalf("输出缺少字段 %s", key)
		}
		if idx <= last {
			t.Fatalf("字段顺序不符：%s 出现在错误位置", key)
		}
		last = idx
	}

	var decoded Result
	if err := json.Unmarshal(first, &decoded); err != nil {
		t.Fatalf("结果不可解码: %v", err)
	}
	if err := decoded.Validate(); err != nil {
		t.Fatalf("结果不自洽: %v", err)
	}
}

func TestBuiltinRegistry(t *testing.T) {
	reg := Builtin()
	names := reg.Names()
	want := []string{"adk-go", "eino", "genkit-go", "synth"}
	if len(names) != len(want) {
		t.Fatalf("臂数量=%d，期望 %d（%v）", len(names), len(want), names)
	}
	for i := range want {
		if names[i] != want[i] {
			t.Fatalf("Names()=%v，期望 %v", names, want)
		}
	}

	for _, name := range []string{"eino", "adk-go", "genkit-go"} {
		arm, ok := reg.Lookup(name)
		if !ok {
			t.Fatalf("缺少竞品臂 %s", name)
		}
		if _, err := Run(context.Background(), arm, ReferenceScenario()); !errors.Is(err, ErrNotApproved) {
			t.Fatalf("%s 臂应返回 ErrNotApproved，实际 %v", name, err)
		}
	}

	synthArm, ok := reg.Lookup("synth")
	if !ok || synthArm.Name() != "synth" {
		t.Fatal("缺少 synth 臂")
	}
}

func TestAdapterSpecs(t *testing.T) {
	specs := AdapterSpecs()
	if len(specs) != 3 {
		t.Fatalf("竞品接入规格数量=%d，期望 3", len(specs))
	}
	for _, spec := range specs {
		if spec.Name == "" || spec.ImportPath == "" || spec.BuildTag == "" {
			t.Errorf("接入规格缺少必填项: %+v", spec)
		}
		if len(spec.Requires) == 0 || len(spec.Steps) == 0 {
			t.Errorf("接入规格缺少 require 或步骤: %+v", spec)
		}
		if !strings.Contains(spec.Approval, "§2.2") {
			t.Errorf("%s 未声明 AGENTS.md §2.2 审批要求: %q", spec.Name, spec.Approval)
		}
		if spec.Status != "pending-approval" {
			t.Errorf("%s 状态=%q，期望 pending-approval", spec.Name, spec.Status)
		}
	}
}

// TestNoCompetitorFrameworkImports 守住「不得为了跑分偷偷引入依赖」：
// 当前构建（默认无 tag）会编译的全部 .go 源文件，其 import 声明都不得
// 出现竞品框架路径。
//
// 用 go/build.MatchFile 按当前构建约束过滤：按 ADAPTERS.md 新增的
// `//go:build bench_eino` 等文件在默认构建下不参与编译，因此不会被误判，
// 保证「批准后加文件」与「默认构建仍绿」不冲突。只解析 import 声明，
// 避免把常量/文档里的路径字样误判为依赖。
func TestNoCompetitorFrameworkImports(t *testing.T) {
	forbidden := []string{
		"cloudwego/eino",
		"google.golang.org/adk",
		"firebase/genkit",
	}
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	checked := 0
	for _, entry := range entries {
		if entry.IsDir() || filepath.Ext(entry.Name()) != ".go" {
			continue
		}
		matches, err := build.Default.MatchFile(".", entry.Name())
		if err != nil {
			t.Fatalf("判断 %s 的构建约束失败: %v", entry.Name(), err)
		}
		if !matches {
			continue
		}
		checked++
		file, err := parser.ParseFile(token.NewFileSet(), entry.Name(), nil, parser.ImportsOnly)
		if err != nil {
			t.Fatalf("解析 %s 失败: %v", entry.Name(), err)
		}
		for _, imp := range file.Imports {
			path, err := strconv.Unquote(imp.Path.Value)
			if err != nil {
				t.Fatalf("解析 %s 的 import 路径失败: %v", entry.Name(), err)
			}
			for _, bad := range forbidden {
				if strings.Contains(path, bad) {
					t.Errorf("%s import 了竞品框架 %q：默认构建会因缺依赖失败，须走 AGENTS.md §2.2 审批",
						entry.Name(), path)
				}
			}
		}
	}
	if checked == 0 {
		t.Fatal("未匹配到任何当前构建文件，守卫失效")
	}
}
