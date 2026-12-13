package render

import (
	"context"
	"errors"
	"fmt"
	"image"
	"image/draw"
	"math"

	"mini-scada/internal/mgp/internal/imgcheck"
)

// paintImage 对应 static_render._paint_image（类型 32）。
//
// 解码顺序：先只读容器头（格式/宽高/像素/GIF 帧表）并校验预算，再解码像素，
// 最后缩放/合成；任何超预算图片都在分配解码缓冲前被拒绝（对应独立复核问题
// "先解码后检查"）。
//
// 已知缺口（显式告警，不静默丢弃）：EMF/WMF 没有纯 Go 解码器，
// imgcheck.ReadHeader 会返回 imgcheck.UnsupportedFormat，这里转换为
// "图片格式 WMF 未支持"告警并跳过绘制；convert 侧同样显式报告。
func paintImage(image *canvas, object map[string]any, original []float64, matrix [6]float64, scale float64, warning warningFunc) error {
	if err := image.cancelErr(); err != nil {
		return err
	}
	data := anyBytes(object["image_data"])
	if len(data) == 0 {
		data = anyBytes(object["old_image"])
	}
	if len(data) == 0 {
		warning("图片资源为空或为缺失外链")
		return nil
	}
	if len(original) < 6 {
		warning("图片绘制区域为空")
		return nil
	}
	x0, y0, x1, y1 := original[0], original[1], original[4], original[5]
	if !finite(x0) || !finite(y0) || !finite(x1) || !finite(y1) || !finite(scale) || scale <= 0 {
		return fmt.Errorf("图片绘制区域无效")
	}
	left := int(math.Floor(math.Min(x0, x1) * scale))
	top := int(math.Floor(math.Min(y0, y1) * scale))
	width := int(math.Ceil(math.Abs(x1-x0) * scale))
	height := int(math.Ceil(math.Abs(y1-y0) * scale))
	if width <= 0 || height <= 0 {
		warning("图片绘制区域为空")
		return nil
	}
	// 目标绘制区域在解码前校验：异常图纸的极端坐标不会触发缩放分配。
	if err := checkImageTargetSize(width, height); err != nil {
		return err
	}
	// 解码前只读容器头：格式、宽高、像素、GIF 帧数超预算直接拒绝，不分配
	// 任何解码缓冲。先解包受支持的单图 EMF+，其他不支持的格式告警跳过。
	if bitmap := imgcheck.EmbeddedPNG(data); bitmap != nil {
		data = bitmap
		warning("已提取 EMF+ 单幅 PNG 底图，请核对裁剪、缩放和透明度")
	}
	header, err := readImageHeader(data)
	if err != nil {
		var unsupported imgcheck.UnsupportedFormat
		if errors.As(err, &unsupported) {
			warning(fmt.Sprintf("图片格式 %s 未支持（EMF/WMF 为已知缺口，已跳过绘制）", unsupported.Name))
			return nil
		}
		return err
	}
	// 单画面图片累计预算：先计入源图解码像素与目标缩放像素，再解码。多张
	// 图片叠加时，超预算的图片不再绘制并返回明确错误（render.go 记为图元
	// 告警），避免同一次渲染内存线性放大。
	if err := image.chargeImagePixels(header.width * header.height); err != nil {
		return err
	}
	if err := image.chargeImagePixels(width * height); err != nil {
		return err
	}
	if err := image.cancelErr(); err != nil {
		return err
	}
	source, _, frames, err := decodeImageWithHeader(data, header)
	if err != nil {
		return err
	}
	warning("图片插值、色彩和原厂显示效果尚未对照")
	if frames > 1 {
		warning("动画图片仅显示第一帧")
	}
	transparent := getInt(object, "transparent", 0)
	if transparent == 1 {
		warning("图片色键透明度已按原厂规则近似处理，尚未对照")
		accuracy := getInt(object, "transparency_accuracy", 100)
		if accuracy < 0 || accuracy > 100 {
			return fmt.Errorf("图片色键精度无效")
		}
		key, err := colorFromBytes(object["transparent_color"])
		if err != nil {
			return err
		}
		delta := 0.4 * float64(100-accuracy)
		lo := [3]int{}
		hi := [3]int{}
		for channel := 0; channel < 3; channel++ {
			lo[channel] = maxInt(0, int(float64(key[channel])-delta))
			hi[channel] = minInt(255, int(float64(key[channel])+delta))
		}
		for i := 0; i < source.width*source.height; i++ {
			offset := i * 4
			if source.pixels[offset+3] != 255 {
				continue
			}
			matched := true
			for channel := 0; channel < 3; channel++ {
				value := int(source.pixels[offset+channel])
				if value < lo[channel] || value > hi[channel] {
					matched = false
					break
				}
			}
			if matched {
				source.pixels[offset+3] = 0
			}
		}
	} else if transparent != 0 && transparent != 0xCCCCCCCC && transparent != 0xCDCDCDCD {
		warning("图片透明选项未知")
	}
	if showStyle, ok := intValue(object["show_style"]); ok && showStyle != -1 && showStyle != 1 {
		warning("图片显示模式未经原厂对照")
	}
	if err := image.cancelErr(); err != nil {
		return err
	}
	resized, err := resizeLanczos(image.ctx, source, width, height)
	if err != nil {
		return err
	}
	pasteAffine(image, resized, float64(left), float64(top), matrix, scale)
	return nil
}

