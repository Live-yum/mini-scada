package convert

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"mini-scada/internal/mgp/lang"

	"mini-scada/internal/mgp/internal/golden"
)

// 本文件移植 converter/tests/test_ht_export.py 与 test_ht_exact_overlay.py
// 的用例，用纯 Go 图结构覆盖管线、棒图、箭头、渐变、文字对齐与图层校验。

func packStyle(fill, brush, center uint32, end []byte, hatch, pattern, gradient uint32, start []byte, cx, cy float32) []byte {
	raw := make([]byte, 40)
	binary.LittleEndian.PutUint32(raw[0:4], fill)
	binary.LittleEndian.PutUint32(raw[4:8], brush)
	binary.LittleEndian.PutUint32(raw[8:12], center)
	copy(raw[12:16], end)
	binary.LittleEndian.PutUint32(raw[16:20], hatch)
	binary.LittleEndian.PutUint32(raw[20:24], pattern)
	binary.LittleEndian.PutUint32(raw[24:28], gradient)
	copy(raw[28:32], start)
	binary.LittleEndian.PutUint32(raw[32:36], math.Float32bits(cx))
	binary.LittleEndian.PutUint32(raw[36:40], math.Float32bits(cy))
	return raw
}

func solidStyle() []byte {
	return packStyle(1, 0, 0, []byte{0, 0, 0, 255}, 0, 0, 0, []byte{0, 0, 0, 255}, 0.5, 0.5)
}

func baseProperties() map[string]any {
	return map[string]any{
		"visible":    1,
		"pen_style":  solidStyle(),
		"fill_style": solidStyle(),
		"pen_width":  1.0,
		"need_frame": 1,
	}
}

func testObject(objectType, ident, level int) map[string]any {
	object := baseProperties()
	object["type"] = objectType
	object["id"] = ident
	object["level"] = level
	return object
}

func lineObject(ident, level int, points ...float64) map[string]any {
	object := testObject(22, ident, level)
	values := make([]any, len(points))
	for i, value := range points {
		values[i] = value
	}
	object["points"] = values
	object["arrows"] = []any{0, 0, 0, 0}
	return object
}

func testGraph(objects ...map[string]any) map[string]any {
	values := make([]any, len(objects))
	for i, object := range objects {
		values[i] = object
	}
	return map[string]any{
		"width":         100.0,
		"height":        50.0,
		"background":    map[string]any{"filled": 1, "brush_type": 0, "start_color": []any{255, 255, 255, 255}},
		"objects":       values,
		"parsed":        len(objects),
		"expected":      len(objects),
		"template_name": []byte{},
		"source_issues": []string{},
		"errors":        []string{},
	}
}

func recordsOf(t *testing.T, model map[string]any) []map[string]any {
	t.Helper()
	raw, ok := model["d"].([]any)
	if !ok {
		t.Fatalf("model d 不是数组")
	}
	records := make([]map[string]any, len(raw))
	for i, item := range raw {
		record, ok := item.(map[string]any)
		if !ok {
			t.Fatalf("记录 %d 不是对象", i)
		}
		records[i] = record
	}
	return records
}

func propsOf(t *testing.T, record map[string]any) map[string]any {
	t.Helper()
	props, ok := record["p"].(map[string]any)
	if !ok {
		t.Fatalf("记录缺少 p")
	}
	return props
}

func stylesOf(t *testing.T, record map[string]any) map[string]any {
	t.Helper()
	styles, ok := record["s"].(map[string]any)
	if !ok {
		t.Fatalf("记录缺少 s")
	}
	return styles
}

func TestExportHTOrderGroupsAndMirror(t *testing.T) {
	item := lineObject(4, 2, 0, 0, 10, 0)
	group := testObject(33, 3, 1)
	group["assembly_mode"] = 0
	group["children"] = []any{item}
	group["features"] = []any{}
	group["schemes"] = []any{}
	group["mirror"] = 2
	later := lineObject(2, 2, 20, 30, 40, 30)

	model, reasons, err := ExportHT(testGraph(later, group))
	if err != nil {
		t.Fatalf("ExportHT: %v", err)
	}
	records := recordsOf(t, model)
	classes := []string{}
	for _, record := range records {
		classes = append(classes, record["c"].(string))
	}
	wantClasses := []string{"ht.Node", "ht.Data", "ht.Shape", "ht.Shape"}
	if !reflectStringsEqual(classes, wantClasses) {
		t.Fatalf("记录顺序 %v != %v", classes, wantClasses)
	}
	childProps := propsOf(t, records[2])
	parent, ok := childProps["parent"].(map[string]any)
	if !ok || parent["__i"] != 2 {
		t.Fatalf("子图元 parent 不是 {__i: 2}: %#v", childProps["parent"])
	}
	points := childProps["points"].(map[string]any)["__a"].([]any)
	first := points[0].(map[string]any)
	second := points[1].(map[string]any)
	if first["x"] != 0.0 || first["y"] != 0.0 || second["x"] != -10.0 || second["y"] != 0.0 {
		t.Fatalf("镜像后坐标错误: %#v", points)
	}
	annotation, ok := records[3]["a"].(map[string]any)
	if !ok || annotation["mgp.id"] != 2 {
		t.Fatalf("mgp.id 标注错误: %#v", records[3]["a"])
	}
	if len(reasons) == 0 {
		t.Fatal("应报告未校验项")
	}
}

