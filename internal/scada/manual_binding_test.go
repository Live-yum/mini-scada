package scada

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

func TestManualBindingAtomicAndVersioned(t *testing.T) {
	db, e := sql.Open("sqlite", "file:manual-binding-test?mode=memory&cache=shared&_pragma=foreign_keys(1)")
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	schema, e := os.ReadFile("../../migrations/001_init.sql")
	if e != nil {
		t.Fatal(e)
	}
	if _, e = db.Exec(strings.TrimPrefix(string(schema), "\ufeff")); e != nil {
		t.Fatal(e)
	}
	s := Service{DB: db}
	screen, e := s.Create("manual", "manual", "editable")
	if e != nil {
		t.Fatal(e)
	}
	point := strings.Repeat("a", 32)
	number := strings.Repeat("b", 32)
	if _, e = db.Exec(`INSERT INTO connections(id,name,protocol,options_json,created_ms,updated_ms) VALUES('c','c','simulator','{}',0,0)`); e != nil {
		t.Fatal(e)
	}
	if _, e = db.Exec(`INSERT INTO points(id,connection_id,code,name,source_key,source_json,type,created_ms,updated_ms) VALUES(?,'c','bool','bool','bool','{}','bool',0,0),(?,'c','number','number','number','{}','float32',0,0)`, point, number); e != nil {
		t.Fatal(e)
	}
	raw := []byte(`{"schemaVersion":1,"canvas":{"width":100,"height":100},"mode":"editable","layers":[{"id":"main"}],"assets":[],"extension":{"keep":true},"objects":[{"id":"label","type":"text","layerId":"main","transform":[1,0,0,1,0,0],"geometry":{"text":"x"},"style":{},"bindings":[],"actions":[],"extension":{"keep":true}},{"id":"rect","type":"rect","layerId":"main","transform":[1,0,0,1,0,0],"geometry":{},"style":{},"bindings":[],"actions":[]}]}`)
	initial, e := s.SaveDraft(screen.ID, 1, raw)
	if e != nil {
		t.Fatal(e)
	}
	if e = s.Publish(screen.ID, 2); e != nil {
		t.Fatal(e)
	}
	base := manualBindingRequest{ExpectedVersion: 3, ObjectID: "label", PointID: number, Property: "text"}
	if _, e = s.AddManualBinding(screen.ID, manualBindingRequest{ExpectedVersion: 3, ObjectID: "missing", PointID: point, Property: "text"}); e == nil {
		t.Fatal("missing object accepted")
	}
	if _, e = s.AddManualBinding(screen.ID, manualBindingRequest{ExpectedVersion: 3, ObjectID: "rect", PointID: number, Property: "visible"}); e == nil {
		t.Fatal("number accepted for visibility")
	}
	if _, e = s.AddManualBinding(screen.ID, manualBindingRequest{ExpectedVersion: 3, ObjectID: "rect", PointID: point, Property: "rotation"}); e == nil {
		t.Fatal("unsupported property accepted")
	}
	newID, e := s.AddManualBinding(screen.ID, base)
	if e != nil {
		t.Fatal(e)
	}
	var stored string
	var count int
	if e = db.QueryRow(`SELECT scene_json FROM screen_versions WHERE id=?`, newID).Scan(&stored); e != nil {
		t.Fatal(e)
	}
	var value map[string]any
	if e = json.Unmarshal([]byte(stored), &value); e != nil || value["extension"] == nil {
		t.Fatalf("extension lost: %s", stored)
	}
	if e = db.QueryRow(`SELECT count(*) FROM version_bindings WHERE version_id=? AND object_id='label' AND property='text' AND point_id=?`, newID, number).Scan(&count); e != nil || count != 1 {
		t.Fatal("missing derived binding", e, count)
	}
	_, published, e := s.PublishedVersion("manual")
	if e != nil || published != initial {
		t.Fatal("published version changed", e)
	}
	if _, e = s.AddManualBinding(screen.ID, base); !errors.Is(e, ErrConflict) {
		t.Fatalf("stale request accepted: %v", e)
	}
	base.ExpectedVersion = 4
	if _, e = s.AddManualBinding(screen.ID, base); e == nil {
		t.Fatal("existing binding replaced")
	}
	if _, e = db.Exec(`UPDATE points SET archived=1 WHERE id=?`, point); e != nil {
		t.Fatal(e)
	}
	if _, e = s.AddManualBinding(screen.ID, manualBindingRequest{ExpectedVersion: 4, ObjectID: "rect", PointID: point, Property: "visible"}); e == nil {
		t.Fatal("archived point accepted")
	}
	var version, versions int
	if e = db.QueryRow(`SELECT version FROM screens WHERE id=?`, screen.ID).Scan(&version); e != nil || version != 4 {
		t.Fatal("invalid request changed version", e, version)
	}
	if e = db.QueryRow(`SELECT count(*) FROM screen_versions WHERE screen_id=?`, screen.ID).Scan(&versions); e != nil || versions != 2 {
		t.Fatal("invalid request created revision", e, versions)
	}
	if _, e = db.Exec(`UPDATE points SET archived=0 WHERE id=?`, point); e != nil {
		t.Fatal(e)
	}
	if _, e = db.Exec(`CREATE TRIGGER fail_manual BEFORE INSERT ON version_bindings WHEN NEW.property='visible' BEGIN SELECT RAISE(ABORT,'rejected'); END`); e != nil {
		t.Fatal(e)
	}
	visible := manualBindingRequest{ExpectedVersion: 4, ObjectID: "rect", PointID: point, Property: "visible"}
	if _, e = s.AddManualBinding(screen.ID, visible); e == nil {
		t.Fatal("failed index write accepted")
	}
	if e = db.QueryRow(`SELECT count(*) FROM screen_versions WHERE screen_id=?`, screen.ID).Scan(&versions); e != nil || versions != 2 {
		t.Fatal("failed index write left revision", e, versions)
	}
	if _, e = db.Exec(`DROP TRIGGER fail_manual`); e != nil {
		t.Fatal(e)
	}
	gin.SetMode(gin.TestMode)
	router := gin.New()
	group := router.Group("/api/v1")
	group.Use(func(c *gin.Context) {
		if c.GetHeader("X-Auth") != "yes" {
			c.AbortWithStatus(401)
			return
		}
		c.Next()
	})
	registerManualBindings(group, s)
	body, _ := json.Marshal(visible)
	path := "/api/v1/screens/" + screen.ID + "/bindings"
	denied := httptest.NewRecorder()
	router.ServeHTTP(denied, httptest.NewRequest("POST", path, bytes.NewReader(body)))
	if denied.Code != 401 {
		t.Fatal("unauthenticated binding accepted")
	}
	req := httptest.NewRequest("POST", path, bytes.NewReader(body))
	req.Header.Set("X-Auth", "yes")
	req.Header.Set("Content-Type", "application/json")
	response := httptest.NewRecorder()
	router.ServeHTTP(response, req)
	if response.Code != 200 {
		t.Fatalf("manual endpoint: %d %s", response.Code, response.Body)
	}
	boolColor := manualBindingRequest{ExpectedVersion: 5, ObjectID: "rect", PointID: number, Property: "stroke", Op: "enumColor", Params: json.RawMessage(`{"trueColor":"#00aa00","falseColor":"#cc0000","unknownColor":"#777777"}`)}
	if _, e = s.AddManualBinding(screen.ID, boolColor); e == nil {
		t.Fatal("numeric point accepted for boolean color")
	}
	boolColor.PointID = point
	if _, e = s.AddManualBinding(screen.ID, boolColor); e != nil {
		t.Fatalf("boolean color save: %v", e)
	}
	if _, e = s.AddManualBinding(screen.ID, boolColor); !errors.Is(e, ErrConflict) {
		t.Fatalf("stale boolean binding accepted: %v", e)
	}
	boolColor.ExpectedVersion = 6
	if _, e = s.AddManualBinding(screen.ID, boolColor); e == nil {
		t.Fatal("existing boolean color replaced")
	}
	if e = s.Publish(screen.ID, 6); e != nil {
		t.Fatal(e)
	}
	filtered := gin.New()
	RegisterAdmin(filtered.Group("/api/v1"), db)
	RegisterRuntimePublic(filtered.Group("/api/v1"), db)
	view := httptest.NewRecorder()
	filtered.ServeHTTP(view, httptest.NewRequest("GET", "/api/v1/runtime/manual/scene", nil))
	if view.Code != 200 || !strings.Contains(view.Body.String(), `"unknownColor":"#777777"`) || !strings.Contains(view.Body.String(), `"op":"enumColor"`) {
		t.Fatalf("published boolean binding lost: %d %s", view.Code, view.Body.String())
	}
}
