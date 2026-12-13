// Package orchestration 提供 Synth 的编排模式实现：Pipeline、Handoff、DAG、
// GroupChat、Debate、MapReduce 等。
//
// # 执行内核收敛到 StateGraph
//
// 工作流类编排统一编译为 internal/agent/stategraph 的状态图后执行：workflow
// 与 DAG 已在 Batch 6 前两项完成收敛；本包 Pipeline 同样把每个 Stage 编译为
// 图上的一个节点，阶段之间用条件边串联，abort/retry 策略下的阶段失败通过
// 条件边返回空串终止图，skip 策略照常指向下一阶段。Pipeline.Execute 只做
// 「快照定义 → 编译 → 执行一次 → 汇总结果」，不再手工遍历阶段，阶段重试与
// 超时只有 executeStage 一处实现。
//
// Debate、MapReduce、GroupChat 属于协作模式（多 Agent 协商、聚合统计、共享
// 会话），不是图执行引擎，不参与本次向 StateGraph 的收敛，仍按各自模式的
// 独立实现执行。
package orchestration
