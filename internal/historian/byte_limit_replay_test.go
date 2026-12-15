package historian

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
)

func TestHistoryByteLimitDoesNotConsumeRejectedChange(t *testing.T) {
	db, q := openBatchQueue(t)
	if _, err := db.Exec("UPDATE points SET id=? WHERE id=?", groupTestPointA, batchTestPointID); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	a := requestSample(groupTestPointA, "good", 1000)
	a.Sample.RawQuality = "合成"
	a.Policy = Policy{Mode: "change", IntervalMS: 1000, Deadband: 1}
	b := a
	b.Sample.Value = float64(2)
	b.Sample.TimeMS++
	b.Sample.ReceivedMS++
	raw, err := json.Marshal(a.Sample)
	if err != nil {
		t.Fatal(err)
	}
	n := int64(len(raw))
	// One byte short of fitting both rows, including the UTF-8 diagnostic.
	q.MaxBytes = 2*n - 1
	sampler := Sampler{Queue: q}
	results, err := sampler.AcceptBatch(ctx, []SampleRequest{a, b})
	if err != nil || len(results) != 2 || !results[0].Accepted || results[1].Accepted || !errors.Is(results[1].Err, ErrFull) {
		t.Fatalf("one byte over: %+v %v", results, err)
	}
	check := func(count, size int64) {
		t.Helper()
		checkQueueStats(t, db, count, size)
		if outboxRows(t, db) != count || outboxSumBytes(t, db, "1=1") != size {
			t.Fatal("persisted totals disagree with the counters")
		}
		if drops, ok := statsValue(t, db, "dropped_full"); !ok || drops != 1 {
			t.Fatalf("dropped_full=%d exists=%v", drops, ok)
		}
	}
	check(1, n)
	sampler.Queue.MaxBytes = 2 * n
	if ok, e := sampler.Accept(ctx, b.Sample, b.Policy); !ok || e != nil {
		t.Fatalf("same-value retry to exact byte limit: %v %v", ok, e)
	}
	check(2, 2*n)
	if ok, e := sampler.Accept(ctx, b.Sample, b.Policy); ok || e != nil {
		t.Fatalf("unchanged point should now be filtered: %v %v", ok, e)
	}
	check(2, 2*n)
	sink := &batchSink{}
	if written, e := q.Flush(ctx, sink, 500); written != 2 || e != nil {
		t.Fatalf("flush: %d %v", written, e)
	}
	check(0, 0)
	if got := sink.seen(); len(got) != 2 || got[0].Sample != a.Sample || got[1].Sample != b.Sample {
		t.Fatalf("readback: %+v", got)
	}
}

// Apply the production IoTDB grouping algorithm at the sink boundary. This
// verifies queue replay and grouping, not an actual IoTDB installation.
type millisecondProjection struct {
	writes  []int64
	current Sample
}

func (s *millisecondProjection) Write(_ context.Context, rs []Record) error {
	groups, _, _, err := groupWriteRecords(rs)
	if err != nil {
		return err
	}
	for _, row := range rs {
		s.writes = append(s.writes, row.ID)
	}
	s.current = groups[groupTestPointA][1000]
	return nil
}

func TestSameMillisecondAcrossBatchesAfterFailedAcknowledgement(t *testing.T) {
	db, q := openBatchQueue(t)
	if _, err := db.Exec("UPDATE points SET id=? WHERE id=?", groupTestPointA, batchTestPointID); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	for i, value := range []float64{12, 2, 0} {
		sample := Sample{PointID: groupTestPointA, Type: "float64", TimeMS: 1000, ReceivedMS: int64(1000 + i), Value: value, Quality: "good", SourceMS: 1000, SourceKind: 1}
		if err := q.Enqueue(ctx, sample); err != nil {
			t.Fatal(err)
		}
	}
	size := outboxSumBytes(t, db, "1=1")
	checkQueueStats(t, db, 3, size)
	if _, err := db.Exec(`CREATE TEMP TRIGGER fail_history_ack BEFORE DELETE ON history_outbox
        BEGIN SELECT RAISE(ABORT,'synthetic local ack lost'); END`); err != nil {
		t.Fatal(err)
	}
	sink := &millisecondProjection{}
	if _, err := q.Flush(ctx, sink, 2); err == nil || sink.current.Value != float64(2) || outboxRows(t, db) != 3 {
		t.Fatalf("remote write and failed local ack: %+v %v", sink, err)
	}
	checkQueueStats(t, db, 3, size)
	if _, err := db.Exec("DROP TRIGGER fail_history_ack"); err != nil {
		t.Fatal(err)
	}
	if n, e := q.Flush(ctx, sink, 2); n != 2 || e != nil || sink.current.Value != float64(2) {
		t.Fatalf("retry: %+v %d %v", sink, n, e)
	}
	checkQueueStats(t, db, 1, outboxSumBytes(t, db, "1=1"))
	if n, e := q.Flush(ctx, sink, 2); n != 1 || e != nil || sink.current.Value != float64(0) || sink.current.ReceivedMS != 1002 {
		t.Fatalf("last batch: %+v %d %v", sink, n, e)
	}
	if n, e := q.Flush(ctx, sink, 2); n != 0 || e != nil {
		t.Fatalf("empty queue: %d %v", n, e)
	}
	checkQueueStats(t, db, 0, 0)
	want := []int64{1, 2, 1, 2, 3}
	if len(sink.writes) != len(want) {
		t.Fatal(sink.writes)
	}
	for i, id := range want {
		if sink.writes[i] != id {
			t.Fatal(sink.writes)
		}
	}
}
