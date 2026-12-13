-- 003_outbox_dead_index：死信保留清理按 dead_ms 范围删除。
-- B11 死信隔离与 F-05 保留清理新增；补索引避免周期清理和人工排查时全表扫描。
CREATE INDEX idx_history_outbox_dead_dead_ms ON history_outbox_dead(dead_ms);
