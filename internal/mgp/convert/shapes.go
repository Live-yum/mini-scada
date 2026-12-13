package convert

import (
	"errors"
	"fmt"
	"math"

	"mini-scada/internal/mgp/geom"
)

// 本文件移植 ht_export 中与图元几何、样式相关的辅助函数。

var gradientNames = [4]string{"linear.east", "linear.south", "linear.southeast", "linear.southwest"}

var dashPatterns = map[float64][]float64{
	1: {3, 1},
	2: {1, 1},
	3: {3, 1, 1, 1},
	4: {3, 1, 1, 1, 1, 1},
}

// cssColor 对应参考实现的 _css。
func cssColor(color [4]int) string {
	if color[3] != 255 {
		return fmt.Sprintf("rgba(%d,%d,%d,%.5f)", color[0], color[1], color[2], float64(color[3])/255)
	}
	return fmt.Sprintf("#%02x%02x%02x", color[0], color[1], color[2])
}

// geometryPoints 对应 static_render._geometry：校验 4 或 8 个有限坐标。
func geometryPoints(object map[string]any) ([]float64, error) {
	raw, ok := object["points"]
	if !ok {
		return nil, fmt.Errorf("'points'")
	}
	if list, ok := raw.([]any); ok {
		return geom.Geometry(map[string]any{"points": list})
	}
	points, err := numberList(raw)
	if err != nil || (len(points) != 4 && len(points) != 8) {
		return nil, errors.New("坐标无效")
	}
	for _, value := range points {
		if !finite(value) || math.Abs(value) > 100000 {
			return nil, errors.New("坐标无效")
		}
	}
	return points, nil
}

// pairPoints 展开多点图元的坐标序列，并执行参考实现的完整校验。
func pairPoints(object map[string]any) ([][2]float64, error) {
	raw, ok := object["points"]
	if !ok || raw == nil {
		return nil, errors.New("多点图元坐标无效")
	}
	switch list := raw.(type) {
	case []any:
		out := make([][2]float64, len(list))
		for i, item := range list {
			pair, ok := pairValue(item)
			if !ok || !finite(pair[0]) || !finite(pair[1]) || math.Abs(pair[0]) > 100000 || math.Abs(pair[1]) > 100000 {
				return nil, errors.New("多点图元坐标无效")
			}
			out[i] = pair
		}
		return out, nil
	case [][2]float64:
		for _, pair := range list {
			if !finite(pair[0]) || !finite(pair[1]) || math.Abs(pair[0]) > 100000 || math.Abs(pair[1]) > 100000 {
				return nil, errors.New("多点图元坐标无效")
			}
		}
		return list, nil
	}
	return nil, errors.New("多点图元坐标无效")
}

func pairValue(value any) ([2]float64, bool) {
	switch pair := value.(type) {
	case []any:
		if len(pair) != 2 {
			return [2]float64{}, false
		}
		x, ok := numeric(pair[0])
		if !ok {
			return [2]float64{}, false
		}
		y, ok := numeric(pair[1])
		if !ok {
			return [2]float64{}, false
		}
		return [2]float64{x, y}, true
	case []float64:
		if len(pair) != 2 {
			return [2]float64{}, false
		}
		return [2]float64{pair[0], pair[1]}, true
	case [2]float64:
		return pair, true
	case [2]any:
		x, ok := numeric(pair[0])
		if !ok {
			return [2]float64{}, false
		}
		y, ok := numeric(pair[1])
		if !ok {
			return [2]float64{}, false
		}
		return [2]float64{x, y}, true
	}
	return [2]float64{}, false
}

func pairsFromFlat(points []float64) [][2]float64 {
	out := make([][2]float64, 0, len(points)/2)
	for i := 0; i+1 < len(points); i += 2 {
		out = append(out, [2]float64{points[i], points[i+1]})
	}
	return out
}

