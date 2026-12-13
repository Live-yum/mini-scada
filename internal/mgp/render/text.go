package render

import (
	"context"
	"fmt"
	"math"
	"strings"
	"unicode"

	"mini-scada/internal/mgp/geom"
	"mini-scada/internal/mgp/internal/maputil"
	"mini-scada/internal/mgp/lang"
)

// textRun 是一段使用同一字体的文字，对应 _paint_text 里的 runs。
type textRun struct {
	font *fontFile
	text []rune
}

// paintText 对应 static_render._paint_text。
func paintText(
	image *canvas,
	box [4]float64,
	text string,
	family string,
	size float64,
	style int,
	horizontal int,
	vertical int,
	fillColor color,
	scale float64,
	matrix [6]float64,
	warning warningFunc,
	formatFlags int,
	autoScale bool,
	scaleRatio float64,
	trimming int,
	useNative bool,
	wrapRectangle bool,
) error {
	if err := image.cancelErr(); err != nil {
		return err
	}
	warning("文字度量、回退字体及裁切未经原画面对照")
	if lang.PlaceholderPattern.MatchString(text) {
		warning("语言资源占位符未解析，显示原始代码")
	}
	x0 := pyRound(box[0] * scale)
	y0 := pyRound(box[1] * scale)
	x1 := pyRound(box[2] * scale)
	y1 := pyRound(box[3] * scale)
	left, right := minInt(x0, x1), maxInt(x0, x1)
	top, bottom := minInt(y0, y1), maxInt(y0, y1)
	width, height := right-left, bottom-top
	if width <= 0 || height <= 0 {
		warning("文字框大小无效")
		return nil
	}
	if width*height > 20_000_000 || maxInt(width, height) > 16000 {
		return fmt.Errorf("文字框尺寸过大")
	}
	if useNative {
		nativeLayer, offsetX, offsetY, fallback, err := renderNativeText(
			image.ctx, text, family, size*scale, style, horizontal, vertical, fillColor,
			width, height, formatFlags, trimming, autoScale, scaleRatio, wrapRectangle,
		)
		if err != nil {
			if ctxErr := image.cancelErr(); ctxErr != nil {
				return ctxErr
			}
			warning(fmt.Sprintf("原生文字绘制不可用，使用近似方式：%v", err))
		} else {
			if fallback {
				warning("原字体不可用，使用宋体代替")
			}
			pasteAffine(image, nativeLayer, float64(left+offsetX), float64(top+offsetY), matrix, scale)
			return nil
		}
	}
	if style&^3 != 0 {
		warning("下划线或删除线尚未实现")
	}
	fontPx := float64(maxInt(1, pyRound(size*scale)))
	choice, err := chooseFont(family, style)
	if err != nil {
		return err
	}
	if !choice.exact {
		warning("部分字体不可用，使用系统回退字体")
	}
	lines := splitTextLines(text)
	if len(lines) > 100 {
		return fmt.Errorf("文字行数异常")
	}
	primaryAscent, primaryDescent := choice.primary.metrics(fontPx)
	fallbackAscent, fallbackDescent := choice.fallback.metrics(fontPx)
	lineHeight := float64(maxInt(primaryAscent+primaryDescent, fallbackAscent+fallbackDescent))
	runs := make([][]textRun, 0, len(lines))
	for _, line := range lines {
		runs = append(runs, splitRuns(choice.primary, choice.fallback, line, warning))
	}
	directionVertical := formatFlags&2 != 0
	layoutWidth, layoutHeight := width, height
	if directionVertical {
		layoutWidth, layoutHeight = height, width
	}
	textLayer := newLayer(layoutWidth, layoutHeight)
	totalHeight := lineHeight * float64(len(runs))
	offset := float64(layoutHeight) - totalHeight
	var y float64
	if directionVertical {
		switch vertical {
		case 0:
			y = offset
		case 1:
			y = offset / 2
		default:
			y = 0
		}
	} else {
		switch vertical {
		case 0:
			y = 0
		case 1:
			y = offset / 2
		default:
			y = offset
		}
	}
	for _, lineRuns := range runs {
		measured := 0.0
		for _, run := range lineRuns {
			measured += textLength(run.font, run.text, fontPx)
		}
		var x float64
		switch horizontal {
		case 0:
			x = 0
		case 1:
			x = (float64(layoutWidth) - measured) / 2
		default:
			x = float64(layoutWidth) - measured
		}
		for _, run := range lineRuns {
			if err := image.cancelErr(); err != nil {
				return err
			}
			drawTextRun(image.ctx, textLayer, run.font, run.text, x, y, fontPx, fillColor)
			x += textLength(run.font, run.text, fontPx)
		}
		y += lineHeight
	}
	if directionVertical {
		textLayer = rotate270Pillow(textLayer)
	}
	pasteAffine(image, textLayer, float64(left), float64(top), matrix, scale)
	return nil
}

