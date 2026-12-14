// dag_graph.go — 把 DAG 编译到 StateGraph[dagState] 上执行。
//
// 编译模型（单一执行内核）：
//   - 每个 DAGNode 映射为一个状态图节点；节点函数复用 executeWithRetry
//     （RetryPolicy / hooks / OnRetry 语义不变）；
//   - 每个 DAG 边都由源节点的一条条件扇出边表达：路由器在源节点完成后评估
//     一次入边条件（源节点被跳过或失败时不调用用户条件，直接判为不活跃），
//     并在目标节点的全部入边源都已判定后把目标放进下一超步；
//   - 目标节点执行时读取缓存的入边活跃标记：有入边但没有任何活跃入边 → 记
//     Skipped（与旧实现逐条一致），否则正常执行；
//   - 多根节点通过合成入口节点扇出；同一轮就绪的节点由状态图在同一超步并发
//     执行，合并函数按节点名字典序接收分支结果（DAG 状态不承载业务数据，
//     合并只回传超步前状态）。
//
// 状态约束：StateGraph 要求状态可 JSON 往返，而 *DAGNodeResult 含 error 字段
// 无法 JSON 往返，因此节点结果、执行顺序与计数都保存在 dagRun 的共享表里，
// 图状态 dagState 只是空结构体。共享表由 r.mu 保护（同一超步内多个节点函数
// 并发写入）。
package dag

import (
	"context"
	"fmt"
	"maps"
	"sort"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Mirelth/Mirelth-Synth/v8/synth/internal/agent/hooks"
	"github.com/Mirelth/Mirelth-Synth/v8/synth/internal/agent/stategraph"
)

// dagNodeSnapshot 是可 JSON 往返的 DAG 节点执行快照，随 StateGraph 状态流转。
type dagNodeSnapshot struct {
	NodeID     string `json:"node_id"`
	Output     string `json:"output,omitempty"`
	ErrorMsg   string `json:"error_msg,omitempty"`
	Skipped    bool   `json:"skipped,omitempty"`
	DurationNS int64  `json:"duration_ns,omitempty"`
	Retries    int    `json:"retries,omitempty"`
}

// dagState 是编译后状态图的真实状态类型（支持 JSON 往返与检查点持久化）。
// 原始 Go error 仍保留在 dagRun.result 中以维持 errors.Is 语义。
type dagState struct {
	Nodes map[string]dagNodeSnapshot `json:"nodes,omitempty"`
	Order []string                   `json:"order,omitempty"`
}

// dagRunSeq 为每次 Run 生成唯一 runID（状态图要求非空且隔离 checkpoint 历史）。
var dagRunSeq atomic.Int64

// dagRun 是一次 Run 的编译产物与运行期共享状态。
type dagRun struct {
	workflow *DAGWorkflow
	ctx      context.Context
	input    string
	hooks    hooks.Hooks
	nodes    map[string]*DAGNode
	edges    []DAGEdge
	in       map[string][]int // 节点 -> 入边下标
	out      map[string][]int // 节点 -> 出边下标
	active   []bool           // 与 edges 等长：条件边是否活跃（无条件边恒为 true）

	mu     sync.Mutex
	result *DAGResult
}