func TestExportHTPipeAndBar(t *testing.T) {
	pipe := testObject(40, 9, 1)
	pipe["points"] = []any{[]any{0.0, 0.0}, []any{10.0, 0.0}}
	pipe["closed"] = 0
	pipe["pen_width"] = 2.0
	pipe["pipe_inside_decoded"] = map[string]any{"start_color": []any{255, 0, 0, 255}}
	pipe["pipe_outside_decoded"] = map[string]any{"start_color": []any{0, 0, 0, 255}}
	bar := testObject(41, 10, 2)
	bar["points"] = []any{0.0, 0.0, 10.0, 0.0, 10.0, 20.0, 0.0, 20.0}
	bar["gap"] = []any{0, 0, 0, 0}
	bar["fill_direction"] = 0
	bar["show_scale"] = 1
	bar["scale_length"] = 1
	bar["min_scale"] = 0.0
	bar["max_scale"] = 100.0
	bar["current_value"] = 50.0
	bar["bar_fill"] = solidStyle()
	bar["bar_background"] = solidStyle()
	bar["bar_rect_line"] = solidStyle()

	model, reasons, err := ExportHT(testGraph(pipe, bar))
	if err != nil {
		t.Fatalf("ExportHT: %v", err)
	}
	records := recordsOf(t, model)
	pipeShapes, barShapes := 0, 0
	for _, record := range records {
		annotation, _ := record["a"].(map[string]any)
		if record["c"] != "ht.Shape" || annotation == nil {
			continue
		}
		switch annotation["mgp.type"] {
		case 40:
			pipeShapes++
		case 41:
			barShapes++
		}
	}
	if pipeShapes != 2 {
		t.Fatalf("管线描边层数 %d != 2", pipeShapes)
	}
	if barShapes != 3 {
		t.Fatalf("棒图矩形数 %d != 3", barShapes)
	}
	joined := strings.Join(reasons, "\n")
	if !strings.Contains(joined, "刻度") {
		t.Fatalf("缺少棒图刻度告警: %v", reasons)
	}
	if strings.Contains(joined, "转换失败") {
		t.Fatalf("管线/棒图不应转换失败: %v", reasons)
	}
}

func TestExportHTTextAlignmentAndFontStyle(t *testing.T) {
	text := testObject(31, 11, 1)
	text["points"] = []any{0.0, 0.0, 100.0, 0.0, 100.0, 20.0, 0.0, 20.0}
	text["content"] = []byte("abc")
	text["font_name"] = []byte("Arial")
	text["font_size"] = 12
	text["font_unit"] = 0
	text["font_style"] = 3
	text["color"] = []byte{0, 0, 0, 255}
	text["horizontal"] = 1
	text["vertical"] = 2

	model, _, err := ExportHT(testGraph(text))
	if err != nil {
		t.Fatalf("ExportHT: %v", err)
	}
	styles := stylesOf(t, recordsOf(t, model)[1])
	if styles["text.align"] != "center" || styles["text.vAlign"] != "bottom" {
		t.Fatalf("文字对齐错误: %#v", styles)
	}
	if !strings.HasPrefix(styles["text.font"].(string), "italic bold ") {
		t.Fatalf("字体样式错误: %v", styles["text.font"])
	}
}

