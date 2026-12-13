package transport

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"mini-scada/internal/alarm"
	"net/http"
	"testing"
	"time"
)

func TestAlarmRuleConfigurationRoundTrip(t *testing.T) {
	h := newViewHarness(t)
	seedAlarmHTTP(t, h, true)
	endpoint := "/api/v1/alarms/rules"
	config := map[string]any{"pointId": alarmHTTPPointID, "comparator": "low", "threshold": 2, "deadband": 0, "durationMs": 900, "maxGapMs": 500}
	for _, method := range []string{"GET", "POST"} {
		if r := h.do(method, endpoint, config, false); r.Code != http.StatusUnauthorized {
			t.Fatalf("%s without session: %d", method, r.Code)
		}
	}
	var created alarmRuleView
	for i := 0; i < 2; i++ {
		r := h.do("POST", endpoint, config, true)
		if r.Code != 200 {
			t.Fatalf("create %d: %d %s", i, r.Code, r.Body)
		}
		var result alarmRuleView
		h.data(r, &result)
		if result.ID == "" || result.PointID != alarmHTTPPointID || result.Threshold == nil || *result.Threshold != 2 || result.DurationMS != 900 || result.MaxGapMS != 500 {
			t.Fatalf("bad rule: %+v", result)
		}
		if i != 0 && result.ID != created.ID {
			t.Fatalf("retry created different rule")
		}
		created = result
	}
	var auditID string
	if err := h.s.db.QueryRow("SELECT object_id FROM audit_logs WHERE action='alarm_rule_create' ORDER BY id DESC LIMIT 1").Scan(&auditID); err != nil || auditID != created.ID {
		t.Fatalf("creation did not record persisted ID: %q %v", auditID, err)
	}
	path := endpoint + "?limit=1&pointId=" + alarmHTTPPointID
	r := h.do("GET", path, nil, true)
	var page struct {
		Rules       []alarmRuleView
		NextAfterID string
	}
	h.data(r, &page)
	if r.Code != 200 || len(page.Rules) != 1 || page.NextAfterID != page.Rules[0].ID {
		t.Fatalf("first page: %d %s", r.Code, r.Body)
	}
	first := page.Rules[0].ID
	r = h.do("GET", path+"&afterId="+page.NextAfterID, nil, true)
	h.data(r, &page)
	if r.Code != 200 || len(page.Rules) != 1 || page.Rules[0].ID == first || page.NextAfterID != "" {
		t.Fatalf("next page: %d %s", r.Code, r.Body)
	}
	if _, err := h.s.db.Exec("UPDATE points SET archived=1 WHERE id=?", alarmHTTPPointID); err != nil {
		t.Fatal(err)
	}
	r = h.do("GET", path, nil, true)
	h.data(r, &page)
	if r.Code != 200 || !page.Rules[0].Archived {
		t.Fatalf("archived definition: %d %s", r.Code, r.Body)
	}
	if r := h.do("POST", endpoint, config, true); r.Code != 409 {
		t.Fatalf("archived rule retries: %d %s", r.Code, r.Body)
	}
}

func TestAlarmRuleConfigurationRejectsInvalidInputs(t *testing.T) {
	h := newViewHarness(t)
	seedAlarmHTTP(t, h, true)
	endpoint := "/api/v1/alarms/rules"
	for _, req := range []map[string]any{
		{"pointId": alarmHTTPPointID, "comparator": "high"},
		{"pointId": alarmHTTPPointID, "comparator": "high", "threshold": 0, "durationMs": 86400001},
		{"pointId": alarmHTTPPointID, "comparator": "high", "threshold": 0, "durationMs": 100},
		{"pointId": alarmHTTPPointID, "comparator": "high", "threshold": 0, "writeOnTrigger": true},
		{"pointId": alarmHTTPPointID, "comparator": "boolean", "target": false, "threshold": 0},
	} {
		if r := h.do("POST", endpoint, req, true); r.Code != 400 {
			t.Fatalf("wrong config accepted: %v %d", req, r.Code)
		}
	}
	if r := h.do("POST", endpoint, map[string]any{"pointId": alarmHTTPPointID, "comparator": "boolean", "target": false}, true); r.Code != 409 {
		t.Fatalf("mismatched point: %d", r.Code)
	}
	for _, q := range []string{"limit=101", "limit=1&limit=2", "pointId=x", "afterId=x", "unused=1", "limit=01"} {
		if r := h.do("GET", endpoint+"?"+q, nil, true); r.Code != 400 {
			t.Fatalf("bad query accepted: %s %d", q, r.Code)
		}
	}
}

func TestAlarmRuleSeverityPreservesLegacyIdentity(t *testing.T) {
	h := newViewHarness(t)
	seedAlarmHTTP(t, h, true)
	const endpoint = "/api/v1/alarms/rules"
	base := map[string]any{"pointId": alarmHTTPPointID, "comparator": "high", "threshold": 42, "maxGapMs": 500}
	before, err := json.Marshal(struct {
		ID, PointID   string
		Config        alarm.Config
		PointArchived bool
	}{PointID: alarmHTTPPointID, Config: alarm.Config{Comparator: alarm.High, Threshold: 42, MaxGap: 500 * time.Millisecond}})
	if err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256(before)
	legacyID := hex.EncodeToString(digest[:16])
	ids := map[string]string{}
	for _, item := range []struct {
		request  string
		expected alarm.Severity
	}{
		{"", alarm.SeverityWarning},
		{"warning", alarm.SeverityWarning},
		{"critical", alarm.SeverityCritical},
		{"info", alarm.SeverityInfo},
		{"critical", alarm.SeverityCritical},
	} {
		if item.request == "" {
			delete(base, "severity")
		} else {
			base["severity"] = item.request
		}
		r := h.do("POST", endpoint, base, true)
		if r.Code != 200 {
			t.Fatalf("severity %q: %d %s", item.request, r.Code, r.Body)
		}
		var result alarmRuleView
		h.data(r, &result)
		if result.Severity != item.expected || (item.expected == alarm.SeverityWarning) != (result.ID == legacyID) {
			t.Fatalf("severity or legacy identity changed: %+v want legacy %s", result, legacyID)
		}
		if previous, ok := ids[string(item.expected)]; ok && previous != result.ID {
			t.Fatal("retry created a second rule")
		}
		ids[string(item.expected)] = result.ID
	}
	if ids["info"] == ids["critical"] {
		t.Fatal("different levels conflated")
	}
	base["severity"] = "urgent"
	if r := h.do("POST", endpoint, base, true); r.Code != 400 {
		t.Fatalf("invalid severity: %d %s", r.Code, r.Body)
	}
}