// resolveTextPlaceholders is applied at the draw call sites so PNG output and
// HT export always agree on resolved language strings.
func resolveTextPlaceholders(text string, warning warningFunc) string {
	if !lang.PlaceholderPattern.MatchString(text) {
		return text
	}
	resolved, missing, err := lang.Resolve(text)
	if err != nil {
		warning("语言资源读取失败，显示原始代码")
		return text
	}
	if len(missing) > 0 {
		warning("语言资源占位符未解析，显示原始代码")
	}
	return resolved
}

// splitTextLines 对应参考实现的换行拆分。
func splitTextLines(text string) []string {
	cr := string(rune(13))
	lf := string(rune(10))
	text = strings.ReplaceAll(text, cr+lf, lf)
	text = strings.ReplaceAll(text, cr, lf)
	return strings.Split(text, lf)
}

// textLength 对应 PIL 的 font.getlength：26.6 定点步进之和。
func textLength(font *fontFile, text []rune, size float64) float64 {
	total := 0
	for _, char := range text {
		total += font.advancePixels(font.glyphIndex(char), size)
	}
	return float64(total) / 64
}

// drawTextRun 在图层上按基线绘制一段同字体文字。
func drawTextRun(ctx context.Context, target *layer, font *fontFile, text []rune, x, y, size float64, fillColor color) {
	ascent, _ := font.metrics(size)
	baseline := y + float64(ascent)
	pen := x
	for index, char := range text {
		if index&63 == 0 {
			if err := contextErr(ctx); err != nil {
				return
			}
		}
		glyph := font.glyphIndex(char)
		if glyph == 0 {
			continue
		}
		drawGlyph(ctx, target, font, glyph, pen, baseline, size, fillColor)
		pen += float64(font.advancePixels(glyph, size)) / 64
	}
}

// splitRuns 按字形覆盖把一行文字拆成字体 run，对应 _paint_text 的回退逻辑。
func splitRuns(primary, fallback *fontFile, line string, warning warningFunc) []textRun {
	lineRuns := make([]textRun, 0, len(line))
	for _, char := range line {
		if char < 32 {
			warning("控制字符未绘制")
			continue
		}
		selected := primary
		if !primary.hasGlyph(char) {
			selected = fallback
			if !fallback.hasGlyph(char) {
				warning("部分文字在可用字体中缺字")
			}
			if fallback != primary {
				warning("部分文字使用了字体回退")
			}
		}
		if len(lineRuns) > 0 && lineRuns[len(lineRuns)-1].font == selected {
			lineRuns[len(lineRuns)-1].text = append(lineRuns[len(lineRuns)-1].text, char)
		} else {
			lineRuns = append(lineRuns, textRun{font: selected, text: []rune{char}})
		}
	}
	return lineRuns
}

// drawTextRunBaseline 在指定基线上绘制一段文字，用于原生文字的共享基线排版。
func drawTextRunBaseline(ctx context.Context, target *layer, font *fontFile, text []rune, x, baseline, size float64, fillColor color) {
	pen := x
	for index, char := range text {
		if index&63 == 0 {
			if err := contextErr(ctx); err != nil {
				return
			}
		}
		glyph := font.glyphIndex(char)
		if glyph == 0 {
			continue
		}
		drawGlyph(ctx, target, font, glyph, pen, baseline, size, fillColor)
		pen += float64(font.advancePixels(glyph, size)) / 64
	}
}

