package transport

import (
	"strings"
	"testing"

	"mini-scada/internal/scada"
)

func TestViewSessionNavigationStaysScoped(t *testing.T) {
	h := newViewHarness(t)
	service := scada.Service{DB: h.s.db, AssetRoot: t.TempDir()}
	target, err := service.Create("跳转目标", "scope-target", "editable")
	if err != nil {
		t.Fatal(err)
	}
	minimal := []byte(`{"schemaVersion":1,"canvas":{"width":100,"height":100},"mode":"editable","layers":[{"id":"main"}],"assets":[],"objects":[]}`)
	if _, err = service.SaveDraft(target.ID, 1, minimal); err != nil {
		t.Fatal(err)
	}
	if err = service.Publish(target.ID, 2); err != nil {
		t.Fatal(err)
	}
	source, err := service.Create("跳转来源", "scope-source", "editable")
	if err != nil {
		t.Fatal(err)
	}
	scene := []byte(`{"schemaVersion":1,"canvas":{"width":100,"height":100},"mode":"editable","layers":[{"id":"main"}],"assets":[],"objects":[{"id":"nav","type":"rect","layerId":"main","transform":[1,0,0,1,0,0],"geometry":{"width":10,"height":10},"style":{},"bindings":[],"actions":[{"type":"navigate","trigger":"click","targetScreenId":"` + target.ID + `"}]}]}`)
	if _, err = service.SaveDraft(source.ID, 1, scene); err != nil {
		t.Fatal(err)
	}
	if err = service.Publish(source.ID, 2); err != nil {
		t.Fatal(err)
	}
	var sourceVersion string
	if err = h.s.db.QueryRow(`SELECT published_version_id FROM screens WHERE id=?`, source.ID).Scan(&sourceVersion); err != nil {
		t.Fatal(err)
	}
	issued := h.do("POST", "/api/v1/screens/"+source.ID+"/tokens", map[string]any{}, true)
	var token struct {
		ID    string `json:"id"`
		Token string `json:"token"`
	}
	h.data(issued, &token)
	exchange := h.do("POST", "/api/v1/runtime/scope-source/exchange", map[string]any{"token": token.Token}, false)
	if exchange.Code != 200 {
		t.Fatalf("exchange: %d %s", exchange.Code, exchange.Body)
	}
	viewCookie := exchange.Result().Cookies()[0]
	navPath := "/api/v1/runtime/scope-source/navigation?version=" + sourceVersion + "&objectId=nav"
	nav := h.do("GET", navPath, nil, false, viewCookie)
	if nav.Code != 200 || !strings.Contains(nav.Body.String(), "scope-target") {
		t.Fatalf("scoped navigation: %d %s", nav.Code, nav.Body)
	}
	// The scoped cookie only authorizes the source screen; the resolved target
	// slug must not grant any runtime data access.
	for _, path := range []string{
		"/api/v1/runtime/scope-target/scene",
		"/api/v1/runtime/scope-target/values?version=" + sourceVersion,
		"/api/v1/runtime/scope-target/navigation?version=" + sourceVersion + "&objectId=nav",
	} {
		if res := h.do("GET", path, nil, false, viewCookie); res.Code != 401 {
			t.Fatalf("scoped cookie reached %s: %d %s", path, res.Code, res.Body)
		}
	}
	// A token for another screen cannot be exchanged through the source slug.
	targetTokenRes := h.do("POST", "/api/v1/screens/"+target.ID+"/tokens", map[string]any{}, true)
	var targetToken struct {
		Token string `json:"token"`
	}
	h.data(targetTokenRes, &targetToken)
	if res := h.do("POST", "/api/v1/runtime/scope-source/exchange", map[string]any{"token": targetToken.Token}, false); res.Code != 401 {
		t.Fatalf("cross-screen token exchange: %d %s", res.Code, res.Body)
	}
	// Revocation also closes navigation.
	if res := h.do("DELETE", "/api/v1/screens/"+source.ID+"/tokens/"+token.ID, nil, true); res.Code != 200 {
		t.Fatalf("revoke: %d %s", res.Code, res.Body)
	}
	if res := h.do("GET", navPath, nil, false, viewCookie); res.Code != 401 {
		t.Fatalf("navigation after revoke: %d %s", res.Code, res.Body)
	}
}
