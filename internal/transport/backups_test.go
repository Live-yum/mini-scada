package transport

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"mini-scada/internal/backup"
	_ "modernc.org/sqlite"
)

func TestOnlineBackupTaskAPI(t *testing.T) {
	dir := t.TempDir()
	for _, sub := range []string{"assets", "import-originals"} {
		if err := os.MkdirAll(filepath.Join(dir, sub), 0700); err != nil {
			t.Fatal(err)
		}
	}
	db, err := openTestDB(filepath.Join(dir, "config.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	s := &server{db: db, dataDir: dir, attempts: map[string][]time.Time{}, values: map[string]gin.H{}}
	r := gin.New()
	group := r.Group("/api/v1")
	group.Use(s.auth)
	RegisterManagement(group, s)
	w := callConnectionOps(r, "POST", "/backups", map[string]any{"kind": "full"})
	if w.Code != http.StatusAccepted {
		t.Fatalf("create backup: %d %s", w.Code, w.Body)
	}
	var created struct {
		Data struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &created); err != nil || created.Data.ID == "" {
		t.Fatalf("create payload: %s %v", w.Body, err)
	}
	deadline := time.Now().Add(10 * time.Second)
	var task struct {
		ID       string           `json:"id"`
		Status   string           `json:"status"`
		Error    string           `json:"error"`
		Manifest *backup.Manifest `json:"manifest"`
	}
	for time.Now().Before(deadline) {
		w = callConnectionOps(r, "GET", "/backups/"+created.Data.ID, nil)
		if w.Code != 200 {
			t.Fatalf("status: %d %s", w.Code, w.Body)
		}
		var envelope struct {
			Data json.RawMessage `json:"data"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &envelope); err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(envelope.Data, &task); err != nil {
			t.Fatal(err)
		}
		if task.Status == "completed" || task.Status == "failed" {
			break
		}
		time.Sleep(30 * time.Millisecond)
	}
	if task.Status != "completed" {
		t.Fatalf("backup failed or timed out: %+v", task)
	}
	if task.Manifest == nil || task.Manifest.HasIoTDBSnapshot {
		t.Fatalf("manifest: %+v", task.Manifest)
	}
	archive := filepath.Join(dir, "backups", "backup-"+created.Data.ID+".zip")
	if _, err := backup.Verify(context.Background(), archive); err != nil {
		t.Fatalf("verify archive: %v", err)
	}
	w = callConnectionOps(r, "GET", "/backups/"+created.Data.ID+"/download", nil)
	if w.Code != 200 || !strings.Contains(w.Header().Get("Content-Type"), "application/zip") {
		t.Fatalf("download: %d %s", w.Code, w.Body)
	}
	restoreDir := filepath.Join(t.TempDir(), "restored")
	w = callConnectionOps(r, "POST", "/backups/"+created.Data.ID+"/restore", map[string]any{"destination": restoreDir, "confirmStopped": true})
	if w.Code != http.StatusAccepted {
		t.Fatalf("restore create: %d %s", w.Code, w.Body)
	}
	var restore struct {
		Data struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &restore); err != nil || restore.Data.ID == "" {
		t.Fatalf("restore payload: %s %v", w.Body, err)
	}
	var restored struct {
		Status string `json:"status"`
		Error  string `json:"error"`
	}
	deadline = time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		w = callConnectionOps(r, "GET", "/backups/"+restore.Data.ID, nil)
		if w.Code != 200 {
			t.Fatalf("restore status: %d %s", w.Code, w.Body)
		}
		var envelope struct {
			Data json.RawMessage `json:"data"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &envelope); err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(envelope.Data, &restored); err != nil {
			t.Fatal(err)
		}
		if restored.Status == "completed" || restored.Status == "failed" {
			break
		}
		time.Sleep(30 * time.Millisecond)
	}
	if restored.Status != "completed" {
		t.Fatalf("restore failed: %+v", restored)
	}
	if _, err := os.Stat(filepath.Join(restoreDir, "config.db")); err != nil {
		t.Fatalf("restored config.db missing: %v", err)
	}
}

func openTestDB(path string) (*sql.DB, error) {
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, err
	}
	schema, err := os.ReadFile("../../migrations/001_init.sql")
	if err != nil {
		db.Close()
		return nil, err
	}
	if _, err = db.Exec(strings.TrimPrefix(string(schema), "\ufeff")); err != nil {
		db.Close()
		return nil, err
	}
	if _, err = db.Exec(`INSERT INTO sessions(token_hash,csrf_hash,created_ms,expires_ms) VALUES(?,?,?,?)`, hash("token"), hash("csrf"), now(), now()+60000); err != nil {
		db.Close()
		return nil, err
	}
	return db, nil
}

func backupCallRaw(router *gin.Engine, method, path, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, "http://localhost/api/v1"+path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.AddCookie(&http.Cookie{Name: "session", Value: "token"})
	req.Header.Set("X-CSRF-Token", "csrf")
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	return w
}

func newBackupServer(t *testing.T) (string, *gin.Engine) {
	t.Helper()
	dir := t.TempDir()
	db, err := openTestDB(filepath.Join(dir, "config.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	s := &server{db: db, dataDir: dir, attempts: map[string][]time.Time{}, values: map[string]gin.H{}}
	r := gin.New()
	group := r.Group("/api/v1")
	group.Use(s.auth)
	RegisterManagement(group, s)
	return dir, r
}

// TestBackupCreateRejectsMalformedBody pins the contract that a corrupt request
// body is a 400 instead of being silently treated as the default "full" backup.
func TestBackupCreateRejectsMalformedBody(t *testing.T) {
	_, router := newBackupServer(t)
	for _, body := range []string{"{", `{"kind": "full"} trailing`, `{"kind": 5}`, `{"kind": "incremental"}`} {
		w := backupCallRaw(router, "POST", "/backups", body)
		if w.Code != 400 {
			t.Fatalf("malformed backup body %q: %d %s", body, w.Code, w.Body)
		}
	}
	// An absent body still means a real, asynchronous full backup. Wait for
	// its terminal state before the fixture closes SQLite and removes its data.
	w := backupCallRaw(router, "POST", "/backups", "")
	if w.Code != http.StatusAccepted {
		t.Fatalf("empty backup body: %d %s", w.Code, w.Body)
	}
	var accepted struct {
		Data struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &accepted); err != nil || accepted.Data.ID == "" {
		t.Fatalf("backup acceptance response: %s %v", w.Body, err)
	}
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		status := backupCallRaw(router, "GET", "/backups/"+accepted.Data.ID, "")
		if status.Code != http.StatusOK {
			t.Fatalf("backup status: %d %s", status.Code, status.Body)
		}
		var done struct {
			Data struct {
				Status string `json:"status"`
				Error  string `json:"error"`
			} `json:"data"`
		}
		if err := json.Unmarshal(status.Body.Bytes(), &done); err != nil {
			t.Fatal(err)
		}
		switch done.Data.Status {
		case "completed":
			return
		case "failed":
			t.Fatalf("default backup failed: %s", done.Data.Error)
		}
	}
	t.Fatal("default backup did not complete in time")
}

// TestRestoreRejectsBadBodyAndDataDirPaths covers restore input hardening: a
// corrupt body must be 400, and the destination guard must survive path
// cleaning, trailing separators and (on Windows) case-only variants of the live
// data directory.
func TestRestoreRejectsBadBodyAndDataDirPaths(t *testing.T) {
	dir, router := newBackupServer(t)
	// Create a real task record so restore reaches the path validation.
	w := backupCallRaw(router, "POST", "/backups", "")
	if w.Code != http.StatusAccepted {
		t.Fatalf("create backup: %d %s", w.Code, w.Body)
	}
	var created struct {
		Data struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &created); err != nil || created.Data.ID == "" {
		t.Fatalf("create payload: %s %v", w.Body, err)
	}
	// The online backup of the (empty) data directory completes quickly; wait
	// for it so restore is allowed.
	deadline := time.Now().Add(10 * time.Second)
	completed := false
	for time.Now().Before(deadline) {
		status := backupCallRaw(router, "GET", "/backups/"+created.Data.ID, "")
		if strings.Contains(status.Body.String(), `"status":"completed"`) {
			completed = true
			break
		}
		if strings.Contains(status.Body.String(), `"status":"failed"`) {
			t.Fatalf("backup failed: %s", status.Body)
		}
		time.Sleep(30 * time.Millisecond)
	}
	if !completed {
		t.Fatal("backup did not complete in time")
	}
	restorePath := "/backups/" + created.Data.ID + "/restore"
	if w := backupCallRaw(router, "POST", restorePath, "{"); w.Code != 400 {
		t.Fatalf("malformed restore body: %d %s", w.Code, w.Body)
	}
	for _, destination := range []string{
		dir,                            // the live data directory itself
		filepath.Join(dir, "restored"), // direct child
		filepath.Join(dir, "nested", "..", "restored"), // cleaned child
	} {
		body, _ := json.Marshal(map[string]any{"destination": destination, "confirmStopped": true})
		if w := backupCallRaw(router, "POST", restorePath, string(body)); w.Code != 400 {
			t.Fatalf("restore inside data dir %q: %d %s", destination, w.Code, w.Body)
		}
	}
	if runtime.GOOS == "windows" || runtime.GOOS == "darwin" {
		// Windows and default macOS filesystems resolve paths case-insensitively;
		// a case-only variant must not bypass the guard.
		for _, destination := range []string{strings.ToUpper(dir), filepath.Join(strings.ToUpper(dir), "restored")} {
			body, _ := json.Marshal(map[string]any{"destination": destination, "confirmStopped": true})
			if w := backupCallRaw(router, "POST", restorePath, string(body)); w.Code != 400 {
				t.Fatalf("case-variant data dir %q: %d %s", destination, w.Code, w.Body)
			}
		}
	}
	// A genuinely separate directory is still accepted.
	outside := filepath.Join(t.TempDir(), "restored")
	body, _ := json.Marshal(map[string]any{"destination": outside, "confirmStopped": true})
	accepted := backupCallRaw(router, "POST", restorePath, string(body))
	if accepted.Code != http.StatusAccepted {
		t.Fatalf("restore outside data dir: %d %s", accepted.Code, accepted.Body)
	}
	var restored struct {
		Data struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := json.Unmarshal(accepted.Body.Bytes(), &restored); err != nil || restored.Data.ID == "" {
		t.Fatalf("restore payload: %s %v", accepted.Body, err)
	}
	// An accepted restore is still asynchronous. Do not let TempDir cleanup
	// race the background worker creating files in the isolated destination.
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		status := backupCallRaw(router, "GET", "/backups/"+restored.Data.ID, "")
		if status.Code != http.StatusOK {
			t.Fatalf("restore task status: %d %s", status.Code, status.Body)
		}
		var response struct {
			Data struct {
				Status string `json:"status"`
				Error  string `json:"error"`
			} `json:"data"`
		}
		if err := json.Unmarshal(status.Body.Bytes(), &response); err != nil {
			t.Fatal(err)
		}
		switch response.Data.Status {
		case "completed":
			if _, err := os.Stat(filepath.Join(outside, "config.db")); err != nil {
				t.Fatalf("restored fixture missing: %v", err)
			}
			return
		case "failed":
			t.Fatalf("restore failed: %s", response.Data.Error)
		}
	}
	t.Fatal("restore did not complete in time")
}
