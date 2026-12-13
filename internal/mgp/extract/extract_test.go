package extract

import (
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"math"
	"reflect"
	"testing"
)

// 以下用例对应 converter/tests/test_tag_extract.py 中不依赖原始 MGP 的断言。

func pointNames(points []any) map[string]map[string]any {
	names := map[string]map[string]any{}
	for _, item := range points {
		point := item.(map[string]any)
		names[point["name"].(string)] = point
	}
	return names
}

func encodeBytes(values map[string]any) map[string]any {
	// 模拟 golden JSON 规范化的形态：bytes -> base64 字符串。
	converted := make(map[string]any, len(values))
	for key, value := range values {
		switch typed := value.(type) {
		case []byte:
			converted[key] = base64.StdEncoding.EncodeToString(typed)
		default:
			converted[key] = value
		}
	}
	return converted
}

func packedChange(kind byte, parameter, x, y float32) []byte {
	raw := make([]byte, 13)
	raw[0] = kind
	binary.LittleEndian.PutUint32(raw[1:], math.Float32bits(parameter))
	binary.LittleEndian.PutUint32(raw[5:], math.Float32bits(x))
	binary.LittleEndian.PutUint32(raw[9:], math.Float32bits(y))
	return raw
}

func floatValue(t *testing.T, point map[string]any, key string) float64 {
	t.Helper()
	value, ok := point[key].(float64)
	if !ok {
		t.Fatalf("%s 不是 float64: %#v", key, point[key])
	}
	return value
}

func TestExtractEmptyGraph(t *testing.T) {
	points, issues, err := ExtractPoints(map[string]any{})
	if err != nil {
		t.Fatal(err)
	}
	if points == nil || issues == nil {
		t.Fatalf("空画面应返回空切片而不是 nil: points=%v issues=%v", points, issues)
	}
	got, err := json.Marshal(map[string]any{"points": points, "issues": issues})
	if err != nil {
		t.Fatal(err)
	}
	want, err := json.Marshal(map[string]any{"points": []any{}, "issues": []any{}})
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(want) {
		t.Fatalf("空画面输出不符合预期: %s", got)
	}
}

func TestExtractDynamicTagTemplateExpandsIndexParameter(t *testing.T) {
	graph := map[string]any{
		"width": 100, "height": 100,
		"objects": []any{map[string]any{
			"id":     1,
			"bounds": []any{10.0, 20.0, 10.0, 10.0},
			"dynamics": []any{map[string]any{
				"parameters": []any{map[string]any{
					"name": []byte("SN"), "index": []byte("#0"), "text": []byte("10"),
				}},
				"tags": []any{map[string]any{"name": []byte("SYSMCU[#0]A")}},
			}},
		}},
	}
	points, _, err := ExtractPoints(graph)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := pointNames(points)["SYSMCU[10]A"]; !ok {
		t.Fatalf("模板未展开，候选点: %#v", points)
	}
}

func rotatedGroupGraph() map[string]any {
	return map[string]any{
		"width": 100, "height": 100,
		"objects": []any{map[string]any{
			"id":           1,
			"type":         33,
			"bounds":       []any{0.0, 0.0, 100.0, 100.0},
			"change_count": 1,
			"changes":      packedChange(0, 180, 50, 50),
			"children": []any{map[string]any{
				"id":     2,
				"bounds": []any{10.0, 20.0, 10.0, 10.0},
				"dynamics": []any{map[string]any{
					"conditions": []any{map[string]any{"tag": []byte("ROTATED_POINT")}},
				}},
			}},
		}},
	}
}

func TestExtractChildPointUsesRotatedGroupCoordinates(t *testing.T) {
	points, _, err := ExtractPoints(rotatedGroupGraph())
	if err != nil {
		t.Fatal(err)
	}
	point, ok := pointNames(points)["ROTATED_POINT"]
	if !ok {
		t.Fatalf("缺少 ROTATED_POINT，候选点: %#v", points)
	}
	if x := floatValue(t, point, "x"); math.Abs(x-85) > 1e-6 {
		t.Fatalf("x = %v，期望 85", x)
	}
	if y := floatValue(t, point, "y"); math.Abs(y-75) > 1e-6 {
		t.Fatalf("y = %v，期望 75", y)
	}
}

