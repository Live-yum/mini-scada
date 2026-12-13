package convert

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"

	"mini-scada/internal/mgp/internal/golden"
)

// loadReferenceGraph 读取 Python 参考 analyze.json，并把 bytes 包装还原为
// []byte，使 ExportHT 看到与 parse.Analyze 相同形态的数据。
func loadReferenceGraph(t *testing.T, path string) map[string]any {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("读取参考 analyze.json: %v", err)
	}
	var value any
	if err := json.Unmarshal(raw, &value); err != nil {
		t.Fatalf("解析参考 analyze.json: %v", err)
	}
	graph, ok := decodeReference(value).(map[string]any)
	if !ok {
		t.Fatalf("参考 analyze.json 不是对象")
	}
	return graph
}

func decodeReference(value any) any {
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
			out[key] = decodeReference(item)
		}
		return out
	case []any:
		out := make([]any, len(v))
		for i, item := range v {
			out[i] = decodeReference(item)
		}
		return out
	}
	return value
}

// marshalValue 通过 JSON 往返把所有数值统一为 float64，便于与 golden.Load
// 的规范化结果比较。
func marshalValue(t *testing.T, value any) any {
	t.Helper()
	raw, err := json.Marshal(value)
	if err != nil {
		t.Fatalf("序列化 Go 输出: %v", err)
	}
	var normalized any
	if err := json.Unmarshal(raw, &normalized); err != nil {
		t.Fatalf("反序列化 Go 输出: %v", err)
	}
	return normalized
}

// Frozen fixtures predate the inert MGP metadata. Keep checking every original
// HT field against them, while newer metadata has its own explicit tests.
func stripMGPSourceMetadata(value any) {
	root, _ := value.(map[string]any)
	records, _ := root["d"].([]any)
	for _, raw := range records {
		record, _ := raw.(map[string]any)
		attributes, _ := record["a"].(map[string]any)
		delete(attributes, "mgp.textLayout")
		delete(attributes, "mgp.symbol")
		styles, _ := record["s"].(map[string]any)
		delete(styles, "text.wrap") // native style added after these frozen fixtures
	}
}

func loadWarnings(t *testing.T, path string) []string {
	t.Helper()
	value, err := golden.Load(path)
	if err != nil {
		t.Fatalf("读取告警参考: %v", err)
	}
	list, ok := value.([]any)
	if !ok {
		t.Fatalf("告警参考不是数组")
	}
	out := make([]string, len(list))
	for i, item := range list {
		text, ok := item.(string)
		if !ok {
			t.Fatalf("告警参考第 %d 项不是字符串", i)
		}
		out[i] = text
	}
	return out
}

type compareMode struct {
	tolerant     bool
	compareImage bool
}

func compareJSON(t *testing.T, got, want any, mode compareMode) {
	t.Helper()
	var differences []string
	diffValue("$", got, want, mode, &differences)
	if len(differences) > 0 {
		if len(differences) > 8 {
			differences = differences[:8]
		}
		t.Fatalf("输出与参考不一致：\n%s", strings.Join(differences, "\n"))
	}
}

