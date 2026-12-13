package transport

import (
	"context"
	"database/sql"
	"errors"
	"mini-scada/internal/historian"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	_ "modernc.org/sqlite"
)

type runtimeHistoryFake func(context.Context, string, string, int64, int64, int) ([]historian.Sample, bool, error)

func (f runtimeHistoryFake) Query(ctx context.Context, id, typ string, start, end int64, limit int) ([]historian.Sample, bool, error) {
	return f(ctx, id, typ, start, end, limit)
}

func TestRuntimeHistoryIsScopedToPublishedObject(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	for _, statement := range []string{
		`CREATE TABLE screens(slug TEXT,published_version_id TEXT,version INTEGER)`,
		`CREATE TABLE version_bindings(version_id TEXT,object_id TEXT,property TEXT,point_id TEXT)`,
		`CREATE TABLE points(id TEXT,code TEXT,name TEXT,type TEXT,unit TEXT,archived INTEGER,version INTEGER)`,
		`CREATE TABLE sessions(token_hash TEXT,csrf_hash TEXT,expires_ms INTEGER)`,
		`INSERT INTO screens VALUES('one','aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa',1)`,
		`INSERT INTO points VALUES('11111111111111111111111111111111','p1','Allowed','float64','V',0,1),('22222222222222222222222222222222','p2','Other','bool','',0,1)`,
		`INSERT INTO version_bindings VALUES('aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa','single','text','11111111111111111111111111111111'),('aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa','action','action:history','22222222222222222222222222222222'),('aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa','many','text','11111111111111111111111111111111'),('aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa','many','visible','22222222222222222222222222222222')`,
	} {
		if _, err = db.Exec(statement); err != nil {
			t.Fatal(err)
		}
	}
	const id = "11111111111111111111111111111111"
	const version = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	calls := 0
	var during func()
	reader := runtimeHistoryFake(func(_ context.Context, point, typ string, start, end int64, limit int) ([]historian.Sample, bool, error) {
		calls++
		if point != id || typ != "float64" || end-start != time.Hour.Milliseconds() || limit != 200 {
			t.Fatalf("bad query: %s %s %d %d", point, typ, end-start, limit)
		}
		if during != nil {
			during()
		}
		return []historian.Sample{
			{PointID: id, Type: typ, TimeMS: start, Quality: "good", Value: float32(2.5), RawQuality: "secret"},
			{PointID: id, Type: typ, TimeMS: start + 1, Quality: "stale", Value: 99.0},
			{PointID: id, Type: typ, TimeMS: start + 2, Quality: "uncertain", Value: float32(7.5)},
		}, false, nil
	})
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.GET("/runtime/:slug/history", func(c *gin.Context) { serveRuntimeHistory(c, db, reader) })
	call := func(query string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest("GET", "/runtime/one/history?"+query, nil))
		return w
	}
	query := "version=" + version + "&objectId="
	w := call(query + "single")
	if w.Code != 200 || w.Header().Get("Cache-Control") != "private, no-store" || !strings.Contains(w.Body.String(), `"value":2.5`) || !strings.Contains(w.Body.String(), `"quality":"stale","timeMs":`) || strings.Contains(w.Body.String(), "secret") || strings.Contains(w.Body.String(), `"value":99`) {
		t.Fatalf("history: %d %s", w.Code, w.Body)
	}
	// An uncertain sample keeps its live value; it must not be nulled in history.
	if !strings.Contains(w.Body.String(), `"quality":"uncertain"`) || !strings.Contains(w.Body.String(), `"value":7.5`) {
		t.Fatalf("uncertain value: %s", w.Body)
	}
	for _, tc := range []struct {
		query  string
		status int
	}{
		{query + "single&pointId=22222222222222222222222222222222", 400}, {query + "action", 404}, {query + "missing", 404}, {query + "many", 409}, {"version=bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb&objectId=single", 409}, {query + "single&version=" + version, 400},
	} {
		before := calls
		w = call(tc.query)
		if w.Code != tc.status || calls != before {
			t.Fatalf("%q: %d %s", tc.query, w.Code, w.Body)
		}
	}
	for name, mutation := range map[string]string{
		"switched away and back":     `UPDATE screens SET published_version_id='bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb',version=version+1 WHERE slug='one'; UPDATE screens SET published_version_id='aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa',version=version+1 WHERE slug='one'`,
		"archived":                   `UPDATE points SET archived=1 WHERE id='11111111111111111111111111111111'`,
		"type changed":               `UPDATE points SET type='bool' WHERE id='11111111111111111111111111111111'`,
		"point changed and restored": `UPDATE points SET type='bool',version=version+1 WHERE id='11111111111111111111111111111111'; UPDATE points SET type='float64',version=version+1 WHERE id='11111111111111111111111111111111'`,
	} {
		t.Run(name, func(t *testing.T) {
			during = func() {
				if _, e := db.Exec(mutation); e != nil {
					t.Fatal(e)
				}
			}
			w = call(query + "single")
			if w.Code != 409 && w.Code != 404 {
				t.Fatalf("version or point changed: %d %s", w.Code, w.Body)
			}
			if strings.Contains(w.Body.String(), `"value":2.5`) {
				t.Fatal("stale history leaked")
			}
			during = nil
			if _, e := db.Exec(`UPDATE points SET archived=0,type='float64' WHERE id='11111111111111111111111111111111'`); e != nil {
				t.Fatal(e)
			}
		})
	}
	_, err = queryRuntimeHistory(context.Background(), db, nil, "one", version, "single", time.Now())
	if !errors.Is(err, errRuntimeHistoryUnavailable) {
		t.Fatalf("nil store: %v", err)
	}
	unauth := httptest.NewRecorder()
	(&server{db: db, values: map[string]gin.H{}}).routes().ServeHTTP(unauth, httptest.NewRequest("GET", "http://localhost/api/v1/runtime/one/history?"+query+"single", nil))
	if unauth.Code != 401 {
		t.Fatalf("anonymous: %d", unauth.Code)
	}
}