// drawGlyph 把字形轮廓栅格化成抗锯齿蒙版并写入图层。
func drawGlyph(ctx context.Context, target *layer, font *fontFile, glyph int, penX, baseline, size float64, fillColor color) {
	if err := contextErr(ctx); err != nil {
		return
	}
	contours, err := font.glyphContours(glyph)
	if err != nil || len(contours) == 0 {
		return
	}
	scale := size / float64(font.unitsPerEm)
	polygons := make([][][2]float64, len(contours))
	minX, minY := math.Inf(1), math.Inf(1)
	maxX, maxY := math.Inf(-1), math.Inf(-1)
	for i, contour := range contours {
		polygon := make([][2]float64, len(contour))
		for j, point := range contour {
			x := penX + point[0]*scale
			y := baseline - point[1]*scale
			polygon[j] = [2]float64{x, y}
			minX = math.Min(minX, x)
			minY = math.Min(minY, y)
			maxX = math.Max(maxX, x)
			maxY = math.Max(maxY, y)
		}
		polygons[i] = polygon
	}
	left := maxInt(0, int(math.Floor(minX))-1)
	top := maxInt(0, int(math.Floor(minY))-1)
	right := minInt(target.width, int(math.Ceil(maxX))+1)
	bottom := minInt(target.height, int(math.Ceil(maxY))+1)
	if right <= left || bottom <= top {
		return
	}
	const subSamples = 4
	coverage := make([]float64, (right-left)*(bottom-top))
	for row := top; row < bottom; row++ {
		if row&31 == 0 {
			if err := contextErr(ctx); err != nil {
				return
			}
		}
		for subY := 0; subY < subSamples; subY++ {
			sampleY := float64(row) + (float64(subY)+0.5)/subSamples
			type crossing struct {
				x         float64
				direction int
			}
			crossings := make([]crossing, 0, 8)
			for _, polygon := range polygons {
				n := len(polygon)
				for i := 0; i < n; i++ {
					p0 := polygon[i]
					p1 := polygon[(i+1)%n]
					if (p0[1] <= sampleY && p1[1] > sampleY) || (p1[1] <= sampleY && p0[1] > sampleY) {
						x := p0[0] + (sampleY-p0[1])*(p1[0]-p0[0])/(p1[1]-p0[1])
						direction := 1
						if p1[1] < p0[1] {
							direction = -1
						}
						crossings = append(crossings, crossing{x: x, direction: direction})
					}
				}
			}
			if len(crossings) < 2 {
				continue
			}
			for i := 1; i < len(crossings); i++ {
				current := crossings[i]
				j := i - 1
				for j >= 0 && crossings[j].x > current.x {
					crossings[j+1] = crossings[j]
					j--
				}
				crossings[j+1] = current
			}
			winding := 0
			spanStart := 0.0
			for _, point := range crossings {
				if winding == 0 {
					spanStart = point.x
				}
				winding += point.direction
				if winding == 0 {
					fillSpanCoverage(coverage, left, top, right, row, spanStart, point.x, subY, subSamples)
				}
			}
		}
	}
	for y := top; y < bottom; y++ {
		for x := left; x < right; x++ {
			value := coverage[(y-top)*(right-left)+(x-left)]
			if value <= 0 {
				continue
			}
			alpha := int(math.Round(value * float64(fillColor[3])))
			if alpha <= 0 {
				continue
			}
			if alpha > 255 {
				alpha = 255
			}
			target.set(x, y, color{fillColor[0], fillColor[1], fillColor[2], alpha})
		}
	}
}

// fillSpanCoverage 把一行子扫描线的覆盖区间累加到像素覆盖率。
func fillSpanCoverage(coverage []float64, left, top, right, row int, start, end float64, subY, subSamples int) {
	if start > end {
		start, end = end, start
	}
	firstCol := int(math.Floor(start))
	lastCol := int(math.Ceil(end))
	if firstCol < left {
		firstCol = left
	}
	if lastCol >= right {
		lastCol = right - 1
	}
	for x := firstCol; x <= lastCol; x++ {
		hits := 0
		for subX := 0; subX < subSamples; subX++ {
			sampleX := float64(x) + (float64(subX)+0.5)/float64(subSamples)
			if sampleX >= start && sampleX <= end {
				hits++
			}
		}
		if hits > 0 {
			coverage[(row-top)*(right-left)+(x-left)] += float64(hits) / float64(subSamples*subSamples)
		}
	}
}

