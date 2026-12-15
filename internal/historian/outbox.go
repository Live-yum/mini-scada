// Package historian contains the bounded persistent queue used before IoTDB acknowledgement.
package historian

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

var ErrFull = errors.New("history queue capacity exceeded")
var ErrInvalidWorker = errors.New("invalid history worker configuration")
var ErrQueueRead = errors.New("history queue read failed")
var ErrSinkWrite = errors.New("history sink write failed")
var ErrQueueAck = errors.New("history queue acknowledgement failed")

type Sample struct {
	PointID    string `json:"pointId"`
	Type       string `json:"type"`
	TimeMS     int64  `json:"timeMs"`
	ReceivedMS int64  `json:"receivedMs"`
	Value      any    `json:"value"`
	Quality    string `json:"quality"`
	RawQuality string `json:"rawQuality,omitempty"`
	SourceMS   int64  `json:"sourceMs,omitempty"`
	SourceKind int32  `json:"sourceKind,omitempty"`
}
type Record struct {
	ID     int64
	Sample Sample
	bytes  int64
}

// Sink must acknowledge every record in the batch, or return an error. It must
// be idempotent for a point and timestamp, since a crash can cause a retry.
type Sink interface {
	Write(context.Context, []Record) error
}

// BatchSink is optionally implemented by a Sink whose ownership can change
// between batches (for example a hot-swappable history store). BeginBatch opens
// one window before the batch write; the returned Sink performs that write and
// the returned end function is called after the queue acknowledgement
// transaction commits or fails. While the window is open the sink must not
// change ownership, so a batch can only be acknowledged against the store that
// actually accepted it. Implementations must honour ctx while waiting.
type BatchSink interface {
	BeginBatch(ctx context.Context) (Sink, func(), error)
}
type Queue struct {
	Timing            *FlushTiming
	DB                *sql.DB
	MaxRows, MaxBytes int64
}

// Reconcile repairs persisted counters after restoring data from an older version.
func (q Queue) Reconcile(ctx context.Context) error {
	tx, e := q.DB.BeginTx(ctx, nil)
	if e != nil {
		return e
	}
	defer tx.Rollback()
	if _, e = tx.ExecContext(ctx, `DELETE FROM history_stats WHERE key IN ('queue_rows','queue_bytes')`); e != nil {
		return e
	}
	if _, _, e = queueStats(ctx, tx); e != nil {
		return e
	}
	return tx.Commit()
}

// queueStats initializes counters from pre-existing queues once. All subsequent
// changes update the counters in the same SQLite transaction as the queue.
func queueStats(ctx context.Context, tx *sql.Tx) (int64, int64, error) {
	var count, size int64
	if e := tx.QueryRowContext(ctx, `SELECT COALESCE((SELECT value FROM history_stats WHERE key='queue_rows'),-1),COALESCE((SELECT value FROM history_stats WHERE key='queue_bytes'),-1)`).Scan(&count, &size); e != nil {
		return 0, 0, e
	}
	if count >= 0 && size >= 0 {
		return count, size, nil
	}
	if e := tx.QueryRowContext(ctx, `SELECT count(*),coalesce(sum(bytes),0) FROM history_outbox`).Scan(&count, &size); e != nil {
		return 0, 0, e
	}
	stamp := time.Now().UTC().UnixMilli()
	for _, v := range []struct {
		key   string
		value int64
	}{{"queue_rows", count}, {"queue_bytes", size}} {
		if _, e := tx.ExecContext(ctx, `INSERT INTO history_stats(key,value,updated_ms) VALUES(?,?,?) ON CONFLICT(key) DO UPDATE SET value=excluded.value,updated_ms=excluded.updated_ms`, v.key, v.value, stamp); e != nil {
			return 0, 0, e
		}
	}
	return count, size, nil
}

func (q Queue) Enqueue(ctx context.Context, sample Sample) error {
	b, e := json.Marshal(sample)
	if e != nil {
		return e
	}
	tx, e := q.DB.BeginTx(ctx, nil)
	if e != nil {
		return e
	}
	defer tx.Rollback()
	count, size, e := queueStats(ctx, tx)
	if e != nil {
		return e
	}
	if q.MaxRows <= 0 || q.MaxBytes <= 0 || count >= q.MaxRows || size+int64(len(b)) > q.MaxBytes {
		stamp := time.Now().UTC().UnixMilli()
		if _, e = tx.ExecContext(ctx, `INSERT INTO history_stats(key,value,updated_ms) VALUES('dropped_full',1,?) ON CONFLICT(key) DO UPDATE SET value=value+1,updated_ms=excluded.updated_ms`, stamp); e != nil {
			return e
		}
		if e = tx.Commit(); e != nil {
			return e
		}
		return ErrFull
	}
	_, e = tx.ExecContext(ctx, "INSERT INTO history_outbox(point_id,time_ms,received_ms,sample_json,bytes,created_ms) VALUES(?,?,?,?,?,?)", sample.PointID, sample.TimeMS, sample.ReceivedMS, string(b), len(b), time.Now().UTC().UnixMilli())
	if e != nil {
		return e
	}
	if _, e = tx.ExecContext(ctx, `UPDATE history_stats SET value=value+CASE key WHEN 'queue_rows' THEN 1 ELSE ? END,updated_ms=? WHERE key IN ('queue_rows','queue_bytes')`, len(b), time.Now().UTC().UnixMilli()); e != nil {
		return e
	}
	return tx.Commit()
}

