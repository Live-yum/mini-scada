// Package turso adds opt-in embedded engines. It never starts a sync client
// or reuses the SQLite server's live configuration file.
package turso

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"mini-scada/internal/storage"
	"mini-scada/migrations"
	native "turso.tech/database/tursogo"
)

// Apply connection-local settings on every physical open, not once on the
// initial database/sql lease. The engine's connector sets the busy handler.
type configured struct {
	driver.Connector
	checkpointBytes int
}

func (c configured) Connect(ctx context.Context) (driver.Conn, error) {
	conn, err := c.Connector.Connect(ctx)
	if err != nil {
		return nil, err
	}
	exec, ok := conn.(driver.ExecerContext)
	if !ok {
		conn.Close()
		return nil, errors.New("turso connection has no context executor")
	}
	for _, stmt := range []string{"PRAGMA foreign_keys=ON", "PRAGMA synchronous=FULL"} {
		if _, err := exec.ExecContext(ctx, stmt, nil); err != nil {
			conn.Close()
			return nil, err
		}
	}
	if c.checkpointBytes != 0 {
		if _, err := exec.ExecContext(ctx, "PRAGMA mvcc_checkpoint_threshold="+strconv.Itoa(c.checkpointBytes), nil); err != nil {
			conn.Close()
			return nil, err
		}
	}
	return conn, nil
}

func connect(path string) (*sql.DB, error) { return connectWithCheckpoint(path, 0) }
func connectWithCheckpoint(path string, checkpointBytes int) (*sql.DB, error) {
	if strings.ContainsAny(path, "?\x00") {
		return nil, errors.New("local database path must not contain DSN options")
	}
	conn, err := native.NewConnector(path, native.WithBusyTimeout(5000))
	if err != nil {
		return nil, err
	}
	db := sql.OpenDB(configured{Connector: conn, checkpointBytes: checkpointBytes})
	// Preserve Mini SCADA's single-connection transaction semantics. The
	// concurrent-write experiment owns a separate, disposable database.
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	return db, nil
}

func OpenWAL(dir string) (*sql.DB, error)  { return open(dir, "turso.db", "wal", 0) }
func OpenMVCC(dir string) (*sql.DB, error) { return open(dir, "turso-mvcc.db", "mvcc", 0) }

// MVCCOpener accepts only measured, bounded checkpoint sizes. Empty keeps
// the driver's default. The pinned engine compares byte offsets, not pages.
// Never allow disabling checkpoints or trading off synchronous durability.
func MVCCOpener(kib string) (func(string) (*sql.DB, error), error) {
	if kib == "" {
		return OpenMVCC, nil
	}
	switch kib {
	case "32", "64", "128":
	default:
		return nil, errors.New("MINISCADA_TURSO_MVCC_CHECKPOINT_KIB must be empty, 32, 64 or 128")
	}
	n, _ := strconv.Atoi(kib)
	return func(dir string) (*sql.DB, error) { return open(dir, "turso-mvcc.db", "mvcc", n*1024) }, nil
}

func open(dir, file, mode string, checkpointBytes int) (*sql.DB, error) {
	if err := storage.CheckEngineDirectory(dir, file); err != nil {
		return nil, err
	}
	path, err := filepath.Abs(filepath.Join(dir, file))
	if err != nil {
		return nil, err
	}
	info, err := os.Lstat(path)
	fresh := errors.Is(err, os.ErrNotExist)
	if !fresh && err != nil {
		return nil, err
	}
	if !fresh && !info.Mode().IsRegular() {
		return nil, errors.New("expected a regular local database file")
	}
	// Never adopt an orphan log as a new database.
	for _, suffix := range []string{"-log", "-wal", "-shm", "-journal"} {
		other, err := os.Lstat(path + suffix)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if fresh || !other.Mode().IsRegular() {
			return nil, errors.New("invalid or orphaned database sidecar")
		}
	}
	initial := checkpointBytes
	if fresh {
		initial = 0
	} // WAL migrations must precede MVCC-specific settings.
	db, err := connectWithCheckpoint(path, initial)
	if err != nil {
		return nil, err
	}
	ok := false
	defer func() {
		if !ok {
			_ = db.Close()
		}
	}()
	if !fresh {
		if err := expectPragma(db, "journal_mode", mode); err != nil {
			return nil, err
		}
	}
	// Migration 001 selects WAL. Only switch a freshly migrated database;
	// never change the journal of an existing or mismatched data directory.
	if err := storage.ApplyMigrations(db, path); err != nil {
		return nil, err
	}
	if fresh && mode == "mvcc" {
		if _, err := db.Exec("PRAGMA journal_mode=mvcc"); err != nil {
			return nil, err
		}
		// The connection that changed journal mode must not serve writes.
		// With the pinned engine a same-connection write could disappear on
		// first close. Reopen, then verify the schema before admitting traffic.
		if err := db.Close(); err != nil {
			return nil, err
		}
		reopened, err := connectWithCheckpoint(path, checkpointBytes)
		if err != nil {
			return nil, err
		}
		db = reopened
		var applied, latest int
		if err = db.QueryRow("SELECT count(*),max(version) FROM schema_migrations").Scan(&applied, &latest); err != nil {
			return nil, err
		}
		if applied != len(migrations.All) || latest != migrations.All[len(migrations.All)-1].Version {
			return nil, errors.New("incomplete schema after MVCC transition")
		}
	}
	if mode == "mvcc" {
		if checkpointBytes != 0 {
			if err := expectPragma(db, "mvcc_checkpoint_threshold", strconv.Itoa(checkpointBytes)); err != nil {
				return nil, err
			}
		}
		var backing int
		err := db.QueryRow("SELECT count(*) FROM sqlite_master WHERE type='table' AND name='__turso_internal_seq___turso_internal_autoincrement_history_outbox'").Scan(&backing)
		if err != nil {
			return nil, err
		}
		if backing != 1 {
			return nil, errors.New("missing MVCC outbox sequence; do not convert existing SQLite databases in place")
		}
	}
	for _, setting := range [][2]string{{"foreign_keys", "1"}, {"busy_timeout", "5000"}, {"synchronous", "2"}, {"journal_mode", mode}} {
		if err := expectPragma(db, setting[0], setting[1]); err != nil {
			return nil, err
		}
	}
	ok = true
	return db, nil
}
func expectPragma(db *sql.DB, name, want string) error {
	var value string
	if err := db.QueryRow("PRAGMA " + name).Scan(&value); err != nil {
		return err
	}
	if !strings.EqualFold(value, want) {
		return fmt.Errorf("unsafe %s: expected %s, got %s", name, want, value)
	}
	return nil
}

