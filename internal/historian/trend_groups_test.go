package historian

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"mini-scada/internal/storage"
)

func TestTrendGroupsPersistAndRejectStaleOrInvalidUpdates(t *testing.T) {
	db, err := storage.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	connectionID, pointID := strings.Repeat("a", 32), strings.Repeat("b", 32)
	_, err = db.Exec(`INSERT INTO connections(id,name,protocol,options_json,created_ms,updated_ms) VALUES(?, '连接', 'simulator', '{}', 1, 1)`, connectionID)
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec(`INSERT INTO points(id,connection_id,code,name,source_key,source_json,type,created_ms,updated_ms) VALUES(?,?,'P1','温度','s1','{}','float64',1,1)`, pointID, connectionID)
	if err != nil {
		t.Fatal(err)
	}
	gin.SetMode(gin.TestMode)
	router := gin.New()
	RegisterTrendGroups(router.Group("/api/v1"), db)
	call := func(method, path string, body any) *httptest.ResponseRecorder {
		t.Helper()
		b, _ := json.Marshal(body)
		r := httptest.NewRequest(method, path, bytes.NewReader(b))
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		router.ServeHTTP(w, r)
		return w
	}
	created := call("POST", "/api/v1/trend-groups", map[string]any{"name": "锅炉趋势", "description": "测试"})
	if created.Code != 200 {
		t.Fatal(created.Body)
	}
	var envelope struct {
		Data trendGroup `json:"data"`
	}
	if err = json.Unmarshal(created.Body.Bytes(), &envelope); err != nil {
		t.Fatal(err)
	}
	g := envelope.Data
	if !trendID.MatchString(g.ID) || g.Version != 1 {
		t.Fatalf("created: %+v", g)
	}
	path := "/api/v1/trend-groups/" + g.ID
	updated := call("PUT", path, map[string]any{"name": "锅炉趋势", "description": "测试", "expectedVersion": 1, "pointIds": []string{pointID}})
	if updated.Code != 200 {
		t.Fatal(updated.Body)
	}
	if err = json.Unmarshal(updated.Body.Bytes(), &envelope); err != nil {
		t.Fatal(err)
	}
	if envelope.Data.Version != 2 || len(envelope.Data.Points) != 1 || envelope.Data.Points[0].Name != "温度" {
		t.Fatalf("updated: %+v", envelope.Data)
	}
	for _, v := range []struct {
		body   any
		status int
	}{
		{map[string]any{"name": "覆盖", "expectedVersion": 1, "pointIds": []string{}}, 409},
		{map[string]any{"name": "覆盖", "expectedVersion": 2, "pointIds": []string{pointID, pointID}}, 400},
		{map[string]any{"name": "覆盖", "expectedVersion": 2, "pointIds": []string{strings.Repeat("f", 32)}}, 400},
	} {
		response := call("PUT", path, v.body)
		if response.Code != v.status {
			t.Fatalf("status %d expected %d: %s", response.Code, v.status, response.Body)
		}
	}
	_, err = db.Exec("UPDATE points SET name='新名称',archived=1 WHERE id=?", pointID)
	if err != nil {
		t.Fatal(err)
	}
	got := call("GET", path, nil)
	if got.Code != 200 {
		t.Fatal(got.Body)
	}
	_ = json.Unmarshal(got.Body.Bytes(), &envelope)
	if envelope.Data.Version != 2 || envelope.Data.Name != "锅炉趋势" || len(envelope.Data.Points) != 1 || envelope.Data.Points[0].Name != "新名称" || !envelope.Data.Points[0].Archived {
		t.Fatalf("persisted: %+v", envelope.Data)
	}
	if response := call("DELETE", path, map[string]any{"expectedVersion": 1}); response.Code != 409 {
		t.Fatal(response.Code, response.Body)
	}
	if response := call("DELETE", path, map[string]any{"expectedVersion": 2}); response.Code != http.StatusOK {
		t.Fatal(response.Code, response.Body)
	}
	if response := call("GET", path, nil); response.Code != 404 {
		t.Fatal(response.Code, response.Body)
	}
}