// invalidWriteRecords identifies record-local errors found before any write.
// Only this explicit error permits semantic quarantine; other sink errors
// (even a schema mismatch) cannot tell the queue which records are safe to move.
type invalidWriteRecords struct {
	reasons map[int64]error
}

func (e *invalidWriteRecords) Error() string {
	return fmt.Sprintf("invalid history records: %d", len(e.reasons))
}

// deadRecord 保留无法解码或已确认语义错误的原始队列行。
// 它保留原始样本、字节数与错误信息，等待在同一个确认事务中移入 history_outbox_dead。
type deadRecord struct {
	ID     int64
	Raw    string
	Bytes  int64
	Reason string
}

// inPlaceholders 构造批量 IN 语句的 "?,?,..." 占位符与参数列表。调用方保证 ids 的
// 长度不超过 SQL 参数上限：本文件中它只来自 Flush 扫描结果，最多 limit(≤500) 个。
func inPlaceholders(ids []int64) (string, []any) {
	var b strings.Builder
	b.Grow(len(ids) * 2)
	args := make([]any, len(ids))
	for i, id := range ids {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteByte('?')
		args[i] = id
	}
	return b.String(), args
}

// deleteOutboxIDs 用单条 DELETE ... WHERE id IN (...) 删除指定队列行，返回实际删除
// 行数（RowsAffected 汇总）。批量删除把原逐行 DELETE 的 N 条语句压成 1 条，同时保留
// 汇总行数供确认事务精确扣减 queue_rows/queue_bytes 统计。
func deleteOutboxIDs(ctx context.Context, tx *sql.Tx, ids []int64) (int64, error) {
	if len(ids) == 0 {
		return 0, nil
	}
	placeholders, args := inPlaceholders(ids)
	result, err := tx.ExecContext(ctx, "DELETE FROM history_outbox WHERE id IN ("+placeholders+")", args...)
	if err != nil {
		return 0, err
	}
	return result.RowsAffected()
}