// renderNativeText 对应 mgp_convert.native_text.render_native_text 的排版逻辑，
// 用纯 Go 轮廓栅格化替代 GDI+ GdipDrawString；字体回退按字形覆盖逐字选择，
// 与 GDI+ 的字体链接行为近似。
func renderNativeText(
	ctx context.Context,
	text, family string,
	size float64,
	style, horizontal, vertical int,
	fillColor color,
	width, height, formatFlags, trimming int,
	autoScale bool,
	ratio float64,
	wrapRectangle bool,
) (*layer, int, int, bool, error) {
	if formatFlags != 0 && formatFlags != 2 {
		return nil, 0, 0, false, fmt.Errorf("GDI+ 文字方向或裁切方式尚未支持")
	}
	if trimming < 0 || trimming > 5 {
		return nil, 0, 0, false, fmt.Errorf("GDI+ 文字方向或裁切方式尚未支持")
	}
	if !finite(ratio) || ratio <= 0 || ratio > 100 {
		return nil, 0, 0, false, fmt.Errorf("文字缩放比例无效")
	}
	if err := contextErr(ctx); err != nil {
		return nil, 0, 0, false, err
	}
	lines := splitTextLines(text)
	maxLen := 0
	for _, line := range lines {
		if len([]rune(line)) > maxLen {
			maxLen = len([]rune(line))
		}
	}
	if len(lines) > 100 || maxLen > 4096 {
		return nil, 0, 0, false, fmt.Errorf("文字长度或行数过大")
	}
	padX, padY := 0, 0
	if autoScale {
		advance := int(math.Ceil(float64(maxLen+3) * size * 1.5))
		cross := int(math.Ceil(float64(len(lines)+3) * size * 1.5))
		padX, padY = advance, cross
		if formatFlags == 2 {
			padX, padY = cross, advance
		}
	}
	layerWidth := width + 2*padX
	layerHeight := height + 2*padY
	if layerWidth <= 0 || layerHeight <= 0 || layerWidth*layerHeight > 20_000_000 || maxInt(layerWidth, layerHeight) > 16000 {
		return nil, 0, 0, false, fmt.Errorf("GDI+ 画布尺寸无效")
	}
	choice, err := chooseFont(family, style)
	fallback := false
	if err != nil {
		fallback = true
		choice, err = chooseFont("宋体", style)
		if err != nil {
			return nil, 0, 0, false, err
		}
	}
	fontPx := size
	// Buttons and non-auto-scaled native text use a GDI+ layout rectangle.
	// Auto-scaled type 31 labels instead use an anchor without a wrapping box.
	if wrapRectangle && !autoScale && formatFlags == 0 {
		lines, err = wrapRectangleText(ctx, lines, choice.primary, choice.fallback, fontPx, float64(width))
		if err != nil {
			return nil, 0, 0, false, err
		}
	}
	primaryAscent, primaryDescent := choice.primary.metrics(fontPx)
	fallbackAscent, fallbackDescent := choice.fallback.metrics(fontPx)
	lineHeight := float64(maxInt(primaryAscent+primaryDescent, fallbackAscent+fallbackDescent))
	if lineHeight <= 0 {
		lineHeight = fontPx
	}
	directionVertical := formatFlags == 2
	canvasWidth, canvasHeight := layerWidth, layerHeight
	layoutWidth, layoutHeight := width, height
	anchorX := float64(padX)
	anchorY := float64(padY)
	align := horizontal
	lineAlign := vertical
	if directionVertical {
		// Construct vertical text in the transposed local coordinate system;
		// clockwise rotation maps its horizontal advance to output Y.
		canvasWidth, canvasHeight = layerHeight, layerWidth
		layoutWidth, layoutHeight = height, width
		anchorX, anchorY = float64(padY), float64(padX)
		align, lineAlign = vertical, 2-horizontal
	}
	textLayer := newLayer(canvasWidth, canvasHeight)
	if autoScale {
		if directionVertical {
			anchorX += float64(height) * float64(vertical) / 2
			anchorY = float64(layerWidth-padX) - float64(width)*float64(horizontal)/2
		} else {
			anchorX += float64(width) * float64(horizontal) / 2
			anchorY += float64(height) * float64(vertical) / 2
		}
	}
	silent := func(string) {}
	lineRuns := make([][]textRun, len(lines))
	lineWidths := make([]float64, len(lines))
	blockWidth := 0.0
	for i, line := range lines {
		lineRuns[i] = splitRuns(choice.primary, choice.fallback, line, silent)
		measured := 0.0
		for _, run := range lineRuns[i] {
			measured += textLength(run.font, run.text, fontPx)
		}
		lineWidths[i] = measured
		if measured > blockWidth {
			blockWidth = measured
		}
	}
	blockHeight := lineHeight * float64(len(lines))
	var blockLeft, blockTop float64
	if autoScale {
		switch align {
		case 0:
			blockLeft = anchorX
		case 1:
			blockLeft = anchorX - blockWidth/2
		default:
			blockLeft = anchorX - blockWidth
		}
		switch lineAlign {
		case 0:
			blockTop = anchorY
		case 1:
			blockTop = anchorY - blockHeight/2
		default:
			blockTop = anchorY - blockHeight
		}
	} else {
		layoutX, layoutY := float64(padX), float64(padY)
		if directionVertical {
			layoutX, layoutY = float64(padY), float64(padX)
		}
		switch align {
		case 0:
			blockLeft = layoutX
		case 1:
			blockLeft = layoutX + (float64(layoutWidth)-blockWidth)/2
		default:
			blockLeft = layoutX + float64(layoutWidth) - blockWidth
		}
		switch lineAlign {
		case 0:
			blockTop = layoutY
		case 1:
			blockTop = layoutY + (float64(layoutHeight)-blockHeight)/2
		default:
			blockTop = layoutY + float64(layoutHeight) - blockHeight
		}
	}
	for i := range lines {
		if err := contextErr(ctx); err != nil {
			return nil, 0, 0, false, err
		}
		lineX := blockLeft
		switch align {
		case 1:
			lineX += (blockWidth - lineWidths[i]) / 2
		case 2:
			lineX += blockWidth - lineWidths[i]
		}
		baseline := blockTop + float64(i)*lineHeight + float64(primaryAscent)
		x := lineX
		for _, run := range lineRuns[i] {
			drawTextRunBaseline(ctx, textLayer, run.font, run.text, x, baseline, fontPx, fillColor)
			x += textLength(run.font, run.text, fontPx)
		}
	}
	if ratio != 1 {
		scaleRatioLayer(ctx, textLayer, anchorX, anchorY, ratio, false)
	}
	if err := contextErr(ctx); err != nil {
		return nil, 0, 0, false, err
	}
	if directionVertical {
		textLayer = rotate90Clockwise(textLayer)
	}
	if !autoScale {
		clipLayer(ctx, textLayer, padX, padY, width, height)
	}
	if err := contextErr(ctx); err != nil {
		return nil, 0, 0, false, err
	}
	return textLayer, -padX, -padY, fallback, nil
}

