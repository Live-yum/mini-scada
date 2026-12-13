package transport

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"mini-scada/internal/alarm"
	"mini-scada/migrations"
)

const alarmHTTPRuleID = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
const alarmHTTPPointID = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
const alarmHTTPRulePath = "/api/v1/alarms/rules/" + alarmHTTPRuleID

func seedAlarmHTTP(t *testing.T, h viewHarness, admin bool) {
	t.Helper()
	if _, err := h.s.db.Exec(migrations.AlarmStore + "\n" + migrations.AlarmEffectiveTime + "\n" + migrations.AlarmSignal + "\n" + migrations.AlarmMQTTLink + "\n" + migrations.AlarmSeverity + "\n" + migrations.AlarmEndpointLink + "\n" + migrations.AlarmRuleConfiguration); err != nil {
		t.Fatal(err)
	}
	if admin {
		if _, err := h.s.db.Exec(`INSERT INTO admin(id,username,password_hash,updated_ms) VALUES(1,'operator','fixture',0)`); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := h.s.db.Exec(`INSERT INTO connections(id,name,protocol,options_json,created_ms,updated_ms) VALUES('alarm-sim','Alarm','simulator','{}',0,0);
		INSERT INTO points(id,connection_id,code,name,source_key,source_json,type,created_ms,updated_ms)
		VALUES(?,'alarm-sim','alarm-pv','PV','alarm-key','{}','float64',0,0)`, alarmHTTPPointID); err != nil {
		t.Fatal(err)
	}
	store := alarm.Store{DB: h.s.db}
	ctx := context.Background()
	if err := store.CreateRule(ctx, alarmHTTPRuleID, alarmHTTPPointID, alarm.Config{Comparator: alarm.High, Threshold: 10}); err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	for i, value := range []float64{12, 7, 15} {
		if _, changed, err := store.Observe(ctx, alarmHTTPRuleID, alarm.Sample{At: at.Add(time.Duration(i) * time.Second), Quality: "good", Number: &value}); err != nil || !changed {
			t.Fatalf("seed alarm event %d: %t %v", i, changed, err)
		}
	}
}

func TestAlarmAdminRoutesRequireSessionAndCSRF(t *testing.T) {
	h := newViewHarness(t)
	seedAlarmHTTP(t, h, true)
	ackPath := alarmHTTPRulePath + "/activations/1/ack"
	if res := h.do(http.MethodGet, alarmHTTPRulePath+"/events", nil, false); res.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated list: %d %s", res.Code, res.Body)
	}
	if res := h.do(http.MethodPost, ackPath, nil, false); res.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated ack: %d %s", res.Code, res.Body)
	}
	for _, tc := range []struct{ origin, csrf string }{
		{h.base, ""}, {"https://invalid-origin.example", "csrf"},
	} {
		req := httptest.NewRequest(http.MethodPost, h.base+ackPath, nil)
		req.Header.Set("Origin", tc.origin)
		req.Header.Set("X-CSRF-Token", tc.csrf)
		req.AddCookie(&http.Cookie{Name: "session", Value: "token"})
		rec := httptest.NewRecorder()
		h.router.ServeHTTP(rec, req)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("CSRF/origin gate: %d %s", rec.Code, rec.Body)
		}
	}
	id, _ := h.publishTestScreen("报警权限", "alarm-view")
	issued := h.do("POST", "/api/v1/screens/"+id+"/tokens", map[string]any{"expiresInHours": 2}, true)
	if issued.Code != 200 {
		t.Fatalf("issue scoped token: %d %s", issued.Code, issued.Body)
	}
	var token struct{ Token string }
	h.data(issued, &token)
	exchange := h.do("POST", "/api/v1/runtime/alarm-view/exchange", map[string]any{"token": token.Token}, false)
	cookies := exchange.Result().Cookies()
	if exchange.Code != 200 || len(cookies) != 1 || cookies[0].Name != "view" {
		t.Fatalf("exchange scoped token: %d %s", exchange.Code, exchange.Body)
	}
	if res := h.do(http.MethodGet, alarmHTTPRulePath+"/events", nil, false, cookies[0]); res.Code != http.StatusUnauthorized {
		t.Fatalf("runtime session reached alarm list: %d %s", res.Code, res.Body)
	}
	if res := h.do(http.MethodPost, ackPath, nil, false, cookies[0]); res.Code != http.StatusUnauthorized {
		t.Fatalf("runtime session reached alarm ack: %d %s", res.Code, res.Body)
	}
}

