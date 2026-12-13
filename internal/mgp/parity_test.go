package mgp

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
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

// TestConvertParity 验证纯 Go 链路对 fixture 的端到端输出与 Python 参考一致。
// 数值按语义比较（int/float 等值），内嵌 data URI PNG 按像素比较，避免
// 压缩器差异造成假失败。
func TestConvertParity(t *testing.T) {
	root := "testdata/golden"
	entries, err := os.ReadDir(root)
	if err != nil {
		t.Fatal(err)
	}
	var fixtures []string
	for _, entry := range entries {
		if entry.IsDir() {
			fixtures = append(fixtures, entry.Name())
		}
	}
	sort.Strings(fixtures)
	if len(fixtures) == 0 {
		t.Fatal("未找到 fixture 参考数据")
	}
	for _, fixture := range fixtures {
		fixture := fixture
		source, err := os.ReadFile(filepath.Join("testdata", "fixtures", fixture+".mgp"))
		if err != nil {
			t.Fatalf("fixture 缺失: %v", err)
		}
		for _, mode := range []string{ModeEditable, ModeAppearance, ModeHybrid} {
			mode := mode
			t.Run(fixture+"/"+mode, func(t *testing.T) {
				result, err := Convert(source, mode)
				if err != nil {
					t.Fatalf("Convert: %v", err)
				}
				compareJSONFile(t, result.EditableHT, filepath.Join(root, fixture, "editable.ht.json"))
				compareJSONFile(t, result.CandidatesJSON, filepath.Join(root, fixture, "candidates.json"))
				if mode != ModeEditable {
					compareJSONFile(t, result.AppearanceHT, filepath.Join(root, fixture, "appearance.ht.json"))
				}
				reference, err := os.ReadFile(filepath.Join(root, fixture, "preview.png"))
				if err != nil {
					t.Fatal(err)
				}
				meanDiff, ratio := pngDifference(result.PreviewPNG, reference)
				if meanDiff > 0.2 || ratio > 0.005 {
					t.Fatalf("preview 像素差异过大: mean=%v ratio=%v", meanDiff, ratio)
				}
			})
		}
	}
}

func compareJSONFile(t *testing.T, got []byte, referencePath string) {
	t.Helper()
	var gotValue any
	if err := json.Unmarshal(got, &gotValue); err != nil {
		t.Fatalf("解析 Go 输出: %v", err)
	}
	// Frozen HT fixtures were generated before inert source metadata existed.
	// Compare every original field; the metadata is covered by newer tests.
	if strings.HasSuffix(referencePath, ".ht.json") {
		root, _ := gotValue.(map[string]any)
		records, _ := root["d"].([]any)
		for _, value := range records {
			record, _ := value.(map[string]any)
			attributes, _ := record["a"].(map[string]any)
			delete(attributes, "mgp.textLayout")
			delete(attributes, "mgp.symbol")
			styles, _ := record["s"].(map[string]any)
			delete(styles, "text.wrap") // covered separately; absent in frozen HT
		}
	}
	want, err := golden.Load(referencePath)
	if err != nil {
		t.Fatal(err)
	}
	var differences []string
	compareValue("", gotValue, want, &differences)
	if len(differences) > 0 {
		t.Fatalf("与参考不一致: %s", strings.Join(differences[:minInt(len(differences), 5)], "; "))
	}
}

func compareValue(path string, got, want any, differences *[]string) {
	if len(*differences) >= 5 {
		return
	}
	if gotPNG, ok := dataURIPNG(got); ok {
		wantPNG, ok := dataURIPNG(want)
		if !ok {
			*differences = append(*differences, path+": data URI 类型不一致")
			return
		}
		if gotPNG.Width != wantPNG.Width || gotPNG.Height != wantPNG.Height {
			*differences = append(*differences, path+": 内嵌图片尺寸不一致")
			return
		}
		meanDiff, ratio := pixelDifference(gotPNG, wantPNG)
		if meanDiff > 0.2 || ratio > 0.005 {
			*differences = append(*differences, path+": 内嵌图片像素差异过大")
		}
		return
	}
	if gotNumber, ok := numberValue(got); ok {
		wantNumber, ok := numberValue(want)
		if !ok || math.Abs(gotNumber-wantNumber) > 1e-9 {
			*differences = append(*differences, path+": 数值不一致")
		}
		return
	}
	if gotBool, ok := got.(bool); ok {
		if wantBool, ok := want.(bool); !ok || gotBool != wantBool {
			*differences = append(*differences, path+": 布尔不一致")
		}
		return
	}
	switch gv := got.(type) {
	case map[string]any:
		wv, ok := want.(map[string]any)
		if !ok {
			*differences = append(*differences, path+": 类型不一致")
			return
		}
		if len(gv) != len(wv) {
			*differences = append(*differences, path+": 字段数不一致")
		}
		for key, value := range gv {
			compareValue(path+"/"+key, value, wv[key], differences)
		}
	case []any:
		wv, ok := want.([]any)
		if !ok {
			*differences = append(*differences, path+": 类型不一致")
			return
		}
		if len(gv) != len(wv) {
			*differences = append(*differences, path+": 数组长度不一致")
			return
		}
		for i := range gv {
			compareValue(path+"/"+itoa(i), gv[i], wv[i], differences)
		}
	case string:
		wv, ok := want.(string)
		if !ok || gv != wv {
			*differences = append(*differences, path+": 字符串不一致")
		}
	case nil:
		if want != nil {
			*differences = append(*differences, path+": null 不一致")
		}
	default:
		if !reflect.DeepEqual(got, want) {
			*differences = append(*differences, path+": 值不一致")
		}
	}
}