func TestExtractParentFeatureResolvesChildDynamicParameter(t *testing.T) {
	graph := map[string]any{
		"width": 100, "height": 100,
		"objects": []any{map[string]any{
			"id":     1,
			"type":   33,
			"bounds": []any{0.0, 0.0, 100.0, 100.0},
			"features": []any{map[string]any{
				"name":  []byte("input"),
				"value": []byte("PARENT_POINT"),
				"relations": []any{map[string]any{
					"kind": 1, "id": 2, "parameter": []byte("Tag"),
				}},
			}},
			"children": []any{map[string]any{
				"id":     2,
				"bounds": []any{10.0, 20.0, 10.0, 10.0},
				"dynamics": []any{map[string]any{
					"parameters": []any{map[string]any{
						"name": []byte("Tag"), "index": []byte("#0"), "text": []byte(""),
					}},
					"tags": []any{map[string]any{"name": []byte("#0")}},
				}},
			}},
		}},
	}
	points, issues, err := ExtractPoints(graph)
	if err != nil {
		t.Fatal(err)
	}
	names := pointNames(points)
	if _, ok := names["PARENT_POINT"]; !ok {
		t.Fatalf("父图元符号属性未解析到子图元动态参数，候选点: %#v", points)
	}
	if _, ok := names["#0"]; ok {
		t.Fatal("未展开的 #0 模板不应成为点位")
	}
	for _, issue := range issues {
		record := issue.(map[string]any)
		if record["raw"] == "#0" {
			t.Fatal("已解析的 #0 不应记录为问题")
		}
	}
}

func TestExtractPlaceholderIsNotAPointName(t *testing.T) {
	graph := map[string]any{
		"width": 100, "height": 100,
		"objects": []any{map[string]any{
			"id":     1,
			"bounds": []any{10.0, 20.0, 10.0, 10.0},
			"dynamics": []any{map[string]any{
				"conditions": []any{map[string]any{"tag": []byte("#0")}},
			}},
		}},
	}
	points, issues, err := ExtractPoints(graph)
	if err != nil {
		t.Fatal(err)
	}
	if len(points) != 0 {
		t.Fatalf("占位符不应成为点位: %#v", points)
	}
	if len(issues) != 1 {
		t.Fatalf("期望 1 条问题记录: %#v", issues)
	}
	record := issues[0].(map[string]any)
	if record["reason"] != "unresolved_or_non_identifier" || record["raw"] != "#0" {
		t.Fatalf("问题记录不符合预期: %#v", record)
	}
}

func TestExtractInvalidTransformIsReported(t *testing.T) {
	graph := map[string]any{
		"width": 100, "height": 100,
		"objects": []any{map[string]any{
			"id":           1,
			"bounds":       []any{10.0, 20.0, 10.0, 10.0},
			"change_count": 1,
			"changes":      []byte{},
			"dynamics": []any{map[string]any{
				"conditions": []any{map[string]any{"tag": []byte("WHATEVER")}},
			}},
		}},
	}
	points, issues, err := ExtractPoints(graph)
	if err != nil {
		t.Fatal(err)
	}
	if len(points) != 0 {
		t.Fatalf("变换无效时不应生成点位: %#v", points)
	}
	if len(issues) != 1 {
		t.Fatalf("期望 1 条问题记录: %#v", issues)
	}
	record := issues[0].(map[string]any)
	if record["reason"] != "invalid_transform" || record["raw"] != "变换记录长度不一致" {
		t.Fatalf("问题记录不符合预期: %#v", record)
	}
}

// TestExtractGoldenBytesEncoding 验证 golden 的 base64 字符串输入与 parse 的 []byte 输入等价。
func TestExtractGoldenBytesEncoding(t *testing.T) {
	native := rotatedGroupGraph()
	pointsNative, issuesNative, err := ExtractPoints(native)
	if err != nil {
		t.Fatal(err)
	}
	object := native["objects"].([]any)[0].(map[string]any)
	encodedObject := make(map[string]any, len(object))
	for key, value := range object {
		encodedObject[key] = value
	}
	encodedObject["changes"] = base64.StdEncoding.EncodeToString(object["changes"].([]byte))
	child := object["children"].([]any)[0].(map[string]any)
	encodedChild := make(map[string]any, len(child))
	for key, value := range child {
		encodedChild[key] = value
	}
	dynamic := child["dynamics"].([]any)[0].(map[string]any)
	conditions := dynamic["conditions"].([]any)
	encodedChild["dynamics"] = []any{map[string]any{
		"conditions": []any{encodeBytes(conditions[0].(map[string]any))},
	}}
	encodedObject["children"] = []any{encodedChild}
	encoded := map[string]any{"width": 100, "height": 100, "objects": []any{encodedObject}}

	pointsEncoded, issuesEncoded, err := ExtractPoints(encoded)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(pointsNative, pointsEncoded) {
		t.Fatalf("base64 输入与 []byte 输入结果不一致: []byte=%#v base64=%#v", pointsNative, pointsEncoded)
	}
	if !reflect.DeepEqual(issuesNative, issuesEncoded) {
		t.Fatalf("问题记录不一致: %#v vs %#v", issuesNative, issuesEncoded)
	}
}

