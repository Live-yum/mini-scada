package historian

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"github.com/apache/iotdb-client-go/v2/client"
	"os"
	"testing"
	"time"
)

func TestIoTDBSchemaConfirmationsAreReusedOnRealLoopback(t *testing.T) {
	port := os.Getenv("MINISCADA_TEST_IOTDB_PORT")
	if port == "" {
		t.Skip("MINISCADA_TEST_IOTDB_PORT not set")
	}
	store, err := NewIoTDB(Config{Host: "127.0.0.1", Port: port, Username: "root", Password: "root", PoolSize: 2, TimeoutMS: 5000})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 35*time.Second)
	defer cancel()
	if err := store.Health(ctx); err != nil {
		t.Fatal(err)
	}
	var ids [2]string
	for i := range ids {
		var bytes [16]byte
		if _, err := rand.Read(bytes[:]); err != nil {
			t.Fatal(err)
		}
		ids[i] = hex.EncodeToString(bytes[:])
	}
	stamp := time.Now().UnixMilli()
	write := func(ms int64, value float64) {
		t.Helper()
		records := []Record{
			{Sample: Sample{PointID: ids[0], Type: "float64", TimeMS: ms, ReceivedMS: ms, Value: value, Quality: "good"}},
			{Sample: Sample{PointID: ids[1], Type: "float64", TimeMS: ms, ReceivedMS: ms, Value: value, Quality: "good"}},
		}
		if err := store.Write(ctx, records); err != nil {
			t.Fatal(err)
		}
	}
	write(stamp, 51)
	first := store.WriteStats()
	if first.SchemaQueryAttempts != 2 || first.SchemaCreateAttempts != 2 || first.SchemaReused != 0 || first.TabletAttempts != 2 {
		t.Fatalf("unexpected cold store counters: %+v", first)
	}
	write(stamp+1, 52)
	second := store.WriteStats()
	if second.SchemaQueryAttempts != first.SchemaQueryAttempts || second.SchemaCreateAttempts != first.SchemaCreateAttempts ||
		second.SchemaReused != 2 || second.TabletAttempts != 4 {
		t.Fatalf("warm confirmation issued an extra schema request: before=%+v after=%+v", first, second)
	}
	for _, id := range ids {
		rows, truncated, err := store.Query(ctx, id, "float64", stamp, stamp+2, 10)
		if err != nil || truncated || len(rows) != 2 || rows[0].Value != float64(51) || rows[1].Value != float64(52) ||
			rows[0].Quality != "good" || rows[1].Quality != "good" || rows[1].TimeMS != stamp+1 {
			t.Fatalf("wrong stored values/quality/timestamps: rows=%#v truncated=%v error=%v", rows, truncated, err)
		}
	}
	t.Logf("2 points × 2 writes: schema seeks=%d, creates=%d, reused=%d, tablet attempts=%d", second.SchemaQueryAttempts, second.SchemaCreateAttempts, second.SchemaReused, second.TabletAttempts)
}

// This only evaluates the pinned SDK on the disposable single-node service.
// Production writes still use the existing per-point acknowledgment path.
func TestIoTDBAlignedBatchCandidateAndProperRetryOnLoopback(t *testing.T) {
	port := os.Getenv("MINISCADA_TEST_IOTDB_PORT")
	if port == "" {
		t.Skip("MINISCADA_TEST_IOTDB_PORT not set")
	}
	store, err := NewIoTDB(Config{Host: "127.0.0.1", Port: port, Username: "root", Password: "root", PoolSize: 2, TimeoutMS: 5000})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	defer cancel()
	if err := store.Health(ctx); err != nil {
		t.Fatal(err)
	}
	var ids [2]string
	initial := make([]Record, 0, len(ids))
	stamp := time.Now().UnixMilli()
	for i := range ids {
		var random [16]byte
		if _, err := rand.Read(random[:]); err != nil {
			t.Fatal(err)
		}
		ids[i] = hex.EncodeToString(random[:])
		initial = append(initial, Record{Sample: Sample{PointID: ids[i], Type: "float64", TimeMS: stamp,
			ReceivedMS: stamp, Value: float64(1), Quality: "good"}})
	}
	if err := store.Write(ctx, initial); err != nil {
		t.Fatal(err)
	}
	session, err := store.pool.GetSession()
	if err != nil {
		t.Fatal(err)
	}
	defer store.pool.PutBack(session)
	tablet := func(id string, ts int64, dataType client.TSDataType, value any) *client.Tablet {
		t.Helper()
		p, err := path(id)
		if err != nil {
			t.Fatal(err)
		}
		schema := []*client.MeasurementSchema{
			{Measurement: "v", DataType: dataType}, {Measurement: "q", DataType: client.INT32},
			{Measurement: "raw_q", DataType: client.TEXT}, {Measurement: "received_ms", DataType: client.INT64},
			{Measurement: "source_kind", DataType: client.INT32}, {Measurement: "source_ms", DataType: client.INT64},
		}
		result, err := client.NewTablet(p, schema, 1)
		if err != nil {
			t.Fatal(err)
		}
		result.SetTimestamp(ts, 0)
		for i, column := range []any{value, int32(1), "", ts, int32(0), ts} {
			if err := result.SetValueAt(column, i, 0); err != nil {
				t.Fatal(err)
			}
		}
		result.RowSize = 1
		return result
	}
	success := func(ts int64, v float64) {
		t.Helper()
		chunk := []*client.Tablet{tablet(ids[0], ts, client.DOUBLE, v), tablet(ids[1], ts, client.DOUBLE, v)}
		if err := session.InsertAlignedTablets(chunk, true); err != nil {
			t.Fatalf("aligned batch: %v", err)
		}
	}
	success(stamp+1, 4)
	success(stamp+1, 4)
	// A malformed partner must report an error rather than acknowledging the
	// entire chunk. Either partner may already be persisted; retry the whole
	// set with valid values rather than assuming the prefix did not commit.
	bad := []*client.Tablet{tablet(ids[0], stamp+2, client.DOUBLE, float64(5)), tablet(ids[1], stamp+2, client.TEXT, "not-a-number")}
	if err := session.InsertAlignedTablets(bad, true); err == nil {
		t.Fatal("the SDK acknowledged a chunk with an incompatible datatype")
	}
	success(stamp+2, 6)
	for _, id := range ids {
		rows, truncated, err := store.Query(ctx, id, "float64", stamp, stamp+3, 10)
		if err != nil || truncated || len(rows) != 3 || rows[0].Value != float64(1) ||
			rows[1].Value != float64(4) || rows[2].Value != float64(6) || rows[2].Quality != "good" {
			t.Fatalf("batch retry readback did not preserve one row per point/timestamp: rows=%#v truncated=%v error=%v", rows, truncated, err)
		}
	}
	t.Log("2-point aligned batches read back; incompatible tablet produced a batch error; complete retry retained exactly one point/timestamp")
}
