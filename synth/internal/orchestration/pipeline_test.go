package orchestration

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// TestPipeline_Success 测试流水线成功执行
func TestPipeline_Success(t *testing.T) {
	pipeline := NewPipeline(10 * time.Second)

	// 添加三个阶段：大写转换 -> 添加前缀 -> 添加后缀
	err := pipeline.AddStage(&Stage{
		Name: "uppercase",
		Handler: func(ctx context.Context, input string) (string, error) {
			return strings.ToUpper(input), nil
		},
		Timeout: 2 * time.Second,
		OnError: ErrorAbort,
	})
	if err != nil {
		t.Fatalf("添加阶段失败: %v", err)
	}

	err = pipeline.AddStage(&Stage{
		Name: "add_prefix",
		Handler: func(ctx context.Context, input string) (string, error) {
			return "[PREFIX] " + input, nil
		},
		Timeout: 2 * time.Second,
		OnError: ErrorAbort,
	})
	if err != nil {
		t.Fatalf("添加阶段失败: %v", err)
	}

	err = pipeline.AddStage(&Stage{
		Name: "add_suffix",
		Handler: func(ctx context.Context, input string) (string, error) {
			return input + " [SUFFIX]", nil
		},
		Timeout: 2 * time.Second,
		OnError: ErrorAbort,
	})
	if err != nil {
		t.Fatalf("添加阶段失败: %v", err)
	}

	// 执行流水线
	result, err := pipeline.Execute(context.Background(), "hello")
	if err != nil {
		t.Fatalf("执行流水线失败: %v", err)
	}

	// 验证结果
	if result.Status != PipelineStatusSuccess {
		t.Errorf("期望状态 %s, 得到 %s", PipelineStatusSuccess, result.Status)
	}

	expected := "[PREFIX] HELLO [SUFFIX]"
	if result.FinalOutput != expected {
		t.Errorf("期望输出 %q, 得到 %q", expected, result.FinalOutput)
	}

	if len(result.StageResults) != 3 {
		t.Errorf("期望 3 个阶段结果, 得到 %d", len(result.StageResults))
	}

	// 验证每个阶段的输入输出
	if result.StageResults[0].Input != "hello" {
		t.Errorf("第一阶段输入期望 %q, 得到 %q", "hello", result.StageResults[0].Input)
	}
	if result.StageResults[0].Output != "HELLO" {
		t.Errorf("第一阶段输出期望 %q, 得到 %q", "HELLO", result.StageResults[0].Output)
	}

	if result.StageResults[1].Input != "HELLO" {
		t.Errorf("第二阶段输入期望 %q, 得到 %q", "HELLO", result.StageResults[1].Input)
	}
	if result.StageResults[1].Output != "[PREFIX] HELLO" {
		t.Errorf("第二阶段输出期望 %q, 得到 %q", "[PREFIX] HELLO", result.StageResults[1].Output)
	}

	if result.StageResults[2].Input != "[PREFIX] HELLO" {
		t.Errorf("第三阶段输入期望 %q, 得到 %q", "[PREFIX] HELLO", result.StageResults[2].Input)
	}
	if result.StageResults[2].Output != expected {
		t.Errorf("第三阶段输出期望 %q, 得到 %q", expected, result.StageResults[2].Output)
	}

	t.Logf("✓ 流水线成功执行: %s -> %s", "hello", result.FinalOutput)
}

// TestPipeline_AbortOnError 测试遇到错误时中止流水线
func TestPipeline_AbortOnError(t *testing.T) {
	pipeline := NewPipeline(10 * time.Second)

	executedStages := []string{}

	err := pipeline.AddStage(&Stage{
		Name: "stage1",
		Handler: func(ctx context.Context, input string) (string, error) {
			executedStages = append(executedStages, "stage1")
			return input + "_stage1", nil
		},
		OnError: ErrorAbort,
	})
	if err != nil {
		t.Fatalf("添加阶段失败: %v", err)
	}

	err = pipeline.AddStage(&Stage{
		Name: "stage2_fail",
		Handler: func(ctx context.Context, input string) (string, error) {
			executedStages = append(executedStages, "stage2_fail")
			return "", errors.New("stage2 执行失败")
		},
		OnError: ErrorAbort,
	})
	if err != nil {
		t.Fatalf("添加阶段失败: %v", err)
	}

	err = pipeline.AddStage(&Stage{
		Name: "stage3",
		Handler: func(ctx context.Context, input string) (string, error) {
			executedStages = append(executedStages, "stage3")
			return input + "_stage3", nil
		},
		OnError: ErrorAbort,
	})
	if err != nil {
		t.Fatalf("添加阶段失败: %v", err)
	}

	result, err := pipeline.Execute(context.Background(), "start")

	// 验证流水线返回错误
	if err == nil {
		t.Error("期望返回错误, 但执行成功")
	}

	// 验证状态为失败
	if result.Status != PipelineStatusFailed {
		t.Errorf("期望状态 %s, 得到 %s", PipelineStatusFailed, result.Status)
	}

	// 验证只执行了前两个阶段
	if len(executedStages) != 2 {
		t.Errorf("期望执行 2 个阶段, 实际执行 %d 个: %v", len(executedStages), executedStages)
	}

	// 验证第三阶段未执行
	if len(executedStages) > 2 && executedStages[2] == "stage3" {
		t.Error("第三阶段不应该被执行")
	}

	t.Logf("✓ 流水线正确中止: 执行了 %v", executedStages)
}

