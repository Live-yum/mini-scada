package scada

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/gin-gonic/gin"
	"mini-scada/internal/assets"
	_ "modernc.org/sqlite"
)

func TestVersionsRestoreDraftReferencesAndIsolation(t *testing.T) {
	db, err := sql.Open("sqlite", "file:versions-test?mode=memory&cache=shared&_pragma=foreign_keys(1)")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	m, err := os.ReadFile("../../migrations/001_init.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(strings.TrimPrefix(string(m), "\ufeff")); err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	s := Service{DB: db, AssetRoot: root}
	screen, err := s.Create("test", "test-screen", "editable")
	if err != nil {
		t.Fatal(err)
	}
	target, err := s.Create("target", "test-target", "editable")
	if err != nil {
		t.Fatal(err)
	}
	point := strings.Repeat("a", 32)
	_, err = db.Exec(`INSERT INTO connections(id,name,protocol,options_json,created_ms,updated_ms) VALUES('c','c','simulator','{}',0,0)`)
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec(`INSERT INTO points(id,connection_id,code,name,source_key,source_json,type,created_ms,updated_ms) VALUES(?,'c','p','p','p','{}','bool',0,0)`, point)
	if err != nil {
		t.Fatal(err)
	}
	var pngBytes bytes.Buffer
	if err = png.Encode(&pngBytes, image.NewNRGBA(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatal(err)
	}
	img, err := assets.StoreImage(root, pngBytes.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	raw := []byte(fmt.Sprintf(`{"schemaVersion":1,"canvas":{"width":100,"height":100},"mode":"editable","layers":[{"id":"main"}],"assets":[{"hash":"%s","mime":"%s","kind":"image"}],"objects":[{"id":"image","type":"image","layerId":"main","transform":[1,0,0,1,0,0],"geometry":{"assetHash":"%s","width":2,"height":2},"style":{},"bindings":[{"property":"visible","op":"bool","pointIds":["%s"]}],"actions":[{"type":"navigate","targetScreenId":"%s"}]}]}`, img.Hash, img.MIME, img.Hash, point, target.ID))
	first, err := s.SaveDraftWithPreviews(screen.ID, 1, raw, []assets.Image{img})
	if err != nil {
		t.Fatal(err)
	}
	if err = s.Publish(screen.ID, 2); err != nil {
		t.Fatal(err)
	}
	second := []byte(`{"schemaVersion":1,"canvas":{"width":200,"height":100},"mode":"editable","layers":[{"id":"main"}],"assets":[],"objects":[]}`)
	if _, err = s.SaveDraft(screen.ID, 3, second); err != nil {
		t.Fatal(err)
	}
	page, err := s.Versions(context.Background(), screen.ID, 0, 1)
	if err != nil || len(page.Items) != 1 || page.Items[0].Revision != "2" || !page.Items[0].Draft || page.NextBefore == nil || *page.NextBefore != "2" {
		t.Fatalf("first page: %+v %v", page, err)
	}
	page, err = s.Versions(context.Background(), screen.ID, 2, 1)
	if err != nil || len(page.Items) != 1 || page.Items[0].Revision != "1" || !page.Items[0].Published || page.NextBefore != nil {
		t.Fatalf("second page: %+v %v", page, err)
	}
	if _, err = s.RestoreDraft(context.Background(), screen.ID, first, 3); err != ErrConflict {
		t.Fatalf("stale: %v", err)
	}
	if _, err = s.RestoreDraft(context.Background(), target.ID, first, 1); err != sql.ErrNoRows {
		t.Fatalf("cross screen: %v", err)
	}
	restored, err := s.RestoreDraft(context.Background(), screen.ID, first, 4)
	if err != nil {
		t.Fatal(err)
	}
	got, err := s.Draft(screen.ID)
	if err != nil || string(got) != string(raw) {
		t.Fatalf("draft: %s %v", got, err)
	}
	got, version, err := s.PublishedVersion("test-screen")
	if err != nil || version != first || string(got) != string(raw) {
		t.Fatalf("published changed: %s %s %v", version, got, err)
	}
	for _, table := range []string{"version_assets", "version_bindings", "version_links"} {
		var a, b int
		if err = db.QueryRow("SELECT count(*) FROM "+table+" WHERE version_id=?", first).Scan(&a); err != nil {
			t.Fatal(err)
		}
		if err = db.QueryRow("SELECT count(*) FROM "+table+" WHERE version_id=?", restored).Scan(&b); err != nil || a == 0 || a != b {
			t.Fatalf("references %s: %d %d %v", table, a, b, err)
		}
	}
	if _, err = db.Exec(`UPDATE points SET archived=1 WHERE id=?`, point); err != nil {
		t.Fatal(err)
	}
	if _, err = s.RestoreDraft(context.Background(), screen.ID, first, 5); err == nil {
		t.Fatal("archived point accepted")
	}
	if _, err = db.Exec(`UPDATE points SET archived=0 WHERE id=?`, point); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(`DELETE FROM version_bindings WHERE version_id=?`, first); err != nil {
		t.Fatal(err)
	}
	if _, err = s.RestoreDraft(context.Background(), screen.ID, first, 5); err == nil {
		t.Fatal("missing binding accepted")
	}
	if _, err = db.Exec(`INSERT INTO version_bindings(version_id,object_id,property,point_id) VALUES(?,'image','visible',?)`, first, point); err != nil {
		t.Fatal(err)
	}
	var originalHash string
	if err = db.QueryRow(`SELECT scene_sha256 FROM screen_versions WHERE id=?`, first).Scan(&originalHash); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(`UPDATE screen_versions SET scene_sha256=? WHERE id=?`, strings.Repeat("0", 64), first); err != nil {
		t.Fatal(err)
	}
	if _, err = s.RestoreDraft(context.Background(), screen.ID, first, 5); err == nil {
		t.Fatal("modified scene accepted")
	}
	if _, err = db.Exec(`UPDATE screen_versions SET scene_sha256=? WHERE id=?`, originalHash, first); err != nil {
		t.Fatal(err)
	}
	if err = os.Remove(filepath.Join(root, filepath.FromSlash(img.Key))); err != nil {
		t.Fatal(err)
	}
	if _, err = s.RestoreDraft(context.Background(), screen.ID, first, 5); err == nil {
		t.Fatal("missing image accepted")
	}
	var v int
	var draft string
	if err = db.QueryRow(`SELECT version,draft_version_id FROM screens WHERE id=?`, screen.ID).Scan(&v, &draft); err != nil || v != 5 || draft != restored {
		t.Fatalf("failed restore mutated screen: %d %s %v", v, draft, err)
	}
}

func TestConcurrentRestoreUsesExpectedVersion(t *testing.T) {
	db, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "test.db")+"?_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	m, err := os.ReadFile("../../migrations/001_init.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(strings.TrimPrefix(string(m), "\ufeff")); err != nil {
		t.Fatal(err)
	}
	s := Service{DB: db}
	screen, err := s.Create("test", "concurrent-test", "editable")
	if err != nil {
		t.Fatal(err)
	}
	raw := []byte(`{"schemaVersion":1,"canvas":{"width":10,"height":10},"mode":"editable","layers":[],"assets":[],"objects":[]}`)
	first, err := s.SaveDraft(screen.ID, 1, raw)
	if err != nil {
		t.Fatal(err)
	}
	start := make(chan struct{})
	results := make(chan error, 8)
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			_, err := s.RestoreDraft(context.Background(), screen.ID, first, 2)
			results <- err
		}()
	}
	close(start)
	wg.Wait()
	close(results)
	success, conflicts := 0, 0
	for err := range results {
		if err == nil {
			success++
		} else if err == ErrConflict {
			conflicts++
		} else {
			t.Fatalf("unexpected error: %v", err)
		}
	}
	if success != 1 || conflicts != 7 {
		t.Fatalf("success=%d conflicts=%d", success, conflicts)
	}
	var count int
	if err = db.QueryRow(`SELECT count(*) FROM screen_versions WHERE screen_id=?`, screen.ID).Scan(&count); err != nil || count != 2 {
		t.Fatalf("versions %d: %v", count, err)
	}
}

