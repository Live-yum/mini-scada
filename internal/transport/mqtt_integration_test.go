package transport

import (
	"bytes"
	"database/sql"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"mini-scada/internal/collector"
	_ "modernc.org/sqlite"
)

func mqttPacket(c net.Conn) (byte, []byte, error) {
	h := make([]byte, 1)
	remaining, mul := 0, 1
	for i := 0; i < 4; i++ {
		if _, e := io.ReadFull(c, h); e != nil {
			return 0, nil, e
		}
		remaining += int(h[0]&127) * mul
		if h[0]&128 == 0 {
			break
		}
		mul *= 128
	}
	if remaining > 1024*1024 {
		return 0, nil, fmt.Errorf("oversize")
	}
	payload := make([]byte, remaining)
	_, e := io.ReadFull(c, payload)
	return h[0], payload, e
}

func TestMQTTHTTPCollectionLifecycle(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	drop := make(chan struct{})
	brokerErr := make(chan error, 1)
	go func() {
		c, e := listener.Accept()
		if e != nil {
			brokerErr <- e
			return
		}
		defer c.Close()
		h := make([]byte, 1)
		if _, e = io.ReadFull(c, h); e != nil || h[0]>>4 != 1 {
			brokerErr <- fmt.Errorf("invalid CONNECT %x %v", h, e)
			return
		}
		if _, _, e = mqttPacket(c); e != nil {
			brokerErr <- e
			return
		}
		if _, e = c.Write([]byte{0x20, 2, 0, 0}); e != nil {
			brokerErr <- e
			return
		}
		if _, e = io.ReadFull(c, h); e != nil || h[0]>>4 != 8 {
			brokerErr <- fmt.Errorf("invalid SUBSCRIBE %x %v", h, e)
			return
		}
		_, sub, e := mqttPacket(c)
		if e != nil || len(sub) < 2 {
			brokerErr <- fmt.Errorf("bad subscribe: %v", e)
			return
		}
		if _, e = c.Write([]byte{0x90, 3, sub[0], sub[1], 0}); e != nil {
			brokerErr <- e
			return
		}
		topic := []byte("test/temperature")
		payload := []byte(`{"measurement":{"value":42.5}}`)
		frame := []byte{0x30, byte(2 + len(topic) + len(payload)), 0, 0}
		binary.BigEndian.PutUint16(frame[2:], uint16(len(topic)))
		frame = append(frame, topic...)
		frame = append(frame, payload...)
		if _, e = c.Write(frame); e != nil {
			brokerErr <- e
			return
		}
		<-drop
		brokerErr <- nil
	}()
	db, err := sql.Open("sqlite", "file:mqtt-http?mode=memory&cache=shared&_pragma=foreign_keys(1)")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	migration, err := os.ReadFile("../../migrations/001_init.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(strings.TrimPrefix(string(migration), "\ufeff")); err != nil {
		t.Fatal(err)
	}
	manager := collector.New()
	defer manager.Close()
	s := &server{db: db, attempts: map[string][]time.Time{}, values: map[string]gin.H{}, collector: manager}
	router := s.routes()
	var cookie *http.Cookie
	csrf := ""
	request := func(method, path string, body any) *httptest.ResponseRecorder {
		b, _ := json.Marshal(body)
		req := httptest.NewRequest(method, "http://localhost/api/v1"+path, bytes.NewReader(b))
		req.RemoteAddr = "127.0.0.1:1234"
		req.Header.Set("Content-Type", "application/json")
		if cookie != nil {
			req.AddCookie(cookie)
		}
		if csrf != "" {
			req.Header.Set("X-CSRF-Token", csrf)
		}
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		return w
	}
	expect := func(w *httptest.ResponseRecorder) {
		t.Helper()
		if w.Code != 200 {
			t.Fatalf("API %d: %s", w.Code, w.Body)
		}
	}
	creds := map[string]string{"username": "admin", "password": "a long test password"}
	expect(request("POST", "/auth/setup", creds))
	w := request("POST", "/auth/login", creds)
	expect(w)
	cookie = w.Result().Cookies()[0]
	var auth struct {
		Data struct {
			CSRF string `json:"csrfToken"`
		} `json:"data"`
	}
	if err = json.Unmarshal(w.Body.Bytes(), &auth); err != nil {
		t.Fatal(err)
	}
	csrf = auth.Data.CSRF
	opts := map[string]any{"broker": "tcp://" + listener.Addr().String(), "timeoutMs": 1000, "qos": 0}
	w = request("POST", "/connections", map[string]any{"name": "rejected", "protocol": "mqtt", "options": opts})
	if w.Code != 400 {
		t.Fatalf("plaintext accepted: %d", w.Code)
	}
	opts["allowInsecure"] = true
	opts["password"] = "secret"
	w = request("POST", "/connections", map[string]any{"name": "rejected", "protocol": "mqtt", "options": opts})
	if w.Code != 400 {
		t.Fatalf("credentials accepted: %d", w.Code)
	}
	delete(opts, "password")
	w = request("POST", "/connections", map[string]any{"name": "mqtt test", "protocol": "mqtt", "options": opts})
	expect(w)
	var conn struct {
		Data struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err = json.Unmarshal(w.Body.Bytes(), &conn); err != nil {
		t.Fatal(err)
	}
	w = request("POST", "/points", map[string]any{"connectionId": conn.Data.ID, "code": "mqtt-1", "name": "temperature", "type": "float64", "source": map[string]any{"topic": "test/temperature", "jsonPath": "measurement.value"}})
	expect(w)
	var point struct {
		Data struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err = json.Unmarshal(w.Body.Bytes(), &point); err != nil {
		t.Fatal(err)
	}
	expect(request("POST", "/connections/"+conn.Data.ID+"/start", map[string]any{}))
	latest := func() map[string]any {
		t.Helper()
		w := request("POST", "/values/latest", map[string]any{"pointIds": []string{point.Data.ID}})
		expect(w)
		var result struct {
			Data struct {
				Items []map[string]any `json:"items"`
			} `json:"data"`
		}
		if e := json.Unmarshal(w.Body.Bytes(), &result); e != nil || len(result.Data.Items) != 1 {
			t.Fatalf("bad latest: %s", w.Body)
		}
		return result.Data.Items[0]
	}
	wait := func(quality string) map[string]any {
		t.Helper()
		until := time.Now().Add(5 * time.Second)
		for time.Now().Before(until) {
			select {
			case e := <-brokerErr:
				t.Fatalf("broker failed: %v", e)
			default:
			}
			v := latest()
			if v["quality"] == quality {
				return v
			}
			time.Sleep(20 * time.Millisecond)
		}
		t.Fatalf("missing %s: %v", quality, latest())
		return nil
	}
	if v := wait("good"); v["value"] != 42.5 {
		t.Fatalf("value: %v", v)
	}
	close(drop)
	if e := <-brokerErr; e != nil {
		t.Fatal(e)
	}
	if v := wait("bad"); v["value"] != nil {
		t.Fatalf("bad value: %v", v)
	}
	expect(request("POST", "/connections/"+conn.Data.ID+"/stop", map[string]any{}))
	wait("unknown")
}
