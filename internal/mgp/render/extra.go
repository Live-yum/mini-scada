package render

import (
	"fmt"
	"math"
)

const (
	// maxPipePoints 是管线折线的绝对点数上限（与既有校验保持一致）。
	maxPipePoints = 10000
)

// pipelinePointLimit 返回与画布规模相称的管线点数上限：正常图纸的管线点数
// 远低于该值；异常图纸的超多点折线在进入逐层描边前就被拒绝，保证
// O(点数×层数×画布) 的绘制成本有界。小画布上限更低，大画布回落到既有
// maxPipePoints。
func pipelinePointLimit(image *canvas) int {
	limit := 8 * (image.width + image.height + 8)
	if limit < 64 {
		limit = 64
	}
	if limit > maxPipePoints {
		limit = maxPipePoints
	}
	return limit
}

// pipelineLayerLimit 返回与画布规模相称的多层描边层数上限：每层都要按线宽
// 重复描边并绘制圆角圆盘，层数随画布尺寸增长，但不超过既有 1000 的上限。
func pipelineLayerLimit(image *canvas) int {
	limit := (image.width + image.height) / 2
	if limit < 1 {
		limit = 1
	}
	if limit > 1000 {
		limit = 1000
	}
	return limit
}

// polylineIntersectsCanvas 判断折线（含描边宽度余量）的包围盒是否与画布
// 相交；完全远离画布的管线可整段跳过，不进入任何逐层描边/圆盘绘制。
func polylineIntersectsCanvas(points [][2]float64, width, height int, margin float64) bool {
	if len(points) == 0 || width <= 0 || height <= 0 {
		return false
	}
	minX, minY := math.Inf(1), math.Inf(1)
	maxX, maxY := math.Inf(-1), math.Inf(-1)
	for _, point := range points {
		minX = math.Min(minX, point[0])
		maxX = math.Max(maxX, point[0])
		minY = math.Min(minY, point[1])
		maxY = math.Max(maxY, point[1])
	}
	return maxX >= -margin && minX <= float64(width)+margin && maxY >= -margin && minY <= float64(height)+margin
}

// paintExtra 对应 mgp_convert.extra_render.paint_extra（类型 40 管道 / 41 棒图）。
func paintExtra(image *canvas, object map[string]any, scale float64, matrix [6]float64, warning warningFunc) error {
	if err := image.cancelErr(); err != nil {
		return err
	}
	switch getInt(object, "type", 0) {
	case 40:
		return paintPipe(image, object, scale, matrix, warning)
	case 41:
		return paintBar(image, object, scale, matrix, warning)
	}
	return fmt.Errorf("不支持的附加图元")
}

// paintPipe 对应 extra_render._pipe。
func paintPipe(image *canvas, object map[string]any, scale float64, matrix [6]float64, warning warningFunc) error {
	warning("管线多层描边为近似效果，曲线及颜色尚未经原画面对照")
	points, err := pointsPairs(object)
	if err != nil {
		return err
	}
	if len(points) < 2 {
		warning("管线点数不足")
		return nil
	}
	if len(points) > 2 {
		warning("管线曲线当前按折线近似")
	}
	if len(points) > maxPipePoints {
		return fmt.Errorf("管线点数据无效")
	}
	width := getFloat(object, "pen_width", 1)
	if !finite(width) || width < 0 || width > 1000 {
		return fmt.Errorf("管线宽度无效")
	}
	pixelPoints := transformPoints(points, matrix, scale)
	// 变换后的坐标还可能被父组合矩阵放大到非有限值：先拒绝，避免后续包围盒
	// 与栅格化在 NaN/Inf 上做无定义的整数转换。
	for _, point := range pixelPoints {
		if !finite(point[0]) || !finite(point[1]) {
			return fmt.Errorf("管线坐标无效")
		}
	}
	if getInt(object, "closed", 0) != 0 {
		pixelPoints = append(pixelPoints, pixelPoints[0])
	}
	insideMap := mapValue(object["pipe_inside_decoded"])
	outsideMap := mapValue(object["pipe_outside_decoded"])
	if insideMap == nil || outsideMap == nil {
		return fmt.Errorf("缺少字段 pipe_inside_decoded 或 pipe_outside_decoded")
	}
	inside, err := decodedColor(insideMap, "start_color")
	if err != nil {
		return err
	}
	outside, err := decodedColor(outsideMap, "start_color")
	if err != nil {
		return err
	}
	// 先按画布规模限制点数：正常管线远低于该上限；异常图纸的超多点折线在
	// 进入逐层描边前就拒绝，避免 O(点数×层数×画布) 的成本放大。
	if limit := pipelinePointLimit(image); len(points) > limit {
		return fmt.Errorf("管线点数超出画布规模预算（%d > %d）", len(points), limit)
	}
	// 按画布规模夹取线宽与描边层数：超出部分对预览没有可辨收益，却会线性
	// 放大每层四边形/圆盘的光栅化成本。
	if maxWidth := image.maxStrokeWidth(); width > maxWidth {
		warning("管线线宽按画布规模裁剪")
		width = maxWidth
	}
	count := int(width)
	if limit := pipelineLayerLimit(image); count > limit {
		warning("管线描边层数按画布规模裁剪")
		count = limit
	}
	if count <= 0 {
		return nil
	}
	// 与画布包围盒求交：完全在画布外的管线（异常坐标/远画布图元）早退，
	// 不进入任何逐层描边与圆盘填充。
	if !polylineIntersectsCanvas(pixelPoints, image.width, image.height, width+2) {
		warning("管线完全在画布外，已跳过绘制")
		return nil
	}
	for i := count; i > 0; i-- {
		if err := image.cancelErr(); err != nil {
			return err
		}
		if image.drawBudgetHit {
			warning("管线绘制累计预算已用尽，其余描边层未绘制")
			return nil
		}
		t := float64(i) / width
		value := color{
			int(float64(outside[0])*t + float64(inside[0])*(1-t)),
			int(float64(outside[1])*t + float64(inside[1])*(1-t)),
			int(float64(outside[2])*t + float64(inside[2])*(1-t)),
			255,
		}
		lineWidth := float64(maxInt(1, pyRound(float64(i)*scale)))
		image.strokePolylineRound(pixelPoints, value, lineWidth)
	}
	if image.drawBudgetHit {
		warning("管线绘制累计预算已用尽")
	}
	return nil
}

