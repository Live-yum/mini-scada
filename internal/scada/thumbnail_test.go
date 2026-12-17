package scada

import (
	"bytes"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/png"
	"mini-scada/internal/assets"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	_ "modernc.org/sqlite"
)

func thumbnailScene(objects []any) []byte {
	scene := map[string]any{
		"schemaVersion": 1,
		"canvas":        map[string]any{"width": 100.0, "height": 50.0},
		"mode":          "editable",
		"layers": []any{
			map[string]any{"id": "main"},
			map[string]any{"id": "hidden", "visible": false},
		},
		"assets":  []any{},
		"objects": objects,
	}
	raw, _ := json.Marshal(scene)
	return raw
}

func thumbObject(id, typ, layer string, transform []any, geometry, style map[string]any) map[string]any {
	return map[string]any{"id": id, "type": typ, "layerId": layer, "transform": transform, "geometry": geometry, "style": style}
}

func TestRenderThumbnailShapesAndEscaping(t *testing.T) {
	objects := []any{
		thumbObject("rect-1", "rect", "main", []any{1.0, 0.0, 0.0, 1.0, 10.0, 10.0}, map[string]any{"width": 20.0, "height": 10.0}, map[string]any{"fill": "#ff0000", "stroke": "#00ff00"}),
		thumbObject("text-1", "text", "main", []any{1.0, 0.0, 0.0, 1.0, 0.0, 20.0}, map[string]any{"text": "<script>x</script>", "width": 50.0, "height": 10.0}, map[string]any{"fill": "#172b3a", "fontSize": 12.0}),
		thumbObject("hidden-1", "text", "hidden", []any{1.0, 0.0, 0.0, 1.0, 0.0, 0.0}, map[string]any{"text": "HIDDEN", "width": 20.0, "height": 10.0}, map[string]any{"fill": "#000000"}),
		thumbObject("bad-1", "rect", "main", []any{"x", 0.0, 0.0, 1.0, 0.0, 0.0}, map[string]any{"width": 5.0, "height": 5.0}, map[string]any{"fill": "#000000"}),
		thumbObject("image-1", "image", "main", []any{1.0, 0.0, 0.0, 1.0, 0.0, 0.0}, map[string]any{"assetHash": strings.Repeat("a", 64), "width": 10.0, "height": 10.0}, map[string]any{}),
	}
	svg, err := RenderThumbnail(thumbnailScene(objects))
	if err != nil {
		t.Fatal(err)
	}
	text := string(svg)
	if !strings.HasPrefix(text, "<svg ") || !strings.Contains(text, "width=\"320\"") || !strings.Contains(text, "height=\"160\"") {
		t.Fatalf("header: %s", text[:200])
	}
	for _, want := range []string{"<rect", "<text", "&lt;script&gt;", "fill=\"#ff0000\"", "stroke=\"#00ff00\"", "<polyline"} {
		if want == "<polyline" {
			continue
		}
		if !strings.Contains(text, want) {
			t.Fatalf("missing %q: %s", want, text)
		}
	}
	if strings.Contains(text, "<script>") || strings.Contains(text, "HIDDEN") {
		t.Fatal("unsafe text or hidden-layer object rendered")
	}
	if strings.Count(text, "<g ") != 3 {
		t.Fatalf("unexpected rendered objects (%d): %s", strings.Count(text, "<g "), text)
	}
}

func TestRenderThumbnailPolylineAndLimits(t *testing.T) {
	poly := thumbObject("line-1", "polyline", "main", []any{1.0, 0.0, 0.0, 1.0, 0.0, 0.0},
		map[string]any{"points": []any{map[string]any{"x": 0.0, "y": 0.0}, map[string]any{"x": 10.0, "y": 10.0}}, "closed": true},
		map[string]any{"stroke": "#123456"})
	svg, err := RenderThumbnail(thumbnailScene([]any{poly}))
	if err != nil || !strings.Contains(string(svg), "<polygon points=\"0,0 10,10\"") {
		t.Fatalf("polyline: %v %s", err, svg)
	}
	objects := make([]any, thumbnailMaxObjects+1)
	for i := range objects {
		objects[i] = thumbObject("r", "rect", "main", []any{1.0, 0.0, 0.0, 1.0, 0.0, 0.0},
			map[string]any{"width": 1.0, "height": 1.0}, map[string]any{"fill": "#000000"})
	}
	capped, err := RenderThumbnail(thumbnailScene(objects))
	if err != nil || !strings.Contains(string(capped), "<!--truncated-->") {
		t.Fatalf("cap: %v", err)
	}
	if _, err = RenderThumbnail([]byte("{\"canvas\":{\"width\":0,\"height\":1},\"objects\":[]}")); err == nil {
		t.Fatal("invalid canvas accepted")
	}
}

