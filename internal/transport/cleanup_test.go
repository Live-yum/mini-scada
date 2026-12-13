package transport

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"mini-scada/migrations"
)

// cleanupTestNow 是清理测试使用的固定基准时间，避免依赖真实时钟。
var cleanupTestNow = time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)

func insertCleanupSession(t *testing.T, db *sql.DB, token string, expiresMS int64) {
	t.Helper()
	if _, err := db.Exec("INSERT INTO sessions(token_hash,csrf_hash,created_ms,expires_ms) VALUES(?,?,?,?)",
		hash(token), hash("csrf:"+token), expiresMS-3600000, expiresMS); err != nil {
		t.Fatalf("insert session %s: %v", token, err)
	}
}

func insertCleanupIdempotency(t *testing.T, db *sql.DB, key string, expiresMS int64) {
	t.Helper()
	if _, err := db.Exec("INSERT INTO idempotency_keys(scope,key,request_hash,response_json,expires_ms) VALUES(?,?,?,?,?)",
		"cleanup-test", key, hash(key), "{}", expiresMS); err != nil {
		t.Fatalf("insert idempotency key %s: %v", key, err)
	}
}

func countCleanupRows(t *testing.T, db *sql.DB, table string) int {
	t.Helper()
	var n int
	if err := db.QueryRow("SELECT count(*) FROM " + table).Scan(&n); err != nil {
		t.Fatalf("count %s: %v", table, err)
	}
	return n
}

// seedCleanupViewTables 插入画面、令牌与三行 view_sessions（过期/边界/未过期）。
func seedCleanupViewTables(t *testing.T, db *sql.DB, base int64) {
	t.Helper()
	if _, err := db.Exec("INSERT INTO screens(id,name,name_norm,slug,mode,created_ms,updated_ms) VALUES(?,?,?,?,?,?,?)",
		"screen-cleanup", "清理测试", "清理测试", "cleanup", "editable", base, base); err != nil {
		t.Fatalf("insert screen: %v", err)
	}
	for _, tokenID := range []string{"token-expired", "token-active"} {
		if _, err := db.Exec("INSERT INTO view_tokens(id,screen_id,token_hash,expires_ms,created_ms) VALUES(?,?,?,?,?)",
			tokenID, "screen-cleanup", hash(tokenID), nil, base); err != nil {
			t.Fatalf("insert view token %s: %v", tokenID, err)
		}
	}
	rows := []struct {
		token   string
		tokenID string
		expires int64
	}{
		{hash("view-expired"), "token-expired", base - 1000},
		{hash("view-boundary"), "token-expired", base},
		{hash("view-active"), "token-active", base + 60000},
	}
	for _, row := range rows {
		if _, err := db.Exec("INSERT INTO view_sessions(token_hash,view_token_id,expires_ms) VALUES(?,?,?)",
			row.token, row.tokenID, row.expires); err != nil {
			t.Fatalf("insert view session %s: %v", row.token, err)
		}
	}
}