// wrapRectangleText approximates the default horizontal GDI+ rectangle layout,
// including its side bearings. Anchored or unsupported text formats must not
// be routed through this approximation.
func wrapRectangleText(ctx context.Context, lines []string, primary, fallback *fontFile, size, width float64) ([]string, error) {
	available := math.Max(1, width-size/3)
	result := make([]string, 0, len(lines))
	for _, line := range lines {
		chars := []rune(line)
		advances := make([]float64, len(chars)+1)
		wordEnds := make([]int, len(chars))
		for i := 0; i < len(chars); {
			if i&63 == 0 {
				if err := contextErr(ctx); err != nil {
					return nil, err
				}
			}
			end := i + 1
			if isRectangleWordRune(chars[i]) {
				for end < len(chars) && isRectangleWordRune(chars[end]) {
					end++
				}
			}
			for j := i; j < end; j++ {
				font := primary
				if !font.hasGlyph(chars[j]) {
					font = fallback
				}
				advances[j+1] = advances[j] + textLength(font, chars[j:j+1], size)
				wordEnds[j] = end
			}
			i = end
		}
		start, pos := 0, 0
		used := 0.0
		lastSpace := -1
		for pos < len(chars) {
			if pos&63 == 0 {
				if err := contextErr(ctx); err != nil {
					return nil, err
				}
			}
			end := wordEnds[pos]
			// Keep ordinary Latin words together when they fit, but allow a
			// long identifier to break instead of silently dropping characters.
			advance := advances[end] - advances[pos]
			if used+advance > available && pos > start {
				lineEnd := pos
				if lastSpace > start {
					lineEnd, pos = lastSpace, lastSpace
				}
				for lineEnd > start && unicode.IsSpace(chars[lineEnd-1]) {
					lineEnd--
				}
				result = append(result, string(chars[start:lineEnd]))
				if len(result) > 100 {
					return nil, fmt.Errorf("文字行数异常")
				}
				// GDI+ consumes whitespace at a soft break rather than making
				// it occupy the next line. Source button captions often use a
				// long run of spaces instead of an explicit line break.
				for pos < len(chars) && unicode.IsSpace(chars[pos]) {
					pos++
				}
				start, used, lastSpace = pos, 0, -1
				continue
			}
			if advance > available && end > pos+1 {
				end = pos + 1
				advance = advances[end] - advances[pos]
			}
			if unicode.IsSpace(chars[pos]) && (pos == start || !unicode.IsSpace(chars[pos-1])) {
				lastSpace = pos
			}
			used += advance
			pos = end
		}
		if start < len(chars) || len(chars) == 0 {
			result = append(result, string(chars[start:]))
		}
		if len(result) > 100 {
			return nil, fmt.Errorf("文字行数异常")
		}
	}
	return result, nil
}

