package storage

import (
	"database/sql"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"mini-scada/migrations"
)

func TestOpenInitialisesNewDatabase(t *testing.T) {
	dir := t.TempDir()
	before := time.Now().UTC().UnixMilli()

	db, err := Open(dir)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer db.Close()

	if got := db.Stats().MaxOpenConnections; got != 1 {
		t.Fatalf("MaxOpenConnections = %d, want 1", got)
	}

	var tables int
	if err = db.QueryRow("SELECT count(*) FROM sqlite_master WHERE type='table' AND name='schema_migrations'").Scan(&tables); err != nil {
		t.Fatalf("query sqlite_master: %v", err)
	}
	if tables != 1 {
		t.Fatalf("schema_migrations table count = %d, want 1", tables)
	}

	// 断言落在内建迁移列表的最新版本上，避免新增迁移时这里硬编码旧版本号。
	latest := migrations.All[len(migrations.All)-1].Version
	var version int
	var appliedMS int64
	if err = db.QueryRow("SELECT version, applied_ms FROM schema_migrations ORDER BY version DESC LIMIT 1").Scan(&version, &appliedMS); err != nil {
		t.Fatalf("query schema_migrations: %v", err)
	}
	if version != latest {
		t.Fatalf("schema version = %d, want %d", version, latest)
	}
	after := time.Now().UTC().UnixMilli()
	if appliedMS < before || appliedMS > after {
		t.Fatalf("applied_ms = %d, outside [%d,%d]", appliedMS, before, after)
	}

	var core int
	if err = db.QueryRow("SELECT count(*) FROM sqlite_master WHERE type='table' AND name IN ('admin','sessions','settings','connections','points')").Scan(&core); err != nil {
		t.Fatalf("query core tables: %v", err)
	}
	if core != 5 {
		t.Fatalf("core table count = %d, want 5", core)
	}

	// The historical DSN and pool settings are part of the storage contract.
	var foreignKeys int
	if err = db.QueryRow("PRAGMA foreign_keys").Scan(&foreignKeys); err != nil {
		t.Fatalf("PRAGMA foreign_keys: %v", err)
	}
	if foreignKeys != 1 {
		t.Fatalf("foreign_keys = %d, want 1", foreignKeys)
	}
	var busyTimeout int
	if err = db.QueryRow("PRAGMA busy_timeout").Scan(&busyTimeout); err != nil {
		t.Fatalf("PRAGMA busy_timeout: %v", err)
	}
	if busyTimeout != 5000 {
		t.Fatalf("busy_timeout = %d, want 5000", busyTimeout)
	}
	var journalMode string
	if err = db.QueryRow("PRAGMA journal_mode").Scan(&journalMode); err != nil {
		t.Fatalf("PRAGMA journal_mode: %v", err)
	}
	if journalMode != "wal" {
		t.Fatalf("journal_mode = %q, want %q", journalMode, "wal")
	}
}

func TestOpenIsIdempotent(t *testing.T) {
	dir := t.TempDir()

	first, err := Open(dir)
	if err != nil {
		t.Fatalf("first Open: %v", err)
	}
	var firstApplied int64
	if err = first.QueryRow("SELECT applied_ms FROM schema_migrations WHERE version=1").Scan(&firstApplied); err != nil {
		first.Close()
		t.Fatalf("query first applied_ms: %v", err)
	}
	if err = first.Close(); err != nil {
		t.Fatalf("close first database: %v", err)
	}

	second, err := Open(dir)
	if err != nil {
		t.Fatalf("second Open: %v", err)
	}
	defer second.Close()

	var rows, version int
	if err = second.QueryRow("SELECT count(*), max(version) FROM schema_migrations").Scan(&rows, &version); err != nil {
		t.Fatalf("query schema_migrations after reopen: %v", err)
	}
	// 新库应一次执行完全部内建迁移，重开不再追加版本记录；期望行数与版本都由列表推导。
	wantRows := len(migrations.All)
	wantVersion := migrations.All[len(migrations.All)-1].Version
	if rows != wantRows || version != wantVersion {
		t.Fatalf("schema_migrations after reopen = (%d rows, version %d), want (%d rows, version %d)", rows, version, wantRows, wantVersion)
	}
	var applied int64
	if err = second.QueryRow("SELECT applied_ms FROM schema_migrations WHERE version=1").Scan(&applied); err != nil {
		t.Fatalf("query applied_ms after reopen: %v", err)
	}
	if applied != firstApplied {
		t.Fatalf("applied_ms changed on reopen: %d -> %d; migration must not run twice", firstApplied, applied)
	}
}

