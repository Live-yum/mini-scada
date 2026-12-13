package transport

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"mini-scada/internal/alarm"
	"mini-scada/internal/scada"
)

func TestRuntimeObjectAlarmsScopedToPublishedObjectAndCurrentActivation(t *testing.T) {
	h := newViewHarness(t)
	seedAlarmHTTP(t, h, true)
	service := scada.Service{DB: h.s.db, AssetRoot: t.TempDir()}
	screen, err := service.Create("报警范围", "alarms-scope", "editable")
	if err != nil {
		t.Fatal(err)
	}
	object := func(id, bindings, actions string) string {
		return fmt.Sprintf(`{"id":%q,"type":"text","layerId":"main","transform":[1,0,0,1,0,0],"geometry":{"text":"读数"},"style":{},"bindings":%s,"actions":%s}`, id, bindings, actions)
	}
	raw := fmt.Sprintf(`{"schemaVersion":1,"canvas":{"width":100,"height":100},"mode":"editable","layers":[{"id":"main"}],"objects":[%s,%s,%s],"assets":[]}`,
		object("bound", `[{"property":"text","op":"formatNumber","pointIds":["`+alarmHTTPPointID+`"],"params":{"decimals":1}}]`, `[]`),
		object("action-only", `[]`, `[{"type":"popup","pointId":"`+alarmHTTPPointID+`"}]`),
		object("unbound", `[]`, `[]`))
	version, err := service.SaveDraft(screen.ID, 1, []byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	if err := service.Publish(screen.ID, 2); err != nil {
		t.Fatal(err)
	}
	prefix := "/api/v1/runtime/alarms-scope/alarms?version=" + version + "&objectId="
	if res := h.do("GET", prefix+"bound", nil, false); res.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous alarms: %d %s", res.Code, res.Body)
	}
	issued := h.do("POST", "/api/v1/screens/"+screen.ID+"/tokens", map[string]any{"expiresInHours": 2}, true)
	var token struct{ Token string }
	h.data(issued, &token)
	exchange := h.do("POST", "/api/v1/runtime/alarms-scope/exchange", map[string]any{"token": token.Token}, false)
	if exchange.Code != 200 || len(exchange.Result().Cookies()) != 1 {
		t.Fatalf("exchange: %d %s", exchange.Code, exchange.Body)
	}
	c := exchange.Result().Cookies()[0]
	get := func(object string) runtimeObjectAlarms {
		t.Helper()
		res := h.do("GET", prefix+object, nil, false, c)
		if res.Code != 200 || res.Header().Get("Cache-Control") != "private, no-store" ||
			strings.Contains(res.Body.String(), "admin:") || strings.Contains(res.Body.String(), alarmHTTPPointID) {
			t.Fatalf("view data: %d %s", res.Code, res.Body)
		}
		var result runtimeObjectAlarms
		h.data(res, &result)
		return result
	}
	store := alarm.Store{DB: h.s.db}
	ctx := context.Background()
	if _, _, err := store.Acknowledge(ctx, alarmHTTPRuleID, 1, "operator:old"); err != nil {
		t.Fatal(err)
	}
	if out := get("bound"); len(out.Items) != 1 || out.Items[0].Acknowledged || out.Items[0].RuleID != alarmHTTPRuleID || out.Items[0].Severity != alarm.SeverityWarning {
		t.Fatalf("old acknowledgement leaked onto current event: %+v", out)
	}
	if out := get("action-only"); out.Items == nil || len(out.Items) != 0 {
		t.Fatalf("action-only object exposed alarm: %+v", out)
	}
	if out := get("unbound"); out.Items == nil || len(out.Items) != 0 {
		t.Fatalf("unbound object exposed alarm: %+v", out)
	}
	if res := h.do("GET", strings.Replace(prefix, "alarms-scope", "another-screen", 1)+"bound", nil, false, c); res.Code != 401 {
		t.Fatalf("scope not enforced: %d %s", res.Code, res.Body)
	}
	for _, bad := range []string{prefix + "bound&pointId=" + alarmHTTPPointID, prefix + "bound&skip=bad;option=x", prefix + "bound&objectId=bound"} {
		if res := h.do("GET", bad, nil, false, c); res.Code != 400 {
			t.Fatalf("accepted malformed query: %d %s", res.Code, res.Body)
		}
	}
	if _, _, err := store.Acknowledge(ctx, alarmHTTPRuleID, 3, "operator:current"); err != nil {
		t.Fatal(err)
	}
	if out := get("bound"); len(out.Items) != 1 || !out.Items[0].Acknowledged {
		t.Fatalf("ack must not recover: %+v", out)
	}
	number := 1.0
	recovered := alarm.Sample{At: time.Date(2026, 1, 1, 0, 0, 5, 0, time.UTC), Quality: "good", Number: &number}
	if _, changed, err := store.Observe(ctx, alarmHTTPRuleID, recovered); err != nil || !changed {
		t.Fatalf("recover fixture: %t %v", changed, err)
	}
	if out := get("bound"); len(out.Items) != 0 {
		t.Fatalf("recovered alarm still active: %+v", out)
	}
	if res := h.do("GET", strings.Replace(prefix, version, strings.Repeat("f", 32), 1)+"bound", nil, true); res.Code != 409 {
		t.Fatalf("stale version looked like empty: %d %s", res.Code, res.Body)
	}
}