func TestVersionsHTTPValidationAndAuth(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	m, err := os.ReadFile("../../migrations/001_init.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(strings.TrimPrefix(string(m), "\ufeff")); err != nil {
		t.Fatal(err)
	}
	s := Service{DB: db}
	screen, err := s.Create("x", "versions-http", "editable")
	if err != nil {
		t.Fatal(err)
	}
	raw := []byte(`{"schemaVersion":1,"canvas":{"width":10,"height":10},"mode":"editable","layers":[],"assets":[],"objects":[]}`)
	first, err := s.SaveDraft(screen.ID, 1, raw)
	if err != nil {
		t.Fatal(err)
	}
	gin.SetMode(gin.TestMode)
	r := gin.New()
	g := r.Group("/api/v1")
	g.Use(func(c *gin.Context) {
		if c.GetHeader("X-Test-Auth") != "yes" {
			c.AbortWithStatus(401)
			return
		}
		c.Next()
	})
	RegisterAdmin(g, db)
	call := func(method, path, body string, authorized bool) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		if authorized {
			req.Header.Set("X-Test-Auth", "yes")
		}
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		return w
	}
	path := "/api/v1/screens/" + screen.ID + "/versions"
	if w := call("GET", path, "", false); w.Code != 401 {
		t.Fatalf("anonymous: %d", w.Code)
	}
	if w := call("GET", path+"?limit=101", "", true); w.Code != 400 {
		t.Fatalf("invalid limit: %d", w.Code)
	}
	if w := call("GET", path+"?before=oops", "", true); w.Code != 400 {
		t.Fatalf("invalid cursor: %d", w.Code)
	}
	w := call("GET", path, "", true)
	var response struct {
		Data VersionPage `json:"data"`
	}
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &response) != nil || len(response.Data.Items) != 1 {
		t.Fatalf("list: %d %s", w.Code, w.Body)
	}
	w = call("POST", path+"/"+first+"/restore", `{"expectedVersion":2}`, true)
	if w.Code != http.StatusOK {
		t.Fatalf("restore: %d %s", w.Code, w.Body)
	}
	w = call("POST", path+"/"+first+"/restore", `{"expectedVersion":2}`, true)
	if w.Code != http.StatusConflict {
		t.Fatalf("stale: %d %s", w.Code, w.Body)
	}
}
