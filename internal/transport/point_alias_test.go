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

func TestPointAliasEditAtomicVersioned(t *testing.T) {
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
	for _, id := range []string{"a", "b"} {
		if _, err = db.Exec(`INSERT INTO points(id,connection_id,code,name,source_key,source_json,type,enabled,created_ms,updated_ms) VALUES(?,'c',?,?,?,'{}','float64',0,0,0)`, id, id, id, id); err != nil {
			t.Fatal(err)
		}
	}
	if _, err = db.Exec(`INSERT INTO point_aliases(point_id,alias,normalized) VALUES('a','old','old'),('b','Mixed','mixed')`); err != nil {
		t.Fatal(err)
	}
	s := &server{db: db, values: map[string]gin.H{}}
	r := gin.New()
	r.GET("/points/:id", s.pointDetail)
	r.PATCH("/points/:id", s.editPoint)
	call := func(method, body string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(method, "/points/a", bytes.NewBufferString(body)))
		return w
	}
	w := call("PATCH", `{"expectedVersion":1,"name":"Changed","aliases":["Mixed"," mixed ","","MIXED"]}`)
	if w.Code != 200 {
		t.Fatalf("save: %d %s", w.Code, w.Body.String())
	}
	var got []string
	rows, err := db.Query(`SELECT alias || '=' || normalized FROM point_aliases WHERE point_id='a' ORDER BY alias`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var v string
		if err = rows.Scan(&v); err != nil {
			t.Fatal(err)
		}
		got = append(got, v)
	}
	rows.Close()
	if strings.Join(got, "|") != " mixed = mixed |MIXED=mixed|Mixed=mixed" {
		t.Fatalf("aliases: %#v", got)
	}
	w = call("GET", "")
	var detail struct {
		Data struct {
			Version int      `json:"version"`
			Aliases []string `json:"aliases"`
		} `json:"data"`
	}
	if err = json.Unmarshal(w.Body.Bytes(), &detail); err != nil || w.Code != 200 || detail.Data.Version != 2 || len(detail.Data.Aliases) != 3 {
		t.Fatalf("detail: %d %s %v", w.Code, w.Body.String(), err)
	}
	if w = call("PATCH", `{"expectedVersion":1,"name":"Lost","aliases":["lost"]}`); w.Code != 409 {
		t.Fatalf("stale save: %d %s", w.Code, w.Body.String())
	}
	if w = call("PATCH", `{"expectedVersion":2,"aliases":["x","x"]}`); w.Code != 400 {
		t.Fatalf("duplicate: %d %s", w.Code, w.Body.String())
	}
	if w = call("PATCH", `{"expectedVersion":2,"aliases":["`+strings.Repeat("x", 257)+`"]}`); w.Code != 400 {
		t.Fatalf("length: %d %s", w.Code, w.Body.String())
	}
	if _, err = db.Exec(`CREATE TRIGGER reject_alias BEFORE INSERT ON point_aliases WHEN NEW.alias='fail' BEGIN SELECT RAISE(ABORT,'rejected'); END`); err != nil {
		t.Fatal(err)
	}
	if w = call("PATCH", `{"expectedVersion":2,"name":"Rollback","aliases":["ok","fail"]}`); w.Code != 500 {
		t.Fatalf("failure: %d %s", w.Code, w.Body.String())
	}
	var name string
	var version, count int
	if err = db.QueryRow(`SELECT name,version,(SELECT COUNT(*) FROM point_aliases WHERE point_id='a') FROM points WHERE id='a'`).Scan(&name, &version, &count); err != nil || name != "Changed" || version != 2 || count != 3 {
		t.Fatalf("rollback: %s %d %d %v", name, version, count, err)
	}
	if w = call("PATCH", `{"expectedVersion":2,"aliases":[]}`); w.Code != 200 {
		t.Fatalf("clear: %d %s", w.Code, w.Body.String())
	}
	if err = db.QueryRow(`SELECT COUNT(*) FROM point_aliases WHERE point_id='b'`).Scan(&count); err != nil || count != 1 {
		t.Fatalf("other point: %d %v", count, err)
	}
}

func TestPointAliasValidationLimit(t *testing.T) {
	aliases := make([]string, 101)
	for i := range aliases {
		aliases[i] = strings.Repeat("a", i+1)
	}
	if _, err := cleanPointAliases(aliases, false); err == nil {
		t.Fatal("accepted 101 aliases")
	}
	got, err := cleanPointAliases([]string{" x ", "", "X"}, true)
	if err != nil || strings.Join(got, ",") != "x,X" {
		t.Fatalf("legacy trimming: %#v %v", got, err)
	}
}
