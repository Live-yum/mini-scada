package transport

import (
	"database/sql"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

func TestCreateConnectionStoresSelectedGroup(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	_, err = db.Exec(`CREATE TABLE connections(id TEXT PRIMARY KEY,name TEXT UNIQUE,group_name TEXT,protocol TEXT,description TEXT,enabled INTEGER NOT NULL DEFAULT 0,version INTEGER NOT NULL DEFAULT 1,
options_json TEXT,secret_blob BLOB,created_ms INTEGER,updated_ms INTEGER)`)
	if err != nil {
		t.Fatal(err)
	}
	r := gin.New()
	srv := &server{db: db}
	r.POST("/connections", srv.createConnection)
	r.GET("/connections", srv.connections)
	post := func(body string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		req := httptest.NewRequest("POST", "/connections", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		r.ServeHTTP(w, req)
		return w
	}
	if got := post(`{"name":"test","protocol":"simulator","groupName":"  工艺分组  ","options":{}}`); got.Code != 200 {
		t.Fatalf("status %d: %s", got.Code, got.Body)
	}
	var group string
	if err := db.QueryRow("SELECT group_name FROM connections WHERE name=?", "test").Scan(&group); err != nil || group != "工艺分组" {
		t.Fatalf("group %q: %v", group, err)
	}
	list := httptest.NewRecorder()
	r.ServeHTTP(list, httptest.NewRequest("GET", "/connections?q=%E5%88%86%E7%BB%84", nil))
	if list.Code != 200 || !strings.Contains(list.Body.String(), `"groupName":"工艺分组"`) {
		t.Fatalf("group was dropped from list response: %d %s", list.Code, list.Body)
	}
	for _, invalid := range []string{strings.Repeat("x", 121), `invalid\u0000name`} {
		got := post(`{"name":"not-created","protocol":"simulator","groupName":"` + invalid + `","options":{}}`)
		if got.Code != 400 || (strings.Contains(invalid, "\\u0000") && !strings.Contains(got.Body.String(), "groupName")) {
			t.Fatalf("invalid group status %d: %s", got.Code, got.Body)
		}
	}
}