func childrenOf(object map[string]any) ([]map[string]any, error) {
	value, ok := object["children"]
	if !ok {
		return nil, nil
	}
	return objectList(value)
}

// arrowsOf 对应 obj.get('arrows', (0, 0, 0, 0))。
func arrowsOf(object map[string]any) ([]float64, error) {
	value, ok := object["arrows"]
	if !ok {
		return []float64{0, 0, 0, 0}, nil
	}
	return numberList(value)
}

// everySecond 对应 Python 切片 values[::2]。
func everySecond(values []float64) []float64 {
	out := make([]float64, 0, (len(values)+1)/2)
	for i := 0; i < len(values); i += 2 {
		out = append(out, values[i])
	}
	return out
}

func penStartColor(object map[string]any) (string, error) {
	raw, err := mustProp(object, "pen_style")
	if err != nil {
		return "", err
	}
	style, err := styleValue(raw)
	if err != nil {
		return "", err
	}
	color, err := colorValue(style["start"])
	if err != nil {
		return "", err
	}
	return cssColor(color), nil
}

// fillStyles 对应参考实现的 fill_styles。
func (e *exporter) fillStyles(fill map[string]any, warn func(string)) (map[string]any, error) {
	filled := pyTruthy(fill["fill"])
	styles := map[string]any{"shape.background": nil}
	if filled {
		start, err := colorValue(fill["start"])
		if err != nil {
			return nil, err
		}
		styles["shape.background"] = cssColor(start)
	}
	brush, _ := integer(fill["brush"])
	gradient, _ := integer(fill["gradient"])
	if filled && brush == 4 && gradient >= 0 && gradient <= 3 {
		styles["shape.gradient"] = gradientNames[gradient]
		end, err := colorValue(fill["end"])
		if err != nil {
			return nil, err
		}
		styles["shape.gradient.color"] = cssColor(end)
		warn("线性渐变已按方向转换，尚未与原软件对照")
	} else if filled && brush != 0 {
		warn("填充纹理或路径渐变按纯色转换")
	}
	return styles, nil
}

// pathStyle 对应参考实现的 path_style。
func (e *exporter) pathStyle(object map[string]any, kind int, warn func(string)) (map[string]any, error) {
	penRaw, err := mustProp(object, "pen_style")
	if err != nil {
		return nil, err
	}
	pen, err := styleValue(penRaw)
	if err != nil {
		return nil, err
	}
	fillRaw, err := mustProp(object, "fill_style")
	if err != nil {
		return nil, err
	}
	fill, err := styleValue(fillRaw)
	if err != nil {
		return nil, err
	}
	width, err := numProp(object, "pen_width", 1)
	if err != nil {
		return nil, err
	}
	if !finite(width) || width < 0 || width > 1000 {
		return nil, errors.New("线宽无效")
	}
	if brush, _ := integer(pen["brush"]); brush != 0 {
		warn("边线渐变或纹理按纯色转换")
	}
	var result map[string]any
	if kind != 22 {
		result, err = e.fillStyles(fill, warn)
		if err != nil {
			return nil, err
		}
	} else {
		result = map[string]any{"shape.background": nil}
	}
	if boolProp(object, "need_frame", true) {
		result["shape.border.width"] = width
	} else {
		result["shape.border.width"] = 0
	}
	start, err := colorValue(pen["start"])
	if err != nil {
		return nil, err
	}
	result["shape.border.color"] = cssColor(start)

	dash, dashSet := numeric(object["dash_style"])
	if _, ok := object["dash_style"]; !ok {
		dashSet = true
		dash = 0
	}
	if pattern, ok := dashPatterns[dash]; ok && dashSet {
		dashSize, err := numProp(object, "dash_size", 1)
		if err != nil {
			return nil, err
		}
		factor := math.Max(0.5, width*dashSize)
		values := make([]any, len(pattern))
		for i, part := range pattern {
			values[i] = part * factor
		}
		result["shape.border.pattern"] = values
		warn("虚线样式尚未对照")
	} else if !dashSet || (dash != 0 && dash != 0xCCCCCCCC && dash != 0xCDCDCDCD) {
		warn("未知虚线样式按实线转换")
	}
	return result, nil
}

