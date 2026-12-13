package render

import (
	"context"
	"fmt"
	"math"
)

// pathGradient 对应 mgp_convert.gradient_fill.path_gradient：参考实现调用
// GDI+ 的路径渐变画刷；Go 侧按同样的几何语义（中心色 -> 边界色，沿射线线性
// 插值）用纯 Go 计算。
func pathGradient(ctx context.Context, points [][2]float64, fill map[string]any, scale float64, ellipse bool) (*layer, float64, float64, error) {
	pattern := styleInt(fill, "pattern", -1)
	if pattern != 4 && pattern != 5 {
		return nil, 0, 0, fmt.Errorf("路径渐变配色方式尚未验证")
	}
	if !finite(scale) || scale <= 0 {
		return nil, 0, 0, fmt.Errorf("路径渐变缩放比例无效")
	}
	if len(points) < 3 {
		return nil, 0, 0, fmt.Errorf("路径渐变边界无效")
	}
	centerX := styleFloat(fill, "cx", 0)
	centerY := styleFloat(fill, "cy", 0)
	if !finite(centerX) || !finite(centerY) {
		return nil, 0, 0, fmt.Errorf("路径渐变中心点无效")
	}
	minX, minY := math.Inf(1), math.Inf(1)
	maxX, maxY := math.Inf(-1), math.Inf(-1)
	for _, point := range points {
		if !finite(point[0]) || !finite(point[1]) {
			return nil, 0, 0, fmt.Errorf("路径渐变坐标无效")
		}
		x := point[0] * scale
		y := point[1] * scale
		if !finite(x) || !finite(y) {
			return nil, 0, 0, fmt.Errorf("路径渐变坐标超出预算")
		}
		minX = math.Min(minX, x)
		minY = math.Min(minY, y)
		maxX = math.Max(maxX, x)
		maxY = math.Max(maxY, y)
	}
	// 分配前校验边界：坐标必须有限且在可安全转换为 int 的范围内，
	// 单边/像素数必须落在中间图层预算内。超限返回明确错误，由调用方
	// （fillPolygon）降级为起始色，绝不按对象边界做大分配。
	if math.Abs(minX) > maxCoordinate || math.Abs(maxX) > maxCoordinate ||
		math.Abs(minY) > maxCoordinate || math.Abs(maxY) > maxCoordinate {
		return nil, 0, 0, fmt.Errorf("路径渐变坐标超出预算（单轴≤%d）", maxCoordinate)
	}
	left := int(math.Floor(minX))
	top := int(math.Floor(minY))
	right := int(math.Ceil(maxX))
	bottom := int(math.Ceil(maxY))
	width, height := right-left, bottom-top
	if width <= 0 || height <= 0 {
		return nil, 0, 0, fmt.Errorf("路径渐变边界无效")
	}
	if err := checkLayerSize(width, height); err != nil {
		return nil, 0, 0, fmt.Errorf("路径渐变%v", err)
	}
	local := make([][2]float64, len(points))
	x0, y0 := math.Inf(1), math.Inf(1)
	maximumX, maximumY := math.Inf(-1), math.Inf(-1)
	for i, point := range points {
		local[i] = [2]float64{point[0]*scale - float64(left), point[1]*scale - float64(top)}
		x0 = math.Min(x0, local[i][0])
		y0 = math.Min(y0, local[i][1])
		maximumX = math.Max(maximumX, local[i][0])
		maximumY = math.Max(maximumY, local[i][1])
	}
	w := maximumX - x0
	h := maximumY - y0
	if w == 0 || h == 0 {
		return nil, 0, 0, fmt.Errorf("路径渐变边界为空")
	}
	insideColor, _ := styleColor(fill, "start")
	outsideColor, _ := styleColor(fill, "end")
	if pattern == 5 {
		insideColor, outsideColor = outsideColor, insideColor
	}
	center := [2]float64{x0 + w*centerX, y0 + h*centerY}
	gradientLayer, err := newLayerChecked(width, height)
	if err != nil {
		return nil, 0, 0, fmt.Errorf("路径渐变%v", err)
	}
	for y := 0; y < height; y++ {
		if y&63 == 0 {
			if err := contextErr(ctx); err != nil {
				return nil, 0, 0, err
			}
		}
		for x := 0; x < width; x++ {
			point := [2]float64{float64(x) + 0.5, float64(y) + 0.5}
			if !insidePath(point, local, x0, y0, w, h, ellipse) {
				continue
			}
			t := boundaryT(point, center, x0, y0, w, h, ellipse)
			var value color
			for channel := 0; channel < 4; channel++ {
				value[channel] = int(math.Round(float64(insideColor[channel]) + (float64(outsideColor[channel])-float64(insideColor[channel]))*t))
			}
			gradientLayer.set(x, y, value)
		}
	}
	return gradientLayer, float64(left), float64(top), nil
}

