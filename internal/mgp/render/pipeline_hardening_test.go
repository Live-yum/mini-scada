package render

import (
	"bytes"
	"math"
	"strings"
	"testing"
	"time"
)

// 本文件是 F-10 的回归测试：圆角管线（paintPipe）与圆盘/多边形填充的绘制
// 成本必须有确定上界——按画布裁剪、按画布规模限制点数/层数/线宽，并用
// canvas 的累计绘制预算兜底；正常 MGP 画面的像素/指标不回归（golden 对照见
// render_parity_test.go）。测试只构造有限规模的异常数据，不做真实高资源压测，
// 用"受限时间内完成 + 画布像素不被越界改写"作为断言。

// pipeTestObject 构造 paintPipe 需要的最小图元。
func pipeTestObject(points [][2]float64, width float64, closed bool) map[string]any {
	list := make([]any, len(points))
	for i, point := range points {
		list[i] = []any{point[0], point[1]}
	}
	closedFlag := 0
	if closed {
		closedFlag = 1
	}
	return map[string]any{
		"type":                 40,
		"points":               list,
		"pen_width":            width,
		"closed":               closedFlag,
		"pipe_inside_decoded":  map[string]any{"start_color": []any{255, 0, 0, 255}},
		"pipe_outside_decoded": map[string]any{"start_color": []any{0, 0, 255, 255}},
	}
}

// TestPaintPipeFarOffCanvasFiniteTime 验证离画布很远的多点宽管线在进入逐层
// 描边前按包围盒早退：耗时有界且不改变任何画布像素。
func TestPaintPipeFarOffCanvasFiniteTime(t *testing.T) {
	const size = 32
	image := newCanvas(size, size, color{10, 20, 30, 255})
	before := append([]byte(nil), image.pixels...)
	points := make([][2]float64, 400)
	for i := range points {
		points[i] = [2]float64{50000 + float64(i), 60000 + float64(i*2)}
	}
	var warnings []string
	started := time.Now()
	err := paintPipe(image, pipeTestObject(points, 800, true), 1, identity, func(message string) {
		warnings = append(warnings, message)
	})
	if err != nil {
		t.Fatalf("远画布管线应早退而不是报错: %v", err)
	}
	elapsed := time.Since(started)
	t.Logf("远画布 400 点宽 800 管线耗时 %v", elapsed)
	if elapsed > 2*time.Second {
		t.Fatalf("远画布多点宽管线耗时异常（疑似未裁剪）: %v", elapsed)
	}
	if !bytes.Equal(before, image.pixels) {
		t.Fatal("完全在画布外的管线不应改变画布像素")
	}
	if !warningsContain(warnings, "完全在画布外") {
		t.Fatalf("应记录管线完全在画布外的告警，实际: %v", warnings)
	}
}

// TestPaintPipeSmallCanvasWideLineBounded 验证小画布 + 多点 + 最大合法线宽：
// 线宽按画布规模夹取、层数/点数受限、圆盘裁剪到画布，整体在受限时间内完成，
// 且确实在画布内绘制了内容（不是全部早退）。
func TestPaintPipeSmallCanvasWideLineBounded(t *testing.T) {
	const size = 32
	image := newCanvas(size, size, color{10, 20, 30, 255})
	before := append([]byte(nil), image.pixels...)
	// 400 点低于 32×32 画布的点数上限（8*(32+32+8)=576），但配合线宽 1000
	// 会形成大量描边层与圆盘；限制生效后成本必须有界。
	points := make([][2]float64, 400)
	for i := range points {
		x := float64((i*7)%size) + 0.5
		y := float64((i*11)%size) + 0.5
		points[i] = [2]float64{x, y}
	}
	started := time.Now()
	err := paintPipe(image, pipeTestObject(points, 1000, true), 1, identity, func(string) {})
	if err != nil {
		t.Fatalf("小画布宽管线不应报错（应裁剪后绘制）: %v", err)
	}
	elapsed := time.Since(started)
	t.Logf("32×32 画布 400 点宽 1000 管线耗时 %v，累计绘制 %d 像素", elapsed, image.drawPixels)
	if elapsed > 3*time.Second {
		t.Fatalf("小画布大线宽多点管线耗时异常（疑似未限制层数/线宽/圆盘）: %v", elapsed)
	}
	if bytes.Equal(before, image.pixels) {
		t.Fatal("画布内的宽管线应绘制出内容（不应全部早退）")
	}
	if image.drawPixels > maxRenderDrawPixels+size*size {
		t.Fatalf("绘制预算计数异常: %d", image.drawPixels)
	}
}

