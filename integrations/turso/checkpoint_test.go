package turso

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"mini-scada/internal/historian"
)

const startStamp int64 = 1700000000000
const burst = 64
const committed = 24
const sent = 8

type orderedSink struct{ next int }

func (s *orderedSink) Write(_ context.Context, rows []historian.Record) error {
	for _, r := range rows {
		if r.ID != int64(s.next+1) || r.Sample.PointID != point || r.Sample.TimeMS != startStamp+int64(s.next) || r.Sample.Value != float64(s.next%burst) || r.Sample.Quality != "good" {
			return fmt.Errorf("outbox mismatch at %d", s.next)
		}
		s.next++
	}
	return nil
}

// The child may write only a freshly reserved fixture in its private cwd.
// It exits after a committed backlog without running DB.Close or any defers.
func TestCheckpointChild(t *testing.T) {
	kib := os.Getenv("SCADA_MVCC_TEST_CHILD")
	if kib == "" {
		t.Skip("invoked by TestCheckpointRecovery")
	}
	open, err := MVCCOpener(kib)
	require(t, err)
	require(t, os.Mkdir("fixture", 0700))
	db, err := open("fixture")
	require(t, err)
	fixture(t, db)
	q := openQueue(t, db)
	sampler := historian.Sampler{Queue: q}
	ctx := context.Background()
	delivered := &orderedSink{}
	for i := 0; i < committed; i++ {
		got, err := sampler.AcceptBatch(ctx, requests(burst, startStamp+int64(i*burst)))
		require(t, err)
		if len(got) != burst {
			t.Fatal("incomplete accept")
		}
		for _, v := range got {
			if !v.Accepted || v.Err != nil {
				t.Fatal("rejected sample")
			}
		}
		if i < sent {
			n, err := q.Flush(ctx, delivered, burst)
			require(t, err)
			if n != burst {
				t.Fatal(n)
			}
		}
	}
	if delivered.next != sent*burst {
		t.Fatal("incorrect acknowledged prefix")
	}
	if n, err := q.Flush(ctx, &receiver{fail: true}, burst); n != 0 || !errors.Is(err, historian.ErrSinkWrite) {
		t.Fatal("failed sink discarded a batch")
	}
	counts(t, db, (committed-sent)*burst)
	os.Exit(23)
}

func TestCheckpointRecovery(t *testing.T) {
	for _, bad := range []string{"-1", "0", "8", "16", "32;", "4096", "64k", " 32"} {
		if _, err := MVCCOpener(bad); err == nil {
			t.Fatalf("accepted %q", bad)
		}
	}
	exe, err := os.Executable()
	require(t, err)
	for _, kib := range []string{"32", "64", "128"} {
		t.Run(kib, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
			defer cancel()
			work := t.TempDir()
			child := exec.CommandContext(ctx, exe, "-test.run=^TestCheckpointChild$", "-test.timeout=35s")
			child.Dir = work
			child.Env = append(os.Environ(), "SCADA_MVCC_TEST_CHILD="+kib)
			out, err := child.CombinedOutput()
			var exit *exec.ExitError
			if !errors.As(err, &exit) || exit.ExitCode() != 23 {
				t.Fatalf("child: %v %s", err, out)
			}
			dir := filepath.Join(work, "fixture")
			open, err := MVCCOpener(kib)
			require(t, err)
			db, err := open(dir)
			require(t, err)
			defer db.Close()
			size, err := strconv.Atoi(kib)
			require(t, err)
			require(t, expectPragma(db, "mvcc_checkpoint_threshold", strconv.Itoa(size*1024)))
			counts(t, db, (committed-sent)*burst)
			db.SetMaxIdleConns(0)
			db.SetMaxIdleConns(1)
			require(t, expectPragma(db, "mvcc_checkpoint_threshold", strconv.Itoa(size*1024)))
			require(t, expectPragma(db, "synchronous", "2"))
			require(t, expectPragma(db, "foreign_keys", "1"))
			require(t, expectPragma(db, "integrity_check", "ok"))
			image := filepath.Join(work, "checkpoint.db")
			require(t, Snapshot(ctx, db, image))
			recovered, err := sql.Open("sqlite", image+"?mode=ro")
			require(t, err)
			defer recovered.Close()
			counts(t, recovered, (committed-sent)*burst)
			var low, high int64
			require(t, recovered.QueryRow("SELECT min(id),max(id) FROM history_outbox").Scan(&low, &high))
			if low != sent*burst+1 || high != committed*burst {
				t.Fatalf("snapshot ID range: %d..%d", low, high)
			}
			sink := &orderedSink{next: sent * burst}
			q := openQueue(t, db)
			for sink.next < committed*burst {
				n, err := q.Flush(ctx, sink, burst)
				require(t, err)
				if n != burst {
					t.Fatalf("replay: %d", n)
				}
			}
			if sink.next != committed*burst {
				t.Fatal("unexpected replay length")
			}
			counts(t, db, 0)
			require(t, db.Close())
			fallback, err := OpenMVCC(dir)
			require(t, err)
			defer fallback.Close()
			require(t, expectPragma(fallback, "mvcc_checkpoint_threshold", "4120000"))
			require(t, expectPragma(fallback, "integrity_check", "ok"))
			counts(t, fallback, 0)
			t.Logf("KiB=%s committed=%d previously confirmed=%d replayed=%d missing=0 duplicates=0", kib, committed*burst, sent*burst, (committed-sent)*burst)
		})
	}
}
