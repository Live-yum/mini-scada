package importer

import (
	"archive/zip"
	"bytes"
	"database/sql"
	"encoding/json"
	"mime/multipart"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	_ "modernc.org/sqlite"
)

type stagedReply struct {
	Data struct {
		ID      string `json:"id"`
		Version int    `json:"version"`
		Screens []struct {
			ID         string `json:"id"`
			Name       string `json:"name"`
			SourcePath string `json:"sourcePath"`
		} `json:"screens"`
	} `json:"data"`
}

func stagedTestRouter(t *testing.T) (*gin.Engine, *sql.DB, string) {
	t.Helper()
	db, e := sql.Open("sqlite", "file:"+filepath.ToSlash(filepath.Join(t.TempDir(), "test.db"))+"?_pragma=foreign_keys(1)")
	if e != nil {
		t.Fatal(e)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { db.Close() })
	schema, e := os.ReadFile("../../migrations/001_init.sql")
	if e != nil {
		t.Fatal(e)
	}
	if _, e = db.Exec(strings.TrimPrefix(string(schema), "\ufeff")); e != nil {
		t.Fatal(e)
	}
	gin.SetMode(gin.TestMode)
	r := gin.New()
	group := r.Group("/api/v1")
	group.Use(func(c *gin.Context) {
		if c.GetHeader("X-Auth") != "yes" {
			c.AbortWithStatus(401)
			return
		}
		c.Next()
	})
	dir := t.TempDir()
	RegisterStaged(group, db, dir)
	return r, db, dir
}
func stageUpload(t *testing.T, r *gin.Engine, name string, data []byte) *httptest.ResponseRecorder {
	t.Helper()
	return stageUploadMode(t, r, name, data, "editable")
}
func stageUploadMode(t *testing.T, r *gin.Engine, name string, data []byte, mode string) *httptest.ResponseRecorder {
	t.Helper()
	var b bytes.Buffer
	f := multipart.NewWriter(&b)
	part, e := f.CreateFormFile("file", name)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = part.Write(data); e != nil {
		t.Fatal(e)
	}
	_ = f.WriteField("mode", mode)
	_ = f.WriteField("width", "100")
	_ = f.WriteField("height", "100")
	_ = f.Close()
	req := httptest.NewRequest("POST", "/api/v1/imports/stage", &b)
	req.Header.Set("X-Auth", "yes")
	req.Header.Set("Content-Type", f.FormDataContentType())
	res := httptest.NewRecorder()
	r.ServeHTTP(res, req)
	return res
}
func stagePost(r *gin.Engine, path string, body any) *httptest.ResponseRecorder {
	b, _ := json.Marshal(body)
	req := httptest.NewRequest("POST", path, bytes.NewReader(b))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Auth", "yes")
	res := httptest.NewRecorder()
	r.ServeHTTP(res, req)
	return res
}
func stageGet(r *gin.Engine, path string) *httptest.ResponseRecorder {
	req := httptest.NewRequest("GET", path, nil)
	req.Header.Set("X-Auth", "yes")
	res := httptest.NewRecorder()
	r.ServeHTTP(res, req)
	return res
}
func parseStage(t *testing.T, res *httptest.ResponseRecorder) stagedReply {
	t.Helper()
	if res.Code != 200 {
		t.Fatalf("stage: %d %s", res.Code, res.Body)
	}
	var x stagedReply
	if e := json.Unmarshal(res.Body.Bytes(), &x); e != nil {
		t.Fatal(e)
	}
	return x
}
func twoScreenZip(t *testing.T) []byte {
	t.Helper()
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	raw := `{"v":"1","d":[{"c":"ht.Node","i":1,"p":{"name":"背景","width":100,"height":100},"s":{"shape":"rect"}}]}`
	for _, n := range []string{"a", "b"} {
		f, e := z.Create("storage/displays/root/" + n + ".json")
		if e != nil {
			t.Fatal(e)
		}
		_, _ = f.Write([]byte(raw))
	}
	if e := z.Close(); e != nil {
		t.Fatal(e)
	}
	return b.Bytes()
}

type stageDeadlineRecorder struct {
	*httptest.ResponseRecorder
	deadlines []time.Time
}