// imageHeader 是图片容器头在解码前提供的尺寸信息。
type imageHeader struct {
	format string
	width  int
	height int
	frames int // GIF 帧表统计的帧数（只解首帧）；其他格式为 1
}

// readImageHeader 只读取容器头（DecodeConfig / GIF 块结构），不做像素解码：
// 格式、宽高、像素与 GIF 帧数必须在预算内，否则返回明确错误。具体实现与
// convert 的内嵌图片编码共用 internal/mgp/internal/imgcheck。
func readImageHeader(data []byte) (imageHeader, error) {
	header, err := imgcheck.ReadHeader(data)
	if err != nil {
		return imageHeader{}, err
	}
	return imageHeader{format: header.Format, width: header.Width, height: header.Height, frames: header.Frames}, nil
}

// decodeImage 解码 PNG/JPEG/GIF/BMP 为 RGBA 图层；解码前用容器头校验尺寸
// 预算，GIF 只解码第一帧（不使用 gif.DecodeAll）。不支持的格式返回
// imgcheck.UnsupportedFormat。
func decodeImage(data []byte) (*layer, string, int, error) {
	header, err := readImageHeader(data)
	if err != nil {
		if unsupported, ok := err.(imgcheck.UnsupportedFormat); ok {
			return nil, unsupported.Name, 0, err
		}
		return nil, header.format, 0, err
	}
	return decodeImageWithHeader(data, header)
}

// decodeImageWithHeader 按已通过预算校验的容器头解码首帧并转换为图层。
func decodeImageWithHeader(data []byte, header imageHeader) (*layer, string, int, error) {
	decoded, err := imgcheck.Decode(data, header.format)
	if err != nil {
		return nil, header.format, 0, err
	}
	bounds := decoded.Bounds()
	width := bounds.Dx()
	height := bounds.Dy()
	if err := checkImageSourceSize(width, height); err != nil {
		return nil, header.format, 0, err
	}
	// 转换为非预乘 RGBA，避免半透明像素颜色被预乘后变暗（Python 参考用 PIL RGBA 语义）。
	converted := image.NewNRGBA(image.Rect(0, 0, width, height))
	draw.Draw(converted, converted.Bounds(), decoded, bounds.Min, draw.Src)
	out, err := newLayerChecked(width, height)
	if err != nil {
		return nil, header.format, 0, err
	}
	copy(out.pixels, converted.Pix)
	return out, header.format, header.frames, nil
}

// lanczos 是 Lanczos3 重采样核。
func lanczos(value float64) float64 {
	value = math.Abs(value)
	if value == 0 {
		return 1
	}
	if value >= 3 {
		return 0
	}
	piValue := math.Pi * value
	return 3 * math.Sin(piValue) * math.Sin(piValue/3) / (piValue * piValue)
}

// resampleSupport 返回给定缩小比例下的 Lanczos 窗口半径，并夹取到
// maxResampleSupport 以限制极端缩小比例的计算量（常规比例不变）。
func resampleSupport(ratio float64) float64 {
	support := 3.0
	if ratio > 1 {
		support *= ratio
	}
	if support > maxResampleSupport {
		support = maxResampleSupport
	}
	return support
}

