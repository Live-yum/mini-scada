package transport

import (
	"context"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"mini-scada/internal/alarm"
	"mini-scada/internal/collector"
	"mini-scada/internal/historian"
	"mini-scada/internal/storage"
)

// Rebuild the handler, collector, alarm runtime, historian and SQLite handle.
// Only the test-owned directory survives. No real configuration, devices,
// remote credentials or shared service are involved.
func openContractService(t *testing.T, dir string, first bool) (viewHarness, func()) {
	t.Helper()
	db, err := storage.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	s := &server{db: db, attempts: map[string][]time.Time{}, values: map[string]gin.H{}, collector: collector.New()}
	ctx, cancel := context.WithCancel(context.Background())
	var listener *httptest.Server
	stop := sync.OnceFunc(func() {
		if listener != nil {
			listener.Close()
		}
		s.shutdownBarrier(cancel, func() {})
		if err := db.Close(); err != nil {
			t.Errorf("close contract store: %v", err)
		}
	})
	t.Cleanup(stop)
	if first {
		if _, err = db.Exec("INSERT INTO admin(id,username,password_hash,updated_ms) VALUES(1,'operator','fixture',0)"); err != nil {
			t.Fatal(err)
		}
		for _, pair := range contractSessions() {
			if _, err = db.Exec("INSERT INTO sessions(token_hash,csrf_hash,created_ms,expires_ms) VALUES(?,?,?,?)", hash(pair[0]), hash(pair[1]), now(), now()+3600000); err != nil {
				t.Fatal(err)
			}
		}
	}
	s.history, err = startHistory(context.Background(), s)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.startAlarmRuntime(ctx); err != nil {
		t.Fatal(err)
	}
	router := s.routes()
	listener = httptest.NewServer(router)
	return viewHarness{t: t, s: s, router: router, base: listener.URL}, stop
}

func contractSessions() [2][2]string {
	return [2][2]string{{"token", "csrf"}, {"contract-peer", "contract-peer-csrf"}}
}

func acknowledgeContract(t *testing.T, h viewHarness, rule, activation string) alarmEventJSON {
	t.Helper()
	start := make(chan struct{})
	ready := make(chan struct{}, 2)
	replies := make(chan *httptest.ResponseRecorder, 2)
	for _, pair := range contractSessions() {
		req := httptest.NewRequest(http.MethodPost, h.base+"/api/v1/alarms/rules/"+rule+"/activations/"+activation+"/ack", nil)
		req.Header.Set("Origin", h.base)
		req.Header.Set("X-CSRF-Token", pair[1])
		req.AddCookie(&http.Cookie{Name: "session", Value: pair[0]})
		go func() {
			res := httptest.NewRecorder()
			ready <- struct{}{}
			<-start
			h.router.ServeHTTP(res, req)
			replies <- res
		}()
	}
	<-ready
	<-ready
	close(start)
	type reply struct {
		Event   alarmEventJSON
		Created bool
	}
	var out [2]reply
	for i := range out {
		res := <-replies
		if res.Code != http.StatusOK {
			t.Fatalf("contract ack: HTTP %d", res.Code)
		}
		h.data(res, &out[i])
	}
	a, b := out[0], out[1]
	if a.Created == b.Created || a.Event != b.Event || a.Event.RuleID != rule || a.Event.ActivationSequence != activation || a.Event.Kind != alarm.EventAcknowledged || a.Event.Actor != "admin:1" || a.Event.OccurredAt.IsZero() {
		t.Fatalf("contract ack replies differ: %+v / %+v", a, b)
	}
	t.Log("two HTTP sessions acknowledged the live activation; one new ledger event")
	return a.Event
}

type contractRow struct {
	ID, Time, Received, Size, Attempts, Retry, Created int64
	Point, Sample                                      string
}

func contractPrefix(t *testing.T, ctx context.Context, q historian.Queue, through int64) []contractRow {
	t.Helper()
	rows, err := q.DB.QueryContext(ctx, "SELECT id,time_ms,received_ms,bytes,attempts,next_retry_ms,created_ms,point_id,sample_json FROM history_outbox WHERE id<=? ORDER BY id", through)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var result []contractRow
	for rows.Next() {
		var r contractRow
		if err = rows.Scan(&r.ID, &r.Time, &r.Received, &r.Size, &r.Attempts, &r.Retry, &r.Created, &r.Point, &r.Sample); err != nil {
			t.Fatal(err)
		}
		result = append(result, r)
	}
	if err = rows.Err(); err != nil {
		t.Fatal(err)
	}
	if len(result) < 5 || len(result) >= 500 {
		t.Fatalf("unexpected restart prefix size: %d", len(result))
	}
	return result
}

func verifyReopenedPrefix(t *testing.T, ctx context.Context, q historian.Queue, through int64, want []contractRow) {
	t.Helper()
	got := contractPrefix(t, ctx, q, through)
	if !slices.Equal(want, got) {
		t.Fatalf("retained prefix changed across service restart (%d / %d)", len(want), len(got))
	}
	var size int64
	for _, row := range want {
		size += row.Size
	}
	if count, bytes := contractAccounting(t, ctx, q, through); count != len(want) || bytes != size {
		t.Fatalf("service restart prefix accounting: %d/%d", count, bytes)
	}
	t.Logf("fresh collector, alarm dispatcher, historian and SQLite handle recovered %d pending rows (%d bytes) before replay", len(want), size)
}
