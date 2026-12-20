// Package stategraph 提供有环状态图（StateGraph[S]）执行引擎。
//
// 能力边界：
//   - 静态边、条件边（func(S) string，返回值必须已在声明目标集合内，空串表示终止）、
//     条件扇出边（func(S) []string，多个目标可同时命中，空切片表示终止）、
//     循环边（由 max-steps 保护）；
//   - 并发扇出：一个节点声明多条出边时，同层分支并发执行；合并按节点名固定
//     排序后进行，保证结果与 map 迭代顺序无关；
//   - 节点中断：节点返回 *Interrupt 时落盘 checkpoint（复用 internal/persist
//     既有 CheckpointStore 接口），暴露 PendingInterrupt，可经 Resume 续跑；
//   - Time-Travel：按 runID 列历史 checkpoint，从任一 checkpoint Fork 到新 run
//     回放，原 run 的 checkpoint 不被改写。
//
// 状态约束：S 必须可 JSON 序列化（checkpoint 持久化与状态隔离都依赖 JSON
// 往返）。每个超步执行前引擎都会对 base 状态做一次快照，多分支时每个分支再
// 各取一份副本，因此节点对入参的原地修改不会污染超步前状态或其它分支。
// 合并函数必须自行决定分支结果的落盘顺序语义（引擎保证输入按节点名字典序
// 排列）。
package stategraph

import (
	"context"
	"errors"
	"fmt"
	"sort"

	"github.com/Mirelth/Mirelth-Synth/v9/synth/internal/persist"
)

// DefaultMaxSteps 是未显式配置时的节点执行预算上限。
const DefaultMaxSteps = 50

var (
	// ErrGraphNoNodes 表示图中没有任何节点。
	ErrGraphNoNodes = errors.New("stategraph: graph has no nodes")
	// ErrGraphNameEmpty 表示图名为空（图名写入 checkpoint，用于恢复时校验）。
	ErrGraphNameEmpty = errors.New("stategraph: graph name is empty")
	// ErrEntryUnset 表示未设置入口节点。
	ErrEntryUnset = errors.New("stategraph: entry node is not set")
	// ErrNodeNotFound 表示引用了不存在的节点。
	ErrNodeNotFound = errors.New("stategraph: node not found")
	// ErrNodeDuplicate 表示同名节点被重复声明。
	ErrNodeDuplicate = errors.New("stategraph: duplicate node")
	// ErrNodeNameEmpty 表示节点名为空。
	ErrNodeNameEmpty = errors.New("stategraph: node name is empty")
	// ErrNodeNil 表示节点函数为 nil。
	ErrNodeNil = errors.New("stategraph: node function is nil")
	// ErrNodePanic 表示节点执行时 panic（已恢复为错误，避免击穿进程）。
	ErrNodePanic = errors.New("stategraph: node panicked")
	// ErrEdgeEmpty 表示边端点为空。
	ErrEdgeEmpty = errors.New("stategraph: edge endpoint is empty")
	// ErrConditionalNoTargets 表示条件边未声明目标。
	ErrConditionalNoTargets = errors.New("stategraph: conditional edge has no targets")
	// ErrConditionalTargetMissing 表示条件边目标不是已声明节点。
	ErrConditionalTargetMissing = errors.New("stategraph: conditional edge target is not a node")
	// ErrRouterNil 表示条件边路由器为 nil。
	ErrRouterNil = errors.New("stategraph: conditional edge router is nil")
	// ErrRouterTargetUnknown 表示路由器返回值不在声明目标集合内。
	ErrRouterTargetUnknown = errors.New("stategraph: router returned undeclared target")
	// ErrMergeRequired 表示扇出缺少合并函数。
	ErrMergeRequired = errors.New("stategraph: fan-out requires a merge function")
	// ErrMaxStepsExceeded 表示节点执行次数超过 max-steps 保护上限。
	ErrMaxStepsExceeded = errors.New("stategraph: max steps exceeded")
	// ErrCheckpointStoreRequired 表示需要持久化但没有配置 CheckpointStore。
	ErrCheckpointStoreRequired = errors.New("stategraph: checkpoint store required")
	// ErrRunIDEmpty 表示 runID 为空。
	ErrRunIDEmpty = errors.New("stategraph: run id is empty")
	// ErrCheckpointIDEmpty 表示 checkpoint ID 为空。
	ErrCheckpointIDEmpty = errors.New("stategraph: checkpoint id is empty")
	// ErrInvalidPayload 表示中断附带的 Payload 不是合法 JSON。
	ErrInvalidPayload = errors.New("stategraph: interrupt payload is not valid JSON")
	// ErrForkRunExists 表示 Fork 目标 runID 已有历史（会覆盖/混淆历史）。
	ErrForkRunExists = errors.New("stategraph: fork run id already has history")
	// ErrDecisionNodeNotPending 表示定向决定指向的节点不在当前 pending 集合内。
	ErrDecisionNodeNotPending = errors.New("stategraph: decision target is not a pending node")
	// ErrResumeNotInterrupted 表示 Resume 的 checkpoint 不是 interrupt 状态。
	ErrResumeNotInterrupted = errors.New("stategraph: checkpoint is not interrupted")
	// ErrForkSameRun 表示 Fork 的新 runID 与源 run 相同（会污染源 run 历史）。
	ErrForkSameRun = errors.New("stategraph: fork run id equals source run id")
	// ErrNotStateGraphCheckpoint 表示该 checkpoint 不含状态图快照。
	ErrNotStateGraphCheckpoint = errors.New("stategraph: not a state graph checkpoint")
	// ErrCheckpointVersionUnsupported 表示状态图快照版本不受支持。
	ErrCheckpointVersionUnsupported = errors.New("stategraph: checkpoint version unsupported")
	// ErrGraphMismatch 表示 checkpoint 属于另一张图（图名不一致）。
	ErrGraphMismatch = errors.New("stategraph: checkpoint graph mismatch")
	// ErrCheckpointStatusUnknown 表示 checkpoint 状态字段无法识别。
	ErrCheckpointStatusUnknown = errors.New("stategraph: checkpoint status unknown")
)

