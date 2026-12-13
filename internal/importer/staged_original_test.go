package importer

import (
	"bytes"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestStageRetainsDownloadableOriginal(t *testing.T) {
	r, db, _ := stagedTestRouter(t)
	data := twoScreenZip(t)
	res := stageUpload(t, r, "sample.zip", data)
	reply := parseStage(t, res)
	batch := reply.Data.ID
	var storageKey string
	var size int64
	if e := db.QueryRow(`SELECT storage_key,size_bytes FROM import_files WHERE batch_id=?`, batch).Scan(&storageKey, &size); e != nil {
		t.Fatal(e)
	}
	if storageKey != "originals/"+batch || size != int64(len(data)) {
		t.Fatalf("file row: %q %d", storageKey, size)
	}
	var retained int
	if e := db.QueryRow(`SELECT count(*) FROM import_diagnostics WHERE batch_id=? AND code='SOURCE_RETAINED'`, batch).Scan(&retained); e != nil || retained != 1 {
		t.Fatalf("retained diagnostic: %d %v", retained, e)
	}
	download := stageGet(r, "/api/v1/imports/"+batch+"/original")
	if download.Code != 200 || !bytes.Equal(download.Body.Bytes(), data) {
		t.Fatalf("download: %d %d bytes", download.Code, download.Body.Len())
	}
	if disposition := download.Header().Get("Content-Disposition"); !strings.Contains(disposition, "attachment") || !strings.Contains(disposition, "sample.zip") {
		t.Fatalf("disposition: %q", disposition)
	}
	anonymous := httptest.NewRequest("GET", "/api/v1/imports/"+batch+"/original", nil)
	anonymousResponse := httptest.NewRecorder()
	r.ServeHTTP(anonymousResponse, anonymous)
	if anonymousResponse.Code != 401 {
		t.Fatalf("anonymous download: %d", anonymousResponse.Code)
	}
	missing := stageGet(r, "/api/v1/imports/"+strings.Repeat("a", 32)+"/original")
	if missing.Code != 404 {
		t.Fatalf("missing download: %d", missing.Code)
	}
}
