package scada

import (
	"archive/zip"
	"bytes"
	"context"
	"database/sql"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"mini-scada/internal/assets"
	_ "modernc.org/sqlite"
)

func TestVersionExportScopeAndIntegrity(t *testing.T) {
	db, err := sql.Open("sqlite", "file:export-test?mode=memory&cache=shared&_pragma=foreign_keys(1)")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	schema, err := os.ReadFile("../../migrations/001_init.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(strings.TrimPrefix(string(schema), "\ufeff")); err != nil {
		t.Fatal(err)
	}
	root, err := os.MkdirTemp("", "miniscada-export-test-")
	if err != nil {
		t.Fatal(err)
	}
	s := Service{DB: db, AssetRoot: root}
	screen, err := s.Create("Export", "export-test", "editable")
	if err != nil {
		t.Fatal(err)
	}
	other, err := s.Create("Other", "export-other", "editable")
	if err != nil {
		t.Fatal(err)
	}
	var encoded bytes.Buffer
	if err = png.Encode(&encoded, image.NewNRGBA(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatal(err)
	}
	img, err := assets.StoreImage(root, encoded.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	raw := []byte(fmt.Sprintf(`{"schemaVersion":1,"canvas":{"width":100,"height":100},"mode":"editable","layers":[{"id":"main"}],"assets":[{"hash":"%s","mime":"image/png","kind":"image"}],"objects":[{"id":"one","type":"image","layerId":"main","transform":[1,0,0,1,0,0],"geometry":{"assetHash":"%s","width":2,"height":2},"style":{}}],"compat":{"sensitive":"retained"}}`, img.Hash, img.Hash))
	version, err := s.SaveDraft(screen.ID, 1, raw)
	if err != nil {
		t.Fatal(err)
	}
	// A database association alone is insufficient: only assets used in the
	// scene may be exported, even if a stale association exists.
	otherImage := image.NewNRGBA(image.Rect(0, 0, 2, 2))
	otherImage.Set(0, 0, color.NRGBA{R: 255, A: 255})
	var otherBytes bytes.Buffer
	if err = png.Encode(&otherBytes, otherImage); err != nil {
		t.Fatal(err)
	}
	unreferenced, err := assets.StoreImage(root, otherBytes.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	tx, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	if err = assets.RegisterImage(context.Background(), tx, unreferenced, version, "image", 0); err != nil {
		t.Fatal(err)
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
	router := gin.New()
	group := router.Group("/api/v1")
	group.Use(func(c *gin.Context) {
		if c.GetHeader("X-Test-Auth") != "yes" {
			c.AbortWithStatus(401)
			return
		}
		c.Next()
	})
	registerVersionExport(group, db, root, assets.LoadImage)
	call := func(id, ver, auth string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodPost, "/api/v1/screens/"+id+"/export", strings.NewReader(fmt.Sprintf(`{"versionId":%q}`, ver)))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("X-Test-Auth", auth)
		w := httptest.NewRecorder()
		router.ServeHTTP(w, r)
		return w
	}
	if got := call(screen.ID, version, ""); got.Code != 401 {
		t.Fatalf("anonymous: %d", got.Code)
	}
	if got := call(other.ID, version, "yes"); got.Code != 404 {
		t.Fatalf("cross-screen version: %d", got.Code)
	}
	got := call(screen.ID, version, "yes")
	if got.Code != 200 || got.Header().Get("Content-Type") != "application/zip" {
		t.Fatalf("export: %d %s", got.Code, got.Body.String())
	}
	zr, err := zip.NewReader(bytes.NewReader(got.Body.Bytes()), int64(got.Body.Len()))
	if err != nil {
		t.Fatal(err)
	}
	files := map[string][]byte{}
	for _, f := range zr.File {
		r, e := f.Open()
		if e != nil {
			t.Fatal(e)
		}
		files[f.Name], e = io.ReadAll(r)
		r.Close()
		if e != nil {
			t.Fatal(e)
		}
	}
	if len(files) != 3 || !bytes.Equal(files["scene.json"], raw) || !bytes.Equal(files["assets/"+img.Hash], encoded.Bytes()) || !bytes.Contains(files["manifest.json"], []byte(version)) {
		t.Fatalf("unexpected archive entries: %v", zr.File)
	}
	if _, ok := files["assets/"+unreferenced.Hash]; ok {
		t.Fatal("unreferenced image leaked")
	}
	// File I/O must not monopolize the only database connection.
	started, unblock := make(chan struct{}), make(chan struct{})
	var unblockOnce sync.Once
	defer unblockOnce.Do(func() { close(unblock) })
	blockingRouter := gin.New()
	registerVersionExport(blockingRouter.Group("/api/v1"), db, root, func(root, hash string) ([]byte, assets.Image, error) {
		close(started)
		<-unblock
		return assets.LoadImage(root, hash)
	})
	finished := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/screens/"+screen.ID+"/export", strings.NewReader(fmt.Sprintf(`{"versionId":%q}`, version)))
		req.Header.Set("Content-Type", "application/json")
		response := httptest.NewRecorder()
		blockingRouter.ServeHTTP(response, req)
		finished <- response
	}()
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("image loading did not start")
	}
	queryCtx, cancel := context.WithTimeout(context.Background(), time.Second)
	var one int
	err = db.QueryRowContext(queryCtx, "SELECT 1").Scan(&one)
	cancel()
	if err != nil || one != 1 {
		t.Fatalf("database blocked during asset read: %d %v", one, err)
	}
	unblockOnce.Do(func() { close(unblock) })
	select {
	case response := <-finished:
		if response.Code != 200 {
			t.Fatalf("blocked export: %d %s", response.Code, response.Body)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("export did not complete")
	}
	cancelStarted, cancelUnblock := make(chan struct{}), make(chan struct{})
	var cancelUnblockOnce sync.Once
	defer cancelUnblockOnce.Do(func() { close(cancelUnblock) })
	cancelRouter := gin.New()
	registerVersionExport(cancelRouter.Group("/api/v1"), db, root, func(root, hash string) ([]byte, assets.Image, error) {
		close(cancelStarted)
		<-cancelUnblock
		return assets.LoadImage(root, hash)
	})
	exportCtx, cancelExport := context.WithCancel(context.Background())
	defer cancelExport()
	cancelled := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/screens/"+screen.ID+"/export", strings.NewReader(fmt.Sprintf(`{"versionId":%q}`, version))).WithContext(exportCtx)
		req.Header.Set("Content-Type", "application/json")
		response := httptest.NewRecorder()
		cancelRouter.ServeHTTP(response, req)
		cancelled <- response
	}()
	select {
	case <-cancelStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("cancellable image loading did not start")
	}
	cancelExport()
	cancelUnblockOnce.Do(func() { close(cancelUnblock) })
	select {
	case response := <-cancelled:
		if response.Code == 200 || response.Header().Get("Content-Type") == "application/zip" {
			t.Fatalf("cancelled export returned archive: %d", response.Code)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("cancelled export did not stop")
	}
	imagePath := filepath.Join(root, img.Hash[:2], img.Hash)
	if err = os.WriteFile(imagePath, []byte("tampered"), 0600); err != nil {
		t.Fatal(err)
	}
	if got = call(screen.ID, version, "yes"); got.Code != 500 {
		t.Fatalf("tampered image: %d", got.Code)
	}
	if err = os.WriteFile(imagePath, encoded.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(`DELETE FROM version_assets WHERE version_id=? AND kind='image'`, version); err != nil {
		t.Fatal(err)
	}
	if got = call(screen.ID, version, "yes"); got.Code != 500 {
		t.Fatalf("missing authorization: %d", got.Code)
	}
	versionExportSlot <- struct{}{}
	got = call(screen.ID, version, "yes")
	<-versionExportSlot
	if got.Code != 429 {
		t.Fatalf("concurrent export: %d", got.Code)
	}
}

func TestVersionExportBounds(t *testing.T) {
	b := &boundedExport{}
	if _, err := b.Write(make([]byte, maxVersionExport)); err != nil {
		t.Fatal(err)
	}
	if _, err := b.Write([]byte{1}); err != errExportTooLarge {
		t.Fatalf("overflow: %v", err)
	}
}
