package transport

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"mini-scada/migrations"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	_ "modernc.org/sqlite"
)

// TestPublishedGroupVisibility exercises the authenticated management and
// runtime APIs with an isolated SQLite database, then renders the actual Vue
// RuntimeScene component using the returned scene and sample objects.
func TestPublishedGroupVisibility(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	migration, err := os.ReadFile("../../migrations/001_init.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(strings.TrimPrefix(string(migration), "\ufeff") + ";" + migrations.ScreenPublications); err != nil {
		t.Fatal(err)
	}
	const pointID = "11111111111111111111111111111111"
	const otherID = "22222222222222222222222222222222"
	if _, err = db.Exec(`INSERT INTO connections(id,name,protocol,options_json,created_ms,updated_ms) VALUES('c','sim','simulator','{}',0,0)`); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{pointID, otherID} {
		if _, err = db.Exec(`INSERT INTO points(id,connection_id,code,name,source_key,source_json,type,created_ms,updated_ms) VALUES(?,'c',?,?,?,'{}','bool',0,0)`, id, id, id, id); err != nil {
			t.Fatal(err)
		}
	}
	s := &server{db: db, attempts: map[string][]time.Time{}, values: map[string]gin.H{}}
	router := s.routes()
	call := func(method, path string, body any, cookie *http.Cookie, csrf string) *httptest.ResponseRecorder {
		encoded, e := json.Marshal(body)
		if e != nil {
			t.Fatal(e)
		}
		req := httptest.NewRequest(method, "http://localhost/api/v1"+path, bytes.NewReader(encoded))
		req.RemoteAddr = "127.0.0.1:12345"
		req.Header.Set("Content-Type", "application/json")
		if cookie != nil {
			req.AddCookie(cookie)
		}
		if csrf != "" {
			req.Header.Set("X-CSRF-Token", csrf)
		}
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		return w
	}
	creds := gin.H{"username": "admin", "password": "isolated-test-password"}
	if w := call("POST", "/auth/setup", creds, nil, ""); w.Code != 200 {
		t.Fatalf("setup: %d %s", w.Code, w.Body)
	}
	w := call("POST", "/auth/login", creds, nil, "")
	if w.Code != 200 {
		t.Fatalf("login: %d %s", w.Code, w.Body)
	}
	var login struct {
		Data struct {
			CSRF string `json:"csrfToken"`
		} `json:"data"`
	}
	if err = json.Unmarshal(w.Body.Bytes(), &login); err != nil || len(w.Result().Cookies()) == 0 {
		t.Fatalf("login response: %v", err)
	}
	cookie := w.Result().Cookies()[0]
	w = call("POST", "/screens", gin.H{"name": "Group test", "slug": "group-test", "mode": "editable"}, cookie, login.Data.CSRF)
	if w.Code != 200 {
		t.Fatalf("screen create: %d %s", w.Code, w.Body)
	}
	var created struct {
		Data struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err = json.Unmarshal(w.Body.Bytes(), &created); err != nil || created.Data.ID == "" {
		t.Fatalf("screen response: %v", err)
	}
	scene := json.RawMessage(`{"schemaVersion":1,"canvas":{"width":100,"height":100},"mode":"editable","layers":[{"id":"main"}],"assets":[],"objects":[{"id":"parent","type":"group","layerId":"main","transform":[1,0,0,1,0,0],"geometry":{"script":"remove-me"},"style":{},"bindings":[{"property":"visible","op":"bool","pointIds":["` + pointID + `"],"params":{},"badPolicy":"placeholder"}],"actions":[]},{"id":"child","type":"rect","layerId":"main","parentId":"parent","transform":[1,0,0,1,5,5],"geometry":{"width":37,"height":23},"style":{"fill":"#123456"},"bindings":[],"actions":[]}]}`)
	w = call("PUT", "/screens/"+created.Data.ID+"/draft", gin.H{"expectedVersion": 1, "scene": scene}, cookie, login.Data.CSRF)
	if w.Code != 200 {
		t.Fatalf("save: %d %s", w.Code, w.Body)
	}
	var draft struct {
		Data struct {
			VersionID string `json:"versionId"`
		} `json:"data"`
	}
	if err = json.Unmarshal(w.Body.Bytes(), &draft); err != nil || len(draft.Data.VersionID) != 32 {
		t.Fatalf("draft response: %v", err)
	}
	if w = call("POST", "/screens/"+created.Data.ID+"/publish", gin.H{"expectedVersion": 2, "confirmWarnings": true}, cookie, login.Data.CSRF); w.Code != 200 {
		t.Fatalf("publish: %d %s", w.Code, w.Body)
	}
	if w = call("GET", "/runtime/group-test/scene", nil, nil, ""); w.Code != 401 {
		t.Fatalf("anonymous scene: %d", w.Code)
	}
	w = call("GET", "/runtime/group-test/scene", nil, cookie, "")
	if w.Code != 200 || w.Header().Get("X-Scene-Version") != draft.Data.VersionID || strings.Contains(w.Body.String(), "remove-me") {
		t.Fatalf("scene: %d %s", w.Code, w.Body)
	}
	var published struct {
		Data json.RawMessage `json:"data"`
	}
	if err = json.Unmarshal(w.Body.Bytes(), &published); err != nil {
		t.Fatal(err)
	}
	getValues := func(quality string, value any) json.RawMessage {
		s.mu.Lock()
		s.values[pointID] = gin.H{"pointId": pointID, "quality": quality, "value": value}
		s.values[otherID] = gin.H{"pointId": otherID, "quality": "good", "value": true}
		s.mu.Unlock()
		w := call("GET", "/runtime/group-test/values?version="+draft.Data.VersionID+"&pointId="+otherID, nil, cookie, "")
		if w.Code != 200 || strings.Contains(w.Body.String(), otherID) {
			t.Fatalf("values: %d %s", w.Code, w.Body)
		}
		var response struct {
			Data json.RawMessage `json:"data"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil {
			t.Fatal(err)
		}
		return response.Data
	}
	fixture := gin.H{"scene": published.Data, "goodFalse": getValues("good", false), "goodTrue": getValues("good", true), "bad": getValues("bad", nil)}
	t.Run("VueRuntimeScene", func(t *testing.T) {
		node, err := exec.LookPath("node")
		if err != nil {
			t.Skip("Node.js unavailable; API assertions completed")
		}
		if _, err := os.Stat("../../web/node_modules/vite"); err != nil {
			t.Skip("web dependencies unavailable; run npm ci to enable Vue rendering")
		}
		payload, err := json.Marshal(fixture)
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, node, "tests/runtimePublishedRender.mjs")
		cmd.Dir = "../../web"
		cmd.Stdin = bytes.NewReader(payload)
		if output, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("Vue runtime rendering: %v\n%s", err, output)
		}
	})

	// A second published revision verifies that the server's binding filter
	// preserves the two color parameters and marks discarded unknown parameters.
	colorScene := json.RawMessage(`{"schemaVersion":1,"canvas":{"width":100,"height":100},"mode":"editable","layers":[{"id":"main"}],"assets":[],"objects":[{"id":"parent","type":"group","layerId":"main","transform":[1,0,0,1,0,0],"geometry":{},"style":{},"bindings":[{"property":"fill","op":"enumColor","pointIds":["` + pointID + `"],"params":{"trueColor":"#ff0000","falseColor":"#00ff00"},"badPolicy":"placeholder"}],"actions":[]},{"id":"valid","type":"rect","layerId":"main","parentId":"parent","transform":[1,0,0,1,0,0],"geometry":{"width":37,"height":23},"style":{"fill":"#123456"},"bindings":[],"actions":[]},{"id":"invalid","type":"rect","layerId":"main","parentId":"parent","transform":[1,0,0,1,40,0],"geometry":{"width":38,"height":23},"style":{"fill":"#654321"},"bindings":[{"property":"fill","op":"enumColor","pointIds":["` + pointID + `"],"params":{"trueColor":"#abcdef","falseColor":"#fedcba","invert":true},"badPolicy":"placeholder"}],"actions":[]}]}`)
	w = call("PUT", "/screens/"+created.Data.ID+"/draft", gin.H{"expectedVersion": 3, "scene": colorScene}, cookie, login.Data.CSRF)
	if w.Code != 200 {
		t.Fatalf("color draft: %d %s", w.Code, w.Body)
	}
	if err = json.Unmarshal(w.Body.Bytes(), &draft); err != nil || len(draft.Data.VersionID) != 32 {
		t.Fatalf("color draft response: %v", err)
	}
	if w = call("POST", "/screens/"+created.Data.ID+"/publish", gin.H{"expectedVersion": 4, "confirmWarnings": true}, cookie, login.Data.CSRF); w.Code != 200 {
		t.Fatalf("color publish: %d %s", w.Code, w.Body)
	}
	w = call("GET", "/runtime/group-test/scene", nil, cookie, "")
	if w.Code != 200 || w.Header().Get("X-Scene-Version") != draft.Data.VersionID || !strings.Contains(w.Body.String(), `"_unsupported":true`) || strings.Contains(w.Body.String(), `"invert"`) || !strings.Contains(w.Body.String(), `"trueColor":"#ff0000"`) || !strings.Contains(w.Body.String(), `"falseColor":"#00ff00"`) {
		t.Fatalf("color runtime filter: %d %s", w.Code, w.Body)
	}
	if err = json.Unmarshal(w.Body.Bytes(), &published); err != nil {
		t.Fatal(err)
	}
	colorFixture := gin.H{"scene": published.Data, "goodFalse": getValues("good", false), "goodTrue": getValues("good", true), "bad": getValues("bad", nil)}
	t.Run("VueRuntimeColor", func(t *testing.T) {
		node, err := exec.LookPath("node")
		if err != nil {
			t.Skip("Node.js unavailable; API assertions completed")
		}
		if _, err := os.Stat("../../web/node_modules/vite"); err != nil {
			t.Skip("web dependencies unavailable; run npm ci to enable Vue rendering")
		}
		payload, err := json.Marshal(colorFixture)
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, node, "tests/runtimeColorPublishedRender.mjs")
		cmd.Dir = "../../web"
		cmd.Stdin = bytes.NewReader(payload)
		if output, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("Vue color rendering: %v\n%s", err, output)
		}
	})

	// Round-trip text parameters through save, publication, runtime filtering,
	// sampled values and the production frontend model and drawing adapter.
	textScene := json.RawMessage(`{"schemaVersion":1,"canvas":{"width":100,"height":100},"mode":"editable","layers":[{"id":"main"}],"assets":[],"objects":[{"id":"number","type":"text","layerId":"main","transform":[1,0,0,1,0,0],"geometry":{"text":"original"},"style":{"fontSize":17},"bindings":[{"id":"b1","property":"text","op":"formatNumber","pointIds":["` + pointID + `"],"params":{"decimals":2,"suffix":" MPa"},"badPolicy":"placeholder"}],"actions":[]},{"id":"enum","type":"text","layerId":"main","transform":[1,0,0,1,0,20],"geometry":{"text":"original"},"style":{"fontSize":18},"bindings":[{"property":"text","op":"enumText","pointIds":["` + pointID + `"],"params":{"map":{"1.25":"运行"}},"badPolicy":"placeholder"}],"actions":[]},{"id":"unsafe","type":"text","layerId":"main","transform":[1,0,0,1,0,40],"geometry":{"text":"original"},"style":{"fontSize":19},"bindings":[{"property":"text","op":"enumText","pointIds":["` + pointID + `"],"params":{"map":{"1.25":"valid","bad":{"script":"secret-script"}}},"badPolicy":"placeholder"}],"actions":[]}]}`)
	w = call("PUT", "/screens/"+created.Data.ID+"/draft", gin.H{"expectedVersion": 5, "scene": textScene}, cookie, login.Data.CSRF)
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &draft) != nil {
		t.Fatalf("text draft: %d %s", w.Code, w.Body)
	}
	if w = call("POST", "/screens/"+created.Data.ID+"/publish", gin.H{"expectedVersion": 6, "confirmWarnings": true}, cookie, login.Data.CSRF); w.Code != 200 {
		t.Fatalf("text publish: %d %s", w.Code, w.Body)
	}
	w = call("GET", "/runtime/group-test/scene", nil, cookie, "")
	if w.Code != 200 || w.Header().Get("X-Scene-Version") != draft.Data.VersionID || !strings.Contains(w.Body.String(), `"decimals":2`) || !strings.Contains(w.Body.String(), `"suffix":" MPa"`) || !strings.Contains(w.Body.String(), `"1.25":"运行"`) || !strings.Contains(w.Body.String(), `"id":"b1"`) || !strings.Contains(w.Body.String(), `"_unsupported":true`) || strings.Contains(w.Body.String(), "secret-script") {
		t.Fatalf("text runtime filter: %d %s", w.Code, w.Body)
	}
	if err = json.Unmarshal(w.Body.Bytes(), &published); err != nil {
		t.Fatal(err)
	}
	textFixture := gin.H{"scene": published.Data, "good": getValues("good", 1.25), "bad": getValues("bad", 1.25), "stale": getValues("stale", 1.25)}
	t.Run("VueRuntimeText", func(t *testing.T) {
		node, err := exec.LookPath("node")
		if err != nil {
			t.Skip("Node.js unavailable; API assertions completed")
		}
		payload, err := json.Marshal(textFixture)
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, node, "tests/runtimeTextPublishedRender.mjs")
		cmd.Dir = "../../web"
		cmd.Stdin = bytes.NewReader(payload)
		if output, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("runtime text rendering: %v\n%s", err, output)
		}
	})

	rangeScene := json.RawMessage(`{"schemaVersion":1,"canvas":{"width":100,"height":100},"mode":"editable","layers":[{"id":"main"}],"assets":[],"objects":[{"id":"valid","type":"rect","layerId":"main","transform":[1,0,0,1,0,0],"geometry":{"width":37,"height":23},"style":{"fill":"#123456"},"bindings":[{"property":"fill","op":"rangeColor","pointIds":["` + pointID + `"],"params":{"ranges":[{"min":0,"max":20,"color":"#ff0000"},{"min":10,"max":30,"color":"#00ff00"}],"defaultColor":"#ffffff","unknownColor":"#777777"},"badPolicy":"placeholder"}],"actions":[]},{"id":"unsafe","type":"rect","layerId":"main","transform":[1,0,0,1,40,0],"geometry":{"width":38,"height":23},"style":{"fill":"#654321"},"bindings":[{"property":"fill","op":"rangeColor","pointIds":["` + pointID + `"],"params":{"ranges":[{"min":0,"max":20,"color":"#ff0000","script":"secret-range"}],"defaultColor":"#ffffff","unknownColor":"#777777"},"badPolicy":"placeholder"}],"actions":[]}]}`)
	w = call("PUT", "/screens/"+created.Data.ID+"/draft", gin.H{"expectedVersion": 7, "scene": rangeScene}, cookie, login.Data.CSRF)
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &draft) != nil {
		t.Fatalf("range draft: %d %s", w.Code, w.Body)
	}
	if w = call("POST", "/screens/"+created.Data.ID+"/publish", gin.H{"expectedVersion": 8, "confirmWarnings": true}, cookie, login.Data.CSRF); w.Code != 200 {
		t.Fatalf("range publish: %d %s", w.Code, w.Body)
	}
	w = call("GET", "/runtime/group-test/scene", nil, cookie, "")
	if w.Code != 200 || w.Header().Get("X-Scene-Version") != draft.Data.VersionID || !strings.Contains(w.Body.String(), `"defaultColor":"#ffffff"`) || !strings.Contains(w.Body.String(), `"unknownColor":"#777777"`) || !strings.Contains(w.Body.String(), `"min":10`) || !strings.Contains(w.Body.String(), `"max":30`) || !strings.Contains(w.Body.String(), `"_unsupported":true`) || strings.Contains(w.Body.String(), "secret-range") {
		t.Fatalf("range runtime filter: %d %s", w.Code, w.Body)
	}
	if err = json.Unmarshal(w.Body.Bytes(), &published); err != nil {
		t.Fatal(err)
	}
	rangeFixture := gin.H{"scene": published.Data, "overlap": getValues("good", 10), "next": getValues("good", 20), "outside": getValues("good", 30), "bad": getValues("bad", 10), "stale": getValues("stale", 10)}
	t.Run("VueRuntimeRangeColor", func(t *testing.T) {
		node, err := exec.LookPath("node")
		if err != nil {
			t.Skip("Node.js unavailable; API assertions completed")
		}
		payload, err := json.Marshal(rangeFixture)
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, node, "tests/runtimeRangePublishedRender.mjs")
		cmd.Dir = "../../web"
		cmd.Stdin = bytes.NewReader(payload)
		if output, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("runtime range rendering: %v\n%s", err, output)
		}
	})
}
