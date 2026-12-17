package importer

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"mime/multipart"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"mini-scada/internal/storage/staging"
	_ "modernc.org/sqlite"
)

type versionImportFixture struct {
	r              *gin.Engine
	db             *sql.DB
	dir            string
	sceneRaw       []byte
	manifestAssets []map[string]any
	png            []byte
}

func newVersionImportFixture(t *testing.T) versionImportFixture {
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
	if _, err = db.Exec(strings.TrimPrefix(string(schema), "\uFEFF")); err != nil {
		t.Fatal(err)
	}
	dir, err := os.MkdirTemp("", "mini-scada-version-import-")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = staging.Root(dir); err != nil {
		t.Fatal(err)
	}
	png := fixturePNG(t)
	sum := sha256.Sum256(png)
	hash := hex.EncodeToString(sum[:])
	sceneRaw := []byte(`{"schemaVersion":1,"canvas":{"width":100,"height":100},"mode":"editable","layers":[{"id":"main"}],"assets":[{"hash":"` + hash + `","mime":"image/png","kind":"image"}],"objects":[{"id":"img","type":"image","layerId":"main","transform":[1,0,0,1,0,0],"geometry":{"assetHash":"` + hash + `","width":2,"height":2},"style":{},"bindings":[],"actions":[]}]}`)
	gin.SetMode(gin.TestMode)
	r := gin.New()
	group := r.Group("/api/v1")
	registerVersionImport(group, db, dir)
	registerStagedCommit(group, db, dir)
	return versionImportFixture{r: r, db: db, dir: dir, sceneRaw: sceneRaw, png: png, manifestAssets: []map[string]any{{"sha256": hash, "mime": "image/png", "size": len(png), "path": "assets/" + hash}}}
}

func buildVersionZip(t *testing.T, sceneRaw []byte, manifest map[string]any, asset map[string][]byte) []byte {
	t.Helper()
	return buildVersionZipMethod(t, sceneRaw, manifest, asset, zip.Store)
}

