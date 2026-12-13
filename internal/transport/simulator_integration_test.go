package transport

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"mini-scada/drivers/simulator"
	"mini-scada/internal/collector"
	"mini-scada/migrations"
	_ "modernc.org/sqlite"
)

func TestSimulatorAPICreateSampleAndValidation(t *testing.T) {
	db, e := sql.Open("sqlite", "file:simulator-http?mode=memory&cache=shared&_pragma=foreign_keys(1)")
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	if _, e = db.Exec(strings.TrimPrefix(migrations.Initial, "\ufeff")); e != nil {
		t.Fatal(e)
	}
	manager := collector.New()
	defer manager.Close()
	s := &server{db: db, attempts: map[string][]time.Time{}, values: map[string]gin.H{}, collector: manager}
	router := s.routes()
	var cookie *http.Cookie
	csrf := ""
	request := func(method, path string, body any) *httptest.ResponseRecorder {
		b, _ := json.Marshal(body)
		r := httptest.NewRequest(method, "http://localhost/api/v1"+path, bytes.NewReader(b))
		r.RemoteAddr = "127.0.0.1:1234"
		r.Header.Set("Content-Type", "application/json")
		if cookie != nil {
			r.AddCookie(cookie)
		}
		if csrf != "" {
			r.Header.Set("X-CSRF-Token", csrf)
		}
		w := httptest.NewRecorder()
		router.ServeHTTP(w, r)
		return w
	}
	expect := func(w *httptest.ResponseRecorder) {
		t.Helper()
		if w.Code != 200 {
			t.Fatalf("API %d: %s", w.Code, w.Body)
		}
	}
	creds := map[string]string{"username": "admin", "password": "a long test password"}
	expect(request("POST", "/auth/setup", creds))
	w := request("POST", "/auth/login", creds)
	expect(w)
	cookie = w.Result().Cookies()[0]
	var login struct {
		Data struct {
			CSRF string `json:"csrfToken"`
		} `json:"data"`
	}
	if e = json.Unmarshal(w.Body.Bytes(), &login); e != nil {
		t.Fatal(e)
	}
	csrf = login.Data.CSRF
	w = request("POST", "/connections", map[string]any{"name": "test simulator", "protocol": "simulator"})
	expect(w)
	var connection struct {
		Data struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if e = json.Unmarshal(w.Body.Bytes(), &connection); e != nil {
		t.Fatal(e)
	}
	type testPoint struct {
		code, typ string
		source    json.RawMessage
		id        string
	}
	points := []testPoint{
		{code: "constant", typ: "float64", source: json.RawMessage(`{"kind":"constant","value":12.5}`)},
		{code: "bool", typ: "bool", source: json.RawMessage(`{"kind":"bool","value":true}`)},
		{code: "step", typ: "float64", source: json.RawMessage(`{"kind":"step","values":[1,2],"intervalMs":100}`)},
		{code: "sine", typ: "float64", source: json.RawMessage(`{"kind":"sine","offset":10,"amplitude":2,"periodMs":1000}`)},
		{code: "random", typ: "float64", source: json.RawMessage(`{"kind":"random","min":-1,"max":1,"seed":42,"intervalMs":1000}`)},
	}
	for i := range points {
		p := &points[i]
		w = request("POST", "/points", map[string]any{"connectionId": connection.Data.ID, "code": p.code, "name": p.code, "type": p.typ, "source": p.source, "scanMs": 100, "historyMode": "off"})
		expect(w)
		var created struct {
			Data struct {
				ID string `json:"id"`
			} `json:"data"`
		}
		if e = json.Unmarshal(w.Body.Bytes(), &created); e != nil {
			t.Fatal(e)
		}
		p.id = created.Data.ID
	}
	// Old clients can still create a float constant without a source object.
	w = request("POST", "/points", map[string]any{"connectionId": connection.Data.ID, "code": "legacy", "name": "legacy", "value": 7})
	expect(w)
	var countBefore int
	if e = db.QueryRow("SELECT count(*) FROM points").Scan(&countBefore); e != nil {
		t.Fatal(e)
	}
	invalid := []struct {
		typ    string
		source json.RawMessage
	}{
		{"float64", json.RawMessage(`{"kind":"sine","amplitude":1,"periodMs":0}`)},
		{"bool", json.RawMessage(`{"kind":"sine","amplitude":1,"periodMs":1000}`)},
		{"float64", json.RawMessage(`{"kind":"random","min":1,"max":2,"seed":9007199254740992,"intervalMs":100}`)},
		{"float64", json.RawMessage(`{"kind":"constant","value":1,"script":"execute"}`)},
		{"bool", json.RawMessage(`{"kind":"bool"}`)},
	}
	for _, x := range invalid {
		w = request("POST", "/points", map[string]any{"connectionId": connection.Data.ID, "code": "invalid", "name": "invalid", "type": x.typ, "source": x.source, "scanMs": 100})
		if w.Code != 400 {
			t.Fatalf("invalid source accepted: %s: %d %s", x.source, w.Code, w.Body)
		}
	}
	var countAfter int
	if e = db.QueryRow("SELECT count(*) FROM points").Scan(&countAfter); e != nil || countBefore != countAfter {
		t.Fatalf("invalid row persisted: before=%d after=%d err=%v", countBefore, countAfter, e)
	}
	expect(request("POST", "/connections/"+connection.Data.ID+"/start", map[string]any{}))
	ids := make([]string, len(points))
	for i, p := range points {
		ids[i] = p.id
	}
	latest := func() map[string]map[string]any {
		t.Helper()
		w := request("POST", "/values/latest", map[string]any{"pointIds": ids})
		expect(w)
		var v struct {
			Data struct {
				Items []map[string]any `json:"items"`
			} `json:"data"`
		}
		if e := json.Unmarshal(w.Body.Bytes(), &v); e != nil {
			t.Fatal(e)
		}
		out := map[string]map[string]any{}
		for _, item := range v.Data.Items {
			out[item["pointId"].(string)] = item
		}
		return out
	}
	deadline := time.Now().Add(5 * time.Second)
	var values map[string]map[string]any
	for time.Now().Before(deadline) {
		values = latest()
		ready := len(values) == len(points)
		for _, p := range points {
			if values[p.id]["quality"] != "good" {
				ready = false
			}
		}
		if ready {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	for _, p := range points {
		v := values[p.id]
		if v["quality"] != "good" || v["source"] != "simulator" {
			t.Fatalf("%s sample not marked as simulator: %v", p.code, v)
		}
		stamp, e := time.Parse(time.RFC3339Nano, v["receivedTime"].(string))
		if e != nil {
			t.Fatal(e)
		}
		cfg, e := simulator.Parse(p.source, p.typ)
		if e != nil {
			t.Fatal(e)
		}
		sample, e := cfg.Read(stamp)
		if e != nil || v["value"] != sample.Value {
			t.Fatalf("%s expected %+v got %v, %v", p.code, sample, v, e)
		}
	}
	// The fast step point must be resampled rather than retaining the first value.
	step := points[2]
	first := values[step.id]["value"]
	changed := false
	deadline = time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		v := latest()[step.id]
		if v["value"] != first && v["quality"] == "good" {
			changed = true
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if !changed {
		t.Fatal("step point did not advance at its configured scan period")
	}
	expect(request("POST", "/connections/"+connection.Data.ID+"/stop", map[string]any{}))
	for _, p := range points {
		if v := latest()[p.id]; v["quality"] != "unknown" || v["value"] != nil {
			t.Fatalf("stopped %s: %v", p.code, v)
		}
	}
}
