package agent

import (
	"context"
	"errors"
	"fmt"
	"iter"
	"sync"
	"time"

	"github.com/Mirelth/Mirelth-Synth/v8/synth/internal/agent/core"
	"github.com/Mirelth/Mirelth-Synth/v8/synth/internal/agent/lifecycle"
	"github.com/Mirelth/Mirelth-Synth/v8/synth/internal/agent/stategraph"
)

// GraphAgentOption 配置 GraphAgent。
type GraphAgentOption[S any] func(*GraphAgent[S])

// WithGraphRunIDFunc 自定义每次运行的 runID 生成策略（用于 checkpoint 命名）。
func WithGraphRunIDFunc[S any](fn func(Message) string) GraphAgentOption[S] {
	return func(a *GraphAgent[S]) {
		a.runIDFn = fn
	}
}

// WithGraphAgentInterruptHandler 设置 HITL 中断回调。
func WithGraphAgentInterruptHandler[S any](fn func(stategraph.PendingInterrupt)) GraphAgentOption[S] {
	return func(a *GraphAgent[S]) {
		a.interruptHandler = fn
	}
}

// GraphAgent 将有环 StateGraph[S] 适配为与 ReActAgent 平级的一等 Agent：
// 统一实现 Run / StreamRun / Stop / Stats / Name 与 EventsSeq，可直接接入
// NewAGUIHandler、Runner 与 pkg/eval。
type GraphAgent[S any] struct {
	name             string
	graph            *stategraph.Graph[S]
	initFn           func(Message) S
	outFn            func(S) string
	runIDFn          func(Message) string
	interruptHandler func(stategraph.PendingInterrupt)

	mu            sync.Mutex
	status        lifecycle.Status
	lastReqID     string
	startTime     time.Time
	totalRuns     int
	lastInterrupt *stategraph.PendingInterrupt
	nextCancelID  uint64
	activeCancels map[uint64]context.CancelFunc
}

// NewGraphAgent 创建将 StateGraph 包装为 Agent 的适配器。
func NewGraphAgent[S any](
	name string,
	graph *stategraph.Graph[S],
	initFn func(Message) S,
	outFn func(S) string,
	opts ...GraphAgentOption[S],
) *GraphAgent[S] {
	a := &GraphAgent[S]{
		name:          name,
		graph:         graph,
		initFn:        initFn,
		outFn:         outFn,
		status:        lifecycle.StatusIdle,
		activeCancels: make(map[uint64]context.CancelFunc),
	}
	for _, opt := range opts {
		if opt != nil {
			opt(a)
		}
	}
	return a
}

// CloneForSession 为单个并发请求/会话创建轻量独立的 GraphAgent 运行态克隆：
// 共享只读图定义与回调函数，隔离 status / lastInterrupt / activeCancels，避免多会话并发串扰。
func (a *GraphAgent[S]) CloneForSession(sessionID string) *GraphAgent[S] {
	if a == nil {
		return nil
	}
	_ = sessionID
	return &GraphAgent[S]{
		name:             a.name,
		graph:            a.graph,
		initFn:           a.initFn,
		outFn:            a.outFn,
		runIDFn:          a.runIDFn,
		interruptHandler: a.interruptHandler,
		status:           lifecycle.StatusIdle,
		activeCancels:    make(map[uint64]context.CancelFunc),
	}
}

func (a *GraphAgent[S]) cloneForAGUI(sessionID string) Agent {
	return a.CloneForSession(sessionID)
}

func (a *GraphAgent[S]) cloneForSession(sessionID string) Agent {
	return a.CloneForSession(sessionID)
}

func (a *GraphAgent[S]) registerCancel(cancel context.CancelFunc) uint64 {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.activeCancels == nil {
		a.activeCancels = make(map[uint64]context.CancelFunc)
	}
	a.nextCancelID++
	id := a.nextCancelID
	a.activeCancels[id] = cancel
	return id
}

func (a *GraphAgent[S]) unregisterCancel(id uint64) {
	a.mu.Lock()
	delete(a.activeCancels, id)
	a.mu.Unlock()
}

