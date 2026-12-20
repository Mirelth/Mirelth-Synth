package orchestration

import (
	"context"
	"fmt"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Mirelth/Mirelth-Synth/v9/synth/internal/agent/stategraph"
)

const (
	defaultPipelineTimeout  = 10 * time.Minute
	defaultStageTimeout     = 2 * time.Minute
	defaultMaxStageRetries  = 3
	pipelineEventBufferSize = 50
)

// ErrorStrategy 错误处理策略
type ErrorStrategy string

const (
	// ErrorAbort 中止整个流水线
	ErrorAbort ErrorStrategy = "abort"
	// ErrorSkip 跳过当前阶段，继续执行下一阶段
	ErrorSkip ErrorStrategy = "skip"
	// ErrorRetry 重试当前阶段
	ErrorRetry ErrorStrategy = "retry"
)

// PipelineStatus 流水线状态
type PipelineStatus string

const (
	// PipelineStatusSuccess 所有阶段都成功完成
	PipelineStatusSuccess PipelineStatus = "success"
	// PipelineStatusPartial 部分阶段成功，部分失败或跳过
	PipelineStatusPartial PipelineStatus = "partial"
	// PipelineStatusFailed 流水线失败（中止或所有阶段都失败）
	PipelineStatusFailed PipelineStatus = "failed"
)

// StageHandler 阶段处理函数类型
// 接收上下文和输入字符串，返回输出字符串和错误
type StageHandler func(ctx context.Context, input string) (output string, err error)

// Stage 流水线阶段定义
type Stage struct {
	Name       string        `json:"name"`                  // 阶段名称
	Handler    StageHandler  `json:"-"`                     // 处理函数
	Timeout    time.Duration `json:"timeout"`               // 阶段超时时间
	OnError    ErrorStrategy `json:"on_error"`              // 错误处理策略
	MaxRetries int           `json:"max_retries,omitempty"` // 最大重试次数（仅当 OnError=ErrorRetry 时有效）
}

// StageResult 单个阶段的执行结果
type StageResult struct {
	StageName  string        `json:"stage_name"`       // 阶段名称
	Status     StepStatus    `json:"status"`           // 执行状态
	Input      string        `json:"input"`            // 输入数据
	Output     string        `json:"output,omitempty"` // 输出数据
	Error      error         `json:"error,omitempty"`  // 错误信息
	Duration   time.Duration `json:"duration"`         // 执行耗时
	StartTime  time.Time     `json:"start_time"`       // 开始时间
	EndTime    time.Time     `json:"end_time"`         // 结束时间
	RetryCount int           `json:"retry_count"`      // 重试次数
}

// PipelineResult 流水线执行结果
type PipelineResult struct {
	StageResults []StageResult  `json:"stage_results"`          // 各阶段结果
	Duration     time.Duration  `json:"duration"`               // 总执行耗时
	Status       PipelineStatus `json:"status"`                 // 流水线状态
	StartTime    time.Time      `json:"start_time"`             // 开始时间
	EndTime      time.Time      `json:"end_time"`               // 结束时间
	FinalOutput  string         `json:"final_output,omitempty"` // 最终输出
	Error        error          `json:"error,omitempty"`        // 错误信息
}

// PipelineEvent 流水线事件
type PipelineEvent struct {
	Type      string    `json:"type"`                 // 事件类型
	Timestamp time.Time `json:"timestamp"`            // 时间戳
	StageName string    `json:"stage_name,omitempty"` // 阶段名称
	Data      any       `json:"data,omitempty"`       // 事件数据
}

// Pipeline 流水线协作模式
// 按顺序执行多个阶段，前一阶段的输出作为下一阶段的输入。
//
// 执行由状态图内核驱动（见 pipelineRun.compile）：每个 Stage 编译为图上的
// 一个节点，阶段之间用条件边串联；abort/retry 策略下阶段失败时条件边返回
// 空串终止图，skip 策略照常指向下一阶段。Execute 不再手工遍历阶段。
type Pipeline struct {
	mu      sync.RWMutex
	stages  []*Stage
	eventCh chan *PipelineEvent
	timeout time.Duration // 全局超时
}

// NewPipeline 创建新的流水线
func NewPipeline(timeout time.Duration) *Pipeline {
	if timeout <= 0 {
		timeout = defaultPipelineTimeout
	}

	return &Pipeline{
		stages:  make([]*Stage, 0),
		eventCh: make(chan *PipelineEvent, pipelineEventBufferSize),
		timeout: timeout,
	}
}

