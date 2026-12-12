package stategraph

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"time"

	"github.com/Mirelth/Mirelth-Synth/v8/synth/internal/persist"
)

// checkpointVersion 是 graph_state 快照格式版本；不兼容变更必须递增版本号。
const checkpointVersion = 1

// checkpointPayload 是写入 persist.AgentState.GraphState 的状态图快照。
//
// 存储映射（复用既有 CheckpointStore 接口，不新造存储后端）：
//   - AgentID    = checkpointID（runID#序号），支持按 ID 精确加载；
//   - SessionID  = runID，支持按 run 列历史（Time-Travel）；
//   - Status     = running / interrupted / completed；
//   - TurnCount  = 已执行节点数；
//   - GraphState = 本结构体的 JSON。
type checkpointPayload struct {
	Version  int                `json:"version"`
	Graph    string             `json:"graph"`
	RunID    string             `json:"runId"`
	Seq      int                `json:"seq"`
	Status   RunStatus          `json:"status"`
	Frontier []string           `json:"frontier,omitempty"`
	Steps    int                `json:"steps"`
	Executed []string           `json:"executed,omitempty"`
	State    json.RawMessage    `json:"state"`
	Pending  []PendingInterrupt `json:"pending,omitempty"`
	// Committed 是本个被中断超步中已凭人工决定成功完成的节点决定。
	// 再次 Resume 时自动注入，保证多 pending 的定向审批逐步收敛。
	Committed  map[string]Decision `json:"committed,omitempty"`
	ForkedFrom string              `json:"forkedFrom,omitempty"`
	CreatedAt  time.Time           `json:"createdAt"`
}

// CheckpointInfo 是历史 checkpoint 的只读摘要（用于 Time-Travel 选择分叉点）。
type CheckpointInfo struct {
	ID       string
	RunID    string
	Graph    string
	Seq      int
	Status   RunStatus
	Frontier []string
	Steps    int
	Pending  []PendingInterrupt
	// Committed 是已凭人工决定成功完成的节点决定（可在下一次 Resume 继续生效）。
	Committed  map[string]Decision
	ForkedFrom string
	SavedAt    time.Time
}

// checkpointID 由 run 与超步序号构造确定性 ID（序号零填充，保持字典序 = 时序）。
func checkpointID(runID string, seq int) string {
	return fmt.Sprintf("%s#%06d", runID, seq)
}

// normalizeFrontier 去重并按字典序排序，避免依赖 checkpoint 写入顺序。
func normalizeFrontier(in []string) []string {
	set := make(map[string]struct{}, len(in))
	for _, name := range in {
		if name != "" {
			set[name] = struct{}{}
		}
	}
	return sortedKeys(set)
}

// saveCheckpoint 把当前 run 状态写入 store。status=running 且未开启超步检查点
// 时跳过；interrupt/completed 始终落盘（force 供 Fork 快照使用）。
func (g *Graph[S]) saveCheckpoint(ctx context.Context, fr *runState[S], status RunStatus, force bool) (string, error) {
	if g.store == nil {
		return "", nil
	}
	if status == RunStatusRunning && !g.stepChecks && !force {
		return "", nil
	}

	id := checkpointID(fr.runID, fr.seq)
	stateJSON, err := json.Marshal(fr.state)
	if err != nil {
		return "", fmt.Errorf("stategraph: marshal state for checkpoint %q: %w", id, err)
	}

	now := time.Now().UTC()
	for i := range fr.pending {
		fr.pending[i].RunID = fr.runID
		fr.pending[i].CheckpointID = id
		fr.pending[i].Seq = fr.seq
		if fr.pending[i].CreatedAt.IsZero() {
			fr.pending[i].CreatedAt = now
		}
	}
	pending := make([]PendingInterrupt, len(fr.pending))
	copy(pending, fr.pending)

	payload := checkpointPayload{
		Version:    checkpointVersion,
		Graph:      g.name,
		RunID:      fr.runID,
		Seq:        fr.seq,
		Status:     status,
		Frontier:   append([]string{}, fr.frontier...),
		Steps:      fr.steps,
		Executed:   append([]string{}, fr.executed...),
		State:      stateJSON,
		Pending:    pending,
		Committed:  copyDecisions(fr.committed),
		ForkedFrom: fr.forkedFrom,
		CreatedAt:  now,
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return "", fmt.Errorf("stategraph: marshal checkpoint %q: %w", id, err)
	}

	state := &persist.AgentState{
		AgentID:    id,
		SessionID:  fr.runID,
		Status:     string(status),
		TurnCount:  fr.steps,
		GraphState: raw,
		SavedAt:    now,
	}
	if err := g.store.Save(ctx, state); err != nil {
		return "", fmt.Errorf("stategraph: save checkpoint %q: %w", id, err)
	}
	return id, nil
}

