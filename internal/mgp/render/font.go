package render

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"math"
	"os"
	"sync"
)

// fontFile 是解析后的 TrueType/TrueType Collection 字体，参考实现用 PIL 的
// ImageFont 与 PyMuPDF 的 Font 读取同一批 Windows 字体。
type fontFile struct {
	data        []byte
	tables      map[string][]byte
	unitsPerEm  int
	ascender    int
	descender   int
	numGlyphs   int
	numHMetrics int
	indexToLoc  int
	loca        []uint32
	glyf        []byte
	hmtx        []byte
	cmapData    []byte
	cmapFormat  int
	kernData    []byte

	// Font objects are shared by cached system fonts and the embedded fallback.
	// Contours are immutable after publication, while the map itself is shared.
	glyphMu    sync.RWMutex
	glyphCache map[int][][][2]float64

	// embedded 表示字体来自随包内嵌数据；digest 缓存字体内容 SHA-256（按需计算）。
	embedded   bool
	digestOnce sync.Once
	digest     string
}

var (
	fontCacheMu sync.Mutex
	fontCache   = map[string]*fontFile{}
)

// loadFont 读取并缓存字体文件，对应 Python _fonts 里的 ImageFont.truetype。
func loadFont(path string) (*fontFile, error) {
	fontCacheMu.Lock()
	defer fontCacheMu.Unlock()
	if font, ok := fontCache[path]; ok {
		if font == nil {
			return nil, fmt.Errorf("字体不可用：%s", path)
		}
		return font, nil
	}
	font, err := parseFontFile(path)
	if err != nil {
		fontCache[path] = nil
		return nil, err
	}
	fontCache[path] = font
	return font, nil
}

// digestHex 返回字体文件内容的 SHA-256；首次调用时计算，用于预检报告定位实际字体。
func (f *fontFile) digestHex() string {
	f.digestOnce.Do(func() {
		if f.digest == "" {
			sum := sha256.Sum256(f.data)
			f.digest = hex.EncodeToString(sum[:])
		}
	})
	return f.digest
}

// parseFontFile 读取字体文件并解析；实际的字节解析在 parseFontBytes，
// 以便 go:embed 的内嵌字体复用同一套 TTC/TTF 解析逻辑。
func parseFontFile(path string) (*fontFile, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return parseFontBytes(data, path)
}

// parseFontBytes 从内存字节解析 TrueType 字体或 TrueType Collection；name 只用于错误信息。
func parseFontBytes(data []byte, name string) (*fontFile, error) {
	if len(data) < 12 {
		return nil, fmt.Errorf("字体文件不完整：%s", name)
	}
	offset := 0
	if string(data[0:4]) == "ttcf" {
		numFonts := int(binary.BigEndian.Uint32(data[8:12]))
		if numFonts < 1 || len(data) < 16 {
			return nil, fmt.Errorf("字体集合为空：%s", name)
		}
		offset = int(binary.BigEndian.Uint32(data[12:16]))
		if offset < 0 || offset+12 > len(data) {
			return nil, fmt.Errorf("字体集合偏移无效：%s", name)
		}
	}
	numTables := int(binary.BigEndian.Uint16(data[offset+4 : offset+6]))
	tables := map[string][]byte{}
	pos := offset + 12
	for i := 0; i < numTables; i++ {
		if pos+16 > len(data) {
			return nil, fmt.Errorf("字体表目录不完整：%s", name)
		}
		tag := string(data[pos : pos+4])
		tableOffset := int(binary.BigEndian.Uint32(data[pos+8 : pos+12]))
		tableLength := int(binary.BigEndian.Uint32(data[pos+12 : pos+16]))
		if tableOffset >= 0 && tableLength >= 0 && tableOffset+tableLength <= len(data) {
			tables[tag] = data[tableOffset : tableOffset+tableLength]
		}
		pos += 16
	}
	font := &fontFile{data: data, tables: tables, glyphCache: map[int][][][2]float64{}}
	head, ok := tables["head"]
	if !ok || len(head) < 54 {
		return nil, fmt.Errorf("字体缺少 head 表：%s", name)
	}
	font.unitsPerEm = int(binary.BigEndian.Uint16(head[18:20]))
	if font.unitsPerEm == 0 {
		return nil, fmt.Errorf("字体 unitsPerEm 无效：%s", name)
	}
	font.indexToLoc = int(binary.BigEndian.Uint16(head[50:52]))
	hhea, ok := tables["hhea"]
	if !ok || len(hhea) < 36 {
		return nil, fmt.Errorf("字体缺少 hhea 表：%s", name)
	}
	font.ascender = int(int16(binary.BigEndian.Uint16(hhea[4:6])))
	font.descender = int(int16(binary.BigEndian.Uint16(hhea[6:8])))
	font.numHMetrics = int(binary.BigEndian.Uint16(hhea[34:36]))
	maxp, ok := tables["maxp"]
	if !ok || len(maxp) < 6 {
		return nil, fmt.Errorf("字体缺少 maxp 表：%s", name)
	}
	font.numGlyphs = int(binary.BigEndian.Uint16(maxp[4:6]))
	font.glyf = tables["glyf"]
	font.hmtx = tables["hmtx"]
	loca := tables["loca"]
	if loca == nil {
		return nil, fmt.Errorf("字体缺少 loca 表：%s", name)
	}
	font.loca = make([]uint32, font.numGlyphs+1)
	for i := 0; i <= font.numGlyphs; i++ {
		if font.indexToLoc == 0 {
			if i*2+2 > len(loca) {
				break
			}
			font.loca[i] = uint32(binary.BigEndian.Uint16(loca[i*2:i*2+2])) * 2
		} else {
			if i*4+4 > len(loca) {
				break
			}
			font.loca[i] = binary.BigEndian.Uint32(loca[i*4 : i*4+4])
		}
	}
	if err := font.parseCmap(tables["cmap"]); err != nil {
		return nil, err
	}
	font.kernData = tables["kern"]
	return font, nil
}

