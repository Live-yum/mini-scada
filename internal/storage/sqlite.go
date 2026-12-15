// Package storage 负责服务端的 SQLite 持久化边界：按服务端沿用至今的连接参数打开数据库，
// 并把 schema 升级到当前程序内建的最新版本。仓储与事务辅助代码可以在此之上继续构建，
// 不需要改动 schema 或错误语义。
package storage

import (
	"database/sql"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"mini-scada/migrations"

	_ "modernc.org/sqlite"
)

// schemaVersion 是初始 schema（001_init.sql）的版本号。
// 存量数据库停留在该版本时重复打开必须幂等，不得重复执行迁移。
const schemaVersion = migrations.InitialVersion

// Open 打开 dir 下的 SQLite 数据库，并把 schema 升级到内建迁移的最新版本。
//
// 连接设置保持服务端沿用至今的行为：DSN 启用外键、5 秒 busy timeout 与 WAL 日志，
// 连接池上限为 1（SQLite 只允许单写者）。迁移在事务中执行并把版本写入
// schema_migrations，因此重复打开已初始化的数据库是幂等操作；数据库版本高于当前
// 程序、schema_migrations 记录缺失或迁移执行失败时会关闭连接并返回错误，由调用方
// 决定如何提示现场备份与处理。
//
// Open 假定 dir 已存在；数据目录的创建与进程锁仍由调用方负责。
func Open(dir string) (*sql.DB, error) {
	if err := CheckEngineDirectory(dir, "config.db"); err != nil {
		return nil, err
	}
	path := filepath.Join(dir, "config.db")
	db, err := sql.Open("sqlite", path+"?_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)")
	if err != nil {
		return nil, fmt.Errorf("open sqlite database %s: %w", path, err)
	}
	db.SetMaxOpenConns(1)
	if err = ApplyMigrations(db, path); err != nil {
		_ = db.Close()
		return nil, err
	}
	return db, nil
}

// migrate 把 path 指向的数据库按 list 的顺序升级到最新版本。
//
// 处理规则：
//   - schema_migrations 表不存在：视为新库，按版本顺序逐条执行迁移（首条即初始
//     schema），执行成功后记录对应版本；
//   - 表已存在：读取已应用的最高版本 current；
//   - schema_migrations 为 0 行：库状态未知或损坏，fail-closed 拒绝启动，不自动重跑
//     初始迁移，避免覆盖现场数据；
//   - current 小于最新版本：按版本升序逐条事务执行缺失迁移，任一失败只回滚该条，
//     已成功的版本保持记录，错误信息注明回滚到的版本；
//   - current 大于最新版本：数据库由更新版本的程序创建，拒绝启动并提示备份与回退；
//   - current 等于最新版本：幂等返回。
//
// 错误信息统一带数据库路径与相关版本号，备份提示同样给出数据库文件路径。
func migrate(db *sql.DB, path string, list []migrations.Migration) error {
	if err := validateMigrations(path, list); err != nil {
		return err
	}

	var hasTable int
	if err := db.QueryRow("SELECT count(*) FROM sqlite_master WHERE type='table' AND name='schema_migrations'").Scan(&hasTable); err != nil {
		return fmt.Errorf("检查数据库 %s 的 schema_migrations 表失败：%w", path, err)
	}

	current := 0
	if hasTable != 0 {
		var rows int
		if err := db.QueryRow("SELECT count(*), COALESCE(MAX(version),0) FROM schema_migrations").Scan(&rows, &current); err != nil {
			return fmt.Errorf("读取数据库 %s 的 schema 版本失败：%w", path, err)
		}
		if rows == 0 {
			business, err := countBusinessTables(db)
			if err != nil {
				return fmt.Errorf("数据库 %s 的 schema_migrations 为 0 行且无法统计业务表（可能已损坏）：%w", path, err)
			}
			return fmt.Errorf("数据库 %s 的 schema_migrations 表存在但没有版本记录（业务表 %d 张），库状态未知，拒绝启动：请先备份该文件，再由人工确认或回退到旧版本程序处理", path, business)
		}
		latest := list[len(list)-1].Version
		if current > latest {
			return fmt.Errorf("数据库 %s 的 schema 版本 %d 高于当前程序支持的最高版本 %d，拒绝启动：请先备份数据库文件，再回退到与数据库版本匹配的程序，或使用更新版本的程序升级", path, current, latest)
		}
		if current == latest {
			return nil
		}
	}

	for _, m := range list {
		if m.Version <= current {
			continue
		}
		if err := applyMigration(db, path, current, m); err != nil {
			return err
		}
		current = m.Version
	}
	return nil
}

// applyMigration 在单个事务内执行一条迁移并记录版本。
// 任何一步失败都回滚整个事务，数据库停在 fromVersion，错误信息注明该版本。
func applyMigration(db *sql.DB, path string, fromVersion int, m migrations.Migration) error {
	tx, err := db.Begin()
	if err != nil {
		return fmt.Errorf("数据库 %s 开始迁移 v%d（%s）事务失败（当前版本 %d）：%w", path, m.Version, m.Name, fromVersion, err)
	}
	defer func() { _ = tx.Rollback() }()

	if _, err = tx.Exec(strings.TrimPrefix(m.SQL, "\ufeff")); err != nil {
		return fmt.Errorf("数据库 %s 执行迁移 v%d（%s）失败，已回滚到版本 %d：%w", path, m.Version, m.Name, fromVersion, err)
	}
	if _, err = tx.Exec("INSERT INTO schema_migrations(version,applied_ms) VALUES(?,?)", m.Version, time.Now().UTC().UnixMilli()); err != nil {
		return fmt.Errorf("数据库 %s 记录迁移 v%d（%s）版本失败，已回滚到版本 %d：%w", path, m.Version, m.Name, fromVersion, err)
	}
	if err = tx.Commit(); err != nil {
		return fmt.Errorf("数据库 %s 提交迁移 v%d（%s）失败，已回滚到版本 %d：%w", path, m.Version, m.Name, fromVersion, err)
	}
	return nil
}

// validateMigrations 校验内建迁移列表本身是否可用：非空、版本从 1 开始严格连续递增、
// 名称与 SQL 非空。列表错误说明程序构建有问题，直接拒绝启动，避免静默跳过中间版本。
func validateMigrations(path string, list []migrations.Migration) error {
	if len(list) == 0 {
		return fmt.Errorf("数据库 %s 没有内建 schema 迁移：拒绝启动", path)
	}
	prev := 0
	for _, m := range list {
		if m.Version != prev+1 {
			return fmt.Errorf("数据库 %s 的 schema 迁移列表版本号必须从 1 开始连续递增（v%d 之前是 v%d）", path, m.Version, prev)
		}
		if m.Name == "" {
			return fmt.Errorf("数据库 %s 的 schema 迁移 v%d 缺少名称", path, m.Version)
		}
		if strings.TrimSpace(m.SQL) == "" {
			return fmt.Errorf("数据库 %s 的 schema 迁移 v%d（%s）SQL 为空", path, m.Version, m.Name)
		}
		prev = m.Version
	}
	return nil
}

// countBusinessTables 统计除 schema_migrations 与 SQLite 内部表以外的业务表数量，
// 用于判断 schema_migrations 为 0 行时数据库是否已承载业务数据。
func countBusinessTables(db *sql.DB) (int, error) {
	var n int
	err := db.QueryRow("SELECT count(*) FROM sqlite_master WHERE type='table' AND name NOT LIKE 'sqlite_%' AND name<>'schema_migrations'").Scan(&n)
	return n, err
}
