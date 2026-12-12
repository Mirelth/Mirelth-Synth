package main

import (
	"fmt"
	"sort"
	"strings"
)

const (
	severityHigh   = "high"
	severityMedium = "medium"
	severityLow    = "low"
	severityNone   = "none"

	// podRestartWarnThreshold 超过该重启次数视为中危信号。
	podRestartWarnThreshold = 5
	// warningEventAggregateThreshold 同名 Warning 事件累计达到该次数升级为中危。
	warningEventAggregateThreshold = 3
)

// severityRank 将级别映射为可比较的数值，none 永远不触发门禁。
func severityRank(s string) int {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case severityHigh:
		return 3
	case severityMedium:
		return 2
	case severityLow:
		return 1
	default:
		return 0
	}
}

// normalizeFailOn 校验并规范化 CI 门禁阈值。
func normalizeFailOn(raw string) (string, error) {
	v := strings.ToLower(strings.TrimSpace(raw))
	if v == "" {
		return severityHigh, nil
	}
	switch v {
	case severityHigh, severityMedium, severityLow, severityNone:
		return v, nil
	default:
		return "", fmt.Errorf("非法 --fail-on 取值 %q（允许 high/medium/low/none）", raw)
	}
}

// ===== kubectl -o json 的最小结构映射（只解析诊断所需字段） =====

type k8sObjectMeta struct {
	Name      string `json:"name"`
	Namespace string `json:"namespace"`
}

type k8sCondition struct {
	Type    string `json:"type"`
	Status  string `json:"status"`
	Reason  string `json:"reason"`
	Message string `json:"message"`
}

type k8sNode struct {
	Metadata k8sObjectMeta `json:"metadata"`
	Spec     struct {
		Unschedulable bool `json:"unschedulable"`
	} `json:"spec"`
	Status struct {
		Conditions []k8sCondition `json:"conditions"`
	} `json:"status"`
}

type k8sNodeList struct {
	Items []k8sNode `json:"items"`
}

type k8sContainerStateDetail struct {
	Reason   string `json:"reason"`
	Message  string `json:"message"`
	ExitCode int    `json:"exitCode"`
}

type k8sContainerState struct {
	Waiting    *k8sContainerStateDetail `json:"waiting"`
	Terminated *k8sContainerStateDetail `json:"terminated"`
}

type k8sContainerStatus struct {
	Name         string            `json:"name"`
	Ready        bool              `json:"ready"`
	RestartCount int               `json:"restartCount"`
	State        k8sContainerState `json:"state"`
	LastState    k8sContainerState `json:"lastState"`
}

type k8sPod struct {
	Metadata k8sObjectMeta `json:"metadata"`
	Status   struct {
		Phase                 string               `json:"phase"`
		Reason                string               `json:"reason"`
		Message               string               `json:"message"`
		ContainerStatuses     []k8sContainerStatus `json:"containerStatuses"`
		InitContainerStatuses []k8sContainerStatus `json:"initContainerStatuses"`
	} `json:"status"`
}

type k8sPodList struct {
	Items []k8sPod `json:"items"`
}

type k8sEvent struct {
	Metadata       k8sObjectMeta `json:"metadata"`
	Type           string        `json:"type"`
	Reason         string        `json:"reason"`
	Message        string        `json:"message"`
	Count          int           `json:"count"`
	InvolvedObject struct {
		Kind      string `json:"kind"`
		Name      string `json:"name"`
		Namespace string `json:"namespace"`
	} `json:"involvedObject"`
}

type k8sEventList struct {
	Items []k8sEvent `json:"items"`
}

// ===== 诊断结果结构 =====

// finding 是一条结构化诊断结论；severity 取值 high/medium/low。
type finding struct {
	RuleID    string `json:"rule_id"`
	Severity  string `json:"severity"`
	Kind      string `json:"kind"`
	Namespace string `json:"namespace,omitempty"`
	Name      string `json:"name"`
	Summary   string `json:"summary"`
	Evidence  string `json:"evidence,omitempty"`
}

type severityCounts struct {
	High   int `json:"high"`
	Medium int `json:"medium"`
	Low    int `json:"low"`
}

type gateDecision struct {
	FailOn  string `json:"fail_on"`
	Blocked bool   `json:"blocked"`
}

type nodeScan struct {
	Source   string    `json:"source"`
	Nodes    int       `json:"nodes"`
	Ready    int       `json:"ready"`
	Findings []finding `json:"findings"`
	Error    string    `json:"error,omitempty"`
}