// emitShape 对应参考实现的 emit_shape。
func (e *exporter) emitShape(parent int, points [][2]float64, closePath bool, styles map[string]any, kind int, matrix [6]float64, object map[string]any, warn func(string)) error {
	transformed := make([][2]float64, len(points))
	for i, point := range points {
		transformed[i][0], transformed[i][1] = geom.Point(matrix, point[0], point[1])
	}
	for _, point := range transformed {
		if !finite(point[0]) || !finite(point[1]) || math.Abs(point[0]) > 1000000 || math.Abs(point[1]) > 1000000 {
			return errors.New("变换后坐标无效")
		}
	}
	if len(transformed) == 0 {
		return errors.New("变换后坐标无效")
	}
	minX, minY := transformed[0][0], transformed[0][1]
	maxX, maxY := minX, minY
	for _, point := range transformed[1:] {
		minX = math.Min(minX, point[0])
		maxX = math.Max(maxX, point[0])
		minY = math.Min(minY, point[1])
		maxY = math.Max(maxY, point[1])
	}
	records := make([]any, len(transformed))
	for i, point := range transformed {
		records[i] = map[string]any{"x": point[0], "y": point[1]}
	}
	props := map[string]any{
		"points":    map[string]any{"__a": records},
		"position":  map[string]any{"x": (minX + maxX) / 2, "y": (minY + maxY) / 2},
		"width":     maxX - minX,
		"height":    maxY - minY,
		"closePath": closePath,
	}
	if styles == nil {
		var err error
		styles, err = e.pathStyle(object, kind, warn)
		if err != nil {
			return err
		}
	}
	e.add("ht.Shape", props, styles, parent, object)
	return nil
}

// convertPipe 对应 kind == 40 的管线多层描边近似。
func (e *exporter) convertPipe(object map[string]any, parent int, matrix [6]float64, points [][2]float64, closed bool, warn func(string)) error {
	width, err := numProp(object, "pen_width", 1)
	if err != nil {
		return err
	}
	if !finite(width) || width < 0 || width > 1000 {
		return errors.New("管线宽度无效")
	}
	inside, err := decodedStartColor(object, "pipe_inside_decoded")
	if err != nil {
		return err
	}
	outside, err := decodedStartColor(object, "pipe_outside_decoded")
	if err != nil {
		return err
	}
	group := e.add("ht.Data", map[string]any{"name": "MGP 管线"}, nil, parent, object)
	for i := int(width); i > 0; i-- {
		t := float64(i) / width
		color := [4]int{0, 0, 0, 255}
		for j := 0; j < 3; j++ {
			outsideValue, _ := numeric(outside[j])
			insideValue, _ := numeric(inside[j])
			color[j] = int(math.Trunc(outsideValue*t + insideValue*(1-t)))
		}
		styles := map[string]any{
			"shape.background":   nil,
			"shape.border.color": cssColor(color),
			"shape.border.width": i,
		}
		if err := e.emitShape(group, points, closed, styles, 40, matrix, object, warn); err != nil {
			return err
		}
	}
	warn("管线多层描边为可编辑近似，曲线与颜色未校准")
	return nil
}

func decodedStartColor(object map[string]any, key string) ([]any, error) {
	raw, err := mustProp(object, key)
	if err != nil {
		return nil, err
	}
	value, ok := raw.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("'%s'", key)
	}
	start, ok := value["start_color"].([]any)
	if !ok {
		return nil, fmt.Errorf("'start_color'")
	}
	return start, nil
}

