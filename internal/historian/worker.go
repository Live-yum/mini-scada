package historian

import (
	"context"
	"time"
)

// Worker must be the only flushing worker for a queue. Failed batches remain
// in order and are retried with bounded exponential backoff.
//
// 只有 transient 错误（sink 写失败、确认失败）会返回给 OnError 并按指数退避重试；
// 永久格式错误由 Queue.Flush 在同一批内转入死信表并计入处理量，因此只剩坏行时
// 队列也会推进，不会永远卡在队首。
type Worker struct {
	Queue         Queue
	Sink          Sink
	BatchSize     int
	FlushInterval time.Duration
	MaxBackoff    time.Duration
	OnError       func(error)
}

func (w Worker) Run(ctx context.Context) error {
	if w.BatchSize < 1 || w.BatchSize > 500 || w.FlushInterval <= 0 || w.MaxBackoff < w.FlushInterval || w.Sink == nil {
		return ErrInvalidWorker
	}
	delay := w.FlushInterval
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(delay):
		}
		n, err := w.Queue.Flush(ctx, w.Sink, w.BatchSize)
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if w.OnError != nil {
				w.OnError(err)
			}
			delay *= 2
			if delay > w.MaxBackoff || delay <= 0 {
				delay = w.MaxBackoff
			}
			continue
		}
		if n > 0 {
			// 本次有实际进展（写入 sink 或转入死信表）：立即继续，尽快清空队列；
			// 空队列或瞬间无进展时回到正常刷新周期，避免空转。
			delay = time.Millisecond
		} else {
			delay = w.FlushInterval
		}
	}
}
