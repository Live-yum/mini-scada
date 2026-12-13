package render

import (
	"context"
	"fmt"
	"math"
	"sort"
)

// contextErr 返回 ctx 的取消原因；ctx 为 nil 时视为未取消（仅内部调用/测试
// 会传入 nil，渲染入口始终传入真实 context）。
func contextErr(ctx context.Context) error {
	if ctx == nil {
		return nil
	}
	return ctx.Err()
}

// maxRenderDrawPixels 是单次渲染中填充/描边的累计绘制像素预算。画布本身
// 最多 50M 像素（见 limits.go），预算取 200M（≈最大画布 4 倍），保证正常
// 画面即使多次大面积填充也不会被截断；异常图纸在覆盖约 2 亿像素后停止继续
// 绘制，把单任务绘制成本限制在确定范围（可被 worker 超时之外的软预算拦住）。
const maxRenderDrawPixels = 200_000_000

// color 表示 RGBA，与 Python 参考实现的 (r, g, b, a) 四元组同构。
type color [4]int

func colorOf(values []any) (color, error) {
	if len(values) != 4 {
		return color{}, fmt.Errorf("颜色长度不是4字节")
	}
	var out color
	for i := range out {
		v, ok := intValue(values[i])
		if !ok || v < 0 || v > 255 {
			return color{}, fmt.Errorf("颜色无效")
		}
		out[i] = v
	}
	return out, nil
}

// canvas 是 RGB 画布，对应参考实现里的 Pillow 图像模式 RGB。
type canvas struct {
	width  int
	height int
	pixels []uint8

	// imagePixels / layerPixels 记录本次渲染已计入预算的图片像素与中间
	// 图层像素累计量，用于单画面累计预算（见 limits.go）。累计超限后
	// 不再分配新的图片/图层，避免异常图纸把同进程拖垮。
	imagePixels int
	layerPixels int

	// drawPixels / drawBudgetHit 记录本次渲染中填充、粗线与圆盘光栅化实际
	// 覆盖的像素（或 DDA 步数）累计量。超过 maxRenderDrawPixels 后置位
	// drawBudgetHit，后续绘制直接跳过，避免异常图纸（多层宽管线、超大圆盘
	// 或多边形）把单次转换放大成海量绘制。
	drawPixels    int
	drawBudgetHit bool

	// ctx 是本次渲染的取消上下文；绘制长循环（多边形行、缩放行、字形、
	// 图层合成）通过 cancelErr 检查它，保证 renderPNGContext 的取消能及时
	// 中止并返回 context.Canceled，而不是写完整个 PNG。
	ctx context.Context
}

// cancelErr 返回画布关联的渲染上下文取消原因（未设置 ctx 时为 nil）。
func (c *canvas) cancelErr() error {
	if c == nil {
		return nil
	}
	return contextErr(c.ctx)
}

// newCanvas 分配画布像素缓冲。调用方应先用 newCanvasChecked 或
// RenderWithOptions 的尺寸校验取得明确错误；这里保留分配前兜底：超预算时
// 返回空画布，绝不分配超预算缓冲。
func newCanvas(width, height int, background color) *canvas {
	if err := checkCanvasSize(width, height); err != nil {
		return &canvas{}
	}
	c := &canvas{width: width, height: height, pixels: make([]uint8, width*height*3)}
	for i := 0; i < width*height; i++ {
		c.pixels[i*3] = uint8(background[0])
		c.pixels[i*3+1] = uint8(background[1])
		c.pixels[i*3+2] = uint8(background[2])
	}
	return c
}

// newCanvasChecked 在分配像素缓冲前校验画布宽高与像素预算，并返回明确错误。
func newCanvasChecked(width, height int, background color) (*canvas, error) {
	if err := checkCanvasSize(width, height); err != nil {
		return nil, err
	}
	return newCanvas(width, height, background), nil
}

// chargeImagePixels 累计本次渲染的图片像素预算（源图解码 + 目标缩放）。
// 超限返回错误，调用方应跳过该图片并产生图元告警。
func (c *canvas) chargeImagePixels(pixels int) error {
	if pixels <= 0 {
		return nil
	}
	if c.imagePixels > maxRenderImagePixels-pixels {
		return fmt.Errorf("单画面图片累计像素超过预算（已用 %d，本次 %d，上限 %d）", c.imagePixels, pixels, maxRenderImagePixels)
	}
	c.imagePixels += pixels
	return nil
}