// loadCheckpoint 按 ID 读取并校验图身份，解码状态。
func (g *Graph[S]) loadCheckpoint(ctx context.Context, id string) (*persist.AgentState, *checkpointPayload, S, error) {
	var zero S
	if g.store == nil {
		return nil, nil, zero, ErrCheckpointStoreRequired
	}
	if id == "" {
		return nil, nil, zero, ErrCheckpointIDEmpty
	}
	state, err := g.store.Load(ctx, id)
	if err != nil {
		return nil, nil, zero, fmt.Errorf("stategraph: load checkpoint %q: %w", id, err)
	}
	if len(state.GraphState) == 0 {
		return nil, nil, zero, fmt.Errorf("%w: %q", ErrNotStateGraphCheckpoint, id)
	}
	var payload checkpointPayload
	if err := json.Unmarshal(state.GraphState, &payload); err != nil {
		return nil, nil, zero, fmt.Errorf("stategraph: decode checkpoint %q: %w", id, err)
	}
	if payload.Version != checkpointVersion {
		return nil, nil, zero, fmt.Errorf("%w: %q version=%d", ErrCheckpointVersionUnsupported, id, payload.Version)
	}
	if payload.Graph != g.name {
		return nil, nil, zero, fmt.Errorf("%w: checkpoint graph %q, graph %q", ErrGraphMismatch, payload.Graph, g.name)
	}
	var out S
	if len(payload.State) > 0 {
		if err := json.Unmarshal(payload.State, &out); err != nil {
			return nil, nil, zero, fmt.Errorf("stategraph: decode state in checkpoint %q: %w", id, err)
		}
	}
	return state, &payload, out, nil
}

// Resume 从 interrupted checkpoint 继续执行单个决定。
//
// d 会注入到本次待审批节点（d.Node 非空时只投递给该节点）。被中断超步会
// 整体重放：checkpoint 中已凭决定成功的节点会继续注入其 Committed 决定，
// 因此多节点并发中断时逐个定向批准也能收敛（见 ResumeDecisions）。
func (g *Graph[S]) Resume(ctx context.Context, checkpointID string, d Decision) (*RunResult[S], error) {
	return g.ResumeDecisions(ctx, checkpointID, []Decision{d})
}

// ResumeDecisions 批量提交多个决定后继续执行，适用于同一超步多个节点
// 同时中断的审批场景。
//
// 语义：
//   - decisions 中的 Node 必须属于当前 checkpoint 的 Pending（否则返回
//     ErrDecisionNodeNotPending）；Node 为空的决定作用于全部 pending；
//   - checkpoint 已持久化的 Committed 决定会与新决定合并注入；
//   - 决定只对本次重放的超步生效，后续循环/重入仍需重新审批。
//
// 被中断超步仍会整体重放（节点需可重入），但已批准节点不会再次中断，
// 因此 k 个并发 pending 最多 k 次 Resume 即可完成，不会 ping-pong。
func (g *Graph[S]) ResumeDecisions(ctx context.Context, checkpointID string, decisions []Decision) (*RunResult[S], error) {
	if err := g.Validate(); err != nil {
		return nil, err
	}
	if ctx == nil {
		ctx = context.Background()
	}
	_, payload, state, err := g.loadCheckpoint(ctx, checkpointID)
	if err != nil {
		return nil, err
	}
	if payload.Status != RunStatusInterrupted {
		return nil, fmt.Errorf("%w: %s status=%s", ErrResumeNotInterrupted, checkpointID, payload.Status)
	}

	pendingSet := make(map[string]struct{}, len(payload.Pending))
	for _, p := range payload.Pending {
		pendingSet[p.Node] = struct{}{}
	}
	merged := copyDecisions(payload.Committed)
	if merged == nil {
		merged = make(map[string]Decision, len(pendingSet)+len(decisions))
	}
	for _, d := range decisions {
		if d.Node == "" {
			for node := range pendingSet {
				merged[node] = d
			}
			continue
		}
		if _, ok := pendingSet[d.Node]; !ok {
			return nil, fmt.Errorf("%w: node %q (pending %v)", ErrDecisionNodeNotPending, d.Node, sortedKeys(pendingSet))
		}
		merged[d.Node] = d
	}

	fr := &runState[S]{
		runID:     payload.RunID,
		state:     state,
		frontier:  normalizeFrontier(payload.Frontier),
		steps:     payload.Steps,
		seq:       payload.Seq,
		executed:  append([]string{}, payload.Executed...),
		decisions: merged,
		committed: copyDecisions(payload.Committed),
	}
	return g.drive(ctx, fr)
}

