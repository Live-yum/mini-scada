package convert

import (
	"bytes"
	"encoding/base64"
	"errors"
	"fmt"
	"image"
	"image/draw"
	"image/png"
	"math"
	"strings"

	"mini-scada/internal/mgp/geom"
	"mini-scada/internal/mgp/internal/imgcheck"
	"mini-scada/internal/mgp/lang"
)

// 本文件移植 ht_export 中文字、按钮与内嵌图片的转换逻辑。

// convertTextLike 处理文字、按钮和内嵌图片（kind 31/32/34）。
func (e *exporter) convertTextLike(object map[string]any, parent int, matrix [6]float64, kind int, left, right, top, bottom float64, warn func(string)) error {
	centerX, centerY := geom.Point(matrix, (left+right)/2, (top+bottom)/2)
	a, b, c, d := matrix[0], matrix[1], matrix[2], matrix[3]
	determinant := a*d - b*c
	angle := math.Atan2(b, a)
	if math.Abs(math.Abs(determinant)-1) > 1e-4 || math.Abs(a*c+b*d) > 1e-4 {
		warn("对象存在未校准的缩放或错切变换")
	}
	if determinant < 0 {
		warn("文字或图片的镜像无法准确转换")
	}
	props := map[string]any{
		"position": map[string]any{"x": centerX, "y": centerY},
		"width":    right - left,
		"height":   bottom - top,
		"rotation": angle,
	}
	if kind == 32 {
		return e.convertImage(object, parent, props, warn)
	}

	var text, family string
	var size float64
	var color [4]int
	var fontStyle int
	if kind == 34 {
		statesRaw, err := mustProp(object, "states")
		if err != nil {
			return err
		}
		states, err := objectList(statesRaw)
		if err != nil || len(states) == 0 {
			return errors.New("button states empty")
		}
		state := states[0]
		group := e.add("ht.Data", map[string]any{"name": "MGP 按钮"}, nil, parent, object)
		styleRaw, err := mustProp(state, "fill_style")
		if err != nil {
			return err
		}
		style, err := styleValue(styleRaw)
		if err != nil {
			return err
		}
		textColorRaw, err := mustProp(state, "text_color")
		if err != nil {
			return err
		}
		color, err = colorValue(textColorRaw)
		if err != nil {
			return err
		}
		parent = group
		buttonStyle, err := e.fillStyles(style, warn)
		if err != nil {
			return err
		}
		topRaw, err := mustProp(state, "top")
		if err != nil {
			return err
		}
		topColor, err := colorValue(topRaw)
		if err != nil {
			return err
		}
		frameWidth, err := mustNum(state, "frame_width")
		if err != nil {
			return err
		}
		buttonStyle["shape.border.color"] = cssColor(topColor)
		buttonStyle["shape.border.width"] = frameWidth
		rectangle := [][2]float64{{left, top}, {right, top}, {right, bottom}, {left, bottom}}
		if err := e.emitShape(parent, rectangle, true, buttonStyle, kind, matrix, object, warn); err != nil {
			return err
		}
		textRaw, err := mustProp(state, "text")
		if err != nil {
			return err
		}
		text = geom.Decode(textRaw)
		if font, ok := state["font"]; ok {
			family = geom.Decode(font)
		} else {
			family = "Verdana"
		}
		fontSize, err := numProp(state, "font_size", 12)
		if err != nil {
			return err
		}
		size = fontSize * 4 / 3
		fontStyle, err = intProp(state, "font_style", 0)
		if err != nil {
			return err
		}
		warn("按钮状态、边框效果和交互未完全转换")
	} else {
		contentRaw, err := mustProp(object, "content")
		if err != nil {
			return err
		}
		text = geom.Decode(contentRaw)
		fontRaw, err := mustProp(object, "font_name")
		if err != nil {
			return err
		}
		family = geom.Decode(fontRaw)
		fontSize, err := mustNum(object, "font_size")
		if err != nil {
			return err
		}
		if unit, ok := numeric(object["font_unit"]); ok && unit == 1 {
			size = fontSize * (4.0 / 3.0)
		} else {
			size = fontSize
		}
		colorRaw, err := mustProp(object, "color")
		if err != nil {
			return err
		}
		color, err = colorValue(colorRaw)
		if err != nil {
			return err
		}
		fontStyle, err = intProp(object, "font_style", 0)
		if err != nil {
			return err
		}
		warn("文字布局和字体未与原画面对照")
		if flags, err := intProp(object, "format_flags", 0); err != nil {
			return err
		} else if flags&2 != 0 {
			warn("竖排文字在HT可编辑图元中尚未转换")
		}
	}

	if lang.PlaceholderPattern.MatchString(text) {
		resolved, missing, err := lang.Resolve(text)
		if err != nil {
			warn("语言资源读取失败：" + err.Error())
		} else {
			text = resolved
			if len(missing) > 0 {
				warn("语言资源占位符未解析")
			}
		}
	}
	if !(size > 0 && size <= 1000) {
		return errors.New("字号无效")
	}
	family = strings.NewReplacer("\"", "", "'", "").Replace(family)
	if fontStyle&^3 != 0 {
		warn("文字下划线或删除线未转换")
	}
	font := ""
	if fontStyle&2 != 0 {
		font += "italic "
	}
	if fontStyle&1 != 0 {
		font += "bold "
	}
	font += fmt.Sprintf("%.3fpx \"%s\"", size, family)

	defaultAlign := 0.0
	if kind == 34 {
		defaultAlign = 1
	}
	horizontal, horizontalOK := optionalNumber(object, "horizontal", defaultAlign)
	vertical, verticalOK := optionalNumber(object, "vertical", defaultAlign)
	horizontalValid := horizontalOK && (horizontal == 0 || horizontal == 1 || horizontal == 2)
	verticalValid := verticalOK && (vertical == 0 || vertical == 1 || vertical == 2)
	if !horizontalValid || !verticalValid {
		warn("文字对齐值未知，使用居中")
	}
	alignment := "center"
	if horizontalValid {
		switch int(horizontal) {
		case 0:
			alignment = "left"
		case 1:
			alignment = "center"
		case 2:
			alignment = "right"
		}
	}
	valign := "middle"
	if verticalValid {
		switch int(vertical) {
		case 0:
			valign = "top"
		case 1:
			valign = "middle"
		case 2:
			valign = "bottom"
		}
	}
	e.add("ht.Text", props, map[string]any{
		"text":        text,
		"text.color":  cssColor(color),
		"text.font":   font,
		"text.align":  alignment,
		"text.vAlign": valign,
	}, parent, object)
	return nil
}

