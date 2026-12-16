package transport

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	_ "modernc.org/sqlite"
)

func TestRuntimeNavigationStrictActionContract(t *testing.T) {
	id := strings.Repeat("b", 32)
	for _, tc := range []struct {
		name, actions string
		valid         bool
	}{
		{"valid", `[{"type":"navigate","trigger":"click","targetScreenId":"` + id + `"}]`, true},
		{"missing trigger", `[{"type":"navigate","targetScreenId":"` + id + `"}]`, false},
		{"double click", `[{"type":"navigate","trigger":"dblclick","targetScreenId":"` + id + `"}]`, false},
		{"script", `[{"type":"navigate","trigger":"click","targetScreenId":"` + id + `","script":"secret"}]`, false},
		{"url", `[{"type":"navigate","trigger":"click","targetScreenId":"https://example.com"}]`, false},
		{"duplicate field", `[{"type":"navigate","trigger":"click","trigger":"dblclick","targetScreenId":"` + id + `"}]`, false},
		{"multiple actions", `[{"type":"navigate","trigger":"click","targetScreenId":"` + id + `"},{"type":"back","trigger":"click"}]`, false},
		{"unsupported action", `[{"type":"history","trigger":"click","targetScreenId":"` + id + `"}]`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw := []byte(`{"layers":[{"id":"main"}],"objects":[{"id":"shape","type":"rect","layerId":"main","style":{},"actions":` + tc.actions + `}]}`)
			got, err := runtimeNavigationTarget(raw, "shape")
			if (err == nil) != tc.valid || tc.valid && got != id {
				t.Fatalf("target %q error %v", got, err)
			}
		})
	}
	for _, raw := range []string{`{"objects":[{"id":"shape","id":"other","actions":[]}]}`, `{"objects":[],"objects":[]}`, `{"objects":[{"id":"shape","actions":[]},{"id":"shape","actions":[]}]}`} {
		if _, err := runtimeNavigationTarget([]byte(raw), "shape"); err == nil {
			t.Fatalf("ambiguous source accepted: %s", raw)
		}
	}
}

