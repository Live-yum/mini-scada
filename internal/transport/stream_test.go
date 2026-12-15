package transport

import (
	"database/sql"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"reflect"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"
	_ "modernc.org/sqlite"
)

func TestStreamIDsSortedAndStable(t *testing.T) {
	subscribed := map[string]bool{
		"ffffffffffffffffffffffffffffffff": true,
		"00000000000000000000000000000002": true,
		"00000000000000000000000000000001": true,
	}
	want := []string{
		"00000000000000000000000000000001",
		"00000000000000000000000000000002",
		"ffffffffffffffffffffffffffffffff",
	}
	for attempt := 0; attempt < 20; attempt++ {
		got := streamIDs(subscribed)
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("streamIDs() = %v, want stable sorted order %v", got, want)
		}
	}
}

func TestSamplesWatermark(t *testing.T) {
	base := time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)
	samples := []gin.H{
		{"pointId": "a", "receivedTime": base.Format(time.RFC3339Nano)},
		{"pointId": "b", "receivedTime": base.Add(time.Second).Format(time.RFC3339Nano)},
		{"pointId": "c"},
		{"pointId": "d", "receivedTime": base.Add(500 * time.Millisecond)},
	}
	if got, want := samplesWatermark(samples), base.Add(time.Second).UnixMilli(); got != want {
		t.Fatalf("watermark = %d want %d", got, want)
	}
	if got := samplesWatermark(nil); got != 0 {
		t.Fatalf("empty watermark = %d", got)
	}
	if got, want := samplesWatermark([]gin.H{{"receivedTime": base}}), base.UnixMilli(); got != want {
		t.Fatalf("time watermark = %d want %d", got, want)
	}
}

