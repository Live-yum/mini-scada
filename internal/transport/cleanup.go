package transport

import (
	"context"
	"database/sql"
	"fmt"
	"log/slog"
	"os"
	"strings"
	"time"

	"mini-scada/internal/historian"
)

// defaultSessionCleanupInterval 是过期会话/幂等缓存清理的默认周期；可用
// MINISCADA_SESSION_CLEANUP_INTERVAL（Go duration 语法，如 30m）覆盖。
const defaultSessionCleanupInterval = time.Hour

// sessionCleanupTimeout 约束单次清理的数据库操作时间，避免关闭时无限等待。
const sessionCleanupTimeout = 5 * time.Minute

// defaultOutboxDeadRetention 是 history_outbox_dead 死信行的默认保留期（720h=30 天）。
// 可用 MINISCADA_OUTBOX_DEAD_RETENTION（Go duration 语法）覆盖；<=0 或 off 表示
// 禁用死信保留清理。
const defaultOutboxDeadRetention = 720 * time.Hour

// sessionCleanupReport 汇总一次清理删除的行数：前三个字段是过期会话/缓存表，
// DeadLetters 是按保留期回收的死信行（保留期禁用时为 0）。
type sessionCleanupReport struct {
	At              time.Time
	Sessions        int64
	ViewSessions    int64
	IdempotencyKeys int64
	DeadLetters     int64
}

// cleanupExpiredSessions 删除带 expires_ms 的三张表的过期行：管理会话 sessions、
// 画面只读会话 view_sessions 与幂等响应缓存 idempotency_keys。登出、改密与画面
// 令牌撤销仍各自走原有的即时 DELETE 路径，不依赖本清理任务，因此即时失效语义不变。
// 删除条件统一为 expires_ms<=cutoff；ctx 取消后尽快返回错误，便于关闭屏障 join。
func cleanupExpiredSessions(ctx context.Context, db *sql.DB, now time.Time) (sessionCleanupReport, error) {
	report := sessionCleanupReport{At: now.UTC()}
	cutoff := now.UTC().UnixMilli()
	steps := []struct {
		name  string
		query string
		count *int64
	}{
		{"sessions", "DELETE FROM sessions WHERE expires_ms<=?", &report.Sessions},
		{"view_sessions", "DELETE FROM view_sessions WHERE expires_ms<=?", &report.ViewSessions},
		{"idempotency_keys", "DELETE FROM idempotency_keys WHERE expires_ms<=?", &report.IdempotencyKeys},
	}
	for _, step := range steps {
		if err := ctx.Err(); err != nil {
			return report, err
		}
		result, err := db.ExecContext(ctx, step.query, cutoff)
		if err != nil {
			return report, fmt.Errorf("clean %s: %w", step.name, err)
		}
		deleted, err := result.RowsAffected()
		if err != nil {
			return report, fmt.Errorf("clean %s: %w", step.name, err)
		}
		*step.count = deleted
	}
	return report, nil
}

// outboxDeadRetention 解析死信保留期环境变量 MINISCADA_OUTBOX_DEAD_RETENTION：
//   - 未设置：默认 720h；
//   - "off"（大小写不敏感）：禁用，返回 0；
//   - 合法 Go duration：>0 生效，<=0 同样禁用（保留 0/负值表示关闭的直觉）；
//   - 无法解析：告警后回退默认值，避免配置笔误意外让死信无界增长。
func outboxDeadRetention() time.Duration {
	raw := strings.TrimSpace(os.Getenv("MINISCADA_OUTBOX_DEAD_RETENTION"))
	if raw == "" {
		return defaultOutboxDeadRetention
	}
	if strings.EqualFold(raw, "off") {
		return 0
	}
	parsed, err := time.ParseDuration(raw)
	if err != nil {
		slog.Warn("invalid outbox dead retention env, using default",
			"name", "MINISCADA_OUTBOX_DEAD_RETENTION",
			"value", raw,
			"default", defaultOutboxDeadRetention.String())
		return defaultOutboxDeadRetention
	}
	if parsed <= 0 {
		return 0
	}
	return parsed
}

// cleanupOutboxDeadLetters 按保留期回收 history_outbox_dead：删除 dead_ms 早于
// now-retention 的死信行。retention<=0 表示禁用，直接返回 0 且不执行 SQL。
// 删除的是诊断数据，不改变 history_outbox 容量统计与累计 dead_letter_total。
func cleanupOutboxDeadLetters(ctx context.Context, db *sql.DB, now time.Time, retention time.Duration) (int64, error) {
	if retention <= 0 {
		return 0, nil
	}
	beforeMs := now.UTC().Add(-retention).UnixMilli()
	return (historian.Queue{DB: db}).PruneDead(ctx, beforeMs)
}

// cleanupExpiredData 是一次周期清理的完整动作：先删除三张过期表的行，再按保留期
// 回收死信；任一阶段失败都返回已完成部分的报告与错误，周期任务下个周期重试。
func cleanupExpiredData(ctx context.Context, db *sql.DB, now time.Time, deadRetention time.Duration) (sessionCleanupReport, error) {
	report, err := cleanupExpiredSessions(ctx, db, now)
	if err != nil {
		return report, err
	}
	deleted, err := cleanupOutboxDeadLetters(ctx, db, now, deadRetention)
	if err != nil {
		return report, err
	}
	report.DeadLetters = deleted
	return report, nil
}

// startSessionCleanup 启动低频过期数据清理任务：启动时先清一次，之后按周期执行。
// 清理内容包括过期 sessions/view_sessions/idempotency_keys 与会话清理同周期的
// history_outbox_dead 死信保留（MINISCADA_OUTBOX_DEAD_RETENTION 控制，默认 720h，
// <=0 或 off 禁用）。协程纳入 server 统一后台 WaitGroup，ctx 取消后 Run 的关闭
// 屏障会 join 本协程，保证 db.Close 之前没有清理语句仍在访问数据库。
func (s *server) startSessionCleanup(ctx context.Context) {
	interval := envDuration("MINISCADA_SESSION_CLEANUP_INTERVAL", defaultSessionCleanupInterval)
	deadRetention := outboxDeadRetention()
	s.backgroundWG.Add(1)
	go func() {
		defer s.backgroundWG.Done()
		run := func() {
			runCtx, cancel := context.WithTimeout(ctx, sessionCleanupTimeout)
			defer cancel()
			report, err := cleanupExpiredData(runCtx, s.db, time.Now(), deadRetention)
			if err != nil {
				// 关闭流程中的 ctx 取消不是清理失败，不记录告警。
				if ctx.Err() == nil {
					slog.Warn("expired data cleanup failed", "error", err)
				}
				return
			}
			if report.Sessions+report.ViewSessions+report.IdempotencyKeys > 0 {
				slog.Info("expired session cleanup removed rows",
					"sessions", report.Sessions,
					"viewSessions", report.ViewSessions,
					"idempotencyKeys", report.IdempotencyKeys)
			}
			// 死信保留清理单独记录，保持既有会话清理日志语义不变。
			if report.DeadLetters > 0 {
				slog.Info("outbox dead letter cleanup removed rows", "deadLetters", report.DeadLetters, "retention", deadRetention.String())
			}
		}
		run()
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				run()
			}
		}
	}()
}