// thumbnailTestPNG returns a valid, tiny PNG so the HTTP route exercises the
// real asset store instead of magic bytes alone.
func thumbnailTestPNG(t *testing.T) []byte {
	t.Helper()
	var data bytes.Buffer
	if err := png.Encode(&data, image.NewNRGBA(image.Rect(0, 0, 3, 2))); err != nil {
		t.Fatal(err)
	}
	return data.Bytes()
}

func thumbnailImageObject(id, hash string) map[string]any {
	return thumbObject(id, "image", "main", []any{1.0, 0.0, 0.0, 1.0, 0.0, 0.0},
		map[string]any{"assetHash": hash, "width": 10.0, "height": 10.0}, map[string]any{})
}

// A resolved PNG/JPEG is embedded as an attribute-safe base64 data URI. The
// loader-declared content type is advisory: the magic bytes decide the MIME.
func TestRenderThumbnailEmbedsPNGAndJPEG(t *testing.T) {
	pngData := thumbnailTestPNG(t)
	jpegData := append([]byte{0xff, 0xd8, 0xff, 0xe0}, []byte("fake-jpeg-payload")...)
	pngHash := strings.Repeat("ab", 32)
	jpegHash := strings.Repeat("cd", 32)
	calls := map[string]int{}
	loader := func(hash string) ([]byte, string, error) {
		calls[hash]++
		if hash == pngHash {
			return pngData, "text/plain", nil
		}
		return jpegData, "image/jpeg", nil
	}
	svg, err := RenderThumbnailWithImages(thumbnailScene([]any{
		thumbnailImageObject("img-png", pngHash),
		thumbnailImageObject("img-jpeg", jpegHash),
		thumbnailImageObject("img-png-again", pngHash),
	}), loader)
	if err != nil {
		t.Fatal(err)
	}
	text := string(svg)
	if strings.Count(text, "<image ") != 3 {
		t.Fatalf("expected three embedded images: %s", text)
	}
	if !strings.Contains(text, `preserveAspectRatio="xMidYMid slice"`) {
		t.Fatalf("missing aspect ratio: %s", text)
	}
	pngURI := "data:image/png;base64," + base64.StdEncoding.EncodeToString(pngData)
	if !strings.Contains(text, `href="`+pngURI+`"`) {
		t.Fatalf("png data URI missing or tainted: %s", text)
	}
	if !strings.Contains(text, "data:image/jpeg;base64,") {
		t.Fatalf("jpeg data URI missing: %s", text)
	}
	if strings.Contains(text, "#dfe7ee") {
		t.Fatalf("placeholder leaked for valid images: %s", text)
	}
	if calls[pngHash] != 1 {
		t.Fatalf("loader not memoized per hash: %d", calls[pngHash])
	}
}

// Unsupported magic, empty payloads, oversized files and loader failures all
// degrade to the existing neutral placeholder box and never break the render.
func TestRenderThumbnailImageFallbackCases(t *testing.T) {
	pngHeader := []byte{0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a}
	oversized := make([]byte, thumbnailMaxImageBytes+1)
	copy(oversized, pngHeader)
	hash := strings.Repeat("ef", 32)
	cases := []struct {
		name string
		data []byte
		ct   string
		err  error
	}{
		{"gif", []byte("GIF89a-fake"), "image/gif", nil},
		{"html", []byte("<html>not an image</html>"), "text/html", nil},
		{"svg", []byte("<svg><script>alert(1)</script></svg>"), "image/svg+xml", nil},
		{"empty", nil, "image/png", nil},
		{"oversized", oversized, "image/png", nil},
		{"loader-error", nil, "", errors.New("missing asset")},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			loader := func(string) ([]byte, string, error) {
				calls++
				return tc.data, tc.ct, tc.err
			}
			svg, err := RenderThumbnailWithImages(thumbnailScene([]any{thumbnailImageObject("img", hash)}), loader)
			if err != nil {
				t.Fatal(err)
			}
			text := string(svg)
			if strings.Contains(text, "<image ") || strings.Contains(text, "data:image") {
				t.Fatalf("unsupported image embedded: %s", text)
			}
			if !strings.Contains(text, "<!--image-placeholder-->") || !strings.Contains(text, "#dfe7ee") {
				t.Fatalf("placeholder missing: %s", text)
			}
			if strings.Contains(text, "<script") {
				t.Fatalf("script leaked: %s", text)
			}
			if calls != 1 {
				t.Fatalf("loader calls = %d", calls)
			}
		})
	}
}

