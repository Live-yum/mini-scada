package outboxctl

import (
	"bytes"
	"context"
	"database/sql"
	"path/filepath"
	"strings"
	"testing"

	_ "modernc.org/sqlite"

	"mini-scada/internal/historian"
)

// deadTestSchema 模拟 001 的 outbox/统计表与 002 的死信表结构；测试用最小 schema
// 以容纳坏 JSON 样本（生产 001 对 sample_json 有 json_valid CHECK）。
const deadTestSchema = `
CREATE TABLE history_outbox(id INTEGER PRIMARY KEY AUTOINCREMENT,point_id TEXT NOT NULL DEFAULT '',time_ms INTEGER NOT NULL DEFAULT 0,received_ms INTEGER NOT NULL DEFAULT 0,sample_json TEXT NOT NULL,bytes INTEGER NOT NULL,created_ms INTEGER NOT NULL);
CREATE TABLE history_stats(key TEXT PRIMARY KEY,value INTEGER NOT NULL,updated_ms INTEGER NOT NULL);
CREATE TABLE history_outbox_dead(id INTEGER PRIMARY KEY,sample_json TEXT NOT NULL,bytes INTEGER NOT NULL,error TEXT NOT NULL,created_ms INTEGER NOT NULL,dead_ms INTEGER NOT NULL);
`

const (
	deadValidSample = `{"pointId":"point-a","type":"float64","timeMs":1000,"receivedMs":1100,"value":1.5,"quality":"good"}`
	deadBadSample   = `{"pointId":`
)

// deadFixture 创建含队列/统计/死信表的数据库，并预置两条死信：id=10 的 sample_json
// 合法（重放后可被 Flush 写入），id=11 的 sample_json 是坏 JSON（重放后会再次进死信）。
func deadFixture(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "dead.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	defer db.Close()
	if _, err = db.Exec(deadTestSchema); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(`INSERT INTO history_outbox_dead(id,sample_json,bytes,error,created_ms,dead_ms) VALUES(10,?,?,'json: invalid shape',1200,5000),(11,?,?,'invalid character',1500,6000)`, deadValidSample, len(deadValidSample), deadBadSample, len(deadBadSample)); err != nil {
		t.Fatal(err)
	}
	return path
}

// openDeadFixture 以读写连接打开 deadFixture 生成的数据库。
func openDeadFixture(t *testing.T, path string) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", path+"?_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = db.Close() })
	return db
}

// deadTableCount 返回指定表的行数（参数只来自本文件常量）。
func deadTableCount(t *testing.T, db *sql.DB, table string) int64 {
	t.Helper()
	var n int64
	if err := db.QueryRow("SELECT count(*) FROM " + table).Scan(&n); err != nil {
		t.Fatalf("统计 %s 行数: %v", table, err)
	}
	return n
}

// statsInt 返回 history_stats 中某个键的值；键不存在时 ok=false。
func statsInt(t *testing.T, db *sql.DB, key string) (value int64, ok bool) {
	t.Helper()
	err := db.QueryRow("SELECT value FROM history_stats WHERE key=?", key).Scan(&value)
	if err == sql.ErrNoRows {
		return 0, false
	}
	if err != nil {
		t.Fatalf("读取统计 %s: %v", key, err)
	}
	return value, true
}

// recordedSink 记录 Flush 写入的历史样本。
type recordedSink struct{ seen []historian.Record }

func (s *recordedSink) Write(_ context.Context, records []historian.Record) error {
	s.seen = append(s.seen, records...)
	return nil
}