// resizeLanczos 用 Lanczos3 重采样缩放 RGBA 图层，对应 Pillow 的 LANCZOS。
// 横向中间图层是 width×source.height，可能与目标尺寸差异极大（极扁/极高的
// 源图），分配前按单层预算校验，超限返回明确错误。ctx 取消时尽快返回
// ctx.Err()，避免大图缩放期间无法中止。
func resizeLanczos(ctx context.Context, source *layer, width, height int) (*layer, error) {
	if source.width == width && source.height == height {
		return source, nil
	}
	if err := checkLayerSize(width, source.height); err != nil {
		return nil, fmt.Errorf("图片横向缩放中间图层超过预算：%v", err)
	}
	if err := checkLayerSize(width, height); err != nil {
		return nil, fmt.Errorf("图片目标缩放图层超过预算：%v", err)
	}
	horizontal, err := resampleHorizontal(ctx, source, width)
	if err != nil {
		return nil, err
	}
	return resampleVertical(ctx, horizontal, height)
}

func resampleHorizontal(ctx context.Context, source *layer, width int) (*layer, error) {
	out := newLayer(width, source.height)
	support := resampleSupport(float64(source.width) / float64(width))
	ratio := math.Max(1, float64(source.width)/float64(width))
	for y := 0; y < source.height; y++ {
		if y%64 == 0 {
			if err := contextErr(ctx); err != nil {
				return nil, err
			}
		}
		for x := 0; x < width; x++ {
			center := (float64(x)+0.5)*float64(source.width)/float64(width) - 0.5
			left := int(math.Ceil(center - support))
			right := int(math.Floor(center + support))
			var sum [4]float64
			weightSum := 0.0
			for index := left; index <= right; index++ {
				weight := lanczos((center - float64(index)) / ratio)
				if weight == 0 {
					continue
				}
				clamped := index
				if clamped < 0 {
					clamped = 0
				}
				if clamped >= source.width {
					clamped = source.width - 1
				}
				offset := (y*source.width + clamped) * 4
				for channel := 0; channel < 4; channel++ {
					sum[channel] += float64(source.pixels[offset+channel]) * weight
				}
				weightSum += weight
			}
			if weightSum != 0 {
				for channel := 0; channel < 4; channel++ {
					value := math.Round(sum[channel] / weightSum)
					out.pixels[(y*width+x)*4+channel] = clampByte(value)
				}
			}
		}
	}
	return out, nil
}

func resampleVertical(ctx context.Context, source *layer, height int) (*layer, error) {
	out := newLayer(source.width, height)
	support := resampleSupport(float64(source.height) / float64(height))
	ratio := math.Max(1, float64(source.height)/float64(height))
	for y := 0; y < height; y++ {
		if y%64 == 0 {
			if err := contextErr(ctx); err != nil {
				return nil, err
			}
		}
		center := (float64(y)+0.5)*float64(source.height)/float64(height) - 0.5
		top := int(math.Ceil(center - support))
		bottom := int(math.Floor(center + support))
		for x := 0; x < source.width; x++ {
			var sum [4]float64
			weightSum := 0.0
			for index := top; index <= bottom; index++ {
				weight := lanczos((center - float64(index)) / ratio)
				if weight == 0 {
					continue
				}
				clamped := index
				if clamped < 0 {
					clamped = 0
				}
				if clamped >= source.height {
					clamped = source.height - 1
				}
				offset := (clamped*source.width + x) * 4
				for channel := 0; channel < 4; channel++ {
					sum[channel] += float64(source.pixels[offset+channel]) * weight
				}
				weightSum += weight
			}
			if weightSum != 0 {
				for channel := 0; channel < 4; channel++ {
					value := math.Round(sum[channel] / weightSum)
					out.pixels[(y*source.width+x)*4+channel] = clampByte(value)
				}
			}
		}
	}
	return out, nil
}

func clampByte(value float64) uint8 {
	if value < 0 {
		return 0
	}
	if value > 255 {
		return 255
	}
	return uint8(value)
}