// Only a canonical 64-character lowercase content hash may reach the loader.
func TestRenderThumbnailRejectsInvalidAssetHash(t *testing.T) {
	valid := strings.Repeat("ab", 32)
	cases := []any{
		nil,
		"",
		"abc",
		valid + "0",
		valid[:63],
		strings.ToUpper(valid),
		strings.Repeat("zz", 32),
		123.0,
	}
	for _, value := range cases {
		objects := []any{thumbObject("img", "image", "main", []any{1.0, 0.0, 0.0, 1.0, 0.0, 0.0},
			map[string]any{"assetHash": value, "width": 10.0, "height": 10.0}, map[string]any{})}
		calls := 0
		loader := func(string) ([]byte, string, error) {
			calls++
			return thumbnailTestPNG(t), "image/png", nil
		}
		svg, err := RenderThumbnailWithImages(thumbnailScene(objects), loader)
		if err != nil {
			t.Fatalf("%v: %v", value, err)
		}
		text := string(svg)
		if calls != 0 {
			t.Fatalf("loader called for invalid hash %v", value)
		}
		if strings.Contains(text, "<image ") || !strings.Contains(text, "#dfe7ee") {
			t.Fatalf("invalid hash not degraded to placeholder %v: %s", value, text)
		}
	}
}

func TestRenderThumbnailWithoutLoaderKeepsPlaceholder(t *testing.T) {
	raw := thumbnailScene([]any{thumbnailImageObject("img", strings.Repeat("ab", 32))})
	for name, render := range map[string]func() ([]byte, error){
		"RenderThumbnail": func() ([]byte, error) { return RenderThumbnail(raw) },
		"nil-loader":      func() ([]byte, error) { return RenderThumbnailWithImages(raw, nil) },
	} {
		svg, err := render()
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		text := string(svg)
		if strings.Contains(text, "<image ") || strings.Contains(text, "data:image") {
			t.Fatalf("%s embedded without loader: %s", name, text)
		}
		if !strings.Contains(text, "#dfe7ee") {
			t.Fatalf("%s placeholder missing: %s", name, text)
		}
	}
}

// Payload bytes are base64-encoded, so markup-looking image content cannot
// escape the quoted attribute or introduce a script element.
func TestRenderThumbnailImageDataStaysScriptFree(t *testing.T) {
	payload := append([]byte{0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a}, []byte(`"><script>alert(1)</script>`)...)
	loader := func(string) ([]byte, string, error) { return payload, "image/png", nil }
	svg, err := RenderThumbnailWithImages(thumbnailScene([]any{thumbnailImageObject("img", strings.Repeat("ab", 32))}), loader)
	if err != nil {
		t.Fatal(err)
	}
	text := string(svg)
	if strings.Contains(text, "<script") {
		t.Fatalf("script leaked into thumbnail: %s", text)
	}
	marker := `href="data:image/png;base64,`
	start := strings.Index(text, marker)
	if start < 0 {
		t.Fatalf("data URI missing: %s", text)
	}
	start += len(marker)
	end := start + strings.Index(text[start:], `"`)
	decoded, err := base64.StdEncoding.DecodeString(text[start:end])
	if err != nil || !bytes.Equal(decoded, payload) {
		t.Fatalf("payload not losslessly encoded: %v", err)
	}
}

func thumbnailTestDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", fmt.Sprintf("file:thumbnail-%d?mode=memory&cache=shared&_pragma=foreign_keys(1)", time.Now().UnixNano()))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	db.SetMaxOpenConns(1)
	migration, err := os.ReadFile("../../migrations/001_init.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(strings.TrimPrefix(string(migration), string(rune(0xFEFF)))); err != nil {
		t.Fatal(err)
	}
	return db
}