// TestPaintPipePointLimitByCanvasSize 验证点数上限随画布规模收紧：小画布上
// 的超多点管线在逐层描边前被明确拒绝。
func TestPaintPipePointLimitByCanvasSize(t *testing.T) {
	image := newCanvas(8, 8, color{0, 0, 0, 255})
	limit := pipelinePointLimit(image)
	points := make([][2]float64, limit+1)
	for i := range points {
		points[i] = [2]float64{float64(i % 8), float64(i % 8)}
	}
	err := paintPipe(image, pipeTestObject(points, 2, false), 1, identity, func(string) {})
	if err == nil || !strings.Contains(err.Error(), "画布规模预算") {
		t.Fatalf("小画布超多点管线应被点数预算拒绝，实际: %v", err)
	}
	// 大画布回落到既有绝对上限 maxPipePoints。
	if got := pipelinePointLimit(newCanvas(1916, 980, color{0, 0, 0, 255})); got != maxPipePoints {
		t.Fatalf("常规画布点数上限应回落到 %d，实际 %d", maxPipePoints, got)
	}
}

// TestPaintPipeExistingDrawBudgetStopsImmediately 验证累计绘制预算耗尽后
// paintPipe 不再绘制，只记录告警（复用 canvas 的 charge 机制）。
func TestPaintPipeExistingDrawBudgetStopsImmediately(t *testing.T) {
	const size = 32
	image := newCanvas(size, size, color{10, 20, 30, 255})
	image.drawPixels = maxRenderDrawPixels
	before := append([]byte(nil), image.pixels...)
	var warnings []string
	started := time.Now()
	err := paintPipe(image, pipeTestObject([][2]float64{{2, 2}, {30, 30}}, 6, false), 1, identity, func(message string) {
		warnings = append(warnings, message)
	})
	if err != nil {
		t.Fatalf("预算耗尽时应跳过绘制而不是报错: %v", err)
	}
	if elapsed := time.Since(started); elapsed > 2*time.Second {
		t.Fatalf("预算耗尽后应立即跳过，实际耗时: %v", elapsed)
	}
	if !bytes.Equal(before, image.pixels) {
		t.Fatal("预算耗尽后不应再改变画布像素")
	}
	if !image.drawBudgetHit {
		t.Fatal("应置位绘制预算耗尽标记")
	}
	if !warningsContain(warnings, "绘制累计预算") {
		t.Fatalf("应记录绘制预算告警，实际: %v", warnings)
	}
}

// TestPaintPipeNormalStillDraws 是常规管线像素不回归的守护：正常线宽/点数
// 下仍按多层描边绘制，未触发预算，且两次渲染结果一致。
func TestPaintPipeNormalStillDraws(t *testing.T) {
	const size = 64
	draw := func() *canvas {
		image := newCanvas(size, size, color{10, 20, 30, 255})
		points := [][2]float64{{8, 32}, {24, 32}, {40, 20}, {56, 32}}
		if err := paintPipe(image, pipeTestObject(points, 4, false), 1, identity, func(string) {}); err != nil {
			t.Fatalf("常规管线应成功绘制: %v", err)
		}
		return image
	}
	first, second := draw(), draw()
	if !bytes.Equal(first.pixels, second.pixels) {
		t.Fatal("相同输入两次渲染像素应一致")
	}
	if first.drawBudgetHit {
		t.Fatal("常规管线不应触发绘制预算")
	}
	if first.drawPixels <= 0 || first.drawPixels > maxRenderDrawPixels {
		t.Fatalf("常规管线绘制预算计数异常: %d", first.drawPixels)
	}
	// 水平段 y=32 上应出现偏红的管线像素（inside 色）。
	offset := (32*size + 16) * 3
	if first.pixels[offset] <= first.pixels[offset+2] {
		t.Fatalf("常规管线应绘制 inside 红色，实际 RGB=%d,%d,%d", first.pixels[offset], first.pixels[offset+1], first.pixels[offset+2])
	}
}

// TestFillDiskClippedToCanvas 验证圆盘包围盒先与画布求交：
//   - 远在画布外的圆盘快速早退且不改像素；
//   - 极大半径圆盘只遍历裁剪后的画布并铺满画布；
//   - 正常圆盘像素与"像素中心命中"逐像素判定完全一致（裁剪不改变画布内像素）。
func TestFillDiskClippedToCanvas(t *testing.T) {
	background := color{10, 20, 30, 255}
	red := color{255, 0, 0, 255}

	off := newCanvas(16, 16, background)
	before := append([]byte(nil), off.pixels...)
	started := time.Now()
	off.fillDisk(1e6, -1e6, 5000, red)
	off.fillDisk(1e9, 1e9, 1e9, red)
	off.fillDisk(-1e9, 4, 1e9, red)
	elapsed := time.Since(started)
	t.Logf("画布外/极大半径圆盘耗时 %v", elapsed)
	if elapsed > time.Second {
		t.Fatalf("画布外圆盘应快速早退，实际耗时: %v", elapsed)
	}
	if !bytes.Equal(before, off.pixels) {
		t.Fatal("完全在画布外的圆盘不应改变画布像素")
	}

	huge := newCanvas(16, 16, background)
	huge.fillDisk(8, 8, 1e9, red)
	for i := 0; i < 16*16; i++ {
		offset := i * 3
		if huge.pixels[offset] != 255 || huge.pixels[offset+1] != 0 || huge.pixels[offset+2] != 0 {
			t.Fatalf("极大半径圆盘应铺满画布，像素 %d = %d,%d,%d", i, huge.pixels[offset], huge.pixels[offset+1], huge.pixels[offset+2])
		}
	}

	const size = 32
	normal := newCanvas(size, size, background)
	const cx, cy, radius = 10.2, 8.7, 5.5
	normal.fillDisk(cx, cy, radius, red)
	r2 := radius * radius
	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			dx := float64(x) + 0.5 - cx
			dy := float64(y) + 0.5 - cy
			want := dx*dx+dy*dy <= r2
			offset := (y*size + x) * 3
			got := normal.pixels[offset] == 255 && normal.pixels[offset+1] == 0 && normal.pixels[offset+2] == 0
			if got != want {
				t.Fatalf("圆盘像素 (%d,%d) 裁剪前后不一致: got=%v want=%v", x, y, got, want)
			}
		}
	}
}