// parseCmap 选择 Unicode cmap 子表，对应 PyMuPDF has_glyph 的字形覆盖查询。
func (f *fontFile) parseCmap(cmap []byte) error {
	if len(cmap) < 4 {
		return fmt.Errorf("字体缺少 cmap 表")
	}
	numTables := int(binary.BigEndian.Uint16(cmap[2:4]))
	bestOffset := -1
	bestFormat := 0
	bestRank := -1
	for i := 0; i < numTables; i++ {
		pos := 4 + i*8
		if pos+8 > len(cmap) {
			break
		}
		platform := int(binary.BigEndian.Uint16(cmap[pos : pos+2]))
		encoding := int(binary.BigEndian.Uint16(cmap[pos+2 : pos+4]))
		offset := int(binary.BigEndian.Uint32(cmap[pos+4 : pos+8]))
		if offset < 0 || offset+2 > len(cmap) {
			continue
		}
		format := int(binary.BigEndian.Uint16(cmap[offset : offset+2]))
		rank := -1
		if format == 12 && ((platform == 3 && encoding == 10) || platform == 0) {
			rank = 3
		} else if format == 4 && platform == 3 && encoding == 1 {
			rank = 2
		} else if format == 4 && platform == 0 {
			rank = 1
		}
		if rank > bestRank {
			bestRank = rank
			bestOffset = offset
			bestFormat = format
		}
	}
	if bestOffset < 0 {
		return fmt.Errorf("字体缺少 Unicode cmap 子表")
	}
	f.cmapData = cmap[bestOffset:]
	f.cmapFormat = bestFormat
	return nil
}

// glyphIndex 返回字符对应的字形索引，0 表示缺字。
func (f *fontFile) glyphIndex(char rune) int {
	code := uint32(char)
	switch f.cmapFormat {
	case 4:
		return f.cmapFormat4Lookup(code)
	case 12:
		return f.cmapFormat12Lookup(code)
	}
	return 0
}

func (f *fontFile) cmapFormat4Lookup(code uint32) int {
	data := f.cmapData
	if len(data) < 14 {
		return 0
	}
	segCount := int(binary.BigEndian.Uint16(data[6:8])) / 2
	if segCount <= 0 {
		return 0
	}
	endCodes := 14
	startCodes := 16 + segCount*2
	idDeltas := 16 + segCount*4
	idRangeOffsets := 16 + segCount*6
	for i := 0; i < segCount; i++ {
		endPos := endCodes + i*2
		if endPos+2 > len(data) {
			return 0
		}
		end := uint32(binary.BigEndian.Uint16(data[endPos : endPos+2]))
		if code > end {
			continue
		}
		if startCodes+i*2+2 > len(data) {
			return 0
		}
		start := uint32(binary.BigEndian.Uint16(data[startCodes+i*2 : startCodes+i*2+2]))
		if code < start {
			return 0
		}
		delta := int16(binary.BigEndian.Uint16(data[idDeltas+i*2 : idDeltas+i*2+2]))
		rangeOffset := int(binary.BigEndian.Uint16(data[idRangeOffsets+i*2 : idRangeOffsets+i*2+2]))
		if rangeOffset == 0 {
			return int(uint16(int16(code) + delta))
		}
		index := idRangeOffsets + i*2 + rangeOffset + int(code-start)*2
		if index+2 > len(data) {
			return 0
		}
		glyph := int(binary.BigEndian.Uint16(data[index : index+2]))
		if glyph == 0 {
			return 0
		}
		return int(uint16(int16(glyph) + delta))
	}
	return 0
}