// TestPySinCosMatchesReferenceLibm 固定 CPython math.sin/cos 在这些角度上的实测位模式。
// 组合矩阵的坐标要与参考 JSON 逐位一致，必须复现 libm 的舍入结果。
func TestPySinCosMatchesReferenceLibm(t *testing.T) {
	cases := []struct {
		degrees float64
		cosBits uint64
		sinBits uint64
	}{
		{0, 0x3ff0000000000000, 0x0000000000000000},
		{90, 0x3c91a62633145c07, 0x3ff0000000000000},
		{-90, 0x3c91a62633145c07, 0xbff0000000000000},
		{180, 0xbff0000000000000, 0x3ca1a62633145c07},
		{-180, 0xbff0000000000000, 0xbca1a62633145c07},
		{270, 0xbcaa79394c9e8a0a, 0xbff0000000000000},
		{-270, 0xbcaa79394c9e8a0a, 0x3ff0000000000000},
		{315, 0x3fe6a09e667f3bcb, 0xbfe6a09e667f3bce},
	}
	cache := newTrigCache()
	for _, item := range cases {
		angle := item.degrees * degreesToRadians
		if got := math.Float64bits(cache.pyCos(angle)); got != item.cosBits {
			t.Errorf("cos(%v°)=%#x，期望 %#x", item.degrees, got, item.cosBits)
		}
		if got := math.Float64bits(cache.pySin(angle)); got != item.sinBits {
			t.Errorf("sin(%v°)=%#x，期望 %#x", item.degrees, got, item.sinBits)
		}
	}
}

func TestDecodeTextGBK(t *testing.T) {
	// 信号通道1 的 GBK 编码，参考实现按 gbk 解码。
	raw := []byte{0xd0, 0xc5, 0xba, 0xc5, 0xcd, 0xa8, 0xb5, 0xc0, 0x31}
	if got := decodeText(raw); got != "信号通道1" {
		t.Fatalf("GBK 解码结果 = %q", got)
	}
	if got := decodeText(base64.StdEncoding.EncodeToString(raw)); got != "信号通道1" {
		t.Fatalf("base64 形式的 GBK 解码结果 = %q", got)
	}
	padded := []byte{0x00, 0x20, 0x44, 0x45, 0x4d, 0x4f, 0x5f, 0x31, 0x20, 0x0d, 0x0a}
	if got := decodeText(padded); got != "DEMO_1" {
		t.Fatalf("去空白结果 = %q", got)
	}
}

// TestExtractDeterministicOutput 防止未来改动用 map 遍历生成 points/issues 顺序：
// 参考实现按输入列表顺序输出，Go 侧多次调用必须完全一致。
func TestExtractDeterministicOutput(t *testing.T) {
	graph := rotatedGroupGraph()
	objects := graph["objects"].([]any)
	for index := 0; index < 5; index++ {
		digit := string(rune('0' + index))
		objects = append(objects, map[string]any{
			"id":     index + 10,
			"bounds": []any{float64(index), 20.0, 10.0, 10.0},
			"dynamics": []any{map[string]any{
				"parameters": []any{map[string]any{
					"name": []byte("Tag"), "index": []byte("#0"), "text": []byte("A" + digit),
				}},
				"conditions": []any{map[string]any{"tag": []byte("COND_" + digit)}},
			}},
		})
	}
	graph["objects"] = objects
	encode := func() string {
		points, issues, err := ExtractPoints(graph)
		if err != nil {
			t.Fatal(err)
		}
		raw, err := json.Marshal(map[string]any{"points": points, "issues": issues})
		if err != nil {
			t.Fatal(err)
		}
		return string(raw)
	}
	first := encode()
	for run := 0; run < 20; run++ {
		if current := encode(); current != first {
			t.Fatalf("第 %d 次调用输出顺序/内容不稳定", run+2)
		}
	}
}
