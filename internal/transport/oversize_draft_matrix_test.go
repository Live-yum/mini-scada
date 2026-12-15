package transport

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"mini-scada/internal/scada"
)

// TestOversizeDraftMatrix uses the real router and SQLite store, but no
// external service. Keep the structural and body-size failures independent.
func TestOversizeDraftMatrix(t *testing.T) {
	if os.Getenv("MINISCADA_OVERSIZE_MATRIX") != "1" {
		t.Skip("opt-in isolated draft matrix")
	}
	for _, tc := range []struct {
		name                    string
		fixed, dynamic, complex int
		status                  int
		digest                  string
	}{
		{"M", 10000, 1000, 200, 200, "d782e3760b48b7947965956eb70f2f7e0217038aee1b3d252c8d6154626679b2"},
		{"L", 50000, 5000, 500, 200, "ca6d4b23c4763f27b5eecbf3613fc5b73d6a46a2830be90035e6dd12a195e252"},
		{"XL", 100000, 10000, 1000, 413, "237b02f0cf5da23b7854c6b41a2749bc166a78cb9822f89731eb6286120ef150"},
		{"total50k", 44500, 5000, 500, 200, "7ea741b00a9a0c929216d6bd7a813f02061ce2a9302d37f22f9540a9e583b7b5"},
		{"total100k", 89000, 10000, 1000, 413, "413b222ea862c6c58cd7342d8b7cc2bac78f9786d53e8c3fee631262f020b948"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newViewHarness(t)
			id, _ := h.publishTestScreen("容量隔离", "capacity-private")
			service := scada.Service{DB: h.s.db, AssetRoot: t.TempDir()}
			seedDraftBindings(t, h, tc.dynamic)
			const path = "/api/v1/runtime/capacity-private"
			admin := "/api/v1/screens/" + id
			var token struct{ Token string }
			h.data(h.do("POST", admin+"/tokens", map[string]any{}, true), &token)
			ex := h.do("POST", path+"/exchange", map[string]any{"token": token.Token}, false)
			if ex.Code != 200 || len(ex.Result().Cookies()) == 0 {
				t.Fatalf("exchange %d", ex.Code)
			}
			cookie := ex.Result().Cookies()[0]
			type snapshot struct {
				version, rows    int
				draft, published string
			}
			read := func() snapshot {
				t.Helper()
				var s snapshot
				if err := h.s.db.QueryRow(`SELECT version,draft_version_id,published_version_id,(SELECT COUNT(*) FROM screen_versions WHERE screen_id=screens.id) FROM screens WHERE id=?`, id).Scan(&s.version, &s.draft, &s.published, &s.rows); err != nil {
					t.Fatal(err)
				}
				return s
			}
			original := read()
			requireScope := func(want snapshot) {
				t.Helper()
				if got := read(); got != want || got.published != original.published {
					t.Fatal("unexpected draft or publication change")
				}
				if r := h.do("GET", path+"/values?version="+original.published, nil, false, cookie); r.Code != 200 {
					t.Fatalf("old view lost: HTTP %d", r.Code)
				}
				if r := h.do("GET", admin+"/versions", nil, false, cookie); r.Code != 401 {
					t.Fatalf("view crossed admin boundary: HTTP %d", r.Code)
				}
			}
			requireScope(original)
			raw := syntheticOversizeDraft(tc.fixed, tc.dynamic, tc.complex)
			total := tc.fixed + tc.dynamic + tc.complex
			if fmt.Sprintf("%x", sha256.Sum256(raw)) != tc.digest {
				t.Fatal("fixture content changed")
			}
			if (total > scada.MaxSceneObjects) != (tc.name == "XL") {
				t.Fatal("structural boundary changed")
			}
			if len(raw) >= 16<<20 {
				t.Fatalf("16 MiB would mask the object gate: %d", len(raw))
			}
			var body bytes.Buffer
			fmt.Fprintf(&body, `{"expectedVersion":%d,"scene":`, original.version)
			body.Write(raw)
			body.WriteByte('}')
			n := body.Len()
			req := httptest.NewRequest(http.MethodPut, h.base+admin+"/draft", &body)
			req.Header.Set("Origin", h.base)
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("X-CSRF-Token", "csrf")
			req.AddCookie(&http.Cookie{Name: "session", Value: "token"})
			out := httptest.NewRecorder()
			before := time.Now()
			h.router.ServeHTTP(out, req)
			t.Logf("fixture=%s objects=%d dynamic=%d complex=%d rawBytes=%d sha256=%x requestBytes=%d httpStatus=%d requestMs=%d", tc.name, total, tc.dynamic, tc.complex, len(raw), sha256.Sum256(raw), n, out.Code, time.Since(before).Milliseconds())
			if out.Code != tc.status || (n > 8<<20) != (tc.status == 413) {
				t.Fatalf("unexpected HTTP boundary: bytes=%d status=%d", n, out.Code)
			}
			if n > 8<<20 {
				if out.Code != 413 || !strings.Contains(out.Body.String(), "PAYLOAD_TOO_LARGE") {
					t.Fatalf("expected HTTP byte rejection: %d", out.Code)
				}
				requireScope(original)
				before = time.Now()
				_, err := service.SaveDraft(id, original.version, raw)
				t.Logf("serviceOnlyMs=%d", time.Since(before).Milliseconds())
				if total > scada.MaxSceneObjects {
					if err == nil || err.Error() != "too many objects" {
						t.Fatalf("structural rejection: %v", err)
					}
					requireScope(original)
					t.Log("structural rejection: unchanged draft, publication and restricted view")
					return
				}
				if err != nil {
					t.Fatal(err)
				}
			}
			saved := read()
			if saved.version != original.version+1 || saved.rows != original.rows+1 || saved.draft == original.draft {
				t.Fatalf("missing new draft")
			}
			requireScope(saved)
			before = time.Now()
			rejection := h.do("POST", admin+"/publish", map[string]any{"expectedVersion": saved.version, "confirmWarnings": true}, true)
			reason := rejection.Body.String()
			if rejection.Code != 400 || !strings.Contains(reason, "VALIDATION_ERROR") || !strings.Contains(reason, "图元数量") || !strings.Contains(reason, fmt.Sprint(total)) {
				t.Fatalf("incorrect publication gate: HTTP %d, bytes=%d", rejection.Code, len(reason))
			}
			t.Logf("publication rejection: status=%d elapsedMs=%d", rejection.Code, time.Since(before).Milliseconds())
			requireScope(saved)
			var stored []byte
			if err := h.s.db.QueryRow("SELECT scene_json FROM screen_versions WHERE id=?", saved.draft).Scan(&stored); err != nil || !bytes.Equal(stored, raw) {
				t.Fatalf("saved draft differs: %v", err)
			}
		})
	}
}