func isRectangleWordRune(char rune) bool {
	return char < 128 && (unicode.IsLetter(char) || unicode.IsDigit(char) || char == '_')
}

// scaleRatioLayer 按原生文字的缩放比例围绕锚点缩放图层内容。
func scaleRatioLayer(ctx context.Context, target *layer, anchorX, anchorY, ratio float64, vertical bool) {
	source := *target
	target.pixels = make([]uint8, len(source.pixels))
	for y := 0; y < target.height; y++ {
		if y&63 == 0 {
			if err := contextErr(ctx); err != nil {
				return
			}
		}
		for x := 0; x < target.width; x++ {
			sourceX := float64(x) + 0.5
			sourceY := float64(y) + 0.5
			if vertical {
				sourceY = anchorY + (sourceY-anchorY)/ratio
			} else {
				sourceX = anchorX + (sourceX-anchorX)/ratio
			}
			value := sampleBicubic(&source, sourceX, sourceY)
			target.set(x, y, value)
		}
	}
}

// clipLayer 把图层裁剪到文字框矩形内。
func clipLayer(ctx context.Context, target *layer, left, top, width, height int) {
	for y := 0; y < target.height; y++ {
		if y&63 == 0 {
			if err := contextErr(ctx); err != nil {
				return
			}
		}
		for x := 0; x < target.width; x++ {
			if x < left || y < top || x >= left+width || y >= top+height {
				offset := (y*target.width + x) * 4
				target.pixels[offset] = 0
				target.pixels[offset+1] = 0
				target.pixels[offset+2] = 0
				target.pixels[offset+3] = 0
			}
		}
	}
}

