package transport

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"mini-scada/drivers/httpjson"
	"mini-scada/internal/collector"
	_ "modernc.org/sqlite"
)

// D02 regression tests: sensitive custom HTTP headers are write-only, stored in
// the connection secret column, never returned by read APIs and sent only over
// HTTPS. These are long-term tests; the former defect was found with a temporary
// overlay that asserted the leak, which is not kept.
const d02Marker = "synthetic-api-key-d02-sentinel"

type headerHarness struct {
	t          *testing.T
	db         *sql.DB
	s          *server
	router     http.Handler
	base       string
	deviceBase string
	device     *d02Device
	caPEM      string
}

type d02Device struct {
	mu       sync.Mutex
	requests []http.Header
}

func (d *d02Device) snapshot() []http.Header {
	d.mu.Lock()
	defer d.mu.Unlock()
	out := make([]http.Header, len(d.requests))
	copy(out, d.requests)
	return out
}

func newHeaderHarness(t *testing.T) *headerHarness {
	t.Helper()
	t.Setenv("MINISCADA_MASTER_KEY", base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{0x42}, 32)))
	device := &d02Device{}
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		device.mu.Lock()
		device.requests = append(device.requests, r.Header.Clone())
		device.mu.Unlock()
		_, _ = w.Write([]byte(`{"v":42.5}`))
	}))
	t.Cleanup(srv.Close)
	caPEM := string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw}))
	db, e := sql.Open("sqlite", ":memory:")
	if e != nil {
		t.Fatal(e)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = db.Close() })
	migration, e := os.ReadFile("../../migrations/001_init.sql")
	if e != nil {
		t.Fatal(e)
	}
	if _, e = db.Exec(strings.TrimPrefix(string(migration), "\ufeff")); e != nil {
		t.Fatal(e)
	}
	if _, e = db.Exec(`INSERT INTO sessions(token_hash,csrf_hash,created_ms,expires_ms) VALUES(?,?,?,?)`, hash("token"), hash("csrf"), now(), now()+3600000); e != nil {
		t.Fatal(e)
	}
	manager := collector.New()
	t.Cleanup(manager.Close)
	s := &server{db: db, attempts: map[string][]time.Time{}, values: map[string]gin.H{}, collector: manager}
	router := s.routes()
	httpServer := httptest.NewServer(router)
	t.Cleanup(httpServer.Close)
	return &headerHarness{t: t, db: db, s: s, router: router, base: httpServer.URL, deviceBase: srv.URL, device: device, caPEM: caPEM}
}

func (h *headerHarness) do(method, path string, body any) *httptest.ResponseRecorder {
	h.t.Helper()
	var raw []byte
	if body != nil {
		raw, _ = json.Marshal(body)
	}
	req := httptest.NewRequest(method, h.base+path, bytes.NewReader(raw))
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("Origin", h.base)
	req.AddCookie(&http.Cookie{Name: "session", Value: "token"})
	req.Header.Set("X-CSRF-Token", "csrf")
	w := httptest.NewRecorder()
	h.router.ServeHTTP(w, req)
	return w
}

func (h *headerHarness) data(res *httptest.ResponseRecorder, target any) {
	h.t.Helper()
	var envelope struct {
		Data json.RawMessage `json:"data"`
	}
	if e := json.Unmarshal(res.Body.Bytes(), &envelope); e != nil {
		h.t.Fatalf("decode envelope: %v %s", e, res.Body)
	}
	if e := json.Unmarshal(envelope.Data, target); e != nil {
		h.t.Fatalf("decode data: %v %s", e, envelope.Data)
	}
}

func (h *headerHarness) httpsOptions(extraHeaders []any) map[string]any {
	return map[string]any{
		"url":          h.deviceURL(),
		"timeoutMs":    2000,
		"allowedCidrs": []string{"127.0.0.1/32"},
		"caPem":        h.caPEM,
		"headers":      extraHeaders,
	}
}

func (h *headerHarness) deviceURL() string { return h.deviceBase }

type d02Connection struct {
	ID        string          `json:"id"`
	Version   int             `json:"version"`
	Enabled   bool            `json:"enabled"`
	HasSecret bool            `json:"hasSecret"`
	Options   json.RawMessage `json:"options"`
}

func (h *headerHarness) createConnection(options map[string]any) d02Connection {
	h.t.Helper()
	res := h.do("POST", "/api/v1/connections", map[string]any{"name": "http sensitive " + fmt.Sprint(time.Now().UnixNano()), "protocol": "http", "options": options})
	if res.Code != 200 {
		h.t.Fatalf("create connection: %d %s", res.Code, res.Body)
	}
	var conn d02Connection
	h.data(res, &conn)
	return conn
}