// existingCreatedMS 在确认事务内批量读取死信行在 outbox 中的创建时间。死信表只保存
// 诊断与重放所需字段，created_ms 必须取自即将删除的队列行；返回的 map 只包含仍然
// 存在的行，已被其它路径删除的行不在其中（等价于原先逐行读取时 ok=false）。
func existingCreatedMS(ctx context.Context, tx *sql.Tx, ids []int64) (map[int64]int64, error) {
	out := make(map[int64]int64, len(ids))
	if len(ids) == 0 {
		return out, nil
	}
	placeholders, args := inPlaceholders(ids)
	rows, err := tx.QueryContext(ctx, "SELECT id,created_ms FROM history_outbox WHERE id IN ("+placeholders+")", args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id, created int64
		if err = rows.Scan(&id, &created); err != nil {
			return nil, err
		}
		out[id] = created
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

// Flush 按 id 顺序处理最多 limit 条记录，保持顺序且只在 sink 确认整批后才删除队列行。
//
// 分类错误：sample_json 无法反序列化或被写入端明确判定语义无效的行是永久错误，留在队首会永久
// 阻塞后续样本，因此在确认事务内移入 history_outbox_dead 并继续写入健康行；sink 写
// 失败、确认失败等 transient 错误保持整批保留并按 Worker 的退避重试，不会丢数据。
// 只有健康行全部写入成功后才会进入确认事务，所以 transient 失败时坏行也随整批保留，
// 重试幂等；死信迁移、队列行删除与 history_stats 更新在同一事务内完成。
//
// 确认事务内的删除全部是批量语句：已写行用一条 DELETE ... WHERE id IN (...) 删除
// （≤ limit ≤ 500 个占位符），死信行用一条 SELECT ... IN (...) 读取创建时间、逐行
// INSERT 死信表后再用一条 DELETE ... IN (...) 删除；RowsAffected 汇总用于扣减
// queue_rows/queue_bytes，删除行数、字节数与数据库实际变化保持一致。
//
// 返回值是本次已处理的行数：写入 sink 的健康行数加上转入死信表的永久错误行数。
// 调用方必须保证每条队列只有一个 flush worker。
func (q Queue) Flush(ctx context.Context, sink Sink, limit int) (int, error) {
	if limit < 1 || limit > 500 {
		return 0, errors.New("invalid batch size")
	}
	rows, e := q.DB.QueryContext(ctx, "SELECT id,sample_json,bytes FROM history_outbox ORDER BY id LIMIT ?", limit)
	if e != nil {
		return 0, fmt.Errorf("%w: %w", ErrQueueRead, e)
	}
	// Empty polls and dead-only batches need no buffers for healthy rows.
	// Keep raw strings aligned with decoded records for partial rejection.
	var batch []Record
	var batchRaw []string
	dead := make([]deadRecord, 0)
	for rows.Next() {
		var rec Record
		var raw string
		if e = rows.Scan(&rec.ID, &raw, &rec.bytes); e != nil {
			rows.Close()
			return 0, fmt.Errorf("%w: %w", ErrQueueRead, e)
		}
		if e = json.Unmarshal([]byte(raw), &rec.Sample); e != nil {
			// 永久格式错误：记录原始行后继续扫描，避免一条坏行阻塞整条 outbox。
			dead = append(dead, deadRecord{ID: rec.ID, Raw: raw, Bytes: rec.bytes, Reason: e.Error()})
			continue
		}
		if batch == nil {
			batch = make([]Record, 0, limit)
			batchRaw = make([]string, 0, limit)
		}
		batchRaw = append(batchRaw, raw)
		batch = append(batch, rec)
	}
	e = rows.Err()
	rows.Close()
	if e != nil {
		return 0, fmt.Errorf("%w: %w", ErrQueueRead, e)
	}
	if len(batch) == 0 && len(dead) == 0 {
		return 0, nil
	}
	// A sink whose ownership can be swapped holds a batch window across both the
	// store write and the queue acknowledgement. The ownership of these rows is
	// therefore defined for the entire time the acknowledgement is possible: no
	// generation change can happen under an open window, so the delete below can
	// never be attributed to an ambiguous store.
	var sinkStart, ackStart time.Time
	if q.Timing != nil {
		if len(batch) > 0 {
			sinkStart = time.Now()
		}
		defer func() { q.Timing.record(sinkStart, ackStart, time.Now()) }()
	}
	var writeSink Sink = sink
	if len(batch) > 0 {
		if batchSink, ok := sink.(BatchSink); ok {
			var end func()
			writeSink, end, e = batchSink.BeginBatch(ctx)
			if e != nil {
				return 0, fmt.Errorf("%w: %w", ErrSinkWrite, e)
			}
			if end != nil {
				defer end()
			}
			if writeSink == nil {
				return 0, fmt.Errorf("%w: %w", ErrSinkWrite, errors.New("history sink unavailable"))
			}
		}
		if e = writeSink.Write(ctx, batch); e != nil {
			var invalid *invalidWriteRecords
			if !errors.As(e, &invalid) || len(invalid.reasons) == 0 {
				return 0, fmt.Errorf("%w: %w", ErrSinkWrite, e)
			}
			// The same sink ownership window covers both attempts and the ack.
			// Keep the valid rows in their original FIFO order and retain the
			// raw rejected rows for operator inspection or corrected replay.
			kept := batch[:0]
			matched := 0
			for i, rec := range batch {
				if reason := invalid.reasons[rec.ID]; reason != nil {
					dead = append(dead, deadRecord{ID: rec.ID, Raw: batchRaw[i], Bytes: rec.bytes, Reason: reason.Error()})
					matched++
					continue
				}
				kept = append(kept, rec)
			}
			if matched != len(invalid.reasons) {
				return 0, fmt.Errorf("%w: %w", ErrSinkWrite, e)
			}
			batch = kept
			if len(batch) > 0 {
				if e = writeSink.Write(ctx, batch); e != nil {
					return 0, fmt.Errorf("%w: %w", ErrSinkWrite, e)
				}
			}
		}
	}
	if q.Timing != nil {
		ackStart = time.Now()
	}
	tx, e := q.DB.BeginTx(ctx, nil)
	if e != nil {
		return 0, fmt.Errorf("%w: %w", ErrQueueAck, e)
	}
	defer tx.Rollback()
	if _, _, e = queueStats(ctx, tx); e != nil {
		return 0, fmt.Errorf("%w: %w", ErrQueueAck, e)
	}
	var deleted, deletedBytes int64
	if len(batch) > 0 {
		// 批量确认已写入 sink 的健康行：一条 DELETE ... WHERE id IN (...) 替代原先的
		// 逐行 DELETE，500 条/批的语句数从 500 降为 1（占位符数 = 本批行数 ≤ limit）。
		ids := make([]int64, len(batch))
		var batchBytes int64
		for i, rec := range batch {
			ids[i] = rec.ID
			batchBytes += rec.bytes
		}
		n, err := deleteOutboxIDs(ctx, tx, ids)
		if err != nil {
			return 0, fmt.Errorf("%w: %w", ErrQueueAck, err)
		}
		deleted += n
		// 扫描到确认之间没有其它删除队列行的路径（本方法是 history_outbox 的唯一删除方，
		// scadactl outbox dead 只做死信重放/删除、不回删队列行），因此本批行会被这条 DELETE 全部
		// 删除，字节按扫描时累计值整批扣减；RowsAffected 与行数、字节一一对应。
		// 若出现外部并发删除使 RowsAffected 小于本批行数，行数仍按实际删除汇总扣减，
		// 无法归属到具体行的字节缺口留给 Reconcile 重算（统计只影响容量判断）。
		if n == int64(len(batch)) {
			deletedBytes += batchBytes
		}
	}
	moved := int64(0)
	if len(dead) > 0 {
		deadStamp := time.Now().UTC().UnixMilli()
		deadIDs := make([]int64, len(dead))
		for i, rec := range dead {
			deadIDs[i] = rec.ID
		}
		// 一条 SELECT ... IN (...) 批量取回创建时间，替代原先每行一次 SELECT。
		createdMS, err := existingCreatedMS(ctx, tx, deadIDs)
		if err != nil {
			return 0, fmt.Errorf("%w: %w", ErrQueueAck, err)
		}
		existing := make([]int64, 0, len(dead))
		var deadBytes int64
		for _, rec := range dead {
			created, ok := createdMS[rec.ID]
			if !ok {
				continue // 行已被其它路径删除：无需重复入死信，也不计入统计。
			}
			if _, err = tx.ExecContext(ctx, "INSERT INTO history_outbox_dead(id,sample_json,bytes,error,created_ms,dead_ms) VALUES(?,?,?,?,?,?)", rec.ID, rec.Raw, rec.Bytes, rec.Reason, created, deadStamp); err != nil {
				return 0, fmt.Errorf("%w: %w", ErrQueueAck, err)
			}
			existing = append(existing, rec.ID)
			deadBytes += rec.Bytes
		}
		if len(existing) > 0 {
			// 死信行也合并成一条 DELETE ... WHERE id IN (...) 批量删除，RowsAffected 汇总
			// 决定 moved 与统计扣减，保持“行已不存在则跳过”的幂等语义。
			n, err := deleteOutboxIDs(ctx, tx, existing)
			if err != nil {
				return 0, fmt.Errorf("%w: %w", ErrQueueAck, err)
			}
			moved += n
			if n == int64(len(existing)) {
				deletedBytes += deadBytes
			}
		}
		if moved > 0 {
			if _, e = tx.ExecContext(ctx, `INSERT INTO history_stats(key,value,updated_ms) VALUES('dead_letter_total',?,?) ON CONFLICT(key) DO UPDATE SET value=value+excluded.value,updated_ms=excluded.updated_ms`, moved, deadStamp); e != nil {
				return 0, fmt.Errorf("%w: %w", ErrQueueAck, e)
			}
		}
	}
	if _, e = tx.ExecContext(ctx, `UPDATE history_stats SET value=value-CASE key WHEN 'queue_rows' THEN ? ELSE ? END,updated_ms=? WHERE key IN ('queue_rows','queue_bytes')`, deleted+moved, deletedBytes, time.Now().UTC().UnixMilli()); e != nil {
		return 0, fmt.Errorf("%w: %w", ErrQueueAck, e)
	}
	if e = tx.Commit(); e != nil {
		return 0, fmt.Errorf("%w: %w", ErrQueueAck, e)
	}
	return len(batch) + int(moved), nil
}

// PruneDead 删除 history_outbox_dead 中 dead_ms 早于 beforeMs（毫秒时间戳）的死信
// 行，返回实际删除的行数，供 transport 的周期清理任务按保留期回收诊断数据。
//
// 死信行只用于诊断与人工重放，不参与队列容量与重试，因此删除它们不改变
// history_outbox 的 queue_rows/queue_bytes，也不回退累计键 dead_letter_total
// （该键表示“累计隔离过的死信数量”，只增不减）。beforeMs<=0 视为没有可清理的
// 死信，直接返回 0，避免时钟异常/保留期禁用时误删全部死信。ctx 取消后尽快返回
// 错误，调用方可在关闭屏障中安全放弃本次清理。
func (q Queue) PruneDead(ctx context.Context, beforeMs int64) (int64, error) {
	if beforeMs <= 0 {
		return 0, nil
	}
	result, err := q.DB.ExecContext(ctx, "DELETE FROM history_outbox_dead WHERE dead_ms<?", beforeMs)
	if err != nil {
		return 0, fmt.Errorf("prune outbox dead letters: %w", err)
	}
	deleted, err := result.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("prune outbox dead letters: %w", err)
	}
	return deleted, nil
}
