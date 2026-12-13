package importer

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/gin-gonic/gin"
	"mini-scada/internal/storage/staging"
	_ "modernc.org/sqlite"
)

const (
	mapBatch  = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	mapFile   = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	mapScreen = "cccccccccccccccccccccccccccccccc"
	mapFirst  = "dddddddddddddddddddddddddddddddd"
	mapSecond = "eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee"
	mapBool   = "11111111111111111111111111111111"
	mapText   = "22222222222222222222222222222222"
	mapInt64  = "33333333333333333333333333333333"
)

type mappingFixture struct {
	r                  *gin.Engine
	db                 *sql.DB
	root, originalHash string
}

func newMappingFixture(t *testing.T) mappingFixture {
	t.Helper()
	db, err := sql.Open("sqlite", "file:"+t.Name()+"?mode=memory&cache=shared&_pragma=foreign_keys(1)")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	db.SetMaxOpenConns(1)
	schema, err := os.ReadFile("../../migrations/001_init.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(strings.TrimPrefix(string(schema), "\ufeff")); err != nil {
		t.Fatal(err)
	}
	dir, err := os.MkdirTemp("", "mini-scada-mapping-test-")
	if err != nil {
		t.Fatal(err)
	}
	root, err := staging.Root(dir)
	if err != nil {
		t.Fatal(err)
	}
	raw := []byte(`{"schemaVersion":1,"canvas":{"width":100,"height":100},"mode":"editable","layers":[{"id":"main"}],"assets":[],"objects":[{"id":"valve","type":"rect","layerId":"main","transform":[1,0,0,1,0,0],"geometry":{"width":10,"height":10},"style":{},"bindings":[],"actions":[],"extension":{"preserve":true}},{"id":"label","type":"text","layerId":"main","transform":[1,0,0,1,5,5],"geometry":{"text":"original"},"style":{},"bindings":[],"actions":[]}],"compat":{"source":{"script":"inert"}}}`)
	sum := sha256.Sum256(raw)
	hash := hex.EncodeToString(sum[:])
	path, err := staging.Path(root, mapBatch, mapScreen)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
	statements := []struct {
		query string
		args  []any
	}{
		{`INSERT INTO connections(id,name,protocol,options_json,created_ms,updated_ms) VALUES('c','c','simulator','{}',0,0)`, nil},
		{`INSERT INTO points(id,connection_id,code,name,source_key,source_json,type,created_ms,updated_ms) VALUES(?,'c','b','b','b','{}','bool',0,0),(?,'c','t','t','t','{}','text',0,0),(?,'c','i','i','i','{}','int64',0,0)`, []any{mapBool, mapText, mapInt64}},
		{`INSERT INTO import_batches(id,kind,mode,conflict_policy,status,version,created_ms,updated_ms) VALUES(?,'MGP','editable','skip','staged',1,0,0)`, []any{mapBatch}},
		{`INSERT INTO import_files(id,batch_id,name,relative_path,sha256,size_bytes,storage_key,status) VALUES(?,?,'f','f','h',1,'x','staged')`, []any{mapFile, mapBatch}},
		{`INSERT INTO import_screens(id,file_id,source_path,name,width,height,staging_key,status) VALUES(?,?,'f','f',100,100,?,'staged')`, []any{mapScreen, mapFile, hash}},
		{`INSERT INTO import_candidates(id,import_screen_id,name,confidence,status) VALUES(?,?,'first','unknown','pending'),(?,?,'second','unknown','pending')`, []any{mapFirst, mapScreen, mapSecond, mapScreen}},
	}
	for _, s := range statements {
		if _, err = db.Exec(s.query, s.args...); err != nil {
			t.Fatal(err)
		}
	}
	gin.SetMode(gin.TestMode)
	r := gin.New()
	group := r.Group("/api/v1")
	registerStagedCommit(group, db, dir)
	registerCandidateMatches(group, db)
	return mappingFixture{r, db, root, hash}
}

func (f mappingFixture) confirm(version int, candidate, object, property, point string) *httptest.ResponseRecorder {
	return stagePost(f.r, "/api/v1/imports/"+mapBatch+"/mappings", gin.H{"expectedVersion": version, "candidateId": candidate, "action": "confirm", "objectId": object, "property": property, "pointId": point})
}

