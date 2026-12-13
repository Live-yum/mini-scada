package scada

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/gin-gonic/gin"
	"mini-scada/internal/assets"
)

func TestManualBindingRemoveKeepsPublishedResourcesAndOtherBindings(t *testing.T) {
	db, err := sql.Open("sqlite", "file:remove-binding?mode=memory&cache=shared&_pragma=foreign_keys(1)")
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
	// Retain the test directory under the current no-cleanup constraint; each
	// invocation leaves a new isolated directory for later inspection.
	dir, err := os.MkdirTemp("", "mini-scada-binding-remove-")
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("isolated resource test directory retained: %s", dir)
	root := filepath.Join(dir, "assets")
	makeImage := func(c color.NRGBA) assets.Image {
		var b bytes.Buffer
		img := image.NewNRGBA(image.Rect(0, 0, 2, 2))
		img.SetNRGBA(0, 0, c)
		if e := png.Encode(&b, img); e != nil {
			t.Fatal(e)
		}
		v, e := assets.StoreImage(root, b.Bytes())
		if e != nil {
			t.Fatal(e)
		}
		return v
	}
	imageAsset := makeImage(color.NRGBA{R: 255, A: 255})
	preview := makeImage(color.NRGBA{B: 255, A: 255})
	point := strings.Repeat("a", 32)
	if _, err = db.Exec(`INSERT INTO connections(id,name,protocol,options_json,created_ms,updated_ms) VALUES('c','c','simulator','{}',0,0); INSERT INTO points(id,connection_id,code,name,source_key,source_json,type,created_ms,updated_ms) VALUES(?,'c','p','p','p','{}','bool',0,0)`, point); err != nil {
		t.Fatal(err)
	}
	s := Service{DB: db, AssetRoot: root}
	screen, err := s.Create("remove", "remove", "editable")
	if err != nil {
		t.Fatal(err)
	}
	raw := []byte(fmt.Sprintf(`{"schemaVersion":1,"canvas":{"width":100,"height":100},"mode":"editable","layers":[{"id":"main"}],"assets":[{"hash":"%s","mime":"image/png","kind":"image"}],"extension":{"unchanged":true},"objects":[{"id":"a","type":"rect","layerId":"main","transform":[1,0,0,1,0,0],"geometry":{},"style":{},"bindings":[{"property":"visible","op":"bool","pointIds":["%s"]},{"property":"fill","op":"enumColor","pointIds":["%s"],"params":{"trueColor":"#00aa00","falseColor":"#cc0000","unknownColor":"#777777"}}],"actions":[]},{"id":"img","type":"image","layerId":"main","transform":[1,0,0,1,0,0],"geometry":{"width":2,"height":2,"assetHash":"%s"},"style":{},"bindings":[],"actions":[]}]}`, imageAsset.Hash, point, point, imageAsset.Hash))
	original, err := s.SaveDraftWithPreviews(screen.ID, 1, raw, []assets.Image{preview})
	if err != nil {
		t.Fatal(err)
	}
	if err = s.Publish(screen.ID, 2); err != nil {
		t.Fatal(err)
	}
	request := removeBindingRequest{ExpectedVersion: 3, ObjectID: "a", Property: "visible"}
	newVersion, err := s.RemoveManualBinding(screen.ID, request)
	if err != nil {
		t.Fatal(err)
	}
	_, published, err := s.PublishedVersion("remove")
	if err != nil || published != original {
		t.Fatalf("published changed %s %v", published, err)
	}
	var encoded string
	if err = db.QueryRow(`SELECT scene_json FROM screen_versions WHERE id=?`, newVersion).Scan(&encoded); err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Extension map[string]any `json:"extension"`
		Objects   []struct {
			Bindings []struct {
				Property string `json:"property"`
			} `json:"bindings"`
		} `json:"objects"`
	}
	if err = json.Unmarshal([]byte(encoded), &doc); err != nil || doc.Extension["unchanged"] != true || len(doc.Objects[0].Bindings) != 1 || doc.Objects[0].Bindings[0].Property != "fill" {
		t.Fatalf("other data changed: %v %s", err, encoded)
	}
	var refs, imgs int
	if err = db.QueryRow(`SELECT count(*) FROM version_bindings WHERE version_id=? AND object_id='a' AND property='fill' AND point_id=?`, newVersion, point).Scan(&refs); err != nil || refs != 1 {
		t.Fatalf("remaining reference %d %v", refs, err)
	}
	if err = db.QueryRow(`SELECT count(*) FROM version_assets WHERE version_id=?`, newVersion).Scan(&imgs); err != nil || imgs != 2 {
		t.Fatalf("image or preview lost %d %v", imgs, err)
	}
	if _, err = s.RemoveManualBinding(screen.ID, request); !errors.Is(err, ErrConflict) {
		t.Fatalf("stale version accepted: %v", err)
	}
	request.ExpectedVersion = 4
	request.Property = "fill"
	if _, err = db.Exec(`CREATE TRIGGER fail_removal BEFORE INSERT ON screen_versions BEGIN SELECT RAISE(ABORT,'forced failure'); END`); err != nil {
		t.Fatal(err)
	}
	if _, err = s.RemoveManualBinding(screen.ID, request); err == nil {
		t.Fatal("failed transaction succeeded")
	}
	var version, total int
	if err = db.QueryRow(`SELECT version FROM screens WHERE id=?`, screen.ID).Scan(&version); err != nil || version != 4 {
		t.Fatalf("version changed on failure: %d %v", version, err)
	}
	if err = db.QueryRow(`SELECT count(*) FROM screen_versions WHERE screen_id=?`, screen.ID).Scan(&total); err != nil || total != 2 {
		t.Fatalf("partial revision: %d %v", total, err)
	}
}