// Name 返回 Agent 名称。
func (a *GraphAgent[S]) Name() string {
	return a.name
}

// Stats 返回并发安全的运行统计快照。
func (a *GraphAgent[S]) Stats() AgentStats {
	a.mu.Lock()
	defer a.mu.Unlock()
	return AgentStats{
		Status:        a.status,
		RequestID:     a.lastReqID,
		CurrentTurn:   a.totalRuns,
		TotalMessages: a.totalRuns,
		ToolsCalled:   map[string]int{},
		StartTime:     a.startTime,
	}
}

// LastInterrupt 返回最近一次 HITL 中断详情（无中断时返回 nil）。
func (a *GraphAgent[S]) LastInterrupt() *stategraph.PendingInterrupt {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.lastInterrupt == nil {
		return nil
	}
	cp := *a.lastInterrupt
	return &cp
}

// Stop 取消当前正在进行的全部图执行。
func (a *GraphAgent[S]) Stop() {
	a.mu.Lock()
	cancels := make([]context.CancelFunc, 0, len(a.activeCancels))
	for id, fn := range a.activeCancels {
		cancels = append(cancels, fn)
		delete(a.activeCancels, id)
	}
	a.status = lifecycle.StatusCancelled
	a.mu.Unlock()
	for _, cancel := range cancels {
		cancel()
	}
}

// Run 同步执行状态图，返回统一 Response。
func (a *GraphAgent[S]) Run(ctx context.Context, input Message) (*Response, error) {
	if a.graph == nil || a.initFn == nil || a.outFn == nil {
		return nil, errors.New("graph_agent: graph、initFn 与 outFn 均不能为空")
	}

	reqID := RequestIDFromCtx(ctx)
	if reqID == "" {
		reqID = NewRequestID()
		ctx = WithRequestID(ctx, reqID)
	}
	runID := reqID
	if a.runIDFn != nil {
		if custom := a.runIDFn(input); custom != "" {
			runID = custom
		}
	}

	runCtx, cancel := context.WithCancel(ctx)
	cancelID := a.registerCancel(cancel)
	a.mu.Lock()
	a.status = lifecycle.StatusRunning
	a.lastReqID = reqID
	a.startTime = time.Now()
	a.totalRuns++
	a.lastInterrupt = nil
	a.mu.Unlock()

	defer func() {
		cancel()
		a.unregisterCancel(cancelID)
	}()

	start := time.Now()
	res, err := a.graph.Run(runCtx, runID, a.initFn(input))
	dur := time.Since(start)

	if err != nil {
		a.mu.Lock()
		if errors.Is(err, context.Canceled) {
			a.status = lifecycle.StatusCancelled
		} else {
			a.status = lifecycle.StatusFailed
		}
		a.mu.Unlock()
		return nil, err
	}

	return a.buildResponse(reqID, res, dur), nil
}

// Resume 从 HITL 中断检查点续跑状态图。
func (a *GraphAgent[S]) Resume(ctx context.Context, checkpointID string, decision stategraph.Decision) (*Response, error) {
	if a.graph == nil || a.outFn == nil {
		return nil, errors.New("graph_agent: graph 与 outFn 不能为空")
	}
	reqID := RequestIDFromCtx(ctx)
	if reqID == "" {
		reqID = NewRequestID()
		ctx = WithRequestID(ctx, reqID)
	}

	runCtx, cancel := context.WithCancel(ctx)
	cancelID := a.registerCancel(cancel)
	a.mu.Lock()
	a.status = lifecycle.StatusRunning
	a.lastReqID = reqID
	a.startTime = time.Now()
	a.lastInterrupt = nil
	a.mu.Unlock()

	defer func() {
		cancel()
		a.unregisterCancel(cancelID)
	}()

	start := time.Now()
	res, err := a.graph.Resume(runCtx, checkpointID, decision)
	dur := time.Since(start)
	if err != nil {
		a.mu.Lock()
		a.status = lifecycle.StatusFailed
		a.mu.Unlock()
		return nil, err
	}
	return a.buildResponse(reqID, res, dur), nil
}

