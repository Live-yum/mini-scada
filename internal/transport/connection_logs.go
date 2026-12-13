package transport

import (
	"context"
	"database/sql"
	"fmt"
	"sync"
	"sync/atomic"
	"time"

	"mini-scada/internal/connectionlog"
	"mini-scada/internal/transport/http"

	"github.com/gin-gonic/gin"
)

// Connection state logs. The fixed vocabulary, sanitisation, query pagination
// and retention window live in internal/connectionlog; the GET /logs handler
// lives in internal/transport/http. This file keeps only the non-blocking writer
// wiring that is part of the collector composition root.

// connectionLogRows is the log retention window, owned by internal/connectionlog.
const connectionLogRows = connectionlog.Rows

// sanitizeConnectionLog is the historical in-package name for the shared
// vocabulary normalisation now owned by internal/connectionlog. The connection
// status summary in connection_ops.go still uses it.
func sanitizeConnectionLog(state, reason string) (string, string) {
	return connectionlog.Sanitize(state, reason)
}

// connectionStateRecorder 是非阻塞 StateRecorder：状态变更进入有界队列，由唯一
// 后台协程写入数据库，采集路径从不等待数据库。关闭屏障由 Close 承担：先关闭
// 入队通道，再在限期内排空队列并等待协程退出；关闭后与超期未写的记录都计入
// 丢弃计数，写入失败单独计数，供关闭日志与测试观察。
type connectionStateRecorder struct {
	db   *sql.DB
	ch   chan [3]string
	done chan struct{}

	closeOnce sync.Once
	// mu 保护 closed 与 drainCtx：RecordConnectionState 持读锁做非阻塞入队，
	// Close 持写锁关闭 channel，避免向已关闭的 channel 发送而 panic。
	mu     sync.RWMutex
	closed bool
	// drainCtx 是 Close 的排空期限：run 由它派生每条写入的超时，期限到达后
	// 在途写入被取消、队列剩余记录快速丢弃，保证协程在 db.Close 前退出。
	drainCtx context.Context
	// activeCancel 是当前在途写入的取消函数；Close 到期时用它取消在途写入，
	// 保证 Close 返回后协程不会再访问数据库。
	activeCancel context.CancelFunc

	written     atomic.Uint64
	dropped     atomic.Uint64
	writeFailed atomic.Uint64
}

// connectionStateRecorderStats 是 recorder 的只读运行统计快照。
type connectionStateRecorderStats struct {
	Written     uint64 // 成功写入数据库的状态变更数
	Dropped     uint64 // 未写入的记录数：队列已满或排空期限已到
	WriteFailed uint64 // 写入数据库失败次数
}

// connectionStateRecorderDrainTimeout 是关闭时排空队列的上限（B08 关闭屏障）。
const connectionStateRecorderDrainTimeout = 2 * time.Second

func newConnectionStateRecorder(db *sql.DB) *connectionStateRecorder {
	r := &connectionStateRecorder{db: db, ch: make(chan [3]string, 256), done: make(chan struct{})}
	go r.run()
	return r
}

func (r *connectionStateRecorder) RecordConnectionState(connectionID, state, reason string) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if r.closed {
		r.dropped.Add(1)
		return
	}
	select {
	case r.ch <- [3]string{connectionID, state, reason}:
	default:
		r.dropped.Add(1)
	}
}

// Stats 返回只读统计快照，供关闭日志与测试使用。
func (r *connectionStateRecorder) Stats() connectionStateRecorderStats {
	return connectionStateRecorderStats{
		Written:     r.written.Load(),
		Dropped:     r.dropped.Load(),
		WriteFailed: r.writeFailed.Load(),
	}
}

// Close 关闭入队通道，在 ctx 期限内排空队列并等待写入协程退出；期限到达后
// 在途写入被取消、剩余记录丢弃，因此 Close 返回后协程不再访问数据库。可重复
// 调用：后续调用只等待协程退出。
func (r *connectionStateRecorder) Close(ctx context.Context) error {
	r.closeOnce.Do(func() {
		r.mu.Lock()
		r.closed = true
		r.drainCtx = ctx
		close(r.ch)
		r.mu.Unlock()
	})
	select {
	case <-r.done:
		return nil
	case <-ctx.Done():
		// 排空期限已到：取消在途写入并等待协程退出，Close 返回后不会再有数据库
		// 访问（剩余队列由 run 按丢弃计数快速排空）。
		r.mu.Lock()
		if r.activeCancel != nil {
			r.activeCancel()
		}
		r.mu.Unlock()
		<-r.done
		return fmt.Errorf("connection state recorder drain: %w", ctx.Err())
	}
}

func (r *connectionStateRecorder) run() {
	defer close(r.done)
	for ev := range r.ch {
		parent := r.drainParent()
		if parent == nil {
			// 排空期限已到：剩余记录不再触碰数据库。
			r.dropped.Add(1)
			continue
		}
		ctx, cancel := context.WithTimeout(parent, 2*time.Second)
		r.mu.Lock()
		r.activeCancel = cancel
		r.mu.Unlock()
		r.save(ctx, ev[0], ev[1], ev[2])
		r.mu.Lock()
		r.activeCancel = nil
		r.mu.Unlock()
		cancel()
	}
}

// drainParent 返回一条记录写入的父 context：关闭前为 Background（每条最长 2s），
// 关闭后为 Close 的排空期限；期限已过时返回 nil，调用方应丢弃该记录。
func (r *connectionStateRecorder) drainParent() context.Context {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if r.drainCtx == nil {
		return context.Background()
	}
	if r.drainCtx.Err() != nil {
		return nil
	}
	return r.drainCtx
}

func (r *connectionStateRecorder) save(ctx context.Context, connectionID, state, reason string) {
	if err := connectionlog.Append(ctx, r.db, connectionID, state, reason); err != nil {
		r.writeFailed.Add(1)
		return
	}
	r.written.Add(1)
}

// connectionLogs keeps the in-package handler method used by the connection
// scoped GET /connections/:id/logs route, which fixes connectionId and then
// reuses the GET /logs validation and pagination. The /logs route itself calls
// transport.ConnectionLogs.
func (s *server) connectionLogs(c *gin.Context) {
	transport.ConnectionLogs(s.db)(c)
}
