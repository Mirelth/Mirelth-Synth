// typed-dx 示例：现代 Go 泛型 DX 三件套。
//
// 演示 synth/pkg/core 的：
//   - NewTypedTool[In, Out]：struct tag 自动生成 JSON Schema，入参强类型反序列化，
//     输出强类型序列化，消除手写 Schema 与 map[string]any 样板；
//   - RunTyped[T]：Agent 自由文本 → 结构化 T，校验失败自动带错误重试；
//   - RunContext[Deps]：强类型依赖注入，可直接作为 context 传入工具与 Agent。
//
// 无需 API Key：使用 testutil.MockProvider 模拟 LLM。
// 运行：cd synth && go run ./ecosystem/examples/typed-dx/
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log"

	synth "github.com/Mirelth/Mirelth-Synth/v9/synth/pkg/core"
	"github.com/Mirelth/Mirelth-Synth/v9/synth/testutil"
)

// WeatherInput 是工具入参：json tag 决定字段名，jsonschema tag 补充约束。
// 无 omitempty 的字段自动成为 required；有 omitempty 的字段可选。
type WeatherInput struct {
	City string `json:"city" jsonschema:"description=城市名称"`
	Days int    `json:"days,omitempty" jsonschema:"minimum=1,maximum=7"`
}

// WeatherReport 是工具强类型输出。
type WeatherReport struct {
	City    string `json:"city"`
	Temp    int    `json:"temp"`
	Summary string `json:"summary"`
}

// Forecast 是 RunTyped 的结构化输出目标。
type Forecast struct {
	City string `json:"city"`
	Temp int    `json:"temp"`
}

// WeatherService 是注入的业务依赖抽象，单测可替换为替身。
type WeatherService interface {
	Forecast(city string) WeatherReport
}

// AppDeps 是 RunContext 的强类型依赖集合。
type AppDeps struct {
	Weather WeatherService
}

// stubWeather 是示例用天气服务实现。
type stubWeather struct{}

func (stubWeather) Forecast(city string) WeatherReport {
	return WeatherReport{City: city, Temp: 26, Summary: "多云"}
}

// run 执行示例主体，返回工具结果与 RunTyped 强类型输出，便于测试复用。
func run(ctx context.Context) (WeatherReport, Forecast, error) {
	deps := AppDeps{Weather: stubWeather{}}
	rc := synth.NewRunContext(ctx, deps)

	// RunContext 可直接作为 ctx 使用，工具闭包从中取得强类型依赖。
	weatherTool := synth.NewTypedTool("weather", "查询城市天气",
		func(ctx context.Context, in WeatherInput) (WeatherReport, error) {
			_ = ctx
			return rc.Deps.Weather.Forecast(in.City), nil
		})

	// 1) 工具：自动 Schema + 强类型入参
	fmt.Println("== NewTypedTool ==")
	fmt.Println("自动生成的 JSON Schema:")
	fmt.Println(string(weatherTool.Parameters()))

	res, err := weatherTool.Execute(rc, json.RawMessage(`{"city":"上海","days":2}`))
	if err != nil {
		return WeatherReport{}, Forecast{}, err
	}
	if res.IsError {
		return WeatherReport{}, Forecast{}, fmt.Errorf("工具返回错误: %s", res.Content)
	}
	var report WeatherReport
	if err := json.Unmarshal([]byte(res.Content), &report); err != nil {
		return WeatherReport{}, Forecast{}, err
	}
	fmt.Printf("工具强类型结果: %+v\n\n", report)

	// 2) Agent：自由文本 → 结构化 Forecast，校验失败会自动重试。
	fmt.Println("== RunTyped ==")
	mock := testutil.NewMockProvider(`{"city":"上海","temp":27}`)
	ag, err := synth.NewAgent("typed-bot", "你是天气助手", mock, synth.WithMaxTurns(2))
	if err != nil {
		return WeatherReport{}, Forecast{}, err
	}
	forecast, err := synth.RunTyped[Forecast](rc, ag, synth.UserMessage("上海现在多少度？"))
	if err != nil {
		return WeatherReport{}, Forecast{}, err
	}
	fmt.Printf("RunTyped 强类型输出: %+v\n\n", forecast)

	// 3) RunContext：强类型依赖注入
	fmt.Println("== RunContext ==")
	fmt.Printf("注入依赖类型: %T\n", rc.Deps.Weather)
	fmt.Printf("依赖返回: %+v\n", rc.Deps.Weather.Forecast("北京"))

	return report, forecast, nil
}

func main() {
	if _, _, err := run(context.Background()); err != nil {
		log.Fatalf("typed-dx 示例失败: %v", err)
	}
}
