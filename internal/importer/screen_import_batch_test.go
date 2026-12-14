package importer

import (
	"bytes"
	"encoding/json"
	"mime/multipart"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

func postScreenImportBatch(t *testing.T, r *gin.Engine, form map[string]string, files map[string][]byte) *httptest.ResponseRecorder {
	t.Helper()
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	for name, content := range files {
		part, err := writer.CreateFormFile("files", name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = part.Write(content); err != nil {
			t.Fatal(err)
		}
	}
	for key, value := range form {
		if err := writer.WriteField(key, value); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest("POST", "/api/v1/screens/import-batch", &body)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	req.Header.Set("X-Auth", "yes")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

func TestScreenImportBatchCreatesIndependentScreens(t *testing.T) {
	r, db, _ := inlineStageRouter(t)
	res := postScreenImportBatch(t, r,
		map[string]string{"mode": "editable", "width": "100", "height": "80", "conflict": "rename"},
		map[string][]byte{
			"alpha.json": inlineHT(t, 10),
			"beta.json":  inlineHT(t, 20),
		})
	if res.Code != 202 {
		t.Fatalf("batch: %d %s", res.Code, res.Body)
	}
	var created struct {
		Data struct {
			ID   string `json:"id"`
			Kind string `json:"kind"`
		} `json:"data"`
	}
	if err := json.Unmarshal(res.Body.Bytes(), &created); err != nil || created.Data.ID == "" || created.Data.Kind != "screen-import-batch" {
		t.Fatalf("payload: %s %v", res.Body, err)
	}
	task := pollImportTask(t, r, created.Data.ID)
	if task["status"] != "completed" {
		t.Fatalf("task: %+v", task)
	}
	raw, _ := json.Marshal(task["result"])
	var outcome struct {
		Results []struct {
			File     string `json:"file"`
			Name     string `json:"name"`
			Status   string `json:"status"`
			Message  string `json:"message"`
			ScreenID string `json:"screenId"`
		} `json:"results"`
		Created int `json:"created"`
		Failed  int `json:"failed"`
	}
	if err := json.Unmarshal(raw, &outcome); err != nil {
		t.Fatal(err)
	}
	if outcome.Created != 2 || outcome.Failed != 0 || len(outcome.Results) != 2 {
		t.Fatalf("outcome: %s", raw)
	}
	for _, item := range outcome.Results {
		if item.Status != "committed" || item.ScreenID == "" {
			t.Fatalf("item: %+v", item)
		}
	}
	var count int
	if err := db.QueryRow(`SELECT count(*) FROM screens`).Scan(&count); err != nil || count != 2 {
		t.Fatalf("screens created: %d %v", count, err)
	}
	// 批次全部收尾，不占用暂存槽位。
	var staged int
	if err := db.QueryRow(`SELECT count(*) FROM import_batches WHERE status='staged'`).Scan(&staged); err != nil || staged != 0 {
		t.Fatalf("staged batches left: %d %v", staged, err)
	}
}

func TestScreenImportBatchRenameAndFailureIsolation(t *testing.T) {
	r, db, _ := inlineStageRouter(t)
	// 与既有画面同名的文件按 rename 策略自动改名；坏文件失败不影响好文件。
	if _, err := db.Exec(`INSERT INTO screens(id,name,name_norm,slug,mode,created_ms,updated_ms) VALUES('existing00000000000000000000000a','alpha','alpha','alpha','editable',0,0)`); err != nil {
		t.Fatal(err)
	}
	res := postScreenImportBatch(t, r,
		map[string]string{"width": "100", "height": "80", "conflict": "rename"},
		map[string][]byte{
			"alpha.json": inlineHT(t, 11),
			"bad.json":   []byte("not-json"),
		})
	if res.Code != 202 {
		t.Fatalf("batch: %d %s", res.Code, res.Body)
	}
	var created struct {
		Data struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := json.Unmarshal(res.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	task := pollImportTask(t, r, created.Data.ID)
	if task["status"] != "completed" {
		t.Fatalf("task: %+v", task)
	}
	raw, _ := json.Marshal(task["result"])
	var outcome struct {
		Raw []struct {
			File    string `json:"file"`
			Status  string `json:"status"`
			Name    string `json:"name"`
			Message string `json:"message"`
		} `json:"results"`
		Created int `json:"created"`
		Failed  int `json:"failed"`
	}
	if err := json.Unmarshal(raw, &outcome); err != nil {
		t.Fatal(err)
	}
	if outcome.Created != 1 || outcome.Failed != 1 {
		t.Fatalf("outcome: %s", raw)
	}
	var renamed string
	for _, item := range outcome.Raw {
		if strings.HasPrefix(item.File, "alpha") {
			if item.Status != "committed" {
				t.Fatalf("alpha: %+v", item)
			}
			renamed = item.Name
		} else if item.Status != "failed" {
			t.Fatalf("bad file should fail: %+v", item)
		}
	}
	if renamed == "alpha" {
		t.Fatalf("应自动改名避开同名画面，得到 %q", renamed)
	}
	var count int
	if err := db.QueryRow(`SELECT count(*) FROM screens`).Scan(&count); err != nil || count != 2 {
		t.Fatalf("screens: %d %v", count, err)
	}
}

func TestScreenImportBatchZIPPreservesOpenDrawing(t *testing.T) {
	r, db, _ := inlineStageRouter(t)
	const current = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	if _, err := db.Exec(`INSERT INTO screens(id,name,name_norm,slug,mode,created_ms,updated_ms,version)
 VALUES(?, 'tes','tes','tes','editable',0,0,17)`, current); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO screen_versions(id,screen_id,revision,scene_json,scene_sha256,created_ms)
 VALUES ('draft-tes',?,2,'{}','draft',0), ('published-tes',?,1,'{}','published',0)`, current, current); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`UPDATE screens SET draft_version_id='draft-tes',published_version_id='published-tes' WHERE id=?`, current); err != nil {
		t.Fatal(err)
	}
	zip := zipJSONOnly(t, "storage/displays/root/esp.json", []byte(`{"v":"1","d":[{"c":"ht.Node","i":1,"p":{"name":"背景","width":100,"height":100},"s":{"shape":"rect"}}]}`))
	const name = "ESP控制间空调"
	var first batchFileResult
	for i := 0; i < 2; i++ {
		response := postScreenImportBatch(t, r, map[string]string{"mode": "editable", "conflict": "rename"}, map[string][]byte{name + ".zip": zip})
		var created struct{ Data struct{ ID string } }
		if response.Code != 202 || json.Unmarshal(response.Body.Bytes(), &created) != nil || created.Data.ID == "" {
			t.Fatal(response.Body.String())
		}
		task := pollImportTask(t, r, created.Data.ID)
		raw, err := json.Marshal(task["result"])
		if err != nil {
			t.Fatal(err)
		}
		var result batchOutcome
		if json.Unmarshal(raw, &result) != nil || result.Created != 1 || result.Failed != 0 || len(result.Results) != 1 {
			t.Fatalf("unexpected import: %+v", task)
		}
		item := result.Results[0]
		if item.ScreenID == current || item.ScreenID == first.ScreenID || item.VersionID == "" || item.Name == first.Name {
			t.Fatalf("draft not independent: %+v", item)
		}
		if i == 0 {
			if item.Name != name {
				t.Fatalf("unexpected name: %s", item.Name)
			}
			first = item
		}
		var count int
		if err := db.QueryRow(`SELECT count(*) FROM screens WHERE id<>? AND draft_version_id IS NOT NULL AND published_version_id IS NULL`, current).Scan(&count); err != nil || count != i+1 {
			t.Fatalf("new drafts=%d: %v", count, err)
		}
	}
	var version int
	var draft, published string
	if err := db.QueryRow(`SELECT version,draft_version_id,published_version_id FROM screens WHERE id=?`, current).Scan(&version, &draft, &published); err != nil {
		t.Fatal(err)
	}
	if version != 17 || draft != "draft-tes" || published != "published-tes" {
		t.Fatalf("original changed: %d %s %s", version, draft, published)
	}
}