// 三张表的过期行都被删除、未过期（含 expires_ms==now 的边界行）保留，
// view_tokens 不受影响，重复清理幂等。
func TestCleanupExpiredSessionsRemovesOnlyExpiredRows(t *testing.T) {
	db := newAssetGCTestDB(t)
	base := cleanupTestNow.UnixMilli()
	insertCleanupSession(t, db, "session-expired", base-1000)
	insertCleanupSession(t, db, "session-boundary", base)
	insertCleanupSession(t, db, "session-active", base+60000)
	seedCleanupViewTables(t, db, base)
	insertCleanupIdempotency(t, db, "idem-expired", base-1)
	insertCleanupIdempotency(t, db, "idem-boundary", base)
	insertCleanupIdempotency(t, db, "idem-active", base+60000)

	report, err := cleanupExpiredSessions(context.Background(), db, cleanupTestNow)
	if err != nil {
		t.Fatalf("cleanup: %v", err)
	}
	if !report.At.Equal(cleanupTestNow) {
		t.Fatalf("report at = %v, want %v", report.At, cleanupTestNow)
	}
	if report.Sessions != 2 || report.ViewSessions != 2 || report.IdempotencyKeys != 2 {
		t.Fatalf("deleted = sessions:%d view:%d idempotency:%d, want 2/2/2",
			report.Sessions, report.ViewSessions, report.IdempotencyKeys)
	}

	if got := countCleanupRows(t, db, "sessions"); got != 1 {
		t.Fatalf("sessions after cleanup = %d, want 1", got)
	}
	var sessionToken string
	if err := db.QueryRow("SELECT token_hash FROM sessions").Scan(&sessionToken); err != nil {
		t.Fatalf("read active session: %v", err)
	}
	if sessionToken != hash("session-active") {
		t.Fatalf("保留的管理会话 = %q, want %q", sessionToken, hash("session-active"))
	}
	if got := countCleanupRows(t, db, "view_sessions"); got != 1 {
		t.Fatalf("view_sessions after cleanup = %d, want 1", got)
	}
	var viewToken string
	if err := db.QueryRow("SELECT token_hash FROM view_sessions").Scan(&viewToken); err != nil {
		t.Fatalf("read active view session: %v", err)
	}
	if viewToken != hash("view-active") {
		t.Fatalf("保留的画面会话 = %q, want %q", viewToken, hash("view-active"))
	}
	if got := countCleanupRows(t, db, "idempotency_keys"); got != 1 {
		t.Fatalf("idempotency_keys after cleanup = %d, want 1", got)
	}
	var idemKey string
	if err := db.QueryRow("SELECT key FROM idempotency_keys").Scan(&idemKey); err != nil {
		t.Fatalf("read active idempotency key: %v", err)
	}
	if idemKey != "idem-active" {
		t.Fatalf("保留的幂等 key = %q, want idem-active", idemKey)
	}
	if got := countCleanupRows(t, db, "view_tokens"); got != 2 {
		t.Fatalf("view_tokens after cleanup = %d, want 2（清理不应删除令牌）", got)
	}

	again, err := cleanupExpiredSessions(context.Background(), db, cleanupTestNow)
	if err != nil {
		t.Fatalf("second cleanup: %v", err)
	}
	if again.Sessions != 0 || again.ViewSessions != 0 || again.IdempotencyKeys != 0 {
		t.Fatalf("second cleanup deleted = %+v, want all zero", again)
	}
}

// 关闭屏障依赖：ctx 已取消时清理立即返回取消错误且不改动数据。
func TestCleanupExpiredSessionsCanceledContextLeavesRows(t *testing.T) {
	db := newAssetGCTestDB(t)
	insertCleanupSession(t, db, "session-expired", cleanupTestNow.UnixMilli()-1000)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := cleanupExpiredSessions(ctx, db, cleanupTestNow); !errors.Is(err, context.Canceled) {
		t.Fatalf("cleanup error = %v, want context.Canceled", err)
	}
	if got := countCleanupRows(t, db, "sessions"); got != 1 {
		t.Fatalf("sessions after canceled cleanup = %d, want 1", got)
	}
}

// 限流 sweep：窗口外的尝试记录与其 key 被删除，混合 key 只保留窗口内记录。
func TestSweepRateAttemptsExpiresKeys(t *testing.T) {
	now := cleanupTestNow
	attempts := map[string][]time.Time{
		"expired": {now.Add(-2 * time.Minute)},
		"mixed":   {now.Add(-90 * time.Second), now.Add(-30 * time.Second), now.Add(-10 * time.Second)},
		"fresh":   {now.Add(-time.Second)},
		"empty":   nil,
	}
	expired, evicted := sweepRateAttempts(attempts, now, time.Minute, 100)
	if expired != 2 || evicted != 0 {
		t.Fatalf("sweep = expired:%d evicted:%d, want 2/0", expired, evicted)
	}
	if len(attempts) != 2 {
		t.Fatalf("keys after sweep = %d, want 2 (%v)", len(attempts), attempts)
	}
	if _, ok := attempts["expired"]; ok {
		t.Fatal("过期的限流 key 未被删除")
	}
	if _, ok := attempts["empty"]; ok {
		t.Fatal("无记录的限流 key 未被删除")
	}
	if got := attempts["mixed"]; len(got) != 2 {
		t.Fatalf("mixed 保留记录数 = %d, want 2", len(got))
	}
	if got := attempts["fresh"]; len(got) != 1 {
		t.Fatalf("fresh 保留记录数 = %d, want 1", len(got))
	}
}

