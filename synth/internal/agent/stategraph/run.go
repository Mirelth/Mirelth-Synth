package stategraph

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"
)

// StepEventKind 描述状态图执行过程中向外发出的节点级观测事件类型。
type StepEventKind string

const (
	// StepEventNodeStart 表示节点即将开始执行。
	StepEventNodeStart StepEventKind = "node_start"
	// StepEventNodeComplete 表示节点执行成功完成。
	StepEventNodeComplete StepEventKind = "node_complete"
	// StepEventInterrupt 表示节点触发 HITL 中断并已落盘检查点。
	StepEventInterrupt StepEventKind = "interrupt"
	// StepEventError 表示节点执行失败（含 panic 恢复）。
	StepEventError StepEventKind = "error"
)

// StepEvent 描述单次节点执行事件。
type StepEvent struct {
	RunID     string
	Node      string
	Step      int
	Kind      StepEventKind
	Error     string
	Interrupt *PendingInterrupt
}

// StepObserver 接收状态图执行过程中的实时节点事件。
type StepObserver func(StepEvent)

type stepObserverCtxKey struct{}

// WithStepObserver 将节点级观测回调注入 context，不修改共享 *Graph[S]，支持并发安全流式观测。
func WithStepObserver(ctx context.Context, fn StepObserver) context.Context {
	if fn == nil {
		return ctx
	}
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, stepObserverCtxKey{}, fn)
}

func stepObserverFromContext(ctx context.Context) StepObserver {
	if ctx == nil {
		return nil
	}
	fn, _ := ctx.Value(stepObserverCtxKey{}).(StepObserver)
	return fn
}

// RunResult 是一次运行（含 Resume/Fork 续跑）的结果快照。
type RunResult[S any] struct {
	RunID        string
	Status       RunStatus
	State        S
	Steps        int
	Executed     []string
	Pending      []PendingInterrupt
	CheckpointID string
}

// Interrupted 表示本次运行停在待人工审批状态。
func (r *RunResult[S]) Interrupted() bool {
	return r != nil && r.Status == RunStatusInterrupted
}

// PendingInterrupt 返回第一个待审批中断（无待审批时返回 nil）。
func (r *RunResult[S]) PendingInterrupt() *PendingInterrupt {
	if r == nil || len(r.Pending) == 0 {
		return nil
	}
	p := r.Pending[0]
	return &p
}

// runState 是单个 run 的可变执行状态。
type runState[S any] struct {
	runID     string
	state     S
	frontier  []string
	steps     int
	seq       int
	executed  []string
	pending   []PendingInterrupt
	decisions map[string]Decision
	// committed 是本个被中断超步中「已凭决定成功完成」的节点决定；随
	// interrupted checkpoint 持久化，下一次 Resume 继续注入，避免多节点
	// 并发中断时逐节点定向审批 ping-pong。
	committed  map[string]Decision
	forkedFrom string
}

// interruptSignal 是分支执行返回的中断信号。
type interruptSignal struct {
	node string
	intr *Interrupt
}

// Run 从入口节点开始执行一张图。runID 用于隔离 checkpoint 历史
// （作为 persist.AgentState.SessionID），必须非空且在同一次运行内唯一。
func (g *Graph[S]) Run(ctx context.Context, runID string, initial S) (*RunResult[S], error) {
	if err := g.Validate(); err != nil {
		return nil, err
	}
	if runID == "" {
		return nil, ErrRunIDEmpty
	}
	if ctx == nil {
		ctx = context.Background()
	}
	// 状态必须可 JSON 序列化：checkpoint 持久化与并发分支隔离都依赖 JSON 往返，
	// 在这里提前失败，避免运行到一半才暴露。
	if _, err := cloneState(initial); err != nil {
		return nil, fmt.Errorf("stategraph: initial state is not JSON-serializable: %w", err)
	}

	fr := &runState[S]{runID: runID, state: initial, frontier: []string{g.entry}}
	if _, err := g.saveCheckpoint(ctx, fr, RunStatusRunning, false); err != nil {
		return nil, err
	}
	return g.drive(ctx, fr)
}

