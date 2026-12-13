package transport

import (
	"bytes"
	"database/sql"
	"encoding/csv"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/xuri/excelize/v2"
	_ "modernc.org/sqlite"
)

func TestPointCSVPreviewAndAtomicCommit(t *testing.T) {
	db, e := sql.Open("sqlite", "file:pointimport?mode=memory&cache=shared&_pragma=foreign_keys(1)")
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	ddl, e := os.ReadFile("../../migrations/001_init.sql")
	if e != nil {
		t.Fatal(e)
	}
	if _, e = db.Exec(strings.TrimPrefix(string(ddl), "\ufeff")); e != nil {
		t.Fatal(e)
	}
	_, e = db.Exec(`INSERT INTO connections(id,name,protocol,options_json,created_ms,updated_ms) VALUES('c','demo','simulator','{}',0,0)`)
	if e != nil {
		t.Fatal(e)
	}
	_, e = db.Exec("INSERT INTO sessions(token_hash,csrf_hash,created_ms,expires_ms) VALUES(?,?,?,?)", hash("token"), hash("csrf"), now(), now()+60000)
	if e != nil {
		t.Fatal(e)
	}
	s := &server{db: db, attempts: map[string][]time.Time{}, values: map[string]gin.H{}}
	router := s.routes()
	makeCSV := func(bad bool) []byte {
		var b bytes.Buffer
		w := csv.NewWriter(&b)
		_ = w.Write(pointCSVHeader)
		scale := "1"
		if bad {
			scale = "'-1"
		}
		for _, code := range []string{"A", "B"} {
			_ = w.Write([]string{"demo", "", code, "Name " + code, code, "float64", "", "", "1000", "interval", "10000", "0", scale, "0", "false", "true", `{"kind":"constant","value":42}`})
		}
		w.Flush()
		return b.Bytes()
	}
	preview := func(filename string, data []byte) (int, string) {
		var b bytes.Buffer
		m := multipart.NewWriter(&b)
		f, _ := m.CreateFormFile("file", filename)
		_, _ = f.Write(data)
		_ = m.Close()
		req := httptest.NewRequest("POST", "http://127.0.0.1/api/v1/point-imports/preview", &b)
		req.Header.Set("Content-Type", m.FormDataContentType())
		req.Header.Set("X-CSRF-Token", "csrf")
		req.AddCookie(&http.Cookie{Name: "session", Value: "token"})
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		return w.Code, w.Body.String()
	}
	commit := func(id string) int {
		req := httptest.NewRequest("POST", "http://127.0.0.1/api/v1/point-imports/"+id+"/commit", strings.NewReader(`{"expectedVersion":1}`))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-CSRF-Token", "csrf")
		req.AddCookie(&http.Cookie{Name: "session", Value: "token"})
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		return w.Code
	}
	code, body := preview("points.csv", makeCSV(true))
	if code != 200 {
		t.Fatalf("preview: %d %s", code, body)
	}
	var x struct {
		Data struct {
			ID     string        `json:"id"`
			Errors int           `json:"errors"`
			Rows   []importPoint `json:"rows"`
		} `json:"data"`
	}
	if e = json.Unmarshal([]byte(body), &x); e != nil || x.Data.Errors != 2 {
		t.Fatalf("expected errors %s %v", body, e)
	}
	if len(x.Data.Rows) != 2 || x.Data.Rows[0].Column != "scale" || x.Data.Rows[0].Line != 2 || x.Data.Rows[1].Column != "scale" || x.Data.Rows[1].Line != 3 {
		t.Fatalf("expected scale diagnostics for rows 2 and 3: %s", body)
	}
	if status := commit(x.Data.ID); status != 400 {
		t.Fatalf("bad commit %d", status)
	}
	var count int
	_ = db.QueryRow("SELECT count(*) FROM points").Scan(&count)
	if count != 0 {
		t.Fatalf("invalid import wrote %d", count)
	}
	code, body = preview("points.csv", makeCSV(false))
	if code != 200 {
		t.Fatalf("preview: %d %s", code, body)
	}
	_ = json.Unmarshal([]byte(body), &x)
	if x.Data.Errors != 0 {
		t.Fatalf("valid preview %s", body)
	}
	if status := commit(x.Data.ID); status != 200 {
		t.Fatalf("commit %d", status)
	}
	if status := commit(x.Data.ID); status != 409 {
		t.Fatalf("duplicate commit %d", status)
	}
	_ = db.QueryRow("SELECT count(*) FROM points").Scan(&count)
	if count != 2 {
		t.Fatalf("got %d points", count)
	}
	next := strings.ReplaceAll(string(makeCSV(false)), ",A,Name A,A,", ",C,Name C,C,")
	next = strings.ReplaceAll(next, ",B,Name B,B,", ",D,Name D,D,")
	code, body = preview("points.csv", []byte(next))
	if code != 200 {
		t.Fatalf("second preview %d %s", code, body)
	}
	_ = json.Unmarshal([]byte(body), &x)
	if x.Data.Errors != 0 {
		t.Fatalf("second preview %s", body)
	}
	if _, e = db.Exec(`CREATE TRIGGER fail_import BEFORE INSERT ON points WHEN NEW.code='D' BEGIN SELECT RAISE(ABORT,'test failure'); END`); e != nil {
		t.Fatal(e)
	}
	if status := commit(x.Data.ID); status != 409 {
		t.Fatalf("expected transaction failure, got %d", status)
	}
	_ = db.QueryRow("SELECT count(*) FROM points").Scan(&count)
	if count != 2 {
		t.Fatalf("partial transaction committed: %d", count)
	}
	workbook := excelize.NewFile()
	defer workbook.Close()
	for i, v := range pointCSVHeader {
		cell, _ := excelize.CoordinatesToCellName(i+1, 1)
		_ = workbook.SetCellStr("Sheet1", cell, v)
	}
	values := []string{"demo", "", "XLSX", "Excel point", "XLSX", "float64", "", "", "1000", "off", "10000", "0", "1", "0", "false", "true", `{"kind":"constant","value":42}`}
	for i, v := range values {
		cell, _ := excelize.CoordinatesToCellName(i+1, 2)
		_ = workbook.SetCellStr("Sheet1", cell, v)
	}
	blob, e := workbook.WriteToBuffer()
	if e != nil {
		t.Fatal(e)
	}
	code, body = preview("points.xlsx", blob.Bytes())
	if code != 200 {
		t.Fatalf("xlsx preview %d %s", code, body)
	}
	_ = json.Unmarshal([]byte(body), &x)
	if x.Data.Errors != 0 {
		t.Fatalf("xlsx validation %s", body)
	}
	if status := commit(x.Data.ID); status != 200 {
		t.Fatalf("xlsx commit %d", status)
	}
	_ = db.QueryRow("SELECT count(*) FROM points").Scan(&count)
	if count != 3 {
		t.Fatalf("xlsx insert count %d", count)
	}
}

