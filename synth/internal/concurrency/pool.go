// pool.go — 动态调优协程池
package concurrency

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"time"
)

// ErrQueueFull 队列已满错误
var ErrQueueFull = errors.New("task queue is full")

// ErrPoolStopped 协程池已停止
var ErrPoolStopped = errors.New("pool is stopped")

// Config 协程池配置
type Config struct {
	MinWorkers  int           // 最小工作协程数
	MaxWorkers  int           // 最大工作协程数
	QueueSize   int           // 任务队列大小
	IdleTimeout time.Duration // 空闲协程超时时间
}

// Task 任务函数类型
type Task func(ctx context.Context) error

// GoroutinePool 动态调优协程池
type GoroutinePool struct {
	cfg       Config
	taskQueue chan taskItem
	workers   atomic.Int32
	active    atomic.Int32
	pending   atomic.Int64 // 已提交但尚未完成的任务数（覆盖排队与执行全程）
	ctx       context.Context
	cancel    context.CancelFunc
	wg        sync.WaitGroup
	stopOnce  sync.Once
	stopped   atomic.Bool
	// waitMu/cond 替代忙等待：当任务完成时通过 Signal 唤醒 Wait()
	waitMu   sync.Mutex
	waitCond *sync.Cond
}

type taskItem struct {
	task Task
	ctx  context.Context
}

// NewGoroutinePool 创建协程池
func NewGoroutinePool(cfg Config) *GoroutinePool {
	if cfg.MinWorkers <= 0 {
		cfg.MinWorkers = 2
	}
	if cfg.MaxWorkers <= 0 {
		cfg.MaxWorkers = 100
	}
	if cfg.QueueSize <= 0 {
		cfg.QueueSize = 100
	}
	if cfg.IdleTimeout <= 0 {
		cfg.IdleTimeout = 30 * time.Second
	}

	ctx, cancel := context.WithCancel(context.Background())
	pool := &GoroutinePool{
		cfg:       cfg,
		taskQueue: make(chan taskItem, cfg.QueueSize),
		ctx:       ctx,
		cancel:    cancel,
	}
	pool.waitCond = sync.NewCond(&pool.waitMu)

	// 启动最小工作协程数（由调用方预增 workers，避免 startWorker 重复计数）
	for i := 0; i < cfg.MinWorkers; i++ {
		pool.workers.Add(1)
		pool.startWorker()
	}

	return pool
}

// Submit 提交任务
func (p *GoroutinePool) Submit(task Task) error {
	return p.SubmitWithContext(context.Background(), task)
}

// SubmitWithContext 提交带 context 的任务
func (p *GoroutinePool) SubmitWithContext(ctx context.Context, task Task) error {
	if p.stopped.Load() {
		return ErrPoolStopped
	}

	item := taskItem{task: task, ctx: ctx}
	p.pending.Add(1)

	select {
	case p.taskQueue <- item:
		// 如果队列繁忙，动态扩容
		if len(p.taskQueue) > cap(p.taskQueue)/2 {
			p.tryScaleUp()
		}
		return nil
	case <-ctx.Done():
		p.decPending()
		return ctx.Err()
	default:
		// 队列已满，尝试扩容
		if p.tryScaleUp() {
			select {
			case p.taskQueue <- item:
				return nil
			default:
				p.decPending()
				return ErrQueueFull
			}
		}
		p.decPending()
		return ErrQueueFull
	}
}

func (p *GoroutinePool) decPending() {
	p.waitMu.Lock()
	if p.pending.Add(-1) == 0 {
		p.waitCond.Broadcast()
	}
	p.waitMu.Unlock()
}

// Wait 等待所有已提交任务完成（使用 sync.Cond 替代忙等待）
func (p *GoroutinePool) Wait() {
	p.waitMu.Lock()
	defer p.waitMu.Unlock()
	for !p.stopped.Load() && p.pending.Load() > 0 {
		p.waitCond.Wait()
	}
}

// Stop 停止协程池
func (p *GoroutinePool) Stop() {
	p.stopOnce.Do(func() {
		p.stopped.Store(true)
		p.cancel()
		p.wg.Wait()
		p.waitMu.Lock()
		p.waitCond.Broadcast() // 持锁唤醒所有 Wait() 等待者，避免丢失唤醒
		p.waitMu.Unlock()
	})
}

