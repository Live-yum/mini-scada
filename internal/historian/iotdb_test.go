package historian

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	_ "modernc.org/sqlite"
)

func TestValueValidation(t *testing.T) {
	if _, e := path("root.sg; DROP DATABASE root"); e == nil {
		t.Fatal("unsafe ID")
	}
	if _, e := typed("9223372036854775807", "int64"); e != nil {
		t.Fatal(e)
	}
	if _, e := typed(float64(2147483648), "int32"); e == nil {
		t.Fatal("overflow accepted")
	}
	if _, e := quality("invented"); e == nil {
		t.Fatal("invalid quality accepted")
	}
}
func TestIoTDBIntegration(t *testing.T) {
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
	if e = d.Health(ctx); e != nil {
		t.Fatalf("health: %v", e)
	}
	stamp := time.Now().UnixMilli()
	id := "0123456789abcdef0123456789abcdef"
	// An uncertain sample keeps its value in the live path, so the stored value
	// must survive the read path as well (F4). A bad sample never carries one.
	samples := []Record{{Sample: Sample{PointID: id, Type: "float64", TimeMS: stamp, ReceivedMS: stamp, Quality: "good", Value: 1.0}}, {Sample: Sample{PointID: id, Type: "float64", TimeMS: stamp, ReceivedMS: stamp + 1, Quality: "good", Value: 42.0}}, {Sample: Sample{PointID: id, Type: "float64", TimeMS: stamp + 1, ReceivedMS: stamp + 2, Quality: "bad", Value: nil}}, {Sample: Sample{PointID: id, Type: "float64", TimeMS: stamp + 2, ReceivedMS: stamp + 3, Quality: "uncertain", Value: 7.5}}}
	if e = d.Write(ctx, samples); e != nil {
		t.Fatal(e)
	}
	got, truncated, e := d.Query(ctx, id, "float64", stamp, stamp+3, 10)
	if e != nil {
		t.Fatal(e)
	}
	if truncated || len(got) != 3 || got[0].Value != float64(42) || got[1].Quality != "bad" || got[1].Value != nil {
		t.Fatalf("query: %#v truncated=%v", got, truncated)
	}
	if got[2].Quality != "uncertain" || got[2].Value != float64(7.5) {
		t.Fatalf("uncertain value dropped: %#v", got[2])
	}
	_, truncated, e = d.Query(ctx, id, "float64", stamp, stamp+2, 1)
	if e != nil || !truncated {
		t.Fatalf("limit %v %v", truncated, e)
	}
	db, e := sql.Open("sqlite", ":memory:")
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	if _, e = db.Exec("CREATE TABLE points(id TEXT PRIMARY KEY,type TEXT,name TEXT,unit TEXT); INSERT INTO points VALUES (?,?,?,?)", id, "float64", "test", "C"); e != nil {
		t.Fatal(e)
	}
	gin.SetMode(gin.TestMode)
	router := gin.New()
	RegisterHistory(router.Group("/api/v1"), db, d)
	request := map[string]any{"pointIds": []string{id}, "start": time.UnixMilli(stamp).UTC(), "end": time.UnixMilli(stamp + 2).UTC(), "mode": "raw", "limit": 1}
	body, _ := json.Marshal(request)
	response := httptest.NewRecorder()
	router.ServeHTTP(response, httptest.NewRequest("POST", "/api/v1/values/history", bytes.NewReader(body)))
	if response.Code != 200 {
		t.Fatalf("history HTTP: %d %s", response.Code, response.Body.String())
	}
	var envelope struct {
		Data struct {
			Truncated bool   `json:"truncated"`
			Cursor    string `json:"nextCursor"`
		} `json:"data"`
	}
	if e = json.Unmarshal(response.Body.Bytes(), &envelope); e != nil || !envelope.Data.Truncated || envelope.Data.Cursor == "" {
		t.Fatalf("history page: %s %v", response.Body.String(), e)
	}
	request["cursor"] = envelope.Data.Cursor
	body, _ = json.Marshal(request)
	response = httptest.NewRecorder()
	router.ServeHTTP(response, httptest.NewRequest("POST", "/api/v1/values/history", bytes.NewReader(body)))
	if response.Code != 200 {
		t.Fatalf("history continuation: %d %s", response.Code, response.Body.String())
	}
	delete(request, "cursor")
	request["limit"] = 10
	request["mode"] = "aggregate"
	request["bucketMs"] = 1000
	request["aggregation"] = "avg"
	body, _ = json.Marshal(request)
	response = httptest.NewRecorder()
	router.ServeHTTP(response, httptest.NewRequest("POST", "/api/v1/values/history", bytes.NewReader(body)))
	if response.Code != 200 || !bytes.Contains(response.Body.Bytes(), []byte(`"value":42`)) {
		t.Fatalf("history aggregation: %d %s", response.Code, response.Body.String())
	}
	request["mode"] = "raw"
	body, _ = json.Marshal(request)
	response = httptest.NewRecorder()
	router.ServeHTTP(response, httptest.NewRequest("POST", "/api/v1/values/history/export", bytes.NewReader(body)))
	if response.Code != 200 || !bytes.Contains(response.Body.Bytes(), []byte(",42")) {
		t.Fatalf("history export: %d %s", response.Code, response.Body.String())
	}
}