func (h *headerHarness) detail(id string) d02Connection {
	h.t.Helper()
	res := h.do("GET", "/api/v1/connections/"+id, nil)
	if res.Code != 200 {
		h.t.Fatalf("detail: %d %s", res.Code, res.Body)
	}
	if strings.Contains(res.Body.String(), d02Marker) {
		h.t.Fatalf("detail leaked the secret: %s", res.Body)
	}
	var conn d02Connection
	h.data(res, &conn)
	return conn
}

func findHeader(t *testing.T, options json.RawMessage, name string) httpjson.Header {
	t.Helper()
	var parsed httpjson.Options
	if e := json.Unmarshal(options, &parsed); e != nil {
		t.Fatalf("parse options: %v", e)
	}
	for _, header := range parsed.Headers {
		if strings.EqualFold(header.Name, name) {
			return header
		}
	}
	t.Fatalf("header %q not found in %s", name, options)
	return httpjson.Header{}
}

func (h *headerHarness) addPoint(connectionID, code string) string {
	h.t.Helper()
	res := h.do("POST", "/api/v1/points", map[string]any{"connectionId": connectionID, "code": code, "name": code, "type": "float64", "source": map[string]any{"jsonPath": "v"}, "scanMs": 100})
	if res.Code != 200 {
		h.t.Fatalf("create point: %d %s", res.Code, res.Body)
	}
	var point struct {
		ID string `json:"id"`
	}
	h.data(res, &point)
	return point.ID
}

func (h *headerHarness) start(id string) {
	h.t.Helper()
	if res := h.do("POST", "/api/v1/connections/"+id+"/start", map[string]any{}); res.Code != 200 {
		h.t.Fatalf("start: %d %s", res.Code, res.Body)
	}
}

func (h *headerHarness) stop(id string) {
	h.t.Helper()
	if res := h.do("POST", "/api/v1/connections/"+id+"/stop", map[string]any{}); res.Code != 200 {
		h.t.Fatalf("stop: %d %s", res.Code, res.Body)
	}
}

