package render

import (
	"math"
)

// layer 是参差 RGBA 图层，对应参考实现里用于文字/渐变/图片的 Pillow RGBA 图像。
type layer struct {
	width  int
	height int
	pixels []uint8 // RGBA，非预乘
}

// newLayer 分配 RGBA 图层像素缓冲。分配前按 limits.go 的单层预算校验宽高；
// 超出预算时退化为空图层（不分配像素），由绘制/合成阶段自然为空，避免
// 异常对象边界造成超大分配。需要明确错误时使用 newLayerChecked。
func newLayer(width, height int) *layer {
	if width < 0 {
		width = 0
	}
	if height < 0 {
		height = 0
	}
	if width == 0 || height == 0 {
		return &layer{width: width, height: height}
	}
	checkedWidth, checkedHeight, ok := layerSizeWithinBudget(width, height)
	if !ok {
		return &layer{}
	}
	return &layer{width: checkedWidth, height: checkedHeight, pixels: make([]uint8, checkedWidth*checkedHeight*4)}
}

// newLayerChecked 在分配前校验单层像素预算，超限返回明确错误。
func newLayerChecked(width, height int) (*layer, error) {
	if err := checkLayerSize(width, height); err != nil {
		return nil, err
	}
	return newLayer(width, height), nil
}

func (l *layer) set(x, y int, value color) {
	if x < 0 || y < 0 || x >= l.width || y >= l.height {
		return
	}
	offset := (y*l.width + x) * 4
	l.pixels[offset] = uint8(value[0])
	l.pixels[offset+1] = uint8(value[1])
	l.pixels[offset+2] = uint8(value[2])
	l.pixels[offset+3] = uint8(value[3])
}

func (l *layer) at(x, y int) color {
	if x < 0 || y < 0 || x >= l.width || y >= l.height {
		return color{}
	}
	offset := (y*l.width + x) * 4
	return color{int(l.pixels[offset]), int(l.pixels[offset+1]), int(l.pixels[offset+2]), int(l.pixels[offset+3])}
}

// bicubic 计算 Catmull-Rom 三次卷积权重，与 Pillow 的 BICUBIC 重采样一致。
func bicubic(value float64) float64 {
	value = math.Abs(value)
	if value < 1 {
		return (1.5*value-2.5)*value*value + 1
	}
	if value < 2 {
		return ((-0.5*value+2.5)*value-4)*value + 2
	}
	return 0
}

// sampleBicubic 在 src 上按连续坐标 (x, y)（像素中心为 i+0.5）做双三次采样。
func sampleBicubic(src *layer, x, y float64) color {
	if src.width == 0 || src.height == 0 {
		return color{}
	}
	fx := x - 0.5
	fy := y - 0.5
	x0 := int(math.Floor(fx))
	y0 := int(math.Floor(fy))
	tx := fx - float64(x0)
	ty := fy - float64(y0)
	var sum [4]float64
	var weightSum float64
	for j := 0; j < 4; j++ {
		wy := bicubic(float64(j-1) - ty)
		if wy == 0 {
			continue
		}
		yy := y0 + j - 1
		if yy < 0 || yy >= src.height {
			continue
		}
		for i := 0; i < 4; i++ {
			wx := bicubic(float64(i-1) - tx)
			if wx == 0 {
				continue
			}
			xx := x0 + i - 1
			if xx < 0 || xx >= src.width {
				continue
			}
			weight := wx * wy
			offset := (yy*src.width + xx) * 4
			for channel := 0; channel < 4; channel++ {
				sum[channel] += float64(src.pixels[offset+channel]) * weight
			}
			weightSum += weight
		}
	}
	if weightSum == 0 {
		return color{}
	}
	var out color
	for channel := 0; channel < 4; channel++ {
		value := sum[channel] / weightSum
		value = math.Round(value)
		if value < 0 {
			value = 0
		}
		if value > 255 {
			value = 255
		}
		out[channel] = int(value)
	}
	return out
}