func TestOpenFailsForBadDirectory(t *testing.T) {
	parent := t.TempDir()
	file := filepath.Join(parent, "not-a-directory")
	if err := os.WriteFile(file, []byte("x"), 0o600); err != nil {
		t.Fatalf("prepare file: %v", err)
	}

	db, err := Open(file)
	if err == nil {
		db.Close()
		t.Fatal("Open on a regular file succeeded, want error")
	}
	if db != nil {
		t.Fatal("Open returned a database handle together with an error")
	}
}

func TestOpenFailsWhenDatabasePathIsDirectory(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "config.db"), 0o700); err != nil {
		t.Fatalf("prepare occupied database path: %v", err)
	}

	db, err := Open(dir)
	if err == nil {
		db.Close()
		t.Fatal("Open with a directory at the database path succeeded, want error")
	}
	if db != nil {
		t.Fatal("Open returned a database handle together with an error")
	}
}

func TestOpenFailsForReadOnlyDirectory(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows 目录只读属性不阻止创建文件")
	}
	if os.Geteuid() == 0 {
		t.Skip("root 不受目录权限限制")
	}
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatalf("chmod read-only: %v", err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })

	db, err := Open(dir)
	if err == nil {
		db.Close()
		t.Fatal("Open on a read-only directory succeeded, want error")
	}
	if db != nil {
		t.Fatal("Open returned a database handle together with an error")
	}
}

// openMigrationTestDB 用与 Open 相同的 DSN 打开裸连接，便于测试直接构造数据库的
// schema 状态或直接调用 migrate。调用方必须显式 Close，保证后续 Open 能重新拿到文件。
func openMigrationTestDB(t *testing.T, dir string) *sql.DB {
	t.Helper()
	path := filepath.Join(dir, "config.db")
	db, err := sql.Open("sqlite", path+"?_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)")
	if err != nil {
		t.Fatalf("打开测试数据库: %v", err)
	}
	db.SetMaxOpenConns(1)
	return db
}

// countSchemaVersionRows 返回 schema_migrations 的行数与当前最高版本。
func countSchemaVersionRows(t *testing.T, db *sql.DB) (rows, max int) {
	t.Helper()
	if err := db.QueryRow("SELECT count(*), COALESCE(MAX(version),0) FROM schema_migrations").Scan(&rows, &max); err != nil {
		t.Fatalf("读取 schema_migrations: %v", err)
	}
	return rows, max
}

// countSchemaTables 返回 sqlite_master 中除 SQLite 内部表外的表数量。
func countSchemaTables(t *testing.T, db *sql.DB) int {
	t.Helper()
	var n int
	if err := db.QueryRow("SELECT count(*) FROM sqlite_master WHERE type='table' AND name NOT LIKE 'sqlite_%'").Scan(&n); err != nil {
		t.Fatalf("统计数据库表数量: %v", err)
	}
	return n
}

// tableExists 判断 schema 中是否存在指定名称的表。
func tableExists(t *testing.T, db *sql.DB, name string) bool {
	t.Helper()
	var n int
	if err := db.QueryRow("SELECT count(*) FROM sqlite_master WHERE type='table' AND name=?", name).Scan(&n); err != nil {
		t.Fatalf("查询表 %s: %v", name, err)
	}
	return n == 1
}

