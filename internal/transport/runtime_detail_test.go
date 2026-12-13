package transport

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	_ "modernc.org/sqlite"
)

func TestRuntimePointDetailScopesPublishedObject(t *testing.T) {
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
		`CREATE TABLE sessions(token_hash TEXT,csrf_hash TEXT,expires_ms INTEGER)`,
		`INSERT INTO screens VALUES('one','aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa'),('two','bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb')`,
		`INSERT INTO points VALUES('11111111111111111111111111111111','p1','Allowed','float64','V',0),('22222222222222222222222222222222','p2','Other','bool','',0),('33333333333333333333333333333333','p3','Archived','text','',1)`,
		`INSERT INTO version_bindings VALUES('aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa','single','text','11111111111111111111111111111111'),('aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa','single','fill','11111111111111111111111111111111'),('aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa','many','text','11111111111111111111111111111111'),('aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa','many','visible','22222222222222222222222222222222'),('aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa','action','action:history','22222222222222222222222222222222'),('aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa','archived','text','33333333333333333333333333333333'),('bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb','private','text','22222222222222222222222222222222')`,
	} {
		if _, err = db.Exec(statement); err != nil {
			t.Fatal(err)
		}
	}
	pointID := "11111111111111111111111111111111"
	s := &server{db: db, values: map[string]gin.H{pointID: {"pointId": pointID, "quality": "good", "value": 12.5, "receivedTime": "2026-12-06T00:00:00Z", "password": "do-not-expose", "rawQuality": "do-not-expose"}}}
	unauthenticated := httptest.NewRecorder()
	s.routes().ServeHTTP(unauthenticated, httptest.NewRequest("GET", "http://localhost/api/v1/runtime/one/point?version=aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa&objectId=single", nil))
	if unauthenticated.Code != 401 {
		t.Fatalf("anonymous: %d", unauthenticated.Code)
	}
	if _, err = db.Exec(`INSERT INTO sessions VALUES(?,?,?)`, hash("test-session"), hash("test-csrf"), now()+60000); err != nil {
		t.Fatal(err)
	}
	authenticated := httptest.NewRecorder()
	req := httptest.NewRequest("GET", "http://localhost/api/v1/runtime/one/point?version=aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa&objectId=single", nil)
	req.AddCookie(&http.Cookie{Name: "session", Value: "test-session"})
	s.routes().ServeHTTP(authenticated, req)
	if authenticated.Code != 200 || !strings.Contains(authenticated.Body.String(), `"id":"`+pointID+`"`) {
		t.Fatalf("authenticated: %d %s", authenticated.Code, authenticated.Body)
	}
	r := gin.New()
	RegisterRuntime(r.Group("/api/v1"), s)
	call := func(query string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest("GET", "/api/v1/runtime/one/point?"+query, nil))
		return w
	}
	query := "version=aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa&objectId="
	w := call(query + "single")
	if w.Code != 200 || w.Header().Get("Cache-Control") != "private, no-store" || strings.Contains(w.Body.String(), "do-not-expose") || strings.Contains(w.Body.String(), "Other") {
		t.Fatalf("detail: %d %s", w.Code, w.Body)
	}
	var got struct {
		Data struct {
			Point struct {
				ID string `json:"id"`
			} `json:"point"`
			Sample struct {
				Value   float64 `json:"value"`
				Quality string  `json:"quality"`
			} `json:"sample"`
		} `json:"data"`
	}
	if err = json.Unmarshal(w.Body.Bytes(), &got); err != nil || got.Data.Point.ID != pointID || got.Data.Sample.Value != 12.5 || got.Data.Sample.Quality != "good" {
		t.Fatalf("response: %s %v", w.Body, err)
	}
	for _, tc := range []struct {
		query  string
		status int
	}{
		{query + "action", 404}, {query + "private", 404}, {query + "archived", 404}, {query + "missing", 404}, {query + "many", 409},
		{"version=bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb&objectId=single", 409},
		{query + "single&pointId=22222222222222222222222222222222", 400},
		{query + "single&version=aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", 400},
	} {
		if w = call(tc.query); w.Code != tc.status {
			t.Fatalf("%q: %d %s", tc.query, w.Code, w.Body)
		}
	}
	_, err = queryRuntimePoint(context.Background(), db, "one", "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", "single", func(string) gin.H {
		if _, e := db.Exec(`UPDATE screens SET published_version_id='bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb' WHERE slug='one'`); e != nil {
			t.Fatal(e)
		}
		return gin.H{"quality": "good", "value": 12.5, "receivedTime": "2026-12-06T00:00:00Z"}
	})
	if !errors.Is(err, errRuntimeSceneChanged) {
		t.Fatalf("version changed during read: %v", err)
	}
}

func TestRuntimeDetailSampleRejectsUnsafeValues(t *testing.T) {
	for _, tc := range []struct {
		typ    string
		sample gin.H
	}{
		{"bool", gin.H{"quality": "good", "value": "true", "receivedTime": "2026-12-06T00:00:00Z"}},
		{"int64", gin.H{"quality": "good", "value": "9223372036854775808", "receivedTime": "2026-12-06T00:00:00Z"}},
		{"float64", gin.H{"quality": "good", "value": 1.0, "receivedTime": "invalid"}},
		{"float64", gin.H{"quality": "bad", "value": 1.0}},
	} {
		out := safeRuntimeDetailSample("p", tc.typ, tc.sample)
		if out["quality"] == "good" || out["value"] != nil {
			t.Fatalf("unsafe sample: %#v", out)
		}
	}
	out := safeRuntimeDetailSample("p", "int64", gin.H{"quality": "good", "value": "9223372036854775807", "receivedTime": "2026-12-06T00:00:00Z"})
	if out["quality"] != "good" || out["value"] != "9223372036854775807" {
		t.Fatalf("int64: %#v", out)
	}
}