func TestRemovalRejectsUnknownOrAmbiguousBindings(t *testing.T) {
	point := strings.Repeat("a", 32)
	cases := []struct {
		name, raw, property, typ, geometry string
		ok                                 bool
	}{
		{"legacy colors", `{"property":"fill","op":"enumColor","pointIds":["` + point + `"],"params":{"trueColor":"#aaaabb","falseColor":"#aaaabb"}}`, "fill", "rect", `{}`, true},
		{"value identity", `{"property":"value","op":"identity","pointIds":["` + point + `"]}`, "value", "text", `{}`, true},
		{"parent colors", `{"property":"fill","op":"enumColor","pointIds":["` + point + `"],"params":{"trueColor":"#00aa00","falseColor":"#cc0000","unknownColor":"#777777"}}`, "fill", "group", `{}`, true},
		{"unknown field", `{"property":"visible","op":"bool","pointIds":["` + point + `"],"script":"x"}`, "visible", "rect", `{}`, false},
		{"duplicate key", `{"property":"visible","op":"bool","op":"bool","pointIds":["` + point + `"]}`, "visible", "rect", `{}`, false},
		{"duplicate nested", `{"property":"text","op":"enumText","pointIds":["` + point + `"],"params":{"map":{"x":"on","x":"off"}}}`, "text", "text", `{}`, false},
		{"unknown policy", `{"property":"visible","op":"bool","pointIds":["` + point + `"],"badPolicy":"lastGood"}`, "visible", "rect", `{}`, false},
		{"multiple points", `{"property":"visible","op":"bool","pointIds":["` + point + `","` + point + `"]}`, "visible", "rect", `{}`, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := removableBinding(json.RawMessage(tc.raw), tc.property, tc.typ, json.RawMessage(tc.geometry))
			if (err == nil) != tc.ok {
				t.Fatalf("unexpected result %v", err)
			}
		})
	}
}

func TestManualRemovalHTTPRejectsMalformedAndUnauthorized(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	group := r.Group("/api/v1")
	group.Use(func(c *gin.Context) {
		if c.GetHeader("X-Test-Auth") != "yes" {
			c.AbortWithStatus(401)
			return
		}
		c.Next()
	})
	registerManualRemovals(group, Service{})
	path := "/api/v1/screens/" + strings.Repeat("a", 32) + "/bindings/remove"
	call := func(body string, auth bool) int {
		req := httptest.NewRequest("POST", path, strings.NewReader(body))
		if auth {
			req.Header.Set("X-Test-Auth", "yes")
		}
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		return w.Code
	}
	body := `{"expectedVersion":1,"objectId":"a","property":"fill"}`
	if code := call(body, false); code != 401 {
		t.Fatalf("unauthenticated: %d", code)
	}
	for _, body := range []string{`{"expectedVersion":1,"objectId":"a","property":"fill","extra":true}`, `{"expectedVersion":1,"expectedVersion":2,"objectId":"a","property":"fill"}`, `{"expectedVersion":1,"objectId":"a","property":"fill"}` + strings.Repeat(" ", 4097)} {
		if code := call(body, true); code != 400 {
			t.Fatalf("invalid request: %d", code)
		}
	}
}