// The admin thumbnail route resolves the draft version asset binding, embeds
// the verified bytes, advertises img-src data:, and degrades to the placeholder
// when the backing file disappears.
func TestHTTPThumbnailInlinesDraftImage(t *testing.T) {
	dataDir := t.TempDir()
	t.Setenv("MINISCADA_DATA", dataDir)
	db := thumbnailTestDB(t)
	service := Service{DB: db, AssetRoot: filepath.Join(dataDir, "assets")}
	screen, err := service.Create("缩略图画面", "thumbnail-screen", "editable")
	if err != nil {
		t.Fatal(err)
	}
	pngData := thumbnailTestPNG(t)
	meta, err := assets.StoreImage(service.AssetRoot, pngData)
	if err != nil {
		t.Fatal(err)
	}
	scene := fmt.Sprintf(`{"schemaVersion":1,"canvas":{"width":100,"height":100},"mode":"editable","layers":[{"id":"main"}],"assets":[{"hash":"%s","mime":"image/png","kind":"image"}],"objects":[{"id":"img","type":"image","layerId":"main","transform":[1,0,0,1,0,0],"geometry":{"width":10,"height":10,"assetHash":"%s"},"style":{}}]}`, meta.Hash, meta.Hash)
	if _, err = service.SaveDraft(screen.ID, screen.Version, []byte(scene)); err != nil {
		t.Fatal(err)
	}
	gin.SetMode(gin.TestMode)
	router := gin.New()
	RegisterAdmin(router.Group("/api/v1"), db)
	get := func() *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		router.ServeHTTP(w, httptest.NewRequest("GET", "/api/v1/screens/"+screen.ID+"/thumbnail", nil))
		return w
	}
	w := get()
	if w.Code != http.StatusOK {
		t.Fatalf("thumbnail: %d %s", w.Code, w.Body)
	}
	if ct := w.Header().Get("Content-Type"); !strings.HasPrefix(ct, "image/svg+xml") {
		t.Fatalf("content type: %q", ct)
	}
	if csp := w.Header().Get("Content-Security-Policy"); !strings.Contains(csp, "default-src") || !strings.Contains(csp, "img-src data:") {
		t.Fatalf("CSP: %q", csp)
	}
	if w.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("missing nosniff")
	}
	body := w.Body.String()
	if !strings.Contains(body, `href="`) || !strings.Contains(body, "data:image/png;base64,") {
		t.Fatalf("embedded image missing: %s", body)
	}
	if strings.Contains(body, "<script") {
		t.Fatalf("script leaked: %s", body)
	}
	if err = os.Remove(filepath.Join(service.AssetRoot, meta.Hash[:2], meta.Hash)); err != nil {
		t.Fatal(err)
	}
	w = get()
	if w.Code != http.StatusOK {
		t.Fatalf("thumbnail after file loss: %d %s", w.Code, w.Body)
	}
	body = w.Body.String()
	if strings.Contains(body, "data:image") || !strings.Contains(body, "#dfe7ee") {
		t.Fatalf("missing file did not fall back to placeholder: %s", body)
	}
}

// A payload at exactly the per-image limit is still embedded; one byte over is
// rejected by the fallback table above.
func TestRenderThumbnailImageSizeBoundary(t *testing.T) {
	atLimit := make([]byte, thumbnailMaxImageBytes)
	copy(atLimit, []byte{0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a})
	loader := func(string) ([]byte, string, error) { return atLimit, "image/png", nil }
	svg, err := RenderThumbnailWithImages(thumbnailScene([]any{thumbnailImageObject("img", strings.Repeat("ab", 32))}), loader)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(svg), "data:image/png;base64,") {
		t.Fatal("image at the size limit was not embedded")
	}
}