// TestOpenRejectsNewerSchemaVersion 验证数据库 schema 版本高于当前程序时拒绝启动，
// 且拒绝过程不修改数据库（版本记录与表结构保持原样）。
func TestOpenRejectsNewerSchemaVersion(t *testing.T) {
	dir := t.TempDir()
	db, err := Open(dir)
	if err != nil {
		t.Fatalf("首次 Open: %v", err)
	}
	wantTables := countSchemaTables(t, db)
	if err = db.Close(); err != nil {
		t.Fatalf("关闭初始化数据库: %v", err)
	}

	raw := openMigrationTestDB(t, dir)
	// 用“最新内建版本 + 1”伪造未来版本，避免新增迁移后与已应用版本撞主键。
	future := migrations.All[len(migrations.All)-1].Version + 1
	if _, err = raw.Exec("INSERT INTO schema_migrations(version,applied_ms) VALUES(?,?)", future, time.Now().UTC().UnixMilli()); err != nil {
		raw.Close()
		t.Fatalf("伪造高版本记录: %v", err)
	}
	if err = raw.Close(); err != nil {
		t.Fatalf("关闭伪造数据库: %v", err)
	}

	opened, err := Open(dir)
	if err == nil {
		opened.Close()
		t.Fatal("数据库 schema 版本高于程序时 Open 成功，期望拒绝启动")
	}
	if opened != nil {
		t.Fatal("Open 拒绝高版本数据库时返回了非 nil 连接")
	}
	for _, want := range []string{"高于当前程序支持", "备份", filepath.Join(dir, "config.db")} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("错误信息 %q 缺少 %q", err.Error(), want)
		}
	}

	raw = openMigrationTestDB(t, dir)
	defer raw.Close()
	if rows, max := countSchemaVersionRows(t, raw); rows != len(migrations.All)+1 || max != future {
		t.Fatalf("失败打开后 schema_migrations = (%d 行, 版本 %d)，期望保持 (%d 行, 版本 %d)", rows, max, len(migrations.All)+1, future)
	}
	if got := countSchemaTables(t, raw); got != wantTables {
		t.Fatalf("失败打开后表数量 = %d，期望保持不变 %d", got, wantTables)
	}
}

// TestOpenRejectsEmptySchemaMigrationsWithBusinessTables 验证 schema_migrations 存在但
// 0 行、且库中已有业务表时 fail-closed：不自动重跑初始迁移，也不改动数据库。
func TestOpenRejectsEmptySchemaMigrationsWithBusinessTables(t *testing.T) {
	dir := t.TempDir()
	db, err := Open(dir)
	if err != nil {
		t.Fatalf("首次 Open: %v", err)
	}
	if err = db.Close(); err != nil {
		t.Fatalf("关闭初始化数据库: %v", err)
	}

	raw := openMigrationTestDB(t, dir)
	if _, err = raw.Exec("DELETE FROM schema_migrations"); err != nil {
		raw.Close()
		t.Fatalf("清空版本记录: %v", err)
	}
	if err = raw.Close(); err != nil {
		t.Fatalf("关闭清空后的数据库: %v", err)
	}

	opened, err := Open(dir)
	if err == nil {
		opened.Close()
		t.Fatal("schema_migrations 为 0 行且存在业务表时 Open 成功，期望拒绝启动")
	}
	if opened != nil {
		t.Fatal("Open 拒绝损坏数据库时返回了非 nil 连接")
	}
	for _, want := range []string{"schema_migrations", "拒绝启动", "备份"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("错误信息 %q 缺少 %q", err.Error(), want)
		}
	}

	raw = openMigrationTestDB(t, dir)
	defer raw.Close()
	if rows, max := countSchemaVersionRows(t, raw); rows != 0 || max != 0 {
		t.Fatalf("失败打开后 schema_migrations = (%d 行, 版本 %d)，期望保持 0 行", rows, max)
	}
	if !tableExists(t, raw, "admin") {
		t.Fatal("失败打开后 admin 业务表丢失，说明被自动重建")
	}
}

