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

// maxCommandOutputBytes 限制单次 go 工具链输出上限（1MB），防止测试失败日志刷爆内存。
const maxCommandOutputBytes = 1 << 20

// goRunner 在目标目录内执行本地 Go 工具链（go vet / go test）。
// 只使用 os/exec 调用系统 go 命令，不引入任何第三方构建库，也不访问网络。
type goRunner struct {
	bin     string
	dir     string
	timeout time.Duration
}

func newGoRunner(bin, dir string, timeout time.Duration) *goRunner {
	if strings.TrimSpace(bin) == "" {
		bin = "go"
	}
	if timeout <= 0 {
		timeout = 180 * time.Second
	}
	return &goRunner{bin: bin, dir: dir, timeout: timeout}
}

// available 校验 Go 工具链存在；缺失属于执行错误（退出码 1），不是策略违规。
func (r *goRunner) available() error {
	if _, err := exec.LookPath(r.bin); err != nil {
		return fmt.Errorf("找不到 Go 工具链 %q: %w", r.bin, err)
	}
	return nil
}

// run 在目标目录执行 go 子命令，返回合并输出（stdout+stderr）。
func (r *goRunner) run(ctx context.Context, args ...string) (string, error) {
	if err := r.available(); err != nil {
		return "", err
	}

	ctx, cancel := context.WithTimeout(ctx, r.timeout)
	defer cancel()

	cmd := exec.CommandContext(ctx, r.bin, args...)
	cmd.Dir = r.dir
	// ctx 取消后子进程可能仍持有输出管道（shell/batch 的子进程），
	// WaitDelay 保证 Wait 在限定时间内返回，超时判定不会被管道拖住。
	cmd.WaitDelay = 2 * time.Second
	out := &cappedBuffer{limit: maxCommandOutputBytes}
	cmd.Stdout = out
	cmd.Stderr = out

	if err := cmd.Run(); err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return out.String(), fmt.Errorf("go %s 被中断（%s）: %w", strings.Join(args, " "), ctxErr, ctxErr)
		}
		return out.String(), fmt.Errorf("go %s 未通过: %w", strings.Join(args, " "), err)
	}
	return out.String(), nil
}

// truncatedOutput 截断工具输出，保留足够的失败上下文。
func truncatedOutput(raw string, limit int) string {
	if len(raw) <= limit {
		return strings.TrimSpace(raw)
	}
	return strings.TrimSpace(raw[:limit]) + "\n…（输出已截断）"
}

// cappedBuffer 是带总量上限的并发安全写入缓冲（stdout 与 stderr 共用）。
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
		return b.buf.String() + "\n…（输出已截断）"
	}
	return b.buf.String()
}