// TestFillDiskNonFiniteIgnored 验证非有限圆心/半径不会进入无定义的整数循环。
func TestFillDiskNonFiniteIgnored(t *testing.T) {
	image := newCanvas(16, 16, color{10, 20, 30, 255})
	before := append([]byte(nil), image.pixels...)
	started := time.Now()
	image.fillDisk(math.NaN(), 4, 5, color{255, 0, 0, 255})
	image.fillDisk(4, math.Inf(1), 5, color{255, 0, 0, 255})
	image.fillDisk(4, 4, math.Inf(1), color{255, 0, 0, 255})
	if elapsed := time.Since(started); elapsed > time.Second {
		t.Fatalf("非有限圆参数应快速忽略，实际耗时: %v", elapsed)
	}
	if !bytes.Equal(before, image.pixels) {
		t.Fatal("非有限圆参数不应改变画布像素")
	}
}

// TestCanvasDrawBudgetStopsFill 验证 fillSpan/fillPolygon 的累计绘制预算：
// 预算不足时不再填充，并置位 drawBudgetHit。
func TestCanvasDrawBudgetStopsFill(t *testing.T) {
	image := newCanvas(32, 32, color{10, 20, 30, 255})
	image.drawPixels = maxRenderDrawPixels - 10
	before := append([]byte(nil), image.pixels...)
	image.fillPolygon([][2]float64{{0, 0}, {32, 0}, {32, 32}, {0, 32}}, color{255, 0, 0, 255})
	if !image.drawBudgetHit {
		t.Fatal("超过累计绘制预算应置位 drawBudgetHit")
	}
	if !bytes.Equal(before, image.pixels) {
		t.Fatal("超过累计绘制预算后不应再填充像素")
	}
}

// TestFillSpanChargesOnlyClippedPixels 验证 fillSpan 只按裁剪到画布后的像素
// 宽度计入预算，画布外的行/列不计费、不绘制。
func TestFillSpanChargesOnlyClippedPixels(t *testing.T) {
	image := newCanvas(8, 8, color{10, 20, 30, 255})
	image.fillSpan(0, -100, 100, color{255, 0, 0, 255})
	if image.drawPixels != 8 {
		t.Fatalf("整行裁剪后应只计 8 像素，实际 %d", image.drawPixels)
	}
	image.fillSpan(-5, 0, 7, color{255, 0, 0, 255})
	image.fillSpan(100, 0, 7, color{255, 0, 0, 255})
	image.fillSpan(2, 20, 30, color{255, 0, 0, 255}) // 整段在画布右侧
	if image.drawPixels != 8 {
		t.Fatalf("画布外行/空区间不应计入预算，实际 %d", image.drawPixels)
	}
}

// TestFillPolygonOffCanvasEarlyExit 验证完全在画布外的多边形（x 或 y 方向
// 远离画布）早退，耗时受限且不改像素。
func TestFillPolygonOffCanvasEarlyExit(t *testing.T) {
	image := newCanvas(16, 16, color{10, 20, 30, 255})
	before := append([]byte(nil), image.pixels...)
	started := time.Now()
	image.fillPolygon([][2]float64{{1000, 1000}, {1010, 1000}, {1010, 1010}, {1000, 1010}}, color{255, 0, 0, 255})
	image.fillPolygon([][2]float64{{-1000, 2}, {-990, 2}, {-990, 8}, {-1000, 8}}, color{255, 0, 0, 255})
	image.fillPolygon([][2]float64{{0, -1e9}, {8, -1e9}, {8, -1e9 + 10}, {0, -1e9 + 10}}, color{255, 0, 0, 255})
	if elapsed := time.Since(started); elapsed > time.Second {
		t.Fatalf("画布外多边形应早退，实际耗时: %v", elapsed)
	}
	if !bytes.Equal(before, image.pixels) {
		t.Fatal("画布外多边形不应改变画布像素")
	}
}

func warningsContain(warnings []string, substring string) bool {
	for _, warning := range warnings {
		if strings.Contains(warning, substring) {
			return true
		}
	}
	return false
}
