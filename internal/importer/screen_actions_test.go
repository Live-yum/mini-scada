package importer

import (
	"encoding/json"
	"os"
	"testing"

	"github.com/gin-gonic/gin"
	"mini-scada/internal/storage/staging"
)

func TestScreenCancelAndRetry(t *testing.T) {
	t.Run("cancel single staged screen", func(t *testing.T) {
		f := newPerScreenFixture(t)
		res := stagePost(f.r, "/api/v1/imports/"+f.batch+"/screens/"+f.screenA+"/cancel", gin.H{"expectedVersion": 1})
		if res.Code != 200 {
			t.Fatalf("cancel: %d %s", res.Code, res.Body)
		}
		var status string
		var version int
		if err := f.db.QueryRow(`SELECT s.status,b.version FROM import_screens s JOIN import_files fi ON fi.id=s.file_id JOIN import_batches b ON b.id=fi.batch_id WHERE s.id=?`, f.screenA).Scan(&status, &version); err != nil || status != "cancelled" || version != 2 {
			t.Fatalf("cancel db: %s %d %v", status, version, err)
		}
		res = stagePost(f.r, "/api/v1/imports/"+f.batch+"/commit", gin.H{"expectedVersion": 2, "screens": []gin.H{{"id": f.screenB, "name": "仅剩画面", "slug": "only-left"}}})
		if res.Code != 200 {
			t.Fatalf("commit after cancel: %d %s", res.Code, res.Body)
		}
		if res = stagePost(f.r, "/api/v1/imports/"+f.batch+"/screens/"+f.screenA+"/cancel", gin.H{"expectedVersion": 3}); res.Code != 409 {
			t.Fatalf("cancel after commit: %d %s", res.Code, res.Body)
		}
	})
	t.Run("retry failed screen as new batch", func(t *testing.T) {
		f := newPerScreenFixture(t)
		if _, err := f.db.Exec(`INSERT INTO screens(id,name,name_norm,slug,mode,created_ms,updated_ms) VALUES('existing','冲突画面','冲突画面','existing-slug','editable',0,0)`); err != nil {
			t.Fatal(err)
		}
		res := stagePost(f.r, "/api/v1/imports/"+f.batch+"/commit/per-screen", gin.H{"expectedVersion": 1, "screens": []gin.H{{"id": f.screenA, "name": "成功画面", "slug": "ok-screen"}, {"id": f.screenB, "name": "冲突画面", "slug": "conflict-screen"}}})
		if res.Code != 200 {
			t.Fatalf("per-screen commit: %d %s", res.Code, res.Body)
		}
		var payload struct {
			Data struct {
				Committed int `json:"committed"`
				Failed    int `json:"failed"`
			} `json:"data"`
		}
		if err := json.Unmarshal(res.Body.Bytes(), &payload); err != nil || payload.Data.Committed != 1 || payload.Data.Failed != 1 {
			t.Fatalf("per-screen counts: %s", res.Body)
		}
		root, err := staging.Root(f.dir)
		if err != nil {
			t.Fatal(err)
		}
		failedPath, err := staging.Path(root, f.batch, f.screenB)
		if err != nil {
			t.Fatal(err)
		}
		if _, statErr := os.Stat(failedPath); statErr != nil {
			t.Fatalf("failed staged file must be kept: %v", statErr)
		}
		res = stagePost(f.r, "/api/v1/imports/"+f.batch+"/screens/"+f.screenB+"/retry", gin.H{})
		if res.Code != 200 {
			t.Fatalf("retry: %d %s", res.Code, res.Body)
		}
		var retry struct {
			Data struct {
				BatchID  string `json:"batchId"`
				ScreenID string `json:"screenId"`
				Version  int    `json:"version"`
			} `json:"data"`
		}
		if err = json.Unmarshal(res.Body.Bytes(), &retry); err != nil || retry.Data.BatchID == "" || retry.Data.ScreenID == "" || retry.Data.Version != 1 {
			t.Fatalf("retry payload: %s %v", res.Body, err)
		}
		var oldStatus, newStatus, newKey, oldKey string
		if err = f.db.QueryRow(`SELECT s.status FROM import_screens s WHERE s.id=?`, f.screenB).Scan(&oldStatus); err != nil || oldStatus != "retried" {
			t.Fatalf("old screen status: %q %v", oldStatus, err)
		}
		if err = f.db.QueryRow(`SELECT s.status,s.staging_key FROM import_screens s JOIN import_files fi ON fi.id=s.file_id WHERE s.id=? AND fi.batch_id=?`, retry.Data.ScreenID, retry.Data.BatchID).Scan(&newStatus, &newKey); err != nil || newStatus != "staged" {
			t.Fatalf("retry screen: %q %q %v", newStatus, newKey, err)
		}
		if err = f.db.QueryRow(`SELECT staging_key FROM import_screens WHERE id=?`, f.screenB).Scan(&oldKey); err != nil || newKey != oldKey {
			t.Fatalf("staging key copied: %q %q %v", newKey, oldKey, err)
		}
		res = stagePost(f.r, "/api/v1/imports/"+retry.Data.BatchID+"/commit/per-screen", gin.H{"expectedVersion": 1, "screens": []gin.H{{"id": retry.Data.ScreenID, "name": "冲突画面", "slug": "conflict-screen", "nameConflict": "rename"}}})
		if res.Code != 200 {
			t.Fatalf("commit retried: %d %s", res.Code, res.Body)
		}
		var created int
		if err = f.db.QueryRow(`SELECT count(*) FROM screens WHERE name=?`, "冲突画面 (2)").Scan(&created); err != nil || created != 1 {
			t.Fatalf("retried screen created: %d %v", created, err)
		}
		if res = stagePost(f.r, "/api/v1/imports/"+f.batch+"/screens/"+f.screenA+"/retry", gin.H{}); res.Code != 409 {
			t.Fatalf("retry non-failed: %d %s", res.Code, res.Body)
		}
		if res = stagePost(f.r, "/api/v1/imports/"+f.batch+"/screens/"+f.screenB+"/retry", gin.H{}); res.Code != 409 {
			t.Fatalf("double retry: %d %s", res.Code, res.Body)
		}
	})
}