// runOnGraph 快照当前定义、编译为状态图并执行一次。
func (d *DAGWorkflow) runOnGraph(ctx context.Context, input string) (*DAGResult, error) {
	d.mu.RLock()
	nodes := make(map[string]*DAGNode, len(d.nodes))
	maps.Copy(nodes, d.nodes)
	edges := make([]DAGEdge, len(d.edges))
	copy(edges, d.edges)
	h := d.hooks
	workflowName := d.name
	d.mu.RUnlock()

	start := time.Now()

	r := &dagRun{
		workflow: d,
		ctx:      ctx,
		input:    input,
		hooks:    h,
		nodes:    nodes,
		edges:    edges,
		in:       make(map[string][]int, len(nodes)),
		out:      make(map[string][]int, len(nodes)),
		active:   make([]bool, len(edges)),
		result: &DAGResult{
			NodeResults: make(map[string]*DAGNodeResult, len(nodes)),
			Order:       make([]string, 0, len(nodes)),
			TotalNodes:  len(nodes),
		},
	}
	for id := range nodes {
		r.in[id] = nil
		r.out[id] = nil
	}
	for i := range edges {
		r.out[edges[i].From] = append(r.out[edges[i].From], i)
		r.in[edges[i].To] = append(r.in[edges[i].To], i)
	}

	var runErr error
	if len(nodes) > 0 {
		graph := r.compile(workflowName)
		// 取消语义与旧实现一致：ctx 取消只让节点各自失败（记入 Failed），
		// 不中止调度；因此这里用 WithoutCancel 驱动内核，节点执行仍用原 ctx。
		_, runErr = graph.Run(context.WithoutCancel(ctx), fmt.Sprintf("dag-run-%d", dagRunSeq.Add(1)), dagState{
			Nodes: make(map[string]dagNodeSnapshot, len(nodes)),
		})
	}

	// 兜底：有效 DAG（无环）中每个节点都会被调度一次；这里是防御性补记。
	r.finishUndecided()

	result := r.result
	result.Duration = time.Since(start)
	d.metrics.TotalExecutions.Add(1)
	d.metrics.TotalDuration.Add(int64(result.Duration))

	if runErr != nil {
		return nil, runErr
	}
	return result, nil
}

// compile 把当前定义编译为状态图。
func (r *dagRun) compile(workflowName string) *stategraph.Graph[dagState] {
	graphName := workflowName
	if graphName == "" {
		graphName = "dag"
	}
	graph := stategraph.New[dagState]("dag:" + graphName).WithMerge(r.merge)

	ids := make([]string, 0, len(r.nodes))
	for id := range r.nodes {
		ids = append(ids, id)
	}
	sort.Strings(ids)

	// 合成的入口节点只负责把全部根节点放进第一个超步，不产生执行记录。
	entry := "__dag_entry__"
	for {
		if _, exists := r.nodes[entry]; !exists {
			break
		}
		entry += "_"
	}
	roots := r.roots(ids)
	graph.AddNode(entry, func(_ context.Context, state dagState) (dagState, error) {
		return state, nil
	})
	graph.SetEntry(entry)
	if len(roots) > 0 {
		graph.AddConditionalFanOutEdge(entry, func(dagState) []string { return roots }, roots...)
	}

	for _, id := range ids {
		node := r.nodes[id]
		graph.AddNode(id, func(_ context.Context, state dagState) (dagState, error) {
			return r.executeNode(node, state), nil
		})
		if len(r.out[id]) > 0 {
			from := id
			graph.AddConditionalFanOutEdge(from, func(dagState) []string {
				return r.nextTargets(from)
			}, r.edgeTargets(from)...)
		}
	}
	// 每个节点恰好执行一次，入口一次；预算留出余量，实际不会触发。
	graph.WithMaxSteps(len(r.nodes) + len(r.edges) + 2)
	return graph
}

// roots 返回无入边的节点（ids 已按字典序排序）。
func (r *dagRun) roots(ids []string) []string {
	roots := make([]string, 0, len(ids))
	for _, id := range ids {
		if len(r.in[id]) == 0 {
			roots = append(roots, id)
		}
	}
	return roots
}

// edgeTargets 返回节点的全部出边目标（去重 + 字典序），即路由器的声明目标域。
func (r *dagRun) edgeTargets(from string) []string {
	seen := make(map[string]struct{}, len(r.out[from]))
	targets := make([]string, 0, len(r.out[from]))
	for _, idx := range r.out[from] {
		to := r.edges[idx].To
		if _, dup := seen[to]; dup {
			continue
		}
		seen[to] = struct{}{}
		targets = append(targets, to)
	}
	sort.Strings(targets)
	return targets
}