// convertImage 对应 kind == 32：把内嵌图片重新编码为 PNG data URI。
func (e *exporter) convertImage(object map[string]any, parent int, props map[string]any, warn func(string)) error {
	rawValue := object["image_data"]
	if !pyTruthy(rawValue) {
		rawValue = object["old_image"]
	}
	raw, ok := rawValue.([]byte)
	if !ok || len(raw) == 0 {
		warn("图片数据为空或为外链")
		return nil
	}
	if len(raw) > 32000000 {
		return errors.New("图片数据过大")
	}
	if bitmap := imgcheck.EmbeddedPNG(raw); bitmap != nil {
		raw = bitmap
		warn("已提取 EMF+ 单幅 PNG 底图，请核对裁剪、缩放和透明度")
	}
	dataURI, err := encodePNGDataURI(raw)
	if err != nil {
		return err
	}
	props["image"] = dataURI
	e.add("ht.Node", props, nil, parent, object)
	warn("内嵌图片在复现应用初始化后的离线 HT Canvas 中已显示；目标项目导入及透明色尚未校准")
	return nil
}

// encodePNGDataURI 复现参考实现“解码后转 RGBA 再保存 PNG”的像素语义。
// 注意：Go 与 Pillow 的 PNG 压缩器不同，输出字节不会与参考实现逐字节一致，
// 但解码后的 RGBA 像素一致。
//
// 解码顺序与 Python 参考（Pillow Image.open 时只读头、picture.load 前先检查
// width*height）一致：先用共享的 imgcheck 只读容器头，校验格式/宽高/像素预算
// （GIF 另含帧表预算），超限在分配任何解码缓冲前返回错误；通过后再解码。
// 支持 PNG/JPEG/GIF/BMP（x/image/bmp）。EMF/WMF 没有纯 Go 解码器，属于已知
// 缺口：返回显式的"不支持的图片格式"错误，由对象级报告记录，不静默丢弃。
func encodePNGDataURI(raw []byte) (string, error) {
	header, err := imgcheck.ReadHeader(raw)
	if err != nil {
		var unsupported imgcheck.UnsupportedFormat
		if errors.As(err, &unsupported) {
			return "", fmt.Errorf("%s（EMF/WMF 为已知缺口）", err.Error())
		}
		return "", err
	}
	picture, err := imgcheck.Decode(raw, header.Format)
	if err != nil {
		return "", err
	}
	nrgba := toNRGBA(picture)
	var output bytes.Buffer
	if err := png.Encode(&output, nrgba); err != nil {
		return "", fmt.Errorf("图片编码失败：%v", err)
	}
	return "data:image/png;base64," + base64.StdEncoding.EncodeToString(output.Bytes()), nil
}

func toNRGBA(picture image.Image) *image.NRGBA {
	if nrgba, ok := picture.(*image.NRGBA); ok {
		return nrgba
	}
	bounds := picture.Bounds()
	target := image.NewNRGBA(image.Rect(0, 0, bounds.Dx(), bounds.Dy()))
	draw.Draw(target, target.Bounds(), picture, bounds.Min, draw.Src)
	return target
}
