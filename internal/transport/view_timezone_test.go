package transport

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

// D11: a read-only view session must learn the configured IANA time zone from
// the authorized exchange/scene flow instead of calling the admin /settings API.
// The zone is presentation-only; stored and returned absolute times stay UTC.

type viewTimezonePayload struct {
	Slug     string `json:"slug"`
	Version  string `json:"version"`
	Timezone string `json:"timezone"`
}

func viewTimezoneToken(t *testing.T, h viewHarness, screenID string) string {
	t.Helper()
	issued := h.do("POST", "/api/v1/screens/"+screenID+"/tokens", map[string]any{}, true)
	if issued.Code != 200 {
		t.Fatalf("issue token: %d %s", issued.Code, issued.Body)
	}
	var token struct {
		ID    string `json:"id"`
		Token string `json:"token"`
	}
	h.data(issued, &token)
	if len(token.Token) != 64 {
		t.Fatalf("token shape: %+v", token)
	}
	return token.Token
}

func viewTimezoneExchange(t *testing.T, h viewHarness, slug, token string) (viewTimezonePayload, *http.Cookie) {
	t.Helper()
	exchange := h.do("POST", "/api/v1/runtime/"+slug+"/exchange", map[string]any{"token": token}, false)
	if exchange.Code != 200 {
		t.Fatalf("exchange: %d %s", exchange.Code, exchange.Body)
	}
	var payload viewTimezonePayload
	h.data(exchange, &payload)
	cookies := exchange.Result().Cookies()
	if len(cookies) != 1 {
		t.Fatalf("exchange cookies: %+v", cookies)
	}
	return payload, cookies[0]
}

func viewTimezonePatch(t *testing.T, h viewHarness, version int, zone string) {
	t.Helper()
	res := h.do("PATCH", "/api/v1/settings", map[string]any{"expectedVersion": version, "timezone": zone}, true)
	if res.Code != 200 {
		t.Fatalf("patch timezone %q: %d %s", zone, res.Code, res.Body)
	}
}

func viewTimezoneBindPoint(t *testing.T, h viewHarness, screenID string) string {
	t.Helper()
	if _, err := h.s.db.Exec(`INSERT INTO connections(id,name,protocol,options_json,created_ms,updated_ms) VALUES('tzc','c','simulator','{}',0,0)`); err != nil {
		t.Fatal(err)
	}
	pointID := strings.Repeat("ef", 16)
	if _, err := h.s.db.Exec(`INSERT INTO points(id,connection_id,code,name,source_key,source_json,type,created_ms,updated_ms) VALUES(?,?,?,?,?,?,?,0,0)`, pointID, "tzc", "TZ", "TZ", "tz1", "{}", "float64"); err != nil {
		t.Fatal(err)
	}
	var versionID string
	if err := h.s.db.QueryRow(`SELECT published_version_id FROM screens WHERE id=?`, screenID).Scan(&versionID); err != nil {
		t.Fatal(err)
	}
	if _, err := h.s.db.Exec(`INSERT INTO version_bindings(version_id,object_id,property,point_id) VALUES(?,?,?,?)`, versionID, "object-tz", "value", pointID); err != nil {
		t.Fatal(err)
	}
	return versionID
}

func TestViewTimezoneFromExchangeAndSceneHeader(t *testing.T) {
	h := newViewHarness(t)
	screenID, _ := h.publishTestScreen("时区画面", "timezone-screen")

	// Default configuration is Beijing time and is available without admin rights.
	token := viewTimezoneToken(t, h, screenID)
	payload, viewCookie := viewTimezoneExchange(t, h, "timezone-screen", token)
	if payload.Timezone != "Asia/Shanghai" {
		t.Fatalf("default exchange timezone: %+v", payload)
	}
	scene := h.do("GET", "/api/v1/runtime/timezone-screen/scene", nil, false, viewCookie)
	if scene.Code != 200 {
		t.Fatalf("runtime scene: %d %s", scene.Code, scene.Body)
	}
	if got := scene.Header().Get("X-System-Timezone"); got != "Asia/Shanghai" {
		t.Fatalf("scene timezone header: %q", got)
	}
	// The view cookie must never reach the admin settings API that requires it.
	if res := h.do("GET", "/api/v1/settings", nil, false, viewCookie); res.Code != 401 {
		t.Fatalf("view cookie reached /settings: %d %s", res.Code, res.Body)
	}
	if res := h.do("GET", "/api/v1/overview", nil, false, viewCookie); res.Code != 401 {
		t.Fatalf("view cookie reached /overview: %d %s", res.Code, res.Body)
	}

	// A configured Asia/Shanghai zone is delivered to the token session without
	// opening the admin API to it; a token issued before the change still works.
	viewTimezonePatch(t, h, 0, "Asia/Shanghai")
	payload, viewCookie = viewTimezoneExchange(t, h, "timezone-screen", token)
	if payload.Timezone != "Asia/Shanghai" {
		t.Fatalf("configured exchange timezone: %+v", payload)
	}
	scene = h.do("GET", "/api/v1/runtime/timezone-screen/scene", nil, false, viewCookie)
	if got := scene.Header().Get("X-System-Timezone"); got != "Asia/Shanghai" {
		t.Fatalf("configured scene timezone header: %q", got)
	}
	// Admin sessions keep working exactly as before.
	if res := h.do("GET", "/api/v1/settings", nil, true); res.Code != 200 || !strings.Contains(res.Body.String(), `"timezone":"Asia/Shanghai"`) {
		t.Fatalf("admin settings: %d %s", res.Code, res.Body)
	}
	adminScene := h.do("GET", "/api/v1/runtime/timezone-screen/scene", nil, true)
	if got := adminScene.Header().Get("X-System-Timezone"); got != "Asia/Shanghai" {
		t.Fatalf("admin scene timezone header: %q", got)
	}

	// The fixed timezone cannot be changed. Conversion is a presentation
	// concern and must not change the absolute UTC times served by the API.
	versionID := viewTimezoneBindPoint(t, h, screenID)
	if res := h.do("PATCH", "/api/v1/settings", map[string]any{"expectedVersion": 1, "timezone": "America/New_York"}, true); res.Code != 400 {
		t.Fatalf("unexpected timezone change: %d", res.Code)
	}
	payload, viewCookie = viewTimezoneExchange(t, h, "timezone-screen", token)
	if payload.Timezone != "Asia/Shanghai" {
		t.Fatalf("fixed exchange timezone: %+v", payload)
	}
	scene = h.do("GET", "/api/v1/runtime/timezone-screen/scene", nil, false, viewCookie)
	if got := scene.Header().Get("X-System-Timezone"); got != "Asia/Shanghai" {
		t.Fatalf("fixed scene timezone header: %q", got)
	}
	h.s.mu.Lock()
	h.s.values[strings.Repeat("ef", 16)] = gin.H{"pointId": strings.Repeat("ef", 16), "value": 42.5, "quality": "good", "receivedTime": "2026-12-10T00:00:00Z"}
	h.s.mu.Unlock()
	values := h.do("GET", "/api/v1/runtime/timezone-screen/values?version="+versionID, nil, false, viewCookie)
	if values.Code != 200 {
		t.Fatalf("runtime values: %d %s", values.Code, values.Body)
	}
	if !strings.Contains(values.Body.String(), `"receivedTime":"2026-12-10T00:00:00Z"`) {
		t.Fatalf("absolute time changed by configured zone: %s", values.Body)
	}
}

