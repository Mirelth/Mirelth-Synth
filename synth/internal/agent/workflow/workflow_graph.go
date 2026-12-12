// workflow_graph.go — 把工作流的五种模式编译到 StateGraph[S] 上执行。
//
// 编译模型（单一执行内核）：
//   - 顺序/条件/循环/状态机：每个 WorkflowNode 映射为一个状态图节点，节点的
//     全部 Transition 合并为一条条件边；路由器按原语义选择「首个满足条件的
//     后继」，无可选后继时返回空串终止。条件分支的 node.Condition 跳过、
//     循环的 LoopEndNode 提前结束、状态机的 state_transition 事件都在节点
//     包装层复现。
//   - 并行 fork/join：ParallelNode 映射为透传节点 + 多条静态出边（状态图并发
//     扇出）；每个分支节点在返回状态时自行加上 "{节点ID}_{键}" 前缀（错误写
//     "{节点ID}_error"），MergeFunc 只做确定性并集，因此合并结果与原实现
//     按完成顺序收集的 map 完全一致（前缀互不冲突）。分支节点的后继取
//     「各分支后继的并集」，按字典序取第一个——原实现在并集里随机取一个，
//     本实现固定为其一个合法取值。
//
// 状态约束：StateGraph 需要状态可 JSON 往返（并发分支隔离与 checkpoint 都
// 依赖它），因此节点间流转的 map[string]any 必须可序列化。初始输入与每个
// 节点输出都会被显式检查；不可序列化时返回 ErrStateNotSerializable，不做
// 静默降级。JSON 往返会把数字统一为 float64 等 JSON 原生类型，这是该执行
// 内核的既有语义（stategraph 包文档已声明）。
package workflow

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"sync"
	"sync/atomic"

	"github.com/Mirelth/Mirelth-Synth/v8/synth/internal/agent/stategraph"
)

// ErrStateNotSerializable 表示工作流状态无法经 JSON 往返，无法在
// StateGraph 上执行（并发分支隔离依赖 JSON 状态副本）。
var ErrStateNotSerializable = errors.New("workflow: state is not JSON-serializable")

// ErrUnsupportedTopology 表示工作流拓扑无法对应到状态图。
// 目前仅用于并行模式：并行分支不能是另一个并行节点，也不能同时属于两个
// 并行分叉（状态图的条件边按节点命名，无法表达来源分叉）。
var ErrUnsupportedTopology = errors.New("workflow: unsupported topology for stategraph compilation")

// wfState 是编译后状态图的状态类型：节点间流转的输入/输出键值对。
type wfState map[string]any

// workflowRunSeq 为每次 Execute 生成唯一的 runID（状态图要求非空）。
var workflowRunSeq atomic.Int64

// workflowRun 是一次 Execute 的编译产物与运行期共享状态。
type workflowRun struct {
	w     *WorkflowExecution
	mode  WorkflowType
	graph *stategraph.Graph[wfState]

	// 并行模式拓扑：分支节点 -> 所属 fork；fork -> 排序后的下游节点集合。
	branchOf   map[string]string
	branchNext map[string][]string

	mu      sync.Mutex
	failure error
	halted  map[string]bool

	// iterations 是循环/状态机的节点访问计数，仅由单分支节点函数串行写入
	// （这两种模式不支持并行扇出），Run 返回后由 Execute 读取。
	iterations int
}

// executeGraph 把当前工作流编译为状态图并执行一次。
func (w *WorkflowExecution) executeGraph(ctx context.Context, input map[string]any) error {
	// 未设置起始节点：与原实现一致，不执行任何节点并正常完成。
	if w.startNodeID == "" {
		return nil
	}
	if err := ensureSerializable("initial input", input); err != nil {
		return err
	}

	run, err := newWorkflowRun(w)
	if err != nil {
		return err
	}

	runID := fmt.Sprintf("workflow-%d", workflowRunSeq.Add(1))
	_, runErr := run.graph.Run(ctx, runID, wfState(input))

	if failure := run.failureError(); failure != nil {
		return failure
	}
	if runErr != nil {
		return runErr
	}

	if run.mode == LoopWorkflow && w.result != nil && w.result.Metrics != nil {
		w.result.Metrics.Iterations.Store(int64(run.iterations))
	}
	return nil
}