func TestStreamAuthenticationAndDelta(t *testing.T) {
	oldCheck := streamSessionCheck
	streamSessionCheck = 150 * time.Millisecond
	defer func() { streamSessionCheck = oldCheck }()
	db, e := sql.Open("sqlite", ":memory:")
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	b, e := os.ReadFile("../../migrations/001_init.sql")
	if e != nil {
		t.Fatal(e)
	}
	if _, e = db.Exec(strings.TrimPrefix(string(b), "\ufeff")); e != nil {
		t.Fatal(e)
	}
	id := "0123456789abcdef0123456789abcdef"
	_, e = db.Exec(`INSERT INTO connections(id,name,protocol,options_json,created_ms,updated_ms) VALUES('c','c','simulator','{}',0,0)`)
	if e != nil {
		t.Fatal(e)
	}
	_, e = db.Exec(`INSERT INTO points(id,connection_id,code,name,source_key,source_json,type,created_ms,updated_ms) VALUES(?,'c','x','x','x','{}','float64',0,0)`, id)
	if e != nil {
		t.Fatal(e)
	}
	_, e = db.Exec(`INSERT INTO sessions(token_hash,csrf_hash,created_ms,expires_ms) VALUES(?,?,?,?)`, hash("token"), hash("csrf"), now(), now()+60000)
	if e != nil {
		t.Fatal(e)
	}
	s := &server{db: db, attempts: map[string][]time.Time{}, values: map[string]gin.H{}}
	httpServer := httptest.NewServer(s.routes())
	defer httpServer.Close()
	wsURL := "ws" + strings.TrimPrefix(httpServer.URL, "http") + "/api/v1/value-stream"
	headers := http.Header{"Origin": []string{httpServer.URL}, "Cookie": []string{"session=token"}}
	conn, _, e := websocket.DefaultDialer.Dial(wsURL, headers)
	if e != nil {
		t.Fatal(e)
	}
	defer conn.Close()
	_ = conn.SetReadDeadline(time.Now().Add(3 * time.Second))
	if e = conn.WriteJSON(streamCommand{Op: "subscribe", PointIDs: []string{id}}); e != nil {
		t.Fatal(e)
	}
	readOp := func(want string) map[string]any {
		t.Helper()
		for i := 0; i < 50; i++ {
			var message map[string]any
			if e := conn.ReadJSON(&message); e != nil {
				t.Fatalf("read %s: %v", want, e)
			}
			if message["op"] == want {
				return message
			}
		}
		t.Fatalf("no %s message", want)
		return nil
	}
	snapshot := readOp("snapshot")
	samples, _ := snapshot["samples"].([]any)
	if len(samples) != 1 || snapshot["streamId"] == "" {
		t.Fatalf("snapshot %v", snapshot)
	}
	s.mu.Lock()
	s.values[id] = gin.H{"pointId": id, "value": 42, "quality": "good", "receivedTime": time.Now().UTC().Format(time.RFC3339Nano)}
	s.mu.Unlock()
	delta := readOp("delta")
	deltaSamples, _ := delta["samples"].([]any)
	if len(deltaSamples) != 1 || deltaSamples[0].(map[string]any)["value"] != float64(42) {
		t.Fatalf("delta %v", delta)
	}
	deltaSeq, _ := delta["seq"].(float64)
	if deltaSeq <= 0 || delta["watermark"].(float64) <= 0 {
		t.Fatalf("delta seq/watermark: %v", delta)
	}

	// An explicit resync returns a fresh reset snapshot with a newer seq.
	if e = conn.WriteJSON(streamCommand{Op: "resync"}); e != nil {
		t.Fatal(e)
	}
	reset := readOp("snapshot")
	if reset["reset"] != true || reset["seq"].(float64) <= deltaSeq {
		t.Fatalf("resync snapshot: %v", reset)
	}

	// Archiving a subscribed point is announced once instead of leaving a
	// stale value in the client forever.
	if _, e = db.Exec(`UPDATE points SET archived=1 WHERE id=?`, id); e != nil {
		t.Fatal(e)
	}
	s.mu.Lock()
	delete(s.values, id)
	s.mu.Unlock()
	removed := readOp("delta")
	ids, _ := removed["removed"].([]any)
	if len(ids) != 1 || ids[0] != id {
		t.Fatalf("removed delta: %v", removed)
	}

	// Heartbeats expose the last sequence and watermark.
	beat := readOp("heartbeat")
	if beat["seq"] == nil || beat["watermark"] == nil || beat["time"] == "" {
		t.Fatalf("heartbeat: %v", beat)
	}

	headers.Set("Origin", "http://attacker.invalid")
	_, response, e := websocket.DefaultDialer.Dial(wsURL, headers)
	if e == nil || response.StatusCode != 403 {
		t.Fatalf("cross origin: %v %v", response, e)
	}
	logoutReq, _ := http.NewRequest("POST", httpServer.URL+"/api/v1/auth/logout", nil)
	logoutReq.AddCookie(&http.Cookie{Name: "session", Value: "token"})
	logoutReq.Header.Set("X-CSRF-Token", "csrf")
	logoutRes, e := http.DefaultClient.Do(logoutReq)
	if e != nil || logoutRes.StatusCode != 200 {
		t.Fatalf("logout: %v %v", logoutRes, e)
	}
	logoutRes.Body.Close()
	loggedOutAt := time.Now()
	var sessions int
	if err := db.QueryRow("SELECT count(*) FROM sessions WHERE token_hash=?", hash("token")).Scan(&sessions); err != nil || sessions != 0 {
		t.Fatalf("logout must revoke its session: count=%d error=%v", sessions, err)
	}
	_ = conn.SetReadDeadline(loggedOutAt.Add(time.Second))
	for {
		_, packet, err := conn.ReadMessage()
		if err != nil {
			if timeout, ok := err.(net.Error); ok && timeout.Timeout() {
				t.Fatal("stream survived logout until its read deadline")
			}
			break
		}
		// The kernel can buffer a prior heartbeat before the HTTP logout
		// completes. It is not evidence of a still usable connection.
		var frame struct {
			Op   string    `json:"op"`
			Time time.Time `json:"time"`
		}
		if json.Unmarshal(packet, &frame) != nil || frame.Op != "heartbeat" || frame.Time.IsZero() || frame.Time.After(loggedOutAt) {
			t.Fatalf("unexpected frame after logout: op=%q", frame.Op)
		}
	}
}
