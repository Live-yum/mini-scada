package importer

import (
	"bytes"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"testing"
)

func TestOriginalsQuotaRejectsAndReportsUsage(t *testing.T) {
	r, _, dir := stagedTestRouter(t)
	data := twoScreenZip(t)
	t.Setenv("MINISCADA_ORIGINALS_QUOTA_BYTES", strconv.Itoa(len(data)+10))
	first := stageUpload(t, r, "first.zip", data)
	if first.Code != 200 {
		t.Fatalf("first stage: %d %s", first.Code, first.Body)
	}
	usageResponse := stageGet(r, "/api/v1/imports/originals/usage")
	if usageResponse.Code != 200 {
		t.Fatalf("usage: %d %s", usageResponse.Code, usageResponse.Body)
	}
	var payload struct {
		Data struct {
			Files      int   `json:"files"`
			Bytes      int64 `json:"bytes"`
			QuotaBytes int64 `json:"quotaBytes"`
		} `json:"data"`
	}
	if err := json.Unmarshal(usageResponse.Body.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}
	if payload.Data.Files != 1 || payload.Data.Bytes != int64(len(data)) || payload.Data.QuotaBytes != int64(len(data)+10) {
		t.Fatalf("usage: %+v", payload.Data)
	}
	second := stageUpload(t, r, "second.zip", data)
	if second.Code != 507 || !bytes.Contains(second.Body.Bytes(), []byte("QUOTA_EXCEEDED")) {
		t.Fatalf("second stage: %d %s", second.Code, second.Body)
	}
	entries, err := os.ReadDir(filepath.Join(dir, "import-originals"))
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Fatalf("failed stage left originals: %d", len(entries))
	}
	after := stageGet(r, "/api/v1/imports/originals/usage")
	if after.Code != 200 {
		t.Fatalf("usage after: %d", after.Code)
	}
	var afterPayload struct {
		Data struct {
			Files int   `json:"files"`
			Bytes int64 `json:"bytes"`
		} `json:"data"`
	}
	if err = json.Unmarshal(after.Body.Bytes(), &afterPayload); err != nil {
		t.Fatal(err)
	}
	if afterPayload.Data.Files != 1 || afterPayload.Data.Bytes != int64(len(data)) {
		t.Fatalf("usage changed after rejected stage: %+v", afterPayload.Data)
	}
	_ = httptest.NewRecorder
}