func (r *stageDeadlineRecorder) SetReadDeadline(deadline time.Time) error {
	r.deadlines = append(r.deadlines, deadline)
	return nil
}

func TestStagedDirectUploadResetsScopedReadDeadline(t *testing.T) {
	r, _, _ := stagedTestRouter(t)
	stats := &stageDeadlineRecorder{ResponseRecorder: httptest.NewRecorder()}
	req := httptest.NewRequest("POST", "/api/v1/imports/stage", nil)
	req.Header.Set("X-Auth", "yes")
	started := time.Now()
	r.ServeHTTP(stats, req)
	if stats.Code != 400 || len(stats.deadlines) != 2 ||
		stats.deadlines[0].Before(started.Add(directStageReadTimeout)) || !stats.deadlines[1].IsZero() {
		t.Fatalf("direct request should set and reset its scoped read deadline, status=%d deadlines=%v", stats.Code, stats.deadlines)
	}
}

func TestStagedDirectUploadAdmission(t *testing.T) {
	r, _, _ := stagedTestRouter(t)
	directStageUploads <- struct{}{}
	queued := true
	defer func() {
		if queued {
			<-directStageUploads
		}
	}()
	archive := twoScreenZip(t)
	busy := stageUpload(t, r, "two.zip", archive)
	if busy.Code != 429 || !strings.Contains(busy.Body.String(), "IMPORT_BUSY") {
		t.Fatalf("concurrent stage: %d %s", busy.Code, busy.Body)
	}
	<-directStageUploads
	queued = false
	if retry := parseStage(t, stageUpload(t, r, "two.zip", archive)); len(retry.Data.Screens) != 2 {
		t.Fatalf("retry should stage both screens: %+v", retry)
	}
}

func TestStagedAtomicCommitAndCancellation(t *testing.T) {
	r, db, dir := stagedTestRouter(t)
	v := parseStage(t, stageUpload(t, r, "two.zip", twoScreenZip(t)))
	if len(v.Data.Screens) != 2 {
		t.Fatal(v)
	}
	recovered := stageGet(r, "/api/v1/imports/"+v.Data.ID)
	var fromStore stagedReply
	if recovered.Code != 200 || json.Unmarshal(recovered.Body.Bytes(), &fromStore) != nil || len(fromStore.Data.Screens) != 2 {
		t.Fatalf("restore staged batch: %d %s", recovered.Code, recovered.Body)
	}
	listed := stageGet(r, "/api/v1/imports")
	if listed.Code != 200 || !strings.Contains(listed.Body.String(), v.Data.ID) {
		t.Fatalf("list staged: %d %s", listed.Code, listed.Body)
	}
	choices := []screenChoice{{ID: v.Data.Screens[0].ID, Name: "A", Slug: "screen-a"}, {ID: v.Data.Screens[1].ID, Name: "B", Slug: "occupied"}}
	if _, e := db.Exec(`INSERT INTO screens(id,name,name_norm,slug,mode,created_ms,updated_ms) VALUES('existing','existing','existing','occupied','editable',0,0)`); e != nil {
		t.Fatal(e)
	}
	endpoint := "/api/v1/imports/" + v.Data.ID + "/commit"
	bad := stagePost(r, endpoint, gin.H{"expectedVersion": 1, "screens": choices})
	if bad.Code != 409 {
		t.Fatalf("conflict %d %s", bad.Code, bad.Body)
	}
	var n int
	if e := db.QueryRow("SELECT count(*) FROM screens WHERE slug='screen-a'").Scan(&n); e != nil || n != 0 {
		t.Fatalf("partial commit %d %v", n, e)
	}
	choices[1].Slug = "screen-b"
	good := stagePost(r, endpoint, gin.H{"expectedVersion": 1, "screens": choices})
	if good.Code != 200 {
		t.Fatalf("commit %d %s", good.Code, good.Body)
	}
	if e := db.QueryRow(`SELECT count(*) FROM screens s JOIN screen_versions v ON v.id=s.draft_version_id WHERE s.slug IN ('screen-a','screen-b') AND s.published_version_id IS NULL`).Scan(&n); e != nil || n != 2 {
		t.Fatalf("drafts %d %v", n, e)
	}
	if repeat := stagePost(r, endpoint, gin.H{"expectedVersion": 1, "screens": choices}); repeat.Code != 409 {
		t.Fatalf("repeat %d", repeat.Code)
	}
	files, e := filepath.Glob(filepath.Join(dir, "staging", "imports", "*.json"))
	if e != nil || len(files) != 0 {
		t.Fatalf("orphan staging: %v %v", files, e)
	}
	cancel := parseStage(t, stageUpload(t, r, "one.json", []byte(`{"v":"1","d":[]}`)))
	resp := stagePost(r, "/api/v1/imports/"+cancel.Data.ID+"/cancel", gin.H{"expectedVersion": cancel.Data.Version})
	if resp.Code != 200 {
		t.Fatalf("cancel %d %s", resp.Code, resp.Body)
	}
	if _, e = os.Stat(filepath.Join(dir, "staging", "imports", cancel.Data.ID+"-"+cancel.Data.Screens[0].ID+".json")); !os.IsNotExist(e) {
		t.Fatalf("cancel left file: %v", e)
	}
	listed = stageGet(r, "/api/v1/imports")
	if listed.Code != 200 || strings.Contains(listed.Body.String(), cancel.Data.ID) {
		t.Fatalf("cancelled batch listed: %d %s", listed.Code, listed.Body)
	}
	request := httptest.NewRequest("POST", "/api/v1/imports/stage", nil)
	unauth := httptest.NewRecorder()
	r.ServeHTTP(unauth, request)
	if unauth.Code != 401 {
		t.Fatalf("anonymous %d", unauth.Code)
	}
}

