package historian

import (
	"context"
	"database/sql"
	"errors"
	"github.com/gin-gonic/gin"
	_ "modernc.org/sqlite"
	"testing"
	"time"
)

type rangeReader struct{ rows []Sample }

func (r rangeReader) Query(_ context.Context, _, _ string, start, end int64, limit int) ([]Sample, bool, error) {
	out := []Sample{}
	for _, s := range r.rows {
		if s.TimeMS >= start && s.TimeMS < end {
			if len(out) == limit {
				return out, true, nil
			}
			out = append(out, s)
		}
	}
	return out, false, nil
}
func TestAggregateGoodValuesAndBounds(t *testing.T) {
	db, e := sql.Open("sqlite", ":memory:")
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	id := "0123456789abcdef0123456789abcdef"
	_, e = db.Exec(`CREATE TABLE points(id TEXT PRIMARY KEY,type TEXT); INSERT INTO points VALUES(?,?)`, id, "float64")
	if e != nil {
		t.Fatal(e)
	}
	req := historyRequest{PointIDs: []string{id}, Start: time.UnixMilli(1000), End: time.UnixMilli(3000), BucketMS: 1000, Limit: 10, Aggregation: "avg"}
	reader := rangeReader{[]Sample{{TimeMS: 1100, Value: 10.0, Quality: "good"}, {TimeMS: 1200, Value: 90.0, Quality: "bad"}, {TimeMS: 1500, Value: 30.0, Quality: "good"}, {TimeMS: 2200, Value: 50.0, Quality: "good"}}}
	items, e := aggregateHistory(context.Background(), db, reader, req)
	if e != nil {
		t.Fatal(e)
	}
	samples := items[0]["samples"].([]gin.H)
	if len(samples) != 2 || samples[0]["value"] != float64(20) || samples[0]["count"] != 2 || samples[1]["value"] != float64(50) {
		t.Fatalf("samples: %#v", samples)
	}
	if samples[0]["goodCount"] != 2 || samples[0]["badCount"] != 1 || samples[1]["goodCount"] != 1 || samples[1]["badCount"] != 0 {
		t.Fatalf("quality counts: %#v", samples)
	}
	req.Aggregation = "min"
	items, e = aggregateHistory(context.Background(), db, reader, req)
	if e != nil || items[0]["samples"].([]gin.H)[0]["value"] != float64(10) {
		t.Fatalf("min: %v %v", items, e)
	}
	req.Aggregation = "last"
	items, e = aggregateHistory(context.Background(), db, reader, req)
	if e != nil || items[0]["samples"].([]gin.H)[0]["value"] != float64(30) {
		t.Fatalf("last: %v %v", items, e)
	}
	req.Aggregation = "count"
	items, e = aggregateHistory(context.Background(), db, reader, req)
	if e != nil || items[0]["samples"].([]gin.H)[0]["value"] != 2 {
		t.Fatalf("count: %v %v", items, e)
	}
	req.Limit = 1
	if _, e = aggregateHistory(context.Background(), db, reader, req); !errors.Is(e, errAggregateLimit) {
		t.Fatalf("expected limit: %v", e)
	}
	req.Limit = 10
	_, _ = db.Exec("UPDATE points SET type='text'")
	req.Aggregation = "avg"
	if _, e = aggregateHistory(context.Background(), db, reader, req); !errors.Is(e, errAggregateInvalid) {
		t.Fatalf("expected invalid type: %v", e)
	}
}
func TestAggregateBadOnlyBucketKeepsCountsAndNullValue(t *testing.T) {
	db, e := sql.Open("sqlite", ":memory:")
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	id := "0123456789abcdef0123456789abcdef"
	if _, e = db.Exec(`CREATE TABLE points(id TEXT PRIMARY KEY,type TEXT); INSERT INTO points VALUES(?,?)`, id, "float64"); e != nil {
		t.Fatal(e)
	}
	req := historyRequest{PointIDs: []string{id}, Start: time.UnixMilli(1000), End: time.UnixMilli(2000), BucketMS: 1000, Limit: 10, Aggregation: "avg"}
	reader := rangeReader{[]Sample{{TimeMS: 1100, Value: nil, Quality: "bad"}, {TimeMS: 1200, Value: nil, Quality: "stale"}}}
	items, e := aggregateHistory(context.Background(), db, reader, req)
	if e != nil {
		t.Fatal(e)
	}
	samples := items[0]["samples"].([]gin.H)
	if len(samples) != 1 || samples[0]["value"] != nil || samples[0]["goodCount"] != 0 || samples[0]["badCount"] != 2 || samples[0]["count"] != 0 {
		t.Fatalf("bad-only bucket: %#v", samples)
	}
}

func TestAggregateInt64Exact(t *testing.T) {
	b := aggregateBucket{}
	for _, v := range []string{"9223372036854775806", "9223372036854775807"} {
		if e := applyAggregate(&b, Sample{Value: v, Quality: "good"}, "avg", "int64"); e != nil {
			t.Fatal(e)
		}
	}
	v, e := bucketValue(b, "avg", "int64")
	if e != nil || v != "9223372036854775806.500000000" {
		t.Fatalf("precision: %v %v", v, e)
	}
}
