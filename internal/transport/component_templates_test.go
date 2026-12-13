package transport

import (
	"encoding/json"
	"net/http"
	"testing"

	"mini-scada/internal/templates"
	"mini-scada/migrations"
)

func TestComponentTemplatesAdminOnlyAndAudited(t *testing.T) {
	h := newViewHarness(t)
	// Runtime test initialises a V1 DB directly. Apply only the isolated
	// template migration; its data has no dependencies on alarm state.
	if _, err := h.s.db.Exec(migrations.ComponentTemplates); err != nil {
		t.Fatal(err)
	}
	base := "/api/v1/component-templates"
	raw := `{"schemaVersion":1,"objects":[{"type":"rect","transform":[1,0,0,1,0,0],"geometry":{"width":12,"height":7},"style":{"fill":"#098afa"}}]}`
	request := map[string]any{"name": "跨画面模板", "document": json.RawMessage(raw)}
	if r := h.do("GET", base, nil, false); r.Code != 401 {
		t.Fatalf("unauthenticated GET: %d", r.Code)
	}
	if r := h.do("POST", base, request, false, &http.Cookie{Name: "session", Value: "token"}); r.Code != 403 {
		t.Fatalf("POST without CSRF: %d", r.Code)
	}
	out := h.do("POST", base, request, true)
	if out.Code != 200 {
		t.Fatalf("create: %d %s", out.Code, out.Body)
	}
	var item templates.Detail
	h.data(out, &item)
	if item.Version != "1" || item.Name != "跨画面模板" || item.ID == "" || item.ObjectCount != 1 {
		t.Fatalf("unexpected item: %+v", item)
	}
	path := base + "/" + item.ID
	if r := h.do("GET", path, nil, false); r.Code != 401 {
		t.Fatalf("unauthenticated detail: %d", r.Code)
	}
	r := h.do("GET", path, nil, true)
	if r.Code != 200 || r.Header().Get("Cache-Control") != "private, no-store" {
		t.Fatalf("detail: %d %v", r.Code, r.Header())
	}
	var got templates.Detail
	h.data(r, &got)
	if string(got.Document) != string(item.Document) {
		t.Fatal("document changed after readback")
	}
	if r = h.do("PUT", path+"/archived", map[string]any{"archived": true, "expectedVersion": "1"}, true); r.Code != 200 {
		t.Fatalf("archive: %d %s", r.Code, r.Body)
	}
	if r = h.do("PUT", path+"/archived", map[string]any{"archived": false, "expectedVersion": "1"}, true); r.Code != 409 {
		t.Fatalf("stale restore: %d", r.Code)
	}
	if r = h.do("GET", base+"?limit=100&archived=true", nil, true); r.Code != 200 {
		t.Fatalf("list: %d", r.Code)
	}
	var page templates.Page
	h.data(r, &page)
	if len(page.Items) != 1 || !page.Items[0].Archived {
		t.Fatalf("archive not listed: %+v", page)
	}
	var n int
	if err := h.s.db.QueryRow(`SELECT count(*) FROM audit_logs WHERE object_id=? AND outcome='success' AND action IN ('component_template_create','component_template_archive')`, item.ID).Scan(&n); err != nil || n != 2 {
		t.Fatalf("audit records: n=%d err=%v", n, err)
	}
	for _, q := range []string{"?limit=0", "?afterId=x", "?archived=true&archived=false", "?screenId=any"} {
		if r = h.do("GET", base+q, nil, true); r.Code != 400 {
			t.Fatalf("invalid query %q: %d", q, r.Code)
		}
	}
}