// newWorkflowRun 按工作流类型编译状态图。
func newWorkflowRun(w *WorkflowExecution) (*workflowRun, error) {
	run := &workflowRun{
		w:          w,
		mode:       w.config.Type,
		branchOf:   make(map[string]string),
		branchNext: make(map[string][]string),
		halted:     make(map[string]bool),
	}

	graphName := w.config.Name
	if graphName == "" {
		graphName = "workflow"
	}
	run.graph = stategraph.New[wfState]("workflow:" + graphName)
	run.graph.WithMerge(run.mergeBranches)

	nodeIDs := make([]string, 0, len(w.nodes))
	for id := range w.nodes {
		nodeIDs = append(nodeIDs, id)
	}
	sort.Strings(nodeIDs)

	forkIDs, err := run.planParallelTopology(nodeIDs)
	if err != nil {
		return nil, err
	}

	for _, id := range nodeIDs {
		node := w.nodes[id]
		switch {
		case run.mode == ParallelForkJoin && node.Type == ParallelNode:
			run.addForkNode(node)
		case run.branchOf[id] != "":
			run.addBranchNode(node)
		default:
			run.addSequentialNode(node)
		}
	}
	run.addStubNodes(nodeIDs)

	run.graph.SetEntry(w.startNodeID)
	run.graph.WithMaxSteps(run.executionBudget(len(forkIDs)))
	return run, nil
}

// planParallelTopology 解析并行模式的分叉/分支/下游关系。
func (r *workflowRun) planParallelTopology(nodeIDs []string) ([]string, error) {
	if r.mode != ParallelForkJoin {
		return nil, nil
	}

	var forks []string
	for _, id := range nodeIDs {
		if r.w.nodes[id].Type == ParallelNode {
			forks = append(forks, id)
		}
	}

	for _, forkID := range forks {
		children := r.existingChildren(forkID)
		next := make(map[string]struct{})
		for _, trans := range r.w.transitions[forkID] {
			// 与 executeParallelForkJoin 一致：下游取「分叉的各直接后继节点
			// 的转换目标」之并集，不区分条件。
			for _, childTrans := range r.w.transitions[trans.To] {
				next[childTrans.To] = struct{}{}
			}
		}

		for _, childID := range children {
			if r.w.nodes[childID].Type == ParallelNode {
				return nil, fmt.Errorf("%w: parallel node %q cannot be a branch of parallel node %q",
					ErrUnsupportedTopology, childID, forkID)
			}
			if owner, exists := r.branchOf[childID]; exists {
				return nil, fmt.Errorf("%w: node %q is a branch of both %q and %q",
					ErrUnsupportedTopology, childID, owner, forkID)
			}
			r.branchOf[childID] = forkID
		}
		r.branchNext[forkID] = sortedUnique(next)
	}
	return forks, nil
}

// existingChildren 返回 fork 的直接后继中真实存在的节点（原实现跳过缺失节点）。
func (r *workflowRun) existingChildren(forkID string) []string {
	seen := make(map[string]struct{})
	var children []string
	for _, trans := range r.w.transitions[forkID] {
		if _, exists := r.w.nodes[trans.To]; !exists {
			continue
		}
		if _, dup := seen[trans.To]; dup {
			continue
		}
		seen[trans.To] = struct{}{}
		children = append(children, trans.To)
	}
	return children
}

// executionBudget 计算状态图的节点执行预算：保证原实现的循环/状态机上限
// 先于状态图兜底生效，同时给并行 fork 的透传节点留出余量。
func (r *workflowRun) executionBudget(forkCount int) int {
	return r.maxIterations() + len(r.w.nodes) + forkCount + 4
}

func (r *workflowRun) maxIterations() int {
	if r.w.config.MaxIterations > 0 {
		return r.w.config.MaxIterations
	}
	return defaultMaxIterations
}

// addSequentialNode 注册顺序类模式的节点及其条件边路由器。
func (r *workflowRun) addSequentialNode(node *WorkflowNode) {
	r.graph.AddNode(node.ID, func(ctx context.Context, state wfState) (wfState, error) {
		return r.runSequentialNode(ctx, node, state)
	})
	r.addTransitionRouter(node)
}