// TestPipeline_SkipOnError 测试跳过失败的阶段
func TestPipeline_SkipOnError(t *testing.T) {
	pipeline := NewPipeline(10 * time.Second)

	executedStages := []string{}

	err := pipeline.AddStage(&Stage{
		Name: "stage1",
		Handler: func(ctx context.Context, input string) (string, error) {
			executedStages = append(executedStages, "stage1")
			return input + "_stage1", nil
		},
		OnError: ErrorSkip,
	})
	if err != nil {
		t.Fatalf("添加阶段失败: %v", err)
	}

	err = pipeline.AddStage(&Stage{
		Name: "stage2_fail",
		Handler: func(ctx context.Context, input string) (string, error) {
			executedStages = append(executedStages, "stage2_fail")
			return "", errors.New("stage2 执行失败")
		},
		OnError: ErrorSkip,
	})
	if err != nil {
		t.Fatalf("添加阶段失败: %v", err)
	}

	err = pipeline.AddStage(&Stage{
		Name: "stage3",
		Handler: func(ctx context.Context, input string) (string, error) {
			executedStages = append(executedStages, "stage3")
			return input + "_stage3", nil
		},
		OnError: ErrorSkip,
	})
	if err != nil {
		t.Fatalf("添加阶段失败: %v", err)
	}

	result, err := pipeline.Execute(context.Background(), "start")

	// 验证流水线返回错误（因为有阶段失败）
	if err == nil {
		t.Error("期望返回错误, 但执行成功")
	}

	// 验证状态为部分成功
	if result.Status != PipelineStatusPartial {
		t.Errorf("期望状态 %s, 得到 %s", PipelineStatusPartial, result.Status)
	}

	// 验证所有阶段都执行了
	if len(executedStages) != 3 {
		t.Errorf("期望执行 3 个阶段, 实际执行 %d 个: %v", len(executedStages), executedStages)
	}

	// 验证第三阶段的输入是第二阶段的输入（因为第二阶段失败，输入保持不变）
	if result.StageResults[2].Input != "start_stage1" {
		t.Errorf("第三阶段输入期望 %q, 得到 %q", "start_stage1", result.StageResults[2].Input)
	}

	t.Logf("✓ 流水线正确跳过失败阶段: 执行了 %v", executedStages)
}

// TestPipeline_RetryOnError 测试重试失败的阶段
func TestPipeline_RetryOnError(t *testing.T) {
	pipeline := NewPipeline(10 * time.Second)

	attemptCount := 0
	maxAttempts := 3

	err := pipeline.AddStage(&Stage{
		Name: "retry_stage",
		Handler: func(ctx context.Context, input string) (string, error) {
			attemptCount++
			if attemptCount < maxAttempts {
				return "", errors.New("临时错误")
			}
			return input + "_success", nil
		},
		OnError:    ErrorRetry,
		MaxRetries: 3,
	})
	if err != nil {
		t.Fatalf("添加阶段失败: %v", err)
	}

	result, err := pipeline.Execute(context.Background(), "start")

	// 验证最终成功
	if err != nil {
		t.Errorf("期望最终成功, 但返回错误: %v", err)
	}

	if result.Status != PipelineStatusSuccess {
		t.Errorf("期望状态 %s, 得到 %s", PipelineStatusSuccess, result.Status)
	}

	// 验证重试了 3 次
	if attemptCount != maxAttempts {
		t.Errorf("期望尝试 %d 次, 实际尝试 %d 次", maxAttempts, attemptCount)
	}

	// 验证重试计数
	if result.StageResults[0].RetryCount != 2 {
		t.Errorf("期望重试计数 2, 得到 %d", result.StageResults[0].RetryCount)
	}

	t.Logf("✓ 流水线正确重试: 尝试了 %d 次, 重试了 %d 次", attemptCount, result.StageResults[0].RetryCount)
}

// TestPipeline_RetryExhausted 测试重试次数耗尽
func TestPipeline_RetryExhausted(t *testing.T) {
	pipeline := NewPipeline(10 * time.Second)

	attemptCount := 0

	err := pipeline.AddStage(&Stage{
		Name: "always_fail",
		Handler: func(ctx context.Context, input string) (string, error) {
			attemptCount++
			return "", errors.New("持续失败")
		},
		OnError:    ErrorRetry,
		MaxRetries: 2,
	})
	if err != nil {
		t.Fatalf("添加阶段失败: %v", err)
	}

	result, err := pipeline.Execute(context.Background(), "start")

	// 验证最终失败
	if err == nil {
		t.Error("期望返回错误, 但执行成功")
	}

	if result.Status != PipelineStatusFailed {
		t.Errorf("期望状态 %s, 得到 %s", PipelineStatusFailed, result.Status)
	}

	// 验证尝试了 3 次（1 次初始 + 2 次重试）
	if attemptCount != 3 {
		t.Errorf("期望尝试 3 次, 实际尝试 %d 次", attemptCount)
	}

	t.Logf("✓ 流水线重试次数耗尽: 尝试了 %d 次", attemptCount)
}

