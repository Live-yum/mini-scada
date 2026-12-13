package render

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"image"
	imgcolor "image/color"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/image/bmp"
)

// 本文件回归"评审复核缺陷"：
//   - 多边形扫描按画布高度裁剪（极端坐标不再 CPU 挂死，画布内像素不变）；
//   - renderPNG 响应 ctx（取消后快速返回 context.Canceled，不输出 PNG）；
//   - BMP 预览支持（x/image/bmp），EMF/WMF 保持显式告警；
//   - kind 24/25/26/27/31 在畸形 4 坐标几何上返回对象级告警而不是 panic；
//   - stableSortBy 改为 O(n log n) 且 key 只预计算一次。

func buildBMPHeader(width, height int32) []byte {
	data := make([]byte, 54)
	copy(data[0:2], "BM")
	binary.LittleEndian.PutUint32(data[2:6], 54)
	binary.LittleEndian.PutUint32(data[10:14], 54)
	binary.LittleEndian.PutUint32(data[14:18], 40)
	binary.LittleEndian.PutUint32(data[18:22], uint32(width))
	binary.LittleEndian.PutUint32(data[22:26], uint32(height))
	binary.LittleEndian.PutUint16(data[26:28], 1)
	binary.LittleEndian.PutUint16(data[28:30], 24)
	return data
}

func encodeTestBMP(t *testing.T, width, height int, value imgcolor.NRGBA) []byte {
	t.Helper()
	source := image.NewNRGBA(image.Rect(0, 0, width, height))
	for y := 0; y < height; y++ {
		for x := 0; x < width; x++ {
			source.SetNRGBA(x, y, value)
		}
	}
	var buf bytes.Buffer
	if err := bmp.Encode(&buf, source); err != nil {
		t.Fatalf("构造测试 BMP 失败: %v", err)
	}
	return buf.Bytes()
}

func TestImageHeaderRejectsOversizedBMPBeforeDecode(t *testing.T) {
	data := buildBMPHeader(90000, 90000)
	started := time.Now()
	_, err := readImageHeader(data)
	elapsed := time.Since(started)
	if err == nil || !strings.Contains(err.Error(), "预算") {
		t.Fatalf("超大 BMP 尺寸头应在解码前被预算拒绝，实际: %v", err)
	}
	if strings.Contains(err.Error(), "解码失败") {
		t.Fatalf("尺寸校验应先于像素解码，实际: %v", err)
	}
	if elapsed > 2*time.Second {
		t.Fatalf("BMP 头校验耗时异常: %v", elapsed)
	}
}

func TestDecodeImageBMPStillWorks(t *testing.T) {
	data := encodeTestBMP(t, 4, 3, imgcolor.NRGBA{0, 0, 255, 255})
	source, format, frames, err := decodeImage(data)
	if err != nil {
		t.Fatalf("解码 BMP 失败: %v", err)
	}
	if format != "BMP" || frames != 1 || source.width != 4 || source.height != 3 {
		t.Fatalf("BMP 解码结果不符: %s %d %dx%d", format, frames, source.width, source.height)
	}
	value := source.at(0, 0)
	if value[0] != 0 || value[1] != 0 || value[2] != 255 || value[3] != 255 {
		t.Fatalf("BMP 像素不符: %v", value)
	}
}

func TestPaintImageBMP(t *testing.T) {
	data := encodeTestBMP(t, 4, 4, imgcolor.NRGBA{255, 0, 0, 255})
	canvas := newCanvas(4, 4, color{0, 0, 0, 255})
	object := map[string]any{"image_data": data}
	var warnings []string
	warning := func(message string) { warnings = append(warnings, message) }
	if err := paintImage(canvas, object, []float64{0, 0, 0, 0, 4, 4, 4, 4}, identity, 1, warning); err != nil {
		t.Fatalf("绘制 BMP 失败: %v", err)
	}
	if canvas.pixels[0] < 200 || canvas.pixels[1] > 50 || canvas.pixels[2] > 50 {
		t.Fatalf("应绘制 BMP 红色像素，实际 RGB=%d,%d,%d", canvas.pixels[0], canvas.pixels[1], canvas.pixels[2])
	}
}

// TestPaintImageWMFWarningExplicit 确认 EMF/WMF 保持显式"未支持"告警，不静默
// 丢弃（已知缺口）。
func TestPaintImageWMFWarningExplicit(t *testing.T) {
	canvas := newCanvas(4, 4, color{0, 0, 0, 255})
	object := map[string]any{"image_data": []byte{0xD7, 0xCD, 0xC6, 0x9A, 0, 0, 0, 0}}
	var warnings []string
	warning := func(message string) { warnings = append(warnings, message) }
	if err := paintImage(canvas, object, []float64{0, 0, 0, 0, 4, 4, 4, 4}, identity, 1, warning); err != nil {
		t.Fatalf("WMF 应告警跳过而不是返回错误: %v", err)
	}
	found := false
	for _, message := range warnings {
		if strings.Contains(message, "WMF") && strings.Contains(message, "已知缺口") {
			found = true
		}
	}
	if !found {
		t.Fatalf("WMF 缺少显式未支持告警，实际: %v", warnings)
	}
}

