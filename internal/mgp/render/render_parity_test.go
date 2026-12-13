package render

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// decodedImage 是解码后的 RGB 像素，用于与参考 PNG 逐像素对照。
type decodedImage struct {
	width  int
	height int
	pixels []uint8
}

func decodePNG(data []byte) (*decodedImage, error) {
	value, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	bounds := value.Bounds()
	out := &decodedImage{width: bounds.Dx(), height: bounds.Dy()}
	out.pixels = make([]uint8, out.width*out.height*3)
	for y := 0; y < out.height; y++ {
		for x := 0; x < out.width; x++ {
			r, g, b, _ := value.At(bounds.Min.X+x, bounds.Min.Y+y).RGBA()
			offset := (y*out.width + x) * 3
			out.pixels[offset] = uint8(r >> 8)
			out.pixels[offset+1] = uint8(g >> 8)
			out.pixels[offset+2] = uint8(b >> 8)
		}
	}
	return out, nil
}

// loadGraph 读取 analyze 参考 JSON，并把 {"$b64": ...} 解回 []byte，
// 与 parse.Analyze 输出（bytes 字段为 []byte）保持同构。
func loadGraph(path string) (map[string]any, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var value any
	if err := json.Unmarshal(raw, &value); err != nil {
		return nil, fmt.Errorf("解析参考 JSON %s: %w", path, err)
	}
	converted := convertBuffers(value)
	graph, ok := converted.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("参考 JSON %s 不是对象", path)
	}
	return graph, nil
}

// convertBuffers 把 Python bytes 的序列化形式还原为 []byte。
func convertBuffers(value any) any {
	switch v := value.(type) {
	case map[string]any:
		if len(v) == 1 {
			if encoded, ok := v["$b64"].(string); ok {
				decoded, err := base64.StdEncoding.DecodeString(encoded)
				if err == nil {
					return decoded
				}
			}
		}
		out := make(map[string]any, len(v))
		for key, item := range v {
			out[key] = convertBuffers(item)
		}
		return out
	case []any:
		out := make([]any, len(v))
		for i, item := range v {
			out[i] = convertBuffers(item)
		}
		return out
	default:
		return value
	}
}

// diffMetrics 返回平均绝对差与差异像素比例（任一通道差超过 tolerance 计为差异）。
func diffMetrics(left, right *decodedImage, tolerance int) (meanAbsDiff, diffPixelRatio float64) {
	total := left.width * left.height
	if total == 0 {
		return 0, 0
	}
	var diffSum int64
	var diffPixels int
	for i := 0; i < total; i++ {
		differing := false
		for channel := 0; channel < 3; channel++ {
			value := int(left.pixels[i*3+channel]) - int(right.pixels[i*3+channel])
			if value < 0 {
				value = -value
			}
			diffSum += int64(value)
			if value > tolerance {
				differing = true
			}
		}
		if differing {
			diffPixels++
		}
	}
	return float64(diffSum) / float64(total*3), float64(diffPixels) / float64(total)
}

func loadExpectedWarnings(t *testing.T, path string) []string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Skipf("缺少参考告警文件 %s: %v", path, err)
	}
	var warnings []string
	if err := json.Unmarshal(raw, &warnings); err != nil {
		t.Fatalf("解析参考告警失败 %s: %v", path, err)
	}
	return warnings
}

