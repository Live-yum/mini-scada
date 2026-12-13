package transport

import (
	"context"
	"encoding/base64"
	"strings"
	"testing"
)

func TestSettingsPersistIoTDBConnection(t *testing.T) {
	t.Setenv("MINISCADA_MASTER_KEY", base64.StdEncoding.EncodeToString([]byte(strings.Repeat("K", 32))))
	h := newViewHarness(t)
	// First save needs no version and returns no secret.
	first := h.do("PATCH", "/api/v1/settings", map[string]any{"expectedVersion": 0, "iotdb": map[string]any{
		"host": "iotdb.internal", "port": 6667, "username": "root", "password": "synthetic-iotdb-password"}}, true)
	if first.Code != 200 || !strings.Contains(first.Body.String(), `"version":1`) || strings.Contains(first.Body.String(), "synthetic-iotdb-password") || strings.Contains(first.Body.String(), "Ciphertext") {
		t.Fatalf("first iotdb save: %d %s", first.Code, first.Body)
	}
	// The secret is persisted sealed and can be resolved at startup.
	var ciphertext string
	if err := h.s.db.QueryRow(`SELECT json_extract(value_json, '$.iotdbPasswordCiphertext') FROM settings WHERE key='system'`).Scan(&ciphertext); err != nil || ciphertext == "" || strings.Contains(ciphertext, "synthetic") {
		t.Fatalf("stored ciphertext: %q %v", ciphertext, err)
	}
	host, port, user, pass, ok, err := resolveIoTDBConfig(context.Background(), h.s.db)
	if err != nil || !ok || host != "iotdb.internal" || port != "6667" || user != "root" || pass != "synthetic-iotdb-password" {
		t.Fatalf("resolve: %q %q %q %q %v %v", host, port, user, pass, ok, err)
	}
	// GET exposes hasPassword but never the secret.
	read := h.do("GET", "/api/v1/settings", nil, true)
	if read.Code != 200 || !strings.Contains(read.Body.String(), `"hasPassword":true`) || strings.Contains(read.Body.String(), "synthetic-iotdb-password") || strings.Contains(read.Body.String(), "Ciphertext") {
		t.Fatalf("read settings: %d %s", read.Code, read.Body)
	}
	// Updating the address without a password keeps the stored secret.
	second := h.do("PATCH", "/api/v1/settings", map[string]any{"expectedVersion": 1, "iotdb": map[string]any{
		"host": "iotdb2.internal", "port": 6668, "username": "admin"}}, true)
	if second.Code != 200 {
		t.Fatalf("second save: %d %s", second.Code, second.Body)
	}
	host, port, user, pass, ok, err = resolveIoTDBConfig(context.Background(), h.s.db)
	if err != nil || !ok || host != "iotdb2.internal" || port != "6668" || user != "admin" || pass != "synthetic-iotdb-password" {
		t.Fatalf("resolve after update: %q %q %q %q %v %v", host, port, user, pass, ok, err)
	}
	// Invalid values are rejected.
	for _, body := range []map[string]any{
		{"expectedVersion": 2, "iotdb": map[string]any{"host": "", "port": 6667, "username": "root"}},
		{"expectedVersion": 2, "iotdb": map[string]any{"host": "bad host", "port": 6667, "username": "root", "password": "x"}},
		{"expectedVersion": 2, "iotdb": map[string]any{"host": "h", "port": 0, "username": "root", "password": "x"}},
		{"expectedVersion": 2, "iotdb": map[string]any{"host": "h", "port": 6667, "username": "root", "password": ""}},
	} {
		if res := h.do("PATCH", "/api/v1/settings", body, true); res.Code != 400 {
			t.Fatalf("invalid iotdb %+v: %d %s", body, res.Code, res.Body)
		}
	}
	// Clearing removes the persisted connection; startup then falls back to env.
	clear := h.do("PATCH", "/api/v1/settings", map[string]any{"expectedVersion": 2, "iotdb": map[string]any{"host": "", "port": 0, "username": ""}}, true)
	if clear.Code != 200 {
		t.Fatalf("clear: %d %s", clear.Code, clear.Body)
	}
	if _, _, _, _, ok, err = resolveIoTDBConfig(context.Background(), h.s.db); err != nil || ok {
		t.Fatalf("resolve after clear: ok=%v err=%v", ok, err)
	}
}

func TestSettingsPersistIoTDBRequiresPasswordOnFirstSave(t *testing.T) {
	t.Setenv("MINISCADA_MASTER_KEY", base64.StdEncoding.EncodeToString([]byte(strings.Repeat("K", 32))))
	h := newViewHarness(t)
	res := h.do("PATCH", "/api/v1/settings", map[string]any{"expectedVersion": 0, "iotdb": map[string]any{
		"host": "iotdb.internal", "port": 6667, "username": "root"}}, true)
	if res.Code != 400 {
		t.Fatalf("first save without password: %d %s", res.Code, res.Body)
	}
}