// runSequentialNode 复现各顺序类模式的节点级语义。
func (r *workflowRun) runSequentialNode(ctx context.Context, node *WorkflowNode, state wfState) (wfState, error) {
	input := map[string]any(state)

	switch r.mode {
	case ConditionalWorkflow:
		// 节点级 Condition 不满足时只记 skipped 记录与事件，不执行节点。
		if node.Condition != nil && !r.w.evaluateNodeCondition(node.Condition, input) {
			r.w.recordExecution(node, input, nil, NodeSkipped, 0)
			r.w.emitEvent("node_skipped", node.ID, nil)
			return state, nil
		}
		out, err := r.w.executeNode(ctx, node, input)
		if err != nil {
			if !r.w.config.ErrorHandling.ContinueOnError {
				r.setFailure(err)
				return nil, err
			}
			r.w.emitEvent("node_error_continued", node.ID, map[string]any{"error": err.Error()})
			out = input
		}
		return r.finishState(node.ID, out)

	case LoopWorkflow:
		iteration := r.iterations + 1
		if iteration > r.maxIterations() {
			// 原实现：达到迭代上限后循环正常结束（不报错），Iterations 记为上限。
			r.iterations = r.maxIterations()
			r.w.iterationCount = r.iterations
			r.markHalted(node.ID)
			return state, nil
		}
		r.iterations = iteration
		r.w.iterationCount = iteration

		if node.Type == LoopEndNode && node.Condition != nil && !r.w.evaluateNodeCondition(node.Condition, input) {
			r.markHalted(node.ID)
			return state, nil
		}

		out, err := r.w.executeNode(ctx, node, input)
		if err != nil {
			wrapped := fmt.Errorf("loop iteration %d error: %w", iteration, err)
			r.setFailure(wrapped)
			return nil, wrapped
		}
		r.w.SetVariable("_iteration", iteration)
		r.w.SetVariable("_loop_input", out)
		return r.finishState(node.ID, out)

	case StateMachine:
		r.iterations++
		if r.iterations > r.maxIterations() {
			wrapped := fmt.Errorf("state machine exceeded max iterations (%d), possible infinite loop at state %q",
				r.maxIterations(), node.ID)
			r.setFailure(wrapped)
			return nil, wrapped
		}
		out, err := r.w.executeNode(ctx, node, input)
		if err != nil {
			wrapped := fmt.Errorf("state %s error: %w", node.ID, err)
			r.setFailure(wrapped)
			return nil, wrapped
		}
		r.w.SetVariable("_current_state", node.ID)
		if err := r.w.checkPause(ctx); err != nil {
			r.setFailure(err)
			return nil, err
		}
		return r.finishState(node.ID, out)

	case LinearWorkflow:
		out, err := r.w.executeNode(ctx, node, input)
		if err != nil {
			wrapped := fmt.Errorf("node %s execution error: %w", node.ID, err)
			r.setFailure(wrapped)
			return nil, wrapped
		}
		if err := r.w.checkPause(ctx); err != nil {
			r.setFailure(err)
			return nil, err
		}
		return r.finishState(node.ID, out)

	default: // ParallelForkJoin 的非 fork 节点（线性遍历）
		out, err := r.w.executeNode(ctx, node, input)
		if err != nil {
			r.setFailure(err)
			return nil, err
		}
		return r.finishState(node.ID, out)
	}
}

// addTransitionRouter 为节点的全部转移建立一条条件边。
func (r *workflowRun) addTransitionRouter(node *WorkflowNode) {
	transitions := r.w.transitions[node.ID]
	if len(transitions) == 0 {
		return
	}

	targets := make([]string, 0, len(transitions))
	seen := make(map[string]struct{}, len(transitions))
	for _, trans := range transitions {
		if _, dup := seen[trans.To]; dup {
			continue
		}
		seen[trans.To] = struct{}{}
		targets = append(targets, trans.To)
	}

	r.graph.AddConditionalEdge(node.ID, func(state wfState) string {
		if r.isHalted(node.ID) {
			return ""
		}
		input := map[string]any(state)
		for _, trans := range transitions {
			if !r.transitionMatches(trans, input) {
				continue
			}
			switch r.mode {
			case ConditionalWorkflow:
				if r.w.result != nil && r.w.result.Metrics != nil {
					r.w.result.Metrics.BranchesTaken.Add(1)
				}
			case StateMachine:
				r.w.emitEvent("state_transition", node.ID, map[string]any{
					"from": node.ID,
					"to":   trans.To,
				})
			}
			return trans.To
		}
		return ""
	}, targets...)
}

// transitionMatches 复现各模式「首个满足条件的转换」判定。
func (r *workflowRun) transitionMatches(trans *Transition, input map[string]any) bool {
	if r.mode == ConditionalWorkflow {
		if trans.Condition == nil || trans.Condition.Type == "always" {
			return true
		}
	}
	return r.w.evaluateTransitionCondition(trans, input)
}