func TestHTTPPointImportUsesDriverValidation(t *testing.T) {
	connections := map[string]importConnectionInfo{"http": {ID: "c", Protocol: "http"}}
	row := []string{"http", "", "P", "point", "", "float64", "", "", "1000", "off", "10000", "0", "1", "0", "false", "true", `{"jsonPath":"measure.value"}`}
	p, err := parseImportedPoint(2, row, connections)
	if err != nil || p.SourceKey == "" {
		t.Fatalf("valid HTTP source: %v %v", p, err)
	}
	row[16] = `{"jsonPath":"measure.value","url":"http://malicious.invalid"}`
	if _, err = parseImportedPoint(2, row, connections); err == nil {
		t.Fatal("unexpected option accepted")
	}
}

func TestImportAcceptsConversionScaleOffset(t *testing.T) {
	connections := map[string]importConnectionInfo{"demo": {ID: "c", Protocol: "simulator"}}
	row := []string{"demo", "", "P", "point", "", "float64", "", "", "1000", "off", "10000", "0", "1.8", "32", "false", "true", `{"kind":"constant","value":42}`}
	p, err := parseImportedPoint(2, row, connections)
	if err != nil {
		t.Fatalf("scale/offset rejected: %v", err)
	}
	if p.Scale != "1.8" || p.Offset != "32" {
		t.Fatalf("scale/offset lost: %q %q", p.Scale, p.Offset)
	}
	row[12] = "'=1.8" // formula-injection prefix must stay a manual fix
	if _, err = parseImportedPoint(2, row, connections); err == nil {
		t.Fatal("prefixed scale accepted")
	}
	row[12] = "1e2"
	if _, err = parseImportedPoint(2, row, connections); err == nil {
		t.Fatal("exponent scale accepted")
	}
}
