// middleware.go — ReAct 核心热路径的 Run / Turn / Tool 中间件管道（Phase 1 解耦）。
//
// 设计原则：
//   - 默认路径零额外分配：未注册中间件时链构建器直接返回底层核心函数；
//   - 洋葱模型执行顺序：先注册者在外层（mw1.before → mw2.before → core → mw2.after → mw1.after）；
//   - 严守锁顺序不变式（runMu → statsMu → mu）：RunMiddleware 包裹 reactLoopCore，
//     短回路可在不抢占 runMu 的前提下直接返回。
package agent

import (
	"context"
	"time"
)

// RunRequest 描述一次 Agent 运行的入参快照。
type RunRequest struct {
	Input Message
	Cfg   loopConfig
}

// RunFunc 执行一次完整的 Agent 运行。
type RunFunc func(ctx context.Context, req RunRequest) (*Response, error)

// RunMiddleware 包裹完整 Agent Run 生命周期。
type RunMiddleware func(next RunFunc) RunFunc

// TurnRequest 描述单轮 ReAct 循环的入参快照。
type TurnRequest struct {
	History          []Message
	Turn             int
	StartTurn        int
	Cfg              loopConfig
	Tracer           Tracer
	TurnSpan         Span
	CostTracker      *CostTracker
	TotalLLMLatency  time.Duration
	TotalToolLatency time.Duration
	ToolCount        int
	NeedTiming       bool
	TurnStart        time.Time
}

// TurnFunc 执行单轮 ReAct 推理与工具调用。
type TurnFunc func(ctx context.Context, req TurnRequest) turnOutcome

// TurnMiddleware 包裹单轮 ReAct 推理。
type TurnMiddleware func(next TurnFunc) TurnFunc

// ToolExecRequest 描述单次工具调用的入参快照。
type ToolExecRequest struct {
	Call     *ToolCall
	Turn     int
	Cfg      loopConfig
	Tracer   Tracer
	TurnSpan Span
}

// ToolExecResult 描述单次工具调用的输出与耗时。
type ToolExecResult struct {
	Result  *ToolResult
	Err     error
	Latency time.Duration
}

// ToolExecFunc 执行单次工具调用。
type ToolExecFunc func(ctx context.Context, req ToolExecRequest) ToolExecResult

// ToolMiddleware 包裹单次工具调用。
type ToolMiddleware func(next ToolExecFunc) ToolExecFunc

// UseRunMiddleware 注册 Run 级中间件（链式调用，须在并发运行前配置）。
func (a *ReActAgent) UseRunMiddleware(mws ...RunMiddleware) *ReActAgent {
	for _, mw := range mws {
		if mw != nil {
			a.runMiddlewares = append(a.runMiddlewares, mw)
		}
	}
	return a
}

// UseTurnMiddleware 注册 Turn 级中间件（链式调用，须在并发运行前配置）。
func (a *ReActAgent) UseTurnMiddleware(mws ...TurnMiddleware) *ReActAgent {
	for _, mw := range mws {
		if mw != nil {
			a.turnMiddlewares = append(a.turnMiddlewares, mw)
		}
	}
	return a
}

// UseToolMiddleware 注册 Tool 级中间件（链式调用，须在并发运行前配置）。
func (a *ReActAgent) UseToolMiddleware(mws ...ToolMiddleware) *ReActAgent {
	for _, mw := range mws {
		if mw != nil {
			a.toolMiddlewares = append(a.toolMiddlewares, mw)
		}
	}
	return a
}

func chainRunMiddlewares(base RunFunc, mws []RunMiddleware) RunFunc {
	if len(mws) == 0 {
		return base
	}
	h := base
	for i := len(mws) - 1; i >= 0; i-- {
		if mws[i] != nil {
			h = mws[i](h)
		}
	}
	return h
}

func chainTurnMiddlewares(base TurnFunc, mws []TurnMiddleware) TurnFunc {
	if len(mws) == 0 {
		return base
	}
	h := base
	for i := len(mws) - 1; i >= 0; i-- {
		if mws[i] != nil {
			h = mws[i](h)
		}
	}
	return h
}

func chainToolMiddlewares(base ToolExecFunc, mws []ToolMiddleware) ToolExecFunc {
	if len(mws) == 0 {
		return base
	}
	h := base
	for i := len(mws) - 1; i >= 0; i-- {
		if mws[i] != nil {
			h = mws[i](h)
		}
	}
	return h
}

func (a *ReActAgent) buildTurnHandler() TurnFunc {
	base := func(ctx context.Context, req TurnRequest) turnOutcome {
		return a.runLoopTurn(
			ctx, req.History, req.Turn, req.StartTurn, req.Cfg,
			req.Tracer, req.TurnSpan, req.CostTracker,
			req.TotalLLMLatency, req.TotalToolLatency, req.ToolCount,
			req.NeedTiming, req.TurnStart,
		)
	}
	if len(a.turnMiddlewares) == 0 {
		return base
	}
	return chainTurnMiddlewares(base, a.turnMiddlewares)
}

func (a *ReActAgent) buildToolHandler() ToolExecFunc {
	base := func(ctx context.Context, req ToolExecRequest) ToolExecResult {
		res, err, latency := a.executeSingleTool(ctx, req.Call, req.Turn, req.Cfg, req.Tracer, req.TurnSpan)
		return ToolExecResult{Result: res, Err: err, Latency: latency}
	}
	hasWM := a.capCache != nil && a.capCache.worldTracker != nil
	if len(a.toolMiddlewares) == 0 && !hasWM {
		return base
	}
	mws := a.toolMiddlewares
	if hasWM {
		mws = append(append([]ToolMiddleware(nil), mws...), worldModelToolMiddleware(a))
	}
	return chainToolMiddlewares(base, mws)
}

// worldModelToolMiddleware 封装工具执行前后的世界模型快照（实际回溯校验在 processToolResult 之后由调用方收尾）。
func worldModelToolMiddleware(a *ReActAgent) ToolMiddleware {
	return func(next ToolExecFunc) ToolExecFunc {
		return func(ctx context.Context, req ToolExecRequest) ToolExecResult {
			a.wmSnapshotBeforeTool()
			return next(ctx, req)
		}
	}
}