// addForkNode 注册并行分叉节点：透传状态 + 静态出边（状态图并发扇出）。
func (r *workflowRun) addForkNode(node *WorkflowNode) {
	children := r.existingChildren(node.ID)
	if len(children) == 0 {
		// 无真实子节点时原实现的合并输出为空 map；下游仍按并集路由。
		r.graph.AddNode(node.ID, func(_ context.Context, _ wfState) (wfState, error) {
			return wfState(map[string]any{}), nil
		})
		if next := r.branchNext[node.ID]; len(next) > 0 {
			r.graph.AddConditionalEdge(node.ID, func(wfState) string { return next[0] }, next...)
		}
		return
	}
	r.graph.AddNode(node.ID, func(_ context.Context, state wfState) (wfState, error) {
		return state, nil
	})
	for _, child := range children {
		r.graph.AddEdge(node.ID, child)
	}
}

// addBranchNode 注册并行分支节点：错误降级为 "{节点ID}_error" 键，输出加前缀。
func (r *workflowRun) addBranchNode(node *WorkflowNode) {
	next := r.branchNext[r.branchOf[node.ID]]
	r.graph.AddNode(node.ID, func(ctx context.Context, state wfState) (wfState, error) {
		out, err := r.w.executeNode(ctx, node, map[string]any(state))
		prefixed := make(map[string]any)
		if err != nil {
			prefixed[node.ID+"_error"] = err.Error()
		}
		for k, v := range out {
			prefixed[node.ID+"_"+k] = v
		}
		if err := ensureSerializable("node "+node.ID+" output", prefixed); err != nil {
			r.setFailure(err)
			return nil, err
		}
		return wfState(prefixed), nil
	})
	if len(next) > 0 {
		r.graph.AddConditionalEdge(node.ID, func(wfState) string { return next[0] }, next...)
	}
}

// mergeBranches 合并并发分支的状态：只做键并集，分支前缀已在分支节点内完成。
// base（超步前状态）与原实现一致不参与合并。
func (r *workflowRun) mergeBranches(_ wfState, branches []stategraph.NodeResult[wfState]) (wfState, error) {
	merged := make(map[string]any)
	for _, branch := range branches {
		for k, v := range branch.State {
			merged[k] = v
		}
	}
	return wfState(merged), nil
}

// addStubNodes 为指向不存在节点的转移补占位节点：只有被真正走到时才报错，
// 保持「不可达的悬空转移不影响执行」的原语义。
func (r *workflowRun) addStubNodes(nodeIDs []string) {
	stubs := make(map[string]struct{})
	for _, id := range nodeIDs {
		for _, trans := range r.w.transitions[id] {
			if _, exists := r.w.nodes[trans.To]; !exists {
				stubs[trans.To] = struct{}{}
			}
		}
	}

	format := "node not found: %s"
	if r.mode == StateMachine {
		format = "state not found: %s"
	}
	for id := range stubs {
		id := id
		r.graph.AddNode(id, func(_ context.Context, state wfState) (wfState, error) {
			err := fmt.Errorf(format, id)
			r.setFailure(err)
			return state, err
		})
	}
}

// finishState 校验节点输出可 JSON 序列化后作为下一超步状态。
func (r *workflowRun) finishState(nodeID string, out map[string]any) (wfState, error) {
	if err := ensureSerializable("node "+nodeID+" output", out); err != nil {
		r.setFailure(err)
		return nil, err
	}
	return wfState(out), nil
}

// ===== 运行期共享状态（节点函数可能并发执行） =====

func (r *workflowRun) setFailure(err error) {
	r.mu.Lock()
	if r.failure == nil {
		r.failure = err
	}
	r.mu.Unlock()
}

func (r *workflowRun) failureError() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.failure
}

func (r *workflowRun) markHalted(nodeID string) {
	r.mu.Lock()
	r.halted[nodeID] = true
	r.mu.Unlock()
}

func (r *workflowRun) isHalted(nodeID string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.halted[nodeID]
}

// ensureSerializable 显式检查值能否经 JSON 往返（StateGraph 的硬约束）。
func ensureSerializable(label string, value any) error {
	if _, err := json.Marshal(value); err != nil {
		return fmt.Errorf("%w: %s: %v", ErrStateNotSerializable, label, err)
	}
	return nil
}

// sortedUnique 返回集合的字典序切片。
func sortedUnique(set map[string]struct{}) []string {
	out := make([]string, 0, len(set))
	for k := range set {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