func TestStagedRejectsTamperedFile(t *testing.T) {
	r, db, dir := stagedTestRouter(t)
	v := parseStage(t, stageUpload(t, r, "one.json", []byte(`{"v":"1","d":[]}`)))
	p := filepath.Join(dir, "staging", "imports", v.Data.ID+"-"+v.Data.Screens[0].ID+".json")
	if e := os.WriteFile(p, []byte(`{}`), 0600); e != nil {
		t.Fatal(e)
	}
	resp := stagePost(r, "/api/v1/imports/"+v.Data.ID+"/commit", gin.H{"expectedVersion": 1, "screens": []screenChoice{{ID: v.Data.Screens[0].ID, Name: "A", Slug: "tampered"}}})
	if resp.Code != 400 {
		t.Fatalf("tampered: %d %s", resp.Code, resp.Body)
	}
	var n int
	if e := db.QueryRow("SELECT count(*) FROM screens").Scan(&n); e != nil || n != 0 {
		t.Fatalf("polluted: %d %v", n, e)
	}
}

func TestStagedRejectsNormalizedFolderConflict(t *testing.T) {
	r, db, _ := stagedTestRouter(t)
	v := parseStage(t, stageUpload(t, r, "one.json", []byte(`{"v":"1","d":[]}`)))
	if _, e := db.Exec(`INSERT INTO folders(id,name,name_norm,created_ms,updated_ms) VALUES('folder','Straße','straße',0,0)`); e != nil {
		t.Fatal(e)
	}
	resp := stagePost(r, "/api/v1/imports/"+v.Data.ID+"/commit", gin.H{"expectedVersion": 1, "screens": []screenChoice{{ID: v.Data.Screens[0].ID, Name: "STRASSE", Slug: "valid"}}})
	if resp.Code != 409 {
		t.Fatalf("normalized conflict: %d %s", resp.Code, resp.Body)
	}
	var n int
	if e := db.QueryRow("SELECT count(*) FROM screens").Scan(&n); e != nil || n != 0 {
		t.Fatalf("partial write: %d %v", n, e)
	}
}

func TestImportWorkerLimitShared(t *testing.T) {
	r, _, _ := stagedTestRouter(t)
	importWorker <- struct{}{}
	defer func() { <-importWorker }()
	res := stageUpload(t, r, "one.json", []byte(`{"v":"1","d":[]}`))
	if res.Code != 429 {
		t.Fatalf("concurrent import status: %d %s", res.Code, res.Body)
	}
}
