package transport

import (
	"bytes"
	"encoding/csv"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"testing"
	"time"
)

// Exercise the HTTP parser, persisted preview, conflict batches and commit
// transaction together. No collector runs; even the synthetic HT connection
// is disabled, and the fixture contains no reachable endpoint.
func TestPointImportFormatsAcrossConflictBatches(t *testing.T) {
	sizes := []int{199, 200, 201}
	if os.Getenv("MINISCADA_POINT_IMPORT_CAPACITY") == "1" {
		sizes = append(sizes, 10000)
	}
	for _, kind := range []string{"csv", "xlsx", "compatible"} {
		for _, count := range sizes {
			t.Run(fmt.Sprintf("%s/%d", kind, count), func(t *testing.T) {
				h := newViewHarness(t)
				db := h.s.db
				name, protocol := "demo", "simulator"
				if kind == "compatible" {
					name, protocol = "Modbus-1", "modbus_tcp"
				}
				if _, err := db.Exec("INSERT INTO connections(id,name,protocol,enabled,options_json,created_ms,updated_ms) VALUES('c',?,?,0,'{}',0,0)", name, protocol); err != nil {
					t.Fatal(err)
				}
				code := func(n int) string { return fmt.Sprintf("PT-%05d", n) }
				rows := make([][]string, count)
				models := make([][]string, count)
				for i := range rows {
					id := code(i)
					label := fmt.Sprintf("泵站-%03d", i%251)
					if kind == "compatible" {
						models[i] = []string{strconv.Itoa(i + 1), label, "压力" + id, id, "Float", "False", "R", "MPa", "", "压力"}
						rows[i] = []string{name, label, id, "1", strconv.Itoa(400001 + 2*i), "Float", "False", "", "", "0", "1", "False", "0", "", "1", "10", ""}
					} else {
						rows[i] = []string{name, label, id, "压力" + id, id, "float64", "MPa", "", "1000", "off", "10000", "0", "1", "0", "false", "false", `{"kind":"constant","value":42}`}
					}
				}
				var content bytes.Buffer
				form := multipart.NewWriter(&content)
				add := func(field, filename string, b []byte) {
					t.Helper()
					part, err := form.CreateFormFile(field, filename)
					if err != nil {
						t.Fatal(err)
					}
					if _, err = part.Write(b); err != nil {
						t.Fatal(err)
					}
				}
				switch kind {
				case "csv":
					var b bytes.Buffer
					writer := csv.NewWriter(&b)
					if err := writer.Write(pointCSVHeader); err != nil {
						t.Fatal(err)
					}
					if err := writer.WriteAll(rows); err != nil {
						t.Fatal(err)
					}
					add("file", "points.csv", b.Bytes())
				case "xlsx":
					add("file", "points.xlsx", templateWorkbook(t, pointCSVHeader, rows))
				case "compatible":
					add("file", "通道点位导入.xlsx", templateWorkbook(t, []string{"通道名称", "设备标识", "点位标识", "设备地址", "点位地址", "数值类型", "虚拟点", "最小值", "最大值", "基值", "系数", "取反", "死区值", "死区时间", "扫描周期", "存储间隔", "仿真表达式"}, rows))
					add("model", "模型测点导入.xlsx", templateWorkbook(t, []string{"序号", "点位分组", "点位名称", "点位标识", "点位类型", "是否为数组", "读写模式", "计量单位", "格式化", "点位描述"}, models))
					for key, value := range map[string]string{"scanUnit": "s", "historyUnit": "s", "registerBase": "0"} {
						if err := form.WriteField(key, value); err != nil {
							t.Fatal(err)
						}
					}
				}
				if err := form.Close(); err != nil {
					t.Fatal(err)
				}
				payload := content.Len()
				request := httptest.NewRequest("POST", h.base+"/api/v1/point-imports/preview", &content)
				request.Header.Set("Content-Type", form.FormDataContentType())
				request.Header.Set("Origin", h.base)
				request.Header.Set("X-CSRF-Token", "csrf")
				request.AddCookie(&http.Cookie{Name: "session", Value: "token"})
				response := httptest.NewRecorder()
				started := time.Now()
				h.router.ServeHTTP(response, request)
				previewTime := time.Since(started)
				if response.Code != 200 {
					t.Fatalf("preview HTTP %d: %.220s", response.Code, response.Body.String())
				}
				var preview struct {
					ID                string
					Ready             bool
					Errors, Conflicts int
					Rows              []importPoint
				}
				h.data(response, &preview)
				if !preview.Ready || preview.Errors != 0 || preview.Conflicts != 0 || preview.ID == "" || len(preview.Rows) != count {
					t.Fatalf("ready=%t errors=%d conflicts=%d rows=%d preview=%.440s", preview.Ready, preview.Errors, preview.Conflicts, len(preview.Rows), response.Body.String())
				}
				for i, row := range preview.Rows {
					if row.Line != i+2 || row.Status != "ready" || row.Code != code(i) || row.ConnectionID != "c" || row.SourceKey == "" {
						t.Fatalf("unexpected row %d: %+v", i, row)
					}
				}
				checkCount := func(want int) {
					t.Helper()
					var n int
					if err := db.QueryRow("SELECT COUNT(*) FROM points").Scan(&n); err != nil || n != want {
						t.Fatalf("count=%d want %d: %v", n, want, err)
					}
				}
				checkCount(0)
				commit := func() *httptest.ResponseRecorder {
					return h.do("POST", "/api/v1/point-imports/"+preview.ID+"/commit", map[string]int{"expectedVersion": 1}, true)
				}
				skipped := 0
				if count == 201 {
					// A late write error must roll back the previous 200 inserts, including
					// the preview status. Retrying after the failure should still be possible.
					if _, err := db.Exec("CREATE TEMP TRIGGER fail_last_import BEFORE INSERT ON points WHEN NEW.code='PT-00200' BEGIN SELECT RAISE(ABORT,'synthetic final row failure'); END"); err != nil {
						t.Fatal(err)
					}
					if res := commit(); res.Code != 409 {
						t.Fatalf("late error HTTP %d: %.180s", res.Code, res.Body.String())
					}
					checkCount(0)
					if _, err := db.Exec("DROP TRIGGER fail_last_import"); err != nil {
						t.Fatal(err)
					}
					// A pre-existing code, in contrast, is an intentional skip. It must
					// not replace the point that appeared after the preview.
					if _, err := db.Exec("INSERT INTO points(id,connection_id,code,name,device_label,source_key,source_json,type,created_ms,updated_ms) VALUES('other','c',?,'占用','泵站-200','external-key','{}','float64',0,0)", code(200)); err != nil {
						t.Fatal(err)
					}
					skipped = 1
				}
				started = time.Now()
				res := commit()
				commitTime := time.Since(started)
				if res.Code != 200 {
					t.Fatalf("commit HTTP %d: %.180s", res.Code, res.Body.String())
				}
				var result struct{ Created, Skipped int }
				h.data(res, &result)
				if result.Created != count-skipped || result.Skipped != skipped {
					t.Fatalf("commit: %+v", result)
				}
				checkCount(count)
				if skipped > 0 {
					var original int
					if err := db.QueryRow("SELECT COUNT(*) FROM points WHERE id='other' AND code=? AND source_key='external-key'", code(200)).Scan(&original); err != nil || original != 1 {
						t.Fatalf("competing point changed: %v", err)
					}
				}
				var labels int
				if err := db.QueryRow("SELECT COUNT(DISTINCT device_label) FROM points").Scan(&labels); err != nil || labels != min(count, 251) {
					t.Fatalf("labels=%d: %v", labels, err)
				}
				if retry := commit(); retry.Code != 409 {
					t.Fatalf("stale retry HTTP %d", retry.Code)
				}
				checkCount(count)
				t.Logf("rows=%d labels=%d payload=%d preview=%s commit=%s", count, labels, payload, previewTime, commitTime)
			})
		}
	}
}
