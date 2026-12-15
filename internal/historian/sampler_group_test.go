package historian

import (
	"context"
	"errors"
	"fmt"
	"testing"
)

const groupPointID = "0123456789abcdef0123456789abcdef"

func groupSamples(n int) []SampleRequest {
	requests := make([]SampleRequest, n)
	for i := range requests {
		requests[i] = requestSample(groupPointID, "good", int64(i+1)*1000)
		requests[i].Sample.Value = float64(i)
	}
	return requests
}

// The error occurs in the second statement, after the first succeeded.
// Neither the persistent counters nor the interval-policy cursor may advance.
func TestGroupInsertRollbackAndRetry(t *testing.T) {
	for _, action := range []string{"ABORT,'reject'", "IGNORE"} {
		t.Run(action, func(t *testing.T) {
			ctx := context.Background()
			db, q := openBatchQueue(t)
			if _, err := db.Exec("UPDATE points SET id=? WHERE id=?", groupPointID, batchTestPointID); err != nil {
				t.Fatal(err)
			}
			requireOK := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			requireOK(q.Reconcile(ctx))
			s := Sampler{Queue: q}
			rows := groupSamples(2*insertGroup + 3)
			_, err := db.Exec(fmt.Sprintf("CREATE TRIGGER reject_partial BEFORE INSERT ON history_outbox WHEN NEW.time_ms=%d BEGIN SELECT RAISE(%s); END", (insertGroup+3)*1000, action))
			requireOK(err)
			if got, err := s.AcceptBatch(ctx, rows); err == nil || got != nil {
				t.Fatal("partial batch escaped")
			}
			var n, count, size int
			requireOK(db.QueryRow("SELECT count(*),(SELECT value FROM history_stats WHERE key='queue_rows'),(SELECT value FROM history_stats WHERE key='queue_bytes') FROM history_outbox").Scan(&n, &count, &size))
			if n != 0 || count != 0 || size != 0 || len(s.last) != 0 {
				t.Fatalf("partial state %d/%d/%d", n, count, size)
			}
			_, err = db.Exec("DROP TRIGGER reject_partial")
			requireOK(err)
			got, err := s.AcceptBatch(ctx, rows)
			requireOK(err)
			if len(got) != len(rows) {
				t.Fatal("wrong retry count")
			}
			for i, r := range got {
				if !r.Accepted || r.Err != nil {
					t.Fatalf("retry %d: %+v", i, r)
				}
			}
		})
	}
}

func TestGroupInsertCapacityAndFIFO(t *testing.T) {
	for _, n := range []int{1, insertGroup - 1, insertGroup, insertGroup + 1, 2 * insertGroup, 999, 1000} {
		t.Run(fmt.Sprint(n), func(t *testing.T) {
			db, q := openBatchQueue(t)
			if _, err := db.Exec("UPDATE points SET id=? WHERE id=?", groupPointID, batchTestPointID); err != nil {
				t.Fatal(err)
			}
			q.MaxRows = int64(n)
			s := Sampler{Queue: q}
			requests := groupSamples(min(n+1, 1000))
			got, err := s.AcceptBatch(context.Background(), requests)
			if err != nil || len(got) != len(requests) {
				t.Fatalf("accept: %d %v", len(got), err)
			}
			for i, r := range got {
				if i < n && (!r.Accepted || r.Err != nil) || i >= n && (r.Accepted || !errors.Is(r.Err, ErrFull)) {
					t.Fatalf("%d: %+v", i, r)
				}
			}
			var size, declared, count int
			if err = db.QueryRow("SELECT sum(bytes),(SELECT value FROM history_stats WHERE key='queue_bytes'),(SELECT value FROM history_stats WHERE key='queue_rows') FROM history_outbox").Scan(&size, &declared, &count); err != nil || size <= 0 || declared != size || count != n {
				t.Fatalf("stats: %d/%d/%d: %v", size, declared, count, err)
			}
			rows, err := db.Query("SELECT time_ms,sample_json FROM history_outbox ORDER BY id")
			if err != nil {
				t.Fatal(err)
			}
			defer rows.Close()
			i := 0
			for rows.Next() {
				var ms int64
				var data string
				if err = rows.Scan(&ms, &data); err != nil || ms != int64(i+1)*1000 || len(data) == 0 {
					t.Fatalf("row %d: %v", i, err)
				}
				i++
			}
			if i != n || rows.Err() != nil {
				t.Fatalf("read %d: %v", i, rows.Err())
			}
		})
	}
}