// insidePath 判断点是否在渐变路径（矩形或椭圆）内。
func insidePath(point [2]float64, polygon [][2]float64, x0, y0, w, h float64, ellipse bool) bool {
	if ellipse {
		cx := x0 + w/2
		cy := y0 + h/2
		rx, ry := w/2, h/2
		dx := (point[0] - cx) / rx
		dy := (point[1] - cy) / ry
		return dx*dx+dy*dy <= 1
	}
	return pointInPolygon(point, polygon)
}

// pointInPolygon 使用非零环绕规则判断点是否在多边形内。
func pointInPolygon(point [2]float64, polygon [][2]float64) bool {
	winding := 0
	n := len(polygon)
	for i := 0; i < n; i++ {
		p0 := polygon[i]
		p1 := polygon[(i+1)%n]
		if p0[1] <= point[1] {
			if p1[1] > point[1] {
				if cross(p0, p1, point) > 0 {
					winding++
				}
			}
		} else {
			if p1[1] <= point[1] {
				if cross(p0, p1, point) < 0 {
					winding--
				}
			}
		}
	}
	return winding != 0
}

func cross(a, b, point [2]float64) float64 {
	return (b[0]-a[0])*(point[1]-a[1]) - (point[0]-a[0])*(b[1]-a[1])
}

// boundaryT 计算中心到边界的射线参数：t=0 在中心，t=1 在边界。
func boundaryT(point, center [2]float64, x0, y0, w, h float64, ellipse bool) float64 {
	dx := point[0] - center[0]
	dy := point[1] - center[1]
	if math.Abs(dx) < 1e-12 && math.Abs(dy) < 1e-12 {
		return 0
	}
	if ellipse {
		cx := x0 + w/2
		cy := y0 + h/2
		rx, ry := w/2, h/2
		if rx <= 0 || ry <= 0 {
			return 0
		}
		ox := (center[0] - cx) / rx
		oy := (center[1] - cy) / ry
		ex := dx / rx
		ey := dy / ry
		a := ex*ex + ey*ey
		b := 2 * (ox*ex + oy*ey)
		c := ox*ox + oy*oy - 1
		if a == 0 {
			return 0
		}
		discriminant := b*b - 4*a*c
		if discriminant < 0 {
			return 0
		}
		s := (-b + math.Sqrt(discriminant)) / (2 * a)
		if s <= 0 {
			return 1
		}
		return math.Min(1, 1/s)
	}
	// 射线与轴对齐矩形求交。
	ts := math.Inf(1)
	if math.Abs(dx) > 1e-12 {
		for _, boundaryX := range []float64{x0, x0 + w} {
			s := (boundaryX - center[0]) / dx
			if s > 0 && s < ts {
				py := center[1] + s*dy
				if py >= y0-1e-9 && py <= y0+h+1e-9 {
					ts = s
				}
			}
		}
	}
	if math.Abs(dy) > 1e-12 {
		for _, boundaryY := range []float64{y0, y0 + h} {
			s := (boundaryY - center[1]) / dy
			if s > 0 && s < ts {
				px := center[0] + s*dx
				if px >= x0-1e-9 && px <= x0+w+1e-9 {
					ts = s
				}
			}
		}
	}
	if math.IsInf(ts, 1) || ts <= 0 {
		return 1
	}
	return math.Min(1, 1/ts)
}
