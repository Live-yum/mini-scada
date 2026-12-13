package importer

import (
	"bytes"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"mini-scada/internal/storage/staging"
	_ "modernc.org/sqlite"
)

const perScreenScene = "{\"schemaVersion\":1,\"canvas\":{\"width\":100,\"height\":100},\"mode\":\"editable\",\"layers\":[{\"id\":\"main\"}],\"assets\":[],\"objects\":[]}"

type perScreenFixture struct {
	r                *gin.Engine
	db               *sql.DB
	dir              string
	batch, fileA     string
	screenA, screenB string
}

func newPerScreenFixture(t *testing.T) perScreenFixture {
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
	dir, err := os.MkdirTemp("", "mini-scada-per-screen-")
	if err != nil {
		t.Fatal(err)
	}
	root, err := staging.Root(dir)
	if err != nil {
		t.Fatal(err)
	}
	batch := strings.Repeat("a", 32)
	fileID := strings.Repeat("b", 32)
	screenA := strings.Repeat("c", 32)
	screenB := strings.Repeat("d", 32)
	raw := []byte(perScreenScene)
	sum := sha256.Sum256(raw)
	hash := hex.EncodeToString(sum[:])
	for _, id := range []string{screenA, screenB} {
		path, err := staging.Path(root, batch, id)
		if err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile(path, raw, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	statements := []struct {
		query string
		args  []any
	}{
		{`INSERT INTO import_batches(id,kind,mode,conflict_policy,status,version,created_ms,updated_ms) VALUES(?,'MGP','editable','skip','staged',1,0,0)`, []any{batch}},
		{`INSERT INTO import_files(id,batch_id,name,relative_path,sha256,size_bytes,storage_key,status) VALUES(?,?,'f','f','h',1,'x','staged')`, []any{fileID, batch}},
		{`INSERT INTO import_screens(id,file_id,source_path,name,width,height,staging_key,status) VALUES(?,?,'a','画面A',100,100,?,'staged'),(?,?,'b','画面B',100,100,?,'staged')`, []any{screenA, fileID, hash, screenB, fileID, hash}},
	}
	for _, s := range statements {
		if _, err = db.Exec(s.query, s.args...); err != nil {
			t.Fatal(err)
		}
	}
	gin.SetMode(gin.TestMode)
	r := gin.New()
	registerStagedCommit(r.Group("/api/v1"), db, dir)
	registerScreenActions(r.Group("/api/v1"), db, dir)
	return perScreenFixture{r: r, db: db, dir: dir, batch: batch, fileA: fileID, screenA: screenA, screenB: screenB}
}

func perScreenCommit(engine *gin.Engine, batch string, version int, idem string) *httptest.ResponseRecorder {
	body := gin.H{"expectedVersion": version, "screens": []gin.H{
		{"id": strings.Repeat("c", 32), "name": "成功画面", "slug": "ok-screen"},
		{"id": strings.Repeat("d", 32), "name": "冲突画面", "slug": "conflict-screen"},
	}}
	if idem == "" {
		return stagePost(engine, "/api/v1/imports/"+batch+"/commit/per-screen", body)
	}
	return stagePostWithIdem(engine, "/api/v1/imports/"+batch+"/commit/per-screen", body, idem)
}

func stagePostWithIdem(engine *gin.Engine, path string, body any, idem string) *httptest.ResponseRecorder {
	encoded, _ := json.Marshal(body)
	req := httptest.NewRequest("POST", path, bytes.NewReader(encoded))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Idempotency-Key", idem)
	w := httptest.NewRecorder()
	engine.ServeHTTP(w, req)
	return w
}

func TestPerScreenCommitKeepsSuccessesAndIsolatesFailures(t *testing.T) {
	f := newPerScreenFixture(t)
	// A pre-existing root screen makes the second choice fail, while the first
	// must still be created (no half-written second screen).
	if _, err := f.db.Exec(`INSERT INTO screens(id,name,name_norm,slug,mode,created_ms,updated_ms) VALUES('existing','冲突画面','冲突画面','existing','editable',0,0)`); err != nil {
		t.Fatal(err)
	}
	res := perScreenCommit(f.r, f.batch, 1, "per-screen-key-1")
	if res.Code != 200 {
		t.Fatalf("per-screen commit: %d %s", res.Code, res.Body)
	}
	var payload struct {
		Data struct {
			Version   int `json:"version"`
			Committed int `json:"committed"`
			Failed    int `json:"failed"`
			Screens   []struct {
				ID      string `json:"id"`
				Status  string `json:"status"`
				Message string `json:"message"`
			} `json:"screens"`
		} `json:"data"`
	}
	if err := json.Unmarshal(res.Body.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}
	if payload.Data.Version != 2 || payload.Data.Committed != 1 || payload.Data.Failed != 1 {
		t.Fatalf("payload: %+v", payload.Data)
	}
	statuses := map[string]string{}
	for _, screen := range payload.Data.Screens {
		statuses[screen.ID] = screen.Status
	}
	if statuses[f.screenA] != "committed" || statuses[f.screenB] != "failed" {
		t.Fatalf("per-screen statuses: %+v", statuses)
	}
	// Exactly one new screen exists and the failed screen is recorded as failed.
	var created int
	if err := f.db.QueryRow(`SELECT count(*) FROM screens WHERE name='成功画面'`).Scan(&created); err != nil || created != 1 {
		t.Fatalf("created screens: %d %v", created, err)
	}
	if err := f.db.QueryRow(`SELECT count(*) FROM screens WHERE name='冲突画面' AND id<>?`, "existing").Scan(&created); err != nil || created != 0 {
		t.Fatalf("failed screen was created: %d %v", created, err)
	}
	var statusA, statusB, batchStatus string
	var version int
	if err := f.db.QueryRow(`SELECT (SELECT status FROM import_screens WHERE id=?), (SELECT status FROM import_screens WHERE id=?), (SELECT status||'/'||version FROM import_batches WHERE id=?)`, f.screenA, f.screenB, f.batch).Scan(&statusA, &statusB, &batchStatus); err != nil {
		t.Fatal(err)
	}
	if statusA != "committed" || statusB != "failed" || !strings.HasPrefix(batchStatus, "committed/") {
		t.Fatalf("db statuses: %s %s %s", statusA, statusB, batchStatus)
	}
	if err := f.db.QueryRow(`SELECT version FROM import_batches WHERE id=?`, f.batch).Scan(&version); err != nil || version != 2 {
		t.Fatalf("batch version: %d %v", version, err)
	}
	var diagnostic int
	if err := f.db.QueryRow(`SELECT count(*) FROM import_diagnostics WHERE batch_id=? AND severity='error' AND code='COMMIT_FAILED'`, f.batch).Scan(&diagnostic); err != nil || diagnostic != 1 {
		t.Fatalf("failure diagnostic: %d %v", diagnostic, err)
	}
	// The same Idempotency-Key replays the exact outcome without creating more
	// screens.
	replay := perScreenCommit(f.r, f.batch, 1, "per-screen-key-1")
	var replayPayload struct {
		Data struct {
			Version   int `json:"version"`
			Committed int `json:"committed"`
			Failed    int `json:"failed"`
		} `json:"data"`
	}
	if err := json.Unmarshal(replay.Body.Bytes(), &replayPayload); err != nil || replay.Code != 200 || replayPayload.Data.Version != payload.Data.Version || replayPayload.Data.Committed != payload.Data.Committed || replayPayload.Data.Failed != payload.Data.Failed {
		t.Fatalf("idempotent replay: %d %s %v", replay.Code, replay.Body, err)
	}
	if err := f.db.QueryRow(`SELECT count(*) FROM screens`).Scan(&created); err != nil || created != 2 {
		t.Fatalf("screens after replay: %d %v", created, err)
	}
}

func TestAllOrNothingCommitStillRejectsWholeBatch(t *testing.T) {
	f := newPerScreenFixture(t)
	if _, err := f.db.Exec(`INSERT INTO screens(id,name,name_norm,slug,mode,created_ms,updated_ms) VALUES('existing','冲突画面','冲突画面','existing','editable',0,0)`); err != nil {
		t.Fatal(err)
	}
	res := perScreenCommit(f.r, f.batch, 1, "")
	if res.Code != 200 {
		t.Fatalf("per-screen: %d %s", res.Code, res.Body)
	}
	_ = res
	// A second batch with the default endpoint must reject everything.
	batch2 := strings.Repeat("e", 32)
	file2 := strings.Repeat("f", 32)
	screenC := strings.Repeat("1", 32)
	b, _ := staging.Root(f.dir)
	path, err := staging.Path(b, batch2, screenC)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(path, []byte(perScreenScene), 0o600); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256([]byte(perScreenScene))
	hash := hex.EncodeToString(sum[:])
	if _, err = f.db.Exec(`INSERT INTO import_batches(id,kind,mode,conflict_policy,status,version,created_ms,updated_ms) VALUES(?,'MGP','editable','skip','staged',1,0,0)`, batch2); err != nil {
		t.Fatal(err)
	}
	if _, err = f.db.Exec(`INSERT INTO import_files(id,batch_id,name,relative_path,sha256,size_bytes,storage_key,status) VALUES(?,?,'f','f','h',1,'x','staged')`, file2, batch2); err != nil {
		t.Fatal(err)
	}
	if _, err = f.db.Exec(`INSERT INTO import_screens(id,file_id,source_path,name,width,height,staging_key,status) VALUES(?,?,'c','画面C',100,100,?,'staged')`, screenC, file2, hash); err != nil {
		t.Fatal(err)
	}
	res = stagePost(f.r, "/api/v1/imports/"+batch2+"/commit", gin.H{"expectedVersion": 1, "screens": []gin.H{{"id": screenC, "name": "冲突画面", "slug": "conflict-c"}}})
	if res.Code != 409 {
		t.Fatalf("all-or-nothing commit: %d %s", res.Code, res.Body)
	}
	var screens int
	if err := f.db.QueryRow(`SELECT count(*) FROM screens`).Scan(&screens); err != nil || screens != 2 {
		t.Fatalf("all-or-nothing created a screen: %d %v", screens, err)
	}
}