func TestPerScreenChunkedCommit(t *testing.T) {
	f := newPerScreenFixture(t)
	invalid := stagePost(f.r, "/api/v1/imports/"+f.batch+"/commit/per-screen", gin.H{"expectedVersion": 1, "partIndex": 3, "partTotal": 2, "screens": []gin.H{{"id": f.screenA, "name": "画面A", "slug": "screen-a"}}})
	if invalid.Code != 400 {
		t.Fatalf("invalid parts: %d %s", invalid.Code, invalid.Body)
	}
	first := stagePost(f.r, "/api/v1/imports/"+f.batch+"/commit/per-screen", gin.H{"expectedVersion": 1, "partIndex": 1, "partTotal": 2, "screens": []gin.H{{"id": f.screenA, "name": "画面A", "slug": "screen-a"}}})
	if first.Code != 200 {
		t.Fatalf("part 1: %d %s", first.Code, first.Body)
	}
	var parsed struct {
		Data struct {
			Version   int  `json:"version"`
			Committed int  `json:"committed"`
			Final     bool `json:"final"`
		} `json:"data"`
	}
	if err := json.Unmarshal(first.Body.Bytes(), &parsed); err != nil || parsed.Data.Version != 2 || parsed.Data.Committed != 1 || parsed.Data.Final {
		t.Fatalf("part 1 payload: %s %v", first.Body, err)
	}
	var status string
	var version int
	if err := f.db.QueryRow(`SELECT status,version FROM import_batches WHERE id=?`, f.batch).Scan(&status, &version); err != nil || status != "staged" || version != 2 {
		t.Fatalf("batch after part 1: %s %d %v", status, version, err)
	}
	var committedA, stagedB int
	if err := f.db.QueryRow(`SELECT (SELECT count(*) FROM import_screens WHERE id=? AND status='committed'),(SELECT count(*) FROM import_screens WHERE id=? AND status='staged')`, f.screenA, f.screenB).Scan(&committedA, &stagedB); err != nil || committedA != 1 || stagedB != 1 {
		t.Fatalf("screens after part 1: %d %d %v", committedA, stagedB, err)
	}
	stale := stagePost(f.r, "/api/v1/imports/"+f.batch+"/commit/per-screen", gin.H{"expectedVersion": 1, "partIndex": 2, "partTotal": 2, "screens": []gin.H{{"id": f.screenB, "name": "画面B", "slug": "screen-b"}}})
	if stale.Code != 409 {
		t.Fatalf("stale part: %d %s", stale.Code, stale.Body)
	}
	last := stagePost(f.r, "/api/v1/imports/"+f.batch+"/commit/per-screen", gin.H{"expectedVersion": 2, "partIndex": 2, "partTotal": 2, "screens": []gin.H{{"id": f.screenB, "name": "画面B", "slug": "screen-b"}}})
	if last.Code != 200 {
		t.Fatalf("part 2: %d %s", last.Code, last.Body)
	}
	if err := json.Unmarshal(last.Body.Bytes(), &parsed); err != nil || parsed.Data.Version != 3 || !parsed.Data.Final {
		t.Fatalf("part 2 payload: %s %v", last.Body, err)
	}
	var finalStatus string
	if err := f.db.QueryRow(`SELECT status,version FROM import_batches WHERE id=?`, f.batch).Scan(&finalStatus, &version); err != nil || finalStatus != "committed" || version != 3 {
		t.Fatalf("batch after part 2: %s %d %v", finalStatus, version, err)
	}
	var created int
	if err := f.db.QueryRow(`SELECT count(*) FROM screens WHERE slug IN ('screen-a','screen-b')`).Scan(&created); err != nil || created != 2 {
		t.Fatalf("chunked screens: %d %v", created, err)
	}
}