// The total payload budget bounds a thumbnail even when the object limit is
// filled with maximum-size or repeatedly referenced images.
func TestRenderThumbnailImagePayloadBudget(t *testing.T) {
	payload := make([]byte, thumbnailMaxImageBytes)
	copy(payload, []byte{0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a})
	hash := strings.Repeat("ab", 32)
	objects := make([]any, 40)
	for i := range objects {
		objects[i] = thumbnailImageObject(fmt.Sprintf("img-%d", i), hash)
	}
	loader := func(string) ([]byte, string, error) { return payload, "image/png", nil }
	svg, err := RenderThumbnailWithImages(thumbnailScene(objects), loader)
	if err != nil {
		t.Fatal(err)
	}
	text := string(svg)
	embedded := strings.Count(text, "<image ")
	if embedded == 0 || embedded >= len(objects) {
		t.Fatalf("expected a partial embed under the payload budget, got %d", embedded)
	}
	if !strings.Contains(text, "<!--image-placeholder-->") {
		t.Fatal("budget exhaustion did not fall back to placeholder")
	}
	if len(text) > thumbnailMaxImagePayload+4096 {
		t.Fatalf("thumbnail exceeds payload budget: %d bytes", len(text))
	}
}

func TestRenderThumbnailCanvasBackground(t *testing.T) {
	for _, tc := range []struct{ name, raw, want string }{
		{"dark", `"#193a4e"`, "#193a4e"},
		{"alpha", `"  #11223380 "`, "#11223380"},
		{"none", `"none"`, "none"},
		{"transparent", `"transparent"`, "transparent"},
		{"invalid", `"not-a-color"`, "#ffffff"},
		{"legacy-object", `{"kind":"unknown"}`, "#ffffff"},
		{"missing", `null`, "#ffffff"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw := []byte(`{"canvas":{"width":200,"height":100,"background":` + tc.raw + `},"objects":[]}`)
			body, err := RenderThumbnail(raw)
			want := `<rect width="200" height="100" fill="` + tc.want + `"/>`
			if err != nil || !strings.Contains(string(body), want) {
				t.Fatalf("background: %v %s", err, body)
			}
		})
	}
}

func TestThumbnailRemainingBudgetBoundsLoadsAndMemo(t *testing.T) {
	pngPayload := []byte{0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a, 0, 0, 0, 0}
	jpegPayload := []byte{0xff, 0xd8, 0xff, 0, 0, 0, 0, 0, 0, 0, 0, 0}
	pngHash := strings.Repeat("aa", 32)
	jpegHash := strings.Repeat("bb", 32)
	unusedHash := strings.Repeat("cc", 32)
	calls := map[string]int{}
	images := newThumbImages(func(hash string, maxBytes int) ([]byte, string, error) {
		calls[hash]++
		if maxBytes != len(pngPayload) {
			t.Errorf("remaining byte budget = %d, want %d", maxBytes, len(pngPayload))
		}
		if hash == jpegHash {
			return jpegPayload, "image/jpeg", nil
		}
		return pngPayload, "image/png", nil
	})
	images.embedded = thumbnailMaxImagePayload - len("data:image/png;base64,") - base64.StdEncoding.EncodedLen(len(pngPayload))
	for range 2 {
		if _, ok := images.dataURI(jpegHash); ok || images.memo[jpegHash].uri != "" {
			t.Fatal("non-fitting JPEG was embedded or retained")
		}
	}
	if calls[jpegHash] != 1 {
		t.Fatalf("JPEG loads = %d, want one", calls[jpegHash])
	}
	if uri, ok := images.dataURI(pngHash); !ok || !strings.HasPrefix(uri, "data:image/png;base64,") || images.embedded != thumbnailMaxImagePayload {
		t.Fatal("PNG that exactly fits the remaining payload was rejected")
	}
	if _, ok := images.dataURI(unusedHash); ok || calls[unusedHash] != 0 {
		t.Fatal("exhausted payload budget should skip additional reads")
	}
}

func TestLoadThumbnailAssetAtByteBoundary(t *testing.T) {
	root := filepath.Join(t.TempDir(), "assets")
	raw := thumbnailTestPNG(t)
	meta, err := assets.StoreImage(root, raw)
	if err != nil {
		t.Fatal(err)
	}
	if data, got, err := assets.LoadImageBounded(root, meta.Hash, int64(len(raw))); err != nil || got.Hash != meta.Hash || !bytes.Equal(data, raw) {
		t.Fatalf("bounded read of valid image at exact limit: %+v %v", got, err)
	}
	if data, _, err := assets.LoadImageBounded(root, meta.Hash, int64(len(raw)-1)); err == nil || data != nil {
		t.Fatal("asset one byte over limit was returned")
	}
}
