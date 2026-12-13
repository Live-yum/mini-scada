package transport

import (
	"database/sql"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	_ "modernc.org/sqlite"
)

func TestRuntimeValuesPublishedBindingsOnly(t *testing.T) {
	db, err := sql.Open("sqlite", "file:runtime-test?mode=memory&cache=shared")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	for _, q := range []string{
		`CREATE TABLE screens(slug TEXT, published_version_id TEXT)`,
		`CREATE TABLE version_bindings(version_id TEXT, object_id TEXT, property TEXT, point_id TEXT)`,
		`INSERT INTO screens VALUES('screen','aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa')`,
		`INSERT INTO version_bindings VALUES('aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa','obj','text','shown')`,
		`INSERT INTO version_bindings VALUES('aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa','obj','action:history','action')`,
		`INSERT INTO version_bindings VALUES('bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb','obj','text','other')`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	s := &server{db: db, values: map[string]gin.H{"shown": {"pointId": "shown", "value": 5, "quality": "good"}, "action": {"pointId": "action", "value": 6, "quality": "good"}, "other": {"pointId": "other", "value": 7, "quality": "good"}}}
	unauthenticated := httptest.NewRecorder()
	s.routes().ServeHTTP(unauthenticated, httptest.NewRequest("GET", "http://localhost/api/v1/runtime/screen/values?version=aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", nil))
	if unauthenticated.Code != 401 {
		t.Fatalf("anonymous runtime: %d", unauthenticated.Code)
	}
	router := gin.New()
	RegisterRuntime(router.Group("/api/v1"), s)
	call := func(version string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		router.ServeHTTP(w, httptest.NewRequest("GET", "/api/v1/runtime/screen/values?version="+version+"&pointId=other", nil))
		return w
	}
	a, b := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	w := call(a)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"pointId":"shown"`) || strings.Contains(w.Body.String(), `"pointId":"other"`) || strings.Contains(w.Body.String(), `"pointId":"action"`) {
		t.Fatalf("unexpected response: %d %s", w.Code, w.Body)
	}
	if w = call(b); w.Code != 409 {
		t.Fatalf("unpublished version: %d %s", w.Code, w.Body)
	}
	if _, err = db.Exec(`UPDATE screens SET published_version_id=? WHERE slug='screen'`, b); err != nil {
		t.Fatal(err)
	}
	if w = call(a); w.Code != 409 {
		t.Fatalf("old version: %d %s", w.Code, w.Body)
	}
	if w = call(b); w.Code != 200 || !strings.Contains(w.Body.String(), `"pointId":"other"`) || strings.Contains(w.Body.String(), `"pointId":"shown"`) {
		t.Fatalf("new version: %d %s", w.Code, w.Body)
	}
	if _, err = db.Exec(`UPDATE screens SET published_version_id=NULL`); err != nil {
		t.Fatal(err)
	}
	if w = call(b); w.Code != 409 {
		t.Fatalf("unpublished: %d %s", w.Code, w.Body)
	}
}
