package importer

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

func strategyCommit(engine *gin.Engine, batch string, version int, screens []gin.H) *httptest.ResponseRecorder {
	return stagePost(engine, "/api/v1/imports/"+batch+"/commit/per-screen", gin.H{"expectedVersion": version, "screens": screens})
}

func decodeCommit(t *testing.T, res *httptest.ResponseRecorder) struct {
	Data struct {
		Version   int `json:"version"`
		Committed int `json:"committed"`
		Failed    int `json:"failed"`
		Skipped   int `json:"skipped"`
		Screens   []struct {
			ID      string `json:"id"`
			Name    string `json:"name"`
			Slug    string `json:"slug"`
			Status  string `json:"status"`
			Message string `json:"message"`
		} `json:"screens"`
	} `json:"data"`
} {
	var parsed struct {
		Data struct {
			Version   int `json:"version"`
			Committed int `json:"committed"`
			Failed    int `json:"failed"`
			Skipped   int `json:"skipped"`
			Screens   []struct {
				ID      string `json:"id"`
				Name    string `json:"name"`
				Slug    string `json:"slug"`
				Status  string `json:"status"`
				Message string `json:"message"`
			} `json:"screens"`
		} `json:"data"`
	}
	if err := json.Unmarshal(res.Body.Bytes(), &parsed); err != nil {
		t.Fatal(err)
	}
	return parsed
}

func TestPerScreenNameConflictSkipAndRename(t *testing.T) {
	t.Run("skip", func(t *testing.T) {
		f := newPerScreenFixture(t)
		if _, err := f.db.Exec(`INSERT INTO screens(id,name,name_norm,slug,mode,created_ms,updated_ms) VALUES('existing','冲突画面','冲突画面','existing-slug','editable',0,0)`); err != nil {
			t.Fatal(err)
		}
		res := strategyCommit(f.r, f.batch, 1, []gin.H{
			{"id": f.screenA, "name": "成功画面", "slug": "ok-screen"},
			{"id": f.screenB, "name": "冲突画面", "slug": "conflict-screen", "nameConflict": "skip"},
		})
		if res.Code != 200 {
			t.Fatalf("skip commit: %d %s", res.Code, res.Body)
		}
		parsed := decodeCommit(t, res)
		if parsed.Data.Committed != 1 || parsed.Data.Failed != 0 || parsed.Data.Skipped != 1 {
			t.Fatalf("skip counts: %+v", parsed.Data)
		}
		statuses := map[string]string{}
		for _, screen := range parsed.Data.Screens {
			statuses[screen.ID] = screen.Status
		}
		if statuses[f.screenA] != "committed" || statuses[f.screenB] != "skipped" {
			t.Fatalf("skip statuses: %+v", parsed.Data.Screens)
		}
		var created, skipped int
		if err := f.db.QueryRow(`SELECT (SELECT count(*) FROM screens WHERE name='成功画面'),(SELECT count(*) FROM import_screens WHERE status='skipped')`).Scan(&created, &skipped); err != nil || created != 1 || skipped != 1 {
			t.Fatalf("skip db: created=%d skipped=%d err=%v", created, skipped, err)
		}
		if err := f.db.QueryRow(`SELECT count(*) FROM import_diagnostics WHERE batch_id=? AND code='COMMIT_SKIPPED'`, f.batch).Scan(&created); err != nil || created != 1 {
			t.Fatalf("skip diagnostic: %d %v", created, err)
		}
	})
	t.Run("rename", func(t *testing.T) {
		f := newPerScreenFixture(t)
		if _, err := f.db.Exec(`INSERT INTO screens(id,name,name_norm,slug,mode,created_ms,updated_ms) VALUES('existing','冲突画面','冲突画面','existing-slug','editable',0,0)`); err != nil {
			t.Fatal(err)
		}
		res := strategyCommit(f.r, f.batch, 1, []gin.H{
			{"id": f.screenA, "name": "成功画面", "slug": "ok-screen"},
			{"id": f.screenB, "name": "冲突画面", "slug": "conflict-screen", "nameConflict": "rename"},
		})
		if res.Code != 200 {
			t.Fatalf("rename commit: %d %s", res.Code, res.Body)
		}
		parsed := decodeCommit(t, res)
		if parsed.Data.Committed != 2 || parsed.Data.Failed != 0 || parsed.Data.Skipped != 0 {
			t.Fatalf("rename counts: %+v", parsed.Data)
		}
		var name, slug string
		if err := f.db.QueryRow(`SELECT name,slug FROM screens WHERE id<>? AND name=?`, "existing", "冲突画面 (2)").Scan(&name, &slug); err != nil || name != "冲突画面 (2)" || slug != "conflict-screen" {
			t.Fatalf("renamed screen: %q %q %v", name, slug, err)
		}
		var original int
		if err := f.db.QueryRow(`SELECT count(*) FROM screens WHERE id='existing' AND name='冲突画面' AND slug='existing-slug'`).Scan(&original); err != nil || original != 1 {
			t.Fatalf("original screen changed: %d %v", original, err)
		}
	})
	t.Run("rename slug only", func(t *testing.T) {
		f := newPerScreenFixture(t)
		if _, err := f.db.Exec(`INSERT INTO screens(id,name,name_norm,slug,mode,created_ms,updated_ms) VALUES('existing','已有画面','已有画面','taken-screen','editable',0,0)`); err != nil {
			t.Fatal(err)
		}
		res := strategyCommit(f.r, f.batch, 1, []gin.H{
			{"id": f.screenA, "name": "新画面", "slug": "taken-screen", "nameConflict": "rename"},
		})
		if res.Code != 200 {
			t.Fatalf("slug rename: %d %s", res.Code, res.Body)
		}
		parsed := decodeCommit(t, res)
		if parsed.Data.Committed != 1 || parsed.Data.Skipped != 0 {
			t.Fatalf("slug rename counts: %+v", parsed.Data)
		}
		var slug string
		if err := f.db.QueryRow(`SELECT slug FROM screens WHERE id<>? AND name=?`, "existing", "新画面").Scan(&slug); err != nil || slug != "taken-screen-2" {
			t.Fatalf("slug renamed: %q %v", slug, err)
		}
	})
	t.Run("invalid strategy", func(t *testing.T) {
		f := newPerScreenFixture(t)
		res := strategyCommit(f.r, f.batch, 1, []gin.H{{"id": f.screenA, "name": "画面A", "slug": "screen-a", "nameConflict": "merge"}})
		if res.Code != 400 {
			t.Fatalf("invalid strategy: %d %s", res.Code, res.Body)
		}
		var version, staged int
		if err := f.db.QueryRow(`SELECT version,(SELECT count(*) FROM import_screens WHERE status='staged') FROM import_batches WHERE id=?`, f.batch).Scan(&version, &staged); err != nil || version != 1 || staged != 2 {
			t.Fatalf("batch changed by invalid strategy: version=%d staged=%d %v", version, staged, err)
		}
	})
}