func TestConfirmedMappingsCommitAtomically(t *testing.T) {
	f := newMappingFixture(t)
	if res := f.confirm(1, mapFirst, "valve", "visible", mapText); res.Code != 400 {
		t.Fatalf("wrong type %d %s", res.Code, res.Body)
	}
	if res := f.confirm(1, mapFirst, "label", "text", mapInt64); res.Code != 400 {
		t.Fatalf("int64 %d %s", res.Code, res.Body)
	}
	if res := f.confirm(1, mapFirst, "missing", "visible", mapBool); res.Code != 400 {
		t.Fatalf("missing object %d %s", res.Code, res.Body)
	}
	if res := f.confirm(1, mapFirst, "valve", "visible", mapBool); res.Code != 200 {
		t.Fatalf("confirm %d %s", res.Code, res.Body)
	}
	if res := f.confirm(1, mapSecond, "label", "text", mapText); res.Code != 409 {
		t.Fatalf("stale %d %s", res.Code, res.Body)
	}
	if res := f.confirm(2, mapSecond, "valve", "visible", mapBool); res.Code != 409 {
		t.Fatalf("duplicate %d %s", res.Code, res.Body)
	}
	if res := f.confirm(2, mapSecond, "label", "text", mapText); res.Code != 200 {
		t.Fatalf("confirm text %d %s", res.Code, res.Body)
	}
	res := stageGet(f.r, "/api/v1/imports/"+mapBatch+"/screens/"+mapScreen+"/candidates")
	var found struct {
		Data struct {
			Version int `json:"version"`
			Items   []struct {
				Mapping *confirmedMapping `json:"mapping"`
			} `json:"items"`
		} `json:"data"`
	}
	if res.Code != 200 || json.Unmarshal(res.Body.Bytes(), &found) != nil || found.Data.Version != 3 || len(found.Data.Items) != 2 || found.Data.Items[0].Mapping == nil || found.Data.Items[1].Mapping == nil {
		t.Fatalf("read mappings %d %s", res.Code, res.Body)
	}
	endpoint := "/api/v1/imports/" + mapBatch + "/commit"
	body := gin.H{"expectedVersion": 3, "screens": []screenChoice{{ID: mapScreen, Name: "Mapped", Slug: "mapped"}}}
	if _, err := f.db.Exec(`UPDATE points SET archived=1 WHERE id=?`, mapBool); err != nil {
		t.Fatal(err)
	}
	if res = stagePost(f.r, endpoint, body); res.Code != 409 {
		t.Fatalf("archived %d %s", res.Code, res.Body)
	}
	if _, err := f.db.Exec(`UPDATE points SET archived=0 WHERE id=?`, mapBool); err != nil {
		t.Fatal(err)
	}
	if _, err := f.db.Exec(`CREATE TRIGGER reject_index BEFORE INSERT ON version_bindings BEGIN SELECT RAISE(ABORT,'no'); END`); err != nil {
		t.Fatal(err)
	}
	if res = stagePost(f.r, endpoint, body); res.Code != 500 {
		t.Fatalf("index failure %d %s", res.Code, res.Body)
	}
	var count int
	if err := f.db.QueryRow(`SELECT count(*) FROM screens`).Scan(&count); err != nil || count != 0 {
		t.Fatalf("partial screen %d %v", count, err)
	}
	if _, err := f.db.Exec(`DROP TRIGGER reject_index`); err != nil {
		t.Fatal(err)
	}
	if res = stagePost(f.r, endpoint, body); res.Code != 200 {
		t.Fatalf("commit %d %s", res.Code, res.Body)
	}
	var raw, digest string
	if err := f.db.QueryRow(`SELECT v.scene_json,v.scene_sha256 FROM screen_versions v JOIN screens s ON s.draft_version_id=v.id WHERE s.slug='mapped' AND s.published_version_id IS NULL`).Scan(&raw, &digest); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256([]byte(raw))
	if digest != hex.EncodeToString(sum[:]) || digest == f.originalHash {
		t.Fatal("invalid committed scene hash")
	}
	var scene struct {
		Objects []struct {
			ID       string `json:"id"`
			Bindings []struct {
				Property string   `json:"property"`
				Op       string   `json:"op"`
				PointIDs []string `json:"pointIds"`
			} `json:"bindings"`
			Extension map[string]any `json:"extension"`
		} `json:"objects"`
		Compat map[string]any `json:"compat"`
	}
	if json.Unmarshal([]byte(raw), &scene) != nil || len(scene.Objects) != 2 || scene.Objects[0].Bindings[0].Op != "bool" || scene.Objects[1].Bindings[0].Op != "identity" || scene.Objects[0].Extension["preserve"] != true || scene.Compat["source"] == nil {
		t.Fatalf("bad scene %s", raw)
	}
	if err := f.db.QueryRow(`SELECT count(*) FROM version_bindings`).Scan(&count); err != nil || count != 2 {
		t.Fatalf("bad refs %d %v", count, err)
	}
	if res = stagePost(f.r, endpoint, body); res.Code != 409 {
		t.Fatalf("repeated commit %d", res.Code)
	}
}