// paintBar 对应 extra_render._bar。
func paintBar(image *canvas, object map[string]any, scale float64, matrix [6]float64, warning warningFunc) error {
	warning("棒图按保存值静态近似绘制，动态数据及外观尚未经原画面对照")
	values, ok := numberList(object["points"])
	if !ok || len(values) != 8 {
		return fmt.Errorf("棒图坐标无效")
	}
	for _, value := range values {
		if !finite(value) || math.Abs(value) > 100000 {
			return fmt.Errorf("棒图坐标无效")
		}
	}
	x0, x1 := values[0], values[4]
	if x0 > x1 {
		x0, x1 = x1, x0
	}
	y0, y1 := values[1], values[5]
	if y0 > y1 {
		y0, y1 = y1, y0
	}
	gap, ok := numberList(object["gap"])
	if !ok || len(gap) != 4 {
		return fmt.Errorf("棒图边距无效")
	}
	top, bottom, left, right := gap[0], gap[1], gap[2], gap[3]
	x0 += left
	x1 -= right
	y0 += top
	y1 -= bottom
	direction := getInt(object, "fill_direction", -1)
	if direction < 0 || direction > 3 {
		return fmt.Errorf("棒图填充方向无效")
	}
	if getInt(object, "show_scale", 0) != 0 {
		warning("棒图刻度和数值文字未绘制，刻度占位近似")
		scaleLength := getFloat(object, "scale_length", 0)
		if direction < 2 {
			x0 += scaleLength
		} else {
			y1 -= scaleLength
		}
	}
	if x1 <= x0 || y1 <= y0 {
		warning("棒图可绘制区域为空")
		return nil
	}
	lo, ok1 := floatValue(object["min_scale"])
	hi, ok2 := floatValue(object["max_scale"])
	value, ok3 := floatValue(object["current_value"])
	if !ok1 || !ok2 || !ok3 || !finite(lo) || !finite(hi) || !finite(value) {
		return fmt.Errorf("棒图范围或数值无效")
	}
	ratio := 0.0
	if hi > lo {
		ratio = math.Max(0, math.Min(1, (value-lo)/(hi-lo)))
	}
	rectangle := func(xa, ya, xb, yb float64, raw any) error {
		if xb > xa && yb > ya {
			style, err := styleOf(map[string]any{"style": raw}, "style")
			if err != nil {
				return err
			}
			return fillPolygon(image, [][2]float64{{xa, ya}, {xb, ya}, {xb, yb}, {xa, yb}}, style, scale, matrix, warning, false)
		}
		return nil
	}
	var fill, empty [4]float64
	switch direction {
	case 0:
		cut := y1 - (y1-y0)*ratio
		fill, empty = [4]float64{x0, cut, x1, y1}, [4]float64{x0, y0, x1, cut}
	case 1:
		cut := y0 + (y1-y0)*ratio
		fill, empty = [4]float64{x0, y0, x1, cut}, [4]float64{x0, cut, x1, y1}
	case 2:
		cut := x1 - (x1-x0)*ratio
		fill, empty = [4]float64{cut, y0, x1, y1}, [4]float64{x0, y0, cut, y1}
	default:
		cut := x0 + (x1-x0)*ratio
		fill, empty = [4]float64{x0, y0, cut, y1}, [4]float64{cut, y0, x1, y1}
	}
	if err := rectangle(fill[0], fill[1], fill[2], fill[3], object["bar_fill"]); err != nil {
		return err
	}
	if err := rectangle(empty[0], empty[1], empty[2], empty[3], object["bar_background"]); err != nil {
		return err
	}
	line, err := styleOf(object, "bar_rect_line")
	if err != nil {
		return err
	}
	if styleInt(line, "fill", 0) != 0 {
		if styleInt(line, "brush", 0) != 0 {
			warning("棒图边框纹理按起始色绘制")
		}
		lineColor, _ := styleColor(line, "start")
		localPoints := [][2]float64{{x0, y0}, {x1, y0}, {x1, y1}, {x0, y1}, {x0, y0}}
		image.strokePolyline(transformPoints(localPoints, matrix, scale), lineColor, float64(maxInt(1, pyRound(scale))))
	}
	return nil
}