// 限流 sweep：key 数量超过上限时按最旧记录淘汰到低水位，最新 key 保留。
func TestSweepRateAttemptsEnforcesKeyLimit(t *testing.T) {
	now := cleanupTestNow
	const maxKeys = 100
	attempts := make(map[string][]time.Time, maxKeys+20)
	for i := 0; i < maxKeys+20; i++ {
		// i 越小记录越旧，用于断言淘汰顺序。
		attempts[fmt.Sprintf("key-%03d", i)] = []time.Time{now.Add(-time.Duration(maxKeys+20-i) * time.Second)}
	}
	expired, evicted := sweepRateAttempts(attempts, now, 10*time.Minute, maxKeys)
	if expired != 0 {
		t.Fatalf("不应清理窗口内记录: expired=%d", expired)
	}
	if evicted != maxKeys+20-(maxKeys-maxKeys/rateLowWaterDivisor) {
		t.Fatalf("evicted = %d, want %d", evicted, maxKeys+20-(maxKeys-maxKeys/rateLowWaterDivisor))
	}
	if len(attempts) != maxKeys-maxKeys/rateLowWaterDivisor {
		t.Fatalf("keys after eviction = %d, want %d", len(attempts), maxKeys-maxKeys/rateLowWaterDivisor)
	}
	for i := 0; i < 30; i++ {
		if _, ok := attempts[fmt.Sprintf("key-%03d", i)]; ok {
			t.Fatalf("最旧的 key-%03d 应被淘汰", i)
		}
	}
	if _, ok := attempts["key-030"]; !ok {
		t.Fatal("低水位内的 key-030 应保留")
	}
	if _, ok := attempts["key-119"]; !ok {
		t.Fatal("最新的 key-119 应保留")
	}
}

// 限流窗口语义不变：窗口内达到上限拒绝、不同 key 互不影响、窗口过后重新放行，
// 且被拒绝的尝试不写入窗口。
func TestAllowRateAttemptKeepsWindowSemantics(t *testing.T) {
	attempts := map[string][]time.Time{}
	base := cleanupTestNow
	for i := 0; i < rateMaxAttempts; i++ {
		if !allowRateAttempt(attempts, "ip:127.0.0.1", base.Add(time.Duration(i)*time.Second), rateWindow, rateMaxAttempts) {
			t.Fatalf("第 %d 次尝试应放行", i+1)
		}
	}
	if allowRateAttempt(attempts, "ip:127.0.0.1", base.Add(5*time.Second), rateWindow, rateMaxAttempts) {
		t.Fatal("窗口内第 6 次尝试应被拒绝")
	}
	if got := len(attempts["ip:127.0.0.1"]); got != rateMaxAttempts {
		t.Fatalf("被拒绝的尝试不应写入窗口: %d", got)
	}
	if !allowRateAttempt(attempts, "ip:127.0.0.2", base.Add(5*time.Second), rateWindow, rateMaxAttempts) {
		t.Fatal("不同 key 不应互相影响")
	}
	if !allowRateAttempt(attempts, "ip:127.0.0.1", base.Add(2*time.Minute), rateWindow, rateMaxAttempts) {
		t.Fatal("窗口过期后应重新放行")
	}
	if got := len(attempts["ip:127.0.0.1"]); got != 1 {
		t.Fatalf("窗口过期后记录数 = %d, want 1", got)
	}
}