// pasteAffine 对应 static_render._paste_affine：把图层按对象矩阵和缩放变换后
// 合成到画布上，越界部分丢弃。
func pasteAffine(image *canvas, source *layer, left, top float64, matrix [6]float64, scale float64) {
	if image == nil || source == nil || source.width <= 0 || source.height <= 0 {
		return
	}
	width, height := source.width, source.height
	a, b, c, d, e, f := matrix[0], matrix[1], matrix[2], matrix[3], matrix[4], matrix[5]
	if !finite(a) || !finite(b) || !finite(c) || !finite(d) || !finite(e) || !finite(f) ||
		!finite(left) || !finite(top) || !finite(scale) {
		return
	}
	determinant := a*d - b*c
	if !finite(determinant) || math.Abs(determinant) < 1e-9 {
		return
	}
	// 单次渲染中间图层累计预算：超限后不再合成，避免异常图纸把同进程拖垮。
	if !image.chargeLayerPixels(width * height) {
		return
	}
	ox := a*left + c*top + e*scale
	oy := b*left + d*top + f*scale
	corners := [][2]float64{
		{ox, oy},
		{ox + a*float64(width), oy + b*float64(width)},
		{ox + c*float64(height), oy + d*float64(height)},
		{ox + a*float64(width) + c*float64(height), oy + b*float64(width) + d*float64(height)},
	}
	minX, minY := corners[0][0], corners[0][1]
	maxX, maxY := corners[0][0], corners[0][1]
	for _, corner := range corners[1:] {
		if !finite(corner[0]) || !finite(corner[1]) {
			return
		}
		minX = math.Min(minX, corner[0])
		minY = math.Min(minY, corner[1])
		maxX = math.Max(maxX, corner[0])
		maxY = math.Max(maxY, corner[1])
	}
	// 先在浮点域把目标区域裁剪到画布，再做整数转换：极端平移/缩放不会
	// 产生未定义的 int 转换，也不会遍历画布外的像素。
	minX = math.Max(minX, 0)
	minY = math.Max(minY, 0)
	maxX = math.Min(maxX, float64(image.width))
	maxY = math.Min(maxY, float64(image.height))
	if !finite(minX) || !finite(minY) || !finite(maxX) || !finite(maxY) || maxX <= minX || maxY <= minY {
		return
	}
	dx0 := int(math.Floor(minX))
	dy0 := int(math.Floor(minY))
	dx1 := int(math.Ceil(maxX))
	dy1 := int(math.Ceil(maxY))
	if dx1 <= dx0 || dy1 <= dy0 {
		return
	}
	ia, ib, ic, id := d/determinant, -b/determinant, -c/determinant, a/determinant
	for y := dy0; y < dy1; y++ {
		if y&63 == 0 {
			if err := image.cancelErr(); err != nil {
				return
			}
		}
		for x := dx0; x < dx1; x++ {
			px := float64(x) + 0.5
			py := float64(y) + 0.5
			localX := ia*(px-ox) + ic*(py-oy)
			localY := ib*(px-ox) + id*(py-oy)
			if localX < 0 || localY < 0 || localX >= float64(width) || localY >= float64(height) {
				continue
			}
			value := sampleBicubic(source, localX, localY)
			if value[3] <= 0 {
				continue
			}
			image.blend(x, y, value)
		}
	}
}

// rotate90Clockwise 把图层顺时针旋转 90 度，对应文字竖排的绘制方式。
func rotate90Clockwise(src *layer) *layer {
	out := newLayer(src.height, src.width)
	for y := 0; y < src.height; y++ {
		for x := 0; x < src.width; x++ {
			out.set(src.height-1-y, x, src.at(x, y))
		}
	}
	return out
}

// rotate270Pillow 对应 Pillow 的 Image.Transpose.ROTATE_270（逆时针 270 度，
// 即顺时针 90 度）。保留该别名便于与参考实现对照。
func rotate270Pillow(src *layer) *layer {
	return rotate90Clockwise(src)
}