// convertBar 对应 kind == 41 的棒图静态近似。
func (e *exporter) convertBar(object map[string]any, parent int, matrix [6]float64, points []float64, warn func(string)) error {
	if len(points) < 8 {
		return errors.New("棒图坐标点数量不足")
	}
	x0, x1 := math.Min(points[0], points[4]), math.Max(points[0], points[4])
	y0, y1 := math.Min(points[1], points[5]), math.Max(points[1], points[5])
	gapRaw, err := mustProp(object, "gap")
	if err != nil {
		return err
	}
	gap, err := numberList(gapRaw)
	if err != nil || len(gap) != 4 {
		return errors.New("棒图间隙无效")
	}
	topGap, bottomGap, leftGap, rightGap := gap[0], gap[1], gap[2], gap[3]
	x0 += leftGap
	x1 -= rightGap
	y0 += topGap
	y1 -= bottomGap
	directionValue, err := mustNum(object, "fill_direction")
	if err != nil {
		return err
	}
	if directionValue != math.Trunc(directionValue) || directionValue < 0 || directionValue > 3 {
		return errors.New("棒图填充方向无效")
	}
	direction := int(directionValue)
	if pyTruthy(object["show_scale"]) {
		warn("棒图刻度及数值文字未转换")
		scaleLength, err := mustNum(object, "scale_length")
		if err != nil {
			return err
		}
		if direction < 2 {
			x0 += scaleLength
		} else {
			y1 -= scaleLength
		}
	}
	if x1 <= x0 || y1 <= y0 {
		warn("棒图区域为空")
		return nil
	}
	lo, err := mustNum(object, "min_scale")
	if err != nil {
		return err
	}
	hi, err := mustNum(object, "max_scale")
	if err != nil {
		return err
	}
	value, err := mustNum(object, "current_value")
	if err != nil {
		return err
	}
	if !finite(lo) || !finite(hi) || !finite(value) {
		return errors.New("棒图范围或数值无效")
	}
	ratio := 0.0
	if hi > lo {
		ratio = math.Max(0, math.Min(1, (value-lo)/(hi-lo)))
	}
	var filled, empty [4]float64
	switch direction {
	case 0:
		cut := y1 - (y1-y0)*ratio
		filled = [4]float64{x0, cut, x1, y1}
		empty = [4]float64{x0, y0, x1, cut}
	case 1:
		cut := y0 + (y1-y0)*ratio
		filled = [4]float64{x0, y0, x1, cut}
		empty = [4]float64{x0, cut, x1, y1}
	case 2:
		cut := x1 - (x1-x0)*ratio
		filled = [4]float64{cut, y0, x1, y1}
		empty = [4]float64{x0, y0, cut, y1}
	default:
		cut := x0 + (x1-x0)*ratio
		filled = [4]float64{x0, y0, cut, y1}
		empty = [4]float64{cut, y0, x1, y1}
	}
	group := e.add("ht.Data", map[string]any{"name": "MGP 棒图"}, nil, parent, object)
	barRect := func(bounds [4]float64, styleKey string, border bool) error {
		xa, ya, xb, yb := bounds[0], bounds[1], bounds[2], bounds[3]
		if xb <= xa || yb <= ya {
			return nil
		}
		raw, err := mustProp(object, styleKey)
		if err != nil {
			return err
		}
		style, err := styleValue(raw)
		if err != nil {
			return err
		}
		var styles map[string]any
		if border {
			styles = map[string]any{"shape.background": nil}
		} else {
			styles, err = e.fillStyles(style, warn)
			if err != nil {
				return err
			}
		}
		if brush, _ := integer(style["brush"]); border && brush != 0 {
			warn("棒图边框纹理按纯色转换")
		}
		start, err := colorValue(style["start"])
		if err != nil {
			return err
		}
		borderWidth := 0
		if border && pyTruthy(style["fill"]) {
			borderWidth = 1
		}
		styles["shape.border.color"] = cssColor(start)
		styles["shape.border.width"] = borderWidth
		corners := [][2]float64{{xa, ya}, {xb, ya}, {xb, yb}, {xa, yb}}
		return e.emitShape(group, corners, true, styles, 41, matrix, object, warn)
	}
	if err := barRect(empty, "bar_background", false); err != nil {
		return err
	}
	if err := barRect(filled, "bar_fill", false); err != nil {
		return err
	}
	if err := barRect([4]float64{x0, y0, x1, y1}, "bar_rect_line", true); err != nil {
		return err
	}
	warn("棒图按保存值静态近似，动态数据及外观未校准")
	return nil
}

