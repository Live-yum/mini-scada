package transport

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"mini-scada/internal/collector"
)

// TestCollectorReadinessMatrix pins the pure readiness decision matrix. The
// failing production behaviour this replaces was "collector pointer is non-nil,
// therefore ok": a fleet where every connection is in error still reported
// /health/ready as ready.
func TestCollectorReadinessMatrix(t *testing.T) {
	started := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	withinGrace := started.Add(10 * time.Second)
	afterGrace := started.Add(collectorStartupGrace + time.Second)
	const a = "0123456789abcdef0123456789abcdef"
	const b = "ffffffffffffffffffffffffffffffff"

	tests := []struct {
		name       string
		states     map[string]string
		enabled    []string
		startedAt  time.Time
		now        time.Time
		wantStatus string
		wantDetail string // substring; empty means no detail
	}{
		{"no connections", map[string]string{}, nil, started, afterGrace, "ok", ""},
		{"all connected", map[string]string{a: "connected", b: "connected"}, []string{a, b}, started, afterGrace, "ok", ""},
		{"one error", map[string]string{a: "connected", b: "error"}, []string{a, b}, started, afterGrace, "degraded", "1 个连接异常"},
		{"disconnected is a fault", map[string]string{b: "disconnected"}, []string{b}, started, afterGrace, "degraded", "1 个连接异常"},
		{"disabled connection state ignored", map[string]string{b: "error"}, []string{a}, started, afterGrace, "ok", ""},
		{"enabled connection without worker state", map[string]string{}, []string{a, b}, started, afterGrace, "ok", ""},
		{"connecting inside grace is ok", map[string]string{a: "connecting"}, []string{a}, started, withinGrace, "ok", ""},
		{"connecting after grace degrades", map[string]string{a: "connecting"}, []string{a}, started, afterGrace, "degraded", "1 个连接仍在连接"},
		{"reconnecting after grace degrades", map[string]string{a: "reconnecting"}, []string{a}, started, afterGrace, "degraded", "1 个连接仍在连接"},
		{"error and grace-window connecting", map[string]string{a: "error", b: "connecting"}, []string{a, b}, started, withinGrace, "degraded", "1 个连接异常"},
		{"error and overdue connecting", map[string]string{a: "error", b: "connecting"}, []string{a, b}, started, afterGrace, "degraded", "1 个连接异常，1 个连接仍在连接"},
		{"zero startedAt means grace elapsed", map[string]string{a: "connecting"}, []string{a}, time.Time{}, afterGrace, "degraded", "1 个连接仍在连接"},
		{"zero startedAt keeps faults visible", map[string]string{a: "error"}, []string{a}, time.Time{}, time.Time{}, "degraded", "1 个连接异常"},
		{"unknown collector state is a fault", map[string]string{a: "stopped"}, []string{a}, started, withinGrace, "degraded", "1 个连接异常"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			status, detail := collectorReadiness(tc.states, tc.enabled, tc.startedAt, tc.now)
			if status != tc.wantStatus {
				t.Fatalf("status = %q, want %q (detail %q)", status, tc.wantStatus, detail)
			}
			if tc.wantDetail == "" && status == "ok" && detail != "" {
				t.Fatalf("ok must not carry a detail: %q", detail)
			}
			if tc.wantDetail != "" && detail != tc.wantDetail {
				t.Fatalf("detail = %q, want %q", detail, tc.wantDetail)
			}
			if status == "degraded" && detail == "" {
				t.Fatal("degraded readiness must explain why")
			}
			// The public detail must never carry connection identifiers.
			for _, id := range tc.enabled {
				if len(id) > 0 && detail != "" && strings.Contains(detail, id) {
					t.Fatalf("readiness detail leaks a connection ID: %q", detail)
				}
			}
		})
	}
}

type readinessEnvelope struct {
	Data struct {
		Status string `json:"status"`
		Checks map[string]struct {
			Status string `json:"status"`
			Detail string `json:"detail"`
		} `json:"checks"`
	} `json:"data"`
	Error struct {
		Code string `json:"code"`
	} `json:"error"`
}

func callReadiness(t *testing.T, s *server) (*httptest.ResponseRecorder, readinessEnvelope) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest("GET", "http://localhost/api/v1/health/ready", nil)
	request.RemoteAddr = "127.0.0.1:1234"
	s.routes().ServeHTTP(recorder, request)
	var parsed readinessEnvelope
	if err := json.Unmarshal(recorder.Body.Bytes(), &parsed); err != nil {
		t.Fatalf("non-JSON readiness response %d: %s", recorder.Code, recorder.Body.String())
	}
	return recorder, parsed
}

// TestReadinessCollectorNoWorkerStatesStaysReady drives the real HTTP probe with
// a started collector that has no workers yet (enabled connections without
// points): the new collector check must not panic and must not turn the
// legitimate "no worker state" case into a degradation.
func TestReadinessCollectorNoWorkerStatesStaysReady(t *testing.T) {
	db := newOverviewTestDB(t)
	for i, enabled := range []int{1, 1, 0} {
		if _, err := db.Exec(`INSERT INTO connections(id,name,protocol,options_json,enabled,created_ms,updated_ms) VALUES(?,?,?,'{}',?,0,0)`,
			fmt.Sprintf("%032x", i+1), fmt.Sprintf("conn-%d", i), "modbus_tcp", enabled); err != nil {
			t.Fatal(err)
		}
	}
	manager := collector.New()
	t.Cleanup(manager.Close)
	s := &server{db: db, attempts: map[string][]time.Time{}, values: map[string]gin.H{}, collector: manager, startedAt: time.Now()}
	recorder, parsed := callReadiness(t, s)
	if recorder.Code != http.StatusOK {
		t.Fatalf("ready status = %d: %s", recorder.Code, recorder.Body.String())
	}
	if parsed.Data.Status != "ready" {
		t.Fatalf("running collector without faults must stay ready: %s", recorder.Body.String())
	}
	check, ok := parsed.Data.Checks["collector"]
	if !ok || check.Status != "ok" || check.Detail != "" {
		t.Fatalf("collector check = %+v (present=%v)", check, ok)
	}
}

// TestReadinessCollectorQueryFailureDegradesNotReady proves an unreadable
// enabled-connection set is reported as unknown (degraded envelope) instead of a
// confident ready, while the required database dependency still pings.
func TestReadinessCollectorQueryFailureDegradesNotReady(t *testing.T) {
	db := newOverviewTestDB(t)
	if _, err := db.Exec("DROP TABLE connections"); err != nil {
		t.Fatal(err)
	}
	manager := collector.New()
	t.Cleanup(manager.Close)
	s := &server{db: db, attempts: map[string][]time.Time{}, values: map[string]gin.H{}, collector: manager, startedAt: time.Now()}
	recorder, parsed := callReadiness(t, s)
	if recorder.Code != http.StatusOK {
		t.Fatalf("optional dependency failure must not 503: %d %s", recorder.Code, recorder.Body.String())
	}
	if parsed.Data.Status != "degraded" {
		t.Fatalf("unreadable connection states must degrade readiness: %s", recorder.Body.String())
	}
	check, ok := parsed.Data.Checks["collector"]
	if !ok || check.Status != "unknown" || check.Detail == "" {
		t.Fatalf("collector check = %+v (present=%v)", check, ok)
	}
}