// NodeFunc 是状态图节点。返回 *Interrupt（可直接返回或经 fmt.Errorf("%w")
// 包装）表示请求人工审批而中断。
type NodeFunc[S any] func(ctx context.Context, state S) (S, error)

// Router 是条件边路由器：入参是该节点执行后的状态，返回目标节点名。
// 返回空串表示该条件边不产生后继（可用于提前终止）。
type Router[S any] func(state S) string

// FanOutRouter 是条件扇出路由器：入参是该节点执行后的状态，返回目标节点名
// 集合。集合中的每个目标都会进入下一超步（同时命中时并发执行，因此需要合并
// 函数）；空切片或 nil 表示不产生后继，空字符串元素被忽略。
type FanOutRouter[S any] func(state S) []string

// MergeFunc 把同一超步内并发分支的结果合并回状态。
// branches 按节点名字典序固定排序；base 是超步开始前的状态。
type MergeFunc[S any] func(base S, branches []NodeResult[S]) (S, error)

// NodeResult 是单个分支节点的执行结果。
type NodeResult[S any] struct {
	Node  string
	State S
}

// RunStatus 是运行/检查点状态。
type RunStatus string

const (
	// RunStatusRunning 表示运行中（超步边界的可回放检查点）。
	RunStatusRunning RunStatus = "running"
	// RunStatusInterrupted 表示等待人工审批。
	RunStatusInterrupted RunStatus = "interrupted"
	// RunStatusCompleted 表示已正常结束。
	RunStatusCompleted RunStatus = "completed"
)

// conditionalEdge 是节点上的条件边声明。router 与 fanRouter 至多一个非 nil：
// 前者为单目标条件边，后者为条件扇出边。
type conditionalEdge[S any] struct {
	router    Router[S]
	fanRouter FanOutRouter[S]
	targets   []string
}

// next 计算条件边的后继节点集合（未做声明集合校验）。
func (c *conditionalEdge[S]) next(state S) []string {
	if c.fanRouter != nil {
		return c.fanRouter(state)
	}
	to := c.router(state)
	if to == "" {
		return nil
	}
	return []string{to}
}

