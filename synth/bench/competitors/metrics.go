package competitors

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"os"
	"runtime"
	"strconv"
	"time"

	synth "github.com/Mirelth/Mirelth-Synth/v8/synth/pkg"
)

// ColdStartScope 说明 cold_start_us 的口径（写入结果 JSON，跟随数值一起 diff）。
const ColdStartScope = "in-process: NewPool -> 首个会话完成（1 轮，无预热）；不含 OS exec/动态链接，进程级冷启动需在外部用 time 包裹可执行文件"

// minimalWASM 是一个手写的最小合法模块：导出 run() -> i32，返回常量 42。
// 用于测量「实例化 + 调用 + 关闭」延迟，不依赖任何外部 .wasm 文件。
var minimalWASM = []byte{
	0x00, 0x61, 0x73, 0x6d, 0x01, 0x00, 0x00, 0x00, // magic + version
	0x01, 0x05, 0x01, 0x60, 0x00, 0x01, 0x7f, // type: () -> i32
	0x03, 0x02, 0x01, 0x00, // func: 1 个函数，type 0
	0x07, 0x07, 0x01, 0x03, 'r', 'u', 'n', 0x00, 0x00, // export "run"
	0x0a, 0x06, 0x01, 0x04, 0x00, 0x41, 0x2a, 0x0b, // code: i32.const 42, end
}

// PeakRSS 返回当前进程峰值 RSS 及其来源说明。
//
// Linux 读取 /proc/self/status 的 VmHWM（内核记录的进程峰值，含此前
// 同进程的全部开销，建议单独 `-run` 运行本包以获得干净口径）；
// 其他平台回退 runtime.MemStats.Sys，属于近似值，来源字符串会如实标注。
func PeakRSS() (int64, string) {
	if runtime.GOOS == "linux" {
		if b, err := os.ReadFile("/proc/self/status"); err == nil {
			if kb, ok := parseVmHWM(b); ok {
				return kb * 1024, "linux:/proc/self/status:VmHWM（进程峰值，含此前同进程开销）"
			}
		}
	}
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	used := int64(ms.Sys)
	if v := int64(ms.HeapInuse + ms.StackInuse); v > used {
		used = v
	}
	return used, "runtime.MemStats.Sys（" + runtime.GOOS + " 非 linux 近似，非操作系统 RSS）"
}

func peakRSS() (int64, string) {
	return PeakRSS()
}

// parseVmHWM 从 /proc/self/status 内容解析 VmHWM（单位 kB）。
func parseVmHWM(status []byte) (int64, bool) {
	scanner := bufio.NewScanner(bytes.NewReader(status))
	for scanner.Scan() {
		line := scanner.Text()
		const prefix = "VmHWM:"
		if len(line) < len(prefix) || line[:len(prefix)] != prefix {
			continue
		}
		fields := bytes.Fields([]byte(line[len(prefix):]))
		if len(fields) == 0 {
			return 0, false
		}
		kb, err := strconv.ParseInt(string(fields[0]), 10, 64)
		if err != nil || kb <= 0 {
			return 0, false
		}
		return kb, true
	}
	return 0, false
}

// ExecutableSize 返回当前可执行文件（`go test` 下即测试二进制）的字节数。
func ExecutableSize() (int64, error) {
	path, err := os.Executable()
	if err != nil {
		return 0, fmt.Errorf("locate executable: %w", err)
	}
	info, err := os.Stat(path)
	if err != nil {
		return 0, fmt.Errorf("stat executable %s: %w", path, err)
	}
	return info.Size(), nil
}

func executableSize() (int64, error) {
	return ExecutableSize()
}

// measureWASMInstantiation 返回「已编译模块匿名实例化 + 常量函数调用 + 关闭」
// 的平均耗时。模块编译在计时外完成，结果取整数微秒（地板值，至少 1µs 以便
// 与 0 区分——真实值低于 1µs 时以 1µs 记录并在 Notes 中说明）。
func measureWASMInstantiation(ctx context.Context, samples int) (time.Duration, error) {
	if samples <= 0 {
		return 0, fmt.Errorf("wasm samples 必须为正，实际 %d", samples)
	}
	sandbox := synth.NewWASMSandbox(synth.DefaultWASMSandboxConfig())
	defer func() { _ = sandbox.Close() }()

	const moduleName = "competitors-bench"
	if err := sandbox.Load(moduleName, minimalWASM); err != nil {
		return 0, fmt.Errorf("load minimal wasm: %w", err)
	}

	start := time.Now()
	for i := 0; i < samples; i++ {
		got, err := sandbox.Execute(ctx, moduleName, "run")
		if err != nil {
			return 0, fmt.Errorf("execute minimal wasm: %w", err)
		}
		if got != 42 {
			return 0, fmt.Errorf("minimal wasm 返回 %d，期望 42", got)
		}
	}
	return time.Since(start) / time.Duration(samples), nil
}

// USFloor1 将耗时转换为整数微秒，不足 1µs 时记 1µs（避免把真实开销抹成 0）。
func USFloor1(d time.Duration) int64 {
	us := d.Microseconds()
	if us <= 0 {
		return 1
	}
	return us
}

func usFloor1(d time.Duration) int64 {
	return USFloor1(d)
}