func diffValue(path string, got, want any, mode compareMode, differences *[]string) {
	switch expected := want.(type) {
	case map[string]any:
		actual, ok := got.(map[string]any)
		if !ok {
			*differences = append(*differences, fmt.Sprintf("%s: 类型 %T != map", path, got))
			return
		}
		for key, value := range expected {
			actualValue, exists := actual[key]
			if !exists {
				*differences = append(*differences, fmt.Sprintf("%s/%s: Go 输出缺少字段", path, key))
				continue
			}
			diffValue(path+"/"+key, actualValue, value, mode, differences)
		}
		for key := range actual {
			if _, exists := expected[key]; !exists {
				*differences = append(*differences, fmt.Sprintf("%s/%s: Go 输出多出字段", path, key))
			}
		}
	case []any:
		actual, ok := got.([]any)
		if !ok {
			*differences = append(*differences, fmt.Sprintf("%s: 类型 %T != array", path, got))
			return
		}
		if len(actual) != len(expected) {
			*differences = append(*differences, fmt.Sprintf("%s: 长度 %d != %d", path, len(actual), len(expected)))
			return
		}
		for i := range expected {
			diffValue(fmt.Sprintf("%s/%d", path, i), actual[i], expected[i], mode, differences)
		}
	case string:
		actual, ok := got.(string)
		if !ok {
			*differences = append(*differences, fmt.Sprintf("%s: %T != string", path, got))
			return
		}
		if actual == expected {
			return
		}
		if mode.compareImage && strings.HasPrefix(actual, pngDataPrefix) && strings.HasPrefix(expected, pngDataPrefix) {
			if same, err := sameImagePixels(actual, expected); err == nil && same {
				return
			}
		}
		*differences = append(*differences, fmt.Sprintf("%s: %q != %q", path, truncate(actual), truncate(expected)))
	case bool:
		actual, ok := got.(bool)
		if !ok || actual != expected {
			*differences = append(*differences, fmt.Sprintf("%s: %v != %v", path, got, expected))
		}
	case nil:
		if got != nil {
			*differences = append(*differences, fmt.Sprintf("%s: %v != null", path, got))
		}
	default:
		actualNumber, actualOK := numeric(got)
		expectedNumber, expectedOK := numeric(want)
		if actualOK && expectedOK {
			if actualNumber == expectedNumber {
				return
			}
			if mode.tolerant && closeEnough(actualNumber, expectedNumber) {
				return
			}
			*differences = append(*differences, fmt.Sprintf("%s: %v != %v", path, actualNumber, expectedNumber))
			return
		}
		if !reflect.DeepEqual(got, want) {
			*differences = append(*differences, fmt.Sprintf("%s: %v != %v", path, got, want))
		}
	}
}

func closeEnough(got, want float64) bool {
	if got == want {
		return true
	}
	if math.IsNaN(got) || math.IsNaN(want) {
		return math.IsNaN(got) && math.IsNaN(want)
	}
	scale := math.Max(math.Abs(got), math.Abs(want))
	ulp := math.Nextafter(scale, math.Inf(1)) - scale
	tolerance := math.Max(1e-9, 16*ulp)
	return math.Abs(got-want) <= tolerance
}

func truncate(text string) string {
	if len(text) > 80 {
		return text[:80] + "..."
	}
	return text
}

func sameImagePixels(left, right string) (bool, error) {
	a, err := decodeDataURI(left)
	if err != nil {
		return false, err
	}
	b, err := decodeDataURI(right)
	if err != nil {
		return false, err
	}
	if a.Bounds() != b.Bounds() {
		return false, nil
	}
	return bytes.Equal(a.Pix, b.Pix), nil
}

func decodeDataURI(value string) (*image.NRGBA, error) {
	encoded := strings.TrimPrefix(value, pngDataPrefix)
	raw, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return nil, err
	}
	picture, err := png.Decode(bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	return toNRGBA(picture), nil
}

// TestExportHTParity 对 4 个 fixture 做严格结构对照（fixture 无三角函数，
// 期望数值逐位一致）。
func TestExportHTParity(t *testing.T) {
	root := filepath.Join("..", "testdata", "golden")
	entries, err := os.ReadDir(root)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, entry := range entries {
		if entry.IsDir() {
			names = append(names, entry.Name())
		}
	}
	sort.Strings(names)
	if len(names) == 0 {
		t.Fatal("未找到参考数据")
	}
	for _, name := range names {
		name := name
		t.Run(name, func(t *testing.T) {
			directory := filepath.Join(root, name)
			graph := loadReferenceGraph(t, filepath.Join(directory, "analyze.json"))
			model, warnings, err := ExportHT(graph)
			if err != nil {
				t.Fatalf("ExportHT: %v", err)
			}
			wantWarnings := loadWarnings(t, filepath.Join(directory, "model_warnings.json"))
			if !reflect.DeepEqual(warnings, wantWarnings) {
				t.Fatalf("转换告警与参考不一致\nGo: %#v\n参考: %#v", warnings, wantWarnings)
			}
			wantModel, err := golden.LoadMap(filepath.Join(directory, "editable.ht.json"))
			if err != nil {
				t.Fatal(err)
			}
			legacyModel := marshalValue(t, model)
			stripMGPSourceMetadata(legacyModel)
			compareJSON(t, legacyModel, wantModel, compareMode{})

			pngBytes, err := os.ReadFile(filepath.Join(directory, "preview.png"))
			if err != nil {
				t.Fatal(err)
			}
			appearance, overlayWarnings, err := MakePNGOverlay(model, pngBytes)
			if err != nil {
				t.Fatalf("MakePNGOverlay: %v", err)
			}
			if len(overlayWarnings) != 0 {
				t.Fatalf("MakePNGOverlay 不应产生新告警：%#v", overlayWarnings)
			}
			wantAppearance, err := golden.LoadMap(filepath.Join(directory, "appearance.ht.json"))
			if err != nil {
				t.Fatal(err)
			}
			legacyAppearance := marshalValue(t, appearance)
			stripMGPSourceMetadata(legacyAppearance)
			compareJSON(t, legacyAppearance, wantAppearance, compareMode{})
		})
	}
}

