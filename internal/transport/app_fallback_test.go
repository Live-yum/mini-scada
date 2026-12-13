package transport

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"mini-scada/drivers/simulator"
)

const fallbackConnectionID = "11111111111111111111111111111111"

func newFallbackServer(t *testing.T) (*server, *sql.DB) {
	t.Helper()
	db := newAssetGCTestDB(t)
	if _, err := db.Exec("INSERT INTO connections(id,name,protocol,options_json,enabled,created_ms,updated_ms) VALUES(?,?,?,?,1,0,0)", fallbackConnectionID, "demo", "simulator", "{}"); err != nil {
		t.Fatal(err)
	}
	return &server{db: db, values: map[string]gin.H{}}, db
}

func insertFallbackPoint(t *testing.T, db *sql.DB, id, typ, source string) {
	t.Helper()
	if _, err := db.Exec("INSERT INTO points(id,connection_id,code,name,source_key,source_json,type,created_ms,updated_ms) VALUES(?,?,?,?,?,?,?,0,0)", id, fallbackConnectionID, id, "point "+id, id, source, typ); err != nil {
		t.Fatal(err)
	}
}

func snapshotValues(s *server) map[string]gin.H {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make(map[string]gin.H, len(s.values))
	for id, sample := range s.values {
		copied := gin.H{}
		for k, v := range sample {
			copied[k] = v
		}
		out[id] = copied
	}
	return out
}