func TestViewTimezoneUnavailableIsExplicit(t *testing.T) {
	h := newViewHarness(t)
	screenID, _ := h.publishTestScreen("时区异常", "timezone-broken")
	if _, err := h.s.db.Exec(`INSERT INTO settings(key,value_json,version,updated_ms) VALUES('system','{"timezone":"Mars/Olympus","historyRetentionDays":365}',1,0)`); err != nil {
		t.Fatal(err)
	}
	// Authentication still succeeds; the missing zone is indicated by an absent
	// field/header rather than a silently wrong value.
	token := viewTimezoneToken(t, h, screenID)
	var raw struct {
		Data map[string]json.RawMessage `json:"data"`
	}
	exchange := h.do("POST", "/api/v1/runtime/timezone-broken/exchange", map[string]any{"token": token}, false)
	if exchange.Code != 200 {
		t.Fatalf("exchange with broken settings: %d %s", exchange.Code, exchange.Body)
	}
	if err := json.Unmarshal(exchange.Body.Bytes(), &raw); err != nil {
		t.Fatal(err)
	}
	if _, ok := raw.Data["timezone"]; ok {
		t.Fatalf("broken settings must not fake a timezone: %s", exchange.Body)
	}
	cookies := exchange.Result().Cookies()
	if len(cookies) != 1 {
		t.Fatalf("exchange cookies: %+v", cookies)
	}
	scene := h.do("GET", "/api/v1/runtime/timezone-broken/scene", nil, false, cookies[0])
	if scene.Code != 200 {
		t.Fatalf("scene with broken settings: %d %s", scene.Code, scene.Body)
	}
	if got := scene.Header().Get("X-System-Timezone"); got != "" {
		t.Fatalf("broken settings must not fake a header: %q", got)
	}
}

func TestViewTimezoneRevokedTokenCannotExchange(t *testing.T) {
	h := newViewHarness(t)
	screenID, _ := h.publishTestScreen("撤销时区", "timezone-revoke")
	viewTimezonePatch(t, h, 0, "Asia/Shanghai")
	issued := h.do("POST", "/api/v1/screens/"+screenID+"/tokens", map[string]any{}, true)
	var token struct {
		ID    string `json:"id"`
		Token string `json:"token"`
	}
	h.data(issued, &token)
	payload, viewCookie := viewTimezoneExchange(t, h, "timezone-revoke", token.Token)
	if payload.Timezone != "Asia/Shanghai" {
		t.Fatalf("exchange timezone: %+v", payload)
	}
	if res := h.do("DELETE", "/api/v1/screens/"+screenID+"/tokens/"+token.ID, nil, true); res.Code != 200 {
		t.Fatalf("revoke: %d %s", res.Code, res.Body)
	}
	if res := h.do("POST", "/api/v1/runtime/timezone-revoke/exchange", map[string]any{"token": token.Token}, false); res.Code != 401 {
		t.Fatalf("revoked token exchanged: %d %s", res.Code, res.Body)
	}
	if res := h.do("GET", "/api/v1/runtime/timezone-revoke/scene", nil, false, viewCookie); res.Code != 401 {
		t.Fatalf("revoked view session read scene: %d %s", res.Code, res.Body)
	}
}

var _ = httptest.NewRecorder