func TestExportHTVerticalTextWarning(t *testing.T) {
	text := testObject(31, 11, 1)
	text["points"] = []any{0.0, 0.0, 20.0, 0.0, 20.0, 100.0, 0.0, 100.0}
	text["content"] = []byte("abc")
	text["font_name"] = []byte("Arial")
	text["font_size"] = 12
	text["font_unit"] = 0
	text["font_style"] = 0
	text["color"] = []byte{0, 0, 0, 255}
	text["horizontal"] = 1
	text["vertical"] = 0
	text["format_flags"] = 2

	_, reasons, err := ExportHT(testGraph(text))
	if err != nil {
		t.Fatalf("ExportHT: %v", err)
	}
	if !strings.Contains(strings.Join(reasons, "\n"), "竖排文字") {
		t.Fatalf("缺少竖排文字告警: %v", reasons)
	}
}

func TestExportHTLinearGradientDirection(t *testing.T) {
	gradient := packStyle(1, 4, 0, []byte{255, 0, 0, 255}, 0, 0, 2, []byte{0, 0, 255, 255}, 0.5, 0.5)
	rect := testObject(23, 12, 1)
	rect["points"] = []any{0.0, 0.0, 20.0, 0.0, 20.0, 20.0, 0.0, 20.0}
	rect["fill_style"] = gradient

	model, reasons, err := ExportHT(testGraph(rect))
	if err != nil {
		t.Fatalf("ExportHT: %v", err)
	}
	styles := stylesOf(t, recordsOf(t, model)[1])
	if styles["shape.gradient"] != "linear.southeast" {
		t.Fatalf("渐变方向错误: %#v", styles)
	}
	if styles["shape.background"] != "#ff0000" || styles["shape.gradient.color"] != "#0000ff" {
		t.Fatalf("渐变颜色错误: %#v", styles)
	}
	if !strings.Contains(strings.Join(reasons, "\n"), "线性渐变") {
		t.Fatalf("缺少渐变告警: %v", reasons)
	}
}

func TestExportHTUnhandledObjectIsReported(t *testing.T) {
	model, reasons, err := ExportHT(testGraph(map[string]any{"type": 900, "id": 7, "level": 1}))
	if err != nil {
		t.Fatalf("ExportHT: %v", err)
	}
	records := recordsOf(t, model)
	if len(records) != 1 {
		t.Fatalf("未支持图元不应生成记录: %d", len(records))
	}
	if !strings.Contains(strings.Join(reasons, "\n"), "900") {
		t.Fatalf("缺少未支持类型告警: %v", reasons)
	}
}

func TestExportHTApproximateBackground(t *testing.T) {
	graph := testGraph()
	graph["background"] = map[string]any{"filled": 0, "brush_type": 0, "start_color": []any{255, 255, 255, 255}}
	model, reasons, err := ExportHT(graph)
	if err != nil {
		t.Fatalf("ExportHT: %v", err)
	}
	if len(recordsOf(t, model)) != 1 {
		t.Fatalf("空白画布只有背景记录")
	}
	if !strings.Contains(strings.Join(reasons, "\n"), "画布背景采用近似纯色") {
		t.Fatalf("缺少背景告警: %v", reasons)
	}
}

func TestExportHTInvalidGeometryIsReported(t *testing.T) {
	object := testObject(23, 13, 1)
	object["points"] = []any{0.0, 0.0, math.NaN(), 0.0}
	model, reasons, err := ExportHT(testGraph(object))
	if err != nil {
		t.Fatalf("ExportHT: %v", err)
	}
	if len(recordsOf(t, model)) != 1 {
		t.Fatalf("非法坐标图元不应生成记录")
	}
	joined := strings.Join(reasons, "\n")
	if !strings.Contains(joined, "对象转换失败：坐标无效") || !strings.Contains(joined, "ID 13") {
		t.Fatalf("告警内容错误: %v", reasons)
	}
}

func TestExportHTLanguagePlaceholders(t *testing.T) {
	resolved, missing, err := lang.Resolve("@144@-@999999@")
	if err != nil {
		t.Fatalf("lang.Resolve: %v", err)
	}
	if resolved != "@144@-@999999@" || len(missing) != 2 || missing[0] != 144 || missing[1] != 999999 {
		t.Fatalf("语言占位符解析错误: %q %v", resolved, missing)
	}

	text := testObject(31, 14, 1)
	text["points"] = []any{0.0, 0.0, 100.0, 0.0, 100.0, 20.0, 0.0, 20.0}
	text["content"] = []byte("@144@")
	text["font_name"] = []byte("Arial")
	text["font_size"] = 12
	text["font_unit"] = 0
	text["font_style"] = 0
	text["color"] = []byte{0, 0, 0, 255}
	text["horizontal"] = 1
	text["vertical"] = 0
	model, _, err := ExportHT(testGraph(text))
	if err != nil {
		t.Fatalf("ExportHT: %v", err)
	}
	styles := stylesOf(t, recordsOf(t, model)[1])
	if styles["text"] != "@144@" {
		t.Fatalf("未提供语言表时应保留占位符: %#v", styles)
	}
}