// AddStage 添加阶段到流水线
func (p *Pipeline) AddStage(stage *Stage) error {
	p.mu.Lock()
	defer p.mu.Unlock()

	if stage.Name == "" {
		return fmt.Errorf("stage name is required")
	}
	if stage.Handler == nil {
		return fmt.Errorf("stage handler is required")
	}

	// 检查名称是否重复
	for _, s := range p.stages {
		if s.Name == stage.Name {
			return fmt.Errorf("duplicate stage name: %s", stage.Name)
		}
	}

	// 设置默认值
	if stage.Timeout <= 0 {
		stage.Timeout = defaultStageTimeout
	}
	if stage.OnError == "" {
		stage.OnError = ErrorAbort
	}
	if stage.MaxRetries <= 0 && stage.OnError == ErrorRetry {
		stage.MaxRetries = defaultMaxStageRetries
	}

	p.stages = append(p.stages, stage)
	return nil
}

// pipelineRunSeq 为每次 Execute 生成唯一 runID（状态图要求非空且隔离运行历史）。
var pipelineRunSeq atomic.Int64

// pipelineStageSnapshot 是可 JSON 往返的阶段执行快照，随 StateGraph 状态流转。
type pipelineStageSnapshot struct {
	StageName  string `json:"stage_name"`
	Status     string `json:"status"`
	Input      string `json:"input,omitempty"`
	Output     string `json:"output,omitempty"`
	ErrorMsg   string `json:"error_msg,omitempty"`
	DurationNS int64  `json:"duration_ns"`
	RetryCount int    `json:"retry_count,omitempty"`
}

// pipelineState 是编译后状态图的真实状态类型（支持 JSON 往返与检查点持久化）。
// 原始 Go error 仍保留在 pipelineRun.err 中以维持 errors.Is 语义。
type pipelineState struct {
	Input   string                  `json:"input"`
	Aborted bool                    `json:"aborted,omitempty"`
	ErrMsg  string                  `json:"err_msg,omitempty"`
	Results []pipelineStageSnapshot `json:"results,omitempty"`
}

// pipelineRun 是一次 Execute 的编译产物与运行期共享状态。
// 线性链在同一超步内只有一个节点，阶段之间不会并发；mu 保护状态以显式声明
// 并发安全，并覆盖状态图路由器与节点函数之间的读写。
type pipelineRun struct {
	pipeline *Pipeline
	ctx      context.Context // 全局超时/取消上下文（阶段超时从它派生）
	stages   []*Stage

	mu      sync.Mutex
	results []StageResult
	input   string
	aborted bool
	err     error
}

// Execute 执行流水线
// 把阶段序列编译为状态图后执行一次：每个阶段一个节点，前一阶段的输出作为
// 下一阶段的输入。空流水线（无任何阶段）返回错误。
func (p *Pipeline) Execute(ctx context.Context, input string) (*PipelineResult, error) {
	p.mu.RLock()
	stages := make([]*Stage, len(p.stages))
	copy(stages, p.stages)
	timeout := p.timeout
	p.mu.RUnlock()

	if len(stages) == 0 {
		return nil, fmt.Errorf("pipeline: no stages defined")
	}
	if ctx == nil {
		ctx = context.Background()
	}

	startTime := time.Now()

	result := &PipelineResult{
		StageResults: make([]StageResult, 0, len(stages)),
		StartTime:    startTime,
		Status:       PipelineStatusSuccess,
	}

	// 创建带全局超时的上下文
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	r := &pipelineRun{
		pipeline: p,
		ctx:      runCtx,
		stages:   stages,
		input:    input,
	}

	p.emitEvent("pipeline_started", "", map[string]any{
		"stages": len(stages),
		"input":  input,
	})

	// 全局超时与取消只在阶段边界或阶段内部生效（与旧实现一致），因此内核用
	// WithoutCancel 驱动：图本身不被 ctx 打断，语义由各阶段节点自行判定。
	if _, runErr := r.compile().Run(context.WithoutCancel(runCtx),
		fmt.Sprintf("pipeline-run-%d", pipelineRunSeq.Add(1)), pipelineState{Input: input}); runErr != nil {
		// 状态图内核失败（校验/预算/节点 panic）属于实现缺陷，按中止处理。
		r.abortWith(runErr)
	}

	result.StageResults = r.stageResults()
	pipelineErr := r.errValue()

	// 设置最终输出和状态
	if r.isAborted() {
		result.Status = PipelineStatusFailed
	} else {
		result.FinalOutput = r.currentInput()

		// 检查是否有跳过的阶段
		hasSkipped := false
		hasFailed := false
		skippedStages := []string{}
		for _, sr := range result.StageResults {
			if sr.Status == StepSkipped {
				hasSkipped = true
				skippedStages = append(skippedStages, sr.StageName)
			}
			if sr.Status == StepFailed {
				hasFailed = true
			}
		}

		if hasFailed {
			result.Status = PipelineStatusFailed
		} else if hasSkipped {
			result.Status = PipelineStatusPartial
			pipelineErr = fmt.Errorf("stages skipped: %v", skippedStages)
		} else {
			result.Status = PipelineStatusSuccess
		}
	}

	result.EndTime = time.Now()
	result.Duration = result.EndTime.Sub(startTime)
	result.Error = pipelineErr

	p.emitEvent("pipeline_completed", "", map[string]any{
		"status":   result.Status,
		"duration": result.Duration,
		"error":    pipelineErr,
	})

	return result, pipelineErr
}