func buildVersionZipMethod(t *testing.T, sceneRaw []byte, manifest map[string]any, asset map[string][]byte, method uint16) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	add := func(name string, content []byte) {
		w, err := zw.CreateHeader(&zip.FileHeader{Name: name, Method: method})
		if err != nil {
			t.Fatal(err)
		}
		if _, err = w.Write(content); err != nil {
			t.Fatal(err)
		}
	}
	if manifest != nil {
		encoded, err := json.Marshal(manifest)
		if err != nil {
			t.Fatal(err)
		}
		add("manifest.json", encoded)
	}
	if sceneRaw != nil {
		add("scene.json", sceneRaw)
	}
	for name, content := range asset {
		add(name, content)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func postVersionZip(t *testing.T, engine *gin.Engine, data []byte) *httptest.ResponseRecorder {
	t.Helper()
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	part, err := writer.CreateFormFile("file", "version.zip")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = part.Write(data); err != nil {
		t.Fatal(err)
	}
	if err = writer.Close(); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest("POST", "/api/v1/imports/version", &body)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	w := httptest.NewRecorder()
	engine.ServeHTTP(w, req)
	return w
}

func (f versionImportFixture) manifest() map[string]any {
	sum := sha256.Sum256(f.sceneRaw)
	return map[string]any{"format": "mini-scada-screen-version-v1", "screenId": strings.Repeat("a", 32), "versionId": strings.Repeat("b", 32), "revision": 1, "sceneSha256": hex.EncodeToString(sum[:]), "assets": f.manifestAssets}
}

func TestVersionExportReimportCreatesStagedBatch(t *testing.T) {
	f := newVersionImportFixture(t)
	manifest := f.manifest()
	assetHash := f.manifestAssets[0]["sha256"].(string)
	zipData := buildVersionZip(t, f.sceneRaw, manifest, map[string][]byte{"assets/" + assetHash: f.png})
	var err error
	res := postVersionZip(t, f.r, zipData)
	if res.Code != 200 {
		t.Fatalf("version import: %d %s", res.Code, res.Body)
	}
	var parsed struct {
		Data struct {
			BatchID string `json:"batchId"`
			Screens []struct {
				ID   string `json:"id"`
				Name string `json:"name"`
			} `json:"screens"`
		} `json:"data"`
	}
	if err = json.Unmarshal(res.Body.Bytes(), &parsed); err != nil || parsed.Data.BatchID == "" || len(parsed.Data.Screens) != 1 {
		t.Fatalf("payload: %s %v", res.Body, err)
	}
	batchID, screenID := parsed.Data.BatchID, parsed.Data.Screens[0].ID
	var kind, status, stagingKey string
	if err = f.db.QueryRow(`SELECT b.kind,b.status,s.staging_key FROM import_batches b JOIN import_files fi ON fi.batch_id=b.id JOIN import_screens s ON s.file_id=fi.id WHERE b.id=?`, batchID).Scan(&kind, &status, &stagingKey); err != nil || kind != "ZIP" || status != "staged" {
		t.Fatalf("batch: %q %q %q %v", kind, status, stagingKey, err)
	}
	sum := sha256.Sum256(f.sceneRaw)
	if stagingKey != hex.EncodeToString(sum[:]) {
		t.Fatalf("staging key: %q", stagingKey)
	}
	res = stagePost(f.r, "/api/v1/imports/"+batchID+"/commit", gin.H{"expectedVersion": 1, "screens": []gin.H{{"id": screenID, "name": "回导画面", "slug": "reimported"}}})
	if res.Code != 200 {
		t.Fatalf("commit reimported: %d %s", res.Code, res.Body)
	}
	var sceneRaw, sceneHash string
	if err = f.db.QueryRow(`SELECT v.scene_json,v.scene_sha256 FROM screens s JOIN screen_versions v ON v.id=s.draft_version_id WHERE s.slug='reimported'`).Scan(&sceneRaw, &sceneHash); err != nil {
		t.Fatal(err)
	}
	if sceneHash != hex.EncodeToString(sum[:]) || !strings.Contains(sceneRaw, assetHash) {
		t.Fatalf("committed scene mismatch: %q %q", sceneHash, sceneRaw)
	}
	var bound int
	if err = f.db.QueryRow(`SELECT count(*) FROM version_assets va JOIN screens s ON s.draft_version_id=va.version_id WHERE s.slug='reimported' AND va.asset_hash=?`, assetHash).Scan(&bound); err != nil || bound != 1 {
		t.Fatalf("asset bound: %d %v", bound, err)
	}
	if root, rootErr := staging.Root(f.dir); rootErr == nil {
		if p, pathErr := staging.Path(root, batchID, screenID); pathErr == nil {
			if _, statErr := os.Stat(p); statErr == nil {
				t.Fatal("staged scene file must be cleaned after commit")
			}
		}
	}
}

func TestVersionExportReimportRejectsTamperedArchives(t *testing.T) {
	f := newVersionImportFixture(t)
	assetHash := f.manifestAssets[0]["sha256"].(string)
	png := f.png
	manifest := f.manifest()
	valid := func() []byte {
		return buildVersionZip(t, f.sceneRaw, manifest, map[string][]byte{"assets/" + assetHash: png})
	}
	if res := postVersionZip(t, f.r, valid()); res.Code != 200 {
		t.Fatalf("baseline: %d %s", res.Code, res.Body)
	}
	badScene := buildVersionZip(t, []byte(`{"schemaVersion":1,"canvas":{"width":1,"height":1},"mode":"editable","layers":[{"id":"main"}],"assets":[],"objects":[]}`), manifest, map[string][]byte{"assets/" + assetHash: png})
	if res := postVersionZip(t, f.r, badScene); res.Code != 422 {
		t.Fatalf("scene digest mismatch accepted: %d %s", res.Code, res.Body)
	}
	missingAsset := buildVersionZip(t, f.sceneRaw, manifest, nil)
	if res := postVersionZip(t, f.r, missingAsset); res.Code != 422 {
		t.Fatalf("missing asset accepted: %d %s", res.Code, res.Body)
	}
	extra := buildVersionZip(t, f.sceneRaw, manifest, map[string][]byte{"assets/" + assetHash: png, "notes.txt": []byte("x")})
	if res := postVersionZip(t, f.r, extra); res.Code != 422 {
		t.Fatalf("extra entry accepted: %d %s", res.Code, res.Body)
	}
	traversal := buildVersionZip(t, f.sceneRaw, manifest, map[string][]byte{"assets/" + assetHash: png, "../escape": []byte("x")})
	if res := postVersionZip(t, f.r, traversal); res.Code != 422 {
		t.Fatalf("traversal accepted: %d %s", res.Code, res.Body)
	}
	badFormat := f.manifest()
	badFormat["format"] = "other"
	if res := postVersionZip(t, f.r, buildVersionZip(t, f.sceneRaw, badFormat, map[string][]byte{"assets/" + assetHash: png})); res.Code != 422 {
		t.Fatalf("bad format accepted: %d %s", res.Code, res.Body)
	}
	if res := postVersionZip(t, f.r, []byte("not a zip")); res.Code != 422 {
		t.Fatalf("garbage accepted: %d %s", res.Code, res.Body)
	}
}

func TestVersionImportBusy(t *testing.T) {
	f := newVersionImportFixture(t)
	versionImportSlot <- struct{}{}
	res := postVersionZip(t, f.r, []byte("x"))
	<-versionImportSlot
	if res.Code != 429 {
		t.Fatalf("busy: %d %s", res.Code, res.Body)
	}
}

func TestVersionReimportPreservesImagesBindingsAndActions(t *testing.T) {
	f := newVersionImportFixture(t)
	assetHash := f.manifestAssets[0]["sha256"].(string)
	point := strings.Repeat("c", 32)
	target := strings.Repeat("d", 32)
	if _, err := f.db.Exec(`INSERT INTO connections(id,name,protocol,options_json,created_ms,updated_ms) VALUES('conn','c','simulator','{}',0,0)`); err != nil {
		t.Fatal(err)
	}
	if _, err := f.db.Exec(`INSERT INTO points(id,connection_id,code,name,source_key,source_json,type,created_ms,updated_ms) VALUES(?,'conn','code','name','key','{}','float32',0,0)`, point); err != nil {
		t.Fatal(err)
	}
	f.sceneRaw = []byte(`{"schemaVersion":1,"canvas":{"width":100,"height":100},"mode":"editable","layers":[{"id":"main"}],"assets":[{"hash":"` + assetHash + `","mime":"image/png","kind":"image"}],"objects":[{"id":"img","type":"image","layerId":"main","transform":[1,0,0,1,0,0],"geometry":{"assetHash":"` + assetHash + `","width":2,"height":2},"style":{},"bindings":[],"actions":[]},{"id":"txt","type":"text","layerId":"main","transform":[1,0,0,1,0,0],"geometry":{"width":80,"height":20,"text":"x"},"style":{},"bindings":[{"property":"text","op":"identity","pointIds":["` + point + `"]}],"actions":[{"type":"navigate","trigger":"click","targetScreenId":"` + target + `"}]}]}`)
	zipData := buildVersionZip(t, f.sceneRaw, f.manifest(), map[string][]byte{"assets/" + assetHash: f.png})
	res := postVersionZip(t, f.r, zipData)
	if res.Code != 200 {
		t.Fatalf("version import with bindings/actions: %d %s", res.Code, res.Body)
	}
	var parsed struct {
		Data struct {
			BatchID string `json:"batchId"`
			Screens []struct {
				ID string `json:"id"`
			} `json:"screens"`
		} `json:"data"`
	}
	if err := json.Unmarshal(res.Body.Bytes(), &parsed); err != nil || parsed.Data.BatchID == "" || len(parsed.Data.Screens) != 1 {
		t.Fatalf("payload: %s %v", res.Body, err)
	}
	res = stagePost(f.r, "/api/v1/imports/"+parsed.Data.BatchID+"/commit", gin.H{"expectedVersion": 1, "screens": []gin.H{{"id": parsed.Data.Screens[0].ID, "name": "回导绑定", "slug": "reimport-bindings"}}})
	if res.Code != 200 {
		t.Fatalf("commit reimported bindings/actions: %d %s", res.Code, res.Body)
	}
	var scene string
	if err := f.db.QueryRow(`SELECT v.scene_json FROM screens s JOIN screen_versions v ON v.id=s.draft_version_id WHERE s.slug='reimport-bindings'`).Scan(&scene); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(scene, point) || !strings.Contains(scene, target) || !strings.Contains(scene, `"type":"navigate"`) || !strings.Contains(scene, assetHash) {
		t.Fatalf("image/bindings/actions lost: %s", scene)
	}
	var bound int
	if err := f.db.QueryRow(`SELECT count(*) FROM version_assets va JOIN screens s ON s.draft_version_id=va.version_id WHERE s.slug='reimport-bindings' AND va.asset_hash=?`, assetHash).Scan(&bound); err != nil || bound != 1 {
		t.Fatalf("reimported image not bound: %d %v", bound, err)
	}
}

func TestVersionImportStorageQuotaRejectsWithoutBatch(t *testing.T) {
	f := newVersionImportFixture(t)
	oldLimit := versionImportStorageLimit
	versionImportStorageLimit = 1
	defer func() { versionImportStorageLimit = oldLimit }()
	manifest := f.manifest()
	assetHash := f.manifestAssets[0]["sha256"].(string)
	zipData := buildVersionZip(t, f.sceneRaw, manifest, map[string][]byte{"assets/" + assetHash: f.png})
	res := postVersionZip(t, f.r, zipData)
	if res.Code != 400 || !strings.Contains(res.Body.String(), "配额") {
		t.Fatalf("quota path: %d %s", res.Code, res.Body)
	}
	var batches int
	if err := f.db.QueryRow("SELECT count(*) FROM import_batches").Scan(&batches); err != nil || batches != 0 {
		t.Fatalf("quota failure left a staged batch: %d %v", batches, err)
	}
}

func TestVersionExportAggregateExpandedBudget(t *testing.T) {
	png := fixturePNG(t)
	imageHash := sha256.Sum256(png)
	hash := hex.EncodeToString(imageHash[:])
	assetName := "assets/" + hash
	scene := []byte(`{"schemaVersion":1,"canvas":{"width":100,"height":100},"mode":"editable","layers":[{"id":"main"}],"assets":[{"hash":"` + hash + `","mime":"image/png","kind":"image"}],"objects":[{"id":"img","type":"image","layerId":"main","transform":[1,0,0,1,0,0],"geometry":{"assetHash":"` + hash + `","width":2,"height":2},"style":{},"bindings":[],"actions":[]}]}`)
	sceneHash := sha256.Sum256(scene)
	m := map[string]any{
		"format": "mini-scada-screen-version-v1", "sceneSha256": hex.EncodeToString(sceneHash[:]),
		"assets": []map[string]any{{"sha256": hash, "mime": "image/png", "size": len(png), "path": assetName}},
	}
	manifest, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	withoutAsset := uint64(len(scene) + len(manifest))
	exact := withoutAsset + uint64(len(png))
	for _, method := range []uint16{zip.Store, zip.Deflate} {
		data := buildVersionZipMethod(t, scene, m, map[string][]byte{assetName: png}, method)
		if _, _, _, err = parseVersionExportWithExpandedLimit(data, exact); err != nil {
			t.Fatalf("normal archive at exact expanded budget (method %d): %v", method, err)
		}
		if _, _, _, err = parseVersionExportWithExpandedLimit(data, withoutAsset); err == nil ||
			!strings.Contains(err.Error(), "解压总大小") {
			t.Fatalf("normal extra PNG member should exceed combined expanded budget (method %d): %v", method, err)
		}
	}
}
