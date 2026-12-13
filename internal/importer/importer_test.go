package importer

import (
	"archive/zip"
	"bytes"
	"database/sql"
	"encoding/json"
	"mime/multipart"
	"mini-scada/internal/scada"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

func TestHTTypedIDsAndCycle(t *testing.T) {
	raw := []byte(`{"v":"1","d":[{"c":"ht.Data","i":1},{"c":"ht.Node","i":"1","p":{"parent":{"__i":1}}}]}`)
	out, e := ConvertHT(raw, 100, 100, "editable")
	if e != nil {
		t.Fatal(e)
	}
	if out.ObjectCount != 2 || len(out.Diagnostics) != 1 {
		t.Fatalf("unexpected report %+v", out)
	}
	for _, bad := range []string{`{"v":"1","d":[{"c":"ht.Data","i":1},{"c":"ht.Data","i":1}]}`, `{"v":"1","d":[{"c":"ht.Data","i":1,"p":{"parent":{"__i":1}}}]}`, `{"v":"1","d":[{"c":"ht.Data","i":1,"p":{"parent":{"__i":2}}}]}`} {
		if _, e = ConvertHT([]byte(bad), 100, 100, "editable"); e == nil {
			t.Fatalf("accepted %s", bad)
		}
	}
}

func TestMapCommonGeometry(t *testing.T) {
	raw := []byte(`{"v":"1","d":[{"c":"ht.Node","i":1,"p":{"position":{"x":50,"y":40},"width":80,"height":40},"s":{"shape":"rect","shape.background":"#aabbcc"}},{"c":"ht.Text","i":2,"p":{"position":{"x":30,"y":10},"width":20,"height":10},"s":{"text":"温度","text.font":"18px Arial","text.color":"#000000"}},{"c":"ht.Shape","i":3,"p":{"points":{"__a":[{"x":10,"y":20},{"x":90,"y":20}]},"width":80,"height":0,"position":{"x":50,"y":20}},"s":{"shape.border.width":1,"shape.border.color":"#ffffff"}}]}`)
	r, e := ConvertHT(raw, 100, 100, "editable")
	if e != nil {
		t.Fatal(e)
	}
	var scene struct {
		Objects []struct {
			Type      string         `json:"type"`
			Geometry  map[string]any `json:"geometry"`
			Style     map[string]any `json:"style"`
			Transform []float64      `json:"transform"`
		} `json:"objects"`
	}
	if e = json.Unmarshal(r.Scene, &scene); e != nil {
		t.Fatal(e)
	}
	if scene.Objects[0].Type != "rect" || scene.Objects[0].Transform[4] != 10 || scene.Objects[0].Style["fill"] != "#aabbcc" || scene.Objects[1].Type != "text" || scene.Objects[1].Geometry["text"] != "温度" || scene.Objects[2].Type != "polyline" || scene.Objects[2].Transform[4] != 0 {
		t.Fatalf("unexpected scene: %s", r.Scene)
	}
}

func makeZIP(t *testing.T, name, content string) []byte {
	t.Helper()
	var b bytes.Buffer
	w := zip.NewWriter(&b)
	f, e := w.Create(name)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = f.Write([]byte(content)); e != nil {
		t.Fatal(e)
	}
	if e = w.Close(); e != nil {
		t.Fatal(e)
	}
	return b.Bytes()
}
func TestZIPSecurity(t *testing.T) {
	for _, name := range []string{"../escape.json", "C:/escape.json", "a\\b.json", "/absolute.json"} {
		if _, e := ReadZIP(makeZIP(t, name, "{}"), "editable"); e == nil {
			t.Fatalf("accepted %q", name)
		}
	}
	raw := `{"v":"1","d":[{"c":"ht.Node","i":1,"p":{"name":"背景","width":100,"height":50}}]}`
	r, e := ReadZIP(makeZIP(t, "storage/displays/a/test.json", raw), "editable")
	if e != nil {
		t.Fatal(e)
	}
	if len(r.Screens) != 1 || !strings.Contains(string(r.Screens[0].Result.Scene), `"placeholder"`) {
		t.Fatal("missing screen placeholder")
	}
}

func TestPreviewRoute(t *testing.T) {
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	file, e := form.CreateFormFile("file", "example.json")
	if e != nil {
		t.Fatal(e)
	}
	_, _ = file.Write([]byte(`{"v":"1","d":[]}`))
	_ = form.WriteField("width", "100")
	_ = form.WriteField("height", "50")
	_ = form.Close()
	gin.SetMode(gin.TestMode)
	router := gin.New()
	RegisterPreview(router.Group("/api/v1"))
	request := httptest.NewRequest("POST", "/api/v1/imports/preview", &body)
	request.Header.Set("Content-Type", form.FormDataContentType())
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)
	if response.Code != 200 || !strings.Contains(response.Body.String(), `"objectCount":0`) {
		t.Fatalf("preview: %d %s", response.Code, response.Body)
	}
}

