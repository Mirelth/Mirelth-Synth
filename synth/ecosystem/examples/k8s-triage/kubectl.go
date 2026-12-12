package main

import (
	"bytes"
	"context"
	"fmt"
	"os/exec"
	"strings"
	"sync"
	"time"
)

// maxKubectlOutputBytes 限制单次 kubectl 输出上限（8MB），避免超大集群输出拖垮进程内存。
const maxKubectlOutputBytes = 8 << 20

// readOnlyVerbs 是唯一允许的 kubectl 子命令白名单。
// 任何写操作（apply/create/delete/edit/patch/replace/scale/exec/attach/proxy/
// port-forward/rollout/label/annotate/cordon/uncordon/drain/taint 等）都不在白名单内，一律拒绝。
var readOnlyVerbs = map[string]bool{
	"get":           true,
	"describe":      true,
	"logs":          true,
	"top":           true,
	"events":        true,
	"version":       true,
	"cluster-info":  true,
	"api-resources": true,
	"explain":       true,
}

// mutatingFlags 是即便挂在只读子命令上也会改变集群状态、切换目标集群或改变认证身份的
// 参数。连接/认证类参数（--server/--kubeconfig/--context/--as/--token 等）会把只读查询
// 重定向到任意 API Server 或凭据文件，属于凭据外泄面，必须一并拒绝。
var mutatingFlags = []string{
	// 写操作
	"--force", "--overwrite", "--patch", "--raw",
	"-f", "--filename", "--grace-period", "--cascade", "--now",
	// 连接目标与认证身份
	"--server", "--kubeconfig", "--context", "--as", "--as-group", "--token",
	"--insecure-skip-tls-verify",
	"--certificate-authority", "--client-certificate", "--client-key",
}

// kubectlRunner 是受只读边界约束的 kubectl 调用器。
// 命令以 argv 形式直接执行（不经 shell），因此不存在命令注入面；
// 每次调用都带超时与输出上限，保证大集群下行为可预期。
type kubectlRunner struct {
	bin     string
	timeout time.Duration
}

// newKubectlRunner 创建只读 kubectl 调用器；timeout <= 0 时默认 30 秒。
func newKubectlRunner(bin string, timeout time.Duration) *kubectlRunner {
	if strings.TrimSpace(bin) == "" {
		bin = "kubectl"
	}
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	return &kubectlRunner{bin: bin, timeout: timeout}
}

// run 执行一次 kubectl 调用，返回合并后的标准输出/标准错误。
func (r *kubectlRunner) run(ctx context.Context, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, r.timeout)
	defer cancel()

	cmd := exec.CommandContext(ctx, r.bin, args...)
	out := &cappedBuffer{limit: maxKubectlOutputBytes}
	cmd.Stdout = out
	cmd.Stderr = out

	if err := cmd.Run(); err != nil {
		if ctxErr := ctx.Err(); ctxErr == context.DeadlineExceeded {
			return out.Bytes(), fmt.Errorf("kubectl %s 执行超时（%s）", strings.Join(args, " "), r.timeout)
		}
		detail := strings.TrimSpace(out.String())
		message := fmt.Sprintf("kubectl %s 执行失败: %v", strings.Join(args, " "), err)
		if detail != "" {
			if len(detail) > 2048 {
				detail = detail[:2048] + "…"
			}
			message += "（" + detail + "）"
		}
		return out.Bytes(), fmt.Errorf("%s", message)
	}
	return out.Bytes(), nil
}

// runReadOnly 校验子命令与参数后执行只读调用，是集群访问的唯一入口。
func (r *kubectlRunner) runReadOnly(ctx context.Context, verb string, args ...string) ([]byte, error) {
	v := strings.ToLower(strings.TrimSpace(verb))
	if !readOnlyVerbs[v] {
		return nil, fmt.Errorf(
			"k8s-triage 只读边界拒绝子命令 %q（仅允许 get/describe/logs/top/events/version/cluster-info/api-resources/explain）",
			verb,
		)
	}
	for _, arg := range args {
		if banned := offendingFlag(arg); banned != "" {
			return nil, fmt.Errorf("k8s-triage 只读边界拒绝参数 %q", arg)
		}
	}
	return r.run(ctx, append([]string{v}, args...)...)
}

// offendingFlag 返回命中写操作黑名单的参数名（支持 --flag=value 形式）。
func offendingFlag(arg string) string {
	name := arg
	if i := strings.IndexByte(arg, '='); i >= 0 {
		name = arg[:i]
	}
	for _, banned := range mutatingFlags {
		if name == banned {
			return name
		}
	}
	return ""
}

// cappedBuffer 是带总量上限的并发安全写入缓冲（stdout 与 stderr 共用同一实例）。
type cappedBuffer struct {
	mu        sync.Mutex
	buf       bytes.Buffer
	limit     int
	truncated bool
}

func (b *cappedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	n := len(p)
	remaining := b.limit - b.buf.Len()
	if remaining <= 0 {
		b.truncated = true
		return n, nil
	}
	if len(p) > remaining {
		b.truncated = true
		p = p[:remaining]
	}
	b.buf.Write(p)
	return n, nil
}

func (b *cappedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.truncated {
		return b.buf.String() + "\n…（kubectl 输出已截断）"
	}
	return b.buf.String()
}

func (b *cappedBuffer) Bytes() []byte {
	return []byte(b.String())
}