// chargeLayerPixels 累计本次渲染的中间图层像素预算。超限返回 false，调用方
// 不应再合成新的中间图层。
func (c *canvas) chargeLayerPixels(pixels int) bool {
	if pixels <= 0 {
		return true
	}
	if c.layerPixels > maxRenderLayerPixels-pixels {
		return false
	}
	c.layerPixels += pixels
	return true
}

// chargeDrawPixels 累计本次渲染的填充/描边绘制预算。超限返回 false 并置位
// drawBudgetHit，调用方应停止继续绘制；底层绘制函数没有错误返回值，用该
// 返回值做"停止绘制"，由图元级告警说明未画完，而不是让转换整体失败。
func (c *canvas) chargeDrawPixels(pixels int) bool {
	if pixels <= 0 {
		return !c.drawBudgetHit
	}
	if c.drawBudgetHit || c.drawPixels > maxRenderDrawPixels-pixels {
		c.drawBudgetHit = true
		return false
	}
	c.drawPixels += pixels
	return true
}

// maxStrokeWidth 返回与画布规模相称的粗线宽度上限（像素）。异常图纸的
// 极端线宽会被夹取到该值，保证单条粗线的四边形/圆盘覆盖成本不超过几个
// 画布；正常图纸的线宽远小于该上限，像素结果不变。
func (c *canvas) maxStrokeWidth() float64 {
	return float64(c.width + c.height + 8)
}

// blend 按 source-over 规则混合单个像素，模拟 Pillow 的 RGBA 绘制模式。
func (c *canvas) blend(x, y int, value color) {
	if x < 0 || y < 0 || x >= c.width || y >= c.height {
		return
	}
	alpha := value[3]
	if alpha <= 0 {
		return
	}
	offset := (y*c.width + x) * 3
	if alpha >= 255 {
		c.pixels[offset] = uint8(value[0])
		c.pixels[offset+1] = uint8(value[1])
		c.pixels[offset+2] = uint8(value[2])
		return
	}
	for i := 0; i < 3; i++ {
		dst := int(c.pixels[offset+i])
		c.pixels[offset+i] = uint8((value[i]*alpha + dst*(255-alpha) + 127) / 255)
	}
}

// fillSpan 填充闭区间 [x0, x1] 的一行像素。区间先裁剪到画布，再按裁剪后
// 的宽度计入累计绘制预算（预算用尽后停止填充）。
func (c *canvas) fillSpan(y, x0, x1 int, value color) {
	if c == nil || c.width <= 0 || c.height <= 0 || value[3] <= 0 {
		return
	}
	if y < 0 || y >= c.height {
		return
	}
	if x0 > x1 {
		x0, x1 = x1, x0
	}
	if x0 < 0 {
		x0 = 0
	}
	if x1 >= c.width {
		x1 = c.width - 1
	}
	if x1 < x0 {
		return
	}
	if !c.chargeDrawPixels(x1 - x0 + 1) {
		return
	}
	for x := x0; x <= x1; x++ {
		c.blend(x, y, value)
	}
}

