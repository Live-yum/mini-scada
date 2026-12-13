package transport

import (
	"testing"

	"mini-scada/internal/alarm"
)

func TestActiveAlarmOverviewRequiresAdminAndValidFilters(t *testing.T) {
	h := newViewHarness(t)
	seedAlarmHTTP(t, h, true)
	path := "/api/v1/alarms/active"
	if r := h.do("GET", path, nil, false); r.Code != 401 {
		t.Fatalf("unauthorized: %d", r.Code)
	}
	r := h.do("GET", path+"?limit=2&severity=warning&ack=pending", nil, true)
	if r.Code != 200 || r.Header().Get("Cache-Control") != "private, no-store" {
		t.Fatalf("active list: %d %s", r.Code, r.Body)
	}
	var p alarm.ActivePage
	h.data(r, &p)
	if len(p.Items) != 1 || p.Items[0].RuleID != alarmHTTPRuleID || p.Items[0].Acknowledged {
		t.Fatalf("active state: %+v", p)
	}
	for _, arg := range []string{"?severity=normal", "?cursor=unknown", "?ack=0", "?limit=200", "?limit=3&limit=5", "?pointId=anything"} {
		if r := h.do("GET", path+arg, nil, true); r.Code != 400 {
			t.Fatalf("invalid query code: %q %d", arg, r.Code)
		}
	}
}