// waitDeviceHeader waits until the TLS device has been called with the wanted
// X-API-KEY value (empty string means the header must be absent).
func (h *headerHarness) waitDeviceHeader(want string, countBefore int) {
	h.t.Helper()
	deadline := time.Now().Add(8 * time.Second)
	for time.Now().Before(deadline) {
		requests := h.device.snapshot()
		if len(requests) > countBefore {
			got := requests[len(requests)-1].Get("X-API-KEY")
			if got == want {
				return
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	h.t.Fatalf("device never received X-API-KEY=%q (requests=%d before=%d)", want, len(h.device.snapshot()), countBefore)
}

func (h *headerHarness) latestQuality(pointID string) (map[string]any, bool) {
	h.t.Helper()
	res := h.do("POST", "/api/v1/values/latest", map[string]any{"pointIds": []string{pointID}})
	if res.Code != 200 {
		return nil, false
	}
	var result struct {
		Items []map[string]any `json:"items"`
	}
	h.data(res, &result)
	if len(result.Items) != 1 {
		return nil, false
	}
	return result.Items[0], true
}

func (h *headerHarness) waitQuality(pointID, quality string) map[string]any {
	h.t.Helper()
	deadline := time.Now().Add(8 * time.Second)
	for time.Now().Before(deadline) {
		value, ok := h.latestQuality(pointID)
		if ok && value["quality"] == quality {
			return value
		}
		time.Sleep(20 * time.Millisecond)
	}
	value, _ := h.latestQuality(pointID)
	h.t.Fatalf("quality %s never observed for %s: %v", quality, pointID, value)
	return nil
}

// assertNoPlaintextAnywhere scans every text column of the configuration database,
// which is also what a backup archive copies. The synthetic marker must not appear
// in options_json, audit rows, connection logs or any other table.
func (h *headerHarness) assertNoPlaintextAnywhere(marker string) {
	h.t.Helper()
	rows, e := h.db.Query(`SELECT name FROM sqlite_master WHERE type="table" AND name NOT LIKE "sqlite_%"`)
	if e != nil {
		h.t.Fatal(e)
	}
	var tables []string
	for rows.Next() {
		var name string
		if e = rows.Scan(&name); e != nil {
			h.t.Fatal(e)
		}
		tables = append(tables, name)
	}
	if e = rows.Err(); e != nil {
		h.t.Fatal(e)
	}
	rows.Close()
	for _, table := range tables {
		columns, e := h.db.Query(fmt.Sprintf(`PRAGMA table_info("%s")`, table))
		if e != nil {
			h.t.Fatal(e)
		}
		var names []string
		for columns.Next() {
			var cid int
			var name, typ string
			var notNull, pk int
			var dflt any
			if e = columns.Scan(&cid, &name, &typ, &notNull, &dflt, &pk); e != nil {
				columns.Close()
				h.t.Fatal(e)
			}
			names = append(names, name)
		}
		columns.Close()
		for _, column := range names {
			var found int
			query := fmt.Sprintf(`SELECT count(*) FROM "%s" WHERE instr(CAST("%s" AS TEXT), ?) > 0`, table, column)
			if e = h.db.QueryRow(query, marker).Scan(&found); e != nil {
				h.t.Fatalf("scan %s.%s: %v", table, column, e)
			}
			if found != 0 {
				h.t.Fatalf("plaintext secret found in %s.%s", table, column)
			}
		}
	}
}

func (h *headerHarness) patchOptions(id string, version int, options map[string]any) {
	h.t.Helper()
	res := h.do("PATCH", "/api/v1/connections/"+id, map[string]any{"expectedVersion": version, "options": options})
	if res.Code != 200 {
		h.t.Fatalf("patch options: %d %s", res.Code, res.Body)
	}
}
func TestD02SensitiveHTTPHeaderLifecycle(t *testing.T) {
	h := newHeaderHarness(t)
	conn := h.createConnection(h.httpsOptions([]any{
		map[string]any{"name": "X-API-KEY", "value": d02Marker},
		map[string]any{"name": "X-ProjectID", "value": "project-7"},
	}))
	if !conn.HasSecret {
		t.Fatalf("create reply does not report hasSecret: %+v", conn)
	}
	var storedOptions string
	var storedBlob []byte
	if e := h.db.QueryRow(`SELECT options_json,secret_blob FROM connections WHERE id=?`, conn.ID).Scan(&storedOptions, &storedBlob); e != nil {
		t.Fatal(e)
	}
	if strings.Contains(storedOptions, d02Marker) {
		t.Fatalf("plaintext secret persisted in options_json: %s", storedOptions)
	}
	if len(storedBlob) == 0 {
		t.Fatal("sensitive header value was not sealed into secret_blob")
	}
	var parsed httpjson.Options
	if e := json.Unmarshal([]byte(storedOptions), &parsed); e != nil {
		t.Fatal(e)
	}
	key := findHeader(t, json.RawMessage(storedOptions), "X-API-KEY")
	if !key.Secret || key.Value != "" || key.HasSecret {
		t.Fatalf("stored sensitive header shape: %+v", key)
	}
	if project := findHeader(t, json.RawMessage(storedOptions), "X-ProjectID"); project.Value != "project-7" || project.Secret {
		t.Fatalf("ordinary header changed: %+v", project)
	}

	// Read APIs expose the header name and hasSecret only.
	detail := h.detail(conn.ID)
	detailKey := findHeader(t, detail.Options, "X-API-KEY")
	if !detailKey.Secret || !detailKey.HasSecret || detailKey.Value != "" {
		t.Fatalf("detail sensitive header shape: %+v", detailKey)
	}
	if !detail.HasSecret {
		t.Fatal("detail hasSecret false with a stored secret")
	}
	list := h.do("GET", "/api/v1/connections?pageSize=200", nil)
	if list.Code != 200 || strings.Contains(list.Body.String(), d02Marker) {
		t.Fatalf("list leaked the secret: %d %s", list.Code, list.Body)
	}

	// A duplicate never copies the secret or the sensitive header entry.
	dupRes := h.do("POST", "/api/v1/connections/"+conn.ID+"/duplicate", map[string]any{})
	if dupRes.Code != 200 {
		t.Fatalf("duplicate: %d %s", dupRes.Code, dupRes.Body)
	}
	var dup d02Connection
	h.data(dupRes, &dup)
	var dupOptions string
	var dupBlob []byte
	if e := h.db.QueryRow(`SELECT options_json,secret_blob FROM connections WHERE id=?`, dup.ID).Scan(&dupOptions, &dupBlob); e != nil {
		t.Fatal(e)
	}
	if strings.Contains(dupOptions, d02Marker) || len(dupBlob) != 0 {
		t.Fatalf("duplicate copied secrets: options=%s blob=%d", dupOptions, len(dupBlob))
	}
	for _, header := range []httpjson.Header{findHeader(t, json.RawMessage(dupOptions), "X-ProjectID")} {
		if header.Value != "project-7" {
			t.Fatalf("duplicate ordinary header: %+v", header)
		}
	}
	var dupParsed httpjson.Options
	_ = json.Unmarshal([]byte(dupOptions), &dupParsed)
	for _, header := range dupParsed.Headers {
		if strings.EqualFold(header.Name, "X-API-KEY") {
			t.Fatalf("duplicate kept a value-less sensitive header: %+v", header)
		}
	}

	// A sensitive header is refused for plaintext HTTP at save time.
	bad := map[string]any{"url": "http://127.0.0.1:9/", "timeoutMs": 1000, "allowInsecure": true, "allowedCidrs": []string{"127.0.0.1/32"}, "headers": []any{map[string]any{"name": "X-API-KEY", "value": d02Marker}}}
	if res := h.do("POST", "/api/v1/connections", map[string]any{"name": "plain http", "protocol": "http", "options": bad}); res.Code != 400 {
		t.Fatalf("plaintext HTTP sensitive header accepted: %d %s", res.Code, res.Body)
	}

	// The real header value is decrypted and sent over the TLS connection.
	point := h.addPoint(conn.ID, "D02-KEY-1")
	h.start(conn.ID)
	h.waitDeviceHeader(d02Marker, 0)
	requests := h.device.snapshot()
	last := requests[len(requests)-1]
	if last.Get("X-ProjectID") != "project-7" {
		t.Fatalf("ordinary header missing on the wire: %v", last)
	}
	if last.Get("Authorization") != "" {
		t.Fatal("unexpected Authorization header")
	}
	if value := h.waitQuality(point, "good"); value["value"] == nil {
		t.Fatalf("good sample without a value: %v", value)
	}

	// Restart: a fresh collector manager (new process model) can decrypt and send
	// the same value from the persisted secret column.
	h.stop(conn.ID)
	h.waitQuality(point, "unknown")
	before := len(h.device.snapshot())
	if _, e := h.db.Exec(`UPDATE connections SET enabled=1 WHERE id=?`, conn.ID); e != nil {
		t.Fatal(e)
	}
	restarted := collector.New()
	if e := restarted.Sync(context.Background(), h.db); e != nil {
		t.Fatalf("restart sync: %v", e)
	}
	h.waitDeviceHeader(d02Marker, before)
	if _, e := h.db.Exec(`UPDATE connections SET enabled=0 WHERE id=?`, conn.ID); e != nil {
		t.Fatal(e)
	}
	_ = restarted.Sync(context.Background(), h.db)
	restarted.Close()

	// Keep: a value-less sensitive entry keeps the stored value.
	detail = h.detail(conn.ID)
	h.patchOptions(conn.ID, detail.Version, h.httpsOptions([]any{
		map[string]any{"name": "X-API-KEY", "secret": true},
		map[string]any{"name": "X-ProjectID", "value": "project-7"},
	}))
	before = len(h.device.snapshot())
	h.start(conn.ID)
	h.waitDeviceHeader(d02Marker, before)

	// Replace: a new plaintext value replaces the stored one.
	detail = h.detail(conn.ID)
	replaced := d02Marker + "-v2"
	h.patchOptions(conn.ID, detail.Version, h.httpsOptions([]any{
		map[string]any{"name": "X-API-KEY", "value": replaced},
		map[string]any{"name": "X-ProjectID", "value": "project-7"},
	}))
	before = len(h.device.snapshot())
	h.waitDeviceHeader(replaced, before)
	var replacedOptions string
	if e := h.db.QueryRow(`SELECT options_json FROM connections WHERE id=?`, conn.ID).Scan(&replacedOptions); e != nil {
		t.Fatal(e)
	}
	if strings.Contains(replacedOptions, replaced) {
		t.Fatalf("replacement leaked into options_json: %s", replacedOptions)
	}

	// Delete: omitting the header removes its stored value.
	detail = h.detail(conn.ID)
	h.patchOptions(conn.ID, detail.Version, h.httpsOptions([]any{
		map[string]any{"name": "X-ProjectID", "value": "project-7"},
	}))
	before = len(h.device.snapshot())
	h.waitDeviceHeader("", before)
	detail = h.detail(conn.ID)
	if detail.HasSecret {
		t.Fatalf("hasSecret still true after deleting the only secret header")
	}
	var remainingBlob []byte
	if e := h.db.QueryRow(`SELECT secret_blob FROM connections WHERE id=?`, conn.ID).Scan(&remainingBlob); e != nil {
		t.Fatal(e)
	}
	if len(remainingBlob) != 0 {
		t.Fatal("secret column not cleared after deleting the header")
	}

	// Exports and the database/backup content carry no plaintext.
	if res := h.do("GET", "/api/v1/points/export", nil); res.Code != 200 || strings.Contains(res.Body.String(), d02Marker) {
		t.Fatalf("point export leaked: %d %s", res.Code, res.Body)
	}
	h.stop(conn.ID)
	h.assertNoPlaintextAnywhere(d02Marker)
	h.assertNoPlaintextAnywhere(replaced)
}

func TestD02LegacyPlaintextHeaderMigration(t *testing.T) {
	h := newHeaderHarness(t)
	legacyID := strings.Repeat("a", 32)
	legacyOptions := map[string]any{
		"url":          h.deviceURL(),
		"timeoutMs":    2000,
		"allowedCidrs": []string{"127.0.0.1/32"},
		"caPem":        h.caPEM,
		"headers": []any{
			map[string]any{"name": "X-API-KEY", "value": d02Marker},
			map[string]any{"name": "X-ProjectID", "value": "legacy-project"},
		},
	}
	rawLegacy, _ := json.Marshal(legacyOptions)
	if _, e := h.db.Exec(`INSERT INTO connections(id,name,protocol,options_json,created_ms,updated_ms) VALUES(?,?,?,?,?,?)`, legacyID, "legacy header", "http", string(rawLegacy), 0, 0); e != nil {
		t.Fatal(e)
	}
	backupDir := t.TempDir()
	if e := runStartupConnectionMigrations(context.Background(), h.db, backupDir); e != nil {
		t.Fatalf("migration: %v", e)
	}
	entries, e := os.ReadDir(backupDir)
	if e != nil || len(entries) != 1 || !strings.HasPrefix(entries[0].Name(), "backup-pre-http-header-migration-") {
		t.Fatalf("pre-migration backup missing: %v %v", entries, e)
	}
	backupBytes, e := os.ReadFile(backupDir + string(os.PathSeparator) + entries[0].Name())
	if e != nil {
		t.Fatal(e)
	}
	if !strings.Contains(string(backupBytes), d02Marker) {
		t.Fatal("pre-migration backup does not hold the legacy plaintext recovery point")
	}
	var migratedOptions string
	var migratedBlob []byte
	if e = h.db.QueryRow(`SELECT options_json,secret_blob FROM connections WHERE id=?`, legacyID).Scan(&migratedOptions, &migratedBlob); e != nil {
		t.Fatal(e)
	}
	if strings.Contains(migratedOptions, d02Marker) {
		t.Fatalf("migration left plaintext in options_json: %s", migratedOptions)
	}
	if len(migratedBlob) == 0 {
		t.Fatal("migration did not write the sealed secret column")
	}
	detail := h.detail(legacyID)
	if !detail.HasSecret || !findHeader(t, detail.Options, "X-API-KEY").HasSecret {
		t.Fatalf("migrated connection detail: %+v", detail)
	}
	if findHeader(t, detail.Options, "X-ProjectID").Value != "legacy-project" {
		t.Fatal("migration changed an ordinary header")
	}
	// Idempotent: a second startup run changes nothing and creates no new backup.
	if e = runStartupConnectionMigrations(context.Background(), h.db, backupDir); e != nil {
		t.Fatalf("second migration: %v", e)
	}
	var optionsAfter string
	if e = h.db.QueryRow(`SELECT options_json FROM connections WHERE id=?`, legacyID).Scan(&optionsAfter); e != nil {
		t.Fatal(e)
	}
	if optionsAfter != migratedOptions {
		t.Fatalf("migration is not idempotent:\n%s\n%s", migratedOptions, optionsAfter)
	}
	if entriesAfter, _ := os.ReadDir(backupDir); len(entriesAfter) != 1 {
		t.Fatalf("second migration created another backup: %d", len(entriesAfter))
	}
	// The migrated value is decryptable and sent over TLS.
	point := h.addPoint(legacyID, "D02-LEGACY")
	h.start(legacyID)
	h.waitDeviceHeader(d02Marker, 0)
	h.waitQuality(point, "good")
	h.stop(legacyID)
	h.assertNoPlaintextAnywhere(d02Marker)
}