// TestDeadListPaginates 验证 dead list 的分页、条数统计与参数校验，且属于只读操作。
func TestDeadListPaginates(t *testing.T) {
	path := deadFixture(t)
	before, err := filepath.Glob(filepath.Join(filepath.Dir(path), "dead.db*"))
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err = runDeadList(path, 1, 0, &out); err != nil {
		t.Fatal(err)
	}
	text := out.String()
	for _, want := range []string{"死信共 2 条", "ID=10", "还有 1 条未显示", "offset=0"} {
		if !strings.Contains(text, want) {
			t.Fatalf("第一页输出缺少 %q：\n%s", want, text)
		}
	}
	if strings.Contains(text, "ID=11") {
		t.Fatalf("第一页不应包含第二页的 ID=11：\n%s", text)
	}
	out.Reset()
	if err = runDeadList(path, 1, 1, &out); err != nil {
		t.Fatal(err)
	}
	text = out.String()
	if !strings.Contains(text, "ID=11") || strings.Contains(text, "ID=10") || strings.Contains(text, "还有") {
		t.Fatalf("第二页输出不符：\n%s", text)
	}
	if err = runDeadList(path, 0, 0, &out); err == nil {
		t.Fatal("limit=0 未报错")
	}
	if err = runDeadList(path, maxDeadLimit+1, 0, &out); err == nil {
		t.Fatal("limit 超过上限未报错")
	}
	if err = runDeadList(path, 10, -1, &out); err == nil {
		t.Fatal("负 offset 未报错")
	}
	if err = runDeadList(filepath.Join(t.TempDir(), "missing.db"), 10, 0, &out); err == nil {
		t.Fatal("缺失数据库未报错")
	}
	after, err := filepath.Glob(filepath.Join(filepath.Dir(path), "dead.db*"))
	if err != nil {
		t.Fatal(err)
	}
	if len(after) != len(before) {
		t.Fatalf("dead list 改动了数据库文件集合：%v -> %v", before, after)
	}
	db := openDeadFixture(t, path)
	if got := deadTableCount(t, db, "history_outbox_dead"); got != 2 {
		t.Fatalf("只读列表后死信行数 = %d，期望仍为 2", got)
	}
}

// TestDeadListExplainsMissingMigration 验证旧库缺少 002 表时给出可执行提示。
func TestDeadListExplainsMissingMigration(t *testing.T) {
	path := filepath.Join(t.TempDir(), "old.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(`CREATE TABLE history_outbox(id INTEGER PRIMARY KEY,created_ms INTEGER)`); err != nil {
		db.Close()
		t.Fatal(err)
	}
	db.Close()
	err = runDeadList(path, 10, 0, &bytes.Buffer{})
	if err == nil || !strings.Contains(err.Error(), "迁移 002") {
		t.Fatalf("错误 = %v，期望提示先应用迁移 002", err)
	}
}

// TestDeadReplayThenFlushWritesSample 验证死信重放保留 sample_json/bytes/created_ms、
// 删除死信行、同步队列统计，并在下一次 Flush 中真正写入历史库。
func TestDeadReplayThenFlushWritesSample(t *testing.T) {
	path := deadFixture(t)
	var out bytes.Buffer
	if err := runDeadReplay(path, 10, &out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "已重放回 history_outbox") {
		t.Fatalf("重放输出: %s", out.String())
	}
	db := openDeadFixture(t, path)
	if got := deadTableCount(t, db, "history_outbox_dead"); got != 1 {
		t.Fatalf("重放后死信行数 = %d，期望 1（仅剩 ID=11）", got)
	}
	var raw string
	var bytesN, created, timeMS, receivedMS int64
	var pointID string
	if err := db.QueryRow(`SELECT sample_json,bytes,created_ms,point_id,time_ms,received_ms FROM history_outbox WHERE id=10`).Scan(&raw, &bytesN, &created, &pointID, &timeMS, &receivedMS); err != nil {
		t.Fatalf("重放后 outbox 缺少 ID=10: %v", err)
	}
	if raw != deadValidSample || bytesN != int64(len(deadValidSample)) || created != 1200 || pointID != "point-a" || timeMS != 1000 || receivedMS != 1100 {
		t.Fatalf("重放行字段不符: raw=%q bytes=%d created=%d point=%q time=%d received=%d", raw, bytesN, created, pointID, timeMS, receivedMS)
	}
	if v, ok := statsInt(t, db, "queue_rows"); !ok || v != 1 {
		t.Fatalf("重放后 queue_rows = %d（存在=%t），期望 1", v, ok)
	}
	if v, ok := statsInt(t, db, "queue_bytes"); !ok || v != int64(len(deadValidSample)) {
		t.Fatalf("重放后 queue_bytes = %d（存在=%t），期望 %d", v, ok, len(deadValidSample))
	}
	sink := &recordedSink{}
	n, err := (historian.Queue{DB: db, MaxRows: 100, MaxBytes: 1 << 20}).Flush(context.Background(), sink, 10)
	if err != nil || n != 1 || len(sink.seen) != 1 {
		t.Fatalf("重放后 Flush: n=%d seen=%d err=%v", n, len(sink.seen), err)
	}
	if sink.seen[0].Sample.PointID != "point-a" || sink.seen[0].Sample.TimeMS != 1000 {
		t.Fatalf("写入的历史样本不符: %+v", sink.seen[0].Sample)
	}
	if got := deadTableCount(t, db, "history_outbox"); got != 0 {
		t.Fatalf("Flush 后 outbox 行数 = %d，期望 0", got)
	}
	if got := deadTableCount(t, db, "history_outbox_dead"); got != 1 {
		t.Fatalf("Flush 后死信行数 = %d，期望 1", got)
	}
	if v, ok := statsInt(t, db, "queue_rows"); !ok || v != 0 {
		t.Fatalf("Flush 后 queue_rows = %d（存在=%t），期望 0", v, ok)
	}
}