func TestRuntimeNavigationScopesPublicationAndRechecksVersions(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	for _, q := range []string{`CREATE TABLE screens(id TEXT,slug TEXT,published_version_id TEXT,version INTEGER)`, `CREATE TABLE screen_versions(id TEXT,screen_id TEXT,scene_json TEXT)`, `CREATE TABLE version_links(version_id TEXT,object_id TEXT,target_screen_id TEXT)`, `CREATE TABLE sessions(token_hash TEXT,csrf_hash TEXT,expires_ms INTEGER)`} {
		if _, err = db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	sourceID, targetID := strings.Repeat("a", 32), strings.Repeat("b", 32)
	version, targetVersion := strings.Repeat("c", 32), strings.Repeat("d", 32)
	raw := `{"layers":[{"id":"main"}],"objects":[{"id":"shape","type":"rect","layerId":"main","style":{},"actions":[{"type":"navigate","trigger":"click","targetScreenId":"` + targetID + `"}]}]}`
	if _, err = db.Exec(`INSERT INTO screens VALUES(?,?,?,1),(?,?,?,1)`, sourceID, "source", version, targetID, "target", targetVersion); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(`INSERT INTO screen_versions VALUES(?,?,?)`, version, sourceID, raw); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(`INSERT INTO screen_versions VALUES(?,?,?)`, targetVersion, targetID, `{}`); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(`INSERT INTO version_links VALUES(?,?,?)`, version, "shape", targetID); err != nil {
		t.Fatal(err)
	}
	check := func(hook func()) (gin.H, error) {
		return queryRuntimeNavigation(context.Background(), db, "source", version, "shape", hook)
	}
	result, err := check(nil)
	if err != nil || result["targetSlug"] != "target" || result["targetVersionId"] != targetVersion || result["objectId"] != "shape" {
		t.Fatalf("authorized target: %#v %v", result, err)
	}
	_, err = check(func() {
		if _, e := db.Exec(`UPDATE screens SET version=version+1 WHERE id=?`, targetID); e != nil {
			t.Fatal(e)
		}
	})
	if !errors.Is(err, errRuntimeSceneChanged) {
		t.Fatalf("target changed during query: %v", err)
	}
	_, err = check(func() {
		if _, e := db.Exec(`UPDATE screens SET version=version+1 WHERE id=?`, sourceID); e != nil {
			t.Fatal(e)
		}
	})
	if !errors.Is(err, errRuntimeSceneChanged) {
		t.Fatalf("source changed during query: %v", err)
	}
	if _, err = db.Exec(`UPDATE screens SET published_version_id=NULL WHERE id=?`, targetID); err != nil {
		t.Fatal(err)
	}
	if _, err = check(nil); !errors.Is(err, errRuntimeNavigationUnavailable) {
		t.Fatalf("unpublished target: %v", err)
	}
	if _, err = db.Exec(`UPDATE screens SET published_version_id=? WHERE id=?`, targetVersion, targetID); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(`INSERT INTO version_links VALUES(?,?,?)`, version, "shape", sourceID); err != nil {
		t.Fatal(err)
	}
	if _, err = check(nil); !errors.Is(err, errRuntimeNavigationUnavailable) {
		t.Fatalf("ambiguous derived links: %v", err)
	}
	if _, err = db.Exec(`DELETE FROM version_links WHERE target_screen_id=?`, sourceID); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(`UPDATE screens SET published_version_id=NULL WHERE id=?`, sourceID); err != nil {
		t.Fatal(err)
	}
	if _, err = check(nil); !errors.Is(err, errRuntimeSceneChanged) {
		t.Fatalf("unpublished source: %v", err)
	}
}

func TestRuntimeNavigationHTTPAuthenticationAndInput(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	for _, q := range []string{`CREATE TABLE screens(id TEXT,slug TEXT,published_version_id TEXT,version INTEGER)`, `CREATE TABLE screen_versions(id TEXT,screen_id TEXT,scene_json TEXT)`, `CREATE TABLE version_links(version_id TEXT,object_id TEXT,target_screen_id TEXT)`, `CREATE TABLE sessions(token_hash TEXT,csrf_hash TEXT,expires_ms INTEGER)`} {
		if _, err = db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	source, target := strings.Repeat("a", 32), strings.Repeat("b", 32)
	version, targetVersion := strings.Repeat("c", 32), strings.Repeat("d", 32)
	raw := `{"layers":[{"id":"main"}],"objects":[{"id":"shape","type":"rect","layerId":"main","style":{},"actions":[{"type":"navigate","trigger":"click","targetScreenId":"` + target + `"}]}]}`
	if _, err = db.Exec(`INSERT INTO screens VALUES(?,?,?,1),(?,?,?,1)`, source, "source", version, target, "target", targetVersion); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(`INSERT INTO screen_versions VALUES(?,?,?)`, version, source, raw); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(`INSERT INTO screen_versions VALUES(?,?,?)`, targetVersion, target, `{}`); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(`INSERT INTO version_links VALUES(?,?,?)`, version, "shape", target); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(`INSERT INTO sessions VALUES(?,?,?)`, hash("test"), hash("csrf"), now()+60000); err != nil {
		t.Fatal(err)
	}
	s := &server{db: db, values: map[string]gin.H{}}
	call := func(query string, auth bool) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		req := httptest.NewRequest("GET", "http://localhost/api/v1/runtime/source/navigation?"+query, nil)
		if auth {
			req.AddCookie(&http.Cookie{Name: "session", Value: "test"})
		}
		s.routes().ServeHTTP(w, req)
		return w
	}
	query := "version=" + version + "&objectId=shape"
	if w := call(query, false); w.Code != 401 {
		t.Fatalf("anonymous: %d", w.Code)
	}
	w := call(query, true)
	if w.Code != 200 || w.Header().Get("Cache-Control") != "private, no-store" {
		t.Fatalf("authenticated: %d %s", w.Code, w.Body)
	}
	var body struct {
		Data struct{ TargetSlug, TargetVersionID string } `json:"data"`
	}
	if err = json.Unmarshal(w.Body.Bytes(), &body); err != nil || body.Data.TargetSlug != "target" || body.Data.TargetVersionID != targetVersion {
		t.Fatalf("response: %s %v", w.Body, err)
	}
	for _, bad := range []string{query + "&targetScreenId=" + target, query + "&version=" + version, "version=invalid&objectId=shape", "version=" + version + "&objectId="} {
		if w = call(bad, true); w.Code != 400 {
			t.Fatalf("query %s: %d", bad, w.Code)
		}
	}
	if w = call("version="+version+"&objectId=missing", true); w.Code != 404 {
		t.Fatalf("missing action: %d", w.Code)
	}
}

func TestRuntimeNavigationRejectsUntrustedVisibilityAndAncestors(t *testing.T) {
	target := strings.Repeat("b", 32)
	action := `[{"type":"navigate","trigger":"click","targetScreenId":"` + target + `"}]`
	cases := []struct {
		name, layers, parent, shape string
		valid                       bool
	}{
		{"visible", `[{"id":"main"}]`, `{"id":"parent","layerId":"main","style":{}}`, `"parentId":"parent","style":{"opacity":0.5}`, true},
		{"hidden layer", `[{"id":"main","visible":false}]`, `{"id":"parent","layerId":"main","style":{}}`, `"parentId":"parent","style":{}`, false},
		{"untrusted layer", `[{"id":"main","visible":"true"}]`, `{"id":"parent","layerId":"main","style":{}}`, `"parentId":"parent","style":{}`, false},
		{"hidden object", `[{"id":"main"}]`, `{"id":"parent","layerId":"main","style":{}}`, `"visible":false,"style":{}`, false},
		{"untrusted object", `[{"id":"main"}]`, `{"id":"parent","layerId":"main","style":{}}`, `"visible":null,"style":{}`, false},
		{"hidden ancestor", `[{"id":"main"}]`, `{"id":"parent","layerId":"main","visible":false,"style":{}}`, `"parentId":"parent","style":{}`, false},
		{"ancestor hidden layer", `[{"id":"main"},{"id":"hidden","visible":false}]`, `{"id":"parent","layerId":"hidden","style":{}}`, `"parentId":"parent","style":{}`, false},
		{"zero opacity", `[{"id":"main"}]`, `{"id":"parent","layerId":"main","style":{}}`, `"style":{"opacity":0}`, false},
		{"ancestor opacity", `[{"id":"main"}]`, `{"id":"parent","layerId":"main","style":{"opacity":0}}`, `"parentId":"parent","style":{}`, false},
		{"opacity string", `[{"id":"main"}]`, `{"id":"parent","layerId":"main","style":{}}`, `"style":{"opacity":"1"}`, false},
		{"opacity null", `[{"id":"main"}]`, `{"id":"parent","layerId":"main","style":{}}`, `"style":{"opacity":null}`, false},
		{"opacity too large", `[{"id":"main"}]`, `{"id":"parent","layerId":"main","style":{}}`, `"style":{"opacity":1.1}`, false},
		{"parent action", `[{"id":"main"}]`, `{"id":"parent","layerId":"main","style":{},"actions":[{}]}`, `"parentId":"parent","style":{}`, false},
		{"parent bad actions", `[{"id":"main"}]`, `{"id":"parent","layerId":"main","style":{},"actions":null}`, `"parentId":"parent","style":{}`, false},
		{"missing parent", `[{"id":"main"}]`, `{"id":"parent","layerId":"main","style":{}}`, `"parentId":"missing","style":{}`, false},
		{"cycle", `[{"id":"main"}]`, `{"id":"parent","parentId":"shape","layerId":"main","style":{}}`, `"parentId":"parent","style":{}`, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			raw := `{"layers":` + tc.layers + `,"objects":[` + tc.parent + `,{"id":"shape","type":"rect","layerId":"main",` + tc.shape + `,"actions":` + action + `}]}`
			got, err := runtimeNavigationTarget([]byte(raw), "shape")
			if (err == nil) != tc.valid || (tc.valid && got != target) {
				t.Fatalf("target %q, error %v", got, err)
			}
		})
	}
}