type decodedPNG struct {
	Width, Height int
	Pixels        []byte
}

func dataURIPNG(value any) (decodedPNG, bool) {
	text, ok := value.(string)
	if !ok || !strings.HasPrefix(text, "data:image/png;base64,") {
		return decodedPNG{}, false
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(text, "data:image/png;base64,"))
	if err != nil {
		return decodedPNG{}, false
	}
	img, err := png.Decode(bytes.NewReader(raw))
	if err != nil {
		return decodedPNG{}, false
	}
	bounds := img.Bounds()
	pixels := make([]byte, 0, bounds.Dx()*bounds.Dy()*4)
	for y := bounds.Min.Y; y < bounds.Max.Y; y++ {
		for x := bounds.Min.X; x < bounds.Max.X; x++ {
			r, g, b, a := img.At(x, y).RGBA()
			pixels = append(pixels, byte(r>>8), byte(g>>8), byte(b>>8), byte(a>>8))
		}
	}
	return decodedPNG{Width: bounds.Dx(), Height: bounds.Dy(), Pixels: pixels}, true
}

func pixelDifference(left, right decodedPNG) (float64, float64) {
	var total float64
	changed := 0
	pixels := left.Width * left.Height
	for i := 0; i+3 < len(left.Pixels) && i+3 < len(right.Pixels); i += 4 {
		delta := 0.0
		for k := 0; k < 3; k++ {
			delta += math.Abs(float64(int(left.Pixels[i+k]) - int(right.Pixels[i+k])))
		}
		delta /= 3
		total += delta
		if delta > 32 {
			changed++
		}
	}
	if pixels == 0 {
		return math.Inf(1), 1
	}
	return total / float64(pixels), float64(changed) / float64(pixels)
}

func pngDifference(left, right []byte) (float64, float64) {
	leftImage, err := png.Decode(bytes.NewReader(left))
	if err != nil {
		return math.Inf(1), 1
	}
	rightImage, err := png.Decode(bytes.NewReader(right))
	if err != nil {
		return math.Inf(1), 1
	}
	if leftImage.Bounds().Size() != rightImage.Bounds().Size() {
		return math.Inf(1), 1
	}
	bounds := leftImage.Bounds()
	var total float64
	changed := 0
	pixels := 0
	for y := bounds.Min.Y; y < bounds.Max.Y; y++ {
		for x := bounds.Min.X; x < bounds.Max.X; x++ {
			lr, lg, lb, _ := leftImage.At(x, y).RGBA()
			rr, rg, rb, _ := rightImage.At(x, y).RGBA()
			dr := math.Abs(float64(int(lr>>8) - int(rr>>8)))
			dg := math.Abs(float64(int(lg>>8) - int(rg>>8)))
			db := math.Abs(float64(int(lb>>8) - int(rb>>8)))
			delta := (dr + dg + db) / 3
			total += delta
			if delta > 32 {
				changed++
			}
			pixels++
		}
	}
	return total / float64(pixels), float64(changed) / float64(pixels)
}

func numberValue(value any) (float64, bool) {
	switch v := value.(type) {
	case int:
		return float64(v), true
	case int32:
		return float64(v), true
	case int64:
		return float64(v), true
	case uint32:
		return float64(v), true
	case float32:
		return float64(v), true
	case float64:
		return v, true
	}
	return 0, false
}

func itoa(value int) string {
	if value == 0 {
		return "0"
	}
	digits := []byte{}
	for value > 0 {
		digits = append([]byte{byte('0' + value%10)}, digits...)
		value /= 10
	}
	return string(digits)
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}
