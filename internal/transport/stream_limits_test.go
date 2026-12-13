package transport

import (
	"database/sql"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"
	_ "modernc.org/sqlite"
)

func streamTestServer(t *testing.T, count int) (*server, *httptest.Server, []string) {
	t.Helper()
	db, e := sql.Open("sqlite", ":memory:")
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { _ = db.Close() })
	db.SetMaxOpenConns(1)
	b, e := os.ReadFile("../../migrations/001_init.sql")
	if e != nil {
		t.Fatal(e)
	}
	if _, e = db.Exec(strings.TrimPrefix(string(b), "\uFEFF")); e != nil {
		t.Fatal(e)
	}
	if _, e = db.Exec(`INSERT INTO connections(id,name,protocol,options_json,created_ms,updated_ms) VALUES('c','c','simulator','{}',0,0)`); e != nil {
		t.Fatal(e)
	}
	ids := make([]string, 0, count)
	for i := 0; i < count; i++ {
		id := fmt.Sprintf("%032x", i+1)
		ids = append(ids, id)
		if _, e = db.Exec(`INSERT INTO points(id,connection_id,code,name,source_key,source_json,type,created_ms,updated_ms) VALUES(?,'c',?,?,?,'{}','float64',0,0)`, id, id, id, id); e != nil {
			t.Fatal(e)
		}
	}
	if _, e = db.Exec(`INSERT INTO sessions(token_hash,csrf_hash,created_ms,expires_ms) VALUES(?,?,?,?)`, hash("token"), hash("csrf"), now(), now()+600000); e != nil {
		t.Fatal(e)
	}
	s := &server{db: db, attempts: map[string][]time.Time{}, values: map[string]gin.H{}}
	httpServer := httptest.NewServer(s.routes())
	t.Cleanup(httpServer.Close)
	return s, httpServer, ids
}

func dialStream(t *testing.T, httpServer *httptest.Server) *websocket.Conn {
	t.Helper()
	wsURL := "ws" + strings.TrimPrefix(httpServer.URL, "http") + "/api/v1/value-stream"
	headers := http.Header{"Origin": []string{httpServer.URL}, "Cookie": []string{"session=token"}}
	conn, _, e := websocket.DefaultDialer.Dial(wsURL, headers)
	if e != nil {
		t.Fatal(e)
	}
	return conn
}

func TestStreamPointLimitPerConnection(t *testing.T) {
	_, httpServer, ids := streamTestServer(t, 1001)
	conn := dialStream(t, httpServer)
	defer conn.Close()
	_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	if e := conn.WriteJSON(streamCommand{Op: "subscribe", PointIDs: ids}); e != nil {
		t.Fatal(e)
	}
	var message map[string]any
	for i := 0; i < 20; i++ {
		if e := conn.ReadJSON(&message); e != nil {
			t.Fatal(e)
		}
		if message["op"] == "error" {
			if message["code"] != "VALIDATION_ERROR" {
				t.Fatalf("error code: %v", message)
			}
			return
		}
	}
	t.Fatalf("subscription over the point limit was not rejected: %v", message)
}