func TestCurvedPointsCount(t *testing.T) {
	points := make([][2]float64, 11)
	for i := range points {
		points[i] = [2]float64{float64(i), float64(i % 3)}
	}
	curved, err := curvedPoints(points, 0.5, false)
	if err != nil {
		t.Fatalf("curvedPoints: %v", err)
	}
	if len(curved) != 121 {
		t.Fatalf("开放曲线点数 %d != 121", len(curved))
	}
	closed, err := curvedPoints(points, 0.5, true)
	if err != nil {
		t.Fatalf("curvedPoints: %v", err)
	}
	if len(closed) != 11*12+1 {
		t.Fatalf("闭合曲线点数 %d != %d", len(closed), 11*12+1)
	}
}

func TestCssColor(t *testing.T) {
	if got := cssColor([4]int{255, 0, 0, 255}); got != "#ff0000" {
		t.Fatalf("纯色格式错误: %s", got)
	}
	if got := cssColor([4]int{255, 0, 0, 128}); got != "rgba(255,0,0,0.50196)" {
		t.Fatalf("透明度格式错误: %s", got)
	}
}

func makeOverlayPNG(t *testing.T, width, height int) []byte {
	t.Helper()
	picture := image.NewRGBA(image.Rect(0, 0, width, height))
	for y := 0; y < height; y++ {
		for x := 0; x < width; x++ {
			picture.Set(x, y, color.RGBA{R: 0, G: 0, B: 255, A: 255})
		}
	}
	var output bytes.Buffer
	if err := png.Encode(&output, picture); err != nil {
		t.Fatalf("编码测试 PNG: %v", err)
	}
	return output.Bytes()
}

func overlayTestModel() map[string]any {
	return map[string]any{
		"v": htVersion,
		"p": map[string]any{},
		"d": []any{
			map[string]any{"c": "ht.Node", "i": 1, "p": map[string]any{"name": "MGP 页面背景", "width": 10, "height": 5}},
			map[string]any{"c": "ht.Text", "i": 2, "p": map[string]any{"position": map[string]any{"x": 5, "y": 2}}},
		},
	}
}

func TestMakePNGOverlayLayers(t *testing.T) {
	model := overlayTestModel()
	result, _, err := MakePNGOverlay(model, makeOverlayPNG(t, 10, 5))
	if err != nil {
		t.Fatalf("MakePNGOverlay: %v", err)
	}
	records := recordsOf(t, result)
	if _, exists := propsOf(t, records[0])["name"]; exists {
		t.Fatalf("背景记录仍保留 name")
	}
	if propsOf(t, records[1])["layer"] != editableLayerName {
		t.Fatalf("可编辑图层未标注: %#v", propsOf(t, records[1]))
	}
	if len(records) != 3 {
		t.Fatalf("外观模型记录数 %d != 3", len(records))
	}
	pngProps := propsOf(t, records[2])
	if pngProps["layer"] != pngLayerName {
		t.Fatalf("PNG 图层名错误: %#v", pngProps)
	}
	if !strings.HasPrefix(pngProps["image"].(string), pngDataPrefix) {
		t.Fatalf("PNG 图层缺少 data URI")
	}
	if pngProps["width"] != 10.0 || pngProps["height"] != 5.0 {
		t.Fatalf("PNG 图层尺寸错误: %#v", pngProps)
	}
	layers := result["p"].(map[string]any)["layers"].([]any)
	if layers[0].(map[string]any)["visible"] != false || layers[1].(map[string]any)["visible"] != true {
		t.Fatalf("图层可见性错误: %#v", layers)
	}
	// 输入模型不能被修改。
	if propsOf(t, recordsOf(t, model)[0])["name"] != backgroundName {
		t.Fatalf("MakePNGOverlay 修改了输入模型")
	}
	if _, _, err := MakePNGOverlay(model, makeOverlayPNG(t, 11, 5)); err == nil || !strings.Contains(err.Error(), "尺寸") {
		t.Fatalf("尺寸不一致时错误 = %v", err)
	}
}

