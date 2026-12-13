package transport

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"mini-scada/internal/collector"
	_ "modernc.org/sqlite"
)

func managementRegressionDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", ":memory:?_pragma=foreign_keys(1)")
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = db.Close() })
	ddl, err := os.ReadFile("../../migrations/001_init.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(strings.TrimPrefix(string(ddl), "\ufeff")); err != nil {
		t.Fatal(err)
	}
	return db
}

func TestCancelledRequestDoesNotStopCollectorAfterConfigurationCommit(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	var requests atomic.Int64
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			conn, e := listener.Accept()
			if e != nil {
				return
			}
			func() {
				defer conn.Close()
				_ = conn.SetDeadline(time.Now().Add(time.Second))
				request := make([]byte, 12)
				if _, e = io.ReadFull(conn, request); e != nil {
					return
				}
				if request[7] != 3 {
					return
				}
				if _, e = conn.Write([]byte{request[0], request[1], 0, 0, 0, 7, request[6], 3, 4, 0x42, 0x28, 0, 0}); e == nil {
					requests.Add(1)
				}
			}()
		}
	}()
	db := managementRegressionDB(t)
	host, portText, _ := net.SplitHostPort(listener.Addr().String())
	port, _ := strconv.Atoi(portText)
	options, _ := json.Marshal(map[string]any{"host": host, "port": port, "timeoutMs": 300})
	if _, err = db.Exec(`INSERT INTO connections(id,name,protocol,enabled,options_json,created_ms,updated_ms) VALUES('c','test','modbus_tcp',1,?,0,0)`, string(options)); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(`INSERT INTO points(id,connection_id,code,name,source_key,source_json,type,scan_ms,created_ms,updated_ms) VALUES('p','c','p','test','1/holding/0/float32/ABCD','{"unit":1,"area":"holding","address":0,"type":"float32","order":"ABCD"}','float32',100,0,0)`); err != nil {
		t.Fatal(err)
	}
	manager := collector.New()
	t.Cleanup(func() { manager.Close(); _ = listener.Close(); <-done })
	if err = manager.Sync(context.Background(), db); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) && manager.Latest([]string{"p"})[0].Quality != "good" {
		time.Sleep(10 * time.Millisecond)
	}
	if sample := manager.Latest([]string{"p"})[0]; sample.Quality != "good" || sample.Value != float32(42) {
		t.Fatalf("initial sample: %+v", sample)
	}
	// The update is committed before the HTTP request is disconnected. The
	// reconciliation must still run and must not cancel healthy workers.
	if _, err = db.Exec(`UPDATE points SET name='changed',version=version+1 WHERE id='p'`); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodPatch, "/api/v1/points/p", nil).WithContext(ctx)
	s := &server{db: db, collector: manager, values: map[string]gin.H{}}
	before := requests.Load()
	if !s.refreshCollector(c) {
		t.Fatalf("reconciliation failed with disconnected request: %d %s", w.Code, w.Body)
	}
	deadline = time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) && requests.Load() <= before {
		time.Sleep(10 * time.Millisecond)
	}
	if requests.Load() <= before {
		t.Fatal("collector stopped reading after request cancellation")
	}
	if sample := manager.Latest([]string{"p"})[0]; sample.Quality != "good" || sample.Value != float32(42) {
		t.Fatalf("sample after cancellation: %+v", sample)
	}
}

func TestManagementListPagination(t *testing.T) {
	db := managementRegressionDB(t)
	for i := 0; i < 23; i++ {
		id := fmt.Sprintf("c%02d", i)
		if _, e := db.Exec(`INSERT INTO connections(id,name,protocol,options_json,created_ms,updated_ms) VALUES(?,?,'simulator','{}',?,?)`, id, id, i, i); e != nil {
			t.Fatal(e)
		}
		if _, e := db.Exec(`INSERT INTO points(id,connection_id,code,name,source_key,source_json,type,created_ms,updated_ms) VALUES(?,?,?,?,?,'{"kind":"constant","value":1}','float64',?,?)`, fmt.Sprintf("p%02d", i), id, fmt.Sprintf("p%02d", i), "point", fmt.Sprintf("p%02d", i), i, i); e != nil {
			t.Fatal(e)
		}
	}
	if _, e := db.Exec(`INSERT INTO sessions(token_hash,csrf_hash,created_ms,expires_ms) VALUES(?,?,?,?)`, hash("token"), hash("csrf"), now(), now()+60000); e != nil {
		t.Fatal(e)
	}
	s := &server{db: db, attempts: map[string][]time.Time{}, values: map[string]gin.H{}}
	router := s.routes()
	type page struct {
		Data struct {
			Items []struct {
				ID string `json:"id"`
			} `json:"items"`
			Total    int `json:"total"`
			Page     int `json:"page"`
			PageSize int `json:"pageSize"`
		} `json:"data"`
	}
	call := func(path string) (int, page) {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, "http://localhost/api/v1"+path, nil)
		req.AddCookie(&http.Cookie{Name: "session", Value: "token"})
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		var result page
		if w.Code == 200 {
			if e := json.Unmarshal(w.Body.Bytes(), &result); e != nil {
				t.Fatal(e)
			}
		}
		return w.Code, result
	}
	for _, resource := range []string{"connections", "points"} {
		seen := map[string]bool{}
		for pageNo := 1; pageNo <= 4; pageNo++ {
			code, p := call(fmt.Sprintf("/%s?page=%d&pageSize=10", resource, pageNo))
			if code != 200 {
				t.Fatalf("%s page %d: status %d", resource, pageNo, code)
			}
			expected := 10
			if pageNo == 3 {
				expected = 3
			}
			if pageNo == 4 {
				expected = 0
			}
			if p.Data.Total != 23 || p.Data.Page != pageNo || p.Data.PageSize != 10 || len(p.Data.Items) != expected {
				t.Fatalf("%s page %d: %+v", resource, pageNo, p.Data)
			}
			for _, item := range p.Data.Items {
				if seen[item.ID] {
					t.Fatalf("%s repeats id %s", resource, item.ID)
				}
				seen[item.ID] = true
			}
		}
		if len(seen) != 23 {
			t.Fatalf("%s delivered %d distinct results", resource, len(seen))
		}
		for _, query := range []string{"?page=0", "?page=-1", "?page=abc", "?pageSize=0", "?pageSize=201"} {
			if code, _ := call("/" + resource + query); code != 400 {
				t.Fatalf("%s%s: expected 400, got %d", resource, query, code)
			}
		}
		if code, p := call("/" + resource); code != 200 || p.Data.Total != 23 || p.Data.Page != 1 || p.Data.PageSize != 20 || len(p.Data.Items) != 20 {
			t.Fatalf("%s default: %d %+v", resource, code, p.Data)
		}
	}
}