func TestPerScreenOverwriteReplacesDraftOnly(t *testing.T) {
	t.Run("overwrite draft", func(t *testing.T) {
		f := newPerScreenFixture(t)
		if _, err := f.db.Exec(`INSERT INTO screens(id,name,name_norm,slug,mode,created_ms,updated_ms) VALUES('existing','既有画面','既有画面','conflict-screen','editable',0,0)`); err != nil {
			t.Fatal(err)
		}
		if _, err := f.db.Exec(`INSERT INTO screen_versions(id,screen_id,revision,scene_json,scene_sha256,created_ms,note) VALUES('old-version','existing',1,'{}','` + strings.Repeat("0", 64) + `',0,'old')`); err != nil {
			t.Fatal(err)
		}
		if _, err := f.db.Exec(`UPDATE screens SET draft_version_id='old-version',published_version_id='old-version' WHERE id='existing'`); err != nil {
			t.Fatal(err)
		}
		res := strategyCommit(f.r, f.batch, 1, []gin.H{{"id": f.screenB, "name": "任意名称", "slug": "conflict-screen", "nameConflict": "overwrite"}})
		if res.Code != 200 {
			t.Fatalf("overwrite commit: %d %s", res.Code, res.Body)
		}
		parsed := decodeCommit(t, res)
		if parsed.Data.Committed != 1 || parsed.Data.Failed != 0 || len(parsed.Data.Screens) != 1 {
			t.Fatalf("overwrite counts: %+v", parsed.Data)
		}
		screen := parsed.Data.Screens[0]
		if screen.Status != "committed" || screen.Name != "既有画面" || screen.Slug != "conflict-screen" || !strings.Contains(screen.Message, "覆盖") {
			t.Fatalf("overwrite result: %+v", screen)
		}
		var count, versions int
		if err := f.db.QueryRow(`SELECT (SELECT count(*) FROM screens),(SELECT count(*) FROM screen_versions WHERE screen_id='existing')`).Scan(&count, &versions); err != nil || count != 1 || versions != 2 {
			t.Fatalf("overwrite db: screens=%d versions=%d %v", count, versions, err)
		}
		var published, draft string
		if err := f.db.QueryRow(`SELECT published_version_id,draft_version_id FROM screens WHERE id='existing'`).Scan(&published, &draft); err != nil || published != "old-version" || draft == "old-version" {
			t.Fatalf("overwrite pointers: published=%q draft=%q %v", published, draft, err)
		}
		var revision int64
		if err := f.db.QueryRow(`SELECT revision FROM screen_versions WHERE id=?`, draft).Scan(&revision); err != nil || revision != 2 {
			t.Fatalf("overwrite revision: %d %v", revision, err)
		}
		var importStatus, target string
		if err := f.db.QueryRow(`SELECT status,COALESCE(target_screen_id,'') FROM import_screens WHERE id=?`, f.screenB).Scan(&importStatus, &target); err != nil || importStatus != "committed" || target != "existing" {
			t.Fatalf("overwrite import: %s %s %v", importStatus, target, err)
		}
	})
	t.Run("missing target", func(t *testing.T) {
		f := newPerScreenFixture(t)
		res := strategyCommit(f.r, f.batch, 1, []gin.H{{"id": f.screenB, "name": "任意名称", "slug": "no-such-slug", "nameConflict": "overwrite"}})
		if res.Code != 200 {
			t.Fatalf("missing target: %d %s", res.Code, res.Body)
		}
		parsed := decodeCommit(t, res)
		if parsed.Data.Failed != 1 || parsed.Data.Screens[0].Status != "failed" || !strings.Contains(parsed.Data.Screens[0].Message, "覆盖目标") {
			t.Fatalf("missing target result: %+v", parsed.Data)
		}
	})
	t.Run("matching expected screen version", func(t *testing.T) {
		f := newPerScreenFixture(t)
		if _, err := f.db.Exec(`INSERT INTO screens(id,name,name_norm,slug,mode,created_ms,updated_ms) VALUES('existing','既有画面','既有画面','conflict-screen','editable',0,0)`); err != nil {
			t.Fatal(err)
		}
		expected := int64(1)
		res := strategyCommit(f.r, f.batch, 1, []gin.H{{"id": f.screenB, "name": "任意名称", "slug": "conflict-screen", "nameConflict": "overwrite", "expectedScreenVersion": expected}})
		if res.Code != 200 {
			t.Fatalf("cas overwrite: %d %s", res.Code, res.Body)
		}
		parsed := decodeCommit(t, res)
		if parsed.Data.Committed != 1 || parsed.Data.Failed != 0 {
			t.Fatalf("cas overwrite counts: %+v", parsed.Data)
		}
		var version int64
		if err := f.db.QueryRow(`SELECT version FROM screens WHERE id='existing'`).Scan(&version); err != nil || version != 2 {
			t.Fatalf("cas bumped version = %d %v, want 2", version, err)
		}
	})
	t.Run("stale expected screen version", func(t *testing.T) {
		f := newPerScreenFixture(t)
		if _, err := f.db.Exec(`INSERT INTO screens(id,name,name_norm,slug,mode,created_ms,updated_ms) VALUES('existing','既有画面','既有画面','conflict-screen','editable',0,0)`); err != nil {
			t.Fatal(err)
		}
		if _, err := f.db.Exec(`INSERT INTO screen_versions(id,screen_id,revision,scene_json,scene_sha256,created_ms,note) VALUES('old-version','existing',1,'{}','` + strings.Repeat("0", 64) + `',0,'old')`); err != nil {
			t.Fatal(err)
		}
		if _, err := f.db.Exec(`UPDATE screens SET draft_version_id='old-version',version=2 WHERE id='existing'`); err != nil {
			t.Fatal(err)
		}
		stale := int64(1)
		res := strategyCommit(f.r, f.batch, 1, []gin.H{{"id": f.screenB, "name": "任意名称", "slug": "conflict-screen", "nameConflict": "overwrite", "expectedScreenVersion": stale}})
		if res.Code != 200 {
			t.Fatalf("stale overwrite: %d %s", res.Code, res.Body)
		}
		parsed := decodeCommit(t, res)
		if parsed.Data.Failed != 1 || parsed.Data.Screens[0].Status != "failed" || !strings.Contains(parsed.Data.Screens[0].Message, "版本已变化") {
			t.Fatalf("stale overwrite result: %+v", parsed.Data)
		}
		var draft, version string
		if err := f.db.QueryRow(`SELECT COALESCE(draft_version_id,''),CAST(version AS TEXT) FROM screens WHERE id='existing'`).Scan(&draft, &version); err != nil || draft != "old-version" || version != "2" {
			t.Fatalf("stale overwrite mutated target: draft=%q version=%q %v", draft, version, err)
		}
	})
}