// TestMigrateNewDatabaseAppliesAllVersions 验证新库按顺序一次执行全部已注册迁移，
// 不会只停在初始版本、留待下次启动补齐。
func TestMigrateNewDatabaseAppliesAllVersions(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.db")
	list := []migrations.Migration{
		{Version: 1, Name: "001_init", SQL: migrations.Initial},
		{Version: 2, Name: "002_test_step", SQL: "CREATE TABLE migrate_step(id INTEGER PRIMARY KEY, note TEXT NOT NULL);"},
		{Version: 3, Name: "003_test_step_row", SQL: "INSERT INTO migrate_step(id,note) VALUES(1,'v3');"},
	}

	db := openMigrationTestDB(t, dir)
	defer db.Close()
	if err := migrate(db, path, list); err != nil {
		t.Fatalf("新库迁移: %v", err)
	}
	if rows, max := countSchemaVersionRows(t, db); rows != 3 || max != 3 {
		t.Fatalf("新库 schema_migrations = (%d 行, 版本 %d)，期望 (3 行, 版本 3)", rows, max)
	}
}

// TestMigrateAppliesPendingVersionsInOrder 验证存量库按版本顺序逐条执行缺失迁移：
// v3 的 INSERT 依赖 v2 建表，能成功即说明没有乱序或跳过。
func TestMigrateAppliesPendingVersionsInOrder(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.db")
	list := []migrations.Migration{
		{Version: 1, Name: "001_init", SQL: migrations.Initial},
		{Version: 2, Name: "002_test_step", SQL: "CREATE TABLE migrate_step(id INTEGER PRIMARY KEY, note TEXT NOT NULL);"},
		{Version: 3, Name: "003_test_step_row", SQL: "INSERT INTO migrate_step(id,note) VALUES(1,'v3');"},
	}

	db := openMigrationTestDB(t, dir)
	if err := migrate(db, path, list[:1]); err != nil {
		db.Close()
		t.Fatalf("首次迁移: %v", err)
	}
	if err := db.Close(); err != nil {
		t.Fatalf("关闭首次迁移数据库: %v", err)
	}

	db = openMigrationTestDB(t, dir)
	defer db.Close()
	if err := migrate(db, path, list); err != nil {
		t.Fatalf("按版本升级: %v", err)
	}
	if rows, max := countSchemaVersionRows(t, db); rows != 3 || max != 3 {
		t.Fatalf("升级后 schema_migrations = (%d 行, 版本 %d)，期望 (3 行, 版本 3)", rows, max)
	}
	var versions string
	if err := db.QueryRow("SELECT group_concat(version, ',') FROM (SELECT version FROM schema_migrations ORDER BY version)").Scan(&versions); err != nil {
		t.Fatalf("读取版本顺序: %v", err)
	}
	if versions != "1,2,3" {
		t.Fatalf("版本记录 = %q，期望按序 \"1,2,3\"", versions)
	}
	var note string
	if err := db.QueryRow("SELECT note FROM migrate_step WHERE id=1").Scan(&note); err != nil {
		t.Fatalf("读取测试迁移写入的行: %v", err)
	}
	if note != "v3" {
		t.Fatalf("migrate_step.note = %q，期望 %q", note, "v3")
	}

	// 已是最新版本时再次迁移必须幂等，不重复写版本记录。
	if err := migrate(db, path, list); err != nil {
		t.Fatalf("重复迁移: %v", err)
	}
	if rows, max := countSchemaVersionRows(t, db); rows != 3 || max != 3 {
		t.Fatalf("重复迁移后 schema_migrations = (%d 行, 版本 %d)，期望保持不变", rows, max)
	}
}