func TestCommitZIPCreatesVersionAndScopedPreview(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("MINISCADA_DATA", dir)
	db, e := sql.Open("sqlite", "file:import-commit?mode=memory&cache=shared&_pragma=foreign_keys(1)")
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	migration, e := os.ReadFile("../../migrations/001_init.sql")
	if e != nil {
		t.Fatal(e)
	}
	if _, e = db.Exec(strings.TrimPrefix(string(migration), "\ufeff")); e != nil {
		t.Fatal(e)
	}
	svc := scada.Service{DB: db, AssetRoot: filepath.Join(dir, "assets")}
	screen, e := svc.Create("测试", "test", "editable")
	if e != nil {
		t.Fatal(e)
	}
	var raw bytes.Buffer
	z := zip.NewWriter(&raw)
	f, _ := z.Create("storage/displays/root/demo.json")
	_, _ = f.Write([]byte(`{"v":"1","d":[{"c":"ht.Node","i":1,"p":{"name":"背景","width":2,"height":2},"s":{"shape":"rect"}}]}`))
	f, _ = z.Create("storage/displays/root/demo.png")
	_, _ = f.Write(fixturePNG(t))
	if e = z.Close(); e != nil {
		t.Fatal(e)
	}
	gin.SetMode(gin.TestMode)
	router := gin.New()
	group := router.Group("/api/v1")
	group.Use(func(c *gin.Context) {
		if c.GetHeader("X-Test-Auth") != "yes" {
			c.AbortWithStatus(401)
			return
		}
		c.Next()
	})
	RegisterCommit(group, db, filepath.Join(dir, "assets"))
	scada.RegisterAdmin(group, db)
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	part, _ := form.CreateFormFile("file", "sample.zip")
	_, _ = part.Write(raw.Bytes())
	_ = form.WriteField("expectedVersion", "1")
	_ = form.Close()
	req := httptest.NewRequest("POST", "/api/v1/screens/"+screen.ID+"/import-zip", &body)
	req.Header.Set("Content-Type", form.FormDataContentType())
	req.Header.Set("X-Test-Auth", "yes")
	res := httptest.NewRecorder()
	router.ServeHTTP(res, req)
	if res.Code != 200 || !strings.Contains(res.Body.String(), `"previewAttached":true`) {
		t.Fatalf("commit: %d %s", res.Code, res.Body)
	}
	request := httptest.NewRequest("GET", "/api/v1/screens/"+screen.ID+"/preview", nil)
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)
	if response.Code != 401 {
		t.Fatalf("anonymous: %d", response.Code)
	}
	request = httptest.NewRequest("GET", "/api/v1/screens/"+screen.ID+"/preview", nil)
	request.Header.Set("X-Test-Auth", "yes")
	response = httptest.NewRecorder()
	router.ServeHTTP(response, request)
	if response.Code != 200 || response.Header().Get("Content-Type") != "image/png" {
		t.Fatalf("preview %d %s", response.Code, response.Body)
	}
	var n int
	if e = db.QueryRow("SELECT count(*) FROM version_assets WHERE kind='preview'").Scan(&n); e != nil || n != 1 {
		t.Fatalf("references %d %v", n, e)
	}
}

func TestDualLayerHTCanvas(t *testing.T) {
	const doc = `{"v":"1","d":[{"c":"ht.Node","i":1,"p":{"layer":"可编辑图元","width":320,"height":180,"position":{"x":160,"y":90}},"s":{"shape":"rect"}},{"c":"ht.Node","i":2,"p":{"layer":"PNG显示","width":320,"height":180,"position":{"x":160,"y":90},"image":"data:image/png;base64,AA=="}}]}`
	result, err := ConvertHT([]byte(doc), 0, 0, "editable")
	if err != nil || len(result.Diagnostics) == 0 || result.Diagnostics[0].Code != "CANVAS_INFERRED_FROM_OVERLAY" {
		t.Fatalf("inferred canvas: %v %+v", err, result.Diagnostics)
	}
	for _, raw := range []string{strings.Replace(doc, `"x":160`, `"x":161`, 1), strings.Replace(doc, "PNG显示", "其他", 1)} {
		if _, err := ConvertHT([]byte(raw), 0, 0, "editable"); err == nil {
			t.Error("unexpected inferred extent")
		}
	}
	if _, err := ConvertHT([]byte(doc), 300, 0, "editable"); err == nil {
		t.Error("overrode explicit width")
	}
}
