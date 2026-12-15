package storage

import (
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"mini-scada/migrations"
)

// CheckEngineDirectory refuses to create an empty, different database next to
// a configured one. The caller holds the service data-directory lock.
func CheckEngineDirectory(dir, chosen string) error {
	switch chosen {
	case "config.db", "turso.db", "turso-mvcc.db":
	default:
		return errors.New("unsupported local database filename")
	}
	for _, other := range []string{"config.db", "turso.db", "turso-mvcc.db"} {
		if other == chosen {
			continue
		}
		for _, suffix := range []string{"", "-wal", "-shm", "-log", "-journal"} {
			_, err := os.Lstat(filepath.Join(dir, other+suffix))
			if err == nil {
				return fmt.Errorf("data directory belongs to another database (%s); use a separate directory", other)
			}
			if !errors.Is(err, os.ErrNotExist) {
				return err
			}
		}
	}
	return nil
}

// ApplyMigrations is the one schema path for the standard SQLite server and
// optional drivers. The supplied database is configured and owned by the caller.
func ApplyMigrations(db *sql.DB, path string) error {
	return migrate(db, path, migrations.All)
}