// paintTextObject 对应 _paint_one 里文字与按钮的画法（类型 31/34）。
func paintTextObject(image *canvas, object map[string]any, kind int, original []float64, scale float64, matrix [6]float64, warning warningFunc) error {
	if err := image.cancelErr(); err != nil {
		return err
	}
	// 文字/按钮使用首尾两个角点（索引 0/1 与 4/5）；畸形数据可能只给 4 个
	// 坐标，先做长度检查，返回对象级错误而不是越界 panic。
	if len(original) < 8 {
		return fmt.Errorf("坐标点数量不足")
	}
	box := [4]float64{original[0], original[1], original[4], original[5]}
	var text string
	var family string
	var size float64
	var style int
	var horizontal, vertical int
	var formatFlags int
	var fillColor color
	if kind == 34 {
		states := getList(object, "states")
		if len(states) == 0 {
			return fmt.Errorf("缺少字段 states")
		}
		state := mapValue(states[0])
		if state == nil {
			return fmt.Errorf("按钮状态无效")
		}
		var fill map[string]any
		var err error
		if _, ok := state["fill_style"]; ok {
			fill, err = styleOf(state, "fill_style")
			if err != nil {
				return err
			}
		} else {
			background, err := colorFromBytes(state["background"])
			if err != nil {
				return err
			}
			fill = map[string]any{
				"fill":     1,
				"brush":    0,
				"start":    colorValues(background),
				"end":      colorValues(background),
				"pattern":  0,
				"gradient": 0,
				"cx":       0.5,
				"cy":       0.5,
			}
		}
		brush := styleInt(fill, "brush", 0)
		if brush != 0 && brush != 1 && brush != 3 && brush != 4 {
			fill["brush"] = 0
		}
		left, right := math.Min(box[0], box[2]), math.Max(box[0], box[2])
		top, bottom := math.Min(box[1], box[3]), math.Max(box[1], box[3])
		localPoints := [][2]float64{{left, bottom}, {left, top}, {right, top}, {right, bottom}}
		if err := fillPolygon(image, localPoints, fill, scale, matrix, warning, false); err != nil {
			return err
		}
		buttonPoints := transformPoints(localPoints, matrix, scale)
		border, ok := floatValue(state["frame_width"])
		if !ok {
			return fmt.Errorf("缺少字段 frame_width")
		}
		if !finite(border) || border < 0 || border > 1000 {
			return fmt.Errorf("按钮边框宽度无效")
		}
		topColor, err := colorFromBytes(state["top"])
		if err != nil {
			return err
		}
		bottomColor, err := colorFromBytes(state["bottom"])
		if err != nil {
			return err
		}
		image.strokePolyline(buttonPoints[:3], topColor, float64(maxInt(1, pyRound(border*scale))))
		image.strokePolyline([][2]float64{buttonPoints[0], buttonPoints[3], buttonPoints[2]}, bottomColor, float64(maxInt(1, pyRound((border+1)*scale))))
		text = geom.Decode(state["text"])
		family = geom.Decode(state["font"])
		if family == "" {
			family = "Verdana"
		}
		size = getFloat(state, "font_size", 12) * 4 / 3
		style = getInt(state, "font_style", 0)
		horizontal = 1
		vertical = 1
		if value, ok := object["horizontal"]; ok && value != nil {
			if number, ok := intValue(value); ok {
				horizontal = number
			}
		}
		if value, ok := object["vertical"]; ok && value != nil {
			if number, ok := intValue(value); ok {
				vertical = number
			}
		}
		fillColor, err = colorFromBytes(state["text_color"])
		if err != nil {
			return err
		}
		formatFlags = 0
	} else {
		text = geom.Decode(object["content"])
		family = geom.Decode(object["font_name"])
		fontUnit := getInt(object, "font_unit", 0)
		if fontUnit != 0 && fontUnit != 1 {
			warning("文字单位未识别，按像素处理")
		}
		fontSize, ok := floatValue(object["font_size"])
		if !ok {
			return fmt.Errorf("缺少字段 font_size")
		}
		size = fontSize
		if fontUnit == 1 {
			size = fontSize * 4 / 3
		}
		style = getInt(object, "font_style", 0)
		var err error
		fillColor, err = colorFromBytes(object["color"])
		if err != nil {
			return err
		}
		horizontalValue, ok := intValue(object["horizontal"])
		if !ok {
			return fmt.Errorf("缺少字段 horizontal")
		}
		horizontal = horizontalValue
		verticalValue, ok := intValue(object["vertical"])
		if !ok {
			return fmt.Errorf("缺少字段 vertical")
		}
		vertical = verticalValue
		formatFlags = getInt(object, "format_flags", 0)
		if boolValue(object["auto_size"]) || formatFlags&^2 != 0 {
			warning("文字自动调整或未知方向未实现")
		}
		if boolValue(object["auto_scale"]) && getFloat(object, "scale_ratio", 1) != 1 {
			warning("文字使用保存的缩放比例，原工程重算尚未核对")
		}
	}
	if horizontal < 0 || horizontal > 2 || vertical < 0 || vertical > 2 {
		return fmt.Errorf("文字对齐方式未识别")
	}
	if !(size > 0 && size <= 1000) {
		return fmt.Errorf("字号无效")
	}
	// 展开语言表占位符（@144@ 等），使 PNG 与 HT 输出一致；缺失编号原样
	// 保留并告警。
	text = resolveTextPlaceholders(text, warning)
	if text == "" {
		return nil
	}
	autoScale := false
	scaleRatio := 1.0
	trimming := 0
	if kind == 31 {
		autoScale = boolValue(object["auto_scale"])
		scaleRatio = getFloat(object, "scale_ratio", 1)
		trimming = getInt(object, "trimming", 1)
	}
	fontUnit := getInt(object, "font_unit", 0)
	useNative := kind == 34 || (kind == 31 && fontUnit == 1)
	wrapRectangle := kind == 34 || (kind == 31 && fontUnit == 1 && !autoScale)
	return paintText(image, box, text, family, size, style, horizontal, vertical, fillColor, scale, matrix, warning, formatFlags, autoScale, scaleRatio, trimming, useNative, wrapRectangle)
}

// colorFromBytes 对应 static_render._color。
func colorFromBytes(value any) (color, error) {
	raw, ok := bytesValue(value)
	if !ok {
		return color{}, fmt.Errorf("缺少颜色数据")
	}
	result, err := geom.Color(raw)
	if err != nil {
		return color{}, err
	}
	return color{result[0], result[1], result[2], result[3]}, nil
}

var _ = maputil.AsMap
