package render

import (
	"context"
	"fmt"
	"math"

	"mini-scada/internal/mgp/geom"
)

// pyRound 对应 Python 的 round()：四舍六入五取偶。
func pyRound(value float64) int {
	return int(math.RoundToEven(value))
}

// paintShape 对应 static_render._paint_shape（类型 24/26/27/29/35）。
func paintShape(image *canvas, object map[string]any, scale float64, matrix [6]float64, warning warningFunc) error {
	if err := image.cancelErr(); err != nil {
		return err
	}
	kind := getInt(object, "type", -1)
	pen, err := styleOf(object, "pen_style")
	if err != nil {
		return err
	}
	fill, err := styleOf(object, "fill_style")
	if err != nil {
		return err
	}
	if styleInt(pen, "brush", 0) != 0 {
		warning("边框的渐变或纹理未实现，使用起始色")
	}
	if getInt(object, "pen_alpha", 255) != 255 {
		warning("边框独立透明度尚未验证")
	}
	width := getFloat(object, "pen_width", 1)
	if !finite(width) || width < 0 || width > 1000 {
		return fmt.Errorf("线宽无效")
	}
	strokeWidth := float64(maxInt(1, pyRound(width*scale)))
	points := make([][2]float64, 0)
	closed := false
	if kind == 29 || kind == 35 {
		pairs, err := pointsPairs(object)
		if err != nil {
			return err
		}
		if len(pairs) > 100000 {
			return fmt.Errorf("多点图元坐标无效")
		}
		if len(pairs) < 2 {
			warning("多点图元不足两个点，无法绘制")
			return nil
		}
		if getInt(object, "closed", 0) != 0 && len(pairs) > 2 {
			closed = true
		}
		if kind == 35 {
			warning("曲线按保存的张力近似绘制，尚未经原软件图像对照")
			curved, err := geom.CurvedPoints(flattenPoints(pairs), getFloat(object, "tension", 0.5), closed)
			if err != nil {
				return err
			}
			points = curved
		} else {
			warning("多边形闭合及填充尚未经原软件图像对照")
			points = pairs
		}
	} else {
		geometry, err := geom.Geometry(object)
		if err != nil {
			return err
		}
		// kind 24/26/27 的几何使用首尾两个角点（索引 0/1 与 4/5），畸形数据
		// 可能只给 4 个坐标（1 个点）；这里先做长度检查，返回对象级错误而不是
		// 越界 panic（render.go 记为"图元数据无法绘制"告警）。
		if len(geometry) < 8 {
			return fmt.Errorf("坐标点数量不足")
		}
		left, right := geometry[0], geometry[4]
		if left > right {
			left, right = right, left
		}
		top, bottom := geometry[1], geometry[5]
		if top > bottom {
			top, bottom = bottom, top
		}
		if kind == 24 {
			radiusValue, ok := floatValue(object["radius"])
			if !ok {
				return fmt.Errorf("缺少字段 radius")
			}
			if !finite(radiusValue) || radiusValue < 0 {
				return fmt.Errorf("圆角半径无效")
			}
			rx := math.Min(radiusValue/2, (right-left)/2)
			ry := math.Min(radiusValue/2, (bottom-top)/2)
			warning("圆角矩形尚未经原软件图像对照")
			if rx == 0 || ry == 0 {
				points = [][2]float64{{left, top}, {right, top}, {right, bottom}, {left, bottom}}
			} else {
				centers := [][3]float64{
					{left + rx, top + ry, 180},
					{right - rx, top + ry, 270},
					{right - rx, bottom - ry, 0},
					{left + rx, bottom - ry, 90},
				}
				for _, center := range centers {
					for i := 0; i <= 12; i++ {
						angle := (center[2] + float64(i)*90/12) * math.Pi / 180
						points = append(points, [2]float64{
							center[0] + rx*math.Cos(angle),
							center[1] + ry*math.Sin(angle),
						})
					}
				}
			}
			closed = true
		} else {
			startValue, ok1 := floatValue(object["start_angle"])
			endValue, ok2 := floatValue(object["end_angle"])
			if !ok1 || !ok2 {
				return fmt.Errorf("缺少字段 start_angle 或 end_angle")
			}
			if !finite(startValue) || !finite(endValue) || math.Abs(startValue) > 360000 || math.Abs(endValue) > 360000 {
				return fmt.Errorf("弧角无效")
			}
			sweep := endValue - startValue
			if endValue < startValue {
				sweep += 360
			}
			if math.Abs(sweep) > 360 {
				warning("圆弧跨度大于一周，按一周显示")
				if sweep < 0 {
					sweep = -360
				} else {
					sweep = 360
				}
			}
			cx := (left + right) / 2
			cy := (top + bottom) / 2
			rx := (right - left) / 2
			ry := (bottom - top) / 2
			steps := maxInt(2, int(math.Ceil(math.Abs(sweep)/3)))
			arc := make([][2]float64, 0, steps+1)
			for i := 0; i <= steps; i++ {
				angle := (startValue + sweep*float64(i)/float64(steps)) * math.Pi / 180
				arc = append(arc, [2]float64{cx + rx*math.Cos(angle), cy + ry*math.Sin(angle)})
			}
			if kind == 27 {
				points = append([][2]float64{{cx, cy}}, arc...)
				closed = true
				warning("扇形尚未经原软件图像对照")
			} else {
				points = arc
				closed = getInt(object, "closed", 0) != 0
				arrows, _ := numberList(object["arrows"])
				if len(arrows) >= 4 && (int(arrows[0]) != 0 || int(arrows[2]) != 0) {
					warning("圆弧箭头未实现")
				}
				warning("圆弧尚未经原软件图像对照")
			}
		}
	}
	if len(points) >= 3 && styleInt(fill, "fill", 0) != 0 {
		if err := fillPolygon(image, points, fill, scale, matrix, warning, false); err != nil {
			return err
		}
	}
	if getInt(object, "need_frame", 1) != 0 {
		transformed := transformPoints(points, matrix, scale)
		if closed && !samePoint(transformed[len(transformed)-1], transformed[0]) {
			transformed = append(transformed, transformed[0])
		}
		penColor, _ := styleColor(pen, "start")
		stroke(image, transformed, penColor, strokeWidth, object, warning)
	}
	return nil
}

