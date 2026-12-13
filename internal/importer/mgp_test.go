package importer

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func makeConverterOutput(t *testing.T, source []byte) (string, map[string]any) {
	t.Helper()
	dir := t.TempDir()
	files := map[string][]byte{"editable.ht.json": []byte(`{"v":"1","d":[]}`), "preview.png": fixturePNG(t), "candidates.json": []byte(`{"points":[],"issues":[]}`), "diagnostics.json": []byte(`{"items":[]}`)}
	manifestFiles := []map[string]any{}
	for name, data := range files {
		if e := os.WriteFile(filepath.Join(dir, name), data, 0600); e != nil {
			t.Fatal(e)
		}
		sum := sha256.Sum256(data)
		mime := "application/json"
		if strings.HasSuffix(name, ".png") {
			mime = "image/png"
		}
		manifestFiles = append(manifestFiles, map[string]any{"name": name, "sha256": hex.EncodeToString(sum[:]), "mime": mime, "size": len(data)})
	}
	sourceHash := sha256.Sum256(source)
	m := map[string]any{"schemaVersion": 1, "sourceSha256": hex.EncodeToString(sourceHash[:]), "converterVersion": "test", "width": 2, "height": 2, "parsed": 0, "expected": 0, "status": "partial", "files": manifestFiles}
	writeManifest(t, dir, m)
	return dir, m
}
func writeManifest(t *testing.T, dir string, m map[string]any) {
	t.Helper()
	b, e := json.Marshal(m)
	if e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(filepath.Join(dir, "manifest.json"), b, 0600); e != nil {
		t.Fatal(e)
	}
}

func TestMGPOutputValidation(t *testing.T) {
	source := []byte("example")
	dir, m := makeConverterOutput(t, source)
	out, e := validateMGPOutput(dir, source, "editable")
	if e != nil || out.Result.ObjectCount != 0 || len(out.Result.Diagnostics) == 0 {
		t.Fatalf("valid output: %+v %v", out, e)
	}
	if _, e = validateMGPOutput(dir, []byte("other"), "editable"); e == nil {
		t.Fatal("accepted source digest mismatch")
	}
	if e = os.WriteFile(filepath.Join(dir, "extra"), []byte("x"), 0600); e != nil {
		t.Fatal(e)
	}
	if _, e = validateMGPOutput(dir, source, "editable"); e == nil {
		t.Fatal("accepted unknown file")
	}
	if e = os.Remove(filepath.Join(dir, "extra")); e != nil {
		t.Fatal(e)
	}
	files := m["files"].([]map[string]any)
	files[0]["name"] = "../escape"
	writeManifest(t, dir, m)
	if _, e = validateMGPOutput(dir, source, "editable"); e == nil {
		t.Fatal("accepted traversal")
	}
}
func TestMGPDockerEngineReportsConfigError(t *testing.T) {
	// 旧 docker 引擎已移除：配置残留时必须明确报错（503 转换不可用），不得静默回退。
	t.Setenv("MINISCADA_MGP_ENGINE", "docker")
	r, _, _ := stagedTestRouter(t)
	res := stageUpload(t, r, "sample.mgp", []byte("data"))
	if res.Code != 503 {
		t.Fatalf("expected unavailable, got %d %s", res.Code, res.Body)
	}
	if !strings.Contains(res.Body.String(), "docker") {
		t.Fatalf("错误应说明 docker 引擎已移除: %s", res.Body)
	}
}

func TestMGPGoEngineWorker(t *testing.T) {
	t.Setenv("MINISCADA_MGP_ENGINE", "go")
	source, err := os.ReadFile(filepath.Join("..", "mgp", "testdata", "fixtures", "fixture_line.mgp"))
	if err != nil {
		t.Fatalf("fixture 缺失: %v", err)
	}
	r, _, _ := stagedTestRouter(t)
	res := stageUpload(t, r, "fixture_line.mgp", source)
	if res.Code != 200 && res.Code != 202 {
		t.Fatalf("Go 引擎应能暂存: %d %s", res.Code, res.Body)
	}
	if !strings.Contains(res.Body.String(), "screens") {
		t.Fatalf("响应缺少画面: %s", res.Body)
	}
}

func TestMGPEngineAndIsolationValidation(t *testing.T) {
	t.Setenv("MINISCADA_MGP_ENGINE", "")
	if engine, err := mgpEngine(); err != nil || engine != "go" {
		t.Fatalf("默认引擎 = %q %v", engine, err)
	}
	t.Setenv("MINISCADA_MGP_ENGINE", "docker")
	if _, err := mgpEngine(); err == nil {
		t.Fatal("docker 引擎已移除，必须报配置错误")
	}
	t.Setenv("MINISCADA_MGP_ENGINE", "python")
	if _, err := mgpEngine(); err == nil {
		t.Fatal("非法引擎值应报错")
	}
	t.Setenv("MINISCADA_MGP_ISOLATION", "")
	if mode, err := mgpIsolation(); err != nil || mode != "worker" {
		t.Fatalf("默认隔离 = %q %v", mode, err)
	}
	t.Setenv("MINISCADA_MGP_ISOLATION", "inproc")
	if mode, err := mgpIsolation(); err != nil || mode != "inproc" {
		t.Fatalf("inproc 隔离 = %q %v", mode, err)
	}
	t.Setenv("MINISCADA_MGP_ISOLATION", "chroot")
	if _, err := mgpIsolation(); err == nil {
		t.Fatal("非法隔离值应报错")
	}
}

func TestMGPGoEngineInproc(t *testing.T) {
	t.Setenv("MINISCADA_MGP_ENGINE", "go")
	t.Setenv("MINISCADA_MGP_ISOLATION", "inproc")
	source, err := os.ReadFile(filepath.Join("..", "mgp", "testdata", "fixtures", "fixture_rect.mgp"))
	if err != nil {
		t.Fatalf("fixture 缺失: %v", err)
	}
	r, _, _ := stagedTestRouter(t)
	res := stageUpload(t, r, "fixture_rect.mgp", source)
	if res.Code != 200 && res.Code != 202 {
		t.Fatalf("inproc Go 引擎暂存失败: %d %s", res.Code, res.Body)
	}
}

func TestMGPGoEngineCanceledContext(t *testing.T) {
	t.Setenv("MINISCADA_MGP_ENGINE", "go")
	source, err := os.ReadFile(filepath.Join("..", "mgp", "testdata", "fixtures", "fixture_line.mgp"))
	if err != nil {
		t.Fatalf("fixture 缺失: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := runMGP(ctx, source, "editable", t.TempDir()); err == nil {
		t.Fatal("已取消的请求不应继续转换")
	}
}
