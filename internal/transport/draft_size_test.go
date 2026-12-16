package transport

import (
	"fmt"
	"mini-scada/internal/scada"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// Exercise the complete JSON envelope, not the raw scene. Keep the object
// count constant: only legal whitespace inside the scene changes.
func TestDraftHTTPBodySizeBoundary(t *testing.T) {
	h := newViewHarness(t)
	id, _ := h.publishTestScreen("边界检查", "draft-byte-limit")
	type pointers struct {
		version, rows    int
		draft, published string
	}
	read := func() pointers {
		t.Helper()
		var p pointers
		err := h.s.db.QueryRow(`SELECT version,draft_version_id,published_version_id,
            (SELECT COUNT(*) FROM screen_versions WHERE screen_id=screens.id)
            FROM screens WHERE id=?`, id).Scan(&p.version, &p.draft, &p.published, &p.rows)
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	for _, delta := range []int{-1, 0, 1} {
		before := read()
		n := scada.MaxDraftRequestBytes + delta
		prefix := fmt.Sprintf(`{"expectedVersion":%d,"scene":%s`, before.version, viewTestScene)
		suffix := "}"
		body := prefix + strings.Repeat(" ", n-len(prefix)-len(suffix)) + suffix
		req := httptest.NewRequest(http.MethodPut, h.base+"/api/v1/screens/"+id+"/draft", strings.NewReader(body))
		if req.ContentLength != int64(n) {
			t.Fatal(req.ContentLength)
		}
		if delta > 0 {
			req.ContentLength = -1
		}
		req.Header.Set("Origin", h.base)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-CSRF-Token", "csrf")
		req.AddCookie(&http.Cookie{Name: "session", Value: "token"})
		out := httptest.NewRecorder()
		h.router.ServeHTTP(out, req)
		after := read()
		t.Logf("HTTP bytes=%d status=%d version=%d->%d", n, out.Code, before.version, after.version)
		if delta > 0 {
			if out.Code != http.StatusRequestEntityTooLarge || !strings.Contains(out.Body.String(), "PAYLOAD_TOO_LARGE") || after != before {
				t.Fatalf("oversize: %d %s %+v -> %+v", out.Code, out.Body, before, after)
			}
			continue
		}
		if out.Code != 200 || after.version != before.version+1 || after.rows != before.rows+1 || after.draft == before.draft || after.published != before.published {
			t.Fatalf("write %d: %d %s %+v -> %+v", n, out.Code, out.Body, before, after)
		}
	}
}