// StreamRun 以流式事件通道执行状态图（兼容 AGUIHandler 与 EventsSeq）。
func (a *GraphAgent[S]) StreamRun(ctx context.Context, input Message) (<-chan StreamEvent, error) {
	if a.graph == nil || a.initFn == nil || a.outFn == nil {
		return nil, errors.New("graph_agent: graph、initFn 与 outFn 均不能为空")
	}
	ch := make(chan StreamEvent, 16)
	go func() {
		defer close(ch)
		reqID := RequestIDFromCtx(ctx)
		if reqID == "" {
			reqID = NewRequestID()
			ctx = WithRequestID(ctx, reqID)
		}

		send := func(ev StreamEvent) bool {
			select {
			case ch <- ev:
				return true
			case <-ctx.Done():
				return false
			}
		}

		if !send(StreamEvent{
			Type:      StreamEventThought,
			RequestID: reqID,
			Content:   fmt.Sprintf("开始执行状态图 %s", a.name),
		}) {
			return
		}

		// 通过 context 注入实时节点级观测器，避免仅在 Run 完成后一次性吐出伪流式事件。
		streamCtx := stategraph.WithStepObserver(ctx, func(se stategraph.StepEvent) {
			switch se.Kind {
			case stategraph.StepEventNodeStart:
				send(StreamEvent{
					Type:      StreamEventThought,
					RequestID: reqID,
					Content:   fmt.Sprintf("节点开始: %s (step %d)", se.Node, se.Step),
					Data:      se,
				})
			case stategraph.StepEventNodeComplete:
				send(StreamEvent{
					Type:      StreamEventThought,
					RequestID: reqID,
					Content:   fmt.Sprintf("节点完成: %s (step %d)", se.Node, se.Step),
					Data:      se,
				})
			case stategraph.StepEventError:
				send(StreamEvent{
					Type:      StreamEventError,
					RequestID: reqID,
					Content:   fmt.Sprintf("节点错误 %s: %s", se.Node, se.Error),
					Data:      se,
				})
			}
		})

		resp, err := a.Run(streamCtx, input)
		if err != nil {
			send(StreamEvent{
				Type:      StreamEventError,
				RequestID: reqID,
				Content:   err.Error(),
			})
			return
		}

		if p := a.LastInterrupt(); p != nil {
			if !send(StreamEvent{
				Type:      StreamEventToken,
				RequestID: reqID,
				Content:   resp.Content,
				Data:      *p,
			}) {
				return
			}
		} else if resp.Content != "" {
			if !send(StreamEvent{
				Type:      StreamEventToken,
				RequestID: reqID,
				Content:   resp.Content,
			}) {
				return
			}
		}

		send(StreamEvent{
			Type:      StreamEventComplete,
			RequestID: reqID,
			Content:   resp.Content,
		})
	}()
	return ch, nil
}

// EventsSeq 返回 Go 1.23+ 全事件流迭代器（提前 break 自动取消上下文）。
func (a *GraphAgent[S]) EventsSeq(ctx context.Context, input Message) iter.Seq2[StreamEvent, error] {
	return agentEventsSeq(ctx, a, input)
}

func (a *GraphAgent[S]) buildResponse(reqID string, res *stategraph.RunResult[S], dur time.Duration) *Response {
	var content string
	if res.Interrupted() {
		p := res.PendingInterrupt()
		a.mu.Lock()
		a.status = lifecycle.StatusIdle
		if p != nil {
			cp := *p
			a.lastInterrupt = &cp
		}
		a.mu.Unlock()
		if p != nil {
			if a.interruptHandler != nil {
				a.interruptHandler(*p)
			}
			content = fmt.Sprintf("[interrupted:%s] checkpoint=%s node=%s reason=%s",
				p.Message, p.CheckpointID, p.Node, p.Reason)
		}
	} else {
		a.mu.Lock()
		a.status = lifecycle.StatusCompleted
		a.mu.Unlock()
		content = a.outFn(res.State)
	}

	return &Response{
		RequestID: reqID,
		Content:   content,
		Metrics: core.Metrics{
			TotalTurns: res.Steps,
			Duration:   dur,
		},
	}
}