// TestPipeline_Timeout 测试流水线超时
func TestPipeline_Timeout(t *testing.T) {
	pipeline := NewPipeline(100 * time.Millisecond)

	err := pipeline.AddStage(&Stage{
		Name: "slow_stage",
		Handler: func(ctx context.Context, input string) (string, error) {
			select {
			case <-time.After(200 * time.Millisecond):
				return input, nil
			case <-ctx.Done():
				return "", ctx.Err()
			}
		},
		OnError: ErrorAbort,
	})
	if err != nil {
		t.Fatalf("添加阶段失败: %v", err)
	}

	result, err := pipeline.Execute(context.Background(), "start")

	// 验证超时错误
	if err == nil {
		t.Error("期望返回超时错误, 但执行成功")
	}

	if result.Status != PipelineStatusFailed {
		t.Errorf("期望状态 %s, 得到 %s", PipelineStatusFailed, result.Status)
	}

	t.Logf("✓ 流水线正确超时: %v", err)
}

// TestPipeline_StageTimeout 测试单个阶段超时
func TestPipeline_StageTimeout(t *testing.T) {
	pipeline := NewPipeline(10 * time.Second)

	err := pipeline.AddStage(&Stage{
		Name: "slow_stage",
		Handler: func(ctx context.Context, input string) (string, error) {
			select {
			case <-time.After(200 * time.Millisecond):
				return input, nil
			case <-ctx.Done():
				return "", ctx.Err()
			}
		},
		Timeout: 50 * time.Millisecond,
		OnError: ErrorAbort,
	})
	if err != nil {
		t.Fatalf("添加阶段失败: %v", err)
	}

	result, err := pipeline.Execute(context.Background(), "start")

	// 验证超时错误
	if err == nil {
		t.Error("期望返回超时错误, 但执行成功")
	}

	if result.Status != PipelineStatusFailed {
		t.Errorf("期望状态 %s, 得到 %s", PipelineStatusFailed, result.Status)
	}

	t.Logf("✓ 阶段正确超时: %v", err)
}

// TestPipeline_ContextCancellation 测试上下文取消
func TestPipeline_ContextCancellation(t *testing.T) {
	pipeline := NewPipeline(10 * time.Second)

	ctx, cancel := context.WithCancel(context.Background())

	err := pipeline.AddStage(&Stage{
		Name: "stage1",
		Handler: func(ctx context.Context, input string) (string, error) {
			return input + "_stage1", nil
		},
		OnError: ErrorAbort,
	})
	if err != nil {
		t.Fatalf("添加阶段失败: %v", err)
	}

	err = pipeline.AddStage(&Stage{
		Name: "stage2",
		Handler: func(ctx context.Context, input string) (string, error) {
			cancel() // 取消上下文
			return input + "_stage2", nil
		},
		OnError: ErrorAbort,
	})
	if err != nil {
		t.Fatalf("添加阶段失败: %v", err)
	}

	err = pipeline.AddStage(&Stage{
		Name: "stage3",
		Handler: func(ctx context.Context, input string) (string, error) {
			return input + "_stage3", nil
		},
		OnError: ErrorAbort,
	})
	if err != nil {
		t.Fatalf("添加阶段失败: %v", err)
	}

	result, err := pipeline.Execute(ctx, "start")

	// 验证取消错误
	if err == nil {
		t.Error("期望返回取消错误, 但执行成功")
	}

	if result.Status != PipelineStatusFailed {
		t.Errorf("期望状态 %s, 得到 %s", PipelineStatusFailed, result.Status)
	}

	t.Logf("✓ 流水线正确响应上下文取消: %v", err)
}

// TestPipeline_EmptyPipeline 测试空流水线
// 与跨语言契约一致（cross-language-spec.json orchestration/pipeline_empty_stages）：
// 空流水线（无任何阶段）应返回错误。
func TestPipeline_EmptyPipeline(t *testing.T) {
	pipeline := NewPipeline(10 * time.Second)

	_, err := pipeline.Execute(context.Background(), "start")

	// 验证报错（空流水线应返回错误，符合双线契约）
	if err == nil {
		t.Error("空流水线应返回错误, 但执行成功")
	}

	t.Logf("✓ 空流水线正确处理: %v", err)
}