// Graph 是有环状态图定义与执行入口。构建方法返回自身以支持链式声明；
// Graph 在编译后是只读的，可被并发用于多个 run（每个 run 的状态互相隔离）。
type Graph[S any] struct {
	name        string
	nodes       map[string]NodeFunc[S]
	edges       map[string][]string
	conds       map[string]*conditionalEdge[S]
	dups        []string
	entry       string
	maxSteps    int
	merge       MergeFunc[S]
	store       persist.CheckpointStore
	stepChecks  bool
	onInterrupt func(PendingInterrupt)
}

// New 创建一个状态图；name 会写入 checkpoint，Resume/Fork 时用于校验图身份。
func New[S any](name string) *Graph[S] {
	return &Graph[S]{
		name:       name,
		nodes:      make(map[string]NodeFunc[S]),
		edges:      make(map[string][]string),
		conds:      make(map[string]*conditionalEdge[S]),
		maxSteps:   DefaultMaxSteps,
		stepChecks: true,
	}
}

// AddNode 声明节点。同名节点重复声明会让 Validate 返回 ErrNodeDuplicate。
func (g *Graph[S]) AddNode(name string, fn NodeFunc[S]) *Graph[S] {
	if _, exists := g.nodes[name]; exists {
		g.dups = append(g.dups, name)
		return g
	}
	g.nodes[name] = fn
	return g
}

// SetEntry 设置入口节点。
func (g *Graph[S]) SetEntry(name string) *Graph[S] {
	g.entry = name
	return g
}

// AddEdge 声明静态边；重复声明同一端点会被去重（避免重复执行）。
func (g *Graph[S]) AddEdge(from, to string) *Graph[S] {
	if from == "" || to == "" {
		g.edges[from] = append(g.edges[from], to)
		return g
	}
	for _, existing := range g.edges[from] {
		if existing == to {
			return g
		}
	}
	g.edges[from] = append(g.edges[from], to)
	return g
}

// AddConditionalEdge 声明条件边。targets 是允许的返回值集合（用于编译期校验）；
// 同一节点多次声明时保留最后一次（文档化覆盖语义）。
func (g *Graph[S]) AddConditionalEdge(from string, router Router[S], targets ...string) *Graph[S] {
	g.conds[from] = &conditionalEdge[S]{router: router, targets: append([]string{}, targets...)}
	return g
}

// AddConditionalFanOutEdge 声明条件扇出边：router 返回的每个目标都会进入下一
// 超步，多个目标同时命中时并发执行（需要 WithMerge）。targets 是允许的返回值
// 集合（用于编译期校验），空切片不代表合法返回值——空切片/nil 表示终止。
// 同一节点多次声明（含与 AddConditionalEdge 混用）时保留最后一次。
func (g *Graph[S]) AddConditionalFanOutEdge(from string, router FanOutRouter[S], targets ...string) *Graph[S] {
	g.conds[from] = &conditionalEdge[S]{fanRouter: router, targets: append([]string{}, targets...)}
	return g
}

// WithMerge 设置并发分支的确定性合并函数。声明了扇出（同一节点多条出边）时必填。
func (g *Graph[S]) WithMerge(fn MergeFunc[S]) *Graph[S] {
	g.merge = fn
	return g
}

// WithMaxSteps 设置节点执行预算上限（按节点执行次数计，含并发分支与重放）；
// n <= 0 时忽略，保持默认值。
func (g *Graph[S]) WithMaxSteps(n int) *Graph[S] {
	if n > 0 {
		g.maxSteps = n
	}
	return g
}

// WithCheckpointStore 配置 checkpoint 存储。超步边界 running 检查点默认开启，
// 与 WithStepCheckpoints 的调用顺序无关（后者不再被本方法重置）。
func (g *Graph[S]) WithCheckpointStore(store persist.CheckpointStore) *Graph[S] {
	g.store = store
	return g
}