// TestRenderMalformedShortGeometry 用畸形 golden JSON 回归 kind 24/25/26/27/31
// 在 4 坐标几何上的越界 panic：应渲染成功并产生对象级告警。
func TestRenderMalformedShortGeometry(t *testing.T) {
	graph, err := loadGraph(filepath.Join("..", "testdata", "malformed", "analyze_short_geometry.json"))
	if err != nil {
		t.Fatalf("读取畸形 golden JSON: %v", err)
	}
	out, warnings, err := RenderPNG(graph)
	if err != nil {
		t.Fatalf("畸形几何应在对象级告警而不是整体失败: %v", err)
	}
	if len(out) == 0 {
		t.Fatal("预览 PNG 不应为空")
	}
	found := false
	for _, warning := range warnings {
		if strings.Contains(warning, "坐标点数量不足") {
			found = true
			if !strings.Contains(warning, "5 项") {
				t.Fatalf("24/25/26/27/31 五个畸形对象都应报告坐标不足，实际: %q", warning)
			}
		}
	}
	if !found {
		t.Fatalf("缺少坐标点数量不足的对象级告警，实际: %v", warnings)
	}
}

// stepContext 在前 n 次 Err() 调用后返回 context.Canceled，用于确定性地模拟
// "渲染进行中被取消"（不依赖真实计时/goroutine 竞争）。
type stepContext struct {
	context.Context
	calls int
	at    int
}

func (c *stepContext) Err() error {
	c.calls++
	if c.calls >= c.at {
		return context.Canceled
	}
	return nil
}

func TestRenderContextCancelledBeforeStart(t *testing.T) {
	graph, err := loadGraph(filepath.Join("..", "testdata", "malformed", "analyze_short_geometry.json"))
	if err != nil {
		t.Fatalf("读取畸形 golden JSON: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	started := time.Now()
	out, _, err := RenderWithOptionsContext(ctx, graph, Options{Scale: 1, Preview: true})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("已取消 context 应返回 context.Canceled，实际: %v", err)
	}
	if out != nil {
		t.Fatalf("取消后不应返回 PNG 输出，实际 %d 字节", len(out))
	}
	if elapsed := time.Since(started); elapsed > 2*time.Second {
		t.Fatalf("取消未及时返回: %v", elapsed)
	}
}

func TestRenderContextCancelledDuringRender(t *testing.T) {
	graph, err := loadGraph(filepath.Join("..", "testdata", "malformed", "analyze_short_geometry.json"))
	if err != nil {
		t.Fatalf("读取畸形 golden JSON: %v", err)
	}
	// 第 1 次 Err（入口）返回 nil，第 2 次（对象循环首次迭代）返回取消。
	ctx := &stepContext{Context: context.Background(), at: 2}
	started := time.Now()
	out, _, err := RenderWithOptionsContext(ctx, graph, Options{Scale: 1, Preview: true})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("渲染中取消应返回 context.Canceled，实际: %v", err)
	}
	if out != nil {
		t.Fatalf("取消后不应写完 PNG 输出，实际 %d 字节", len(out))
	}
	if elapsed := time.Since(started); elapsed > 2*time.Second {
		t.Fatalf("取消未及时返回: %v", elapsed)
	}
}

// TestPolygonSpansClipsExtremeYRange 验证 1e10 级别的 y 范围不会按上亿行扫描，
// 且画布内像素与原算法一致（等价于同形状但 y 较小的多边形）。
func TestPolygonSpansClipsExtremeYRange(t *testing.T) {
	const size = 32
	background := color{0, 0, 0, 255}
	red := color{255, 0, 0, 255}

	extreme := newCanvas(size, size, background)
	started := time.Now()
	extreme.fillPolygon([][2]float64{{0, 0}, {10, 0}, {10, 1e10}, {0, 1e10}}, red)
	if elapsed := time.Since(started); elapsed > 2*time.Second {
		t.Fatalf("极端 y 范围多边形扫描耗时异常（疑似未裁剪）: %v", elapsed)
	}

	normal := newCanvas(size, size, background)
	normal.fillPolygon([][2]float64{{0, 0}, {10, 0}, {10, 1000}, {0, 1000}}, red)

	if !bytes.Equal(extreme.pixels, normal.pixels) {
		t.Fatal("裁剪后的极端坐标多边形应与同形状小 y 多边形的画布内像素一致")
	}
	expected := newCanvas(size, size, background)
	for y := 0; y < size; y++ {
		expected.fillSpan(y, 0, 10, red)
	}
	if !bytes.Equal(extreme.pixels, expected.pixels) {
		t.Fatal("裁剪后多边形像素应与手工填充结果一致")
	}
}

