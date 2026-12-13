package transport

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	_ "modernc.org/sqlite"
)

func TestInspectBindingPointsReturnsOnlyActiveMetadata(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	ddl, err := os.ReadFile("../../migrations/001_init.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(strings.TrimPrefix(string(ddl), "\ufeff")); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(`INSERT INTO connections(id,name,protocol,options_json,enabled,created_ms,updated_ms) VALUES('c','c','simulator','{}',0,0,0)`); err != nil {
		t.Fatal(err)
	}
	active, archived, disabled := strings.Repeat("a", 32), strings.Repeat("b", 32), strings.Repeat("c", 32)
	for i, id := range []string{active, archived, disabled} {
		if _, err := db.Exec(`INSERT INTO points(id,connection_id,code,name,source_key,source_json,type,enabled,archived,created_ms,updated_ms)
VALUES(?,'c',?,?,?,'{}','float64',?,?,0,0)`, id, id, id, id, i != 2, i == 1); err != nil {
			t.Fatal(err)
		}
	}
	r := gin.New()
	r.POST("/points/inspect", (&server{db: db}).inspectBindingPoints)
	send := func(ids []string) *httptest.ResponseRecorder {
		b, err := json.Marshal(map[string][]string{"pointIds": ids})
		if err != nil {
			t.Fatal(err)
		}
		w := httptest.NewRecorder()
		req := httptest.NewRequest("POST", "/points/inspect", bytes.NewReader(b))
		req.Header.Set("Content-Type", "application/json")
		r.ServeHTTP(w, req)
		return w
	}
	w := send([]string{archived, active, active, disabled, strings.Repeat("d", 32)})
	var response struct {
		Data struct {
			Items []map[string]any `json:"items"`
		} `json:"data"`
	}
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &response) != nil || len(response.Data.Items) != 2 {
		t.Fatalf("lookup: %d %s", w.Code, w.Body)
	}
	for _, item := range response.Data.Items {
		id, _ := item["id"].(string)
		if len(item) != 4 || (id != active && id != disabled) || item["name"] != id || item["code"] != id || item["enabled"] != (id == active) {
			t.Fatalf("unexpected point metadata: %#v", item)
		}
	}
	if invalid := send([]string{"malformed"}); invalid.Code != 400 {
		t.Fatalf("malformed: %d", invalid.Code)
	}
	limited := make([]string, maxBindingPointInspect+1)
	for i := range limited {
		limited[i] = active
	}
	if over := send(limited); over.Code != 400 {
		t.Fatalf("oversized request: %d", over.Code)
	}
}
