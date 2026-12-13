package transport

import (
	"database/sql"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	_ "modernc.org/sqlite"
)

func TestRuntimeActionPopupScopesPublishedActionBinding(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	for _, statement := range []string{
		`CREATE TABLE screens(slug TEXT,published_version_id TEXT)`,
		`CREATE TABLE version_bindings(version_id TEXT,object_id TEXT,property TEXT,point_id TEXT)`,
		`CREATE TABLE points(id TEXT,code TEXT,name TEXT,type TEXT,unit TEXT,archived INTEGER)`,
		`INSERT INTO screens VALUES('one','aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa')`,
		`INSERT INTO points VALUES('22222222222222222222222222222222','p2','运行','bool','',0),('33333333333333333333333333333333','p3','备件','float64','V',0)`,
		`INSERT INTO version_bindings VALUES
		('aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa','popup','action:popup','22222222222222222222222222222222'),
		('aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa','popup','action:history','33333333333333333333333333333333'),
		('aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa','popupmany','action:popup','22222222222222222222222222222222'),
		('aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa','popupmany','action:popup','33333333333333333333333333333333')`,
	} {
		if _, err = db.Exec(statement); err != nil {
			t.Fatal(err)
		}
	}
	s := &server{db: db, values: map[string]gin.H{"22222222222222222222222222222222": {"pointId": "22222222222222222222222222222222", "quality": "good", "value": true, "receivedTime": "2026-12-06T00:00:00Z", "rawQuality": "do-not-expose"}}}
	gin.SetMode(gin.TestMode)
	r := gin.New()
	RegisterRuntime(r.Group("/api/v1"), s)
	query := "/api/v1/runtime/one/point?version=aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa&objectId=popup&action=popup"
	call := func(path string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		return w
	}
	w := call(query)
	if w.Code != 200 || strings.Contains(w.Body.String(), "do-not-expose") {
		t.Fatalf("popup: %d %s", w.Code, w.Body)
	}
	var parsed struct {
		Data struct {
			VersionID string              `json:"versionId"`
			Point     struct{ ID string } `json:"point"`
			Sample    struct {
				Value   bool   `json:"value"`
				Quality string `json:"quality"`
			} `json:"sample"`
		} `json:"data"`
	}
	if err = json.Unmarshal(w.Body.Bytes(), &parsed); err != nil || parsed.Data.Point.ID != "22222222222222222222222222222222" || !parsed.Data.Sample.Value || parsed.Data.Sample.Quality != "good" {
		t.Fatalf("popup payload: %s %v", w.Body, err)
	}
	for _, tc := range []struct {
		path   string
		status int
	}{
		{strings.Replace(query, "action=popup", "action=history", 1), 200},
		{"/api/v1/runtime/one/point?version=aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa&objectId=popup", 404},
		{"/api/v1/runtime/one/point?version=aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa&objectId=popupmany&action=popup", 409},
		{strings.Replace(query, "action=popup", "action=hover", 1), 400},
		{query + "&action=popup", 400},
		{"/api/v1/runtime/one/point?version=aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa&objectId=popup&action=", 400},
	} {
		if w = call(tc.path); w.Code != tc.status {
			t.Fatalf("%q: %d %s", tc.path, w.Code, w.Body)
		}
	}
}