// TestMigrateRollsBackFailedVersion 验证单条迁移失败时只回滚该条：已成功版本保持记录，
// 失败迁移的建表语句不残留，修复后可以继续升级。
func TestMigrateRollsBackFailedVersion(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.db")
	list := []migrations.Migration{
		{Version: 1, Name: "001_init", SQL: migrations.Initial},
		{Version: 2, Name: "002_test_ok", SQL: "CREATE TABLE migrate_ok(id INTEGER PRIMARY KEY);"},
		{Version: 3, Name: "003_test_broken", SQL: "CREATE TABLE migrate_broken(id INTEGER PRIMARY KEY); INSERT INTO missing_table(id) VALUES(1);"},
	}

	db := openMigrationTestDB(t, dir)
	defer db.Close()
	err := migrate(db, path, list)
	if err == nil {
		t.Fatal("包含失败迁移的升级返回成功，期望错误")
	}
	for _, want := range []string{"v3", "003_test_broken", "已回滚到版本 2"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("错误信息 %q 缺少 %q", err.Error(), want)
		}
	}

	// v2 已提交、v3 整体回滚。
	if rows, max := countSchemaVersionRows(t, db); rows != 2 || max != 2 {
		t.Fatalf("失败后 schema_migrations = (%d 行, 版本 %d)，期望 (2 行, 版本 2)", rows, max)
	}
	if !tableExists(t, db, "migrate_ok") {
		t.Fatal("已提交的 v2 建表丢失，回滚范围过大")
	}
	if tableExists(t, db, "migrate_broken") {
		t.Fatal("失败的 v3 建表未回滚，事务未生效")
	}

	// 修复 v3 后继续升级成功，说明回滚没有破坏后续迁移能力。
	list[2].SQL = "INSERT INTO migrate_ok(id) VALUES(3);"
	if err := migrate(db, path, list); err != nil {
		t.Fatalf("修复后重试迁移: %v", err)
	}
	if rows, max := countSchemaVersionRows(t, db); rows != 3 || max != 3 {
		t.Fatalf("修复后 schema_migrations = (%d 行, 版本 %d)，期望 (3 行, 版本 3)", rows, max)
	}
	var n int
	if err := db.QueryRow("SELECT count(*) FROM migrate_ok WHERE id=3").Scan(&n); err != nil {
		t.Fatalf("读取修复后迁移结果: %v", err)
	}
	if n != 1 {
		t.Fatalf("修复后迁移写入行数 = %d，期望 1", n)
	}
}

// TestMigrateRejectsInvalidMigrationList 验证内建迁移列表本身出错时拒绝执行，
// 避免跳过版本或执行空 SQL 造成静默损坏。
func TestMigrateRejectsInvalidMigrationList(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.db")
	db := openMigrationTestDB(t, dir)
	defer db.Close()

	cases := []struct {
		name string
		list []migrations.Migration
		want string
	}{
		{"empty_list", nil, "没有内建 schema 迁移"},
		{"not_start_at_one", []migrations.Migration{{Version: 2, Name: "002", SQL: "SELECT 1;"}}, "连续递增"},
		{"version_gap", []migrations.Migration{
			{Version: 1, Name: "001", SQL: migrations.Initial},
			{Version: 3, Name: "003", SQL: "SELECT 1;"},
		}, "连续递增"},
		{"blank_sql", []migrations.Migration{{Version: 1, Name: "001", SQL: "  "}}, "SQL 为空"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := migrate(db, path, tc.list)
			if err == nil {
				t.Fatalf("migrate(%s) 成功，期望错误", tc.name)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("错误信息 %q 缺少 %q", err.Error(), tc.want)
			}
		})
	}
}

