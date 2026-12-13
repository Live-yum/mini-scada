package transport

import (
	"bytes"
	"database/sql"
	"encoding/base64"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"mini-scada/internal/secret"
	_ "modernc.org/sqlite"
)

func TestMQTTCredentialsEncryptedVersionedAndDestinationBound(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	migration, err := os.ReadFile("../../migrations/001_init.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(strings.TrimPrefix(string(migration), "\ufeff")); err != nil {
		t.Fatal(err)
	}
	id := "0123456789abcdef0123456789abcdef"
	_, err = db.Exec(`INSERT INTO connections(id,name,protocol,options_json,created_ms,updated_ms) VALUES(?,'x','mqtt','{"broker":"ssl://example.com:8883","timeoutMs":1000,"qos":0}',0,0)`, id)
	if err != nil {
		t.Fatal(err)
	}
	s := &server{db: db, values: map[string]gin.H{}}
	r := gin.New()
	r.PUT("/connections/:id/credentials", s.updateMQTTCredentials)
	r.PATCH("/connections/:id", s.editConnection)
	call := func(method, path, body string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(method, path, bytes.NewBufferString(body)))
		return w
	}
	path := "/connections/" + id + "/credentials"
	t.Setenv("MINISCADA_MASTER_KEY", "")
	request := `{"expectedVersion":1,"action":"replace","username":"test-user","password":"test-password"}`
	if w := call("PUT", path, request); w.Code != 503 {
		t.Fatalf("missing key: %d %s", w.Code, w.Body)
	}
	key := base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{7}, 32))
	t.Setenv("MINISCADA_MASTER_KEY", key)
	w := call("PUT", path, request)
	if w.Code != 200 || strings.Contains(w.Body.String(), "test-password") || strings.Contains(w.Body.String(), "test-user") {
		t.Fatalf("replace: %d %s", w.Code, w.Body)
	}
	var blob []byte
	var options string
	if err = db.QueryRow(`SELECT secret_blob,options_json FROM connections WHERE id=?`, id).Scan(&blob, &options); err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(blob, []byte("test-password")) || strings.Contains(options, "test-password") || strings.Contains(options, "test-user") {
		t.Fatal("plaintext stored")
	}
	box, _ := secret.FromBase64(key)
	creds, err := box.OpenMQTT(id, blob)
	if err != nil || creds.Username != "test-user" || creds.Password != "test-password" {
		t.Fatal("cannot decrypt saved credentials")
	}
	if w = call("PUT", path, request); w.Code != 409 {
		t.Fatalf("stale version: %d", w.Code)
	}
	if w = call("PATCH", "/connections/"+id, `{"expectedVersion":2,"options":{"broker":"ssl://other.example:8883","timeoutMs":1000,"qos":0}}`); w.Code != 400 {
		t.Fatalf("destination change: %d %s", w.Code, w.Body)
	}
	if _, err = db.Exec(`UPDATE connections SET enabled=1 WHERE id=?`, id); err != nil {
		t.Fatal(err)
	}
	if w = call("PUT", path, `{"expectedVersion":2,"action":"clear"}`); w.Code != 400 {
		t.Fatalf("enabled change: %d", w.Code)
	}
	if _, err = db.Exec(`UPDATE connections SET enabled=0 WHERE id=?`, id); err != nil {
		t.Fatal(err)
	}
	if w = call("PUT", path, `{"expectedVersion":2,"action":"clear"}`); w.Code != 200 {
		t.Fatalf("clear: %d %s", w.Code, w.Body)
	}
	var empty bool
	if err = db.QueryRow(`SELECT secret_blob IS NULL FROM connections WHERE id=?`, id).Scan(&empty); err != nil || !empty {
		t.Fatalf("clear persisted: %v", err)
	}
}
