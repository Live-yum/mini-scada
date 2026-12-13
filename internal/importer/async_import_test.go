package importer

import (
	"bytes"
	"encoding/json"
	"mime/multipart"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
)

func postAsyncImport(t *testing.T, r *gin.Engine, name string, content []byte) *httptest.ResponseRecorder {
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
	if err = writer.WriteField("mode", "editable"); err != nil {
		t.Fatal(err)
	}
	_ = writer.WriteField("width", "10")
	_ = writer.WriteField("height", "10")
	if err = writer.Close(); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest("POST", "/api/v1/imports", &body)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	req.Header.Set("X-Auth", "yes")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

func TestAsyncImportReturns202AndCompletes(t *testing.T) {
	r, _, _ := inlineStageRouter(t)
	res := postAsyncImport(t, r, "inline.json", inlineHT(t, 42))
	if res.Code != 202 {
		t.Fatalf("async import: %d %s", res.Code, res.Body)
	}
	var created struct {
		Data struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := json.Unmarshal(res.Body.Bytes(), &created); err != nil || created.Data.ID == "" {
		t.Fatalf("payload: %s %v", res.Body, err)
	}
	deadline := time.Now().Add(5 * time.Second)
	var task struct {
		Status  string `json:"status"`
		BatchID string `json:"batchId"`
		Error   string `json:"error"`
	}
	for time.Now().Before(deadline) {
		req := httptest.NewRequest("GET", "/api/v1/import-tasks/"+created.Data.ID, nil)
		req.Header.Set("X-Auth", "yes")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		if w.Code != 200 {
			t.Fatalf("task status: %d %s", w.Code, w.Body)
		}
		var envelope struct {
			Data json.RawMessage `json:"data"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &envelope); err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(envelope.Data, &task); err != nil {
			t.Fatal(err)
		}
		if task.Status == "completed" || task.Status == "failed" {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if task.Status != "completed" || task.BatchID == "" || task.Error != "" {
		t.Fatalf("task: %+v", task)
	}
	if len(task.BatchID) != 32 {
		t.Fatalf("batch id shape: %q", task.BatchID)
	}
}