func (f *fontFile) cmapFormat12Lookup(code uint32) int {
	data := f.cmapData
	if len(data) < 16 {
		return 0
	}
	groups := int(binary.BigEndian.Uint32(data[12:16]))
	low, high := 0, groups-1
	for low <= high {
		mid := (low + high) / 2
		pos := 16 + mid*12
		if pos+12 > len(data) {
			return 0
		}
		start := binary.BigEndian.Uint32(data[pos : pos+4])
		end := binary.BigEndian.Uint32(data[pos+4 : pos+8])
		if code < start {
			high = mid - 1
			continue
		}
		if code > end {
			low = mid + 1
			continue
		}
		startGlyph := binary.BigEndian.Uint32(data[pos+8 : pos+12])
		return int(startGlyph + (code - start))
	}
	return 0
}

// hasGlyph 对应 fitz.Font.has_glyph。
func (f *fontFile) hasGlyph(char rune) bool {
	return f.glyphIndex(char) != 0
}

// advance 返回字形在设计单位下的步进宽度。
func (f *fontFile) advance(glyph int) int {
	if f.hmtx == nil || f.numHMetrics <= 0 {
		return f.unitsPerEm
	}
	index := glyph
	if index >= f.numHMetrics {
		index = f.numHMetrics - 1
	}
	if index < 0 {
		index = 0
	}
	pos := index * 4
	if pos+2 > len(f.hmtx) {
		return f.unitsPerEm
	}
	return int(binary.BigEndian.Uint16(f.hmtx[pos : pos+2]))
}

// advancePixels 返回 26.6 定点步进，对应 FreeType 的 FT_MulFix 取整。
func (f *fontFile) advancePixels(glyph int, size float64) int {
	value := float64(f.advance(glyph)) * size / float64(f.unitsPerEm) * 64
	return int(math.Round(value))
}

// metrics 返回 (ascent, descent)，对应 PIL 的 font.getmetrics()。
func (f *fontFile) metrics(size float64) (int, int) {
	ascent := int(math.Ceil(float64(f.ascender) * size / float64(f.unitsPerEm)))
	descent := int(math.Ceil(float64(-f.descender) * size / float64(f.unitsPerEm)))
	if ascent < 0 {
		ascent = 0
	}
	if descent < 0 {
		descent = 0
	}
	return ascent, descent
}

// glyphContours 返回字形的轮廓（设计单位，y 向上），曲线已离散为折线。
func (f *fontFile) glyphContours(glyph int) ([][][2]float64, error) {
	f.glyphMu.RLock()
	cached, ok := f.glyphCache[glyph]
	f.glyphMu.RUnlock()
	if ok {
		return cached, nil
	}
	contours, err := f.parseGlyph(glyph, 0)
	if err != nil {
		return nil, err
	}
	f.glyphMu.Lock()
	if cached, ok := f.glyphCache[glyph]; ok {
		contours = cached
	} else {
		f.glyphCache[glyph] = contours
	}
	f.glyphMu.Unlock()
	return contours, nil
}

// glyphOutlinePoint 是 TrueType 轮廓点，onCurve 区分直线端点与二次曲线控制点。
type glyphOutlinePoint struct {
	x, y    float64
	onCurve bool
}

func (f *fontFile) parseGlyph(glyph int, depth int) ([][][2]float64, error) {
	if depth > 8 {
		return nil, fmt.Errorf("字体复合字形层级过深")
	}
	if glyph < 0 || glyph >= f.numGlyphs || f.glyf == nil {
		return nil, nil
	}
	start := int(f.loca[glyph])
	end := int(f.loca[glyph+1])
	if start < 0 || end < start || end > len(f.glyf) {
		return nil, nil
	}
	data := f.glyf[start:end]
	if len(data) < 10 {
		return nil, nil
	}
	numberOfContours := int(int16(binary.BigEndian.Uint16(data[0:2])))
	if numberOfContours >= 0 {
		return f.parseSimpleGlyph(data, numberOfContours)
	}
	return f.parseCompositeGlyph(data, depth)
}