func TestMappingRevokeAndTamperSafety(t *testing.T) {
	f := newMappingFixture(t)
	endpoint := "/api/v1/imports/" + mapBatch + "/mappings"
	if res := f.confirm(1, mapFirst, "valve", "visible", mapBool); res.Code != 200 {
		t.Fatalf("confirm %d %s", res.Code, res.Body)
	}
	if res := stagePost(f.r, endpoint, gin.H{"expectedVersion": 1, "candidateId": mapFirst, "action": "revoke"}); res.Code != 409 {
		t.Fatalf("stale revoke %d", res.Code)
	}
	if res := stagePost(f.r, endpoint, gin.H{"expectedVersion": 2, "candidateId": mapFirst, "action": "revoke"}); res.Code != 200 {
		t.Fatalf("revoke %d %s", res.Code, res.Body)
	}
	if res := stagePost(f.r, endpoint, gin.H{"expectedVersion": 3, "candidateId": mapFirst, "action": "revoke"}); res.Code != 409 {
		t.Fatalf("double revoke %d", res.Code)
	}
	path := filepath.Join(f.root, mapBatch+"-"+mapScreen+".json")
	if err := os.WriteFile(path, []byte(`{}`), 0600); err != nil {
		t.Fatal(err)
	}
	if res := f.confirm(3, mapFirst, "valve", "visible", mapBool); res.Code != 409 {
		t.Fatalf("tamper %d %s", res.Code, res.Body)
	}
	var version, count int
	if err := f.db.QueryRow(`SELECT version FROM import_batches WHERE id=?`, mapBatch).Scan(&version); err != nil || version != 3 {
		t.Fatalf("tamper changed version %d %v", version, err)
	}
	if err := f.db.QueryRow(`SELECT count(*) FROM import_mappings`).Scan(&count); err != nil || count != 0 {
		t.Fatalf("unexpected mapping %d %v", count, err)
	}
}

func TestMappingRejectsCrossBatchAndUnknownFields(t *testing.T) {
	f := newMappingFixture(t)
	other := strings.Repeat("f", 32)
	if res := stagePost(f.r, "/api/v1/imports/"+other+"/mappings", gin.H{"expectedVersion": 1, "candidateId": mapFirst, "action": "confirm", "objectId": "valve", "property": "visible", "pointId": mapBool}); res.Code != 409 {
		t.Fatalf("cross-batch candidate accepted: %d %s", res.Code, res.Body)
	}
	if res := stagePost(f.r, "/api/v1/imports/"+mapBatch+"/mappings", gin.H{"expectedVersion": 1, "candidateId": mapFirst, "action": "confirm", "objectId": "valve", "property": "visible", "pointId": mapBool, "script": "ignored?"}); res.Code != 400 {
		t.Fatalf("unknown field accepted: %d %s", res.Code, res.Body)
	}
	var version, count int
	if err := f.db.QueryRow(`SELECT version FROM import_batches WHERE id=?`, mapBatch).Scan(&version); err != nil || version != 1 {
		t.Fatalf("version changed: %d %v", version, err)
	}
	if err := f.db.QueryRow(`SELECT count(*) FROM import_mappings`).Scan(&count); err != nil || count != 0 {
		t.Fatalf("unexpected mapping: %d %v", count, err)
	}
}

func TestBasicMappingPointTypeAndTargetMustStillMatchAtCommit(t *testing.T) {
	f := newMappingFixture(t)
	if res := f.confirm(1, mapFirst, "valve", "visible", mapBool); res.Code != 200 {
		t.Fatalf("confirm %d %s", res.Code, res.Body)
	}
	if _, err := f.db.Exec(`UPDATE points SET type='text' WHERE id=?`, mapBool); err != nil {
		t.Fatal(err)
	}
	res := stagePost(f.r, "/api/v1/imports/"+mapBatch+"/commit", gin.H{"expectedVersion": 2, "screens": []screenChoice{{ID: mapScreen, Name: "Changed", Slug: "changed"}}})
	if res.Code != 409 {
		t.Fatalf("incompatible changed point accepted: %d %s", res.Code, res.Body)
	}
	var count int
	if err := f.db.QueryRow(`SELECT count(*) FROM screen_versions`).Scan(&count); err != nil || count != 0 {
		t.Fatalf("partial version: %d %v", count, err)
	}
}

func TestMappingAndCommitCannotBothWinSameVersion(t *testing.T) {
	f := newMappingFixture(t)
	start := make(chan struct{})
	var wg sync.WaitGroup
	var mapped, committed *httptest.ResponseRecorder
	wg.Add(2)
	go func() { defer wg.Done(); <-start; mapped = f.confirm(1, mapFirst, "valve", "visible", mapBool) }()
	go func() {
		defer wg.Done()
		<-start
		committed = stagePost(f.r, "/api/v1/imports/"+mapBatch+"/commit", gin.H{"expectedVersion": 1, "screens": []screenChoice{{ID: mapScreen, Name: "Concurrent", Slug: "concurrent"}}})
	}()
	close(start)
	wg.Wait()
	if mapped.Code == 200 && committed.Code == 200 {
		t.Fatal("mapping and commit both accepted the same batch version")
	}
	if mapped.Code != 200 && committed.Code != 200 {
		t.Fatalf("neither action completed: mapping=%d commit=%d", mapped.Code, committed.Code)
	}
	if mapped.Code == 200 && committed.Code != 409 {
		t.Fatalf("commit did not reject stale version: %d", committed.Code)
	}
	if committed.Code == 200 && mapped.Code != 409 {
		t.Fatalf("mapping did not reject committed batch: %d", mapped.Code)
	}
	var refs int
	if err := f.db.QueryRow(`SELECT count(*) FROM version_bindings`).Scan(&refs); err != nil || refs != 0 {
		t.Fatalf("unexpected reference from losing mapping: %d %v", refs, err)
	}
}