// compile 把阶段序列编译为状态图：每个 Stage 一个节点，阶段间用条件边串联。
// abort/retry 策略下阶段失败即终止，因此条件边在 aborted 时返回空串。
func (r *pipelineRun) compile() *stategraph.Graph[pipelineState] {
	graph := stategraph.New[pipelineState]("pipeline").
		WithMaxSteps(len(r.stages) + 1)

	for i, stage := range r.stages {
		index := i
		graph.AddNode(stage.Name, func(_ context.Context, state pipelineState) (pipelineState, error) {
			return r.runStage(index, state), nil
		})
	}
	graph.SetEntry(r.stages[0].Name)

	for i := 0; i+1 < len(r.stages); i++ {
		next := r.stages[i+1].Name
		graph.AddConditionalEdge(r.stages[i].Name, func(state pipelineState) string {
			if state.Aborted || r.isAborted() {
				return "" // 空串表示终止：后续阶段不再执行
			}
			return next
		}, next)
	}
	return graph
}

// runStage 执行第 index 个阶段，更新并返回新的 pipelineState。
func (r *pipelineRun) runStage(index int, state pipelineState) pipelineState {
	if state.Aborted || r.isAborted() {
		state.Aborted = true
		return state
	}
	// 阶段边界处的全局超时/取消：与旧实现一致，此时不产生阶段结果。
	if err := r.ctx.Err(); err != nil {
		r.abortWith(err)
		state.Aborted = true
		state.ErrMsg = err.Error()
		return state
	}

	stage := r.stages[index]
	stageResult := r.executeStage(stage, state.Input)

	// 如果阶段失败且策略是 Skip，将状态改为 Skipped
	if stageResult.Status == StepFailed && stage.OnError == ErrorSkip {
		stageResult.Status = StepSkipped
	}
	r.appendResult(stageResult)

	snap := pipelineStageSnapshot{
		StageName:  stageResult.StageName,
		Status:     string(stageResult.Status),
		Input:      stageResult.Input,
		Output:     stageResult.Output,
		DurationNS: stageResult.Duration.Nanoseconds(),
		RetryCount: stageResult.RetryCount,
	}
	if stageResult.Error != nil {
		snap.ErrorMsg = stageResult.Error.Error()
	}
	state.Results = append(append([]pipelineStageSnapshot(nil), state.Results...), snap)

	// 根据阶段状态和错误策略决定下一步
	if stageResult.Status == StepFailed {
		switch stage.OnError {
		case ErrorAbort:
			err := fmt.Errorf("stage '%s' failed: %w", stage.Name, stageResult.Error)
			r.abortWith(err)
			state.Aborted = true
			state.ErrMsg = err.Error()

		case ErrorSkip:
			// 跳过当前阶段，继续使用之前的输入（input 保持不变）

		case ErrorRetry:
			// 重试逻辑已在 executeStage 中处理
			// 如果仍然失败，则中止流水线
			err := fmt.Errorf("stage '%s' failed after %d retries: %w",
				stage.Name, stageResult.RetryCount, stageResult.Error)
			r.abortWith(err)
			state.Aborted = true
			state.ErrMsg = err.Error()
		}
	}
	if state.Aborted || r.isAborted() {
		state.Aborted = true
		return state
	}

	// 更新输入为当前阶段的输出
	if stageResult.Status == StepCompleted {
		r.setInput(stageResult.Output)
		state.Input = stageResult.Output
	}
	return state
}