// TestPipeline_DuplicateStageName 测试重复的阶段名称
func TestPipeline_DuplicateStageName(t *testing.T) {
	pipeline := NewPipeline(10 * time.Second)

	err := pipeline.AddStage(&Stage{
		Name: "duplicate",
		Handler: func(ctx context.Context, input string) (string, error) {
			return input, nil
		},
	})
	if err != nil {
		t.Fatalf("添加第一阶段失败: %v", err)
	}

	err = pipeline.AddStage(&Stage{
		Name: "duplicate",
		Handler: func(ctx context.Context, input string) (string, error) {
			return input, nil
		},
	})

	if err == nil {
		t.Error("期望返回重复名称错误, 但成功添加")
	}

	t.Logf("✓ 正确检测重复名称: %v", err)
}

// TestPipeline_InvalidStage 测试无效的阶段配置
func TestPipeline_InvalidStage(t *testing.T) {
	pipeline := NewPipeline(10 * time.Second)

	// 测试空名称
	err := pipeline.AddStage(&Stage{
		Name: "",
		Handler: func(ctx context.Context, input string) (string, error) {
			return input, nil
		},
	})
	if err == nil {
		t.Error("期望返回空名称错误")
	}

	// 测试空处理函数
	err = pipeline.AddStage(&Stage{
		Name:    "test",
		Handler: nil,
	})
	if err == nil {
		t.Error("期望返回空处理函数错误")
	}

	t.Logf("✓ 正确验证阶段配置")
}

// TestPipeline_Events 测试事件发射
func TestPipeline_Events(t *testing.T) {
	pipeline := NewPipeline(10 * time.Second)

	err := pipeline.AddStage(&Stage{
		Name: "stage1",
		Handler: func(ctx context.Context, input string) (string, error) {
			return input + "_stage1", nil
		},
		OnError: ErrorAbort,
	})
	if err != nil {
		t.Fatalf("添加阶段失败: %v", err)
	}

	events := pipeline.Events()
	eventCount := 0

	// 启动一个 goroutine 收集事件
	done := make(chan bool)
	go func() {
		for {
			select {
			case _, ok := <-events:
				if !ok {
					done <- true
					return
				}
				eventCount++
			case <-time.After(100 * time.Millisecond):
				done <- true
				return
			}
		}
	}()

	_, err = pipeline.Execute(context.Background(), "start")
	if err != nil {
		t.Fatalf("执行流水线失败: %v", err)
	}

	<-done

	// 验证至少收到了一些事件（pipeline_started, stage_started, stage_completed, pipeline_completed）
	if eventCount < 4 {
		t.Errorf("期望至少 4 个事件, 收到 %d 个", eventCount)
	}

	t.Logf("✓ 正确发射事件: %d 个", eventCount)
}

// TestPipeline_GetStages 测试获取阶段列表
func TestPipeline_GetStages(t *testing.T) {
	pipeline := NewPipeline(10 * time.Second)

	err := pipeline.AddStage(&Stage{
		Name: "stage1",
		Handler: func(ctx context.Context, input string) (string, error) {
			return input, nil
		},
	})
	if err != nil {
		t.Fatalf("添加阶段失败: %v", err)
	}

	err = pipeline.AddStage(&Stage{
		Name: "stage2",
		Handler: func(ctx context.Context, input string) (string, error) {
			return input, nil
		},
	})
	if err != nil {
		t.Fatalf("添加阶段失败: %v", err)
	}

	stages := pipeline.GetStages()

	if len(stages) != 2 {
		t.Errorf("期望 2 个阶段, 得到 %d", len(stages))
	}

	if stages[0].Name != "stage1" {
		t.Errorf("期望第一阶段名称 %q, 得到 %q", "stage1", stages[0].Name)
	}

	if stages[1].Name != "stage2" {
		t.Errorf("期望第二阶段名称 %q, 得到 %q", "stage2", stages[1].Name)
	}

	t.Logf("✓ 正确获取阶段列表: %d 个", len(stages))
}

// TestPipeline_StageCount 测试获取阶段数量
func TestPipeline_StageCount(t *testing.T) {
	pipeline := NewPipeline(10 * time.Second)

	if pipeline.StageCount() != 0 {
		t.Errorf("期望 0 个阶段, 得到 %d", pipeline.StageCount())
	}

	err := pipeline.AddStage(&Stage{
		Name: "stage1",
		Handler: func(ctx context.Context, input string) (string, error) {
			return input, nil
		},
	})
	if err != nil {
		t.Fatalf("添加阶段失败: %v", err)
	}

	if pipeline.StageCount() != 1 {
		t.Errorf("期望 1 个阶段, 得到 %d", pipeline.StageCount())
	}

	t.Logf("✓ 正确获取阶段数量: %d", pipeline.StageCount())
}