// nextTargets 是源节点的条件扇出路由器：评估该节点的全部出边条件（每次运行
// 只评估一次，结果缓存到 active），并把「全部入边源已判定」的目标放进下一
// 超步。目标未就绪时不调度——它的最后一条入边完成时会再次触发本路由器。
func (r *dagRun) nextTargets(from string) []string {
	type edgeView struct {
		index int
		edge  *DAGEdge
		src   *DAGNodeResult
	}

	// 锁内快照边与源结果指针，锁外执行用户条件回调（perf-v5 Task 17 约定）。
	r.mu.Lock()
	views := make([]edgeView, 0, len(r.out[from]))
	for _, idx := range r.out[from] {
		view := edgeView{index: idx, edge: &r.edges[idx]}
		if view.edge.Condition != nil {
			view.src = r.result.NodeResults[from]
		}
		views = append(views, view)
	}
	r.mu.Unlock()

	active := make(map[int]bool, len(views))
	for _, view := range views {
		ok := view.edge.Condition == nil
		// 源节点被跳过或失败时条件边不活跃，且不调用用户条件（与旧实现一致）。
		if !ok && view.src != nil && !view.src.Skipped && view.src.Error == nil {
			ok = view.edge.Condition(r.ctx, view.src)
		}
		active[view.index] = ok
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	for idx, ok := range active {
		r.active[idx] = ok
	}

	seen := make(map[string]struct{}, len(views))
	var targets []string
	for _, view := range views {
		to := view.edge.To
		if _, dup := seen[to]; dup {
			continue
		}
		if !r.depsReadyLocked(to) {
			continue
		}
		seen[to] = struct{}{}
		targets = append(targets, to)
	}
	sort.Strings(targets)
	return targets
}

// executeNode 执行单个 DAG 节点：判定跳过或经 executeWithRetry 执行，并把
// 结果写回共享表与返回的 dagState 快照。节点执行失败只记录，不向状态图返回错误。
func (r *dagRun) executeNode(node *DAGNode, state dagState) dagState {
	if !r.nodeReady(node.ID) {
		return state
	}
	var snap dagNodeSnapshot
	if len(r.in[node.ID]) > 0 && r.activeIncoming(node.ID) == 0 {
		r.recordSkipped(node.ID)
		snap = dagNodeSnapshot{NodeID: node.ID, Skipped: true}
	} else {
		nr := r.runAgent(node)
		snap = dagNodeSnapshot{
			NodeID:     nr.NodeID,
			Output:     nr.Output,
			DurationNS: nr.Duration.Nanoseconds(),
			Retries:    nr.Retries,
		}
		if nr.Error != nil {
			snap.ErrorMsg = nr.Error.Error()
		}
	}
	nextNodes := make(map[string]dagNodeSnapshot, len(state.Nodes)+1)
	maps.Copy(nextNodes, state.Nodes)
	nextNodes[node.ID] = snap
	nextOrder := append(append([]string(nil), state.Order...), node.ID)
	return dagState{
		Nodes: nextNodes,
		Order: nextOrder,
	}
}

// nodeReady 判断节点尚未判定且全部入边源已判定。
func (r *dagRun) nodeReady(nodeID string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, done := r.result.NodeResults[nodeID]; done {
		return false
	}
	return r.depsReadyLocked(nodeID)
}

// depsReadyLocked 判断节点的全部入边源是否都已判定（调用方持有 r.mu）。
func (r *dagRun) depsReadyLocked(nodeID string) bool {
	for _, idx := range r.in[nodeID] {
		if _, done := r.result.NodeResults[r.edges[idx].From]; !done {
			return false
		}
	}
	return true
}

// activeIncoming 返回节点的活跃入边数量。
func (r *dagRun) activeIncoming(nodeID string) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	count := 0
	for _, idx := range r.in[nodeID] {
		if r.active[idx] {
			count++
		}
	}
	return count
}

