package parse

func decodeColor(raw []byte) ([4]int, error) {
	if len(raw) != 4 {
		return [4]int{}, unsupported("颜色长度不是4字节")
	}
	first, green, third, alpha := int(raw[0]), int(raw[1]), int(raw[2]), int(raw[3])
	if alpha != 0 {
		return [4]int{third, green, first, alpha}, nil
	}
	return [4]int{first, green, third, 255}, nil
}

// DecodeStyle 解析序列化的 STRUCT_COLOREx，不计算动态或渐变状态。
func DecodeStyle(raw []byte) (map[string]any, error) {
	if len(raw) != 40 {
		return nil, unsupported("颜色样式长度不是40字节")
	}
	filled := int(readU32At(raw, 0))
	brushType := int(readU32At(raw, 4))
	toCenter := int(readU32At(raw, 8))
	endColor, err := decodeColor(raw[12:16])
	if err != nil {
		return nil, err
	}
	hatchStyle := int(readU32At(raw, 16))
	style := int(readU32At(raw, 20))
	gradientMode := int(readU32At(raw, 24))
	startColor, err := decodeColor(raw[28:32])
	if err != nil {
		return nil, err
	}
	centerX := float64(f32At(raw, 32))
	centerY := float64(f32At(raw, 36))
	return map[string]any{
		"filled":        filled,
		"brush_type":    brushType,
		"to_center":     toCenter,
		"end_color":     colorValues(endColor),
		"hatch_style":   hatchStyle,
		"style":         style,
		"gradient_mode": gradientMode,
		"start_color":   colorValues(startColor),
		"center_x":      centerX,
		"center_y":      centerY,
	}, nil
}

func colorValues(color [4]int) []any {
	return []any{color[0], color[1], color[2], color[3]}
}

func f32At(data []byte, offset int) float32 {
	return float32frombits(readU32At(data, offset))
}