// TestPipeline_DefaultValues 测试默认值设置
func TestPipeline_DefaultValues(t *testing.T) {
	pipeline := NewPipeline(0) // 应该使用默认超时

	if pipeline.timeout != defaultPipelineTimeout {
		t.Errorf("期望默认超时 %v, 得到 %v", defaultPipelineTimeout, pipeline.timeout)
	}

	err := pipeline.AddStage(&Stage{
		Name: "stage1",
		Handler: func(ctx context.Context, input string) (string, error) {
			return input, nil
		},
		// 不设置 Timeout 和 OnError
	})
	if err != nil {
		t.Fatalf("添加阶段失败: %v", err)
	}

	stages := pipeline.GetStages()
	if stages[0].Timeout != defaultStageTimeout {
		t.Errorf("期望默认阶段超时 %v, 得到 %v", defaultStageTimeout, stages[0].Timeout)
	}

	if stages[0].OnError != ErrorAbort {
		t.Errorf("期望默认错误策略 %s, 得到 %s", ErrorAbort, stages[0].OnError)
	}

	t.Logf("✓ 正确设置默认值")
}

// ---- StateGraph 收敛补充用例：三种错误策略 / 超时 / 事件顺序 / 并发 ----

// addStageForTest 注册阶段，失败即终止测试。
func addStageForTest(t *testing.T, pipeline *Pipeline, stage *Stage) {
	t.Helper()
	if err := pipeline.AddStage(stage); err != nil {
		t.Fatalf("添加阶段 %q 失败: %v", stage.Name, err)
	}
}

// drainPipelineEvents 取出当前已缓冲的全部事件（Execute 返回后事件已同步入队）。
func drainPipelineEvents(pipeline *Pipeline) []*PipelineEvent {
	events := make([]*PipelineEvent, 0, 8)
	for {
		select {
		case ev := <-pipeline.Events():
			events = append(events, ev)
		default:
			return events
		}
	}
}

// TestPipeline_AbortWrapsStageErrorAndStops 校验 abort 策略：错误可解出原错误、
// 携带阶段名、终止后续阶段、状态 failed 且无最终输出。
func TestPipeline_AbortWrapsStageErrorAndStops(t *testing.T) {
	boom := errors.New("stage boom")
	pipeline := NewPipeline(5 * time.Second)

	addStageForTest(t, pipeline, &Stage{
		Name:    "a",
		Handler: func(_ context.Context, in string) (string, error) { return in + "_a", nil },
		OnError: ErrorAbort,
	})

	addStageForTest(t, pipeline, &Stage{
		Name:    "b",
		Handler: func(_ context.Context, _ string) (string, error) { return "", boom },
		OnError: ErrorAbort,
	})

	var downstreamRan atomic.Bool
	addStageForTest(t, pipeline, &Stage{
		Name: "c",
		Handler: func(_ context.Context, in string) (string, error) {
			downstreamRan.Store(true)
			return in, nil
		},
		OnError: ErrorAbort,
	})

	result, err := pipeline.Execute(context.Background(), "start")

	if err == nil {
		t.Fatal("abort 策略应返回错误")
	}
	if !errors.Is(err, boom) {
		t.Errorf("返回错误应可解出阶段错误, 得到 %v", err)
	}
	if !strings.Contains(err.Error(), "stage 'b' failed") {
		t.Errorf("错误应携带阶段名, 得到 %v", err)
	}
	if result.Status != PipelineStatusFailed {
		t.Errorf("期望状态 %s, 得到 %s", PipelineStatusFailed, result.Status)
	}
	if len(result.StageResults) != 2 {
		t.Fatalf("期望 2 个阶段结果, 得到 %d", len(result.StageResults))
	}
	if sr := result.StageResults[1]; sr.Status != StepFailed || sr.Error == nil {
		t.Errorf("第二阶段应为 failed 且带错误, 得到 %+v", sr)
	}
	if result.FinalOutput != "" {
		t.Errorf("中止时不应有最终输出, 得到 %q", result.FinalOutput)
	}
	if downstreamRan.Load() {
		t.Error("abort 后第四阶段不应执行")
	}

	var failed *PipelineEvent
	for _, ev := range drainPipelineEvents(pipeline) {
		if ev.Type == "stage_failed" {
			failed = ev
		}
	}
	if failed == nil || failed.StageName != "b" {
		t.Fatalf("应发射 stage_failed(b) 事件, 得到 %+v", failed)
	}
	data, ok := failed.Data.(map[string]any)
	if !ok {
		t.Fatalf("stage_failed 事件数据应为 map, 得到 %T", failed.Data)
	}
	if data["error"] != boom.Error() {
		t.Errorf("stage_failed.error 期望 %q, 得到 %v", boom.Error(), data["error"])
	}
	if _, ok := data["duration"]; !ok {
		t.Error("stage_failed 事件缺少 duration")
	}
	if data["retry_count"] != 0 {
		t.Errorf("stage_failed.retry_count 期望 0, 得到 %v", data["retry_count"])
	}
}

