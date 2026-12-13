// Package competitors 是框架无关的可复现横向基准框架（Phase 3 第 1 项）。
//
// 设计约束（见 AGENTS.md §2.1/§2.2）：
//   - 除 Synth 自身（pkg 公共 API + 内置 wasm 沙箱）外，不 import 任何
//     Eino / ADK-Go / Genkit 依赖。竞品臂以 AdapterSpec 与不可用占位
//     实现呈现，须维护者批准后方可接入（见 ADAPTERS.md）。
//   - 所有场景由确定性 MockLLM 驱动，零网络、零外部服务、零临时文件写入。
//
// 指标口径（每个指标的作用域都写在 Metrics 的 *Scope / *Source 字段里，
// 结果 JSON 不含时间戳、主机名与随机顺序，便于 diff 与 CI 校验）：
//   - cold_start_us：NewPool -> 首个会话完成（进程内框架冷启动近似，
//     不含 OS exec 与动态链接；进程级冷启动需在外部用 `time` 包裹可执行文件）。
//   - peak_rss_bytes：进程峰值 RSS。Linux 取 /proc/self/status 的 VmHWM；
//     其他平台回退 runtime.MemStats.Sys（近似值，来源写在 rss_source）。
//   - react_overhead_us_per_turn：每轮 ReAct 调度开销 = 50 次运行总耗时 ÷ 总轮数，
//     MockLLM 零延迟、工具为零操作，故不含推理与网络时间。
//   - wasm_instantiate_us：已编译模块的「匿名实例化 + 常量函数调用 + 关闭」均值。
//   - binary_bytes：当前可执行文件（`go test` 下即测试二进制）的大小。
//
// 所有计数都取观测值：turns_executed 来自 MockLLM 的 CallTools 调用计数，
// 与 sessions × turns_per_session 对账失败时运行直接报错。耗时类字段统一取
// 整数微秒，不足 1µs 记 1µs 地板值，避免把真实开销抹成 0。
package competitors
