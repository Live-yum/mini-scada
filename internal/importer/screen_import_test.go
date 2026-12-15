package importer

import (
	"bytes"
	"encoding/json"
	"mime/multipart"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
)

func postScreenImport(t *testing.T, r *gin.Engine, screenID, name string, content []byte, form map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	part, err := writer.CreateFormFile("file", name)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = part.Write(content); err != nil {
		t.Fatal(err)
	}
	for key, value := range form {
		if err = writer.WriteField(key, value); err != nil {
			t.Fatal(err)
		}
	}
	if err = writer.Close(); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest("POST", "/api/v1/screens/"+screenID+"/import", &body)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	req.Header.Set("X-Auth", "yes")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

func pollImportTask(t *testing.T, r *gin.Engine, id string) map[string]any {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	var task map[string]any
	for time.Now().Before(deadline) {
		req := httptest.NewRequest("GET", "/api/v1/import-tasks/"+id, nil)
		req.Header.Set("X-Auth", "yes")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		if w.Code != 200 {
			t.Fatalf("task status: %d %s", w.Code, w.Body)
		}
		var envelope struct {
			Data map[string]any `json:"data"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &envelope); err != nil {
			t.Fatal(err)
		}
		task = envelope.Data
		status, _ := task["status"].(string)
		if status == "completed" || status == "failed" || status == "cancelled" {
			return task
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("task never settled: %+v", task)
	return nil
}

func createdTaskID(t *testing.T, res *httptest.ResponseRecorder) string {
	t.Helper()
	if res.Code != 202 {
		t.Fatalf("screen import: %d %s", res.Code, res.Body)
	}
	var created struct {
		Data struct {
			ID     string `json:"id"`
			Kind   string `json:"kind"`
			Target string `json:"targetScreenId"`
		} `json:"data"`
	}
	if err := json.Unmarshal(res.Body.Bytes(), &created); err != nil || created.Data.ID == "" {
		t.Fatalf("payload: %s %v", res.Body, err)
	}
	if created.Data.Kind != "screen-import" || created.Data.Target == "" {
		t.Fatalf("payload meta: %s", res.Body)
	}
	return created.Data.ID
}

func TestScreenImportCommitsDraft(t *testing.T) {
	r, db, _ := inlineStageRouter(t)
	if _, err := db.Exec(`INSERT INTO screens(id,name,name_norm,slug,mode,created_ms,updated_ms) VALUES('aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa','目标画面','目标画面','target-screen','editable',0,0)`); err != nil {
		t.Fatal(err)
	}
	res := postScreenImport(t, r, "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", "inline.json", inlineHT(t, 42), map[string]string{"expectedVersion": "1", "width": "400", "height": "300"})
	task := pollImportTask(t, r, createdTaskID(t, res))
	if task["status"] != "completed" {
		t.Fatalf("task: %+v", task)
	}
	if task["kind"] != "screen-import" || task["targetScreenId"] != "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa" {
		t.Fatalf("task meta: %+v", task)
	}
	draft, _ := task["draftVersionId"].(string)
	if draft == "" || task["screenVersion"].(float64) != 2 {
		t.Fatalf("task outcome: %+v", task)
	}
	var version int
	var draftID string
	var status string
	if err := db.QueryRow(`SELECT version,draft_version_id,(SELECT status FROM import_batches WHERE id=?) FROM screens WHERE id='aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa'`, task["batchId"]).Scan(&version, &draftID, &status); err != nil {
		t.Fatal(err)
	}
	if version != 2 || draftID != draft || status != "committed" {
		t.Fatalf("db: version=%d draft=%q batch=%q", version, draftID, status)
	}
	summary, _ := task["diagnosticSummary"].(map[string]any)
	if summary == nil {
		t.Fatalf("diagnostic summary missing: %+v", task)
	}
}

func TestScreenImportVersionConflictLeavesScreenUntouched(t *testing.T) {
	r, db, _ := inlineStageRouter(t)
	if _, err := db.Exec(`INSERT INTO screens(id,name,name_norm,slug,mode,created_ms,updated_ms) VALUES('aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa','目标画面','目标画面','target-screen','editable',0,0)`); err != nil {
		t.Fatal(err)
	}
	res := postScreenImport(t, r, "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", "inline.json", inlineHT(t, 7), map[string]string{"expectedVersion": "99", "width": "400", "height": "300"})
	task := pollImportTask(t, r, createdTaskID(t, res))
	if task["status"] != "failed" {
		t.Fatalf("task: %+v", task)
	}
	message, _ := task["error"].(string)
	if !strings.Contains(message, "版本已变化") {
		t.Fatalf("error: %q", message)
	}
	var version int
	var draft any
	if err := db.QueryRow(`SELECT version,draft_version_id FROM screens WHERE id='aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa'`).Scan(&version, &draft); err != nil {
		t.Fatal(err)
	}
	if version != 1 || draft != nil {
		t.Fatalf("screen mutated: version=%d draft=%v", version, draft)
	}
	// The transient batch must not stay staged after the failure.
	var staged int
	if err := db.QueryRow(`SELECT count(*) FROM import_batches WHERE status='staged'`).Scan(&staged); err != nil || staged != 0 {
		t.Fatalf("staged batches left: %d %v", staged, err)
	}
}

func TestScreenImportRequiresExpectedVersionAndKnownScreen(t *testing.T) {
	r, db, _ := inlineStageRouter(t)
	missing := postScreenImport(t, r, "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", "inline.json", inlineHT(t, 1), nil)
	if missing.Code != 400 {
		t.Fatalf("missing expectedVersion: %d %s", missing.Code, missing.Body)
	}
	noScreen := postScreenImport(t, r, "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", "inline.json", inlineHT(t, 1), map[string]string{"expectedVersion": "1", "width": "400", "height": "300"})
	if noScreen.Code != 404 {
		t.Fatalf("unknown screen: %d %s", noScreen.Code, noScreen.Body)
	}
	_ = db
}

func TestScreenImportReplaceRequiresConfirmation(t *testing.T) {
	r, db, _ := inlineStageRouter(t)
	if _, err := db.Exec(`INSERT INTO screens(id,name,name_norm,slug,mode,created_ms,updated_ms) VALUES('aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa','目标画面','目标画面','target-screen','editable',0,0)`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO screen_versions(id,screen_id,revision,scene_json,scene_sha256,created_ms,note) VALUES('old-version','aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa',1,'{}','` + strings.Repeat("0", 64) + `',0,'old')`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`UPDATE screens SET draft_version_id='old-version' WHERE id='aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa'`); err != nil {
		t.Fatal(err)
	}
	res := postScreenImport(t, r, "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", "inline.json", inlineHT(t, 3), map[string]string{"expectedVersion": "1", "width": "400", "height": "300"})
	task := pollImportTask(t, r, createdTaskID(t, res))
	if task["status"] != "failed" || !strings.Contains(task["error"].(string), "替换") {
		t.Fatalf("replace=false with draft: %+v", task)
	}
	var draft string
	if err := db.QueryRow(`SELECT draft_version_id FROM screens WHERE id='aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa'`).Scan(&draft); err != nil || draft != "old-version" {
		t.Fatalf("draft changed without confirmation: %q %v", draft, err)
	}
	res = postScreenImport(t, r, "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", "inline.json", inlineHT(t, 3), map[string]string{"expectedVersion": "1", "replace": "true", "width": "400", "height": "300"})
	task = pollImportTask(t, r, createdTaskID(t, res))
	if task["status"] != "completed" {
		t.Fatalf("replace=true: %+v", task)
	}
	if err := db.QueryRow(`SELECT draft_version_id FROM screens WHERE id='aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa'`).Scan(&draft); err != nil || draft == "old-version" {
		t.Fatalf("draft not replaced: %q %v", draft, err)
	}
	// Published snapshot is untouched; the old draft stays in history.
	var published any
	var versions int
	if err := db.QueryRow(`SELECT published_version_id,(SELECT count(*) FROM screen_versions WHERE screen_id='aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa') FROM screens WHERE id='aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa'`).Scan(&published, &versions); err != nil {
		t.Fatal(err)
	}
	if published != nil || versions != 2 {
		t.Fatalf("published=%v versions=%d", published, versions)
	}
}

func TestScreenImportDiagnosticsEndpoint(t *testing.T) {
	r, db, _ := inlineStageRouter(t)
	if _, err := db.Exec(`INSERT INTO screens(id,name,name_norm,slug,mode,created_ms,updated_ms) VALUES('aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa','目标画面','目标画面','target-screen','editable',0,0)`); err != nil {
		t.Fatal(err)
	}
	res := postScreenImport(t, r, "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", "inline.json", inlineHT(t, 9), map[string]string{"expectedVersion": "1", "width": "400", "height": "300"})
	task := pollImportTask(t, r, createdTaskID(t, res))
	if task["status"] != "completed" {
		t.Fatalf("task: %+v", task)
	}
	req := httptest.NewRequest("GET", "/api/v1/screens/aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa/import-diagnostics", nil)
	req.Header.Set("X-Auth", "yes")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != 200 {
		t.Fatalf("diagnostics: %d %s", w.Code, w.Body)
	}
	var payload struct {
		Data struct {
			Count int `json:"count"`
			Items []struct {
				Severity string `json:"severity"`
				Code     string `json:"code"`
			} `json:"items"`
		} `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}
	if payload.Data.Count == 0 || len(payload.Data.Items) == 0 {
		t.Fatalf("diagnostics empty: %s", w.Body)
	}
	// Candidates endpoint is available even when the import had none.
	req = httptest.NewRequest("GET", "/api/v1/screens/aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa/binding-candidates", nil)
	req.Header.Set("X-Auth", "yes")
	w = httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != 200 {
		t.Fatalf("candidates: %d %s", w.Code, w.Body)
	}
}
