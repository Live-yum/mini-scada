package transport

import (
	"net/http"
	"testing"
)

func TestAlarmRuleEnableEndpointUsesCASAndPreservesActiveHistory(t *testing.T) {
	h := newViewHarness(t)
	seedAlarmHTTP(t, h, true)
	const activePath = alarmHTTPRulePath + "/enabled"
	input := map[string]any{"enabled": false, "expectedVersion": "1"}
	if res := h.do("PUT", activePath, input, false); res.Code != 401 {
		t.Fatalf("unauthenticated mutation: %d", res.Code)
	}
	if res := h.do("PUT", activePath, input, false, &http.Cookie{Name: "session", Value: "token"}); res.Code != 403 {
		t.Fatalf("mutation without CSRF: %d", res.Code)
	}
	active := h.do("PUT", activePath, input, true)
	if active.Code != 409 {
		t.Fatalf("disabled active alarm: %d %s", active.Code, active.Body)
	}
	body := map[string]any{"pointId": alarmHTTPPointID, "comparator": "high", "threshold": 100}
	created := h.do("POST", "/api/v1/alarms/rules", body, true)
	if created.Code != 200 {
		t.Fatalf("register idle rule: %d %s", created.Code, created.Body)
	}
	var rule alarmRuleView
	h.data(created, &rule)
	if !rule.Enabled || rule.Version != "1" {
		t.Fatalf("bad status: %+v", rule)
	}
	path := "/api/v1/alarms/rules/" + rule.ID + "/enabled"
	if res := h.do("PUT", path, input, true); res.Code != 200 {
		t.Fatalf("disable: %d %s", res.Code, res.Body)
	}
	if res := h.do("PUT", path, map[string]any{"enabled": true, "expectedVersion": "1"}, true); res.Code != 409 {
		t.Fatalf("stale enable: %d", res.Code)
	}
	retry := h.do("POST", "/api/v1/alarms/rules", body, true)
	if retry.Code != 200 {
		t.Fatalf("create retry: %d %s", retry.Code, retry.Body)
	}
	h.data(retry, &rule)
	if rule.Enabled || rule.Version != "2" {
		t.Fatalf("create retry changed configuration: %+v", rule)
	}
	if res := h.do("PUT", path, map[string]any{"enabled": true, "expectedVersion": "2"}, true); res.Code != 200 {
		t.Fatalf("enable: %d %s", res.Code, res.Body)
	}
	var count int
	if err := h.s.db.QueryRow(`SELECT count(*) FROM audit_logs WHERE action='alarm_rule_set_enabled' AND object_id=? AND outcome='success'`, rule.ID).Scan(&count); err != nil || count != 2 {
		t.Fatalf("successful configuration writes not audited: n=%d err=%v", count, err)
	}
}