func flattenPoints(points [][2]float64) []float64 {
	out := make([]float64, 0, len(points)*2)
	for _, point := range points {
		out = append(out, point[0], point[1])
	}
	return out
}

func samePoint(a, b [2]float64) bool { return a[0] == b[0] && a[1] == b[1] }

// paintStrokeShape 对应 _paint_one 里类型 22/23/25 的分支。
func paintStrokeShape(image *canvas, object map[string]any, kind int, original []float64, scale float64, matrix [6]float64, warning warningFunc) error {
	if err := image.cancelErr(); err != nil {
		return err
	}
	pen, err := styleOf(object, "pen_style")
	if err != nil {
		return err
	}
	if styleInt(pen, "brush", 0) != 0 {
		warning("边框的渐变或纹理未实现，使用起始色")
	}
	if getInt(object, "pen_alpha", 255) != 255 {
		warning("边框独立透明度尚未验证")
	}
	width := getFloat(object, "pen_width", 1)
	if !finite(width) || width < 0 || width > 1000 {
		return fmt.Errorf("线宽无效")
	}
	strokeWidth := float64(maxInt(1, pyRound(width*scale)))
	transformed := transformPoints(flattenPairs(original), matrix, scale)
	penColor, _ := styleColor(pen, "start")
	if kind == 22 {
		arrows := getIntList(object, "arrows")
		if getInt(object, "need_frame", 1) != 0 {
			stroke(image, transformed, penColor, strokeWidth, object, warning)
			if len(arrows) >= 4 && (arrows[0] != 0 || arrows[2] != 0) {
				drawLineArrows(image, original, arrows, matrix, scale, penColor, warning)
			}
		}
		return nil
	}
	fill, err := styleOf(object, "fill_style")
	if err != nil {
		return err
	}
	if kind == 23 {
		if err := fillPolygon(image, flattenPairs(original), fill, scale, matrix, warning, false); err != nil {
			return err
		}
		if getInt(object, "need_frame", 1) != 0 {
			points := append(append([][2]float64{}, transformed...), transformed[0])
			stroke(image, points, penColor, strokeWidth, object, warning)
		}
		return nil
	}
	warning("椭圆画法尚未与原软件对照")
	// kind 25 用首尾两个角点（索引 0/1 与 4/5）；4 坐标的畸形几何先拒绝，
	// 避免越界 panic。
	if len(original) < 8 {
		return fmt.Errorf("坐标点数量不足")
	}
	x0, y0, x1, y1 := original[0], original[1], original[4], original[5]
	cx := (x0 + x1) / 2
	cy := (y0 + y1) / 2
	rx := math.Abs(x1-x0) / 2
	ry := math.Abs(y1-y0) / 2
	localEllipse := make([][2]float64, 0, 128)
	for i := 0; i < 128; i++ {
		angle := float64(i) * 2 * math.Pi / 128
		localEllipse = append(localEllipse, [2]float64{cx + rx*math.Cos(angle), cy + ry*math.Sin(angle)})
	}
	ellipse := transformPoints(localEllipse, matrix, scale)
	if styleInt(fill, "fill", 0) != 0 {
		if styleInt(fill, "brush", 0) == 0 {
			fillColor, _ := styleColor(fill, "start")
			image.fillPolygon(ellipse, fillColor)
		} else if err := fillPolygon(image, localEllipse, fill, scale, matrix, warning, true); err != nil {
			return err
		}
	}
	if getInt(object, "need_frame", 1) != 0 {
		points := append(append([][2]float64{}, ellipse...), ellipse[0])
		stroke(image, points, penColor, strokeWidth, object, warning)
	}
	return nil
}