// executeStage 执行单个阶段：阶段超时、重试与事件发射的唯一实现。
func (r *pipelineRun) executeStage(stage *Stage, input string) StageResult {
	startTime := time.Now()

	result := StageResult{
		StageName: stage.Name,
		Status:    StepRunning,
		Input:     input,
		StartTime: startTime,
	}

	r.pipeline.emitEvent("stage_started", stage.Name, map[string]any{
		"input_length": len(input),
	})

	// 创建带超时的上下文
	stageCtx, cancel := context.WithTimeout(r.ctx, stage.Timeout)
	defer cancel()

	// 使用 goroutine + select 包装 handler 调用，确保能响应 context 取消
	type handlerResult struct {
		output string
		err    error
	}
	// 优化（perf-v2）：复用同一个结果 channel，避免每次重试分配新 channel
	resultCh := make(chan handlerResult, 1)

	go func() {
		output, err := stage.Handler(stageCtx, input)
		resultCh <- handlerResult{output: output, err: err}
	}()

	// 等待 handler 完成或 context 取消
	var output string
	var err error
	select {
	case hr := <-resultCh:
		output = hr.output
		err = hr.err
	case <-stageCtx.Done():
		err = stageCtx.Err()
	}

	result.EndTime = time.Now()
	result.Duration = result.EndTime.Sub(startTime)

	if err != nil {
		result.Status = StepFailed
		result.Error = err

		// 如果需要重试，进行重试
		if stage.OnError == ErrorRetry && stage.MaxRetries > 0 {
			for retry := 0; retry < stage.MaxRetries; retry++ {
				// 检查上下文是否已取消
				select {
				case <-stageCtx.Done():
					result.Error = stageCtx.Err()
					return result
				default:
				}

				result.RetryCount++
				r.pipeline.emitEvent("stage_retrying", stage.Name, map[string]any{
					"retry":       retry + 1,
					"max_retries": stage.MaxRetries,
				})

				// 重试前等待一小段时间（指数退避）
				backoff := time.Duration(retry+1) * 100 * time.Millisecond
				select {
				case <-time.After(backoff):
				case <-r.ctx.Done():
					// 全局超时/取消发生在退避期：沿用旧实现的最小结果，
					// 由下一个阶段的边界检查统一置为中止。
					return StageResult{Error: r.ctx.Err()}
				}

				// 优化（perf-v2）：复用同一个 resultCh，排空后重用
				select {
				case <-resultCh:
				default:
				}
				go func() {
					o, e := stage.Handler(stageCtx, input)
					resultCh <- handlerResult{output: o, err: e}
				}()

				select {
				case hr := <-resultCh:
					output = hr.output
					err = hr.err
				case <-stageCtx.Done():
					err = stageCtx.Err()
				}

				result.EndTime = time.Now()
				result.Duration = result.EndTime.Sub(startTime)

				if err == nil {
					// 重试成功
					result.Status = StepCompleted
					result.Output = output
					result.Error = nil
					break
				}
			}
		}

		if result.Status == StepFailed {
			r.pipeline.emitEvent("stage_failed", stage.Name, map[string]any{
				"error":       err.Error(),
				"duration":    result.Duration,
				"retry_count": result.RetryCount,
			})
			return result
		}
	}

	// 执行成功
	result.Status = StepCompleted
	result.Output = output

	r.pipeline.emitEvent("stage_completed", stage.Name, map[string]any{
		"output_length": len(output),
		"duration":      result.Duration,
	})

	return result
}

// isAborted 报告流水线是否已终止。
func (r *pipelineRun) isAborted() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.aborted
}

// abortWith 记录终止原因；只在首次终止时生效。
func (r *pipelineRun) abortWith(err error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.aborted {
		return
	}
	r.aborted = true
	r.err = err
}

// errValue 返回终止原因（未终止时为 nil）。
func (r *pipelineRun) errValue() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.err
}

// appendResult 记录一个阶段结果。
func (r *pipelineRun) appendResult(sr StageResult) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.results = append(r.results, sr)
}

// stageResults 返回阶段结果副本。
func (r *pipelineRun) stageResults() []StageResult {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]StageResult, len(r.results))
	copy(out, r.results)
	return out
}

// currentInput 返回当前阶段的输入。
func (r *pipelineRun) currentInput() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.input
}

// setInput 把本阶段输出设为下一阶段输入。
func (r *pipelineRun) setInput(input string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.input = input
}

// emitEvent 发射事件
func (p *Pipeline) emitEvent(eventType, stageName string, data any) {
	select {
	case p.eventCh <- &PipelineEvent{
		Type:      eventType,
		Timestamp: time.Now(),
		StageName: stageName,
		Data:      data,
	}:
	default:
		// 事件通道已满，丢弃事件
	}
}

// Events 返回事件通道
func (p *Pipeline) Events() <-chan *PipelineEvent {
	return p.eventCh
}

// GetStages 获取所有阶段（只读副本）
func (p *Pipeline) GetStages() []*Stage {
	p.mu.RLock()
	defer p.mu.RUnlock()

	stages := make([]*Stage, len(p.stages))
	copy(stages, p.stages)
	return stages
}

// StageCount 获取阶段数量
func (p *Pipeline) StageCount() int {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return len(p.stages)
}