// TestPipeline_SkipMarksStageSkipped 校验 skip 策略：失败阶段记为 skipped 并保留
// 错误，后续阶段沿用失败前的输入，流水线状态为 partial。
func TestPipeline_SkipMarksStageSkipped(t *testing.T) {
	boom := errors.New("skip boom")
	pipeline := NewPipeline(5 * time.Second)

	addStageForTest(t, pipeline, &Stage{
		Name:    "a",
		Handler: func(_ context.Context, in string) (string, error) { return in + "_a", nil },
		OnError: ErrorSkip,
	})
	addStageForTest(t, pipeline, &Stage{
		Name:    "b",
		Handler: func(_ context.Context, _ string) (string, error) { return "", boom },
		OnError: ErrorSkip,
	})
	addStageForTest(t, pipeline, &Stage{
		Name:    "c",
		Handler: func(_ context.Context, in string) (string, error) { return in + "_c", nil },
		OnError: ErrorSkip,
	})

	result, err := pipeline.Execute(context.Background(), "start")

	if err == nil {
		t.Fatal("存在跳过阶段时应返回错误")
	}
	if !strings.Contains(err.Error(), "stages skipped") {
		t.Errorf("错误应说明跳过阶段, 得到 %v", err)
	}
	if result.Status != PipelineStatusPartial {
		t.Errorf("期望状态 %s, 得到 %s", PipelineStatusPartial, result.Status)
	}
	if len(result.StageResults) != 3 {
		t.Fatalf("期望 3 个阶段结果, 得到 %d", len(result.StageResults))
	}

	skipped := result.StageResults[1]
	if skipped.Status != StepSkipped {
		t.Errorf("第二阶段期望 %s, 得到 %s", StepSkipped, skipped.Status)
	}
	if !errors.Is(skipped.Error, boom) {
		t.Errorf("跳过阶段应保留原错误, 得到 %v", skipped.Error)
	}
	if skipped.Output != "" {
		t.Errorf("跳过阶段不应有输出, 得到 %q", skipped.Output)
	}
	if result.StageResults[2].Input != "start_a" {
		t.Errorf("第三阶段输入应沿用失败前输入, 期望 %q, 得到 %q", "start_a", result.StageResults[2].Input)
	}
	if result.FinalOutput != "start_a_c" {
		t.Errorf("最终输出期望 %q, 得到 %q", "start_a_c", result.FinalOutput)
	}
}

// TestPipeline_RetryCountAndEvents 校验 retry 策略：重试成功后 RetryCount 与
// stage_retrying 事件数据一致。
func TestPipeline_RetryCountAndEvents(t *testing.T) {
	attempts := 0
	pipeline := NewPipeline(5 * time.Second)

	addStageForTest(t, pipeline, &Stage{
		Name: "flaky",
		Handler: func(_ context.Context, in string) (string, error) {
			attempts++
			if attempts < 3 {
				return "", errors.New("临时错误")
			}
			return in + "_ok", nil
		},
		OnError:    ErrorRetry,
		MaxRetries: 3,
	})

	result, err := pipeline.Execute(context.Background(), "start")

	if err != nil {
		t.Fatalf("重试成功时不应返回错误: %v", err)
	}
	if attempts != 3 {
		t.Errorf("期望尝试 3 次, 实际 %d 次", attempts)
	}
	if result.Status != PipelineStatusSuccess {
		t.Errorf("期望状态 %s, 得到 %s", PipelineStatusSuccess, result.Status)
	}
	if result.StageResults[0].RetryCount != 2 {
		t.Errorf("期望重试计数 2, 得到 %d", result.StageResults[0].RetryCount)
	}
	if result.FinalOutput != "start_ok" {
		t.Errorf("最终输出期望 %q, 得到 %q", "start_ok", result.FinalOutput)
	}

	var retries []*PipelineEvent
	for _, ev := range drainPipelineEvents(pipeline) {
		if ev.Type == "stage_retrying" {
			retries = append(retries, ev)
		}
	}
	if len(retries) != 2 {
		t.Fatalf("期望 2 个 stage_retrying 事件, 得到 %d", len(retries))
	}
	for i, ev := range retries {
		if ev.StageName != "flaky" {
			t.Errorf("stage_retrying.StageName 期望 %q, 得到 %q", "flaky", ev.StageName)
		}
		data, ok := ev.Data.(map[string]any)
		if !ok {
			t.Fatalf("stage_retrying 事件数据应为 map, 得到 %T", ev.Data)
		}
		if data["retry"] != i+1 {
			t.Errorf("第 %d 次重试事件 retry 期望 %d, 得到 %v", i+1, i+1, data["retry"])
		}
		if data["max_retries"] != 3 {
			t.Errorf("max_retries 期望 3, 得到 %v", data["max_retries"])
		}
	}
}