func TestMakePNGOverlayRejectsInvalidModels(t *testing.T) {
	if _, _, err := MakePNGOverlay(map[string]any{}, makeOverlayPNG(t, 10, 5)); err == nil {
		t.Fatal("缺少 d 时应报错")
	}
	model := overlayTestModel()
	model["p"] = map[string]any{"layers": []any{map[string]any{"name": "x"}}}
	if _, _, err := MakePNGOverlay(model, makeOverlayPNG(t, 10, 5)); err == nil || !strings.Contains(err.Error(), "图层") {
		t.Fatalf("已有图层时应报错, err=%v", err)
	}
	missing := overlayTestModel()
	records := missing["d"].([]any)
	records[0].(map[string]any)["p"] = map[string]any{"name": "别的背景", "width": 10, "height": 5}
	if _, _, err := MakePNGOverlay(missing, makeOverlayPNG(t, 10, 5)); err == nil || !strings.Contains(err.Error(), "页面背景") {
		t.Fatalf("背景不符时应报错, err=%v", err)
	}
}

func reflectStringsEqual(left, right []string) bool {
	if len(left) != len(right) {
		return false
	}
	for i := range left {
		if left[i] != right[i] {
			return false
		}
	}
	return true
}

// 确保测试文件仍能通过 golden 包读取 JSON（保持 import 使用）。
var _ = golden.Normalize
var _ = json.Marshal
var _ = os.ReadFile
var _ = filepath.Join

func TestExportHTLineArrows(t *testing.T) {
	line := testObject(22, 15, 1)
	line["points"] = []any{0.0, 0.0, 100.0, 0.0}
	line["arrows"] = []any{1, 10, 1, 10}

	model, reasons, err := ExportHT(testGraph(line))
	if err != nil {
		t.Fatalf("ExportHT: %v", err)
	}
	records := recordsOf(t, model)
	if len(records) != 4 {
		t.Fatalf("箭头三角形记录数错误: 共 %d 条", len(records))
	}
	for _, record := range records[2:] {
		styles := stylesOf(t, record)
		if styles["shape.background"] != "#000000" || styles["shape.border.width"] != 0 {
			t.Fatalf("箭头三角形样式错误: %#v", styles)
		}
		if propsOf(t, record)["closePath"] != true {
			t.Fatalf("箭头三角形应闭合")
		}
	}
	if !strings.Contains(strings.Join(reasons, "\n"), "线段箭头已转换为三角形") {
		t.Fatalf("缺少箭头告警: %v", reasons)
	}

	unknown := testObject(22, 16, 1)
	unknown["points"] = []any{0.0, 0.0, 100.0, 0.0}
	unknown["arrows"] = []any{2, 10, 0, 10}
	if _, reasons, err := ExportHT(testGraph(unknown)); err != nil {
		t.Fatalf("ExportHT: %v", err)
	} else if !strings.Contains(strings.Join(reasons, "\n"), "线段箭头样式 2 尚未实现") {
		t.Fatalf("缺少未知箭头样式告警: %v", reasons)
	}
}

func TestExportHTDashPattern(t *testing.T) {
	rect := testObject(23, 17, 1)
	rect["points"] = []any{0.0, 0.0, 20.0, 0.0, 20.0, 20.0, 0.0, 20.0}
	rect["dash_style"] = 1
	rect["dash_size"] = 2.0
	model, reasons, err := ExportHT(testGraph(rect))
	if err != nil {
		t.Fatalf("ExportHT: %v", err)
	}
	styles := stylesOf(t, recordsOf(t, model)[1])
	pattern, ok := styles["shape.border.pattern"].([]any)
	if !ok || len(pattern) != 2 || pattern[0] != 6.0 || pattern[1] != 2.0 {
		t.Fatalf("虚线样式错误: %#v", styles["shape.border.pattern"])
	}
	if !strings.Contains(strings.Join(reasons, "\n"), "虚线样式尚未对照") {
		t.Fatalf("缺少虚线告警: %v", reasons)
	}
}

func TestExportHTMissingStyleIsReported(t *testing.T) {
	object := testObject(23, 18, 1)
	delete(object, "fill_style")
	object["points"] = []any{0.0, 0.0, 20.0, 0.0, 20.0, 20.0, 0.0, 20.0}
	model, reasons, err := ExportHT(testGraph(object))
	if err != nil {
		t.Fatalf("ExportHT: %v", err)
	}
	if len(recordsOf(t, model)) != 1 {
		t.Fatalf("缺少样式时不应生成图元记录")
	}
	joined := strings.Join(reasons, "\n")
	if !strings.Contains(joined, "对象转换失败") || !strings.Contains(joined, "fill_style") {
		t.Fatalf("缺少样式缺失告警: %v", reasons)
	}
}