func getIntList(object map[string]any, key string) []int {
	values, ok := numberList(object[key])
	if !ok {
		return nil
	}
	out := make([]int, len(values))
	for i, value := range values {
		out[i] = int(value)
	}
	return out
}

// fillPolygon 对应 static_render._fill_polygon：按样式画刷填充多边形或椭圆。
func fillPolygon(image *canvas, points [][2]float64, fill map[string]any, scale float64, matrix [6]float64, warning warningFunc, ellipse bool) error {
	if err := image.cancelErr(); err != nil {
		return err
	}
	if styleInt(fill, "fill", 0) == 0 {
		return nil
	}
	transformed := transformPoints(points, matrix, scale)
	startColor, _ := styleColor(fill, "start")
	brush := styleInt(fill, "brush", 0)
	endColor, _ := styleColor(fill, "end")
	if brush == 0 {
		image.fillPolygon(transformed, startColor)
		return nil
	}
	if brush == 3 {
		gradientLayer, left, top, err := pathGradient(image.ctx, points, fill, scale, ellipse)
		if err != nil {
			warning(fmt.Sprintf("路径渐变无法绘制，使用起始色：%v", err))
			image.fillPolygon(transformed, startColor)
			return nil
		}
		pasteAffine(image, gradientLayer, left, top, matrix, scale)
		warning("路径渐变使用 GDI+ 绘制，尚未与原软件逐图对照")
		return nil
	}
	gradientMode := styleInt(fill, "gradient", 0)
	if brush != 4 || gradientMode < 0 || gradientMode > 3 {
		warning("填充纹理或路径渐变未实现，使用起始色")
		image.fillPolygon(transformed, startColor)
		return nil
	}
	warning("线性渐变已近似绘制，尚未经原软件图像对照")
	minX, minY := math.Inf(1), math.Inf(1)
	maxX, maxY := math.Inf(-1), math.Inf(-1)
	for _, point := range points {
		x := point[0] * scale
		y := point[1] * scale
		minX = math.Min(minX, x)
		minY = math.Min(minY, y)
		maxX = math.Max(maxX, x)
		maxY = math.Max(maxY, y)
	}
	left := int(math.Floor(minX))
	top := int(math.Floor(minY))
	right := int(math.Ceil(maxX))
	bottom := int(math.Ceil(maxY))
	width, height := right-left, bottom-top
	if width <= 0 || height <= 0 {
		return nil
	}
	if width*height > 20_000_000 || maxInt(width, height) > 16000 {
		return fmt.Errorf("渐变填充尺寸过大")
	}
	mask := newMask(width, height)
	local := make([][2]float64, len(points))
	for i, point := range points {
		local[i] = [2]float64{point[0]*scale - float64(left), point[1]*scale - float64(top)}
	}
	mask.fillPolygon(image.ctx, local)
	gradientLayer := newLayer(width, height)
	for y := 0; y < height; y++ {
		if y&63 == 0 {
			if err := image.cancelErr(); err != nil {
				return err
			}
		}
		for x := 0; x < width; x++ {
			ramp := gradientRamp(gradientMode, x, y, width, height)
			var value color
			for channel := 0; channel < 4; channel++ {
				value[channel] = int(float64(startColor[channel]) + (float64(endColor[channel])-float64(startColor[channel]))*ramp/255)
			}
			value[3] = value[3] * int(mask.pixels[y*width+x]) / 255
			gradientLayer.set(x, y, value)
		}
	}
	pasteAffine(image, gradientLayer, float64(left), float64(top), matrix, scale)
	return nil
}