// lineArrowTriangles 对应 mgp_convert.arrows.line_arrow_triangles。
func lineArrowTriangles(points []float64, arrows []float64, warn func(string)) [][][2]float64 {
	if len(arrows) != 4 || len(points) != 4 {
		warn("线段箭头参数无效，未绘制")
		return nil
	}
	x0, y0, x1, y1 := points[0], points[1], points[2], points[3]
	length := math.Hypot(x1-x0, y1-y0)
	if length == 0 {
		if arrows[0] != 0 || arrows[2] != 0 {
			warn("零长度线段无法确定箭头方向")
		}
		return nil
	}
	ux, uy := (x1-x0)/length, (y1-y0)/length
	type end struct {
		style, size float64
		x, y        float64
		direction   float64
	}
	ends := [2]end{
		{arrows[0], arrows[1], x0, y0, -1},
		{arrows[2], arrows[3], x1, y1, 1},
	}
	triangles := make([][][2]float64, 0, 2)
	for _, item := range ends {
		if item.style == 0 {
			continue
		}
		if item.style != 1 {
			warn("线段箭头样式 " + pyStr(item.style) + " 尚未实现")
			continue
		}
		if !finite(item.size) || item.size <= 0 || item.size > 10000 {
			warn("线段箭头尺寸无效，未绘制")
			continue
		}
		dx, dy := item.direction*ux*item.size, item.direction*uy*item.size
		triangles = append(triangles, [][2]float64{
			{item.x + dx, item.y + dy},
			{item.x - dx - dy, item.y - dy + dx},
			{item.x - dx + dy, item.y - dy - dx},
		})
	}
	return triangles
}

// curvedPoints 对应 static_render._curved_points：按 GDI+ 张力展开基数样条。
// 注意 geom.CurvedPoints 以平坦坐标长度判断点数（<32），与参考实现按点数
// 判断（<3）不同，因此这里按参考语义在 convert 包内实现。
func curvedPoints(points [][2]float64, tension float64, closed bool) ([][2]float64, error) {
	if len(points) < 3 {
		return points, nil
	}
	if !finite(tension) || math.Abs(tension) > 1000 {
		return nil, errors.New("曲线张力无效")
	}
	count := len(points)
	result := make([][2]float64, 0, count*12+1)
	for i := 0; i < count-1 || (closed && i < count); i++ {
		var p0, p3 [2]float64
		if closed || i > 0 {
			p0 = points[(i-1+count)%count]
		} else {
			p0 = points[0]
		}
		p1, p2 := points[i%count], points[(i+1)%count]
		if closed || i+2 < count {
			p3 = points[(i+2)%count]
		} else {
			p3 = points[count-1]
		}
		for j := 0; j < 12; j++ {
			t := float64(j) / 12
			h00 := 2*t*t*t - 3*t*t + 1
			h10 := t*t*t - 2*t*t + t
			h01 := -2*t*t*t + 3*t*t
			h11 := t*t*t - t*t
			result = append(result, [2]float64{
				h00*p1[0] + h10*tension*(p2[0]-p0[0]) + h01*p2[0] + h11*tension*(p3[0]-p1[0]),
				h00*p1[1] + h10*tension*(p2[1]-p0[1]) + h01*p2[1] + h11*tension*(p3[1]-p1[1]),
			})
		}
	}
	if closed {
		result = append(result, points[0])
	} else {
		result = append(result, points[count-1])
	}
	return result, nil
}
