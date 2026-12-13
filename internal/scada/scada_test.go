package scada

import (
	"database/sql"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	_ "modernc.org/sqlite"
)

func TestDraftPublishIsolation(t *testing.T) {
	db, e := sql.Open("sqlite", "file:scada-test?mode=memory&cache=shared&_pragma=foreign_keys(1)")
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	m, e := os.ReadFile("../../migrations/001_init.sql")
	if e != nil {
		t.Fatal(e)
	}
	if _, e = db.Exec(strings.TrimPrefix(string(m), "\ufeff")); e != nil {
		t.Fatal(e)
	}
	s := Service{DB: db}
	screen, e := s.Create("示例", "demo", "editable")
	if e != nil {
		t.Fatal(e)
	}
	first := []byte(`{"schemaVersion":1,"canvas":{"width":100,"height":100},"mode":"editable","layers":[{"id":"main"}],"assets":[],"objects":[]}`)
	if _, e = s.SaveDraft(screen.ID, 1, first); e != nil {
		t.Fatal(e)
	}
	if e = s.Publish(screen.ID, 2); e != nil {
		t.Fatal(e)
	}
	gin.SetMode(gin.TestMode)
	router := gin.New()
	RegisterAdmin(router.Group("/api/v1"), db)
	RegisterRuntimePublic(router.Group("/api/v1"), db)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, httptest.NewRequest("GET", "/api/v1/runtime/demo/scene", nil))
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"width":100`) {
		t.Fatalf("runtime: %d %s", w.Code, w.Body)
	}
	w = httptest.NewRecorder()
	router.ServeHTTP(w, httptest.NewRequest("GET", "/api/v1/runtime/missing/scene", nil))
	if w.Code != 404 {
		t.Fatalf("missing runtime: %d", w.Code)
	}
	second := []byte(`{"schemaVersion":1,"canvas":{"width":200,"height":100},"mode":"editable","layers":[{"id":"main"}],"assets":[],"objects":[]}`)
	draftID, e := s.SaveDraft(screen.ID, 3, second)
	if e != nil {
		t.Fatal(e)
	}
	w = httptest.NewRecorder()
	router.ServeHTTP(w, httptest.NewRequest("GET", "/api/v1/screens/"+screen.ID+"/draft", nil))
	var response struct {
		Data struct {
			Scene         json.RawMessage `json:"scene"`
			VersionID     string          `json:"versionId"`
			ScreenVersion int             `json:"screenVersion"`
		} `json:"data"`
	}
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &response) != nil || response.Data.VersionID != draftID || response.Data.ScreenVersion != 4 || string(response.Data.Scene) != string(second) {
		t.Fatalf("draft snapshot: %d %s", w.Code, w.Body)
	}
	got, e := s.Published("demo")
	if e != nil || string(got) != string(first) {
		t.Fatalf("published changed: %s %v", got, e)
	}
	if _, e = s.SaveDraft(screen.ID, 3, second); !errors.Is(e, ErrConflict) {
		t.Fatalf("expected conflict: %v", e)
	}
	if e = s.Unpublish(screen.ID, 4); e != nil {
		t.Fatal(e)
	}
	if _, e = s.Published("demo"); !errors.Is(e, sql.ErrNoRows) {
		t.Fatalf("unpublish: %v", e)
	}
	w = httptest.NewRecorder()
	router.ServeHTTP(w, httptest.NewRequest("GET", "/api/v1/runtime/demo/scene", nil))
	if w.Code != 404 || !strings.Contains(w.Body.String(), "画面未发布或发布版本不存在") || strings.Contains(w.Body.String(), "sql: no rows") {
		t.Fatalf("unpublished runtime scene: %d %s", w.Code, w.Body)
	}
}

func TestRuntimeStripsUnsafeExtensions(t *testing.T) {
	input := map[string]any{"compat": map[string]any{"script": "x"}, "geometry": map[string]any{"onClick": "evil", "width": 1.0, "func": "evil", "url": "https://example.com"}}
	output := cleanRuntime(input).(map[string]any)
	if _, ok := output["compat"]; ok {
		t.Fatal("compat leaked")
	}
	geometry := output["geometry"].(map[string]any)
	if len(geometry) != 1 || geometry["width"] != 1.0 {
		t.Fatalf("unexpected: %#v", geometry)
	}
}
func TestRejectInvalidScenes(t *testing.T) {
	cases := []string{
		`{"schemaVersion":1,"canvas":{"width":1,"height":1},"mode":"editable","layers":[],"assets":[{}],"objects":[]}`,
		`{"schemaVersion":1,"canvas":{"width":1,"height":1},"mode":"editable","layers":[{"id":"x"}],"objects":[{"id":"a","type":"group","layerId":"x","parentId":"a","transform":[1,0,0,1,0,0],"geometry":{},"style":{},"bindings":[],"actions":[]}]}`,
		`{"schemaVersion":1,"canvas":{"width":1,"height":1},"mode":"editable","layers":[{"id":"x"}],"objects":[{"id":"a","type":"text","layerId":"x","transform":[1,0,0,1,0,0],"geometry":{},"style":{},"bindings":[],"actions":[{"type":"script"}]}]}`,
	}
	for _, raw := range cases {
		if _, e := Validate([]byte(raw)); e == nil {
			t.Fatalf("accepted %s", raw)
		}
	}
}