func (f *fontFile) parseSimpleGlyph(data []byte, numberOfContours int) ([][][2]float64, error) {
	pos := 10
	endPoints := make([]int, numberOfContours)
	for i := 0; i < numberOfContours; i++ {
		if pos+2 > len(data) {
			return nil, fmt.Errorf("字形轮廓数据不完整")
		}
		endPoints[i] = int(binary.BigEndian.Uint16(data[pos : pos+2]))
		pos += 2
	}
	numPoints := 0
	if numberOfContours > 0 {
		numPoints = endPoints[numberOfContours-1] + 1
	}
	if pos+2 > len(data) {
		return nil, fmt.Errorf("字形轮廓数据不完整")
	}
	instructionLength := int(binary.BigEndian.Uint16(data[pos : pos+2]))
	pos += 2 + instructionLength
	if pos > len(data) {
		return nil, fmt.Errorf("字形轮廓数据不完整")
	}
	flags := make([]byte, numPoints)
	for i := 0; i < numPoints; {
		if pos >= len(data) {
			return nil, fmt.Errorf("字形轮廓标志不完整")
		}
		flag := data[pos]
		pos++
		flags[i] = flag
		i++
		if flag&0x08 != 0 {
			if pos >= len(data) {
				return nil, fmt.Errorf("字形轮廓标志不完整")
			}
			repeat := int(data[pos])
			pos++
			for j := 0; j < repeat && i < numPoints; j++ {
				flags[i] = flag
				i++
			}
		}
	}
	xs := make([]int, numPoints)
	value := 0
	for i := 0; i < numPoints; i++ {
		flag := flags[i]
		if flag&0x02 != 0 {
			if pos >= len(data) {
				return nil, fmt.Errorf("字形轮廓坐标不完整")
			}
			delta := int(data[pos])
			pos++
			if flag&0x10 == 0 {
				delta = -delta
			}
			value += delta
		} else if flag&0x10 == 0 {
			if pos+2 > len(data) {
				return nil, fmt.Errorf("字形轮廓坐标不完整")
			}
			value += int(int16(binary.BigEndian.Uint16(data[pos : pos+2])))
			pos += 2
		}
		xs[i] = value
	}
	ys := make([]int, numPoints)
	value = 0
	for i := 0; i < numPoints; i++ {
		flag := flags[i]
		if flag&0x04 != 0 {
			if pos >= len(data) {
				return nil, fmt.Errorf("字形轮廓坐标不完整")
			}
			delta := int(data[pos])
			pos++
			if flag&0x20 == 0 {
				delta = -delta
			}
			value += delta
		} else if flag&0x20 == 0 {
			if pos+2 > len(data) {
				return nil, fmt.Errorf("字形轮廓坐标不完整")
			}
			value += int(int16(binary.BigEndian.Uint16(data[pos : pos+2])))
			pos += 2
		}
		ys[i] = value
	}
	points := make([]glyphOutlinePoint, numPoints)
	for i := 0; i < numPoints; i++ {
		points[i] = glyphOutlinePoint{
			x:       float64(xs[i]),
			y:       float64(ys[i]),
			onCurve: flags[i]&0x01 != 0,
		}
	}
	out := make([][][2]float64, 0, numberOfContours)
	startIndex := 0
	for _, endIndex := range endPoints {
		if endIndex < startIndex || endIndex >= numPoints {
			startIndex = endIndex + 1
			continue
		}
		contour := flattenContour(points[startIndex : endIndex+1])
		if len(contour) >= 2 {
			out = append(out, contour)
		}
		startIndex = endIndex + 1
	}
	return out, nil
}

// flattenContour 把 TrueType 二次曲线轮廓离散成折线。
func flattenContour(points []glyphOutlinePoint) [][2]float64 {
	if len(points) == 0 {
		return nil
	}
	var start glyphOutlinePoint
	var body []glyphOutlinePoint
	if points[0].onCurve {
		start = points[0]
		body = points[1:]
	} else if points[len(points)-1].onCurve {
		start = points[len(points)-1]
		body = points[:len(points)-1]
	} else {
		start = glyphOutlinePoint{
			x:       (points[0].x + points[len(points)-1].x) / 2,
			y:       (points[0].y + points[len(points)-1].y) / 2,
			onCurve: true,
		}
		body = points
	}
	out := make([][2]float64, 0, len(points)*3)
	current := start
	out = append(out, [2]float64{start.x, start.y})
	i := 0
	for i < len(body) {
		point := body[i]
		if point.onCurve {
			out = append(out, [2]float64{point.x, point.y})
			current = point
			i++
			continue
		}
		var end glyphOutlinePoint
		if i+1 < len(body) && body[i+1].onCurve {
			end = body[i+1]
			i += 2
		} else {
			next := body[(i+1)%len(body)]
			end = glyphOutlinePoint{
				x:       (point.x + next.x) / 2,
				y:       (point.y + next.y) / 2,
				onCurve: true,
			}
			i++
		}
		for step := 1; step <= 8; step++ {
			t := float64(step) / 8
			oneMinusT := 1 - t
			x := oneMinusT*oneMinusT*current.x + 2*oneMinusT*t*point.x + t*t*end.x
			y := oneMinusT*oneMinusT*current.y + 2*oneMinusT*t*point.y + t*t*end.y
			out = append(out, [2]float64{x, y})
		}
		current = end
	}
	return out
}