func TestRuntimeNavigationRequiresTrustedDynamicVisibility(t *testing.T) {
	target, point := strings.Repeat("b", 32), strings.Repeat("c", 32)
	visibility := `{"property":"visible","op":"bool","pointIds":["` + point + `"]}`
	action := `[{"type":"navigate","trigger":"click","targetScreenId":"` + target + `"}]`
	scene := func(parentBindings, ownBindings string) []byte {
		return []byte(`{"layers":[{"id":"main"}],"objects":[{"id":"parent","type":"group","layerId":"main","style":{},"bindings":` + parentBindings + `},{"id":"shape","type":"rect","parentId":"parent","layerId":"main","style":{},"bindings":` + ownBindings + `,"actions":` + action + `}]}`)
	}
	for _, tc := range []struct {
		name, parent, own string
		visible, valid    bool
	}{
		{"visible child", `[]`, `[` + visibility + `]`, true, true},
		{"visible ancestor", `[` + visibility + `]`, `[]`, true, true},
		{"false or untrusted sample", `[]`, `[` + visibility + `]`, false, false},
		{"duplicate visibility", `[]`, `[` + visibility + `,` + visibility + `]`, true, false},
		{"unknown parameter", `[]`, `[{"property":"visible","op":"bool","pointIds":["` + point + `"],"params":{"script":"x"}}]`, true, false},
		{"unknown field", `[]`, `[{"property":"visible","op":"bool","pointIds":["` + point + `"],"script":"x"}]`, true, false},
		{"null binding id", `[]`, `[{"id":null,"property":"visible","op":"bool","pointIds":["` + point + `"]}]`, true, false},
		{"invalid policy", `[]`, `[{"property":"visible","op":"bool","pointIds":["` + point + `"],"badPolicy":"lastGood"}]`, true, false},
		{"null bindings", `null`, `[]`, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := runtimeNavigationTargetWithVisibility(scene(tc.parent, tc.own), "shape", func(id string) bool { return id == point && tc.visible })
			if (err == nil) != tc.valid || tc.valid && got != target {
				t.Fatalf("target %q, error %v", got, err)
			}
		})
	}
	if _, err := runtimeNavigationTarget(scene(`[]`, `[`+visibility+`]`), "shape"); err == nil {
		t.Fatal("visibility without a trusted sample was accepted")
	}
}

