package turso

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"mini-scada/internal/backup"
)

// ImportBackup restores a trusted, current-schema Mini SCADA archive only
// into a new private subdirectory. Never take a live SQLite database as input.
func ImportBackup(ctx context.Context, archive, parent string, stopped bool) (string, error) {
	if !stopped || archive == "" || parent == "" {
		return "", errors.New("require archive, existing private parent and confirmation that the services are stopped")
	}
	root, err := filepath.Abs(parent)
	if err != nil {
		return "", err
	}
	if strings.ContainsAny(root, "?\x00") {
		return "", errors.New("unsupported path")
	}
	dir, err := os.MkdirTemp(root, "mini-scada-import-")
	if err != nil {
		return "", err
	}
	success := false
	defer func() {
		if !success {
			_ = os.RemoveAll(dir)
		}
	}()
	dest := filepath.Join(dir, "data")
	manifest, err := backup.Restore(ctx, archive, dest, stopped)
	if err != nil {
		return "", err
	}
	if manifest.HasIoTDBSnapshot {
		return "", errors.New("import handles local configuration and assets only; IoTDB snapshots require a separate restore")
	}
	src := filepath.Join(dest, "config.db")
	if err := verifySnapshot(ctx, src); err != nil {
		return "", err
	}
	// WAL only. Direct conversion of existing SQLite tables to MVCC in the
	// pinned engine can leave AUTOINCREMENT without a backing sequence.
	// Copy only the self-contained archive entry; the SQLite original remains
	// available for a bidirectional comparison until verification completes.
	path := filepath.Join(dest, "turso.db")
	if err := copyExclusive(src, path); err != nil {
		return "", err
	}
	original := filepath.Join(dir, "original.db")
	if err := os.Rename(src, original); err != nil {
		return "", err
	}
	// SQLite's read-only inspection can leave -shm and a zero-sized WAL. These
	// private files belong to the source, not the newly converted database.
	for _, suffix := range []string{"-wal", "-shm"} {
		if err := os.Rename(src+suffix, original+suffix); err != nil && !errors.Is(err, os.ErrNotExist) {
			return "", err
		}
	}
	const journal = "wal"
	converted, err := connect(path)
	if err != nil {
		return "", err
	}
	var got string
	err = converted.QueryRowContext(ctx, "PRAGMA journal_mode="+journal).Scan(&got)
	if closeErr := converted.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return "", err
	}
	if !strings.EqualFold(got, journal) {
		return "", errors.New("journal conversion failed")
	}
	db, err := OpenWAL(dest)
	if err != nil {
		return "", err
	}
	image := filepath.Join(dir, "export.db")
	err = Snapshot(ctx, db, image)
	if closeErr := db.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return "", err
	}
	if err = equalData(ctx, original, image); err != nil {
		return "", err
	}
	for _, file := range []string{original, image} {
		for _, suffix := range []string{"", "-wal", "-shm"} {
			if err := os.Remove(file + suffix); err != nil && !errors.Is(err, os.ErrNotExist) {
				return "", err
			}
		}
	}
	success = true
	return dest, nil
}

// Compare every application table, including the AUTOINCREMENT high-water mark. Identifiers
// are quoted and no SQL from the archive is executed as a statement.
func equalData(ctx context.Context, src, dst string) error {
	uri := func(path string) string {
		s := filepath.ToSlash(path)
		if !strings.HasPrefix(s, "/") {
			s = "/" + s
		}
		u := url.URL{Scheme: "file", Path: s, RawQuery: "mode=ro"}
		return u.String()
	}
	db, err := sql.Open("sqlite", uri(src))
	if err != nil {
		return err
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	conn, err := db.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	if _, err := conn.ExecContext(ctx, "ATTACH DATABASE ? AS restored", uri(dst)); err != nil {
		return err
	}
	rows, err := conn.QueryContext(ctx, "SELECT name FROM main.sqlite_master WHERE type='table' UNION SELECT name FROM restored.sqlite_master WHERE type='table'")
	if err != nil {
		return err
	}
	var tables []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			rows.Close()
			return err
		}
		if name != "__turso_internal_seq___turso_internal_autoincrement_history_outbox" && name != "__turso_internal_mvcc_meta" {
			tables = append(tables, name)
		}
	}
	if err := rows.Close(); err != nil {
		return err
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if len(tables) == 0 {
		return errors.New("no tables found")
	}
	for _, name := range tables {
		key := "\"" + strings.ReplaceAll(name, "\"", "\"\"") + "\""
		a, b := "main."+key, "restored."+key
		query := "SELECT (SELECT count(*) FROM " + a + ")=(SELECT count(*) FROM " + b + ") AND " +
			"NOT EXISTS (SELECT * FROM " + a + " EXCEPT SELECT * FROM " + b + ") AND " +
			"NOT EXISTS (SELECT * FROM " + b + " EXCEPT SELECT * FROM " + a + ")"
		var same bool
		if err := conn.QueryRowContext(ctx, query).Scan(&same); err != nil {
			return err
		}
		if !same {
			return fmt.Errorf("round-trip mismatch in %q", name)
		}
	}
	return nil
}