type glyphComponent struct {
	glyph      int
	dx, dy     float64
	a, b, c, d float64
}

func (f *fontFile) parseCompositeGlyph(data []byte, depth int) ([][][2]float64, error) {
	const (
		argWords       = 0x0001
		argsAreXY      = 0x0002
		haveScale      = 0x0008
		moreComponents = 0x0020
		haveXYScale    = 0x0040
		haveTwoByTwo   = 0x0080
	)
	pos := 10
	var components []glyphComponent
	for {
		if pos+4 > len(data) {
			break
		}
		flags := int(binary.BigEndian.Uint16(data[pos : pos+2]))
		glyph := int(binary.BigEndian.Uint16(data[pos+2 : pos+4]))
		pos += 4
		var arg1, arg2 int
		if flags&argWords != 0 {
			if pos+4 > len(data) {
				return nil, fmt.Errorf("复合字形参数不完整")
			}
			arg1 = int(int16(binary.BigEndian.Uint16(data[pos : pos+2])))
			arg2 = int(int16(binary.BigEndian.Uint16(data[pos+2 : pos+4])))
			pos += 4
		} else {
			if pos+2 > len(data) {
				return nil, fmt.Errorf("复合字形参数不完整")
			}
			arg1 = int(int8(data[pos]))
			arg2 = int(int8(data[pos+1]))
			pos += 2
		}
		dx, dy := 0.0, 0.0
		if flags&argsAreXY != 0 {
			dx, dy = float64(arg1), float64(arg2)
		}
		a, b, c, d := 1.0, 0.0, 0.0, 1.0
		if flags&haveScale != 0 {
			if pos+2 > len(data) {
				return nil, fmt.Errorf("复合字形缩放不完整")
			}
			scale := float64(int16(binary.BigEndian.Uint16(data[pos:pos+2]))) / 16384
			pos += 2
			a, d = scale, scale
		} else if flags&haveXYScale != 0 {
			if pos+4 > len(data) {
				return nil, fmt.Errorf("复合字形缩放不完整")
			}
			a = float64(int16(binary.BigEndian.Uint16(data[pos:pos+2]))) / 16384
			d = float64(int16(binary.BigEndian.Uint16(data[pos+2:pos+4]))) / 16384
			pos += 4
		} else if flags&haveTwoByTwo != 0 {
			if pos+8 > len(data) {
				return nil, fmt.Errorf("复合字形缩放不完整")
			}
			a = float64(int16(binary.BigEndian.Uint16(data[pos:pos+2]))) / 16384
			b = float64(int16(binary.BigEndian.Uint16(data[pos+2:pos+4]))) / 16384
			c = float64(int16(binary.BigEndian.Uint16(data[pos+4:pos+6]))) / 16384
			d = float64(int16(binary.BigEndian.Uint16(data[pos+6:pos+8]))) / 16384
			pos += 8
		}
		components = append(components, glyphComponent{glyph: glyph, dx: dx, dy: dy, a: a, b: b, c: c, d: d})
		if flags&moreComponents == 0 {
			break
		}
	}
	out := make([][][2]float64, 0)
	for _, component := range components {
		if component.glyph == 0 {
			continue
		}
		contours, err := f.parseGlyph(component.glyph, depth+1)
		if err != nil {
			return nil, err
		}
		for _, contour := range contours {
			transformed := make([][2]float64, len(contour))
			for i, point := range contour {
				transformed[i] = [2]float64{
					component.a*point[0] + component.c*point[1] + component.dx,
					component.b*point[0] + component.d*point[1] + component.dy,
				}
			}
			out = append(out, transformed)
		}
	}
	return out, nil
}

func fileExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}

func removeSpaces(value string) string {
	out := make([]rune, 0, len(value))
	for _, char := range value {
		if char != ' ' && char != '\t' {
			out = append(out, char)
		}
	}
	return string(out)
}

func stringsLower(value string) string {
	out := make([]rune, 0, len(value))
	for _, char := range value {
		if char >= 'A' && char <= 'Z' {
			char += 'a' - 'A'
		}
		out = append(out, char)
	}
	return string(out)
}