// callLatest exercises the real /values/latest handler against the fallback
// cache only (no collector), which is the embedded/collector-less mode.
func callLatest(t *testing.T, s *server, pointIDs ...string) []map[string]any {
	t.Helper()
	gin.SetMode(gin.TestMode)
	body, err := json.Marshal(map[string]any{"pointIds": pointIDs})
	if err != nil {
		t.Fatal(err)
	}
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodPost, "/api/v1/values/latest", bytes.NewReader(body))
	ctx.Request.Header.Set("Content-Type", "application/json")
	ctx.Set("requestId", "req-latest")
	s.latest(ctx)
	if recorder.Code != http.StatusOK {
		t.Fatalf("latest status %d: %s", recorder.Code, recorder.Body)
	}
	var envelope struct {
		Data struct {
			Items []map[string]any `json:"items"`
		} `json:"data"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &envelope); err != nil {
		t.Fatalf("latest body %s: %v", recorder.Body, err)
	}
	return envelope.Data.Items
}

// Collector-less success samples must carry the simulator's real quality,
// source and receive time instead of a hard-coded "good".
func TestCollectorlessCollectUsesRealSampleQuality(t *testing.T) {
	s, db := newFallbackServer(t)
	id := strings.Repeat("a1", 16)
	insertFallbackPoint(t, db, id, "float64", `{"kind":"constant","value":42}`)
	s.collect()
	sample, ok := snapshotValues(s)[id]
	if !ok {
		t.Fatal("fallback collect produced no sample")
	}
	cfg, err := simulator.Parse([]byte(`{"kind":"constant","value":42}`), "float64")
	if err != nil {
		t.Fatal(err)
	}
	want, err := cfg.Read(time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	if sample["quality"] != want.Quality || sample["source"] != want.Source {
		t.Fatalf("sample quality/source = %v/%v, want %q/%q", sample["quality"], sample["source"], want.Quality, want.Source)
	}
	if sample["value"] != float64(42) {
		t.Fatalf("sample value = %#v", sample["value"])
	}
	received, ok := sample["receivedTime"].(string)
	if !ok {
		t.Fatalf("missing receivedTime: %v", sample)
	}
	if _, err := time.Parse(time.RFC3339Nano, received); err != nil {
		t.Fatalf("receivedTime %q: %v", received, err)
	}
	if sample["lastGoodTime"] != received {
		t.Fatalf("good sample lastGoodTime = %v, want %v", sample["lastGoodTime"], received)
	}
}

// A per-point read/parse failure becomes stale/null with the last good time; the
// healthy point in the same round stays good, and a later successful round
// recovers the failed point.
func TestCollectorlessPointFailureBecomesStale(t *testing.T) {
	s, db := newFallbackServer(t)
	goodID := strings.Repeat("a2", 16)
	brokenID := strings.Repeat("b2", 16)
	insertFallbackPoint(t, db, goodID, "float64", `{"kind":"constant","value":7}`)
	insertFallbackPoint(t, db, brokenID, "float64", `{"kind":"constant","value":9}`)
	s.collect()
	first := snapshotValues(s)
	if first[brokenID]["quality"] != "good" {
		t.Fatalf("seed sample = %v", first[brokenID])
	}
	previousReceived, _ := first[brokenID]["receivedTime"].(string)
	if _, err := db.Exec("UPDATE points SET source_json=? WHERE id=?", `{"kind":"unsupported"}`, brokenID); err != nil {
		t.Fatal(err)
	}
	time.Sleep(2 * time.Millisecond)
	s.collect()
	second := snapshotValues(s)
	broken := second[brokenID]
	if broken["quality"] != "stale" || broken["value"] != nil {
		t.Fatalf("failed point not stale/null: %v", broken)
	}
	if broken["lastGoodTime"] != previousReceived {
		t.Fatalf("failed point lastGoodTime = %v, want %q", broken["lastGoodTime"], previousReceived)
	}
	if broken["receivedTime"] != previousReceived {
		t.Fatalf("failed point receivedTime = %v, want last receive %q", broken["receivedTime"], previousReceived)
	}
	if good := second[goodID]; good["quality"] != "good" || good["value"] != float64(7) {
		t.Fatalf("healthy point lost: %v", good)
	}
	items := callLatest(t, s, goodID, brokenID)
	if items[0]["quality"] != "good" || items[0]["value"] != float64(7) {
		t.Fatalf("latest healthy = %v", items[0])
	}
	if items[1]["quality"] != "stale" || items[1]["value"] != nil || items[1]["lastGoodTime"] != previousReceived {
		t.Fatalf("latest stale = %v", items[1])
	}
	// Recovery: a valid source replaces the stale projection with real data.
	if _, err := db.Exec("UPDATE points SET source_json=? WHERE id=?", `{"kind":"constant","value":11}`, brokenID); err != nil {
		t.Fatal(err)
	}
	s.collect()
	if recovered := snapshotValues(s)[brokenID]; recovered["quality"] != "good" || recovered["value"] != float64(11) {
		t.Fatalf("recovered = %v", recovered)
	}
}

// A whole-round failure (query error) marks every cached value stale/null while
// keeping the last good timestamp; it never keeps serving old values as good.
func TestCollectorlessRoundFailureMarksAllStale(t *testing.T) {
	s, db := newFallbackServer(t)
	id := strings.Repeat("c3", 16)
	insertFallbackPoint(t, db, id, "float64", `{"kind":"constant","value":3}`)
	s.collect()
	previous := snapshotValues(s)[id]
	if previous["quality"] != "good" {
		t.Fatalf("seed sample = %v", previous)
	}
	previousReceived, _ := previous["receivedTime"].(string)
	if _, err := db.Exec("DROP TABLE points"); err != nil {
		t.Fatal(err)
	}
	s.collect()
	stale := snapshotValues(s)[id]
	if stale["quality"] != "stale" || stale["value"] != nil {
		t.Fatalf("round failure not stale/null: %v", stale)
	}
	if stale["lastGoodTime"] != previousReceived {
		t.Fatalf("round failure lastGoodTime = %v, want %q", stale["lastGoodTime"], previousReceived)
	}
	items := callLatest(t, s, id)
	if items[0]["quality"] != "stale" || items[0]["value"] != nil || items[0]["lastGoodTime"] != previousReceived {
		t.Fatalf("latest after round failure = %v", items[0])
	}
}