func seedDraftBindings(t *testing.T, h viewHarness, count int) {
	t.Helper()
	tx, err := h.s.db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if _, err = tx.Exec(`INSERT INTO connections(id,name,protocol,options_json,created_ms,updated_ms) VALUES('draft-fixture','draft-fixture','simulator','{}',0,0)`); err != nil {
		t.Fatal(err)
	}
	q, err := tx.Prepare(`INSERT INTO points(id,connection_id,code,name,source_key,source_json,type,created_ms,updated_ms) VALUES(?,'draft-fixture',?,?,?,'{}','float64',0,0)`)
	if err != nil {
		t.Fatal(err)
	}
	defer q.Close()
	for i := 0; i < count; i++ {
		key := fmt.Sprintf("draft-%d", i)
		if _, err = q.Exec(fmt.Sprintf("%032x", i+1), key, key, key); err != nil {
			t.Fatal(err)
		}
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
}

// Compact schema-valid input: optional empty bindings and actions are
// omitted so the XL count, not the 16 MiB raw-scene gate, is exercised.
func syntheticOversizeDraft(fixed, dynamic, complex int) []byte {
	var b bytes.Buffer
	b.Grow((fixed + dynamic + complex) * 140)
	b.WriteString(`{"schemaVersion":1,"mode":"editable","canvas":{"width":2000,"height":2000},"layers":[{"id":"l"}],"assets":[],"objects":[`)
	for i := 0; i < fixed+dynamic+complex; i++ {
		if i != 0 {
			b.WriteByte(',')
		}
		kind := "rect"
		if i >= fixed+dynamic {
			kind = "polyline"
		} else if i >= fixed {
			kind = "text"
		}
		fmt.Fprintf(&b, `{"id":"%x","type":"%s","layerId":"l","transform":[1,0,0,1,%d,%d],"style":{},`, i, kind, (i%400)*4, (i/400)*4)
		switch kind {
		case "text":
			fmt.Fprintf(&b, `"geometry":{"text":"0"},"bindings":[{"property":"text","op":"identity","pointIds":["%032x"]}]}`, i-fixed+1)
		case "polyline":
			b.WriteString(`"geometry":{"points":[{"x":0,"y":0},{"x":2,"y":1},{"x":1,"y":2},{"x":3,"y":3}]}}`)
		default:
			b.WriteString(`"geometry":{"width":3,"height":3}}`)
		}
	}
	b.WriteString("]}")
	return b.Bytes()
}