// drive 执行超步循环。frontier 必须已按字典序排序且去重。
func (g *Graph[S]) drive(ctx context.Context, fr *runState[S]) (*RunResult[S], error) {
	lastCheckpoint := ""
	for len(fr.frontier) > 0 {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if fr.steps+len(fr.frontier) > g.maxSteps {
			return nil, fmt.Errorf("%w: run %q steps=%d limit=%d frontier=%v",
				ErrMaxStepsExceeded, fr.runID, fr.steps, g.maxSteps, fr.frontier)
		}

		// 每个超步执行前统一克隆一次 base（含单分支串行路径）：节点对入参的
		// 原地修改不会污染 fr.state，中断 checkpoint 落盘的始终是超步前快照。
		base, err := cloneState(fr.state)
		if err != nil {
			return nil, fmt.Errorf("stategraph: clone state before step for run %q: %w", fr.runID, err)
		}
		stepDecisions := fr.decisions
		results, signals, err := g.executeFrontier(ctx, fr.runID, fr.steps, base, fr.frontier, stepDecisions)
		if err != nil {
			return nil, err
		}
		fr.steps += len(fr.frontier)
		fr.executed = append(fr.executed, fr.frontier...)
		// 人工决定只作用于被恢复的那一个超步；后续循环/重入必须重新申请审批。
		fr.decisions = nil

		if len(signals) > 0 {
			for _, sig := range signals {
				if len(sig.intr.Payload) > 0 && !json.Valid(sig.intr.Payload) {
					return nil, fmt.Errorf("%w: node %q", ErrInvalidPayload, sig.node)
				}
			}
			// 把本超步中凭决定成功的节点决定累积进 committed，随 checkpoint 落盘，
			// 下一次 Resume 继续注入，使多 pending 的定向审批逐步收敛。
			if fr.committed == nil {
				fr.committed = make(map[string]Decision)
			}
			for i, name := range fr.frontier {
				if results[i].Node != name {
					continue
				}
				if d, ok := stepDecisions[name]; ok {
					fr.committed[name] = d
				}
			}
			if g.store == nil {
				names := make([]string, len(signals))
				for i, sig := range signals {
					names[i] = sig.node
				}
				return nil, fmt.Errorf("%w: node(s) %v interrupted", ErrCheckpointStoreRequired, names)
			}
			now := time.Now().UTC()
			fr.pending = make([]PendingInterrupt, 0, len(signals))
			for _, sig := range signals {
				fr.pending = append(fr.pending, PendingInterrupt{
					Node:      sig.node,
					Reason:    sig.intr.Reason,
					Message:   sig.intr.Message,
					Tool:      sig.intr.Tool,
					Payload:   append(json.RawMessage(nil), sig.intr.Payload...),
					CreatedAt: now,
				})
			}
			fr.seq++
			id, err := g.saveCheckpoint(ctx, fr, RunStatusInterrupted, false)
			if err != nil {
				return nil, err
			}
			lastCheckpoint = id
			for i := range fr.pending {
				fr.pending[i].CheckpointID = id
			}
			if observer := stepObserverFromContext(ctx); observer != nil {
				for _, p := range fr.pending {
					cp := p
					observer(StepEvent{
						RunID:     fr.runID,
						Node:      cp.Node,
						Step:      fr.steps,
						Kind:      StepEventInterrupt,
						Interrupt: &cp,
					})
				}
			}
			if g.onInterrupt != nil {
				for _, p := range fr.pending {
					g.onInterrupt(p)
				}
			}
			return &RunResult[S]{
				RunID:        fr.runID,
				Status:       RunStatusInterrupted,
				State:        fr.state,
				Steps:        fr.steps,
				Executed:     append([]string{}, fr.executed...),
				Pending:      append([]PendingInterrupt{}, fr.pending...),
				CheckpointID: lastCheckpoint,
			}, nil
		}

		merged, err := g.mergeBranches(fr.state, results)
		if err != nil {
			return nil, err
		}
		next, err := g.nextFrontier(results)
		if err != nil {
			return nil, err
		}
		fr.state = merged
		fr.frontier = next
		fr.pending = nil
		fr.committed = nil
		fr.seq++

		status := RunStatusRunning
		if len(next) == 0 {
			status = RunStatusCompleted
		}
		id, err := g.saveCheckpoint(ctx, fr, status, false)
		if err != nil {
			return nil, err
		}
		if id != "" {
			lastCheckpoint = id
		}
		if len(next) == 0 {
			return &RunResult[S]{
				RunID:        fr.runID,
				Status:       RunStatusCompleted,
				State:        fr.state,
				Steps:        fr.steps,
				Executed:     append([]string{}, fr.executed...),
				CheckpointID: lastCheckpoint,
			}, nil
		}
	}

	return &RunResult[S]{
		RunID:        fr.runID,
		Status:       RunStatusCompleted,
		State:        fr.state,
		Steps:        fr.steps,
		Executed:     append([]string{}, fr.executed...),
		CheckpointID: lastCheckpoint,
	}, nil
}