func TestRuntimeNavigationRechecksLiveVisibility(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	for _, q := range []string{`CREATE TABLE screens(id TEXT,slug TEXT,published_version_id TEXT,version INTEGER)`, `CREATE TABLE screen_versions(id TEXT,screen_id TEXT,scene_json TEXT)`, `CREATE TABLE version_links(version_id TEXT,object_id TEXT,target_screen_id TEXT)`, `CREATE TABLE points(id TEXT,type TEXT,archived INTEGER)`} {
		if _, err = db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	source, target, version, targetVersion, point := strings.Repeat("a", 32), strings.Repeat("b", 32), strings.Repeat("c", 32), strings.Repeat("d", 32), strings.Repeat("e", 32)
	raw := `{"layers":[{"id":"main"}],"objects":[{"id":"shape","type":"rect","layerId":"main","style":{},"bindings":[{"property":"visible","op":"bool","pointIds":["` + point + `"]}],"actions":[{"type":"navigate","trigger":"click","targetScreenId":"` + target + `"}]}]}`
	for _, entry := range []struct {
		q    string
		args []any
	}{
		{`INSERT INTO screens VALUES(?,?,?,1),(?,?,?,1)`, []any{source, "source", version, target, "target", targetVersion}},
		{`INSERT INTO screen_versions VALUES(?,?,?),(?,?,?)`, []any{version, source, raw, targetVersion, target, `{}`}},
		{`INSERT INTO version_links VALUES(?,?,?)`, []any{version, "shape", target}},
		{`INSERT INTO points VALUES(?,?,0)`, []any{point, "bool"}},
	} {
		if _, err = db.Exec(entry.q, entry.args...); err != nil {
			t.Fatal(err)
		}
	}
	value, quality := true, "good"
	read := func(string) gin.H {
		return gin.H{"quality": quality, "value": value, "receivedTime": "2026-12-06T00:00:00Z"}
	}
	check := func(hook func()) error {
		_, err := queryRuntimeNavigation(context.Background(), db, "source", version, "shape", hook, read)
		return err
	}
	if err = check(nil); err != nil {
		t.Fatalf("visible point: %v", err)
	}
	value = false
	if !errors.Is(check(nil), errRuntimeNavigationUnavailable) {
		t.Fatal("hidden point allowed navigation")
	}
	value, quality = true, "stale"
	if !errors.Is(check(nil), errRuntimeNavigationUnavailable) {
		t.Fatal("stale point allowed navigation")
	}
	quality = "good"
	if !errors.Is(check(func() { value = false }), errRuntimeNavigationUnavailable) {
		t.Fatal("visibility changed during query")
	}
	value = true
	if _, err = db.Exec(`UPDATE points SET archived=1 WHERE id=?`, point); err != nil {
		t.Fatal(err)
	}
	if !errors.Is(check(nil), errRuntimeNavigationUnavailable) {
		t.Fatal("archived point allowed navigation")
	}
}

func TestRuntimeNavigationHTTPRejectsHiddenDynamicObject(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	for _, q := range []string{`CREATE TABLE screens(id TEXT,slug TEXT,published_version_id TEXT,version INTEGER)`, `CREATE TABLE screen_versions(id TEXT,screen_id TEXT,scene_json TEXT)`, `CREATE TABLE version_links(version_id TEXT,object_id TEXT,target_screen_id TEXT)`, `CREATE TABLE points(id TEXT,type TEXT,archived INTEGER)`, `CREATE TABLE sessions(token_hash TEXT,csrf_hash TEXT,expires_ms INTEGER)`} {
		if _, err = db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	source, target, version, targetVersion, point := strings.Repeat("a", 32), strings.Repeat("b", 32), strings.Repeat("c", 32), strings.Repeat("d", 32), strings.Repeat("e", 32)
	raw := `{"layers":[{"id":"main"}],"objects":[{"id":"shape","type":"rect","layerId":"main","style":{},"bindings":[{"property":"visible","op":"bool","pointIds":["` + point + `"]}],"actions":[{"type":"navigate","trigger":"click","targetScreenId":"` + target + `"}]}]}`
	for _, entry := range []struct {
		q    string
		args []any
	}{
		{`INSERT INTO screens VALUES(?,?,?,1),(?,?,?,1)`, []any{source, "source", version, target, "target", targetVersion}},
		{`INSERT INTO screen_versions VALUES(?,?,?),(?,?,?)`, []any{version, source, raw, targetVersion, target, `{}`}},
		{`INSERT INTO version_links VALUES(?,?,?)`, []any{version, "shape", target}},
		{`INSERT INTO points VALUES(?,?,0)`, []any{point, "bool"}},
		{`INSERT INTO sessions VALUES(?,?,?)`, []any{hash("test"), hash("csrf"), now() + 60000}},
	} {
		if _, err = db.Exec(entry.q, entry.args...); err != nil {
			t.Fatal(err)
		}
	}
	server := &server{db: db, values: map[string]gin.H{point: {"quality": "good", "value": true, "receivedTime": "2026-12-06T00:00:00Z"}}}
	call := func() int {
		req := httptest.NewRequest("GET", "http://localhost/api/v1/runtime/source/navigation?version="+version+"&objectId=shape", nil)
		req.AddCookie(&http.Cookie{Name: "session", Value: "test"})
		w := httptest.NewRecorder()
		server.routes().ServeHTTP(w, req)
		return w.Code
	}
	if got := call(); got != 200 {
		t.Fatalf("visible: status %d", got)
	}
	server.values[point]["value"] = false
	if got := call(); got != 404 {
		t.Fatalf("hidden: status %d", got)
	}
	server.values[point]["value"] = true
	server.values[point]["quality"] = "stale"
	if got := call(); got != 404 {
		t.Fatalf("stale: status %d", got)
	}
	server.values[point]["quality"] = "good"
	server.values[point]["value"] = "true"
	if got := call(); got != 404 {
		t.Fatalf("invalid boolean: status %d", got)
	}
	server.values[point]["value"] = true
	delete(server.values[point], "receivedTime")
	if got := call(); got != 404 {
		t.Fatalf("missing sample time: status %d", got)
	}
}

func TestRuntimeNavigationResolvesAnIndependentDestinationForEachGesture(t *testing.T) {
	click := strings.Repeat("a", 32)
	double := strings.Repeat("b", 32)
	scene := []byte(`{"layers":[{"id":"main"}],"objects":[{"id":"shape","type":"rect","layerId":"main","actions":[{"type":"navigate","trigger":"dblclick","targetScreenId":"` + double + `"},{"type":"navigate","trigger":"click","targetScreenId":"` + click + `"}]}]}`)
	actions, err := runtimeNavigationActions(scene, "shape", nil, true)
	if err != nil || actions["click"] != click || actions["dblclick"] != double {
		t.Fatalf("independent targets: %v, %v", actions, err)
	}
	if _, err := runtimeNavigationTarget(scene, "shape"); !errors.Is(err, errRuntimeNavigationUnavailable) {
		t.Fatalf("legacy request must not assume an action from a pair: %v", err)
	}
}

// Objects past the previous limit still need the same strict runtime action
// authorization, not a pointer that disagrees with what the canvas shows.
func TestRuntimeNavigationAfterLegacyObjectCap(t *testing.T) {
	var raw strings.Builder
	target := strings.Repeat("b", 32)
	raw.WriteString(`{"layers":[{"id":"main"}],"objects":[`)
	for i := 0; i < 10001; i++ {
		fmt.Fprintf(&raw, `{"id":"r%d","type":"rect","layerId":"main"},`, i)
	}
	fmt.Fprintf(&raw, `{"id":"last","type":"rect","layerId":"main","actions":[{"type":"navigate","trigger":"click","targetScreenId":"%s"}]}]}`, target)
	if got, err := runtimeNavigationTarget([]byte(raw.String()), "last"); err != nil || got != target {
		t.Fatalf("late action: target=%q err=%v", got, err)
	}
}
