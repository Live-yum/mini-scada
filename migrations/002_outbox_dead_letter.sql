-- 002_outbox_dead_letter：P1 B11 死信隔离。
-- 无法反序列化为 historian.Sample 的历史样本属于永久格式错误，继续留在 history_outbox
-- 会永久阻塞队首；Queue.Flush 会把这类行在同一确认事务内移入本表，健康行照常写入历史库。
-- 本表只追加、不参与队列容量与重试；死信由 cmd/outboxctl 只读诊断或人工重放/删除。
CREATE TABLE history_outbox_dead(
 id INTEGER PRIMARY KEY,
 sample_json TEXT NOT NULL,
 bytes INTEGER NOT NULL,
 error TEXT NOT NULL,
 created_ms INTEGER NOT NULL,
 dead_ms INTEGER NOT NULL
);
