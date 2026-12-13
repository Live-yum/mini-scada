package parse

// 本文件移植 converter/src/mgp_parse/extra_shapes.py：类型 40（管道）与
// 类型 41（柱状图）的记录尾部。基础数据已由 parseObjectBase 解析，reader 位于
// 基础数据末尾。错误通过 parsePanic 冒泡到 parsePrimitive 边界。

func parseExtra(base map[string]any, reader *Reader) map[string]any {
	kind := base["type"].(int)
	version := mustU32(reader)
	if version != 1 {
		unsupportedPanic("偏移 %d：几何版本 %d 尚未验证", reader.Pos-4, version)
	}
	switch kind {
	case 40:
		closed := mustU32(reader)
		tension := mustF32(reader)
		count := mustCount(reader, "管线点")
		if (closed != 0 && closed != 1) || count > (reader.End-reader.Pos)/8 {
			unsupportedPanic("偏移 %d：管线点数量或闭合标志无效", reader.Pos)
		}
		points := make([]any, count)
		for i := range points {
			points[i] = []any{mustF32(reader), mustF32(reader)}
		}
		pipeVersion := mustU32(reader)
		if pipeVersion != 1 {
			unsupportedPanic("偏移 %d：管线版本 %d 尚未验证", reader.Pos-4, pipeVersion)
		}
		inside := mustTake(reader, 40)
		outside := mustTake(reader, 40)
		base["shape_version"] = version
		base["closed"] = closed
		base["tension"] = tension
		base["points"] = points
		base["pipe_version"] = pipeVersion
		base["pipe_inside"] = inside
		base["pipe_outside"] = outside
		base["pipe_inside_decoded"] = mustStyle(inside)
		base["pipe_outside_decoded"] = mustStyle(outside)
		base["pipe_type"] = mustString(reader)
	case 41:
		base["shape_version"] = version
		base["points"] = takeFloats(reader, 8)
		barVersion := mustU32(reader)
		if barVersion != 2 {
			unsupportedPanic("偏移 %d：棒图版本 %d 尚未验证", reader.Pos-4, barVersion)
		}
		scaleColor := mustTake(reader, 40)
		maxScale := mustF32(reader)
		minScale := mustF32(reader)
		scaleCount := mustU32(reader)
		showScale := mustU32(reader)
		showNext := mustU32(reader)
		currentValue := mustF32(reader)
		barFill := mustTake(reader, 40)
		pn := mustString(reader)
		cvi := mustString(reader)
		mui := mustString(reader)
		mdi := mustString(reader)
		scaleLine := mustTake(reader, 40)
		fontName := mustString(reader)
		domain := mustU32(reader)
		percents := mustTake(reader, 3)
		maxPercent, minPercent, fillDirection := int(percents[0]), int(percents[1]), int(percents[2])
		showScaleValue := mustU32(reader)
		outputFormat := int(mustTake(reader, 1)[0])
		showEngValue := mustU32(reader)
		fontSize := mustU32(reader)
		barRectLine := mustTake(reader, 40)
		gap := make([]any, 4)
		for i := range gap {
			gap[i] = int(mustTake(reader, 1)[0])
		}
		scaleLength := int(mustTake(reader, 1)[0])
		background := mustTake(reader, 40)
		base["bar_version"] = barVersion
		base["scale_color"] = scaleColor
		base["scale_color_decoded"] = mustStyle(scaleColor)
		base["max_scale"] = maxScale
		base["min_scale"] = minScale
		base["scale_count"] = scaleCount
		base["show_scale"] = showScale
		base["show_next"] = showNext
		base["current_value"] = currentValue
		base["bar_fill"] = barFill
		base["bar_fill_decoded"] = mustStyle(barFill)
		base["pn"] = pn
		base["cvi"] = cvi
		base["mui"] = mui
		base["mdi"] = mdi
		base["scale_line"] = scaleLine
		base["scale_line_decoded"] = mustStyle(scaleLine)
		base["font_name"] = fontName
		base["domain"] = domain
		base["max_percent"] = maxPercent
		base["min_percent"] = minPercent
		base["fill_direction"] = fillDirection
		base["show_scale_value"] = showScaleValue
		base["output_format"] = outputFormat
		base["show_eng_value"] = showEngValue
		base["font_size"] = fontSize
		base["bar_rect_line"] = barRectLine
		base["bar_rect_line_decoded"] = mustStyle(barRectLine)
		base["gap"] = gap
		base["scale_length"] = scaleLength
		base["bar_background"] = background
		base["bar_background_decoded"] = mustStyle(background)
	default:
		unsupportedPanic("图元类型 %d 不属于额外图元", kind)
	}
	base["next_offset"] = reader.Pos
	return base
}
