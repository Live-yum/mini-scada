package transport

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"mini-scada/internal/collector"
)

// TestRuntime3000StreamSmoke covers opt-in collector-to-WebSocket delivery.
// It does not measure browser rendering, IoTDB writes or sustained load.
func TestRuntime3000StreamSmoke(t *testing.T) {
	if os.Getenv("MINISCADA_RUNTIME_STREAM_SMOKE") != "1" {
		t.Skip("set MINISCADA_RUNTIME_STREAM_SMOKE=1 to run the 3000-point stream smoke")
	}
	duration, durationErr := configuredRuntimeStreamDuration(os.Getenv("MINISCADA_RUNTIME_STREAM_DURATION"))
	if durationErr != nil {
		t.Fatal(durationErr)
	}
	if deadline, ok := t.Deadline(); ok && time.Until(deadline) < duration+30*time.Second {
		t.Fatal("test timeout must allow the fixture setup as well as the configured observation window")
	}
	const clients = 10
	const perClient = 300
	h := newViewHarness(t)
	// Only this disposable harness session is extended; product limits stay intact.
	if duration >= 55*time.Minute {
		if _, e := h.s.db.Exec("UPDATE sessions SET expires_ms=? WHERE token_hash=?", now()+(duration+5*time.Minute).Milliseconds(), hash("token")); e != nil {
			t.Fatal(e)
		}
	}
	h.s.collector = collector.New()
	t.Cleanup(h.s.collector.Close)
	tx, err := h.s.db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if _, err = tx.Exec(`INSERT INTO connections(id,name,protocol,enabled,options_json,created_ms,updated_ms) VALUES('load','load','simulator',1,'{}',0,0)`); err != nil {
		t.Fatal(err)
	}
	stmt, err := tx.Prepare(`INSERT INTO points(id,connection_id,code,name,source_key,source_json,type,scan_ms,history_mode,history_ms,created_ms,updated_ms) VALUES(?,'load',?,?,?,'{"kind":"step","values":[10,20,30,40],"intervalMs":1500}','float64',1000,'off',1000,0,0)`)
	if err != nil {
		t.Fatal(err)
	}
	defer stmt.Close()
	ids := [clients][perClient]string{}
	for c := range ids {
		for i := range ids[c] {
			id := fmt.Sprintf("%032x", 1+c*perClient+i)
			code := fmt.Sprintf("runtime-load-%d-%d", c, i)
			if _, err = stmt.Exec(id, code, code, code); err != nil {
				t.Fatal(err)
			}
			ids[c][i] = id
		}
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
	versions := [clients]string{}
	for c := range versions {
		slug := fmt.Sprintf("load-screen-%02d", c)
		res := h.do("POST", "/api/v1/screens", map[string]any{"name": slug, "slug": slug, "mode": "editable"}, true)
		if res.Code != http.StatusOK {
			t.Fatalf("create %d: %s", res.Code, res.Body)
		}
		var screen struct{ ID string }
		h.data(res, &screen)
		objects := make([]map[string]any, 0, perClient)
		for i, id := range ids[c] {
			objects = append(objects, map[string]any{"id": fmt.Sprintf("p%d", i), "type": "text", "layerId": "main", "transform": []int{1, 0, 0, 1, 20 * (i % 30), 20 * (i / 30)}, "geometry": map[string]any{"width": 30, "height": 20, "text": "—"}, "style": map[string]any{"fontSize": 12}, "bindings": []map[string]any{{"property": "text", "op": "formatNumber", "pointIds": []string{id}, "params": map[string]int{"decimals": 0}, "badPolicy": "placeholder"}}, "actions": []any{}})
		}
		scene := map[string]any{"schemaVersion": 1, "canvas": map[string]int{"width": 800, "height": 400}, "mode": "editable", "layers": []map[string]string{{"id": "main"}}, "assets": []any{}, "objects": objects}
		res = h.do("PUT", "/api/v1/screens/"+screen.ID+"/draft", map[string]any{"expectedVersion": 1, "scene": scene}, true)
		if res.Code != http.StatusOK {
			t.Fatalf("draft %d: %s", res.Code, res.Body)
		}
		var draft struct{ VersionID string }
		h.data(res, &draft)
		res = h.do("POST", "/api/v1/screens/"+screen.ID+"/publish", map[string]any{"expectedVersion": 2, "confirmWarnings": true}, true)
		if res.Code != http.StatusOK {
			t.Fatalf("publish %d: %s", res.Code, res.Body)
		}
		versions[c] = draft.VersionID
	}
	sockets := [clients]*websocket.Conn{}
	for c, v := range versions {
		sockets[c] = h.dialStream(fmt.Sprintf("/api/v1/runtime/load-screen-%02d/stream?version=%s", c, v), "session=token")
		defer sockets[c].Close()
	}
	if err = h.s.collector.Sync(context.Background(), h.s.db); err != nil {
		t.Fatal(err)
	}
	type streamSample struct {
		PointID, Quality string
		Value            *float64
		ReceivedTime     time.Time
	}
	type packet struct {
		Op, Version string
		Seq         uint64
		Samples     []streamSample
	}
	type observation struct {
		seen       int
		latency    streamLatencyHistogram
		nonGood    uint64
		longestGap time.Duration
		err        error
	}
	report := [clients]observation{}
	var readers sync.WaitGroup
	started := time.Now()
	end := started.Add(duration)
	for c, conn := range sockets {
		readers.Add(1)
		go func(c int, conn *websocket.Conn) {
			defer readers.Done()
			result := &report[c]
			allowed := make(map[string]bool, perClient)
			for _, id := range ids[c] {
				allowed[id] = true
			}
			seen := make(map[string]int, perClient)
			last := make(map[string]time.Time, perClient)
			var seq uint64
			_ = conn.SetReadDeadline(end)
			for time.Now().Before(end) {
				var msg packet
				if err := conn.ReadJSON(&msg); err != nil {
					if time.Now().Before(end) {
						result.err = err
					}
					break
				}
				receipt := time.Now()
				if msg.Op != "snapshot" && msg.Op != "delta" {
					continue
				}
				if msg.Seq <= seq || (msg.Op == "snapshot" && (msg.Version != versions[c] || len(msg.Samples) != perClient)) {
					result.err = fmt.Errorf("invalid sequence/version or snapshot scope")
					return
				}
				seq = msg.Seq
				for _, s := range msg.Samples {
					if !allowed[s.PointID] {
						result.err = fmt.Errorf("point from another client appeared")
						return
					}
					if s.Quality != "good" {
						if msg.Op != "snapshot" || seq != 1 {
							result.err = fmt.Errorf("unexpected quality %q after initial snapshot, seq=%d", s.Quality, seq)
							return
						}
						result.nonGood++
						continue
					}
					if s.Value == nil || s.ReceivedTime.IsZero() {
						result.err = fmt.Errorf("good reading lacks value or time")
						return
					}
					age := receipt.Sub(s.ReceivedTime)
					if age < 0 {
						result.err = fmt.Errorf("timestamp from future: %s", age)
						return
					}
					seen[s.PointID]++
					result.latency.add(age)
					previous := last[s.PointID]
					if previous.IsZero() {
						previous = started
					}
					result.longestGap = max(result.longestGap, receipt.Sub(previous))
					last[s.PointID] = receipt
				}
			}
			for id := range allowed {
				previous := last[id]
				if previous.IsZero() {
					previous = started
				}
				result.longestGap = max(result.longestGap, end.Sub(previous))
				n := seen[id]
				if n >= 2 {
					result.seen++
				}
			}
		}(c, conn)
	}
	readers.Wait()
	var all streamLatencyHistogram
	var nonGood uint64
	var longestGap time.Duration
	for c := range report {
		r := &report[c]
		if r.err != nil {
			t.Errorf("client %d: %v", c, r.err)
		}
		if r.seen != perClient {
			t.Errorf("client %d received at least 2 Good samples for %d/%d points", c, r.seen, perClient)
		}
		all.merge(&r.latency)
		nonGood += r.nonGood
		longestGap = max(longestGap, r.longestGap)
	}
	if all.count == 0 {
		t.Fatal("no Good samples")
	}
	p95, tracked := all.p95()
	value := p95.String()
	if !tracked {
		value = ">" + value
	}
	t.Logf("duration=%s clients=%d points/client=%d good=%d non-good=%d overflow=%d max-good-gap=%s collector-to-websocket p95=%s (upper bound)", duration, clients, perClient, all.count, nonGood, all.overflow, longestGap, value)
}