// executeFrontier 并发执行同一超步的全部分支。
// results 与 signals 均按 frontier 顺序（即节点名字典序）排列；中断节点的
// results 槽位保持零值（Node == ""），调用方据此区分成功分支。非中断错误按
// frontier 顺序取第一个返回，保证确定性。
func (g *Graph[S]) executeFrontier(ctx context.Context, runID string, baseStep int, base S, frontier []string, decisions map[string]Decision) ([]NodeResult[S], []interruptSignal, error) {
	results := make([]NodeResult[S], len(frontier))
	errs := make([]error, len(frontier))
	observer := stepObserverFromContext(ctx)
	var obsMu sync.Mutex
	emit := func(ev StepEvent) {
		if observer == nil {
			return
		}
		obsMu.Lock()
		defer obsMu.Unlock()
		observer(ev)
	}
	var wg sync.WaitGroup

	for i, name := range frontier {
		wg.Add(1)
		go func(i int, name string) {
			defer wg.Done()
			stepNum := baseStep + i + 1
			defer func() {
				if r := recover(); r != nil {
					panicErr := fmt.Errorf("%w: node %q: %v", ErrNodePanic, name, r)
					errs[i] = panicErr
					emit(StepEvent{
						RunID: runID,
						Node:  name,
						Step:  stepNum,
						Kind:  StepEventError,
						Error: panicErr.Error(),
					})
				}
			}()

			state := base
			if len(frontier) > 1 {
				cloned, err := cloneState(base)
				if err != nil {
					cloneErr := fmt.Errorf("stategraph: clone state for node %q: %w", name, err)
					errs[i] = cloneErr
					emit(StepEvent{
						RunID: runID,
						Node:  name,
						Step:  stepNum,
						Kind:  StepEventError,
						Error: cloneErr.Error(),
					})
					return
				}
				state = cloned
			}
			nodeCtx := ctx
			if d, ok := decisions[name]; ok {
				nodeCtx = WithDecision(ctx, name, d)
			}
			emit(StepEvent{
				RunID: runID,
				Node:  name,
				Step:  stepNum,
				Kind:  StepEventNodeStart,
			})
			out, err := g.nodes[name](nodeCtx, state)
			results[i] = NodeResult[S]{Node: name, State: out}
			errs[i] = err
			if err == nil {
				emit(StepEvent{
					RunID: runID,
					Node:  name,
					Step:  stepNum,
					Kind:  StepEventNodeComplete,
				})
			} else {
				var intr *Interrupt
				if !errors.As(err, &intr) {
					emit(StepEvent{
						RunID: runID,
						Node:  name,
						Step:  stepNum,
						Kind:  StepEventError,
						Error: err.Error(),
					})
				}
			}
		}(i, name)
	}
	wg.Wait()

	var signals []interruptSignal
	for i, name := range frontier {
		err := errs[i]
		if err == nil {
			continue
		}
		var intr *Interrupt
		if errors.As(err, &intr) {
			results[i] = NodeResult[S]{}
			signals = append(signals, interruptSignal{node: name, intr: intr})
			continue
		}
		return nil, nil, fmt.Errorf("stategraph: run node %q: %w", name, err)
	}
	if len(signals) > 0 {
		// 仍返回 results：中断槽位为零值，成功槽位携带结果，供 drive 记录
		// 已凭决定成功的节点决定（P2-2 收敛）。
		return results, signals, nil
	}
	return results, nil, nil
}

// mergeBranches 合并分支结果：单分支直接采用，多分支必须配置合并函数。
func (g *Graph[S]) mergeBranches(base S, results []NodeResult[S]) (S, error) {
	switch len(results) {
	case 0:
		return base, nil
	case 1:
		return results[0].State, nil
	}
	if g.merge == nil {
		return base, fmt.Errorf("%w: %d branches", ErrMergeRequired, len(results))
	}
	return g.merge(base, results)
}

// cloneState 用 JSON 往返隔离并发分支的状态副本。
func cloneState[S any](s S) (S, error) {
	var zero S
	raw, err := json.Marshal(s)
	if err != nil {
		return zero, err
	}
	var out S
	if err := json.Unmarshal(raw, &out); err != nil {
		return zero, err
	}
	return out, nil
}