// gradientRamp 近似 Pillow 的 linear_gradient 与 ImageChops 组合。
func gradientRamp(mode, x, y, width, height int) float64 {
	vertical := 0.0
	if height > 1 {
		vertical = float64(y) * 255 / float64(height-1)
	}
	horizontal := 0.0
	if width > 1 {
		horizontal = float64(x) * 255 / float64(width-1)
	}
	switch mode {
	case 0:
		return horizontal
	case 1:
		return vertical
	case 2:
		return (horizontal + vertical) / 2
	default:
		return ((255 - horizontal) + vertical) / 2
	}
}

// mask 是 8 位灰度蒙版，对应 Pillow 的 L 模式图层。
type mask struct {
	width  int
	height int
	pixels []uint8
}

func newMask(width, height int) *mask {
	return &mask{width: width, height: height, pixels: make([]uint8, width*height)}
}

func (m *mask) fillPolygon(ctx context.Context, points [][2]float64) {
	polygonSpans(ctx, points, m.height, func(y, x0, x1 int) {
		if y < 0 || y >= m.height {
			return
		}
		if x0 < 0 {
			x0 = 0
		}
		if x1 >= m.width {
			x1 = m.width - 1
		}
		for x := x0; x <= x1; x++ {
			m.pixels[y*m.width+x] = 255
		}
	})
}

// stroke 对应 static_render._stroke：按线型绘制实线或虚线。
func stroke(draw *canvas, points [][2]float64, value color, width float64, object map[string]any, warning warningFunc) {
	style := getInt(object, "dash_style", 0)
	if style == 0 || style == 0xCCCCCCCC || style == 0xCDCDCDCD {
		draw.strokePolyline(points, value, width)
		return
	}
	patterns := map[int][]float64{
		1: {3, 1},
		2: {1, 1},
		3: {3, 1, 1, 1},
		4: {3, 1, 1, 1, 1, 1},
	}
	patternParts, ok := patterns[style]
	if !ok {
		warning(fmt.Sprintf("未识别的线型 %d，按实线显示", style))
		draw.strokePolyline(points, value, width)
		return
	}
	dashSize := getFloat(object, "dash_size", 1)
	if !finite(dashSize) || dashSize <= 0 {
		warning("虚线长度无效，使用默认长度")
		dashSize = 1
	}
	warning("虚线已按 GDI+ 线型近似绘制，尚未经原软件图像对照")
	dashCap := getInt(object, "dash_cap", 0)
	if dashCap != 0 && dashCap != 0xCCCCCCCC && dashCap != 0xCDCDCDCD {
		warning("虚线端帽未实现")
	}
	pattern := make([]float64, len(patternParts))
	for i, part := range patternParts {
		pattern[i] = math.Max(0.5, part*width*dashSize)
	}
	step := 0
	remaining := pattern[0]
	pieces := 0
	for i := 0; i+1 < len(points); i++ {
		x0, y0 := points[i][0], points[i][1]
		x1, y1 := points[i+1][0], points[i+1][1]
		length := math.Hypot(x1-x0, y1-y0)
		if length == 0 {
			continue
		}
		at := 0.0
		for at < length {
			nextAt := math.Min(length, at+remaining)
			if step%2 == 0 {
				draw.strokePolyline([][2]float64{
					{x0 + (x1-x0)*at/length, y0 + (y1-y0)*at/length},
					{x0 + (x1-x0)*nextAt/length, y0 + (y1-y0)*nextAt/length},
				}, value, width)
			}
			remaining -= nextAt - at
			at = nextAt
			if remaining <= 1e-9 {
				step = (step + 1) % len(pattern)
				remaining = pattern[step]
			}
			pieces++
			if pieces > 20000 {
				warning("虚线段过多，其余部分未绘制")
				return
			}
		}
	}
}