// TestRenderFixtureParity 对照 internal/mgp/testdata/golden 下 4 个 fixture 的
// Python 参考 preview.png，目标 meanAbsDiff<=3、diffPixelRatio<=0.02。
func TestRenderFixtureParity(t *testing.T) {
	base := filepath.Join("..", "testdata", "golden")
	entries, err := os.ReadDir(base)
	if err != nil {
		t.Fatalf("读取 fixture 目录失败: %v", err)
	}
	tested := 0
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		dir := filepath.Join(base, entry.Name())
		graph, err := loadGraph(filepath.Join(dir, "analyze.json"))
		if err != nil {
			t.Fatalf("%s: %v", entry.Name(), err)
		}
		referenceData, err := os.ReadFile(filepath.Join(dir, "preview.png"))
		if err != nil {
			t.Fatalf("%s: 读取参考 PNG 失败: %v", entry.Name(), err)
		}
		reference, err := decodePNG(referenceData)
		if err != nil {
			t.Fatalf("%s: 解码参考 PNG 失败: %v", entry.Name(), err)
		}
		actualData, warnings, err := RenderPNG(graph)
		if err != nil {
			t.Fatalf("%s: RenderPNG 失败: %v", entry.Name(), err)
		}
		if dumpDir := os.Getenv("MINISCADA_RENDER_DUMP_DIR"); dumpDir != "" {
			_ = os.MkdirAll(dumpDir, 0o755)
			_ = os.WriteFile(filepath.Join(dumpDir, entry.Name()+".png"), actualData, 0o644)
		}
		actual, err := decodePNG(actualData)
		if err != nil {
			t.Errorf("%s: 解码渲染 PNG 失败: %v", entry.Name(), err)
			continue
		}
		if actual.width != reference.width || actual.height != reference.height {
			t.Errorf("%s: 尺寸不一致 渲染 %dx%d 参考 %dx%d", entry.Name(), actual.width, actual.height, reference.width, reference.height)
			continue
		}
		meanAbsDiff, diffPixelRatio := diffMetrics(reference, actual, 8)
		t.Logf("%s: %dx%d meanAbsDiff=%.4f diffPixelRatio=%.5f warnings=%d", entry.Name(), actual.width, actual.height, meanAbsDiff, diffPixelRatio, len(warnings))
		expectedWarnings := loadExpectedWarnings(t, filepath.Join(dir, "render_warnings.json"))
		for _, expected := range expectedWarnings {
			found := false
			for _, warning := range warnings {
				if warning == expected {
					found = true
					break
				}
			}
			if !found {
				t.Errorf("%s: 缺少参考告警 %q，实际告警 %q", entry.Name(), expected, warnings)
			}
		}
		for _, warning := range warnings {
			known := false
			for _, expected := range expectedWarnings {
				if warning == expected {
					known = true
					break
				}
			}
			if !known {
				t.Logf("%s: Go 侧新增告警 %q", entry.Name(), warning)
			}
		}
		if meanAbsDiff > 3 {
			t.Errorf("%s: meanAbsDiff=%.4f 超过目标 3", entry.Name(), meanAbsDiff)
		}
		if diffPixelRatio > 0.02 {
			t.Errorf("%s: diffPixelRatio=%.5f 超过目标 0.02", entry.Name(), diffPixelRatio)
		}
		tested++
	}
	if tested == 0 {
		t.Fatal("没有找到 fixture 参考")
	}
	t.Logf("fixture 对照完成: %d 个", tested)
}

// TestRenderRealParity 用真实 MGP 的 Python 参考 PNG 对照（参考图放在
// MINISCADA_MGP_GOLDEN_DIR/<画面>/preview.png；没有参考图时跳过）。
// 参考图由 scripts/mgp_reference_export.py 或带 preview 的导出流程生成。
func TestRenderRealParity(t *testing.T) {
	base := os.Getenv("MINISCADA_MGP_GOLDEN_DIR")
	if base == "" {
		t.Skip("未设置 MINISCADA_MGP_GOLDEN_DIR，跳过真实画面渲染对照")
	}
	entries, err := os.ReadDir(base)
	if err != nil {
		t.Fatalf("读取真实参考目录失败: %v", err)
	}
	tested := 0
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		dir := filepath.Join(base, entry.Name())
		referencePath := filepath.Join(dir, "preview.png")
		if _, err := os.Stat(referencePath); err != nil {
			continue
		}
		graph, err := loadGraph(filepath.Join(dir, "analyze.json"))
		if err != nil {
			t.Fatalf("%s: %v", entry.Name(), err)
		}
		referenceData, err := os.ReadFile(referencePath)
		if err != nil {
			t.Fatalf("%s: 读取参考 PNG 失败: %v", entry.Name(), err)
		}
		reference, err := decodePNG(referenceData)
		if err != nil {
			t.Fatalf("%s: 解码参考 PNG 失败: %v", entry.Name(), err)
		}
		actualData, warnings, err := RenderPNG(graph)
		if err != nil {
			t.Fatalf("%s: RenderPNG 失败: %v", entry.Name(), err)
		}
		if dumpDir := os.Getenv("MINISCADA_RENDER_DUMP_DIR"); dumpDir != "" {
			_ = os.MkdirAll(dumpDir, 0o755)
			_ = os.WriteFile(filepath.Join(dumpDir, entry.Name()+".png"), actualData, 0o644)
		}
		actual, err := decodePNG(actualData)
		if err != nil {
			t.Errorf("%s: 解码渲染 PNG 失败: %v", entry.Name(), err)
			continue
		}
		if actual.width != reference.width || actual.height != reference.height {
			t.Errorf("%s: 尺寸不一致 渲染 %dx%d 参考 %dx%d", entry.Name(), actual.width, actual.height, reference.width, reference.height)
			continue
		}
		meanAbsDiff, diffPixelRatio := diffMetrics(reference, actual, 8)
		t.Logf("%s: %dx%d meanAbsDiff=%.4f diffPixelRatio=%.5f warnings=%d", entry.Name(), actual.width, actual.height, meanAbsDiff, diffPixelRatio, len(warnings))
		for _, warning := range warnings {
			t.Logf("  warning: %s", warning)
		}
		tested++
	}
	if tested == 0 {
		t.Skip("参考目录中没有带 preview.png 的真实画面")
	}
	t.Logf("真实画面渲染对照完成: %d 个", tested)
}

var _ = fmt.Sprintf
var _ = strings.Join