// TestDeadReplayBadJSONReturnsToDeadOnce 验证坏 JSON 死信重放后再次 Flush 会重新进入
// 死信表且不产生重复行（同一个 id 只出现一次）。
func TestDeadReplayBadJSONReturnsToDeadOnce(t *testing.T) {
	path := deadFixture(t)
	if err := runDeadReplay(path, 11, &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	db := openDeadFixture(t, path)
	if got := deadTableCount(t, db, "history_outbox"); got != 1 {
		t.Fatalf("重放坏 JSON 后 outbox 行数 = %d，期望 1", got)
	}
	sink := &recordedSink{}
	n, err := (historian.Queue{DB: db, MaxRows: 100, MaxBytes: 1 << 20}).Flush(context.Background(), sink, 10)
	if err != nil || n != 1 || len(sink.seen) != 0 {
		t.Fatalf("坏 JSON 重放后 Flush: n=%d seen=%d err=%v，期望只转入死信不写 sink", n, len(sink.seen), err)
	}
	if got := deadTableCount(t, db, "history_outbox"); got != 0 {
		t.Fatalf("Flush 后 outbox 行数 = %d，期望 0", got)
	}
	var sameID int64
	if err := db.QueryRow("SELECT count(*) FROM history_outbox_dead WHERE id=11").Scan(&sameID); err != nil {
		t.Fatal(err)
	}
	if sameID != 1 {
		t.Fatalf("死信 ID=11 出现 %d 次，期望 1（不重复入死信）", sameID)
	}
	if got := deadTableCount(t, db, "history_outbox_dead"); got != 2 {
		t.Fatalf("死信行数 = %d，期望 2（原本的 ID=10 与重新入死信的 ID=11）", got)
	}
}

// TestDeadReplayAtomicOnConflict 验证重放事务原子性：outbox 主键冲突时死信行保留、
// 队列统计与 outbox 内容都不变。
func TestDeadReplayAtomicOnConflict(t *testing.T) {
	path := deadFixture(t)
	occupied := `{"pointId":"occupied","timeMs":1,"receivedMs":1,"value":0,"quality":"good"}`
	func() {
		db := openDeadFixture(t, path)
		if _, err := db.Exec("INSERT INTO history_outbox(id,point_id,time_ms,received_ms,sample_json,bytes,created_ms) VALUES(10,'occupied',1,1,?,?,1)", occupied, len(occupied)); err != nil {
			t.Fatal(err)
		}
	}()
	err := runDeadReplay(path, 10, &bytes.Buffer{})
	if err == nil || !strings.Contains(err.Error(), "outbox 未改变") {
		t.Fatalf("重放冲突错误 = %v，期望提示 outbox 未改变", err)
	}
	db := openDeadFixture(t, path)
	var raw string
	if err := db.QueryRow("SELECT sample_json FROM history_outbox WHERE id=10").Scan(&raw); err != nil || raw != occupied {
		t.Fatalf("冲突后 outbox 行被改动: %q %v", raw, err)
	}
	if got := deadTableCount(t, db, "history_outbox_dead"); got != 2 {
		t.Fatalf("冲突后死信行数 = %d，期望保持 2", got)
	}
	if v, ok := statsInt(t, db, "queue_rows"); ok {
		t.Fatalf("冲突后 queue_rows 被写入 = %d，期望不变", v)
	}
	if err := runDeadReplay(path, 99, &bytes.Buffer{}); err == nil || !strings.Contains(err.Error(), "不存在") {
		t.Fatalf("未知死信 ID 错误 = %v，期望提示不存在", err)
	}
}

// TestDeadDropRequiresConfirmation 验证 dead drop 必须显式 -yes 确认，确认后永久删除
// 且不改动队列统计。
func TestDeadDropRequiresConfirmation(t *testing.T) {
	path := deadFixture(t)
	var out, errOut bytes.Buffer
	if code := runDeadCLI([]string{"drop", "-db", path, "-id", "10"}, &out, &errOut); code != 2 {
		t.Fatalf("未确认 drop 退出码 = %d，期望 2", code)
	}
	if !strings.Contains(errOut.String(), "-yes") {
		t.Fatalf("未确认提示缺少 -yes：%s", errOut.String())
	}
	db := openDeadFixture(t, path)
	if got := deadTableCount(t, db, "history_outbox_dead"); got != 2 {
		t.Fatalf("未确认 drop 后死信行数 = %d，期望仍为 2", got)
	}
	out.Reset()
	errOut.Reset()
	if code := runDeadCLI([]string{"drop", "-db", path, "-id", "10", "-yes"}, &out, &errOut); code != 0 {
		t.Fatalf("确认 drop 退出码 = %d（stderr=%s）", code, errOut.String())
	}
	if !strings.Contains(out.String(), "已永久删除") {
		t.Fatalf("drop 输出: %s", out.String())
	}
	if got := deadTableCount(t, db, "history_outbox_dead"); got != 1 {
		t.Fatalf("确认 drop 后死信行数 = %d，期望 1", got)
	}
	if got := deadTableCount(t, db, "history_outbox"); got != 0 {
		t.Fatalf("drop 后 outbox 行数 = %d，期望 0", got)
	}
	if v, ok := statsInt(t, db, "dead_letter_total"); ok {
		t.Fatalf("drop 不应改写 dead_letter_total = %d", v)
	}
	out.Reset()
	if code := runDeadCLI([]string{"drop", "-db", path, "-id", "999", "-yes"}, &out, &errOut); code != 1 {
		t.Fatalf("删除不存在的死信退出码 = %d，期望 1", code)
	}
	// 兼容设计文档里的位置参数写法：dead drop <id>（-yes 必须在位置参数之前）。
	out.Reset()
	if code := runDeadCLI([]string{"drop", "-db", path, "-yes", "11"}, &out, &errOut); code != 0 {
		t.Fatalf("位置参数形式 drop 退出码 = %d（stderr=%s）", code, errOut.String())
	}
	if got := deadTableCount(t, db, "history_outbox_dead"); got != 0 {
		t.Fatalf("位置参数形式 drop 后死信行数 = %d，期望 0", got)
	}
}

// TestDeadCLIPositionalReplay 验证 dead replay <id> 位置参数写法可用。
func TestDeadCLIPositionalReplay(t *testing.T) {
	path := deadFixture(t)
	var out, errOut bytes.Buffer
	if code := runDeadCLI([]string{"replay", "-db", path, "10"}, &out, &errOut); code != 0 {
		t.Fatalf("位置参数形式 replay 退出码 = %d（stderr=%s）", code, errOut.String())
	}
	if !strings.Contains(out.String(), "已重放回 history_outbox") {
		t.Fatalf("replay 输出: %s", out.String())
	}
	db := openDeadFixture(t, path)
	if got := deadTableCount(t, db, "history_outbox_dead"); got != 1 {
		t.Fatalf("重放后死信行数 = %d，期望 1", got)
	}
	if got := deadTableCount(t, db, "history_outbox"); got != 1 {
		t.Fatalf("重放后 outbox 行数 = %d，期望 1", got)
	}
}

// TestDeadCLIUsageErrors 验证 dead 子命令的用法错误返回退出码 2。
func TestDeadCLIUsageErrors(t *testing.T) {
	path := deadFixture(t)
	var out, errOut bytes.Buffer
	cases := [][]string{
		{},
		{"bogus"},
		{"list"},
		{"replay", "-db", path},
		{"drop", "-db", path},
		{"list", "-db", path, "extra"},
		{"replay", "-db", path, "not-a-number"},
		{"replay", "-db", path, "1", "2"},
	}
	for _, args := range cases {
		out.Reset()
		errOut.Reset()
		if code := runDeadCLI(args, &out, &errOut); code != 2 {
			t.Fatalf("runDeadCLI(%v) 退出码 = %d，期望 2", args, code)
		}
	}
}