// Snapshot operates on an application-generated private temporary path.
// The native driver requires a literal destination, not VACUUM INTO ?.
// Never run journal conversion on the live database, even during backups.
func Snapshot(ctx context.Context, db *sql.DB, dst string) error {
	if !filepath.IsAbs(dst) || strings.ContainsAny(dst, "?\x00") {
		return errors.New("invalid private snapshot path")
	}
	if _, err := os.Lstat(dst); !errors.Is(err, os.ErrNotExist) {
		return errors.New("snapshot destination not empty")
	}
	// Turso 0.8.4 interprets doubled quotes as part of the filename in
	// VACUUM INTO. Use only a private generated literal, never dst or a DSN.
	temp, err := os.MkdirTemp("", "scada-local-snapshot-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(temp)
	staged := filepath.Join(temp, "image.db")
	if !filepath.IsAbs(staged) || strings.ContainsAny(staged, "?'\x00") {
		return errors.New("unsupported snapshot temporary directory")
	}
	literal := "'" + staged + "'"
	if _, err := db.ExecContext(ctx, "VACUUM INTO "+literal); err != nil {
		return fmt.Errorf("turso snapshot: %w", err)
	}
	// MVCC snapshots can contain a Turso-specific header. Normalize only
	// the disposable copy, then close Turso before opening SQLite read-only.
	if stat, err := os.Lstat(staged); err != nil || !stat.Mode().IsRegular() || stat.Size() == 0 {
		return errors.New("snapshot was not materialized")
	}
	copyDB, err := connect(staged)
	if err != nil {
		return err
	}
	var journal string
	err = copyDB.QueryRowContext(ctx, "PRAGMA journal_mode=wal").Scan(&journal)
	if closeErr := copyDB.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	if !strings.EqualFold(journal, "wal") {
		return errors.New("snapshot WAL conversion not confirmed")
	}
	if err := verifySnapshot(ctx, staged); err != nil {
		return err
	}
	for _, suffix := range []string{"-wal", "-log"} {
		info, err := os.Stat(staged + suffix)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil || info.Size() != 0 {
			return errors.New("snapshot still needs a journal")
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return copyExclusive(staged, dst)
}
func copyExclusive(staged, dst string) error {
	in, err := os.Open(staged)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	if err == nil {
		err = out.Sync()
	}
	if closeErr := out.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		_ = os.Remove(dst)
	}
	return err
}

func verifySnapshot(ctx context.Context, path string) error {
	p := filepath.ToSlash(path)
	if !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	u := url.URL{Scheme: "file", Path: p, RawQuery: "mode=ro"}
	check, err := sql.Open("sqlite", u.String())
	if err != nil {
		return err
	}
	defer check.Close()
	check.SetMaxOpenConns(1)
	var result string
	if err = check.QueryRowContext(ctx, "PRAGMA integrity_check").Scan(&result); err != nil {
		return err
	}
	if result != "ok" {
		return errors.New("SQLite snapshot integrity check failed")
	}
	var count, version int
	if err = check.QueryRowContext(ctx, "SELECT count(*),max(version) FROM schema_migrations").Scan(&count, &version); err != nil {
		return err
	}
	if count != len(migrations.All) || version != migrations.All[len(migrations.All)-1].Version {
		return errors.New("incomplete SQLite snapshot schema")
	}
	rows, err := check.QueryContext(ctx, "PRAGMA foreign_key_check")
	if err != nil {
		return err
	}
	defer rows.Close()
	if rows.Next() {
		return errors.New("SQLite snapshot foreign key check failed")
	}
	return rows.Err()
}
