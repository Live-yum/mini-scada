package transport

import (
	"strings"
	"testing"
)

func TestViewScopeVersionAndAssetLimits(t *testing.T) {
	h := newViewHarness(t)
	screenID, _ := h.publishTestScreen("限权画面", "scope-limits")
	var publishedVersion string
	if err := h.s.db.QueryRow(`SELECT published_version_id FROM screens WHERE id=?`, screenID).Scan(&publishedVersion); err != nil || len(publishedVersion) != 32 {
		t.Fatalf("published version: %q %v", publishedVersion, err)
	}
	// A stale version is refused for both administrators and scoped sessions.
	stale := strings.Repeat("0", 32)
	if res := h.do("GET", "/api/v1/runtime/scope-limits/values?version="+stale, nil, true); res.Code != 409 {
		t.Fatalf("stale version admin: %d %s", res.Code, res.Body)
	}
	issued := h.do("POST", "/api/v1/screens/"+screenID+"/tokens", map[string]any{}, true)
	var token struct {
		ID    string `json:"id"`
		Token string `json:"token"`
	}
	h.data(issued, &token)
	exchange := h.do("POST", "/api/v1/runtime/scope-limits/exchange", map[string]any{"token": token.Token}, false)
	if exchange.Code != 200 {
		t.Fatalf("exchange: %d %s", exchange.Code, exchange.Body)
	}
	viewCookie := exchange.Result().Cookies()[0]
	if res := h.do("GET", "/api/v1/runtime/scope-limits/values?version="+publishedVersion, nil, false, viewCookie); res.Code != 200 {
		t.Fatalf("current version: %d %s", res.Code, res.Body)
	}
	if res := h.do("GET", "/api/v1/runtime/scope-limits/values?version="+stale, nil, false, viewCookie); res.Code != 409 {
		t.Fatalf("stale version view: %d %s", res.Code, res.Body)
	}
	// The scoped cookie cannot reach any admin API, including token management.
	for _, path := range []string{"/api/v1/screens", "/api/v1/screens/" + screenID + "/versions", "/api/v1/screens/" + screenID + "/tokens", "/api/v1/connections"} {
		if res := h.do("GET", path, nil, false, viewCookie); res.Code != 401 {
			t.Fatalf("admin API %s with view cookie: %d %s", path, res.Code, res.Body)
		}
	}
	// Unknown or malformed asset hashes never resolve to another version's bytes.
	unknownHash := strings.Repeat("ab", 32)
	if res := h.do("GET", "/api/v1/runtime/scope-limits/assets/"+unknownHash, nil, false, viewCookie); res.Code == 200 {
		t.Fatalf("unknown asset served: %s", res.Body)
	}
	if res := h.do("GET", "/api/v1/runtime/scope-limits/assets/not-a-hash", nil, false, viewCookie); res.Code == 200 {
		t.Fatalf("malformed asset served: %s", res.Body)
	}
	// The scoped session ends when the token is revoked, including version checks.
	if res := h.do("DELETE", "/api/v1/screens/"+screenID+"/tokens/"+token.ID, nil, true); res.Code != 200 {
		t.Fatalf("revoke: %d %s", res.Code, res.Body)
	}
	if res := h.do("GET", "/api/v1/runtime/scope-limits/values?version="+publishedVersion, nil, false, viewCookie); res.Code != 401 {
		t.Fatalf("values after revoke: %d %s", res.Code, res.Body)
	}
}
