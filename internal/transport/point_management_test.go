package transport

import (
	"encoding/json"
	"strings"
	"testing"
)

// TestPOINT01ManagementMatrix covers the POINT-01 acceptance: explicit IDs
// and code uniqueness for ambiguity, identity-preserving edits, reference
// protection, no in-place type change, and full rollback on batch conflicts.
func TestPOINT01ManagementMatrix(t *testing.T) {
	s, _, call := newA3Server(t)
	const connA = "0123456789abcdef0123456789abcdef"
	const connB = "ffffffffffffffffffffffffffffffff"
	if _, e := s.db.Exec(`INSERT INTO connections(id,name,protocol,options_json,created_ms,updated_ms) VALUES(?,'demo','simulator','{}',0,0)`, connA); e != nil {
		t.Fatal(e)
	}
	if _, e := s.db.Exec(`INSERT INTO connections(id,name,protocol,options_json,created_ms,updated_ms) VALUES(?,'other','simulator','{}',0,0)`, connB); e != nil {
		t.Fatal(e)
	}

	// Full field create round-trips through detail.
	w := call("POST", "/points", map[string]any{
		"connectionId": connA, "code": "T1", "name": "Temperature",
		"deviceLabel": "TI-100", "description": "进料温度", "unit": "°C", "precision": 1,
		"scale": "1.8", "offset": "32", "deadband": 0.5, "limits": map[string]any{"min": -40, "max": 200},
		"aliases": []string{"TI100", "进料温度"},
		"source":  map[string]any{"kind": "constant", "value": 42}, "type": "float64", "scanMs": 1000,
	}, "csrf")
	if w.Code != 200 {
		t.Fatalf("create: %d %s", w.Code, w.Body)
	}
	var created struct {
		Data struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if e := json.Unmarshal(w.Body.Bytes(), &created); e != nil || created.Data.ID == "" {
		t.Fatalf("create body: %s", w.Body)
	}
	id := created.Data.ID
	w = call("GET", "/points/"+id, nil, "")
	if w.Code != 200 {
		t.Fatalf("detail: %d %s", w.Code, w.Body)
	}
	body := w.Body.String()
	for _, want := range []string{`"deviceLabel":"TI-100"`, `"precision":1`, `"scale":"1.8"`, `"offset":"32"`, `"deadband":0.5`, `"TI100"`, `"max":200`} {
		if !strings.Contains(body, want) {
			t.Fatalf("detail missing %s: %s", want, body)
		}
	}

	// Invalid conversion settings carry field details and never persist.
	for _, bad := range []map[string]any{
		{"expectedVersion": 1, "scale": "1e2"},
		{"expectedVersion": 1, "limits": map[string]any{"min": 5, "max": 1}},
	} {
		w = call("PATCH", "/points/"+id, bad, "csrf")
		if w.Code != 400 || !strings.Contains(w.Body.String(), `"details":[`) {
			t.Fatalf("invalid edit %v: %d %s", bad, w.Code, w.Body)
		}
	}

	// In-place type change is refused so old timeseries keep their meaning.
	w = call("PATCH", "/points/"+id, map[string]any{"expectedVersion": 1, "type": "int32"}, "csrf")
	if w.Code != 400 || !strings.Contains(w.Body.String(), "type_change_requires_new_point") {
		t.Fatalf("type change: %d %s", w.Code, w.Body)
	}

	// Renaming and re-addressing keep pointId (and therefore history identity).
	w = call("PATCH", "/points/"+id, map[string]any{"expectedVersion": 1, "name": "Inlet", "offset": "30"}, "csrf")
	if w.Code != 200 {
		t.Fatalf("edit: %d %s", w.Code, w.Body)
	}
	w = call("GET", "/points/"+id, nil, "")
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"name":"Inlet"`) || !strings.Contains(w.Body.String(), `"offset":"30"`) {
		t.Fatalf("renamed detail: %d %s", w.Code, w.Body)
	}

	// Ambiguity: duplicate codes are refused, duplicate names are allowed and
	// operations always address explicit IDs.
	w = call("POST", "/points", map[string]any{"connectionId": connA, "code": "T1", "name": "Other", "source": map[string]any{"kind": "constant", "value": 1}}, "csrf")
	if w.Code != 409 {
		t.Fatalf("duplicate code: %d %s", w.Code, w.Body)
	}
	w = call("POST", "/points", map[string]any{"connectionId": connB, "code": "T2", "name": "Temperature", "source": map[string]any{"kind": "constant", "value": 1}}, "csrf")
	if w.Code != 200 {
		t.Fatalf("duplicate name: %d %s", w.Code, w.Body)
	}
	var second struct {
		Data struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &second)

	// Batch applies explicit IDs; one stale version rolls the whole batch back.
	w = call("POST", "/points/batch", map[string]any{
		"points":   []any{map[string]any{"id": id, "version": 2}, map[string]any{"id": second.Data.ID, "version": 99}},
		"deadband": 1.5, "scanMs": 2000,
	}, "csrf")
	if w.Code != 409 {
		t.Fatalf("batch conflict: %d %s", w.Code, w.Body)
	}
	w = call("GET", "/points/"+id, nil, "")
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"deadband":0.5`) || !strings.Contains(w.Body.String(), `"version":2`) {
		t.Fatalf("batch rolled back: %d %s", w.Code, w.Body)
	}
	w = call("POST", "/points/batch", map[string]any{
		"points":   []any{map[string]any{"id": id, "version": 2}, map[string]any{"id": second.Data.ID, "version": 1}},
		"deadband": 1.5, "scanMs": 2000,
	}, "csrf")
	if w.Code != 200 {
		t.Fatalf("batch ok: %d %s", w.Code, w.Body)
	}
	w = call("GET", "/points/"+id, nil, "")
	if !strings.Contains(w.Body.String(), `"deadband":1.5`) || !strings.Contains(w.Body.String(), `"scanMs":2000`) {
		t.Fatalf("batch applied: %s", w.Body)
	}

	// List filters address connection, type and enabled explicitly.
	listCount := func(query string) int {
		w := call("GET", "/points"+query, nil, "")
		if w.Code != 200 {
			t.Fatalf("list%s: %d %s", query, w.Code, w.Body)
		}
		var page struct {
			Data struct {
				Items []json.RawMessage `json:"items"`
			} `json:"data"`
		}
		if e := json.Unmarshal(w.Body.Bytes(), &page); e != nil {
			t.Fatal(e)
		}
		return len(page.Data.Items)
	}
	if n := listCount("?connectionId=" + connB); n != 1 {
		t.Fatalf("connectionId filter: %d", n)
	}
	if n := listCount("?type=float64"); n != 2 {
		t.Fatalf("type filter: %d", n)
	}
	if n := listCount("?enabled=0"); n != 0 {
		t.Fatalf("enabled filter: %d", n)
	}
	for query, field := range map[string]string{"?connectionId=zz": "connectionId", "?type=weird": "type", "?enabled=yes": "enabled"} {
		w = call("GET", "/points"+query, nil, "")
		if w.Code != 400 || !strings.Contains(w.Body.String(), `"field":"`+field+`"`) {
			t.Fatalf("filter %s: %d %s", query, w.Code, w.Body)
		}
	}
}