// server.rate 保持原有 429 语义，并在容量触发时清理/淘汰，使 attempts map 有界。
func TestServerRateLimitedMapStaysBounded(t *testing.T) {
	s := &server{attempts: make(map[string][]time.Time)}
	for i := 0; i < rateMaxAttempts; i++ {
		if !s.rate("ip:10.0.0.1") {
			t.Fatalf("第 %d 次限流尝试应放行", i+1)
		}
	}
	if s.rate("ip:10.0.0.1") {
		t.Fatal("窗口内第 6 次登录尝试应返回 429")
	}

	// 过期的历史 key 在超过容量时被立即清扫。
	for i := 0; i < rateMaxKeys+1; i++ {
		s.attempts[fmt.Sprintf("stale:%05d", i)] = []time.Time{time.Now().Add(-2 * time.Minute)}
	}
	if !s.rate("ip:10.0.0.2") {
		t.Fatal("新 key 应放行")
	}
	if got := len(s.attempts); got != 2 {
		t.Fatalf("过期 key 未清理: attempts=%d, want 2", got)
	}

	// 全部为窗口内记录时按最旧淘汰，key 数量不超过上限。
	s2 := &server{attempts: make(map[string][]time.Time)}
	base := time.Now()
	for i := 0; i < rateMaxKeys+1; i++ {
		s2.attempts[fmt.Sprintf("fresh:%05d", i)] = []time.Time{base.Add(time.Duration(i) * time.Millisecond)}
	}
	if !s2.rate("ip:10.0.0.3") {
		t.Fatal("新 key 应放行")
	}
	if got := len(s2.attempts); got > rateMaxKeys {
		t.Fatalf("attempts 超过上限: %d > %d", got, rateMaxKeys)
	}
	if _, ok := s2.attempts["fresh:00000"]; ok {
		t.Fatal("最旧的限流 key 应被淘汰")
	}
	if _, ok := s2.attempts["fresh:10000"]; !ok {
		t.Fatal("最新的限流 key 应保留")
	}
}

// 后台清理任务：启动时先清一次、之后按小周期继续清理，ctx 取消后可被
// backgroundWG join 且不再执行清理。
func TestStartSessionCleanupRunsPeriodicallyAndStops(t *testing.T) {
	t.Setenv("MINISCADA_SESSION_CLEANUP_INTERVAL", "20ms")
	// 本用例只验证会话清理；死信表不建，显式关闭保留清理避免无关告警。
	t.Setenv("MINISCADA_OUTBOX_DEAD_RETENTION", "off")
	db := newAssetGCTestDB(t)
	expired := func() int64 { return time.Now().UTC().UnixMilli() - 1000 }
	insertCleanupSession(t, db, "startup-expired", expired())
	s := &server{db: db}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s.startSessionCleanup(ctx)

	waitCleanupSessionRows(t, db, 0, 5*time.Second) // 启动时立即清理
	insertCleanupSession(t, db, "periodic-expired", expired())
	waitCleanupSessionRows(t, db, 0, 5*time.Second) // ticker 周期清理

	cancel()
	joined := make(chan struct{})
	go func() {
		s.backgroundWG.Wait()
		close(joined)
	}()
	select {
	case <-joined:
	case <-time.After(5 * time.Second):
		t.Fatal("取消后清理协程未被 backgroundWG join")
	}

	insertCleanupSession(t, db, "after-cancel", expired())
	time.Sleep(100 * time.Millisecond)
	if got := countCleanupRows(t, db, "sessions"); got != 1 {
		t.Fatalf("取消后清理仍被执行: sessions=%d, want 1", got)
	}
}