func TestRemovalRejectsAmbiguityInSavedDraft(t *testing.T) {
	db, err := sql.Open("sqlite", "file:remove-ambiguity?mode=memory&cache=shared&_pragma=foreign_keys(1)")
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
	cases := []string{
		fmt.Sprintf(`[{"property":"text","op":"identity","pointIds":["%s"]},{"property":"value","op":"identity","pointIds":["%s"]}]`, point, point),
		fmt.Sprintf(`[{"property":"text","op":"identity","pointIds":["%s"],"script":"unknown"}]`, point),
		fmt.Sprintf(`[{"property":"text","op":"enumText","pointIds":["%s"],"params":{"map":{"x":"on","x":"off"}}}]`, point),
	}
	for i, bindings := range cases {
		screen, err := s.Create(fmt.Sprintf("ambiguous-%d", i), fmt.Sprintf("ambiguous-%d", i), "editable")
		if err != nil {
			t.Fatal(err)
		}
		raw := []byte(fmt.Sprintf(`{"schemaVersion":1,"canvas":{"width":10,"height":10},"mode":"editable","layers":[{"id":"main"}],"assets":[],"objects":[{"id":"a","type":"text","layerId":"main","transform":[1,0,0,1,0,0],"geometry":{},"style":{},"bindings":%s,"actions":[]}]}`, bindings))
		if _, err = s.SaveDraft(screen.ID, 1, raw); err != nil {
			t.Fatalf("fixture %d: %v", i, err)
		}
		if _, err = s.RemoveManualBinding(screen.ID, removeBindingRequest{ExpectedVersion: 2, ObjectID: "a", Property: "text"}); err == nil {
			t.Fatalf("ambiguous binding %d removed", i)
		}
		var version int
		if err = db.QueryRow(`SELECT version FROM screens WHERE id=?`, screen.ID).Scan(&version); err != nil || version != 2 {
			t.Fatalf("case %d changed version: %d %v", i, version, err)
		}
	}
}

func TestConcurrentRemovalOnlyOneVersionWins(t *testing.T) {
	db, err := sql.Open("sqlite", "file:remove-concurrent?mode=memory&cache=shared&_pragma=foreign_keys(1)")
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
	if _, err = db.Exec(`INSERT INTO connections(id,name,protocol,options_json,created_ms,updated_ms) VALUES('c','c','simulator','{}',0,0); INSERT INTO points(id,connection_id,code,name,source_key,source_json,type,created_ms,updated_ms) VALUES(?,'c','p','p','p','{}','bool',0,0)`, point); err != nil {
		t.Fatal(err)
	}
	s := Service{DB: db}
	screen, err := s.Create("concurrent", "concurrent", "editable")
	if err != nil {
		t.Fatal(err)
	}
	raw := []byte(fmt.Sprintf(`{"schemaVersion":1,"canvas":{"width":10,"height":10},"mode":"editable","layers":[{"id":"main"}],"assets":[],"objects":[{"id":"a","type":"rect","layerId":"main","transform":[1,0,0,1,0,0],"geometry":{},"style":{},"bindings":[{"property":"visible","op":"bool","pointIds":["%s"]}],"actions":[]}]}`, point))
	if _, err = s.SaveDraft(screen.ID, 1, raw); err != nil {
		t.Fatal(err)
	}
	start := make(chan struct{})
	results := make(chan error, 2)
	var wg sync.WaitGroup
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			_, err := s.RemoveManualBinding(screen.ID, removeBindingRequest{ExpectedVersion: 2, ObjectID: "a", Property: "visible"})
			results <- err
		}()
	}
	close(start)
	wg.Wait()
	close(results)
	wins, conflicts := 0, 0
	for err := range results {
		if err == nil {
			wins++
		} else if errors.Is(err, ErrConflict) {
			conflicts++
		} else {
			t.Fatalf("unexpected concurrent error: %v", err)
		}
	}
	if wins != 1 || conflicts != 1 {
		t.Fatalf("wins %d conflicts %d", wins, conflicts)
	}
	var version, total int
	if err = db.QueryRow(`SELECT version FROM screens WHERE id=?`, screen.ID).Scan(&version); err != nil || version != 3 {
		t.Fatalf("version %d: %v", version, err)
	}
	if err = db.QueryRow(`SELECT count(*) FROM screen_versions WHERE screen_id=?`, screen.ID).Scan(&total); err != nil || total != 2 {
		t.Fatalf("versions %d: %v", total, err)
	}
}