// ActiveWorkers 返回活跃工作协程数
func (p *GoroutinePool) ActiveWorkers() int {
	return int(p.workers.Load())
}

// QueueDepth 返回当前任务队列中的待处理任务数。
// Phase 3 Task 5：用于 Pool 调度器监控与 Prometheus 导出。
func (p *GoroutinePool) QueueDepth() int {
	return len(p.taskQueue)
}

// Capacity 返回任务队列容量（创建时配置）。
// Phase 3 Task 5：用于 Pool 调度器监控与 Prometheus 导出。
func (p *GoroutinePool) Capacity() int {
	return cap(p.taskQueue)
}

// PoolStats 是协程池运行时统计快照（Phase 3 Task 5）。
//
// 用于：
//   - Prometheus /metrics 端点导出（pool_workers / pool_queue_depth）
//   - 调试与自适应调度决策
type PoolStats struct {
	Workers       int  // 当前 worker 数
	ActiveWorkers int  // 正在执行任务的 worker 数
	QueueDepth    int  // 队列中待处理任务数
	QueueCapacity int  // 队列容量
	MinWorkers    int  // 配置最小值
	MaxWorkers    int  // 配置最大值
	IsStopped     bool // 是否已停止
}

// Stats 返回当前协程池统计快照（Phase 3 Task 5）。
func (p *GoroutinePool) Stats() PoolStats {
	return PoolStats{
		Workers:       int(p.workers.Load()),
		ActiveWorkers: int(p.active.Load()),
		QueueDepth:    len(p.taskQueue),
		QueueCapacity: cap(p.taskQueue),
		MinWorkers:    p.cfg.MinWorkers,
		MaxWorkers:    p.cfg.MaxWorkers,
		IsStopped:     p.stopped.Load(),
	}
}

// startWorker 启动单个工作协程。调用方必须已预增 p.workers。
func (p *GoroutinePool) startWorker() {
	p.wg.Add(1)

	go func() {
		var decremented bool
		defer p.wg.Done()
		defer func() {
			if !decremented {
				p.workers.Add(-1)
			}
		}()

		idleTimer := time.NewTimer(p.cfg.IdleTimeout)
		defer idleTimer.Stop()

		for {
			select {
			case item, ok := <-p.taskQueue:
				if !ok {
					return
				}
				if !idleTimer.Stop() {
					select {
					case <-idleTimer.C:
					default:
					}
				}
				idleTimer.Reset(p.cfg.IdleTimeout)

				p.active.Add(1)
				// 在独立 goroutine 中执行任务，使 worker 能在 p.ctx.Done() 时退出
				// 注意：Pool 停止时 worker 从 ctx.Done() 分支退出，任务 goroutine 仍会继续
				// 运行直到 item.ctx 被取消或任务完成，这是 graceful shutdown 的预期行为
				done := make(chan struct{})
				go func() {
					defer close(done)
					_ = item.task(item.ctx)
				}()
				select {
				case <-done:
				case <-p.ctx.Done():
				}
				p.active.Add(-1)
				// 持锁递减 pending 并在归零时唤醒 Wait() 等待者，消除丢失唤醒与出队空窗
				p.decPending()

			case <-idleTimer.C:
				// 空闲超时：使用 CAS 缩容，防止并发退出跌破 MinWorkers
				for {
					cur := p.workers.Load()
					if cur <= int32(p.cfg.MinWorkers) {
						break
					}
					if p.workers.CompareAndSwap(cur, cur-1) {
						decremented = true
						return
					}
				}
				idleTimer.Reset(p.cfg.IdleTimeout)

			case <-p.ctx.Done():
				return
			}
		}
	}()
}

// tryScaleUp 尝试扩容一个工作协程。
// 使用 CAS 循环确保 worker 数不超过 MaxWorkers，且只由本函数递增一次计数。
func (p *GoroutinePool) tryScaleUp() bool {
	for {
		current := p.workers.Load()
		if current >= int32(p.cfg.MaxWorkers) {
			return false
		}
		if p.workers.CompareAndSwap(current, current+1) {
			p.startWorker()
			return true
		}
	}
}