type podScan struct {
	Source      string    `json:"source"`
	Pods        int       `json:"pods"`
	ProblemPods int       `json:"problem_pods"`
	Findings    []finding `json:"findings"`
	Error       string    `json:"error,omitempty"`
}

type eventScan struct {
	Source   string    `json:"source"`
	Warnings int       `json:"warnings"`
	Findings []finding `json:"findings"`
	Error    string    `json:"error,omitempty"`
}

// triageSnapshot 汇总一次巡检的全部采样结果。
type triageSnapshot struct {
	Nodes  nodeScan
	Pods   podScan
	Events eventScan
}

func (s triageSnapshot) findings() []finding {
	all := make([]finding, 0, len(s.Nodes.Findings)+len(s.Pods.Findings)+len(s.Events.Findings))
	all = append(all, s.Nodes.Findings...)
	all = append(all, s.Pods.Findings...)
	all = append(all, s.Events.Findings...)
	sortFindings(all)
	return all
}

func (s triageSnapshot) errors() []string {
	var errs []string
	if s.Nodes.Error != "" {
		errs = append(errs, "nodes: "+s.Nodes.Error)
	}
	if s.Pods.Error != "" {
		errs = append(errs, "pods: "+s.Pods.Error)
	}
	if s.Events.Error != "" {
		errs = append(errs, "events: "+s.Events.Error)
	}
	return errs
}

// ===== 分析与判定 =====

var podFatalWaitingReasons = map[string]bool{
	"CrashLoopBackOff":           true,
	"ImagePullBackOff":           true,
	"ErrImagePull":               true,
	"CreateContainerConfigError": true,
	"CreateContainerError":       true,
	"RunContainerError":          true,
	"InvalidImageName":           true,
}

// analyzeNodes 从节点状态中提取不可用信号。
func analyzeNodes(list k8sNodeList) []finding {
	out := make([]finding, 0, len(list.Items))
	for _, node := range list.Items {
		name := node.Metadata.Name
		readyKnown := false
		for _, cond := range node.Status.Conditions {
			switch cond.Type {
			case "Ready":
				readyKnown = true
				if cond.Status != "True" {
					out = append(out, finding{
						RuleID:   "NODE-001",
						Severity: severityHigh,
						Kind:     "Node",
						Name:     name,
						Summary:  "节点 Ready 条件为 " + cond.Status,
						Evidence: joinNonEmpty(cond.Reason, cond.Message),
					})
				}
			case "MemoryPressure", "DiskPressure", "PIDPressure":
				if cond.Status == "True" {
					out = append(out, finding{
						RuleID:   "NODE-002",
						Severity: severityHigh,
						Kind:     "Node",
						Name:     name,
						Summary:  cond.Type + " 压力条件已触发",
						Evidence: joinNonEmpty(cond.Reason, cond.Message),
					})
				}
			}
		}
		if !readyKnown {
			out = append(out, finding{
				RuleID:   "NODE-004",
				Severity: severityMedium,
				Kind:     "Node",
				Name:     name,
				Summary:  "节点缺少 Ready 条件",
			})
		}
		if node.Spec.Unschedulable {
			out = append(out, finding{
				RuleID:   "NODE-003",
				Severity: severityMedium,
				Kind:     "Node",
				Name:     name,
				Summary:  "节点已被标记为不可调度（cordon）",
			})
		}
	}
	return out
}

