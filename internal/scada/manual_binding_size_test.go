package scada

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

// Exercise the actual endpoint: a legal 128-entry map can exceed 256 KiB
// when JSON escaping expands control characters, but never the request cap.
func TestManualBindingRequestLimits(t *testing.T) {
	db, err := sql.Open("sqlite", "file:manual-binding-size?mode=memory&cache=shared&_pragma=foreign_keys(1)")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	schema, err := os.ReadFile("../../migrations/001_init.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(strings.TrimPrefix(string(schema), "\ufeff")); err != nil {
		t.Fatal(err)
	}
	point := strings.Repeat("a", 32)
	if _, err = db.Exec(`INSERT INTO connections(id,name,protocol,options_json,created_ms,updated_ms) VALUES('c','c','simulator','{}',0,0); INSERT INTO points(id,connection_id,code,name,source_key,source_json,type,created_ms,updated_ms) VALUES(?,'c','p','p','p','{}','text',0,0)`, point); err != nil {
		t.Fatal(err)
	}
	s := Service{DB: db}
	screen, err := s.Create("size", "size", "editable")
	if err != nil {
		t.Fatal(err)
	}
	scene := []byte(`{"schemaVersion":1,"canvas":{"width":100,"height":100},"mode":"editable","layers":[{"id":"main"}],"assets":[],"objects":[{"id":"a","type":"text","layerId":"main","transform":[1,0,0,1,0,0],"geometry":{},"style":{},"bindings":[],"actions":[]},{"id":"b","type":"text","layerId":"main","transform":[1,0,0,1,0,0],"geometry":{},"style":{},"bindings":[],"actions":[]}]}`)
	if _, err = s.SaveDraft(screen.ID, 1, scene); err != nil {
		t.Fatal(err)
	}
	gin.SetMode(gin.TestMode)
	router := gin.New()
	registerManualBindings(router.Group("/api/v1"), s)
	path := "/api/v1/screens/" + screen.ID + "/bindings"
	post := func(body []byte) *httptest.ResponseRecorder {
		req := httptest.NewRequest("POST", path, bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		return w
	}
	mapping := make(map[string]string, 128)
	for i := 0; i < 128; i++ {
		mapping[fmt.Sprintf("%03d", i)+strings.Repeat("\x01", 125)] = strings.Repeat("\x01", 256)
	}
	params, err := json.Marshal(map[string]any{"map": mapping})
	if err != nil {
		t.Fatal(err)
	}
	if len(params) <= 256<<10 || len(params) > maxManualBindingParamsBytes {
		t.Fatalf("test params size %d", len(params))
	}
	body, err := json.Marshal(manualBindingRequest{ExpectedVersion: 2, ObjectID: "a", PointID: point, Property: "text", Op: "enumText", Params: params})
	if err != nil {
		t.Fatal(err)
	}
	if len(body) > maxManualBindingRequestBytes {
		t.Fatalf("test request size %d", len(body))
	}
	response := post(body)
	if response.Code != 200 {
		t.Fatalf("large valid enum: %d %s", response.Code, response.Body.String())
	}
	var saved struct {
		Data struct {
			VersionID string `json:"versionId"`
		} `json:"data"`
	}
	if err = json.Unmarshal(response.Body.Bytes(), &saved); err != nil || saved.Data.VersionID == "" {
		t.Fatalf("save result: %v %s", err, response.Body.String())
	}
	var sceneJSON string
	if err = db.QueryRow(`SELECT scene_json FROM screen_versions WHERE id=?`, saved.Data.VersionID).Scan(&sceneJSON); err != nil {
		t.Fatal(err)
	}
	var stored struct {
		Objects []struct {
			Bindings []struct {
				Params struct {
					Map map[string]string `json:"map"`
				} `json:"params"`
			} `json:"bindings"`
		} `json:"objects"`
	}
	if err = json.Unmarshal([]byte(sceneJSON), &stored); err != nil || len(stored.Objects[0].Bindings) != 1 || len(stored.Objects[0].Bindings[0].Params.Map) != 128 {
		t.Fatalf("mapping not preserved: %v", err)
	}
	prefix := fmt.Sprintf(`{"expectedVersion":3,"objectId":"b","pointId":"%s","property":"text","op":"enumText","params":{"map":{"x":"ok"}`, point)
	tooMuchParam := []byte(prefix + strings.Repeat(" ", maxManualBindingParamsBytes) + `}}`)
	if len(tooMuchParam) > maxManualBindingRequestBytes {
		t.Fatal("parameter test exceeds envelope")
	}
	if response = post(tooMuchParam); response.Code != 400 || !strings.Contains(response.Body.String(), "parameters exceed limit") {
		t.Fatalf("oversized params: %d %s", response.Code, response.Body.String())
	}
	tooMuchRequest := append(append([]byte{}, body...), bytes.Repeat([]byte(" "), maxManualBindingRequestBytes)...)
	if response = post(tooMuchRequest); response.Code != 400 {
		t.Fatalf("oversized request: %d %s", response.Code, response.Body.String())
	}
	var version int
	if err = db.QueryRow(`SELECT version FROM screens WHERE id=?`, screen.ID).Scan(&version); err != nil || version != 3 {
		t.Fatalf("rejected requests changed version: %d %v", version, err)
	}
}