func absInt(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

// roundHalfAway 对应 C 的 int(x + 0.5)（正数）和 Pillow 的对称 DDA 取整。
func roundHalfAway(value float64) int {
	return int(math.Round(value))
}

// drawLine 用 Pillow 的对称 DDA 绘制 1 像素宽线段。
func (c *canvas) drawLine(x0, y0, x1, y1 int, value color) {
	if c == nil || c.width <= 0 || c.height <= 0 || value[3] <= 0 || c.drawBudgetHit {
		return
	}
	dx, dy := x1-x0, y1-y0
	steps := absInt(dx)
	if absInt(dy) > steps {
		steps = absInt(dy)
	}
	if steps == 0 {
		c.blend(x0, y0, value)
		return
	}
	// 异常图纸可给出 ±1e10 级端点；DDA 会按步数迭代上亿次。先按画布裁剪
	// （只影响画布外部分），正常坐标的线段保持原有取整/像素完全不变。
	if steps > 8*(c.width+c.height) {
		var ok bool
		x0, y0, x1, y1, ok = clipSegmentToCanvas(x0, y0, x1, y1, c.width, c.height)
		if !ok {
			return
		}
		dx, dy = x1-x0, y1-y0
		steps = absInt(dx)
		if absInt(dy) > steps {
			steps = absInt(dy)
		}
		if steps == 0 {
			c.blend(x0, y0, value)
			return
		}
	}
	// DDA 步数即本段的绘制工作量；计入累计预算后，异常图纸的大量长线段
	// 会在预算用尽后停止，而不是继续扫完所有步数。
	if !c.chargeDrawPixels(steps + 1) {
		return
	}
	for i := 0; i <= steps; i++ {
		if i&4095 == 0 {
			if err := c.cancelErr(); err != nil {
				return
			}
			if c.drawBudgetHit {
				return
			}
		}
		x := x0 + roundHalfAway(float64(dx)*float64(i)/float64(steps))
		y := y0 + roundHalfAway(float64(dy)*float64(i)/float64(steps))
		c.blend(x, y, value)
	}
}

// drawPolylineLines 绘制折线（每段一条 1 像素线）。
func (c *canvas) drawPolylineLines(points [][2]float64, value color) {
	if len(points) == 0 {
		return
	}
	x0, y0 := truncPoint(points[0])
	if len(points) == 1 {
		c.blend(x0, y0, value)
		return
	}
	for _, point := range points[1:] {
		x1, y1 := truncPoint(point)
		c.drawLine(x0, y0, x1, y1, value)
		x0, y0 = x1, y1
	}
}

func truncPoint(point [2]float64) (int, int) {
	// 与 polygonSpans 相同：坐标先饱和，避免 int(±1e10) 的实现相关结果和
	// 由此产生的上亿次 DDA 迭代。正常画布坐标行为不变。
	return scanCoordinate(point[0]), scanCoordinate(point[1])
}

// clipSegmentToCanvas 用 Cohen-Sutherland 把线段裁剪到画布矩形。仅在端点
// 远超画布时由 drawLine 调用，正常线段不会进入这里，因此既有像素结果不受
// 影响；对齐/取整仅用于恶意或异常坐标，不要求与画布外像素一致。
func clipSegmentToCanvas(x0, y0, x1, y1, width, height int) (int, int, int, int, bool) {
	if width <= 0 || height <= 0 {
		return 0, 0, 0, 0, false
	}
	xmin, ymin, xmax, ymax := 0, 0, width-1, height-1
	code := func(x, y int) int {
		out := 0
		if x < xmin {
			out |= 1
		} else if x > xmax {
			out |= 2
		}
		if y < ymin {
			out |= 4
		} else if y > ymax {
			out |= 8
		}
		return out
	}
	c0, c1 := code(x0, y0), code(x1, y1)
	for {
		if c0|c1 == 0 {
			return x0, y0, x1, y1, true
		}
		if c0&c1 != 0 {
			return 0, 0, 0, 0, false
		}
		out := c0
		if out == 0 {
			out = c1
		}
		var x, y float64
		switch {
		case out&8 != 0:
			if y1 == y0 {
				return 0, 0, 0, 0, false
			}
			x = float64(x0) + float64(x1-x0)*float64(ymax-y0)/float64(y1-y0)
			y = float64(ymax)
		case out&4 != 0:
			if y1 == y0 {
				return 0, 0, 0, 0, false
			}
			x = float64(x0) + float64(x1-x0)*float64(ymin-y0)/float64(y1-y0)
			y = float64(ymin)
		case out&2 != 0:
			if x1 == x0 {
				return 0, 0, 0, 0, false
			}
			y = float64(y0) + float64(y1-y0)*float64(xmax-x0)/float64(x1-x0)
			x = float64(xmax)
		default:
			if x1 == x0 {
				return 0, 0, 0, 0, false
			}
			y = float64(y0) + float64(y1-y0)*float64(xmin-x0)/float64(x1-x0)
			x = float64(xmin)
		}
		nx, ny := roundHalfAway(x), roundHalfAway(y)
		if out == c0 {
			x0, y0 = nx, ny
			c0 = code(x0, y0)
		} else {
			x1, y1 = nx, ny
			c1 = code(x1, y1)
		}
	}
}

// edgeCrossX 计算边在整数扫描线 y 处的 x，取整方式与 Pillow 的线条 DDA 一致。
func edgeCrossX(p0, p1 [2]int, y int) int {
	dx := p1[0] - p0[0]
	dy := p1[1] - p0[1]
	return p0[0] + roundHalfAway(float64(dx)*float64(y-p0[1])/float64(dy))
}

// maxScanCoordinate 是多边形扫描坐标的饱和上限。它远大于任何画布尺寸
// （单边 ≤16384），只用于把异常浮点坐标（可到 1e10 甚至更大）转 int 时保持
// 定义明确、并避免后续整数运算溢出；画布内正常坐标（≤100000）不受影响。
const maxScanCoordinate = 1 << 30

// scanCoordinate 把浮点坐标饱和截断为扫描用整数。
func scanCoordinate(value float64) int {
	if math.IsNaN(value) {
		return 0
	}
	if value > float64(maxScanCoordinate) {
		return maxScanCoordinate
	}
	if value < -float64(maxScanCoordinate) {
		return -maxScanCoordinate
	}
	return int(value)
}

// polygonSpans 按 Pillow ImageDraw.polygon 的整数栅格化规则遍历多边形覆盖的
// 每一行区间：顶点坐标截断为整数，中间行用半开区间统计交叉点，末行使用收尾
// 顶点，每对交叉点之间按闭区间填充。
//
// 扫描范围先夹到画布高度 [0,height-1]：异常图纸的坐标可到 ±1e10，若不裁剪
// 会按上亿行做无效交叉点计算（CPU 挂死）。夹取只影响画布外的行，画布内像素
// 与原算法一致；x 方向仍由 fillSpan/调用方裁剪。ctx 取消时尽快停止扫描。
func polygonSpans(ctx context.Context, points [][2]float64, height int, visit func(y, x0, x1 int)) {
	if len(points) < 3 || height <= 0 || visit == nil {
		return
	}
	pts := make([][2]int, len(points))
	ymin, ymax := math.MaxInt32, math.MinInt32
	for i, point := range points {
		pts[i] = [2]int{scanCoordinate(point[0]), scanCoordinate(point[1])}
		if pts[i][1] < ymin {
			ymin = pts[i][1]
		}
		if pts[i][1] > ymax {
			ymax = pts[i][1]
		}
	}
	if ymax < ymin {
		return
	}
	scanMin, scanMax := ymin, ymax
	if scanMin < 0 {
		scanMin = 0
	}
	if scanMax > height-1 {
		scanMax = height - 1
	}
	if scanMax < scanMin {
		return
	}
	n := len(pts)
	crossings := make([]int, 0, n)
	for y := scanMin; y <= scanMax; y++ {
		if y&63 == 0 {
			if err := contextErr(ctx); err != nil {
				return
			}
		}
		crossings = crossings[:0]
		if y == ymax {
			for i := 0; i < n; i++ {
				p0, p1 := pts[i], pts[(i+1)%n]
				if p0[1] == p1[1] {
					continue
				}
				if p0[1] == ymax {
					crossings = append(crossings, p0[0])
				}
				if p1[1] == ymax {
					crossings = append(crossings, p1[0])
				}
			}
		} else {
			for i := 0; i < n; i++ {
				p0, p1 := pts[i], pts[(i+1)%n]
				if p0[1] == p1[1] {
					continue
				}
				lo, hi := p0[1], p1[1]
				if lo > hi {
					lo, hi = hi, lo
				}
				if lo <= y && y < hi {
					crossings = append(crossings, edgeCrossX(p0, p1, y))
				}
			}
		}
		if len(crossings) < 2 {
			continue
		}
		sort.Ints(crossings)
		for i := 0; i+1 < len(crossings); i += 2 {
			visit(y, crossings[i], crossings[i+1])
		}
	}
}

// fillPolygon 用多边形规则填充画布。填充前先做画布裁剪：y 方向由
// polygonSpans 夹到 [0,height-1]，x 方向由 fillSpan 夹到 [0,width-1]；这里
// 再用包围盒早退掉完全在画布外的多边形，避免无意义的逐行交叉点计算。
// 每行裁剪后的宽度计入累计绘制预算。
func (c *canvas) fillPolygon(points [][2]float64, value color) {
	if c == nil || c.width <= 0 || c.height <= 0 || value[3] <= 0 || len(points) < 3 || c.drawBudgetHit {
		return
	}
	// 保留 ±1 余量：polygonSpans 用 int() 截断坐标，范围 (-1,0) 的点会被截断
	// 到 0 并仍可能画到第 0 行/列，早退条件不能改变这一既有行为。
	minX, minY := math.Inf(1), math.Inf(1)
	maxX, maxY := math.Inf(-1), math.Inf(-1)
	for _, point := range points {
		minX = math.Min(minX, point[0])
		maxX = math.Max(maxX, point[0])
		minY = math.Min(minY, point[1])
		maxY = math.Max(maxY, point[1])
	}
	if maxX < -1 || minX > float64(c.width) || maxY < -1 || minY > float64(c.height) {
		return
	}
	polygonSpans(c.ctx, points, c.height, func(y, x0, x1 int) {
		c.fillSpan(y, x0, x1, value)
	})
}

// fillPolygonF 用浮点坐标填充多边形（用于粗线带、图层蒙版等），
// 按像素中心命中规则确定是否覆盖，与 Pillow 截断整数的行为近似。
func (c *canvas) fillPolygonF(points [][2]float64, value color) {
	intPoints := make([][2]float64, len(points))
	for i, point := range points {
		intPoints[i] = [2]float64{math.Round(point[0]), math.Round(point[1])}
	}
	c.fillPolygon(intPoints, value)
}

// strokePolyline 绘制折线；width 是输出像素宽度（>=1）。
// 宽度 1 时使用 Pillow 的 DDA；更宽时按线段四边形近似（Pillow 的粗线算法）。
// 宽线先按画布规模夹取（maxStrokeWidth），逐段绘制受累计绘制预算约束。
func (c *canvas) strokePolyline(points [][2]float64, value color, width float64) {
	if c == nil || c.width <= 0 || c.height <= 0 || len(points) == 0 || value[3] <= 0 || c.drawBudgetHit {
		return
	}
	if width <= 1.0 {
		c.drawPolylineLines(points, value)
		return
	}
	// 粗线宽度也来自图纸；极端宽度会放大循环次数/圆盘面积，按画布规模
	// 设置上限，正常图纸（宽度远小于画布）不受影响。
	if maxWidth := c.maxStrokeWidth(); width > maxWidth {
		width = maxWidth
	}
	half := (width - 1) / 2 // 与 Pillow 的整数偏移一致
	startOffset := -math.Trunc(half)
	endOffset := startOffset + width - 1
	if endOffset < startOffset {
		endOffset = startOffset
	}
	widthInt := int(width)
	for i := 0; i+1 < len(points); i++ {
		if i&255 == 0 {
			if err := c.cancelErr(); err != nil {
				return
			}
			if c.drawBudgetHit {
				return
			}
		}
		p0, p1 := points[i], points[i+1]
		x0, y0 := truncPoint(p0)
		x1, y1 := truncPoint(p1)
		// 轴对齐粗线按 Pillow 的方向相关偏移规则逐行/逐列填充。
		if x0 == x1 || y0 == y1 {
			sign := 1
			if x0 == x1 && y1 < y0 {
				sign = -1
			} else if y0 == y1 && x1 < x0 {
				sign = -1
			}
			half := (widthInt - 1) / 2
			for k := 0; k < widthInt; k++ {
				offset := sign * (k - half)
				if y0 == y1 {
					c.fillSpan(y0+offset, minInt(x0, x1), maxInt(x0, x1), value)
				} else {
					ys, ye := minInt(y0, y1), maxInt(y0, y1)
					if ys < 0 {
						ys = 0
					}
					if ye >= c.height {
						ye = c.height - 1
					}
					if ys > ye {
						continue
					}
					if !c.chargeDrawPixels(ye - ys + 1) {
						return
					}
					for y := ys; y <= ye; y++ {
						c.blend(x0+offset, y, value)
					}
				}
				if c.drawBudgetHit {
					return
				}
			}
			continue
		}
		dx, dy := p1[0]-p0[0], p1[1]-p0[1]
		length := math.Hypot(dx, dy)
		if length < 1e-12 {
			c.blend(x0, y0, value)
			continue
		}
		nx, ny := -dy/length, dx/length
		quad := [][2]float64{
			{p0[0] + nx*startOffset, p0[1] + ny*startOffset},
			{p1[0] + nx*startOffset, p1[1] + ny*startOffset},
			{p1[0] + nx*endOffset, p1[1] + ny*endOffset},
			{p0[0] + nx*endOffset, p0[1] + ny*endOffset},
		}
		c.fillPolygonF(quad, value)
		if c.drawBudgetHit {
			return
		}
	}
}

// strokePolylineRound 绘制带圆角接头的粗折线（对应 Pillow 的 joint='curve'）。
// 圆角半径来自线宽，先按画布规模夹取宽度；每个接头圆盘都裁剪到画布并计入
// 累计绘制预算，避免宽线+多点的圆盘遍历被异常输入放大。
func (c *canvas) strokePolylineRound(points [][2]float64, value color, width float64) {
	if c == nil || c.width <= 0 || c.height <= 0 || c.drawBudgetHit {
		return
	}
	if maxWidth := c.maxStrokeWidth(); width > maxWidth {
		width = maxWidth
	}
	c.strokePolyline(points, value, width)
	if width <= 1.0 || len(points) < 3 || c.drawBudgetHit {
		return
	}
	radius := width / 2
	for i := 1; i+1 < len(points); i++ {
		if i&255 == 0 {
			if err := c.cancelErr(); err != nil {
				return
			}
			if c.drawBudgetHit {
				return
			}
		}
		c.fillDisk(points[i][0], points[i][1], radius, value)
	}
}

// fillDisk 以浮点圆心填充圆盘，内部用像素中心判定。
//
// 圆盘包围盒先与画布求交（cx/cy 可远在画布外、radius 可极大）：完全在画布外
// 直接早退，部分相交只遍历裁剪后的像素；裁剪不改变画布内像素（画布外像素
// 原本也会被 blend 丢弃）。裁剪后的包围盒面积先计入累计绘制预算，预算用尽
// 后不再绘制。非有限圆心/半径直接忽略，避免 int(NaN/±Inf) 产生无定义循环。
func (c *canvas) fillDisk(cx, cy, radius float64, value color) {
	if c == nil || c.width <= 0 || c.height <= 0 || radius <= 0 || value[3] <= 0 || c.drawBudgetHit {
		return
	}
	if !finite(cx) || !finite(cy) || !finite(radius) {
		return
	}
	left := math.Floor(cx - radius)
	right := math.Ceil(cx + radius)
	top := math.Floor(cy - radius)
	bottom := math.Ceil(cy + radius)
	if right < 0 || left > float64(c.width) || bottom < 0 || top > float64(c.height) {
		return
	}
	if left < 0 {
		left = 0
	}
	if top < 0 {
		top = 0
	}
	if right > float64(c.width-1) {
		right = float64(c.width - 1)
	}
	if bottom > float64(c.height-1) {
		bottom = float64(c.height - 1)
	}
	x0, x1 := int(left), int(right)
	y0, y1 := int(top), int(bottom)
	if x1 < x0 || y1 < y0 {
		return
	}
	if !c.chargeDrawPixels((x1 - x0 + 1) * (y1 - y0 + 1)) {
		return
	}
	r2 := radius * radius
	for y := y0; y <= y1; y++ {
		if y&63 == 0 {
			if err := c.cancelErr(); err != nil {
				return
			}
			if c.drawBudgetHit {
				return
			}
		}
		for x := x0; x <= x1; x++ {
			dx := float64(x) + 0.5 - cx
			dy := float64(y) + 0.5 - cy
			if dx*dx+dy*dy <= r2 {
				c.blend(x, y, value)
			}
		}
	}
}
