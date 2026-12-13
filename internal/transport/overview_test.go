package transport

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	_ "modernc.org/sqlite"

	"mini-scada/internal/collector"
)

func newOverviewTestDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	db.SetMaxOpenConns(1)
	migration, err := os.ReadFile("../../migrations/001_init.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(strings.TrimPrefix(string(migration), "\uFEFF")); err != nil {
		t.Fatal(err)
	}
	return db
}

func overviewRouter(s *server) *gin.Engine {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.GET("/api/v1/overview", s.overview)
	return router
}

type overviewResponse struct {
	Data struct {
		GeneratedAt       int64  `json:"generatedAt"`
		Connections       int    `json:"connections"`
		Points            int    `json:"points"`
		Collector         string `json:"collector"`
		Historian         string `json:"historian"`
		HistoryQueueKnown bool   `json:"historyQueueKnown"`
		ConnectionSummary struct {
			Total      int  `json:"total"`
			Enabled    int  `json:"enabled"`
			Disabled   int  `json:"disabled"`
			Connected  int  `json:"connected"`
			Connecting int  `json:"connecting"`
			Abnormal   int  `json:"abnormal"`
			Unknown    int  `json:"unknown"`
			Idle       int  `json:"idle"`
			Scanned    int  `json:"scanned"`
			Truncated  bool `json:"truncated"`
			Partial    bool `json:"partial"`
			ByProtocol []struct {
				Protocol string `json:"protocol"`
				Count    int    `json:"count"`
			} `json:"byProtocol"`
		} `json:"connectionSummary"`
		Attention struct {
			Items []struct {
				ID       string `json:"id"`
				Name     string `json:"name"`
				Protocol string `json:"protocol"`
				State    string `json:"state"`
			} `json:"items"`
			Total     int  `json:"total"`
			Truncated bool `json:"truncated"`
		} `json:"attention"`
		History struct {
			Status    string `json:"status"`
			CheckedAt int64  `json:"checkedAt"`
		} `json:"history"`
		Warnings []string `json:"warnings"`
		Error    struct {
			Code string `json:"code"`
		} `json:"error"`
	} `json:"data"`
	Error struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

func callOverview(t *testing.T, s *server) (*httptest.ResponseRecorder, overviewResponse) {
	t.Helper()
	recorder := httptest.NewRecorder()
	overviewRouter(s).ServeHTTP(recorder, httptest.NewRequest("GET", "/api/v1/overview", nil))
	var parsed overviewResponse
	if recorder.Code == 200 || recorder.Code == 500 {
		if err := json.Unmarshal(recorder.Body.Bytes(), &parsed); err != nil {
			t.Fatalf("decode overview %s: %v", recorder.Body.String(), err)
		}
	}
	return recorder, parsed
}

func TestOverviewAggregatesBeyondFirstPage(t *testing.T) {
	db := newOverviewTestDB(t)
	tx, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 201; i++ {
		protocol := "mqtt"
		if i%2 == 0 {
			protocol = "opcua"
		}
		if _, err = tx.Exec(`INSERT INTO connections(id,name,protocol,options_json,enabled,created_ms,updated_ms) VALUES(?,?,?,'{}',1,0,0)`, fmt.Sprintf("%032x", i+1), fmt.Sprintf("conn-%03d", i), protocol); err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < 1205; i++ {
		archived := 0
		if i >= 1200 {
			archived = 1
		}
		if _, err = tx.Exec(`INSERT INTO points(id,connection_id,code,name,source_key,source_json,type,archived,created_ms,updated_ms) VALUES(?,?,?,?,?,'{}','float64',?,0,0)`,
			fmt.Sprintf("%032x", i+1), fmt.Sprintf("%032x", i%201+1), fmt.Sprintf("p%04d", i), fmt.Sprintf("point %d", i), fmt.Sprintf("k%04d", i), archived); err != nil {
			t.Fatal(err)
		}
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}

	s := &server{db: db}
	recorder, parsed := callOverview(t, s)
	if recorder.Code != 200 {
		t.Fatalf("overview status = %d: %s", recorder.Code, recorder.Body.String())
	}
	if parsed.Data.Connections != 201 || parsed.Data.Points != 1200 {
		t.Fatalf("totals = connections %d points %d", parsed.Data.Connections, parsed.Data.Points)
	}
	summary := parsed.Data.ConnectionSummary
	if summary.Total != 201 || summary.Enabled != 201 || summary.Disabled != 0 || summary.Scanned != 201 || summary.Truncated || summary.Partial {
		t.Fatalf("summary = %+v", summary)
	}
	if parsed.Data.Collector != "stopped" || summary.Connected != 0 || summary.Unknown != 201 || summary.Idle != 0 {
		t.Fatalf("stopped collector must classify enabled connections as unknown: %+v collector=%q", summary, parsed.Data.Collector)
	}
	if parsed.Data.Attention.Total != 201 || len(parsed.Data.Attention.Items) != overviewAttentionLimit || !parsed.Data.Attention.Truncated {
		t.Fatalf("attention must be bounded and honest: total=%d items=%d truncated=%v", parsed.Data.Attention.Total, len(parsed.Data.Attention.Items), parsed.Data.Attention.Truncated)
	}
	protocolTotal := 0
	for _, item := range summary.ByProtocol {
		protocolTotal += item.Count
	}
	if protocolTotal != 201 || len(summary.ByProtocol) != 2 {
		t.Fatalf("protocol breakdown = %+v", summary.ByProtocol)
	}
	if parsed.Data.Historian != "unconfigured" || parsed.Data.History.Status != "unconfigured" || parsed.Data.History.CheckedAt <= 0 {
		t.Fatalf("history dependency must be explicit: %+v", parsed.Data.History)
	}
	if parsed.Data.GeneratedAt <= 0 || !parsed.Data.HistoryQueueKnown {
		t.Fatalf("generatedAt/queueKnown missing: %+v", parsed.Data)
	}
	if len(parsed.Data.Warnings) == 0 {
		t.Fatalf("stopped collector must be reported as a warning: %+v", parsed.Data)
	}

	// A running collector changes the classification of enabled connections that
	// never produced a worker state, and the collector status becomes truthful.
	s.collector = collector.New()
	defer s.collector.Close()
	_, parsed = callOverview(t, s)
	if parsed.Data.Collector != "running" || parsed.Data.ConnectionSummary.Idle != 201 || parsed.Data.ConnectionSummary.Connecting != 0 || parsed.Data.ConnectionSummary.Unknown != 0 {
		t.Fatalf("running collector classification = %+v collector=%q", parsed.Data.ConnectionSummary, parsed.Data.Collector)
	}
	// N2: an enabled connection without a collector worker is idle on both
	// operational surfaces: the overview must not list it as needing attention
	// and readiness must not degrade because of a non-signal.
	if parsed.Data.Attention.Total != 0 || len(parsed.Data.Attention.Items) != 0 {
		t.Fatalf("idle connections must not be attention items: %+v", parsed.Data.Attention)
	}
	enabledIDs := make([]string, 0, 201)
	for i := 0; i < 201; i++ {
		enabledIDs = append(enabledIDs, fmt.Sprintf("%032x", i+1))
	}
	if status, detail := collectorReadiness(map[string]string{}, enabledIDs, time.Now(), time.Now()); status != "ok" {
		t.Fatalf("idle connections must not degrade readiness: %s %s", status, detail)
	}
}

func TestOverviewCountsAllProtocolsAndDisabled(t *testing.T) {
	db := newOverviewTestDB(t)
	for i, protocol := range []string{"opcua", "mqtt", "http", "mqtt"} {
		enabled := 1
		if i == 3 {
			enabled = 0
		}
		if _, err := db.Exec(`INSERT INTO connections(id,name,protocol,options_json,enabled,created_ms,updated_ms) VALUES(?,?,?,'{}',?,0,0)`, fmt.Sprintf("%032x", i+1), fmt.Sprintf("c%d", i), protocol, enabled); err != nil {
			t.Fatal(err)
		}
	}
	s := &server{db: db}
	recorder, parsed := callOverview(t, s)
	if recorder.Code != 200 {
		t.Fatalf("status = %d", recorder.Code)
	}
	summary := parsed.Data.ConnectionSummary
	if summary.Total != 4 || summary.Enabled != 3 || summary.Disabled != 1 {
		t.Fatalf("summary = %+v", summary)
	}
	counts := map[string]int{}
	for _, item := range summary.ByProtocol {
		counts[item.Protocol] = item.Count
	}
	if counts["opcua"] != 1 || counts["mqtt"] != 2 || counts["http"] != 1 {
		t.Fatalf("protocol counts = %+v", counts)
	}
	if parsed.Data.Attention.Total != 3 || len(parsed.Data.Attention.Items) != 3 {
		t.Fatalf("enabled non-connected connections must be listed: %+v", parsed.Data.Attention)
	}
}

func TestOverviewQueryFailureIsExplicit(t *testing.T) {
	db := newOverviewTestDB(t)
	if _, err := db.Exec(`DROP TABLE connections`); err != nil {
		t.Fatal(err)
	}
	recorder, _ := callOverview(t, &server{db: db})
	if recorder.Code != 500 || !strings.Contains(recorder.Body.String(), "INTERNAL_ERROR") {
		t.Fatalf("failed aggregation must be an explicit 500, got %d: %s", recorder.Code, recorder.Body.String())
	}
}

// N2: the overview and readiness must agree on enabled connections that have no
// collector worker state (for example a connection without points). Both report
// them as a non-signal: overview "idle"/not attention, readiness "ok".
func TestOverviewIdleConnectionsMatchReadiness(t *testing.T) {
	db := newOverviewTestDB(t)
	for i := 0; i < 3; i++ {
		if _, err := db.Exec(`INSERT INTO connections(id,name,protocol,options_json,enabled,created_ms,updated_ms) VALUES(?,?,?,'{}',1,0,0)`, fmt.Sprintf("%032x", i+1), fmt.Sprintf("idle-%d", i), "mqtt"); err != nil {
			t.Fatal(err)
		}
	}
	manager := collector.New()
	defer manager.Close()
	s := &server{db: db, collector: manager, startedAt: time.Now()}
	recorder, parsed := callOverview(t, s)
	if recorder.Code != 200 {
		t.Fatalf("status = %d", recorder.Code)
	}
	summary := parsed.Data.ConnectionSummary
	if summary.Idle != 3 || summary.Connecting != 0 || summary.Abnormal != 0 || summary.Unknown != 0 {
		t.Fatalf("idle summary = %+v", summary)
	}
	if parsed.Data.Attention.Total != 0 || len(parsed.Data.Attention.Items) != 0 {
		t.Fatalf("idle connections must not be attention: %+v", parsed.Data.Attention)
	}
	if len(parsed.Data.Warnings) != 0 {
		t.Fatalf("idle connections must not warn: %+v", parsed.Data.Warnings)
	}
	states := manager.States()
	enabledIDs := []string{fmt.Sprintf("%032x", 1), fmt.Sprintf("%032x", 2), fmt.Sprintf("%032x", 3)}
	if status, detail := collectorReadiness(states, enabledIDs, s.startedAt, time.Now()); status != "ok" {
		t.Fatalf("readiness disagrees with overview idle semantics: %s %s", status, detail)
	}
}