// TestExportHTParityReal 对真实画面的 analyze.json 做结构对照：
//
//	MINISCADA_MGP_GOLDEN_DIR=.tmp/mgp-golden/analyze-real go test ./internal/mgp/convert -run Real -v
//
// 参考 HT 模型优先取 <golden>/../mgp-real/<scene>（
// 从真实 .mgp 生成，含 preview.png 与 appearance.ht.json 的权威版本），缺失时
// 退回 <golden>/../ht-real/<scene>（仅从 analyze.json 调用 export_ht_model 生成）；
// 也可用 MINISCADA_MGP_REFERENCE_HT_DIR 指定参考根目录。
// 由于 Go 与 MSVCRT/UCRT 的 sin/cos 存在 ≤1 ulp 差异，坐标允许 16 ulp/1e-9 容差；
// 内嵌 PNG 因编码器不同按解码后的 RGBA 像素比较。
func TestExportHTParityReal(t *testing.T) {
	goldenDir, err := resolveDataDir("MINISCADA_MGP_GOLDEN_DIR")
	if err != nil {
		t.Skip("设置 MINISCADA_MGP_GOLDEN_DIR 后运行真实画面 HT 对照")
	}
	explicitReference, _ := resolveDataDir("MINISCADA_MGP_REFERENCE_HT_DIR")
	entries, readErr := os.ReadDir(goldenDir)
	if readErr != nil {
		t.Fatalf("读取真实 golden 目录: %v", readErr)
	}
	tested := 0
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		name := entry.Name()
		t.Run(name, func(t *testing.T) {
			analyzePath := filepath.Join(goldenDir, name, "analyze.json")
			if _, err := os.Stat(analyzePath); err != nil {
				t.Skip("没有 analyze.json")
			}
			referenceDir := findReferenceDir(goldenDir, explicitReference, name)
			if referenceDir == "" {
				if explicitReference != "" {
					t.Errorf("显式指定的参考目录缺少 %s 的 editable.ht.json", name)
					return
				}
				t.Skip("没有参考 HT 模型；请指定参考目录")
			}
			// HT and warning comparisons do not require PNG artifacts. Count the
			// case before running them, even if a comparison subsequently fails.
			tested++
			graph := loadReferenceGraph(t, analyzePath)
			model, warnings, err := ExportHT(graph)
			if err != nil {
				t.Fatalf("ExportHT: %v", err)
			}
			wantWarnings := loadWarnings(t, filepath.Join(referenceDir, "model_warnings.json"))
			if !reflect.DeepEqual(warnings, wantWarnings) {
				// A known diagnostic correction (for example interactions-only
				// warnings) must remain visible as a failed strict comparison,
				// while still allowing the independent geometry checks to run.
				t.Errorf("转换告警与参考不一致\nGo: %#v\n参考: %#v", warnings, wantWarnings)
			}
			wantModel, err := golden.LoadMap(filepath.Join(referenceDir, "editable.ht.json"))
			if err != nil {
				t.Fatal(err)
			}
			normalizedModel := marshalValue(t, model)
			compareJSON(t, normalizedModel, wantModel, compareMode{tolerant: true, compareImage: true})
			t.Logf("HT geometry/model structure matched experimental Python reference (%d objects); this does not verify vendor pixels or behavior", len(model["d"].([]any)))
			if count, maxAbs, maxULP := countNumericDifferences(normalizedModel, wantModel); count > 0 {
				t.Logf("数值逐位差异 %d 个（Go 与系统 libm 的 sin/cos 实现差异）：最大绝对差 %g，最大相对 ulp %.1f；已在容差内通过", count, maxAbs, maxULP)
			}

			previewPath := filepath.Join(referenceDir, "preview.png")
			if _, err := os.Stat(previewPath); err != nil {
				previewPath = filepath.Join(goldenDir, "..", "render-real", name, "preview.png")
			}
			appearancePath := filepath.Join(referenceDir, "appearance.ht.json")
			if _, err := os.Stat(previewPath); err != nil {
				return
			}
			if _, err := os.Stat(appearancePath); err != nil {
				return
			}
			pngBytes, err := os.ReadFile(previewPath)
			if err != nil {
				t.Fatal(err)
			}
			appearance, _, err := MakePNGOverlay(model, pngBytes)
			if err != nil {
				t.Fatalf("MakePNGOverlay: %v", err)
			}
			wantAppearance, err := golden.LoadMap(appearancePath)
			if err != nil {
				t.Fatal(err)
			}
			compareJSON(t, marshalValue(t, appearance), wantAppearance, compareMode{tolerant: true, compareImage: true})
		})
	}
	if tested == 0 {
		if explicitReference != "" {
			t.Error("显式指定的参考目录中没有可对照的真实画面")
			return
		}
		t.Skip("未找到可对照的真实画面（需要 analyze.json 与参考 HT 模型）")
	}
}

