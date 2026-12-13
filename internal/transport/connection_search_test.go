package transport

import (
	"database/sql"
	"encoding/json"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	_ "modernc.org/sqlite"
)

func TestConnectionSearchPaginationAndLiteralWildcards(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	_, err = db.Exec(`CREATE TABLE connections(id TEXT,name TEXT,group_name TEXT,description TEXT,enabled INTEGER,protocol TEXT,version INTEGER,created_ms INTEGER);
		INSERT INTO connections VALUES
		('a','Pump A','Group 1','主泵',0,'simulator',1,1),
		('b','Valve B','Group 2','备用',0,'modbus_tcp',1,2),
		('c','泵 中文','小组','说明 %_',0,'simulator',1,3),
		('d','Z%_003','组','x',0,'simulator',1,4)`)
	if err != nil {
		t.Fatal(err)
	}
	gin.SetMode(gin.TestMode)
	r := gin.New()
	s := &server{db: db}
	r.GET("/connections", s.connections)
	call := func(query string) (int, gin.H) {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest("GET", "/connections"+query, nil))
		var body gin.H
		_ = json.Unmarshal(w.Body.Bytes(), &body)
		return w.Code, body
	}
	total := func(body gin.H) int {
		data, _ := body["data"].(map[string]any)
		n, _ := data["total"].(float64)
		return int(n)
	}
	status, body := call("")
	if status != 200 || total(body) != 4 {
		t.Fatalf("all: %d %+v", status, body)
	}
	if status, body = call("?q=" + url.QueryEscape("泵")); status != 200 || total(body) != 2 {
		t.Fatalf("chinese search: %d %+v", status, body)
	}
	if status, body = call("?q=" + url.QueryEscape("group 2")); status != 200 || total(body) != 1 {
		t.Fatalf("group search: %d %+v", status, body)
	}
	// % and _ are literal: only the row that actually contains them matches.
	if status, body = call("?q=" + url.QueryEscape("%")); status != 200 || total(body) != 2 {
		t.Fatalf("literal percent: %d %+v", status, body)
	}
	if status, body = call("?q=" + url.QueryEscape("Z%_003")); status != 200 || total(body) != 1 {
		t.Fatalf("literal wildcard name: %d %+v", status, body)
	}
	// Filtered totals drive pagination correctly.
	status, body = call("?q=" + url.QueryEscape("泵") + "&page=2&pageSize=1")
	if status != 200 || total(body) != 2 {
		t.Fatalf("filtered pagination: %d %+v", status, body)
	}
	data, _ := body["data"].(map[string]any)
	items, _ := data["items"].([]any)
	if len(items) != 1 {
		t.Fatalf("page items: %+v", data)
	}
	for _, query := range []string{"?q=a&q=b", "?q=" + url.QueryEscape(strings.Repeat("a", 121)), "?q=%00"} {
		if status, body = call(query); status != 400 {
			t.Fatalf("invalid query %q: %d %+v", query, status, body)
		}
	}
}