func TestAlarmAdminListFiltersAndPagesWithoutRenewingSequences(t *testing.T) {
	h := newViewHarness(t)
	seedAlarmHTTP(t, h, true)
	type page struct {
		Items             []alarmEventJSON
		NextAfterSequence string
	}
	list := func(query string) page {
		t.Helper()
		res := h.do("GET", alarmHTTPRulePath+"/events"+query, nil, true)
		if res.Code != 200 || res.Header().Get("Cache-Control") != "private, no-store" {
			t.Fatalf("event list: %d %s", res.Code, res.Body)
		}
		var out page
		h.data(res, &out)
		return out
	}
	first := list("?kind=activated&limit=1")
	if len(first.Items) != 1 || first.Items[0].Sequence != "1" || first.NextAfterSequence != "1" {
		t.Fatalf("first filtered page: %+v", first)
	}
	second := list("?kind=activated&limit=1&afterSequence=" + first.NextAfterSequence)
	if len(second.Items) != 1 || second.Items[0].Sequence != "3" || second.NextAfterSequence != "" {
		t.Fatalf("second filtered page: %+v", second)
	}
	recovered := list("?kind=recovered")
	if len(recovered.Items) != 1 || recovered.Items[0].Sequence != "2" || recovered.Items[0].ActivationSequence != "1" {
		t.Fatalf("recovery filter: %+v", recovered)
	}
	if hi := list("?afterSequence=9007199254740993"); len(hi.Items) != 0 || hi.Items == nil {
		t.Fatalf("large cursor: %+v", hi)
	}
	for _, query := range []string{"?limit=101", "?limit=0", "?limit=1&limit=2", "?afterSequence=-1", "?afterSequence=9223372036854775808", "?kind=unknown"} {
		if res := h.do("GET", alarmHTTPRulePath+"/events"+query, nil, true); res.Code != http.StatusBadRequest {
			t.Fatalf("invalid query %s: %d %s", query, res.Code, res.Body)
		}
	}
}

func TestAlarmAdminAcknowledgementPreservesOriginalIdentityAndCondition(t *testing.T) {
	h := newViewHarness(t)
	seedAlarmHTTP(t, h, false)
	path := alarmHTTPRulePath + "/activations/1/ack"
	if res := h.do("POST", path, nil, true); res.Code != http.StatusUnauthorized {
		t.Fatalf("session without actual admin wrote ack: %d %s", res.Code, res.Body)
	}
	if _, err := h.s.db.Exec(`INSERT INTO admin(id,username,password_hash,updated_ms) VALUES(1,'operator','fixture',0)`); err != nil {
		t.Fatal(err)
	}
	if res := h.do("POST", path, map[string]string{"actor": "fake"}, true); res.Code != http.StatusBadRequest {
		t.Fatalf("client-supplied actor accepted: %d %s", res.Code, res.Body)
	}
	for _, seq := range []string{"2", "99"} {
		if res := h.do("POST", alarmHTTPRulePath+"/activations/"+seq+"/ack", nil, true); res.Code != http.StatusNotFound {
			t.Fatalf("invalid activation %s: %d %s", seq, res.Code, res.Body)
		}
	}
	if res := h.do("POST", alarmHTTPRulePath+"/activations/0/ack", nil, true); res.Code != http.StatusBadRequest {
		t.Fatalf("invalid sequence: %d %s", res.Code, res.Body)
	}
	type ackResult struct {
		Event   alarmEventJSON
		Created bool
	}
	ack := func() ackResult {
		t.Helper()
		res := h.do("POST", path, nil, true)
		if res.Code != 200 || strings.Contains(res.Body.String(), "fixture") {
			t.Fatalf("ack: %d %s", res.Code, res.Body)
		}
		var out ackResult
		h.data(res, &out)
		return out
	}
	first := ack()
	if !first.Created || first.Event.Kind != alarm.EventAcknowledged || first.Event.Sequence != "4" ||
		first.Event.ActivationSequence != "1" || first.Event.Actor != "admin:1" {
		t.Fatalf("wrong ack payload: %+v", first)
	}
	second := ack()
	if second.Created || second.Event != first.Event {
		t.Fatalf("duplicate ack altered original: %+v %+v", first, second)
	}
	var phase string
	var active, last int64
	if err := h.s.db.QueryRow(`SELECT phase,active_sequence,last_observed_ns FROM alarm_rules WHERE id=?`, alarmHTTPRuleID).Scan(&phase, &active, &last); err != nil ||
		phase != "active" || active != 3 || last != time.Date(2026, 1, 1, 0, 0, 2, 0, time.UTC).UnixNano() {
		t.Fatalf("ack affected current condition: %s %d %d %v", phase, active, last, err)
	}
	var count int
	if err := h.s.db.QueryRow(`SELECT count(*) FROM alarm_events WHERE rule_id=? AND kind='acknowledged'`, alarmHTTPRuleID).Scan(&count); err != nil || count != 1 {
		t.Fatalf("duplicate ledger writes: %d %v", count, err)
	}
	if err := h.s.db.QueryRow(`SELECT count(*) FROM audit_logs
		WHERE action='alarm_acknowledge' AND object_type='alarm_rule' AND object_id=? AND outcome='success'`, alarmHTTPRuleID).Scan(&count); err != nil || count != 2 {
		t.Fatalf("ack attempts were not audited independently of the deduplicated ledger: %d %v", count, err)
	}
}