// TestPipeline_RetryExhaustedWrapsError 校验 retry 耗尽：按 MaxRetries 重试后
// 中止，错误携带重试次数且可解出原错误。
func TestPipeline_RetryExhaustedWrapsError(t *testing.T) {
	boom := errors.New("持续失败")
	attempts := 0
	pipeline := NewPipeline(5 * time.Second)

	addStageForTest(t, pipeline, &Stage{
		Name: "always_fail",
		Handler: func(_ context.Context, _ string) (string, error) {
			attempts++
			return "", boom
		},
		OnError:    ErrorRetry,
		MaxRetries: 2,
	})

	result, err := pipeline.Execute(context.Background(), "start")

	if err == nil {
		t.Fatal("重试耗尽应返回错误")
	}
	if !errors.Is(err, boom) {
		t.Errorf("返回错误应可解出阶段错误, 得到 %v", err)
	}
	if !strings.Contains(err.Error(), "failed after 2 retries") {
		t.Errorf("错误应携带重试次数, 得到 %v", err)
	}
	if attempts != 3 {
		t.Errorf("期望尝试 3 次（1 次初始 + 2 次重试）, 实际 %d 次", attempts)
	}
	if result.Status != PipelineStatusFailed {
		t.Errorf("期望状态 %s, 得到 %s", PipelineStatusFailed, result.Status)
	}
	if result.StageResults[0].RetryCount != 2 {
		t.Errorf("期望重试计数 2, 得到 %d", result.StageResults[0].RetryCount)
	}
	if result.FinalOutput != "" {
		t.Errorf("中止时不应有最终输出, 得到 %q", result.FinalOutput)
	}
}

// TestPipeline_GlobalTimeoutAbortsRemainingStages 校验全局超时：阻塞阶段按
// ctx 失败，后续阶段不再执行。
func TestPipeline_GlobalTimeoutAbortsRemainingStages(t *testing.T) {
	pipeline := NewPipeline(100 * time.Millisecond)

	addStageForTest(t, pipeline, &Stage{
		Name:    "fast",
		Handler: func(_ context.Context, in string) (string, error) { return in + "_fast", nil },
		OnError: ErrorAbort,
	})
	addStageForTest(t, pipeline, &Stage{
		Name: "blocked",
		Handler: func(ctx context.Context, _ string) (string, error) {
			<-ctx.Done()
			return "", ctx.Err()
		},
		OnError: ErrorAbort,
	})

	var thirdRan atomic.Bool
	addStageForTest(t, pipeline, &Stage{
		Name: "third",
		Handler: func(_ context.Context, in string) (string, error) {
			thirdRan.Store(true)
			return in, nil
		},
		OnError: ErrorAbort,
	})

	result, err := pipeline.Execute(context.Background(), "start")

	if err == nil {
		t.Fatal("全局超时应返回错误")
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("期望 DeadlineExceeded, 得到 %v", err)
	}
	if result.Status != PipelineStatusFailed {
		t.Errorf("期望状态 %s, 得到 %s", PipelineStatusFailed, result.Status)
	}
	if len(result.StageResults) != 2 {
		t.Errorf("期望 2 个阶段结果, 得到 %d", len(result.StageResults))
	}
	if thirdRan.Load() {
		t.Error("全局超时后第三阶段不应执行")
	}
	if result.FinalOutput != "" {
		t.Errorf("中止时不应有最终输出, 得到 %q", result.FinalOutput)
	}
}

// TestPipeline_StageTimeoutRespectsSkip 校验阶段超时归入该阶段失败，并按
// OnError 策略处理（skip 时继续后续阶段）。
func TestPipeline_StageTimeoutRespectsSkip(t *testing.T) {
	pipeline := NewPipeline(5 * time.Second)

	addStageForTest(t, pipeline, &Stage{
		Name: "slow",
		Handler: func(ctx context.Context, _ string) (string, error) {
			<-ctx.Done()
			return "", ctx.Err()
		},
		Timeout: 30 * time.Millisecond,
		OnError: ErrorSkip,
	})
	addStageForTest(t, pipeline, &Stage{
		Name:    "next",
		Handler: func(_ context.Context, in string) (string, error) { return in + "_next", nil },
		OnError: ErrorAbort,
	})

	result, err := pipeline.Execute(context.Background(), "start")

	if err == nil {
		t.Fatal("阶段超时且 skip 时应返回错误")
	}
	if result.Status != PipelineStatusPartial {
		t.Errorf("期望状态 %s, 得到 %s", PipelineStatusPartial, result.Status)
	}
	if len(result.StageResults) != 2 {
		t.Fatalf("期望 2 个阶段结果, 得到 %d", len(result.StageResults))
	}
	if result.StageResults[0].Status != StepSkipped {
		t.Errorf("超时阶段期望 %s, 得到 %s", StepSkipped, result.StageResults[0].Status)
	}
	if !errors.Is(result.StageResults[0].Error, context.DeadlineExceeded) {
		t.Errorf("超时阶段应保留 DeadlineExceeded, 得到 %v", result.StageResults[0].Error)
	}
	if result.StageResults[1].Input != "start" {
		t.Errorf("后续阶段应沿用超时前输入, 期望 %q, 得到 %q", "start", result.StageResults[1].Input)
	}
	if result.FinalOutput != "start_next" {
		t.Errorf("最终输出期望 %q, 得到 %q", "start_next", result.FinalOutput)
	}
}

