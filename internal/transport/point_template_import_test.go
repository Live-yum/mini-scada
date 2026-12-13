package transport

import (
	"bytes"
	"database/sql"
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

func templateWorkbook(t *testing.T, headers []string, rows [][]string) []byte {
	t.Helper()
	f := excelize.NewFile()
	for i, name := range headers {
		cell, _ := excelize.CoordinatesToCellName(i+1, 1)
		if e := f.SetCellStr("Sheet1", cell, name); e != nil {
			t.Fatal(e)
		}
	}
	for r, row := range rows {
		for c, value := range row {
			cell, _ := excelize.CoordinatesToCellName(c+1, r+2)
			if e := f.SetCellStr("Sheet1", cell, value); e != nil {
				t.Fatal(e)
			}
		}
	}
	var buf bytes.Buffer
	if e := f.Write(&buf); e != nil {
		t.Fatal(e)
	}
	_ = f.Close()
	return buf.Bytes()
}

func TestHTTemplatePreviewAdaptsChannelAndModelPoints(t *testing.T) {
	db, e := sql.Open("sqlite", "file:httemplate?mode=memory&cache=shared&_pragma=foreign_keys(1)")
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
	_, e = db.Exec(`INSERT INTO connections(id,name,protocol,options_json,created_ms,updated_ms) VALUES('c1','Modbus-1','modbus_tcp','{}',0,0)`)
	if e != nil {
		t.Fatal(e)
	}
	_, e = db.Exec("INSERT INTO sessions(token_hash,csrf_hash,created_ms,expires_ms) VALUES(?,?,?,?)", hash("token"), hash("csrf"), now(), now()+60000)
	if e != nil {
		t.Fatal(e)
	}
	s := &server{db: db, attempts: map[string][]time.Time{}, values: map[string]gin.H{}}
	router := s.routes()
	modelXLSX := templateWorkbook(t,
		[]string{"序号", "点位分组", "点位名称", "点位标识", "点位类型", "是否为数组", "读写模式", "计量单位", "格式化", "点位描述"},
		[][]string{{"1", "泵站", "出口压力", "PT-201", "Float", "False", "R", "MPa", "", "压力"}})
	channelXLSX := templateWorkbook(t,
		[]string{"通道名称", "设备标识", "点位标识", "设备地址", "点位地址", "数值类型", "虚拟点", "最小值", "最大值", "基值", "系数", "取反", "死区值", "死区时间", "扫描周期", "存储间隔", "仿真表达式"},
		[][]string{{"Modbus-1", "泵站", "PT-201", "1", "40001", "Float", "False", "", "", "1", "0.1", "False", "0.5", "", "1", "10", ""}})
	preview := func(form map[string]string, files map[string][]byte) (int, string) {
		var b bytes.Buffer
		m := multipart.NewWriter(&b)
		for field, filename := range map[string]string{"file": "通道点位导入.xlsx", "model": "模型测点导入.xlsx"} {
			data := files[field]
			if data == nil {
				continue
			}
			fw, _ := m.CreateFormFile(field, filename)
			_, _ = fw.Write(data)
		}
		for k, v := range form {
			_ = m.WriteField(k, v)
		}
		_ = m.Close()
		req := httptest.NewRequest("POST", "http://127.0.0.1/api/v1/point-imports/preview", &b)
		req.Header.Set("Content-Type", m.FormDataContentType())
		req.Header.Set("X-CSRF-Token", "csrf")
		req.AddCookie(&http.Cookie{Name: "session", Value: "token"})
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		return w.Code, w.Body.String()
	}
	// Units and register base must be chosen explicitly: without them the
	// preview reports UNIT_REQUIRED errors instead of guessing.
	code, body := preview(
		map[string]string{},
		map[string][]byte{"file": channelXLSX, "model": modelXLSX})
	if code != 200 {
		t.Fatalf("preview without units: %d %s", code, body)
	}
	var unsure struct {
		Data struct {
			Errors int `json:"errors"`
			Issues []struct {
				Code string `json:"code"`
			} `json:"issues"`
		} `json:"data"`
	}
	if e = json.Unmarshal([]byte(body), &unsure); e != nil {
		t.Fatal(e)
	}
	if unsure.Data.Errors == 0 {
		t.Fatalf("unit-less preview must fail rows: %s", body)
	}
	// The full form adapts one point end to end.
	code, body = preview(
		map[string]string{"scanUnit": "s", "historyUnit": "s", "registerBase": "0"},
		map[string][]byte{"file": channelXLSX, "model": modelXLSX})
	if code != 200 {
		t.Fatalf("preview: %d %s", code, body)
	}
	var parsed struct {
		Data struct {
			Errors   int    `json:"errors"`
			Ready    bool   `json:"ready"`
			Template string `json:"template"`
			Rows     []struct {
				Line      int    `json:"line"`
				Status    string `json:"status"`
				Code      string `json:"code"`
				Name      string `json:"name"`
				Unit      string `json:"unit"`
				Source    string `json:"source"`
				SourceKey string `json:"sourceKey"`
				ScanMs    int64  `json:"scanMs"`
				HistoryMs int64  `json:"historyMs"`
			} `json:"rows"`
			Issues []struct {
				Code string `json:"code"`
			} `json:"issues"`
		} `json:"data"`
	}
	if e = json.Unmarshal([]byte(body), &parsed); e != nil {
		t.Fatal(e)
	}
	if parsed.Data.Errors != 0 || !parsed.Data.Ready || parsed.Data.Template != "ht_channel_points" {
		t.Fatalf("report: %s", body)
	}
	if len(parsed.Data.Rows) != 1 {
		t.Fatalf("rows: %s", body)
	}
	row := parsed.Data.Rows[0]
	if row.Status != "ready" || row.Code != "PT-201" || row.Name != "出口压力" || row.Unit != "MPa" {
		t.Fatalf("row: %+v", row)
	}
	if row.ScanMs != 1000 || row.HistoryMs != 10000 {
		t.Fatalf("periods: %+v", row)
	}
	if row.SourceKey != "1/holding/1/float64/ABCD" || !strings.Contains(row.Source, `"area":"holding"`) {
		t.Fatalf("source: %q %q", row.SourceKey, row.Source)
	}
	codes := map[string]bool{}
	for _, is := range parsed.Data.Issues {
		codes[is.Code] = true
	}
	if !codes["SCALE_ASSUMPTION"] {
		t.Fatalf("expected scale semantics note: %s", body)
	}
	// Missing model table is an explicit error, not a guessed name.
	code, body = preview(map[string]string{"scanUnit": "s"}, map[string][]byte{"file": channelXLSX})
	if code != 400 || !strings.Contains(body, "模型测点表") {
		t.Fatalf("missing model: %d %s", code, body)
	}
}

func TestHTTemplateRejectsConnectionAndDeviceTemplates(t *testing.T) {
	db, e := sql.Open("sqlite", "file:htreject?mode=memory&cache=shared&_pragma=foreign_keys(1)")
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
	_, e = db.Exec("INSERT INTO sessions(token_hash,csrf_hash,created_ms,expires_ms) VALUES(?,?,?,?)", hash("token"), hash("csrf"), now(), now()+60000)
	if e != nil {
		t.Fatal(e)
	}
	s := &server{db: db, attempts: map[string][]time.Time{}, values: map[string]gin.H{}}
	router := s.routes()
	modbusXLSX := templateWorkbook(t,
		[]string{"分组名称", "通道名称", "禁用", "仿真数据", "主IP", "主端口", "副IP", "副端口", "连接超时(s)", "读超时(ms)", "连续超时次数", "恢复采集周期(s)", "通讯链路超时(s)", "帧间隔ms", "系列"},
		[][]string{{"", "Modbus-A", "False", "False", "192.0.2.10", "502", "", "", "3", "500", "20", "20", "180", "", ""}})
	deviceXLSX := templateWorkbook(t,
		[]string{"设备标识", "设备名称", "设备模型", "接入方式", "所属网关标识", "所属通道名称", "用户组名称", "设备分组名称", "设备编码", "空闲时长"},
		[][]string{{"P-101", "一号泵", "", "", "", "Modbus-1", "", "", "", ""}})
	for _, tc := range []struct {
		name string
		data []byte
		want string
	}{
		{"modbus", modbusXLSX, "通道（连接）"},
		{"device", deviceXLSX, "设备导入模板"},
	} {
		var b bytes.Buffer
		m := multipart.NewWriter(&b)
		fw, _ := m.CreateFormFile("file", tc.name+".xlsx")
		_, _ = fw.Write(tc.data)
		_ = m.Close()
		req := httptest.NewRequest("POST", "http://127.0.0.1/api/v1/point-imports/preview", &b)
		req.Header.Set("Content-Type", m.FormDataContentType())
		req.Header.Set("X-CSRF-Token", "csrf")
		req.AddCookie(&http.Cookie{Name: "session", Value: "token"})
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		if w.Code != 400 || !strings.Contains(w.Body.String(), tc.want) {
			t.Fatalf("%s: %d %s", tc.name, w.Code, w.Body.String())
		}
	}
}
