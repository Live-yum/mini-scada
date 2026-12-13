package historian

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"os"
	"reflect"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	_ "modernc.org/sqlite"
)

// TestIoTDBAllTypesAndBoundaries exercises an isolated IoTDB 2.x instance when
// MINISCADA_TEST_IOTDB_PORT is set. It verifies scalar round-trips, exact int64
// text, quality/bad semantics and the [start,end) time contract.
func TestIoTDBAllTypesAndBoundaries(t *testing.T) {
	port := os.Getenv("MINISCADA_TEST_IOTDB_PORT")
	if port == "" {
		t.Skip("MINISCADA_TEST_IOTDB_PORT not set")
	}
	d, e := NewIoTDB(Config{Host: "127.0.0.1", Port: port, Username: "root", Password: "root", PoolSize: 2, TimeoutMS: 5000})
	if e != nil {
		t.Fatal(e)
	}
	defer d.Close()
	ctx := context.Background()
	stamp := time.Now().UnixMilli() - 1000
	base := fmt.Sprintf("%030x", time.Now().UnixNano())
	cases := []struct {
		typ   string
		value any
		want  any
	}{
		{"bool", true, true},
		{"int32", int32(-5), int32(-5)},
		{"int64", "9223372036854775807", "9223372036854775807"},
		{"float32", float32(1.5), float32(1.5)},
		{"float64", 2.5, 2.5},
		{"text", "中文 text", "中文 text"},
	}
	ids := make([]string, len(cases))
	records := make([]Record, 0, len(cases))
	for i, tc := range cases {
		ids[i] = fmt.Sprintf("%s%02d", base, i)
		records = append(records, Record{Sample: Sample{PointID: ids[i], Type: tc.typ, TimeMS: stamp, ReceivedMS: stamp, Quality: "good", Value: tc.value}})
	}
	if e = d.Write(ctx, records); e != nil {
		t.Fatal(e)
	}
	for i, tc := range cases {
		got, truncated, e := d.Query(ctx, ids[i], tc.typ, stamp, stamp+1, 10)
		if e != nil || truncated || len(got) != 1 {
			t.Fatalf("%s query: %#v truncated=%v err=%v", tc.typ, got, truncated, e)
		}
		if got[0].Quality != "good" || !reflect.DeepEqual(got[0].Value, tc.want) {
			t.Fatalf("%s round-trip: value=%#v want %#v quality=%q", tc.typ, got[0].Value, tc.want, got[0].Quality)
		}
	}

	// Bad samples keep a null value: never a fabricated zero.
	badID := base + "99"
	if e = d.Write(ctx, []Record{{Sample: Sample{PointID: badID, Type: "float64", TimeMS: stamp + 1, ReceivedMS: stamp + 1, Quality: "bad", Value: nil}}}); e != nil {
		t.Fatal(e)
	}
	got, _, e := d.Query(ctx, badID, "float64", stamp, stamp+2, 10)
	if e != nil || len(got) != 1 || got[0].Quality != "bad" || got[0].Value != nil {
		t.Fatalf("bad sample: %#v err=%v", got, e)
	}

	// The range is [start,end): the sample at end is not returned.
	if got, _, e = d.Query(ctx, ids[4], "float64", stamp+1, stamp+2, 10); e != nil || len(got) != 0 {
		t.Fatalf("end boundary: %#v err=%v", got, e)
	}
	if got, _, e = d.Query(ctx, ids[4], "float64", stamp, stamp+1, 10); e != nil || len(got) != 1 {
		t.Fatalf("start boundary: %#v err=%v", got, e)
	}

	// CSV export of an int64 above 2^53 must stay an exact decimal string.
	db, e := sql.Open("sqlite", ":memory:")
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	if _, e = db.Exec(`CREATE TABLE points(id TEXT PRIMARY KEY,type TEXT,name TEXT,unit TEXT); INSERT INTO points VALUES(?,?,?,?)`, ids[2], "int64", "big", ""); e != nil {
		t.Fatal(e)
	}
	gin.SetMode(gin.TestMode)
	router := gin.New()
	RegisterHistory(router.Group("/api/v1"), db, d)
	body, _ := json.Marshal(map[string]any{"pointIds": []string{ids[2]}, "start": time.UnixMilli(stamp).UTC(), "end": time.UnixMilli(stamp + 1).UTC(), "mode": "raw", "limit": 10})
	response := httptest.NewRecorder()
	router.ServeHTTP(response, httptest.NewRequest("POST", "/api/v1/values/history/export", bytes.NewReader(body)))
	if response.Code != 200 || !bytes.Contains(response.Body.Bytes(), []byte("9223372036854775807")) || bytes.Contains(response.Body.Bytes(), []byte("e+")) {
		t.Fatalf("int64 export: %d %s", response.Code, response.Body.String())
	}
}
