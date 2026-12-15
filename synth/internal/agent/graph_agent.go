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
	cancelActive  context.CancelFunc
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
		name:   name,
		graph:  graph,
		initFn: initFn,
		outFn:  outFn,
		status: lifecycle.StatusIdle,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(a)
		}
	}
	return a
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

// Stop 取消当前正在进行的图执行。
func (a *GraphAgent[S]) Stop() {
	a.mu.Lock()
	cancel := a.cancelActive
	a.status = lifecycle.StatusCancelled
	a.mu.Unlock()
	if cancel != nil {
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
	a.mu.Lock()
	a.status = lifecycle.StatusRunning
	a.lastReqID = reqID
	a.startTime = time.Now()
	a.totalRuns++
	a.lastInterrupt = nil
	a.cancelActive = cancel
	a.mu.Unlock()

	defer func() {
		cancel()
		a.mu.Lock()
		a.cancelActive = nil
		a.mu.Unlock()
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
	a.mu.Lock()
	a.status = lifecycle.StatusRunning
	a.lastReqID = reqID
	a.startTime = time.Now()
	a.lastInterrupt = nil
	a.cancelActive = cancel
	a.mu.Unlock()

	defer func() {
		cancel()
		a.mu.Lock()
		a.cancelActive = nil
		a.mu.Unlock()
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

		resp, err := a.Run(ctx, input)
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