func TestStreamSlowClientDoesNotBlockOthers(t *testing.T) {
	if testing.Short() {
		t.Skip("waits for the 5s write deadline")
	}
	s, httpServer, ids := streamTestServer(t, 200)
	large := strings.Repeat("x", 8192)
	s.mu.Lock()
	for _, id := range ids {
		s.values[id] = gin.H{"pointId": id, "value": large, "quality": "good", "receivedTime": time.Now().UTC().Format(time.RFC3339Nano)}
	}
	s.mu.Unlock()

	// Keep changing every subscribed value so deltas actually flow to the
	// non-reading client and fill its socket buffers.
	stopWriter := make(chan struct{})
	var writer sync.WaitGroup
	writer.Add(1)
	go func() {
		defer writer.Done()
		for n := 0; ; n++ {
			select {
			case <-stopWriter:
				return
			default:
			}
			s.mu.Lock()
			for _, id := range ids {
				s.values[id] = gin.H{"pointId": id, "value": fmt.Sprintf("%d-%s", n, large), "quality": "good", "receivedTime": time.Now().UTC().Format(time.RFC3339Nano)}
			}
			s.mu.Unlock()
			time.Sleep(20 * time.Millisecond)
		}
	}()
	defer func() { close(stopWriter); writer.Wait() }()

	slow := dialStream(t, httpServer)
	defer slow.Close()
	if e := slow.WriteJSON(streamCommand{Op: "subscribe", PointIDs: ids}); e != nil {
		t.Fatal(e)
	}
	_ = slow.SetReadDeadline(time.Now().Add(15 * time.Second))
	var first map[string]any
	if e := slow.ReadJSON(&first); e != nil {
		t.Fatalf("initial snapshot: %v", e)
	}

	healthy := dialStream(t, httpServer)
	defer healthy.Close()
	_ = healthy.SetReadDeadline(time.Now().Add(20 * time.Second))
	if e := healthy.WriteJSON(streamCommand{Op: "subscribe", PointIDs: ids[:1]}); e != nil {
		t.Fatal(e)
	}
	var snap map[string]any
	if e := healthy.ReadJSON(&snap); e != nil || snap["op"] != "snapshot" {
		t.Fatalf("healthy snapshot: %v %v", snap, e)
	}
	s.mu.Lock()
	s.values[ids[0]] = gin.H{"pointId": ids[0], "value": 7.5, "quality": "good", "receivedTime": time.Now().UTC().Format(time.RFC3339Nano)}
	s.mu.Unlock()
	deadline := time.Now().Add(20 * time.Second)
	for {
		var message map[string]any
		if e := healthy.ReadJSON(&message); e != nil {
			t.Fatalf("healthy stream stalled behind the slow client: %v", e)
		}
		if message["op"] == "delta" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("healthy client received no delta")
		}
	}

	// The handler must exit within the 5s write deadline (plus scheduling
	// slack); poll the server registry so the test does not sit on a client
	// read timeout.
	closed := false
	pollDeadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(pollDeadline) {
		remaining := 0
		s.streams.Range(func(_, _ any) bool { remaining++; return true })
		if remaining == 1 { // only the healthy stream remains
			closed = true
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if !closed {
		_ = slow.SetReadDeadline(time.Now().Add(2 * time.Second))
		for i := 0; i < 3; i++ {
			var message map[string]any
			if e := slow.ReadJSON(&message); e != nil {
				closed = true
				break
			}
		}
	}
	if !closed {
		t.Fatal("slow client was not disconnected")
	}
	// Registry cardinality alone cannot identify which connection survived.
	// Confirm the healthy handler still answers after the slow one timed out.
	assertStreamPong(t, healthy)
}

func TestStreamDeliversLatestUnderConcurrentUpdates(t *testing.T) {
	s, httpServer, ids := streamTestServer(t, 1)
	id := ids[0]
	conn := dialStream(t, httpServer)
	defer conn.Close()
	_ = conn.SetReadDeadline(time.Now().Add(10 * time.Second))
	if e := conn.WriteJSON(streamCommand{Op: "subscribe", PointIDs: []string{id}}); e != nil {
		t.Fatal(e)
	}
	var snap map[string]any
	if e := conn.ReadJSON(&snap); e != nil || snap["op"] != "snapshot" {
		t.Fatalf("snapshot: %v %v", snap, e)
	}
	stop := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for n := 1; ; n++ {
			select {
			case <-stop:
				return
			default:
			}
			s.mu.Lock()
			s.values[id] = gin.H{"pointId": id, "value": n, "quality": "good", "receivedTime": time.Now().UTC().Format(time.RFC3339Nano)}
			s.mu.Unlock()
			time.Sleep(5 * time.Millisecond)
		}
	}()
	time.Sleep(200 * time.Millisecond)
	// Stop the concurrent writer before publishing the final value: otherwise a
	// write that already passed its select can overwrite 424242 and the stream
	// legitimately never observes it (flaky under -race scheduling).
	close(stop)
	wg.Wait()
	s.mu.Lock()
	s.values[id] = gin.H{"pointId": id, "value": 424242, "quality": "good", "receivedTime": time.Now().UTC().Format(time.RFC3339Nano)}
	s.mu.Unlock()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		var message map[string]any
		if e := conn.ReadJSON(&message); e != nil {
			t.Fatalf("stream read: %v", e)
		}
		if message["op"] != "delta" {
			continue
		}
		samples, _ := message["samples"].([]any)
		for _, raw := range samples {
			sample, _ := raw.(map[string]any)
			if sample["pointId"] == id && sample["value"] == float64(424242) {
				return
			}
		}
	}
	t.Fatal("final value under concurrent updates was not delivered")
}