// The real V8 -> V9 migration must leave the legacy activation and its
// acknowledgement intact. It must not create a replacement effective rule.
func TestMigrateAlarmSeverityPreservesV8Activation(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.db")
	db := openMigrationTestDB(t, dir)
	defer db.Close()
	if err := migrate(db, path, migrations.All[:8]); err != nil {
		t.Fatal(err)
	}
	for _, query := range []string{
		`INSERT INTO connections(id,name,protocol,options_json,created_ms,updated_ms) VALUES('c','Legacy','simulator','{}',1,1)`,
		`INSERT INTO points(id,connection_id,code,name,source_key,source_json,type,created_ms,updated_ms) VALUES('p','c','pv','PV','constant','{}','float64',1,1)`,
		`INSERT INTO alarm_rules(id,point_id,comparator,threshold,deadband,target,duration_ns,max_gap_ns,phase,active_sequence,event_sequence) VALUES('legacy','p','high',42,0,0,0,0,'active',1,2)`,
		`INSERT INTO alarm_events(rule_id,sequence,kind,occurred_ns) VALUES('legacy',1,'activated',100)`,
		`INSERT INTO alarm_events(rule_id,sequence,kind,occurred_ns,activation_sequence,actor) VALUES('legacy',2,'acknowledged',120,1,'operator')`,
	} {
		if _, err := db.Exec(query); err != nil {
			t.Fatal(err)
		}
	}
	if err := migrate(db, path, migrations.All); err != nil {
		t.Fatal(err)
	}
	var severity, phase, actor string
	var active, acknowledged int
	if err := db.QueryRow(`SELECT r.severity,r.phase,r.active_sequence,e.activation_sequence,e.actor
 FROM alarm_rules r JOIN alarm_events e ON r.id=e.rule_id AND e.sequence=2 WHERE r.id='legacy'`).Scan(&severity, &phase, &active, &acknowledged, &actor); err != nil {
		t.Fatal(err)
	}
	if severity != "warning" || phase != "active" || active != 1 || acknowledged != 1 || actor != "operator" {
		t.Fatalf("V8 alarm history changed: %s %s %d %d %s", severity, phase, active, acknowledged, actor)
	}
	if _, err := db.Exec("UPDATE alarm_rules SET severity='urgent' WHERE id='legacy'"); err == nil {
		t.Fatal("unsupported severity reached storage")
	}
}

func TestMigrateEndpointLinkKeepsLegacyMQTTAlarm(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.db")
	db := openMigrationTestDB(t, dir)
	defer db.Close()
	if err := migrate(db, path, migrations.All[:9]); err != nil {
		t.Fatal(err)
	}
	for _, statement := range []string{
		`INSERT INTO connections(id,name,protocol,options_json,created_ms,updated_ms) VALUES('c','Legacy','mqtt','{}',1,1)`,
		`INSERT INTO points(id,connection_id,code,name,source_key,source_json,type,created_ms,updated_ms) VALUES('p','c','pv','PV','legacy','{}','float64',1,1)`,
		`INSERT INTO alarm_rules(id,point_id,comparator,threshold,deadband,target,duration_ns,max_gap_ns,phase,active_sequence,event_sequence,mqtt_link,severity) VALUES('legacy','p','boolean',0,0,0,0,0,'active',1,2,1,'critical')`,
		`INSERT INTO alarm_events(rule_id,sequence,kind,occurred_ns) VALUES('legacy',1,'activated',100)`,
		`INSERT INTO alarm_events(rule_id,sequence,kind,occurred_ns,activation_sequence,actor) VALUES('legacy',2,'acknowledged',120,1,'operator')`,
	} {
		if _, err := db.Exec(statement); err != nil {
			t.Fatal(err)
		}
	}
	if err := migrate(db, path, migrations.All); err != nil {
		t.Fatal(err)
	}
	var protocol, level, phase, actor string
	if err := db.QueryRow(`SELECT r.endpoint_link,r.severity,r.phase,e.actor FROM alarm_rules r JOIN alarm_events e ON r.id=e.rule_id AND e.activation_sequence=r.active_sequence WHERE r.id='legacy' AND e.kind='acknowledged'`).Scan(&protocol, &level, &phase, &actor); err != nil {
		t.Fatal(err)
	}
	if protocol != "mqtt" || level != "critical" || phase != "active" || actor != "operator" {
		t.Fatalf("legacy alarm changed: %s/%s/%s/%s", protocol, level, phase, actor)
	}
}