// analyzePods 从 Pod 状态中提取故障信号。
func analyzePods(list k8sPodList) []finding {
	out := make([]finding, 0, len(list.Items))
	for _, pod := range list.Items {
		meta := pod.Metadata
		status := pod.Status

		switch status.Phase {
		case "Failed":
			out = append(out, finding{
				RuleID:    "POD-001",
				Severity:  severityHigh,
				Kind:      "Pod",
				Namespace: meta.Namespace,
				Name:      meta.Name,
				Summary:   "Pod 处于 Failed 终态",
				Evidence:  joinNonEmpty(status.Reason, status.Message),
			})
		case "Unknown":
			out = append(out, finding{
				RuleID:    "POD-002",
				Severity:  severityMedium,
				Kind:      "Pod",
				Namespace: meta.Namespace,
				Name:      meta.Name,
				Summary:   "Pod 状态未知",
				Evidence:  joinNonEmpty(status.Reason, status.Message),
			})
		case "Pending":
			out = append(out, finding{
				RuleID:    "POD-003",
				Severity:  severityMedium,
				Kind:      "Pod",
				Namespace: meta.Namespace,
				Name:      meta.Name,
				Summary:   "Pod 处于 Pending（调度或拉镜像未完成）",
				Evidence:  joinNonEmpty(status.Reason, status.Message),
			})
		}

		statuses := make([]k8sContainerStatus, 0, len(status.InitContainerStatuses)+len(status.ContainerStatuses))
		statuses = append(statuses, status.InitContainerStatuses...)
		statuses = append(statuses, status.ContainerStatuses...)

		for _, cs := range statuses {
			if cs.State.Waiting != nil && podFatalWaitingReasons[cs.State.Waiting.Reason] {
				out = append(out, finding{
					RuleID:    "POD-004",
					Severity:  severityHigh,
					Kind:      "Pod",
					Namespace: meta.Namespace,
					Name:      meta.Name,
					Summary:   "容器 " + cs.Name + " 等待于 " + cs.State.Waiting.Reason,
					Evidence:  joinNonEmpty(cs.State.Waiting.Reason, cs.State.Waiting.Message),
				})
			}
			if reason := oomKilledReason(cs); reason != "" {
				out = append(out, finding{
					RuleID:    "POD-005",
					Severity:  severityHigh,
					Kind:      "Pod",
					Namespace: meta.Namespace,
					Name:      meta.Name,
					Summary:   "容器 " + cs.Name + " 因 " + reason + " 终止",
					Evidence:  fmt.Sprintf("exitCode=%d", oomExitCode(cs)),
				})
			}
			if cs.RestartCount >= podRestartWarnThreshold {
				out = append(out, finding{
					RuleID:    "POD-006",
					Severity:  severityMedium,
					Kind:      "Pod",
					Namespace: meta.Namespace,
					Name:      meta.Name,
					Summary:   fmt.Sprintf("容器 %s 重启 %d 次", cs.Name, cs.RestartCount),
					Evidence:  "restartCount=" + fmt.Sprint(cs.RestartCount),
				})
			}
			if !cs.Ready && status.Phase == "Running" && cs.State.Waiting == nil && cs.State.Terminated == nil && cs.LastState.Terminated == nil {
				out = append(out, finding{
					RuleID:    "POD-007",
					Severity:  severityMedium,
					Kind:      "Pod",
					Namespace: meta.Namespace,
					Name:      meta.Name,
					Summary:   "容器 " + cs.Name + " 未就绪",
				})
			}
		}
	}
	return out
}

func oomKilledReason(cs k8sContainerStatus) string {
	if cs.State.Terminated != nil && cs.State.Terminated.Reason == "OOMKilled" {
		return "OOMKilled"
	}
	if cs.LastState.Terminated != nil && cs.LastState.Terminated.Reason == "OOMKilled" {
		return "OOMKilled（上次终止）"
	}
	return ""
}

func oomExitCode(cs k8sContainerStatus) int {
	if cs.State.Terminated != nil && cs.State.Terminated.Reason == "OOMKilled" {
		return cs.State.Terminated.ExitCode
	}
	if cs.LastState.Terminated != nil {
		return cs.LastState.Terminated.ExitCode
	}
	return 0
}

// eventAggregate 是同一命名空间下同类 Warning 事件的聚合。
type eventAggregate struct {
	namespace string
	reason    string
	count     int
	names     []string
	message   string
}

// analyzeEvents 聚合 Warning 事件，事件风暴或反复失败升级为中危。
func analyzeEvents(list k8sEventList) []finding {
	type key struct{ namespace, reason string }
	groups := make(map[key]*eventAggregate)
	order := make([]key, 0, len(list.Items))

	for _, ev := range list.Items {
		if ev.Type != "Warning" {
			continue
		}
		ns := ev.InvolvedObject.Namespace
		if ns == "" {
			ns = ev.Metadata.Namespace
		}
		k := key{namespace: ns, reason: ev.Reason}
		agg, ok := groups[k]
		if !ok {
			agg = &eventAggregate{namespace: ns, reason: ev.Reason, message: ev.Message}
			groups[k] = agg
			order = append(order, k)
		}
		if ev.Count > 0 {
			agg.count += ev.Count
		} else {
			agg.count++
		}
		if name := ev.InvolvedObject.Name; name != "" && len(agg.names) < 3 {
			agg.names = append(agg.names, name)
		}
		if agg.message == "" {
			agg.message = ev.Message
		}
	}

	out := make([]finding, 0, len(groups))
	for _, k := range order {
		agg := groups[k]
		severity := severityLow
		if agg.count >= warningEventAggregateThreshold {
			severity = severityMedium
		}
		name := agg.reason
		if len(agg.names) > 0 {
			name = strings.Join(agg.names, ",")
		}
		out = append(out, finding{
			RuleID:    "EVENT-001",
			Severity:  severity,
			Kind:      "Event",
			Namespace: agg.namespace,
			Name:      name,
			Summary:   fmt.Sprintf("Warning 事件 %s 出现 %d 次", agg.reason, agg.count),
			Evidence:  agg.message,
		})
	}
	return out
}

