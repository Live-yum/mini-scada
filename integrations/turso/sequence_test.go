package turso

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"mini-scada/internal/backup"
	"mini-scada/internal/historian"
	"mini-scada/internal/storage"
)

// An empty outbox after flushing must not imply that the next ID is 1.
// Preserve the AUTOINCREMENT watermark in both directions, after reopen.
func TestSequenceAfterTransfer(t *testing.T) {
	ctx := context.Background()
	for _, eng := range engines {
		t.Run(eng.name, func(t *testing.T) {
			dir := t.TempDir()
			db, err := eng.open(dir)
			require(t, err)
			defer db.Close()
			fixture(t, db)
			q := openQueue(t, db)
			sampler := historian.Sampler{Queue: q}
			_, err = sampler.AcceptBatch(ctx, requests(16, 1700000000000))
			require(t, err)
			n, err := q.Flush(ctx, &receiver{}, 16)
			require(t, err)
			if n != 16 {
				t.Fatal(n)
			}
			counts(t, db, 0)
			dest := t.TempDir()
			target := storage.Open
			if eng.name == "sqlite" {
				require(t, db.Close())
				archive := filepath.Join(t.TempDir(), "fixture.zip")
				require(t, backup.Create(ctx, backup.Options{Database: filepath.Join(dir, "config.db"), Output: archive, ConfirmStopped: true}))
				parent := dest
				if _, err := ImportBackup(ctx, archive, parent, false); err == nil {
					t.Fatal("missing stop confirmation")
				}
				dest, err = ImportBackup(ctx, archive, parent, true)
				require(t, err)
				if _, err := os.Lstat(filepath.Join(dest, "config.db")); !os.IsNotExist(err) {
					t.Fatal("mixed engines")
				}
				target = OpenWAL
			} else {
				require(t, Snapshot(ctx, db, filepath.Join(dest, "config.db")))
				require(t, db.Close())
			}
			next, err := target(dest)
			require(t, err)
			defer next.Close()
			require(t, openQueue(t, next).Enqueue(ctx, requests(1, 1700000001000)[0].Sample))
			var id int
			require(t, next.QueryRow("SELECT id FROM history_outbox").Scan(&id))
			if id != 17 {
				t.Fatalf("wrong sequence: %d", id)
			}
			counts(t, next, 1)
		})
	}
}