// copyDecisions 复制决定 map，避免 checkpoint 载荷与运行态共享可变 map。
func copyDecisions(in map[string]Decision) map[string]Decision {
	if len(in) == 0 {
		return nil
	}
	out := make(map[string]Decision, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

// Checkpoints 按 runID 列出历史 checkpoint（Seq 升序）。不包含其它图或
// 非 StateGraph 的行。
func (g *Graph[S]) Checkpoints(ctx context.Context, runID string) ([]CheckpointInfo, error) {
	if g.store == nil {
		return nil, ErrCheckpointStoreRequired
	}
	if runID == "" {
		return nil, ErrRunIDEmpty
	}
	if ctx == nil {
		ctx = context.Background()
	}
	rows, err := g.store.List(ctx, runID)
	if err != nil {
		return nil, fmt.Errorf("stategraph: list checkpoints for run %q: %w", runID, err)
	}
	infos := make([]CheckpointInfo, 0, len(rows))
	for _, state := range rows {
		if state == nil || len(state.GraphState) == 0 {
			continue
		}
		var payload checkpointPayload
		if err := json.Unmarshal(state.GraphState, &payload); err != nil {
			continue
		}
		if payload.Version != checkpointVersion || payload.RunID != runID || payload.Graph != g.name {
			continue
		}
		infos = append(infos, CheckpointInfo{
			ID:         state.AgentID,
			RunID:      payload.RunID,
			Graph:      payload.Graph,
			Seq:        payload.Seq,
			Status:     payload.Status,
			Frontier:   append([]string{}, payload.Frontier...),
			Steps:      payload.Steps,
			Pending:    append([]PendingInterrupt{}, payload.Pending...),
			Committed:  copyDecisions(payload.Committed),
			ForkedFrom: payload.ForkedFrom,
			SavedAt:    state.SavedAt,
		})
	}
	sort.Slice(infos, func(i, j int) bool {
		if infos[i].Seq != infos[j].Seq {
			return infos[i].Seq < infos[j].Seq
		}
		return infos[i].ID < infos[j].ID
	})
	return infos, nil
}

// Fork 从任一历史 checkpoint 分叉到新 run 回放。
//
//   - 源 run 的 checkpoint 只读，不被改写；
//   - running 源：新 run 从该超步边界继续执行到结束；
//   - interrupted 源：新 run 保持 interrupted（生成新的待审批 checkpoint），
//     后续对返回的 CheckpointID 调用 Resume 即可独立续跑；
//   - completed 源：不执行任何节点，仅生成一条带 ForkedFrom 的终态
//     checkpoint；RunResult.Executed 为空（Executed 只记录本 run 自己的执行）。
//
// newRunID 必须没有历史（任何图在该 runID 下的 checkpoint 都会拒绝），
// 避免 INSERT OR REPLACE 覆盖或混淆两次运行。
func (g *Graph[S]) Fork(ctx context.Context, checkpointID, newRunID string) (*RunResult[S], error) {
	if err := g.Validate(); err != nil {
		return nil, err
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if newRunID == "" {
		return nil, ErrRunIDEmpty
	}
	_, payload, state, err := g.loadCheckpoint(ctx, checkpointID)
	if err != nil {
		return nil, err
	}
	if newRunID == payload.RunID {
		return nil, ErrForkSameRun
	}
	existing, err := g.store.List(ctx, newRunID)
	if err != nil {
		return nil, fmt.Errorf("stategraph: check fork run %q: %w", newRunID, err)
	}
	if len(existing) > 0 {
		return nil, fmt.Errorf("%w: %q", ErrForkRunExists, newRunID)
	}

	fr := &runState[S]{
		runID:      newRunID,
		state:      state,
		frontier:   normalizeFrontier(payload.Frontier),
		steps:      payload.Steps,
		forkedFrom: checkpointID,
	}

	switch payload.Status {
	case RunStatusCompleted:
		id, err := g.saveCheckpoint(ctx, fr, RunStatusCompleted, true)
		if err != nil {
			return nil, err
		}
		return &RunResult[S]{
			RunID:        newRunID,
			Status:       RunStatusCompleted,
			State:        fr.state,
			Steps:        fr.steps,
			Executed:     append([]string{}, fr.executed...),
			CheckpointID: id,
		}, nil

	case RunStatusInterrupted:
		fr.pending = append([]PendingInterrupt{}, payload.Pending...)
		fr.committed = copyDecisions(payload.Committed)
		id, err := g.saveCheckpoint(ctx, fr, RunStatusInterrupted, true)
		if err != nil {
			return nil, err
		}
		return &RunResult[S]{
			RunID:        newRunID,
			Status:       RunStatusInterrupted,
			State:        fr.state,
			Steps:        fr.steps,
			Executed:     append([]string{}, fr.executed...),
			Pending:      append([]PendingInterrupt{}, fr.pending...),
			CheckpointID: id,
		}, nil

	case RunStatusRunning:
		if _, err := g.saveCheckpoint(ctx, fr, RunStatusRunning, true); err != nil {
			return nil, err
		}
		return g.drive(ctx, fr)

	default:
		return nil, fmt.Errorf("%w: %q", ErrCheckpointStatusUnknown, payload.Status)
	}
}
