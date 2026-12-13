package transport

import (
	"bytes"
	"database/sql"
	"io"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	_ "modernc.org/sqlite"
)

func TestBatchPointsAtomicAndVersioned(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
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
	if _, err = db.Exec(`INSERT INTO connections(id,name,protocol,options_json,created_ms,updated_ms) VALUES('c','c','simulator','{}',0,0)`); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"a", "b"} {
		if _, err = db.Exec(`INSERT INTO points(id,connection_id,code,name,source_key,source_json,type,created_ms,updated_ms) VALUES(?,'c',?,?,?,'{}','float64',0,0)`, id, id, id, id); err != nil {
			t.Fatal(err)
		}
	}
	s := &server{db: db, values: map[string]gin.H{}}
	r := gin.New()
	r.POST("/batch", s.batchPoints)
	call := func(body string) int {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest("POST", "/batch", bytes.NewBufferString(body)))
		return w.Code
	}
	if code := call(`{"points":[{"id":"a","version":1},{"id":"b","version":2}],"enabled":false}`); code != 409 {
		t.Fatalf("conflict: %d", code)
	}
	var enabled, version int
	if err = db.QueryRow(`SELECT enabled,version FROM points WHERE id='a'`).Scan(&enabled, &version); err != nil || enabled != 1 || version != 1 {
		t.Fatalf("partial update: %d %d %v", enabled, version, err)
	}
	if code := call(`{"points":[{"id":"a","version":1},{"id":"b","version":1}],"enabled":false,"historyMode":"change","historyMs":500}`); code != 200 {
		t.Fatalf("update: %d", code)
	}
	var mode string
	var interval int
	if err = db.QueryRow(`SELECT enabled,version,history_mode,history_ms FROM points WHERE id='b'`).Scan(&enabled, &version, &mode, &interval); err != nil || enabled != 0 || version != 2 || mode != "change" || interval != 500 {
		t.Fatalf("update: %d %d %s %d %v", enabled, version, mode, interval, err)
	}
	if code := call(`{"points":[{"id":"a","version":2},{"id":"a","version":2}],"enabled":true}`); code != 400 {
		t.Fatalf("duplicates: %d", code)
	}
	if code := call(`{"points":[{"id":"a","version":2}],"historyMs":0}`); code != 400 {
		t.Fatalf("invalid interval: %d", code)
	}
}

type waitingBody struct {
	entered chan struct{}
	reader  *io.PipeReader
}

func (b *waitingBody) Read(p []byte) (int, error) {
	select {
	case <-b.entered:
	default:
		close(b.entered)
	}
	return b.reader.Read(p)
}
func (b *waitingBody) Close() error { return b.reader.Close() }

func TestConfigurationBodyDoesNotHoldLifecycleLock(t *testing.T) {
	for _, handler := range []func(*server, *gin.Context){(*server).batchPoints, (*server).editPoint, (*server).editConnection} {
		s := &server{}
		r := gin.New()
		r.POST("/", func(c *gin.Context) { handler(s, c) })
		reader, writer := io.Pipe()
		body := &waitingBody{entered: make(chan struct{}), reader: reader}
		req := httptest.NewRequest("POST", "/", nil)
		req.Body = body
		done := make(chan struct{})
		go func() { r.ServeHTTP(httptest.NewRecorder(), req); close(done) }()
		select {
		case <-body.entered:
		case <-time.After(time.Second):
			t.Fatal("body read did not start")
		}
		if !s.lifecycleMu.TryLock() {
			writer.Close()
			<-done
			t.Fatal("slow body holds lifecycle lock")
		}
		s.lifecycleMu.Unlock()
		writer.Close()
		<-done
	}
}