func waitCleanupSessionRows(t *testing.T, db *sql.DB, want int, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		if got := countCleanupRows(t, db, "sessions"); got == want {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("sessions = %d, want %d (timeout %v)", countCleanupRows(t, db, "sessions"), want, timeout)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// applyCleanupDeadLetterTable 在 cleanup 测试库上补建 history_outbox_dead：
// newAssetGCTestDB 只应用 001，死信清理需要 002 的表结构。
func applyCleanupDeadLetterTable(t *testing.T, db *sql.DB) {
	t.Helper()
	if _, err := db.Exec(strings.TrimPrefix(migrations.OutboxDeadLetter, "\uFEFF")); err != nil {
		t.Fatalf("应用死信表迁移: %v", err)
	}
}

// insertCleanupDeadLetter 写入一行死信（dead_ms 由调用方控制，便于构造保留边界）。
func insertCleanupDeadLetter(t *testing.T, db *sql.DB, id, deadMS int64) {
	t.Helper()
	if _, err := db.Exec(`INSERT INTO history_outbox_dead(id,sample_json,bytes,error,created_ms,dead_ms) VALUES(?,?,?,?,?,?)`,
		id, `{"pointId":`, 12, "invalid sample", deadMS-500, deadMS); err != nil {
		t.Fatalf("insert dead letter %d: %v", id, err)
	}
}

// waitCleanupRows 轮询等待指定表行数到达期望值（后台清理是异步的）。
func waitCleanupRows(t *testing.T, db *sql.DB, table string, want int, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		if got := countCleanupRows(t, db, table); got == want {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s = %d, want %d (timeout %v)", table, countCleanupRows(t, db, table), want, timeout)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// deadLetterIDsInCleanup 返回按 id 升序的死信行 id。
func deadLetterIDsInCleanup(t *testing.T, db *sql.DB) []int64 {
	t.Helper()
	rows, err := db.Query("SELECT id FROM history_outbox_dead ORDER BY id")
	if err != nil {
		t.Fatalf("查询死信行: %v", err)
	}
	defer rows.Close()
	var ids []int64
	for rows.Next() {
		var id int64
		if err = rows.Scan(&id); err != nil {
			t.Fatalf("读取死信行 id: %v", err)
		}
		ids = append(ids, id)
	}
	if err = rows.Err(); err != nil {
		t.Fatalf("遍历死信行: %v", err)
	}
	return ids
}

// F-05：周期清理按保留期回收死信——dead_ms 早于截止时间的行删除，边界与更新的
// 行保留，与会话清理同一次执行；dead_letter_total 不回退。
func TestCleanupExpiredDataPrunesOldDeadLetters(t *testing.T) {
	db := newAssetGCTestDB(t)
	applyCleanupDeadLetterTable(t, db)
	base := cleanupTestNow.UnixMilli()
	const retention = 720 * time.Hour
	cutoff := base - int64(retention/time.Millisecond)
	insertCleanupDeadLetter(t, db, 1, cutoff-1) // 早于截止时间：删除
	insertCleanupDeadLetter(t, db, 2, cutoff)   // 恰好等于截止时间：保留
	insertCleanupDeadLetter(t, db, 3, base-1000)
	insertCleanupSession(t, db, "session-expired", base-1000)
	insertCleanupSession(t, db, "session-active", base+60000)
	if _, err := db.Exec(`INSERT INTO history_stats(key,value,updated_ms) VALUES('dead_letter_total',3,1)`); err != nil {
		t.Fatalf("写入累计死信计数: %v", err)
	}

	report, err := cleanupExpiredData(context.Background(), db, cleanupTestNow, retention)
	if err != nil {
		t.Fatalf("cleanupExpiredData: %v", err)
	}
	if report.At != cleanupTestNow.UTC() {
		t.Fatalf("report.At = %v，期望 %v", report.At, cleanupTestNow.UTC())
	}
	if report.Sessions != 1 || report.ViewSessions != 0 || report.IdempotencyKeys != 0 || report.DeadLetters != 1 {
		t.Fatalf("report = %+v，期望 sessions=1 deadLetters=1", report)
	}
	if ids := deadLetterIDsInCleanup(t, db); len(ids) != 2 || ids[0] != 2 || ids[1] != 3 {
		t.Fatalf("保留的死信行 = %v，期望 [2 3]（边界行与更新行保留）", ids)
	}
	if got := countCleanupRows(t, db, "sessions"); got != 1 {
		t.Fatalf("sessions after cleanup = %d, want 1", got)
	}
	var deadTotal int64
	if err = db.QueryRow(`SELECT value FROM history_stats WHERE key='dead_letter_total'`).Scan(&deadTotal); err != nil {
		t.Fatalf("读取 dead_letter_total: %v", err)
	}
	if deadTotal != 3 {
		t.Fatalf("dead_letter_total = %d，期望保持累计值 3（清理不回退）", deadTotal)
	}
}

// F-05：保留期 <=0 表示禁用死信清理，不删除任何死信行。
func TestCleanupExpiredDataDeadLetterRetentionDisabled(t *testing.T) {
	db := newAssetGCTestDB(t)
	applyCleanupDeadLetterTable(t, db)
	base := cleanupTestNow.UnixMilli()
	oldDeadMS := base - int64(30*24*time.Hour/time.Millisecond)
	insertCleanupDeadLetter(t, db, 1, oldDeadMS)
	for _, retention := range []time.Duration{0, -time.Hour} {
		report, err := cleanupExpiredData(context.Background(), db, cleanupTestNow, retention)
		if err != nil {
			t.Fatalf("retention=%v cleanupExpiredData: %v", retention, err)
		}
		if report.DeadLetters != 0 {
			t.Fatalf("retention=%v 删除了 %d 行死信，期望禁用时 0 行", retention, report.DeadLetters)
		}
	}
	if ids := deadLetterIDsInCleanup(t, db); len(ids) != 1 || ids[0] != 1 {
		t.Fatalf("禁用保留清理后死信行 = %v，期望原样保留 [1]", ids)
	}
}

// F-05：死信保留期环境变量解析——默认 720h；off/<=0 禁用；合法 duration 生效；
// 非法值告警回退默认（避免配置笔误导致死信无界增长）。
func TestOutboxDeadRetentionEnv(t *testing.T) {
	cases := []struct {
		name string
		raw  string
		want time.Duration
	}{
		{"未设置回退默认 720h", "", defaultOutboxDeadRetention},
		{"off 禁用", "off", 0},
		{"OFF 大小写不敏感禁用", "OFF", 0},
		{"零时长禁用", "0s", 0},
		{"负时长禁用", "-1h", 0},
		{"合法小时生效", "24h", 24 * time.Hour},
		{"合法分钟生效", "30m", 30 * time.Minute},
		{"非法值回退默认", "30d", defaultOutboxDeadRetention},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("MINISCADA_OUTBOX_DEAD_RETENTION", tc.raw)
			if got := outboxDeadRetention(); got != tc.want {
				t.Fatalf("outboxDeadRetention(%q) = %v，期望 %v", tc.raw, got, tc.want)
			}
		})
	}
}

// F-05：后台清理任务启动时先清一次死信，之后按周期继续清理；保留期内的新死信
// 不被删除，取消后协程可被 backgroundWG join。
func TestStartSessionCleanupPrunesDeadLetters(t *testing.T) {
	t.Setenv("MINISCADA_SESSION_CLEANUP_INTERVAL", "20ms")
	t.Setenv("MINISCADA_OUTBOX_DEAD_RETENTION", "1h")
	db := newAssetGCTestDB(t)
	applyCleanupDeadLetterTable(t, db)
	nowMS := time.Now().UTC().UnixMilli()
	insertCleanupDeadLetter(t, db, 1, nowMS-int64(2*time.Hour/time.Millisecond)) // 超出保留期：删除
	insertCleanupDeadLetter(t, db, 2, nowMS)                                     // 保留期内：保留
	s := &server{db: db}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s.startSessionCleanup(ctx)

	waitCleanupRows(t, db, "history_outbox_dead", 1, 5*time.Second) // 启动/周期清理
	var keptID int64
	if err := db.QueryRow("SELECT id FROM history_outbox_dead").Scan(&keptID); err != nil {
		t.Fatalf("读取保留的死信行: %v", err)
	}
	if keptID != 2 {
		t.Fatalf("保留的死信 id = %d，期望保留期内新死信 2", keptID)
	}

	cancel()
	joined := make(chan struct{})
	go func() {
		s.backgroundWG.Wait()
		close(joined)
	}()
	select {
	case <-joined:
	case <-time.After(5 * time.Second):
		t.Fatal("取消后死信清理协程未被 backgroundWG join")
	}
}