// TestPipeline_CancelledContextSkipsAllStages 校验执行前已取消的上下文：不产生
// 阶段结果，状态 failed，仅发射 pipeline_started/pipeline_completed。
func TestPipeline_CancelledContextSkipsAllStages(t *testing.T) {
	pipeline := NewPipeline(5 * time.Second)

	var ran atomic.Bool
	addStageForTest(t, pipeline, &Stage{
		Name: "a",
		Handler: func(_ context.Context, in string) (string, error) {
			ran.Store(true)
			return in, nil
		},
		OnError: ErrorAbort,
	})

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	result, err := pipeline.Execute(ctx, "start")

	if err == nil {
		t.Fatal("已取消的上下文应返回错误")
	}
	if !errors.Is(err, context.Canceled) {
		t.Errorf("期望 context.Canceled, 得到 %v", err)
	}
	if result.Status != PipelineStatusFailed {
		t.Errorf("期望状态 %s, 得到 %s", PipelineStatusFailed, result.Status)
	}
	if len(result.StageResults) != 0 {
		t.Errorf("阶段边界取消不应产生阶段结果, 得到 %d", len(result.StageResults))
	}
	if ran.Load() {
		t.Error("已取消的上下文不应执行阶段")
	}
	if result.FinalOutput != "" {
		t.Errorf("取消时不应有最终输出, 得到 %q", result.FinalOutput)
	}

	events := drainPipelineEvents(pipeline)
	if len(events) != 2 || events[0].Type != "pipeline_started" || events[1].Type != "pipeline_completed" {
		t.Fatalf("期望仅 pipeline_started/pipeline_completed, 得到 %d 个事件", len(events))
	}
}

// TestPipeline_EventOrder 校验事件类型顺序与 Data 字段语义。
func TestPipeline_EventOrder(t *testing.T) {
	pipeline := NewPipeline(5 * time.Second)

	addStageForTest(t, pipeline, &Stage{
		Name:    "a",
		Handler: func(_ context.Context, in string) (string, error) { return in + "_a", nil },
		OnError: ErrorAbort,
	})
	addStageForTest(t, pipeline, &Stage{
		Name:    "b",
		Handler: func(_ context.Context, in string) (string, error) { return in + "_b", nil },
		OnError: ErrorAbort,
	})

	result, err := pipeline.Execute(context.Background(), "in")
	if err != nil {
		t.Fatalf("执行流水线失败: %v", err)
	}

	want := []struct {
		typ   string
		stage string
	}{
		{"pipeline_started", ""},
		{"stage_started", "a"},
		{"stage_completed", "a"},
		{"stage_started", "b"},
		{"stage_completed", "b"},
		{"pipeline_completed", ""},
	}
	events := drainPipelineEvents(pipeline)
	if len(events) != len(want) {
		t.Fatalf("期望 %d 个事件, 得到 %d", len(want), len(events))
	}
	for i, w := range want {
		if events[i].Type != w.typ || events[i].StageName != w.stage {
			t.Errorf("第 %d 个事件期望 (%s,%s), 得到 (%s,%s)",
				i, w.typ, w.stage, events[i].Type, events[i].StageName)
		}
	}

	started, ok := events[0].Data.(map[string]any)
	if !ok || started["stages"] != 2 || started["input"] != "in" {
		t.Errorf("pipeline_started 数据不符: %v", events[0].Data)
	}
	stageStarted, ok := events[1].Data.(map[string]any)
	if !ok || stageStarted["input_length"] != len("in") {
		t.Errorf("stage_started 数据不符: %v", events[1].Data)
	}
	completed, ok := events[2].Data.(map[string]any)
	if !ok || completed["output_length"] != len("in_a") {
		t.Errorf("stage_completed 数据不符: %v", events[2].Data)
	}
	done, ok := events[5].Data.(map[string]any)
	if !ok || done["status"] != PipelineStatusSuccess || done["error"] != nil {
		t.Errorf("pipeline_completed 数据不符: %v", events[5].Data)
	}
	if result.FinalOutput != "in_a_b" {
		t.Errorf("最终输出期望 %q, 得到 %q", "in_a_b", result.FinalOutput)
	}
}

// TestPipeline_ConcurrentExecute 校验同一 Pipeline 并发执行互不干扰。
func TestPipeline_ConcurrentExecute(t *testing.T) {
	pipeline := NewPipeline(5 * time.Second)

	addStageForTest(t, pipeline, &Stage{
		Name:    "upper",
		Handler: func(_ context.Context, in string) (string, error) { return strings.ToUpper(in), nil },
		OnError: ErrorAbort,
	})
	addStageForTest(t, pipeline, &Stage{
		Name:    "suffix",
		Handler: func(_ context.Context, in string) (string, error) { return in + "!", nil },
		OnError: ErrorAbort,
	})

	const n = 4
	errs := make(chan error, n)
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			in := fmt.Sprintf("task-%d", i)
			result, err := pipeline.Execute(context.Background(), in)
			if err != nil {
				errs <- err
				return
			}
			want := strings.ToUpper(in) + "!"
			if result.FinalOutput != want {
				errs <- fmt.Errorf("输入 %q 的最终输出期望 %q, 得到 %q", in, want, result.FinalOutput)
			}
		}(i)
	}
	wg.Wait()
	close(errs)

	for err := range errs {
		t.Error(err)
	}
}
