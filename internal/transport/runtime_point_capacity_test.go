package transport

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"mini-scada/internal/scada"
)

func TestPublishedRuntimeTwentyThousandScopeIsNotTruncated(t *testing.T) {
	h := newViewHarness(t)
	screen, _ := h.publishTestScreen("大点位容量", "wide-point-scope")
	var version string
	if err := h.s.db.QueryRow("SELECT published_version_id FROM screens WHERE id=?", screen).Scan(&version); err != nil {
		t.Fatal(err)
	}
	const fixtureSQL = `
 INSERT INTO connections(id,name,protocol,options_json,created_ms,updated_ms) VALUES('cap','cap','simulator','{}',0,0);
 WITH RECURSIVE ids(i) AS (VALUES(1) UNION ALL SELECT i+1 FROM ids WHERE i<?)
 INSERT INTO points(id,connection_id,code,name,source_key,source_json,type,created_ms,updated_ms)
 SELECT printf('%032x',i),'cap','p'||i,'p'||i,'s'||i,'{}','float64',0,0 FROM ids`
	if _, err := h.s.db.Exec(fixtureSQL, scada.MaxRuntimeBindings+1); err != nil {
		t.Fatal(err)
	}
	upper := fmt.Sprintf("%032x", scada.MaxRuntimeBindings)
	outside := fmt.Sprintf("%032x", scada.MaxRuntimeBindings+1)
	if _, err := h.s.db.Exec(`INSERT INTO version_bindings(version_id,object_id,property,point_id)
 SELECT ?,id,'fill',id FROM points WHERE connection_id='cap' AND id<=?`, version, upper); err != nil {
		t.Fatal(err)
	}
	if _, err := h.s.db.Exec(`INSERT INTO version_bindings(version_id,object_id,property,point_id) VALUES (?,'duplicate','fill',?),(?,'history','action:history',?)`, version, upper, version, outside); err != nil {
		t.Fatal(err)
	}
	type point struct {
		ID string `json:"pointId"`
	}
	ensure := func(items []point) {
		t.Helper()
		if len(items) != scada.MaxRuntimeBindings {
			t.Fatalf("points=%d, want exactly %d", len(items), scada.MaxRuntimeBindings)
		}
		for i, p := range items {
			if want := fmt.Sprintf("%032x", i+1); p.ID != want {
				t.Fatalf("slot %d: %s != %s", i, p.ID, want)
			}
		}
	}
	prefix := "/api/v1/runtime/wide-point-scope/"
	w := h.do("GET", prefix+"values?version="+version+"&pointId="+outside, nil, true)
	if w.Code != http.StatusOK {
		t.Fatalf("complete poll: %d", w.Code)
	}
	var result struct {
		Data struct {
			Items []point `json:"items"`
		} `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	ensure(result.Data.Items)
	dialer := websocket.Dialer{EnableCompression: true, HandshakeTimeout: 8 * time.Second}
	headers := websocketHeaders(map[string][]string{"Origin": {h.base}, "Cookie": {"session=token"}})
	url := "ws" + strings.TrimPrefix(h.base, "http") + prefix + "stream?version=" + version
	conn, response, err := dialer.Dial(url, headers)
	if err != nil {
		t.Fatal(err)
	}
	_ = conn.SetReadDeadline(time.Now().Add(8 * time.Second))
	var snapshot struct {
		Op      string  `json:"op"`
		Version string  `json:"version"`
		Samples []point `json:"samples"`
	}
	if err = conn.ReadJSON(&snapshot); err != nil {
		t.Fatal(err)
	}
	conn.Close()
	if snapshot.Op != "snapshot" || snapshot.Version != version || !strings.Contains(response.Header.Get("Sec-WebSocket-Extensions"), "permessage-deflate") {
		t.Fatalf("unexpected snapshot or compression: %q %q", snapshot.Op, snapshot.Version)
	}
	ensure(snapshot.Samples)
	// Inconsistent historical data must be rejected, not served partially.
	if _, err = h.s.db.Exec(`INSERT INTO version_bindings(version_id,object_id,property,point_id) VALUES (?,'outside','fill',?)`, version, outside); err != nil {
		t.Fatal(err)
	}
	w = h.do("GET", prefix+"values?version="+version, nil, true)
	if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "TOO_MANY_BINDINGS") {
		t.Fatalf("overflow poll: %d %s", w.Code, w.Body)
	}
	conn, response, err = dialer.Dial(url, headers)
	if conn != nil {
		conn.Close()
	}
	if err == nil || response == nil || response.StatusCode != http.StatusBadRequest {
		t.Fatalf("overflow stream: %v %v", err, response)
	}
	if response.Body != nil {
		response.Body.Close()
	}
}