// drawLineArrows 对应 mgp_convert.arrows.draw_line_arrows：绘制线段两端箭头。
func drawLineArrows(image *canvas, points []float64, arrows []int, matrix [6]float64, scale float64, value color, warning warningFunc) {
	triangles := lineArrowTriangles(points, arrows, warning)
	for _, vertices := range triangles {
		transformed := make([][2]float64, 3)
		for i, vertex := range vertices {
			x, y := geom.Point(matrix, vertex[0], vertex[1])
			transformed[i] = [2]float64{x * scale, y * scale}
		}
		image.fillPolygon(transformed, value)
	}
	if len(triangles) > 0 {
		warning("线段箭头已按原厂三角形近似绘制，尚未经逐图对照")
	}
}

// lineArrowTriangles 对应 arrows.line_arrow_triangles。
func lineArrowTriangles(points []float64, arrows []int, warning warningFunc) [][3][2]float64 {
	if len(arrows) != 4 || len(points) != 4 {
		warning("线段箭头参数无效，未绘制")
		return nil
	}
	x0, y0, x1, y1 := points[0], points[1], points[2], points[3]
	length := math.Hypot(x1-x0, y1-y0)
	if length == 0 {
		if arrows[0] != 0 || arrows[2] != 0 {
			warning("零长度线段无法确定箭头方向")
		}
		return nil
	}
	ux, uy := (x1-x0)/length, (y1-y0)/length
	type arrowSpec struct {
		style, size int
		x, y, dir   float64
	}
	specs := []arrowSpec{
		{arrows[0], arrows[1], x0, y0, -1},
		{arrows[2], arrows[3], x1, y1, 1},
	}
	triangles := make([][3][2]float64, 0, 2)
	for _, spec := range specs {
		if spec.style == 0 {
			continue
		}
		if spec.style != 1 {
			warning(fmt.Sprintf("线段箭头样式 %d 尚未实现", spec.style))
			continue
		}
		size := float64(spec.size)
		if !finite(size) || size <= 0 || size > 10000 {
			warning("线段箭头尺寸无效，未绘制")
			continue
		}
		dx, dy := spec.dir*ux*size, spec.dir*uy*size
		triangles = append(triangles, [3][2]float64{
			{spec.x + dx, spec.y + dy},
			{spec.x - dx - dy, spec.y - dy + dx},
			{spec.x - dx + dy, spec.y - dy - dx},
		})
	}
	return triangles
}

// objectMatrix 调用共享几何实现；golden JSON 里的 changes 是 base64 字符串，
// 先解码为 []byte 以与 parse.Analyze 的输出保持一致。
func objectMatrix(object map[string]any, parent [6]float64, warning warningFunc) ([6]float64, error) {
	if _, ok := object["changes"].([]byte); ok {
		return geom.Matrix(object, parent, warning)
	}
	normalized := make(map[string]any, len(object)+1)
	for key, value := range object {
		normalized[key] = value
	}
	if raw, ok := bytesValue(object["changes"]); ok {
		normalized["changes"] = raw
	}
	return geom.Matrix(normalized, parent, warning)
}
