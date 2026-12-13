package historian

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	_ "modernc.org/sqlite"
)

func providerTestRouter(t *testing.T, db *sql.DB, provider StoreProvider) *gin.Engine {
	t.Helper()
	gin.SetMode(gin.TestMode)
	router := gin.New()
	RegisterHistoryProvider(router.Group("/api/v1"), db, provider)
	return router
}

func providerTestBody(t *testing.T) []byte {
	t.Helper()
	body, err := json.Marshal(map[string]any{
		"pointIds": []string{"0123456789abcdef0123456789abcdef"},
		"start":    time.UnixMilli(0).UTC(),
		"end":      time.UnixMilli(1000).UTC(),
		"mode":     "raw",
		"limit":    1,
	})
	if err != nil {
		t.Fatal(err)
	}
	return body
}

// TestHistoryProviderResolvedPerRequest proves a hot-swappable runtime can
// register a provider once and have every request observe the then-active
// store, instead of a store pointer captured at startup.
func TestHistoryProviderResolvedPerRequest(t *testing.T) {
	var calls atomic.Int32
	router := providerTestRouter(t, nil, func() *IoTDB {
		calls.Add(1)
		return nil
	})
	body := providerTestBody(t)
	for i := 0; i < 3; i++ {
		response := httptest.NewRecorder()
		request := httptest.NewRequest("POST", "/api/v1/values/history", bytes.NewReader(body))
		request.Header.Set("Content-Type", "application/json")
		router.ServeHTTP(response, request)
		if response.Code != 503 || !bytes.Contains(response.Body.Bytes(), []byte("HISTORIAN_UNAVAILABLE")) {
			t.Fatalf("request %d: %d %s", i, response.Code, response.Body.String())
		}
	}
	exportResponse := httptest.NewRecorder()
	exportRequest := httptest.NewRequest("POST", "/api/v1/values/history/export", bytes.NewReader(body))
	exportRequest.Header.Set("Content-Type", "application/json")
	router.ServeHTTP(exportResponse, exportRequest)
	if exportResponse.Code != 503 {
		t.Fatalf("export: %d %s", exportResponse.Code, exportResponse.Body.String())
	}
	if got := calls.Load(); got != 4 {
		t.Fatalf("provider calls: %d, want one per request (4)", got)
	}
}

// TestHistoryProviderSwitchesToRetiredStoreFailsClosed proves that after a swap
// retires the old store, requests that still resolve it get a clean unavailable
// response instead of touching a closed pool.
func TestHistoryProviderSwitchesToRetiredStoreFailsClosed(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	if _, err = db.Exec(`CREATE TABLE points(id TEXT PRIMARY KEY,type TEXT,name TEXT,unit TEXT); INSERT INTO points VALUES('0123456789abcdef0123456789abcdef','float64','p','C')`); err != nil {
		t.Fatal(err)
	}
	store, err := NewIoTDB(Config{Host: "127.0.0.1", Port: "1", Username: "u", Password: "p", PoolSize: 1, TimeoutMS: 100})
	if err != nil {
		t.Fatal(err)
	}
	store.Close()
	router := providerTestRouter(t, db, func() *IoTDB { return store })
	response := httptest.NewRecorder()
	request := httptest.NewRequest("POST", "/api/v1/values/history", bytes.NewReader(providerTestBody(t)))
	request.Header.Set("Content-Type", "application/json")
	router.ServeHTTP(response, request)
	if response.Code != 503 || !bytes.Contains(response.Body.Bytes(), []byte("HISTORIAN_UNAVAILABLE")) {
		t.Fatalf("retired store request: %d %s", response.Code, response.Body.String())
	}
	_ = context.Background()
}
