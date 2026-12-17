package transport

import (
	"archive/zip"
	"bytes"
	"database/sql"
	"encoding/csv"
	"encoding/json"
	"io"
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

func workbookBytes(t *testing.T, formula bool) []byte {
	t.Helper()
	f := excelize.NewFile()
	defer f.Close()
	for i, name := range pointCSVHeader {
		cell, _ := excelize.CoordinatesToCellName(i+1, 1)
		if e := f.SetCellStr("Sheet1", cell, name); e != nil {
			t.Fatal(e)
		}
	}
	if formula {
		if e := f.SetCellFormula("Sheet1", "A2", "1+1"); e != nil {
			t.Fatal(e)
		}
	} else {
		_ = f.SetCellStr("Sheet1", "A2", "demo")
		_ = f.SetCellStr("Sheet1", "C2", "T1")
	}
	b, e := f.WriteToBuffer()
	if e != nil {
		t.Fatal(e)
	}
	return b.Bytes()
}

func TestPointExportXLSXPreservesTextWithoutFormulas(t *testing.T) {
	db, e := sql.Open("sqlite", "file:exportxlsx?mode=memory&cache=shared&_pragma=foreign_keys(1)")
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
	if _, e = db.Exec(`INSERT INTO connections(id,name,protocol,options_json,created_ms,updated_ms) VALUES('c','demo','simulator','{}',0,0)`); e != nil {
		t.Fatal(e)
	}
	if _, e = db.Exec(`INSERT INTO points(id,connection_id,code,name,source_key,source_json,type,unit,scale,created_ms,updated_ms) VALUES('p','c','=point','=SUM(1,1)','=point','{"kind":"constant","value":1}','float64','-unit','1',0,0)`); e != nil {
		t.Fatal(e)
	}
	if _, e = db.Exec(`INSERT INTO point_aliases(point_id,alias,normalized) VALUES('p','@alias','@alias')`); e != nil {
		t.Fatal(e)
	}
	if _, e = db.Exec(`INSERT INTO point_aliases(point_id,alias,normalized) VALUES('p','left|right','left|right')`); e != nil {
		t.Fatal(e)
	}
	if _, e = db.Exec("INSERT INTO sessions(token_hash,csrf_hash,created_ms,expires_ms) VALUES(?,?,?,?)", hash("token"), hash("csrf"), now(), now()+60000); e != nil {
		t.Fatal(e)
	}
	s := &server{db: db, attempts: map[string][]time.Time{}, values: map[string]gin.H{}}
	router := s.routes()
	anonymous := httptest.NewRecorder()
	router.ServeHTTP(anonymous, httptest.NewRequest("GET", "http://127.0.0.1/api/v1/points/export.xlsx", nil))
	if anonymous.Code != 401 {
		t.Fatalf("anonymous %d", anonymous.Code)
	}
	req := httptest.NewRequest("GET", "http://127.0.0.1/api/v1/points/export.xlsx", nil)
	req.AddCookie(&http.Cookie{Name: "session", Value: "token"})
	res := httptest.NewRecorder()
	router.ServeHTTP(res, req)
	if res.Code != 200 {
		t.Fatalf("export %d %s", res.Code, res.Body)
	}
	f, e := excelize.OpenReader(bytes.NewReader(res.Body.Bytes()))
	if e != nil {
		t.Fatal(e)
	}
	defer f.Close()
	for cell, want := range map[string]string{"C2": "=point", "D2": "=SUM(1,1)", "G2": "-unit", "H2": `["@alias","left|right"]`} {
		got, e := f.GetCellValue("Sheet1", cell)
		if e != nil || got != want {
			t.Fatalf("%s=%q expected %q (%v)", cell, got, want, e)
		}
		formula, e := f.GetCellFormula("Sheet1", cell)
		if e != nil || formula != "" {
			t.Fatalf("formula in %s: %q %v", cell, formula, e)
		}
	}
	parsed, e := pointXLSXAsCSV(res.Body.Bytes())
	if e != nil {
		t.Fatalf("export should be readable by import: %v", e)
	}
	r := csv.NewReader(bytes.NewReader(parsed))
	_, _ = r.Read()
	row, e := r.Read()
	if e != nil {
		t.Fatal(e)
	}
	p, e := parseImportedPoint(2, row, map[string]importConnectionInfo{"demo": {ID: "c", Protocol: "simulator"}})
	if e != nil || len(p.Aliases) != 2 || p.Aliases[1] != "left|right" {
		t.Fatalf("alias roundtrip: %v %v", p.Aliases, e)
	}
}
func modifiedZip(t *testing.T, base []byte, name string, content string) []byte {
	t.Helper()
	zr, e := zip.NewReader(bytes.NewReader(base), int64(len(base)))
	if e != nil {
		t.Fatal(e)
	}
	var out bytes.Buffer
	w := zip.NewWriter(&out)
	for _, entry := range zr.File {
		if entry.Name == name {
			continue
		}
		r, e := entry.Open()
		if e != nil {
			t.Fatal(e)
		}
		dst, e := w.Create(entry.Name)
		if e != nil {
			t.Fatal(e)
		}
		if _, e = io.Copy(dst, r); e != nil {
			t.Fatal(e)
		}
		r.Close()
	}
	dst, e := w.Create(name)
	if e != nil {
		t.Fatal(e)
	}
	_, _ = io.WriteString(dst, content)
	if e = w.Close(); e != nil {
		t.Fatal(e)
	}
	return out.Bytes()
}
func TestPointXLSXRestrictions(t *testing.T) {
	valid := workbookBytes(t, false)
	parsed, e := pointXLSXAsCSV(valid)
	if e != nil {
		t.Fatalf("valid workbook: %v", e)
	}
	reader := csv.NewReader(bytes.NewReader(parsed))
	header, e := reader.Read()
	if e != nil || len(header) != len(pointCSVHeader) || header[0] != "connection" {
		t.Fatalf("header %v %v", header, e)
	}
	row, e := reader.Read()
	if e != nil || row[0] != "demo" || row[2] != "T1" {
		t.Fatalf("row %v %v", row, e)
	}
	if _, e = pointXLSXAsCSV(workbookBytes(t, true)); e == nil {
		t.Fatal("formula accepted")
	}
	for _, tc := range []struct{ name, body string }{{"xl/vbaProject.bin", "macro"}, {"xl/externalLinks/externalLink1.xml", "<x/>"}, {"xl/_rels/workbook.xml.rels", `<Relationships><Relationship TargetMode="External" Target="https://example.invalid"/></Relationships>`}, {"xl/worksheets/extra.xml", `<worksheet><f>1+1</f></worksheet>`}, {"xl/embeddings/payload.bin", "binary"}, {"xl/huge.xml", "<x>" + strings.Repeat("x", 500000) + "</x>"}} {
		t.Run(tc.name, func(t *testing.T) {
			if _, e := pointXLSXAsCSV(modifiedZip(t, valid, tc.name, tc.body)); e == nil {
				t.Fatalf("accepted %s", tc.name)
			}
		})
	}
}

// A workbook that fails parsing must answer with the fixed operator message
// only: zip/xml/excelize details (and attacker-controlled fragments) never reach
// the client.
func TestPointImportXLSXParseFailureUsesFixedMessage(t *testing.T) {
	db, e := sql.Open("sqlite", "file:pointxlsxparse?mode=memory&cache=shared&_pragma=foreign_keys(1)")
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
	if _, e = db.Exec("INSERT INTO sessions(token_hash,csrf_hash,created_ms,expires_ms) VALUES(?,?,?,?)", hash("token"), hash("csrf"), now(), now()+60000); e != nil {
		t.Fatal(e)
	}
	s := &server{db: db, attempts: map[string][]time.Time{}, values: map[string]gin.H{}}
	router := s.routes()
	preview := func(filename string, data []byte) (int, string) {
		var b bytes.Buffer
		m := multipart.NewWriter(&b)
		f, err := m.CreateFormFile("file", filename)
		if err != nil {
			t.Fatal(err)
		}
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
	for name, data := range map[string][]byte{
		"not a zip archive": []byte("PK\x03\x04not-a-real-workbook"),
		"formula workbook":  workbookBytes(t, true),
	} {
		t.Run(name, func(t *testing.T) {
			code, body := preview("points.xlsx", data)
			if code != 400 {
				t.Fatalf("status = %d: %s", code, body)
			}
			var envelope struct {
				Error struct {
					Code    string `json:"code"`
					Message string `json:"message"`
				} `json:"error"`
			}
			if err := json.Unmarshal([]byte(body), &envelope); err != nil {
				t.Fatalf("non-JSON error body %s: %v", body, err)
			}
			if envelope.Error.Code != "VALIDATION_ERROR" || envelope.Error.Message != xlsxParseFailureMessage {
				t.Fatalf("parser detail leaked: %+v", envelope.Error)
			}
			for _, leak := range []string{"zip", "xml", "excelize", "公式", "XLSX 不允许", "无效 XLSX 文件"} {
				if strings.Contains(body, leak) {
					t.Fatalf("body leaks %q: %s", leak, body)
				}
			}
		})
	}
}

func TestPointXLSXLogicalWorksheetBudget(t *testing.T) {
	// Ordinary worksheet with an annotation column, leaving B through D
	// blank. Use small injected budgets rather than a large file.
	sheet := []byte(`<worksheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main"><sheetData>
	  <row r="1"><c r="A1" t="inlineStr"><is><t>名称</t></is></c><c r="E1" t="inlineStr"><is><t>备注</t></is></c></row>
	  <row r="2"><c r="A2" t="inlineStr"><is><t>点位</t></is></c><c r="E2" t="inlineStr"><is><t>示例</t></is></c></row>
	</sheetData></worksheet>`)
	if e := inspectPointXLSXXML(sheet, 5, 10); e != nil {
		t.Fatalf("normal worksheet at both exact limits: %v", e)
	}
	for _, tc := range []struct{ columns, slots int }{{4, 10}, {5, 9}} {
		if e := inspectPointXLSXXML(sheet, tc.columns, tc.slots); e == nil || !strings.Contains(e.Error(), "列宽或单元格总数") {
			t.Fatalf("ordinary worksheet should exceed the smaller allowance (%+v): %v", tc, e)
		}
	}
}