func sortFindings(findings []finding) {
	sort.SliceStable(findings, func(i, j int) bool {
		ri, rj := severityRank(findings[i].Severity), severityRank(findings[j].Severity)
		if ri != rj {
			return ri > rj
		}
		if findings[i].RuleID != findings[j].RuleID {
			return findings[i].RuleID < findings[j].RuleID
		}
		if findings[i].Namespace != findings[j].Namespace {
			return findings[i].Namespace < findings[j].Namespace
		}
		return findings[i].Name < findings[j].Name
	})
}

func countSeverities(findings []finding) severityCounts {
	var c severityCounts
	for _, f := range findings {
		switch f.Severity {
		case severityHigh:
			c.High++
		case severityMedium:
			c.Medium++
		case severityLow:
			c.Low++
		}
	}
	return c
}

// shouldBlock 判断是否存在达到或超过门禁级别的诊断结论（fail-on=none 时永不阻断）。
func shouldBlock(findings []finding, failOn string) bool {
	threshold := severityRank(failOn)
	if threshold == 0 {
		return false
	}
	for _, f := range findings {
		if severityRank(f.Severity) >= threshold {
			return true
		}
	}
	return false
}

func joinNonEmpty(parts ...string) string {
	var kept []string
	for _, p := range parts {
		if trimmed := strings.TrimSpace(p); trimmed != "" {
			kept = append(kept, trimmed)
		}
	}
	return strings.Join(kept, ": ")
}

// mdCell 转义 Markdown 表格单元格内容。
func mdCell(s string) string {
	replacer := strings.NewReplacer("|", "\\|", "\n", " ", "\r", " ")
	return strings.TrimSpace(replacer.Replace(s))
}

// renderTriageMarkdown 将采样结果渲染为结构化诊断报告。
func renderTriageMarkdown(snap triageSnapshot, namespace, kubectlBin string) string {
	findings := snap.findings()
	counts := countSeverities(findings)

	scope := "全部命名空间"
	if strings.TrimSpace(namespace) != "" {
		scope = "命名空间 " + namespace
	}

	var b strings.Builder
	b.WriteString("# k8s-triage 集群故障巡检报告\n\n")
	fmt.Fprintf(&b, "- **巡检范围**: %s（kubectl: `%s`）\n", scope, kubectlBin)
	fmt.Fprintf(&b, "- **节点**: %d 个（Ready %d）\n", snap.Nodes.Nodes, snap.Nodes.Ready)
	fmt.Fprintf(&b, "- **Pod**: %d 个（异常 %d）\n", snap.Pods.Pods, snap.Pods.ProblemPods)
	fmt.Fprintf(&b, "- **Warning 事件**: %d 条\n", snap.Events.Warnings)
	fmt.Fprintf(&b, "- **风险统计**: high %d / medium %d / low %d\n", counts.High, counts.Medium, counts.Low)

	b.WriteString("\n## 诊断明细\n\n")
	if len(findings) == 0 {
		b.WriteString("未检出节点、Pod 或事件层面的故障特征。\n")
	} else {
		b.WriteString("| 级别 | 规则 | 类型 | 命名空间 | 名称 | 说明 | 证据 |\n")
		b.WriteString("|------|------|------|----------|------|------|------|\n")
		for _, f := range findings {
			fmt.Fprintf(&b, "| %s | %s | %s | %s | `%s` | %s | %s |\n",
				strings.ToUpper(f.Severity), f.RuleID, f.Kind,
				mdCell(f.Namespace), mdCell(f.Name), mdCell(f.Summary), mdCell(f.Evidence))
		}
	}

	if errs := snap.errors(); len(errs) > 0 {
		b.WriteString("\n## 采集错误（fail-closed）\n\n")
		for _, e := range errs {
			fmt.Fprintf(&b, "- %s\n", mdCell(e))
		}
	}
	return b.String()
}
