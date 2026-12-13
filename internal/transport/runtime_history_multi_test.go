package transport

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"mini-scada/internal/historian"
	_ "modernc.org/sqlite"
)

const multiVersion = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"

func TestRuntimeHistoryMultiIsScopedToObjectBindings(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	statements := []string{
		`CREATE TABLE screens(slug TEXT,published_version_id TEXT,version INTEGER)`,
		`CREATE TABLE version_bindings(version_id TEXT,object_id TEXT,property TEXT,point_id TEXT)`,
		`CREATE TABLE points(id TEXT,code TEXT,name TEXT,type TEXT,unit TEXT,archived INTEGER,version INTEGER)`,
		`INSERT INTO screens VALUES('one','` + multiVersion + `',1)`,
		`INSERT INTO points VALUES
		('11111111111111111111111111111111','p1','压力','float64','MPa',0,1),
		('22222222222222222222222222222222','p2','运行','bool','',0,1),
		('33333333333333333333333333333333','p3','状态','text','',0,1),
		('44444444444444444444444444444444','p4','温度','float64','C',0,1),
		('55555555555555555555555555555555','p5','流量','float64','m3',0,1),
		('66666666666666666666666666666666','p6','液位','float64','%',0,1),
		('77777777777777777777777777777777','p7','备用','float64','',0,1)`,
		`INSERT INTO version_bindings VALUES
		('` + multiVersion + `','many','text','11111111111111111111111111111111'),
		('` + multiVersion + `','many','visible','22222222222222222222222222222222'),
		('` + multiVersion + `','actionmulti','text','11111111111111111111111111111111'),
		('` + multiVersion + `','actionmulti','action:history','33333333333333333333333333333333'),
		('` + multiVersion + `','actiononly','action:popup','11111111111111111111111111111111'),
		('` + multiVersion + `','six','text','11111111111111111111111111111111'),
		('` + multiVersion + `','six','visible','22222222222222222222222222222222'),
		('` + multiVersion + `','six','fill','44444444444444444444444444444444'),
		('` + multiVersion + `','six','stroke','55555555555555555555555555555555'),
		('` + multiVersion + `','six','text2','66666666666666666666666666666666'),
		('` + multiVersion + `','six','visible2','77777777777777777777777777777777')`,
	}
	for _, statement := range statements {
		if _, err = db.Exec(statement); err != nil {
			t.Fatal(err)
		}
	}
	reader := runtimeHistoryFake(func(_ context.Context, point, typ string, start, end int64, limit int) ([]historian.Sample, bool, error) {
		switch point {
		case "11111111111111111111111111111111":
			return []historian.Sample{
				{PointID: point, Type: typ, TimeMS: start, Quality: "good", Value: float32(2.5)},
				{PointID: point, Type: typ, TimeMS: start + 1, Quality: "uncertain", Value: float32(7.5)},
			}, false, nil
		case "22222222222222222222222222222222":
			return []historian.Sample{{PointID: point, Type: typ, TimeMS: start + 1, Quality: "good", Value: true}}, false, nil
		case "33333333333333333333333333333333":
			return []historian.Sample{{PointID: point, Type: typ, TimeMS: start + 2, Quality: "good", Value: "RUN"}}, false, nil
		}
		return nil, false, nil
	})
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.GET("/runtime/:slug/history/multi", func(c *gin.Context) { serveRuntimeHistoryMulti(c, db, reader) })
	call := func(query string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest("GET", "/runtime/one/history/multi?"+query, nil))
		return w
	}
	base := "version=" + multiVersion + "&objectId="
	w := call(base + "many")
	if w.Code != 200 || w.Header().Get("Cache-Control") != "private, no-store" {
		t.Fatalf("many: %d %s", w.Code, w.Body)
	}
	var parsed struct {
		Data struct {
			VersionID string `json:"versionId"`
			StartMS   int64  `json:"startMs"`
			EndMS     int64  `json:"endMs"`
			Points    []struct {
				Point   struct{ ID, Code, Name, Type, Unit string } `json:"point"`
				Samples []struct {
					TimeMs  int64
					Value   any
					Quality string
				} `json:"samples"`
				Truncated bool `json:"truncated"`
			} `json:"points"`
		} `json:"data"`
	}
	if err = json.Unmarshal(w.Body.Bytes(), &parsed); err != nil {
		t.Fatal(err)
	}
	if parsed.Data.VersionID != multiVersion || parsed.Data.EndMS-parsed.Data.StartMS != time.Hour.Milliseconds() || len(parsed.Data.Points) != 2 {
		t.Fatalf("payload: %s", w.Body)
	}
	if parsed.Data.Points[0].Point.ID != "11111111111111111111111111111111" || parsed.Data.Points[0].Point.Unit != "MPa" || parsed.Data.Points[1].Point.ID != "22222222222222222222222222222222" {
		t.Fatalf("points: %s", w.Body)
	}
	if !strings.Contains(w.Body.String(), `"value":2.5`) || !strings.Contains(w.Body.String(), `"value":true`) {
		t.Fatalf("samples: %s", w.Body)
	}
	// Uncertain samples keep the live value in the multi-point history too.
	if !strings.Contains(w.Body.String(), `"quality":"uncertain"`) || !strings.Contains(w.Body.String(), `"value":7.5`) {
		t.Fatalf("uncertain sample: %s", w.Body)
	}
	// A history action point is included without exposing other action bindings.
	w = call(base + "actionmulti")
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"code":"p3"`) || !strings.Contains(w.Body.String(), `"value":"RUN"`) {
		t.Fatalf("actionmulti: %d %s", w.Code, w.Body)
	}
	for _, tc := range []struct {
		query  string
		status int
	}{
		{base + "actiononly", 404},
		{base + "six", 409},
		{base + "missing", 404},
		{"version=bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb&objectId=many", 409},
		{base + "many&pointId=11111111111111111111111111111111", 400},
		{base + "many&version=" + multiVersion, 400},
	} {
		if w = call(tc.query); w.Code != tc.status {
			t.Fatalf("%q: %d %s", tc.query, w.Code, w.Body)
		}
	}
}

// TestReadRuntimeHistorySeriesUncertainValue pins the F4 conversion contract in
// one place: an uncertain stored value is passed through the same scalar
// sanitizer as a live sample, while a bad legacy value is never exposed.
func TestReadRuntimeHistorySeriesUncertainValue(t *testing.T) {
	const id = "11111111111111111111111111111111"
	start := int64(1700000000000)
	end := start + 3600000
	reader := runtimeHistoryFake(func(_ context.Context, point, typ string, gotStart, gotEnd int64, limit int) ([]historian.Sample, bool, error) {
		if point != id || typ != "float64" || gotStart != start || gotEnd != end || limit != runtimeHistoryLimit {
			t.Fatalf("bad query: %s %s %d %d %d", point, typ, gotStart, gotEnd, limit)
		}
		return []historian.Sample{
			{PointID: id, Type: typ, TimeMS: start, Quality: "good", Value: 1.0},
			{PointID: id, Type: typ, TimeMS: start + 1, Quality: "uncertain", Value: 2.5},
			{PointID: id, Type: typ, TimeMS: start + 2, Quality: "bad", Value: 3.0},
			{PointID: id, Type: typ, TimeMS: start + 3, Quality: "uncertain", Value: nil},
		}, false, nil
	})
	items, truncated, err := readRuntimeHistorySeries(context.Background(), reader, id, "float64", start, end)
	if err != nil || truncated || len(items) != 4 {
		t.Fatalf("series: %#v truncated=%v err=%v", items, truncated, err)
	}
	if items[0]["quality"] != "good" || items[0]["value"] != 1.0 {
		t.Fatalf("good sample: %#v", items[0])
	}
	if items[1]["quality"] != "uncertain" || items[1]["value"] != 2.5 {
		t.Fatalf("uncertain sample value dropped or changed: %#v", items[1])
	}
	if items[2]["quality"] != "bad" || items[2]["value"] != nil {
		t.Fatalf("bad legacy value leaked: %#v", items[2])
	}
	// An uncertain sample without a stored value has nothing displayable, so the
	// shared live/detail contract folds it to unknown/null instead of inventing a
	// reading.
	if items[3]["quality"] != "unknown" || items[3]["value"] != nil {
		t.Fatalf("uncertain without value: %#v", items[3])
	}
}

func TestRuntimeHistoryMultiRejectsInconsistentSamples(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	statements := []string{
		`CREATE TABLE screens(slug TEXT,published_version_id TEXT,version INTEGER)`,
		`CREATE TABLE version_bindings(version_id TEXT,object_id TEXT,property TEXT,point_id TEXT)`,
		`CREATE TABLE points(id TEXT,code TEXT,name TEXT,type TEXT,unit TEXT,archived INTEGER,version INTEGER)`,
		`INSERT INTO screens VALUES('one','` + multiVersion + `',1)`,
		`INSERT INTO points VALUES('11111111111111111111111111111111','p1','压力','float64','MPa',0,1)`,
		`INSERT INTO version_bindings VALUES('` + multiVersion + `','obj','text','11111111111111111111111111111111')`,
	}
	for _, statement := range statements {
		if _, err = db.Exec(statement); err != nil {
			t.Fatal(err)
		}
	}
	reader := runtimeHistoryFake(func(_ context.Context, point, typ string, start, end int64, limit int) ([]historian.Sample, bool, error) {
		return []historian.Sample{{PointID: "99999999999999999999999999999999", Type: typ, TimeMS: start, Quality: "good", Value: 1.0}}, false, nil
	})
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.GET("/runtime/:slug/history/multi", func(c *gin.Context) { serveRuntimeHistoryMulti(c, db, reader) })
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest("GET", "/runtime/one/history/multi?version="+multiVersion+"&objectId=obj", nil))
	if w.Code != 503 || !strings.Contains(w.Body.String(), "HISTORIAN_UNAVAILABLE") {
		t.Fatalf("inconsistent samples: %d %s", w.Code, w.Body)
	}
}