// WithStepCheckpoints 控制是否在每个超步边界写 running 检查点，可与
// WithCheckpointStore 任意顺序调用。interrupt / completed 检查点不受此开关
// 影响（持久化 HITL 是硬语义）。
func (g *Graph[S]) WithStepCheckpoints(enabled bool) *Graph[S] {
	g.stepChecks = enabled
	return g
}

// WithOnInterrupt 注册中断回调（按待审批节点的字典序同步调用）。
func (g *Graph[S]) WithOnInterrupt(fn func(PendingInterrupt)) *Graph[S] {
	g.onInterrupt = fn
	return g
}

// Validate 编译期校验：节点、入口、边端点、条件边目标与扇出合并函数。
func (g *Graph[S]) Validate() error {
	if len(g.nodes) == 0 {
		return ErrGraphNoNodes
	}
	if g.name == "" {
		return ErrGraphNameEmpty
	}
	for name, fn := range g.nodes {
		if name == "" {
			return ErrNodeNameEmpty
		}
		if fn == nil {
			return fmt.Errorf("%w: %q", ErrNodeNil, name)
		}
	}
	if len(g.dups) > 0 {
		return fmt.Errorf("%w: %q", ErrNodeDuplicate, g.dups[0])
	}
	if g.entry == "" {
		return ErrEntryUnset
	}
	if _, ok := g.nodes[g.entry]; !ok {
		return fmt.Errorf("%w: entry %q", ErrNodeNotFound, g.entry)
	}

	for from, targets := range g.edges {
		if _, ok := g.nodes[from]; !ok {
			return fmt.Errorf("%w: edge source %q", ErrNodeNotFound, from)
		}
		for _, to := range targets {
			if from == "" || to == "" {
				return fmt.Errorf("%w: %q -> %q", ErrEdgeEmpty, from, to)
			}
			if _, ok := g.nodes[to]; !ok {
				return fmt.Errorf("%w: edge %q -> %q", ErrNodeNotFound, from, to)
			}
		}
	}

	for from, cond := range g.conds {
		if _, ok := g.nodes[from]; !ok {
			return fmt.Errorf("%w: conditional edge source %q", ErrNodeNotFound, from)
		}
		if cond.router == nil && cond.fanRouter == nil {
			return fmt.Errorf("%w: node %q", ErrRouterNil, from)
		}
		if len(cond.targets) == 0 {
			return fmt.Errorf("%w: node %q", ErrConditionalNoTargets, from)
		}
		for _, to := range cond.targets {
			if _, ok := g.nodes[to]; !ok {
				return fmt.Errorf("%w: node %q target %q", ErrConditionalTargetMissing, from, to)
			}
		}
	}

	// 编译期拦截必然扇出却未声明合并函数的图（运行时仍保留兜底错误）。
	if g.merge == nil {
		for name := range g.nodes {
			branches := len(g.edges[name])
			if g.conds[name] != nil {
				branches++
			}
			if branches > 1 {
				return fmt.Errorf("%w: node %q declares %d branches", ErrMergeRequired, name, branches)
			}
		}
	}
	return nil
}

// nextFrontier 根据本超步结果计算下一超步节点集合（去重 + 字典序排序）。
func (g *Graph[S]) nextFrontier(results []NodeResult[S]) ([]string, error) {
	set := make(map[string]struct{})
	for _, r := range results {
		for _, to := range g.edges[r.Node] {
			set[to] = struct{}{}
		}
		if cond := g.conds[r.Node]; cond != nil {
			next := cond.next(r.State)
			for _, to := range next {
				// 空字符串在扇出返回集合中表示「该元素不产生后继」。
				if to == "" {
					continue
				}
				declared := false
				for _, candidate := range cond.targets {
					if candidate == to {
						declared = true
						break
					}
				}
				if !declared {
					return nil, fmt.Errorf("%w: node %q returned %q (declared %v)", ErrRouterTargetUnknown, r.Node, to, cond.targets)
				}
				set[to] = struct{}{}
			}
		}
	}
	return sortedKeys(set), nil
}

// sortedKeys 返回 map 键的字典序切片（消除 map 迭代顺序的非确定性）。
func sortedKeys(set map[string]struct{}) []string {
	out := make([]string, 0, len(set))
	for k := range set {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
