package transport

import (
	"context"
	"errors"
	"testing"
	"time"

	"mini-scada/internal/historian"
)

// Insert two late, conflicting history rows while the simulator is stopped.
// These exercise replay, not the live observation/ordering policy. Never feed
// them back into the live cache or the alarm dispatcher.
func queueContractCollision(t *testing.T, ctx context.Context, q historian.Queue, point string, first int) int64 {
	t.Helper()
	var stamp int64
	var current int
	if err := q.DB.QueryRowContext(ctx, "SELECT count(*),min(time_ms)-1 FROM history_outbox WHERE point_id=?", point).Scan(&current, &stamp); err != nil || current != first || stamp <= 0 || first+2 >= 500 {
		t.Fatalf("unstable collision prefix: rows=%d want=%d stamp=%d err=%v", current, first, stamp, err)
	}
	received := time.Now().UTC().UnixMilli()
	for i, value := range []float64{13, 14} {
		sample := historian.Sample{PointID: point, Type: "float64", TimeMS: stamp, SourceMS: stamp, SourceKind: 1, ReceivedMS: received + int64(i), Quality: "good", Value: value}
		if err := q.Enqueue(ctx, sample); err != nil {
			t.Fatal(err)
		}
	}
	return stamp
}

// Read the counters and actual table in one statement; the collector may
// already be appending rows newer than through.
func contractAccounting(t *testing.T, ctx context.Context, q historian.Queue, through int64) (int, int64) {
	t.Helper()
	var rows, recorded, bytes, size, prefixBytes int64
	var prefix int
	const accounting = `SELECT count(*),coalesce(sum(bytes),0),
 coalesce(sum(case when id<=? then 1 else 0 end),0),
 coalesce(sum(case when id<=? then bytes else 0 end),0),
 (select value from history_stats where key='queue_rows'),
 (select value from history_stats where key='queue_bytes')
 FROM history_outbox`
	if err := q.DB.QueryRowContext(ctx, accounting, through, through).Scan(&rows, &bytes, &prefix, &prefixBytes, &recorded, &size); err != nil || rows != recorded || bytes != size {
		t.Fatalf("actual outbox %d/%d, recorded %d/%d: %v", rows, bytes, recorded, size, err)
	}
	return prefix, prefixBytes
}

// Let one remote write succeed while SQLite rejects the matching deletion.
// The replay after rollback will include that batch plus the newer same-ms row.
func rejectContractAck(t *testing.T, ctx context.Context, q historian.Queue, store *historian.IoTDB, point string, stamp, waterline int64, original []int64) {
	t.Helper()
	rows, size := contractAccounting(t, ctx, q, waterline)
	if rows < len(original)+3 || size <= 0 {
		t.Fatalf("short replay window: %d/%d", rows, size)
	}
	if _, err := q.DB.ExecContext(ctx, "CREATE TRIGGER fail_contract_ack BEFORE DELETE ON history_outbox BEGIN SELECT RAISE(ABORT,'synthetic ack failure'); END"); err != nil {
		t.Fatal(err)
	}
	writes := 0
	n, err := q.Flush(ctx, contractHistorySink(func(ctx context.Context, batch []historian.Record) error {
		if len(batch) != len(original)+1 {
			t.Fatalf("first batch size %d", len(batch))
		}
		for i, id := range original {
			if batch[i].ID != id {
				t.Fatalf("prefix moved at %d", i)
			}
		}
		last := batch[len(original)].Sample
		if last.PointID != point || last.TimeMS != stamp || last.Value != float64(13) {
			t.Fatalf("first same-ms row differs")
		}
		if store != nil {
			if err := store.Write(ctx, batch); err != nil {
				return err
			}
		}
		writes++
		return nil
	}), len(original)+1)
	if n != 0 || !errors.Is(err, historian.ErrQueueAck) || writes != 1 {
		t.Fatalf("ack fault n=%d writes=%d err=%v", n, writes, err)
	}
	if _, err := q.DB.ExecContext(ctx, "DROP TRIGGER fail_contract_ack"); err != nil {
		t.Fatal(err)
	}
	if after, b := contractAccounting(t, ctx, q, waterline); after != rows || b != size {
		t.Fatalf("ack failure consumed prefix %d/%d -> %d/%d", rows, size, after, b)
	}
	if store != nil {
		got, truncated, err := store.Query(ctx, point, "float64", stamp, stamp+1, 2)
		if err != nil || truncated || len(got) != 1 || got[0].TimeMS != stamp || got[0].Quality != "good" || got[0].Value != float64(13) {
			t.Fatalf("first durable write not visible: rows=%d truncated=%v err=%v", len(got), truncated, err)
		}
	}
	t.Logf("ack rejected after one accepted sink batch; retained prefix rows=%d bytes=%d", rows, size)
}
