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
	_ "modernc.org/sqlite"
)

func TestConnectionTemplateImportPreviewAndCommit(t *testing.T) {
	db, e := sql.Open("sqlite", "file:connimport?mode=memory&cache=shared&_pragma=foreign_keys(1)")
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
	xlsx := templateWorkbook(t,
		[]string{"分组名称", "通道名称", "禁用", "仿真数据", "主IP", "主端口", "副IP", "副端口", "连接超时(s)", "读超时(ms)", "连续超时次数", "恢复采集周期(s)", "通讯链路超时(s)", "帧间隔ms", "系列"},
		[][]string{
			{"示例", "Modbus-A", "False", "False", "192.0.2.10", "502", "", "", "3", "800", "20", "20", "180", "", ""},
			{"示例", "Modbus-B", "True", "False", "192.0.2.11", "502", "192.0.2.12", "502", "3", "500", "20", "20", "180", "50", "A"},
		})
	var body bytes.Buffer
	m := multipart.NewWriter(&body)
	fw, _ := m.CreateFormFile("file", "Modbus TCP通道导入.xlsx")
	_, _ = fw.Write(xlsx)
	_ = m.Close()
	req := httptest.NewRequest("POST", "http://127.0.0.1/api/v1/connection-imports/preview", &body)
	req.Header.Set("Content-Type", m.FormDataContentType())
	req.Header.Set("X-CSRF-Token", "csrf")
	req.AddCookie(&http.Cookie{Name: "session", Value: "token"})
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	if w.Code != 200 {
		t.Fatalf("preview: %d %s", w.Code, w.Body.String())
	}
	var preview struct {
		Data struct {
			Ready bool `json:"ready"`
			Rows  []struct {
				Name      string `json:"name"`
				Host      string `json:"host"`
				Port      int    `json:"port"`
				TimeoutMS int    `json:"timeoutMs"`
				Enabled   bool   `json:"enabled"`
				Status    string `json:"status"`
			} `json:"rows"`
			Issues []struct {
				Code string `json:"code"`
			} `json:"issues"`
		} `json:"data"`
	}
	if e = json.Unmarshal(w.Body.Bytes(), &preview); e != nil {
		t.Fatal(e)
	}
	if !preview.Data.Ready || len(preview.Data.Rows) != 2 {
		t.Fatalf("preview data: %s", w.Body.String())
	}
	if preview.Data.Rows[0].Host != "192.0.2.10" || preview.Data.Rows[0].Port != 502 || preview.Data.Rows[0].TimeoutMS != 800 || !preview.Data.Rows[0].Enabled {
		t.Fatalf("row0: %+v", preview.Data.Rows[0])
	}
	if preview.Data.Rows[1].Enabled {
		t.Fatalf("row1 should map 禁用=True to enabled=false: %+v", preview.Data.Rows[1])
	}
	// Commit creates connections; a repeated commit skips existing names.
	commit := func(rows string) (int, string) {
		req := httptest.NewRequest("POST", "http://127.0.0.1/api/v1/connection-imports/commit", strings.NewReader(rows))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-CSRF-Token", "csrf")
		req.AddCookie(&http.Cookie{Name: "session", Value: "token"})
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		return w.Code, w.Body.String()
	}
	rowsJSON, _ := json.Marshal(map[string]any{"rows": preview.Data.Rows})
	code, out := commit(string(rowsJSON))
	if code != 200 {
		t.Fatalf("commit: %d %s", code, out)
	}
	var result struct {
		Data struct {
			Created int `json:"created"`
			Skipped int `json:"skipped"`
		} `json:"data"`
	}
	if e = json.Unmarshal([]byte(out), &result); e != nil || result.Data.Created != 2 || result.Data.Skipped != 0 {
		t.Fatalf("commit result: %s %v", out, e)
	}
	var count int
	_ = db.QueryRow(`SELECT count(*) FROM connections WHERE protocol='modbus_tcp'`).Scan(&count)
	if count != 2 {
		t.Fatalf("connections created: %d", count)
	}
	code, out = commit(string(rowsJSON))
	if code != 200 {
		t.Fatalf("recommit: %d %s", code, out)
	}
	if e = json.Unmarshal([]byte(out), &result); e != nil || result.Data.Created != 0 || result.Data.Skipped != 2 {
		t.Fatalf("recommit should skip duplicates: %s", out)
	}
	// Wrong template is rejected up front.
	var badBody bytes.Buffer
	m2 := multipart.NewWriter(&badBody)
	fw2, _ := m2.CreateFormFile("file", "模型测点导入.xlsx")
	_, _ = fw2.Write(templateWorkbook(t,
		[]string{"序号", "点位分组", "点位名称", "点位标识", "点位类型", "是否为数组", "读写模式", "计量单位", "格式化", "点位描述"},
		[][]string{{"1", "", "温度", "T1", "Float", "False", "R", "", "", ""}}))
	_ = m2.Close()
	req2 := httptest.NewRequest("POST", "http://127.0.0.1/api/v1/connection-imports/preview", &badBody)
	req2.Header.Set("Content-Type", m2.FormDataContentType())
	req2.Header.Set("X-CSRF-Token", "csrf")
	req2.AddCookie(&http.Cookie{Name: "session", Value: "token"})
	w2 := httptest.NewRecorder()
	router.ServeHTTP(w2, req2)
	if w2.Code != 400 {
		t.Fatalf("wrong template accepted: %d %s", w2.Code, w2.Body.String())
	}
}