// recordSkipped 记录被跳过的节点：不做 hooks、不打点、不计入成功/失败。
func (r *dagRun) recordSkipped(nodeID string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, done := r.result.NodeResults[nodeID]; done {
		return
	}
	r.result.NodeResults[nodeID] = &DAGNodeResult{
		NodeID:    nodeID,
		Skipped:   true,
		Timestamp: time.Now(),
	}
	r.result.Skipped++
	r.result.Order = append(r.result.Order, nodeID)
}

// runAgent 触发 hooks 并执行节点（含重试），随后落结果、顺序、计数与指标。
func (r *dagRun) runAgent(node *DAGNode) *DAGNodeResult {
	nodeInput := r.input
	if node.Input != "" {
		nodeInput = node.Input
	}

	if r.hooks != nil {
		_ = r.hooks.Fire(r.ctx, &hooks.HookContext{
			Point:    hooks.HookBeforeDAGNode,
			AgentID:  node.ID,
			Metadata: map[string]any{"node_id": node.ID},
		})
	}

	nodeStart := time.Now()
	resp, retries, execErr := r.workflow.executeWithRetry(r.ctx, node, nodeInput)

	if r.hooks != nil {
		_ = r.hooks.Fire(r.ctx, &hooks.HookContext{
			Point:    hooks.HookAfterDAGNode,
			AgentID:  node.ID,
			Error:    execErr,
			Metadata: map[string]any{"node_id": node.ID},
		})
	}

	nr := &DAGNodeResult{
		NodeID:    node.ID,
		Retries:   retries,
		Timestamp: time.Now(),
		Duration:  time.Since(nodeStart),
	}
	if execErr != nil {
		nr.Error = execErr
	} else {
		nr.Output = resp.Content
	}

	r.mu.Lock()
	r.result.NodeResults[node.ID] = nr
	r.result.Order = append(r.result.Order, node.ID)
	if execErr != nil {
		r.result.Failed++
	} else {
		r.result.Succeeded++
	}
	r.mu.Unlock()

	r.workflow.metrics.record(node.ID, nr.Duration, execErr == nil, retries)
	return nr
}

// finishUndecided 为未判定的节点补记 Skipped（与旧实现的收尾逻辑一致）。
func (r *dagRun) finishUndecided() {
	r.mu.Lock()
	defer r.mu.Unlock()
	for id := range r.nodes {
		if _, done := r.result.NodeResults[id]; done {
			continue
		}
		r.result.NodeResults[id] = &DAGNodeResult{
			NodeID:    id,
			Skipped:   true,
			Timestamp: time.Now(),
		}
		r.result.Skipped++
		r.result.Order = append(r.result.Order, id)
	}
}

// merge 合并同一超步内的并发分支：将各分支新增的节点快照与执行顺序合并到 dagState。
func (r *dagRun) merge(base dagState, results []stategraph.NodeResult[dagState]) (dagState, error) {
	mergedNodes := make(map[string]dagNodeSnapshot, len(base.Nodes)+len(results))
	maps.Copy(mergedNodes, base.Nodes)
	seen := make(map[string]struct{}, len(base.Order)+len(results))
	mergedOrder := make([]string, 0, len(base.Order)+len(results))
	for _, id := range base.Order {
		if _, ok := seen[id]; !ok {
			seen[id] = struct{}{}
			mergedOrder = append(mergedOrder, id)
		}
	}
	for _, br := range results {
		for id, snap := range br.State.Nodes {
			if _, exists := mergedNodes[id]; !exists {
				mergedNodes[id] = snap
			}
		}
		for _, id := range br.State.Order {
			if _, ok := seen[id]; !ok {
				seen[id] = struct{}{}
				mergedOrder = append(mergedOrder, id)
			}
		}
	}
	return dagState{
		Nodes: mergedNodes,
		Order: mergedOrder,
	}, nil
}