// findReferenceDir 选择真实画面的参考目录：显式环境变量优先，其次权威的
// mgp-real，最后退回仅由 analyze.json 生成的 ht-real。
func findReferenceDir(goldenDir, explicitReference, name string) string {
	candidates := make([]string, 0, 3)
	if explicitReference != "" {
		candidates = append(candidates, filepath.Join(explicitReference, name))
	} else {
		candidates = append(candidates,
			filepath.Join(goldenDir, "..", "mgp-real", name),
			filepath.Join(goldenDir, "..", "ht-real", name),
		)
	}
	for _, candidate := range candidates {
		if _, err := os.Stat(filepath.Join(candidate, "editable.ht.json")); err == nil {
			return candidate
		}
	}
	return ""
}

// resolveDataDir 读取数据目录环境变量。相对路径按仓库根目录（含 go.mod 的
// mini-scada 目录）解析，因为 go test 的当前目录在包内。
func resolveDataDir(name string) (string, error) {
	value := os.Getenv(name)
	if value == "" {
		return "", fmt.Errorf("%s 未设置", name)
	}
	if filepath.IsAbs(value) {
		return value, nil
	}
	directory, err := os.Getwd()
	if err != nil {
		return "", err
	}
	for {
		if _, err := os.Stat(filepath.Join(directory, "go.mod")); err == nil {
			return filepath.Join(directory, value), nil
		}
		parent := filepath.Dir(directory)
		if parent == directory {
			return value, nil
		}
		directory = parent
	}
}

// countNumericDifferences 统计逐位比较不一致的数值个数与最大 ulp 偏差，
// 用于说明真实画面为何采用容差比较。
func countNumericDifferences(got, want any) (int, float64, float64) {
	switch expected := want.(type) {
	case map[string]any:
		actual, ok := got.(map[string]any)
		if !ok {
			return 0, 0, 0
		}
		count, maxAbs, maxULP := 0, 0.0, 0.0
		for key, value := range expected {
			c, a, u := countNumericDifferences(actual[key], value)
			count += c
			maxAbs = math.Max(maxAbs, a)
			maxULP = math.Max(maxULP, u)
		}
		return count, maxAbs, maxULP
	case []any:
		actual, ok := got.([]any)
		if !ok || len(actual) != len(expected) {
			return 0, 0, 0
		}
		count, maxAbs, maxULP := 0, 0.0, 0.0
		for i := range expected {
			c, a, u := countNumericDifferences(actual[i], expected[i])
			count += c
			maxAbs = math.Max(maxAbs, a)
			maxULP = math.Max(maxULP, u)
		}
		return count, maxAbs, maxULP
	default:
		if _, isString := want.(string); isString {
			return 0, 0, 0
		}
		actualNumber, actualOK := numeric(got)
		expectedNumber, expectedOK := numeric(want)
		if !actualOK || !expectedOK || actualNumber == expectedNumber {
			return 0, 0, 0
		}
		difference := math.Abs(actualNumber - expectedNumber)
		scale := math.Max(math.Abs(actualNumber), math.Abs(expectedNumber))
		ulp := math.Nextafter(scale, math.Inf(1)) - scale
		if ulp == 0 {
			return 1, difference, difference
		}
		return 1, difference, difference / ulp
	}
}