// TestPolygonSpansExtremeXAndOffCanvas 验证 x 方向裁剪仍在、完全在画布外的
// 极端多边形不改变像素且快速返回。
func TestPolygonSpansExtremeXAndOffCanvas(t *testing.T) {
	const size = 16
	background := color{0, 0, 0, 255}
	red := color{255, 0, 0, 255}

	wide := newCanvas(size, size, background)
	started := time.Now()
	wide.fillPolygon([][2]float64{{-1e10, 0}, {1e10, 0}, {1e10, 10}, {-1e10, 10}}, red)
	if elapsed := time.Since(started); elapsed > 2*time.Second {
		t.Fatalf("极端 x 范围多边形扫描耗时异常: %v", elapsed)
	}
	for y := 0; y < 10; y++ {
		if wide.pixels[(y*size)*3] != 255 {
			t.Fatalf("第 %d 行应被铺满红色", y)
		}
	}

	for _, points := range [][][2]float64{
		{{0, -1e10}, {10, -1e10}, {10, -5}, {0, -5}},
		{{0, 1e5}, {10, 1e5}, {10, 1e10}, {0, 1e10}},
	} {
		canvas := newCanvas(size, size, background)
		before := append([]byte(nil), canvas.pixels...)
		started = time.Now()
		canvas.fillPolygon(points, red)
		if elapsed := time.Since(started); elapsed > 2*time.Second {
			t.Fatalf("画布外多边形应快速跳过，实际耗时: %v", elapsed)
		}
		if !bytes.Equal(before, canvas.pixels) {
			t.Fatal("完全在画布外的多边形不应改变画布像素")
		}
	}
}

// TestPolygonSpansStopsOnContextCancel 验证长多边形行循环会检查 ctx：已取消的
// 上下文下不产生任何行访问（避免取消后仍长时间扫描）。
func TestPolygonSpansStopsOnContextCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	visits := 0
	polygonSpans(ctx, [][2]float64{{0, 0}, {10, 0}, {10, 10}, {0, 10}}, 100, func(y, x0, x1 int) {
		visits++
	})
	if visits != 0 {
		t.Fatalf("已取消上下文下多边形扫描不应访问任何行，实际 %d 行", visits)
	}
}

// 直线/粗线光栅化的循环步数同样来自坐标；±1e10 端点必须被画布裁剪，
// 而不是按上亿步迭代（同类于 polygonSpans 的挂死修复）。
func TestStrokePolylineExtremeCoordinatesFinite(t *testing.T) {
	c := newCanvas(32, 32, color{255, 255, 255, 255})
	c.ctx = context.Background()
	started := time.Now()
	c.strokePolyline([][2]float64{{-1e10, -1e10}, {1e10, 1e10}}, color{0, 0, 0, 255}, 1)
	c.strokePolyline([][2]float64{{5, -1e10}, {5, 1e10}}, color{0, 0, 0, 255}, 5)
	c.strokePolyline([][2]float64{{-1e10, 7}, {1e10, 7}}, color{0, 0, 0, 255}, 3)
	if elapsed := time.Since(started); elapsed > 2*time.Second {
		t.Fatalf("极端坐标直线光栅化耗时异常（疑似未裁剪）: %v", elapsed)
	}
}

func TestStableSortByStableOrderAndPrecomputedKeys(t *testing.T) {
	values := []map[string]any{
		{"id": 1, "level": 3},
		{"id": 2, "level": 1},
		{"id": 3, "level": 2},
		{"id": 4, "level": 1},
		{"id": 5, "level": 3},
	}
	calls := 0
	stableSortBy(values, func(object map[string]any) int {
		calls++
		return object["level"].(int)
	})
	want := []int{2, 4, 3, 1, 5}
	for i, expected := range want {
		if values[i]["id"] != expected {
			t.Fatalf("稳定排序次序不符: 位置 %d = %v，期望 %d（完整次序: %v）", i, values[i]["id"], expected, values)
		}
	}
	if calls != len(values) {
		t.Fatalf("key 应只预计算一次（n 次），实际调用 %d 次", calls)
	}
}

func TestStableSortByLargeInputFiniteTime(t *testing.T) {
	const count = 20000
	values := make([]map[string]any, count)
	state := uint32(12345)
	for i := range values {
		state = state*1664525 + 1013904223
		values[i] = map[string]any{"id": i, "level": int(state % 1000)}
	}
	started := time.Now()
	stableSortBy(values, func(object map[string]any) int { return object["level"].(int) })
	elapsed := time.Since(started)
	if elapsed > 3*time.Second {
		t.Fatalf("20000 个对象的稳定排序耗时异常（疑似 O(n²)）: %v", elapsed)
	}
	for i := 1; i < len(values); i++ {
		if values[i-1]["level"].(int) > values[i]["level"].(int) {
			t.Fatalf("排序结果不是升序: 位置 %d", i)
		}
	}
}
