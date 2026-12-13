package render

import (
	"bytes"
	"context"
	"encoding/binary"
	"hash/crc32"
	"image"
	imgcolor "image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"math"
	"strings"
	"testing"
)

// 本文件验证 limits.go 的资源预算与"分配前校验"策略：
//   - 超大 PNG/JPEG 只在容器头阶段被拒绝，不进入像素解码；
//   - 多帧 GIF 只解首帧（后续帧被截断也不影响首帧成功），帧数/累计像素有预算；
//   - 超大渐变/极端坐标在分配前返回明确错误，画布外内容被裁剪；
//   - canvas 超限返回明确错误且不分配像素缓冲；累计预算生效。
// 测试只构造受限数据（头/截断/GIF 块表），不做真实耗尽实验。

// pngSignature 是 PNG 文件头，用十六进制常量避免转义歧义。
var pngSignature = []byte{0x89, 'P', 'N', 'G', 0x0D, 0x0A, 0x1A, 0x0A}

func writePNGChunk(buf *bytes.Buffer, name string, data []byte) {
	var length [4]byte
	binary.BigEndian.PutUint32(length[:], uint32(len(data)))
	buf.Write(length[:])
	buf.WriteString(name)
	buf.Write(data)
	checksum := crc32.NewIEEE()
	checksum.Write([]byte(name))
	checksum.Write(data)
	var sum [4]byte
	binary.BigEndian.PutUint32(sum[:], checksum.Sum32())
	buf.Write(sum[:])
}

// buildPNGHeader 构造只有 IHDR/IEND 的 PNG：DecodeConfig 可读出尺寸，但完全
// 没有像素数据，用于证明拒绝发生在解码之前。
func buildPNGHeader(width, height uint32) []byte {
	var buf bytes.Buffer
	buf.Write(pngSignature)
	ihdr := make([]byte, 13)
	binary.BigEndian.PutUint32(ihdr[0:4], width)
	binary.BigEndian.PutUint32(ihdr[4:8], height)
	ihdr[8] = 8 // bit depth
	ihdr[9] = 6 // color type RGBA
	writePNGChunk(&buf, "IHDR", ihdr)
	writePNGChunk(&buf, "IEND", nil)
	return buf.Bytes()
}

// buildJPEGHeader 构造只含 SOF0 段头的 JPEG，DecodeConfig 可读出宽高。
func buildJPEGHeader(width, height uint16) []byte {
	data := []byte{0xFF, 0xD8} // SOI
	// JFIF APP0 段：Go 的 jpeg.DecodeConfig 只有在识别到 JFIF 时才会在 SOF
	// 之后提前返回，否则会要求扫描数据（SOS）。
	app0 := []byte{
		0xFF, 0xE0, 0x00, 0x10, // APP0，段长 16
		'J', 'F', 'I', 'F', 0x00,
		0x01, 0x01, // 版本 1.1
		0x00,       // 密度单位
		0x00, 0x01, // X 密度
		0x00, 0x01, // Y 密度
		0x00, 0x00, // 缩略图
	}
	data = append(data, app0...)
	sof := []byte{
		0xFF, 0xC0, 0x00, 0x11, // SOF0，段长 17
		0x08, // 精度
		0, 0, // 高（占位）
		0, 0, // 宽（占位）
		0x03, // 分量数
		0x01, 0x11, 0x00,
		0x02, 0x11, 0x00,
		0x03, 0x11, 0x00,
	}
	binary.BigEndian.PutUint16(sof[5:7], height)
	binary.BigEndian.PutUint16(sof[7:9], width)
	data = append(data, sof...)
	data = append(data, 0xFF, 0xD9) // EOI
	return data
}

// syntheticGIF 构造只有块头、没有有效 LZW 数据的 GIF 帧表，用于验证帧数/
// 累计像素预算在"解码前"生效（真实解码会失败，但校验先返回预算错误）。
func syntheticGIF(logicalWidth, logicalHeight int, frameWidth, frameHeight uint16, frameCount int) []byte {
	data := []byte("GIF89a")
	var pair [2]byte
	binary.LittleEndian.PutUint16(pair[:], uint16(logicalWidth))
	data = append(data, pair[:]...)
	binary.LittleEndian.PutUint16(pair[:], uint16(logicalHeight))
	data = append(data, pair[:]...)
	data = append(data, 0x00, 0x00, 0x00) // packed/bg/aspect
	for i := 0; i < frameCount; i++ {
		descriptor := []byte{0x2C, 0, 0, 0, 0, 0, 0, 0, 0, 0x00}
		binary.LittleEndian.PutUint16(descriptor[5:7], frameWidth)
		binary.LittleEndian.PutUint16(descriptor[7:9], frameHeight)
		data = append(data, descriptor...)
		data = append(data, 0x02, 0x00) // LZW 最小码长 + 空数据子块结束
	}
	data = append(data, 0x3B) // 文件结束
	return data
}

func solidPaletted(width, height int, value imgcolor.RGBA) *image.Paletted {
	palette := imgcolor.Palette{value, imgcolor.RGBA{0, 0, 0, 255}}
	frame := image.NewPaletted(image.Rect(0, 0, width, height), palette)
	for i := range frame.Pix {
		frame.Pix[i] = 0
	}
	return frame
}

func buildAnimatedGIF(t *testing.T, frames []*image.Paletted) []byte {
	t.Helper()
	var buf bytes.Buffer
	animation := &gif.GIF{Image: frames, Delay: make([]int, len(frames))}
	if err := gif.EncodeAll(&buf, animation); err != nil {
		t.Fatalf("构造测试 GIF 失败: %v", err)
	}
	return buf.Bytes()
}

func encodeTestPNG(t *testing.T, width, height int, value imgcolor.NRGBA) []byte {
	t.Helper()
	source := image.NewNRGBA(image.Rect(0, 0, width, height))
	for y := 0; y < height; y++ {
		for x := 0; x < width; x++ {
			source.SetNRGBA(x, y, value)
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, source); err != nil {
		t.Fatalf("构造测试 PNG 失败: %v", err)
	}
	return buf.Bytes()
}

func gradientFill() map[string]any {
	return map[string]any{
		"pattern": 4,
		"cx":      0.5,
		"cy":      0.5,
		"start":   []any{255, 0, 0, 255},
		"end":     []any{0, 0, 255, 255},
	}
}

func TestImageHeaderRejectsOversizedPNGBeforeDecode(t *testing.T) {
	data := buildPNGHeader(90000, 90000)
	config, err := png.DecodeConfig(bytes.NewReader(data))
	if err != nil || config.Width != 90000 || config.Height != 90000 {
		t.Fatalf("构造的 PNG 头应可被 DecodeConfig 读出: %v, %dx%d", err, config.Width, config.Height)
	}
	_, err = readImageHeader(data)
	if err == nil {
		t.Fatal("超大 PNG 尺寸头应在解码前被拒绝")
	}
	if !strings.Contains(err.Error(), "预算") {
		t.Fatalf("拒绝原因应为预算超限，实际: %v", err)
	}
	if strings.Contains(err.Error(), "解码失败") {
		t.Fatalf("尺寸校验应先于像素解码，实际错误: %v", err)
	}
	if _, _, _, err := decodeImage(data); err == nil || !strings.Contains(err.Error(), "预算") {
		t.Fatalf("decodeImage 应在解码前拒绝超大 PNG，实际: %v", err)
	}
}

func TestImageHeaderRejectsOversizedJPEGBeforeDecode(t *testing.T) {
	data := buildJPEGHeader(60000, 60000)
	config, err := jpeg.DecodeConfig(bytes.NewReader(data))
	if err != nil || config.Width != 60000 || config.Height != 60000 {
		t.Fatalf("构造的 JPEG 头应可被 DecodeConfig 读出: %v, %dx%d", err, config.Width, config.Height)
	}
	_, err = readImageHeader(data)
	if err == nil || !strings.Contains(err.Error(), "预算") {
		t.Fatalf("超大 JPEG 尺寸头应在解码前被预算拒绝，实际: %v", err)
	}
	if strings.Contains(err.Error(), "解码失败") {
		t.Fatalf("尺寸校验应先于像素解码，实际错误: %v", err)
	}
}

func TestGIFHeaderRejectsOversizedLogicalScreen(t *testing.T) {
	data := syntheticGIF(60000, 60000, 1, 1, 1)
	config, err := gif.DecodeConfig(bytes.NewReader(data))
	if err != nil || config.Width != 60000 || config.Height != 60000 {
		t.Fatalf("构造的 GIF 逻辑屏幕应可被 DecodeConfig 读出: %v, %dx%d", err, config.Width, config.Height)
	}
	if _, err := readImageHeader(data); err == nil || !strings.Contains(err.Error(), "预算") {
		t.Fatalf("超大 GIF 逻辑屏幕应在解码前被拒绝，实际: %v", err)
	}
}

func TestGIFDecodesOnlyFirstFrame(t *testing.T) {
	data := buildAnimatedGIF(t, []*image.Paletted{
		solidPaletted(8, 8, imgcolor.RGBA{255, 0, 0, 255}),
		solidPaletted(8, 8, imgcolor.RGBA{0, 255, 0, 255}),
		solidPaletted(8, 8, imgcolor.RGBA{0, 0, 255, 255}),
	})
	header, err := readImageHeader(data)
	if err != nil {
		t.Fatalf("合法多帧 GIF 头应通过校验: %v", err)
	}
	if header.frames != 3 {
		t.Fatalf("块头应统计到 3 帧，实际 %d", header.frames)
	}
	source, format, frames, err := decodeImage(data)
	if err != nil {
		t.Fatalf("解码多帧 GIF 失败: %v", err)
	}
	if format != "GIF" || frames != 3 {
		t.Fatalf("格式/帧数不符: %s %d", format, frames)
	}
	if source.width != 8 || source.height != 8 {
		t.Fatalf("首帧尺寸不符: %dx%d", source.width, source.height)
	}
	value := source.at(0, 0)
	if value[0] < 200 || value[1] > 50 || value[2] > 50 {
		t.Fatalf("应取首帧红色，实际 RGBA=%v", value)
	}

	// 找到"首帧完整、后续帧被截断"的位置：gif.Decode 成功而 gif.DecodeAll 失败。
	cut := -1
	for i := 8; i < len(data); i++ {
		if _, err := gif.Decode(bytes.NewReader(data[:i])); err != nil {
			continue
		}
		if _, errAll := gif.DecodeAll(bytes.NewReader(data[:i])); errAll != nil {
			cut = i
			break
		}
	}
	if cut < 0 {
		t.Fatal("未构造出只截断后续帧的 GIF")
	}
	if _, _, _, err := decodeImage(data[:cut]); err != nil {
		t.Fatalf("GIF 应只解首帧，后续帧截断不应影响解码: %v", err)
	}
}

func TestPaintImageGIFUsesFirstFrameWithoutDecodingAll(t *testing.T) {
	data := buildAnimatedGIF(t, []*image.Paletted{
		solidPaletted(4, 4, imgcolor.RGBA{255, 0, 0, 255}),
		solidPaletted(4, 4, imgcolor.RGBA{0, 255, 0, 255}),
	})
	canvas := newCanvas(4, 4, color{0, 0, 0, 255})
	object := map[string]any{"image_data": data}
	var warnings []string
	warning := func(message string) { warnings = append(warnings, message) }
	if err := paintImage(canvas, object, []float64{0, 0, 0, 0, 4, 4}, identity, 1, warning); err != nil {
		t.Fatalf("绘制多帧 GIF 失败: %v", err)
	}
	if canvas.pixels[0] < 200 || canvas.pixels[1] > 50 || canvas.pixels[2] > 50 {
		t.Fatalf("应绘制首帧红色，实际 RGB=%d,%d,%d", canvas.pixels[0], canvas.pixels[1], canvas.pixels[2])
	}
	found := false
	for _, message := range warnings {
		if strings.Contains(message, "动画图片仅显示第一帧") {
			found = true
		}
	}
	if !found {
		t.Fatalf("应保留动画首帧告警，实际告警: %v", warnings)
	}
}

func TestGIFFrameCountBudgetRejected(t *testing.T) {
	data := syntheticGIF(1, 1, 1, 1, maxGIFFrames+2)
	if _, err := readImageHeader(data); err == nil || !strings.Contains(err.Error(), "GIF 帧数或累计像素超过预算") {
		t.Fatalf("超过帧数预算的 GIF 应明确拒绝，实际: %v", err)
	}
}

func TestGIFDeclaredPixelBudgetRejected(t *testing.T) {
	data := syntheticGIF(1, 1, 60000, 60000, 100)
	if _, err := readImageHeader(data); err == nil || !strings.Contains(err.Error(), "GIF 帧数或累计像素超过预算") {
		t.Fatalf("超过累计像素预算的 GIF 应明确拒绝，实际: %v", err)
	}
}

func TestDecodeImagePNGStillWorks(t *testing.T) {
	data := encodeTestPNG(t, 4, 4, imgcolor.NRGBA{255, 0, 0, 255})
	source, format, frames, err := decodeImage(data)
	if err != nil {
		t.Fatalf("解码小 PNG 失败: %v", err)
	}
	if format != "PNG" || frames != 1 || source.width != 4 || source.height != 4 {
		t.Fatalf("PNG 解码结果不符: %s %d %dx%d", format, frames, source.width, source.height)
	}
	value := source.at(0, 0)
	if value[0] != 255 || value[1] != 0 || value[2] != 0 || value[3] != 255 {
		t.Fatalf("PNG 像素不符: %v", value)
	}
}

func TestPaintImageRejectsTargetRegionBeforeDecode(t *testing.T) {
	canvas := newCanvas(8, 8, color{0, 0, 0, 255})
	object := map[string]any{"image_data": []byte("这不是有效的图片数据")}
	warning := func(string) {}
	err := paintImage(canvas, object, []float64{0, 0, 0, 0, 5000, 5000}, identity, 1, warning)
	if err == nil || !strings.Contains(err.Error(), "图片目标尺寸超过预算") {
		t.Fatalf("超大目标区域应在解码前拒绝，实际: %v", err)
	}
	err = paintImage(canvas, object, []float64{0, 0, 0, 0, 17000, 1}, identity, 1, warning)
	if err == nil || !strings.Contains(err.Error(), "图片目标尺寸超过预算") {
		t.Fatalf("超长目标区域应在解码前拒绝，实际: %v", err)
	}
}

func TestPaintImageCumulativePixelBudget(t *testing.T) {
	data := encodeTestPNG(t, 2, 2, imgcolor.NRGBA{0, 255, 0, 255})
	target := &canvas{}
	target.imagePixels = maxRenderImagePixels - 1
	object := map[string]any{"image_data": data}
	err := paintImage(target, object, []float64{0, 0, 0, 0, 2, 2}, identity, 1, func(string) {})
	if err == nil || !strings.Contains(err.Error(), "累计像素超过预算") {
		t.Fatalf("单画面图片累计预算应生效，实际: %v", err)
	}
}

func TestResizeLanczosIntermediateBudget(t *testing.T) {
	source := newLayer(1, 10000)
	if source.width != 1 || source.height != 10000 {
		t.Fatalf("测试图层构造失败: %dx%d", source.width, source.height)
	}
	// 目标 8000×2500 = 20M（合法），但横向中间图层 8000×10000 = 80M 超预算。
	if _, err := resizeLanczos(context.Background(), source, 8000, 2500); err == nil || !strings.Contains(err.Error(), "超过预算") {
		t.Fatalf("超预算的缩放中间图层应返回错误，实际: %v", err)
	}
}

func TestResampleSupportClamped(t *testing.T) {
	cases := []struct {
		ratio float64
		want  float64
	}{
		{0.5, 3},
		{1, 3},
		{2, 6},
		{400, maxResampleSupport},
	}
	for _, item := range cases {
		if got := resampleSupport(item.ratio); got != item.want {
			t.Fatalf("resampleSupport(%v)=%v，期望 %v", item.ratio, got, item.want)
		}
	}
}

func TestPathGradientRejectsOversizedBounds(t *testing.T) {
	fill := gradientFill()
	cases := []struct {
		name   string
		points [][2]float64
		expect string
	}{
		{
			name:   "超单边",
			points: [][2]float64{{0, 0}, {200000, 0}, {200000, 200000}, {0, 200000}},
			expect: "超过预算",
		},
		{
			name:   "超像素",
			points: [][2]float64{{0, 0}, {16000, 0}, {16000, 1301}, {0, 1301}},
			expect: "超过预算",
		},
		{
			name:   "坐标非有限",
			points: [][2]float64{{0, 0}, {math.NaN(), 0}, {4, 4}, {0, 4}},
			expect: "坐标无效",
		},
		{
			name:   "坐标极大",
			points: [][2]float64{{0, 0}, {1e9, 0}, {1e9, 1e9}, {0, 1e9}},
			expect: "坐标超出预算",
		},
		{
			name:   "点数不足",
			points: [][2]float64{{0, 0}, {4, 4}},
			expect: "边界无效",
		},
		{
			name:   "边界为空",
			points: [][2]float64{{0, 0}, {4, 0}, {8, 0}},
			expect: "边界无效",
		},
	}
	for _, item := range cases {
		t.Run(item.name, func(t *testing.T) {
			layer, left, top, err := pathGradient(context.Background(), item.points, fill, 1, false)
			if err == nil {
				t.Fatalf("应返回明确错误，实际分配了 %v×%v 图层（left=%v top=%v）", layer.width, layer.height, left, top)
			}
			if !strings.Contains(err.Error(), item.expect) {
				t.Fatalf("错误信息应包含 %q，实际: %v", item.expect, err)
			}
		})
	}
}

func TestPathGradientOffCanvasClipped(t *testing.T) {
	fill := gradientFill()
	offCanvas := [][2]float64{
		{100000, 100000}, {100004, 100000}, {100004, 100004}, {100000, 100004},
	}
	layer, left, top, err := pathGradient(context.Background(), offCanvas, fill, 1, false)
	if err != nil {
		t.Fatalf("画布外的小尺寸渐变本身合法，应成功分配: %v", err)
	}
	if layer.width != 4 || layer.height != 4 {
		t.Fatalf("画布外渐变图层尺寸不符: %dx%d", layer.width, layer.height)
	}
	canvas := newCanvas(8, 8, color{10, 20, 30, 255})
	before := append([]byte(nil), canvas.pixels...)
	pasteAffine(canvas, layer, left, top, identity, 1)
	if !bytes.Equal(before, canvas.pixels) {
		t.Fatal("画布外的渐变应被裁剪，不能改变画布像素")
	}
}

func TestPathGradientInsideCanvasDraws(t *testing.T) {
	fill := gradientFill()
	points := [][2]float64{{0, 0}, {4, 0}, {4, 4}, {0, 4}}
	layer, left, top, err := pathGradient(context.Background(), points, fill, 1, false)
	if err != nil {
		t.Fatalf("合法渐变应成功: %v", err)
	}
	canvas := newCanvas(8, 8, color{10, 20, 30, 255})
	pasteAffine(canvas, layer, left, top, identity, 1)
	changed := false
	for i := 0; i < 4*4; i++ {
		offset := (i*8 + i/4) * 3
		if canvas.pixels[offset] != 10 || canvas.pixels[offset+1] != 20 || canvas.pixels[offset+2] != 30 {
			changed = true
			break
		}
	}
	if !changed {
		t.Fatal("画布内渐变应绘制像素")
	}
}

func TestPasteAffineExtremeCoordinatesClipped(t *testing.T) {
	source := newLayer(2, 2)
	for y := 0; y < 2; y++ {
		for x := 0; x < 2; x++ {
			source.set(x, y, color{255, 0, 0, 255})
		}
	}
	cases := []struct {
		name   string
		left   float64
		matrix [6]float64
	}{
		{"极大平移", 1e9, identity},
		{"极大有限平移", 1e300, identity},
		{"非有限矩阵", 0, [6]float64{math.NaN(), 0, 0, 1, 0, 0}},
		{"无穷矩阵", 0, [6]float64{math.Inf(1), 0, 0, 1, 0, 0}},
		{"零行列式", 0, [6]float64{0, 0, 0, 0, 0, 0}},
	}
	for _, item := range cases {
		t.Run(item.name, func(t *testing.T) {
			canvas := newCanvas(8, 8, color{10, 20, 30, 255})
			before := append([]byte(nil), canvas.pixels...)
			pasteAffine(canvas, source, item.left, 0, item.matrix, 1)
			if !bytes.Equal(before, canvas.pixels) {
				t.Fatal("越界/非法变换不应改变画布")
			}
		})
	}
}

func TestPasteAffineCumulativeLayerBudget(t *testing.T) {
	source := newLayer(2, 2)
	canvas := newCanvas(4, 4, color{0, 0, 0, 255})
	canvas.layerPixels = maxRenderLayerPixels
	before := append([]byte(nil), canvas.pixels...)
	pasteAffine(canvas, source, 0, 0, identity, 1)
	if !bytes.Equal(before, canvas.pixels) {
		t.Fatal("超过中间图层累计预算后不应再合成新图层")
	}
}

func TestCanvasBudgetRejected(t *testing.T) {
	if _, err := newCanvasChecked(1<<20, 8, color{0, 0, 0, 255}); err == nil || !strings.Contains(err.Error(), "画布尺寸超过预算") {
		t.Fatalf("超大画布应在分配前返回明确错误，实际: %v", err)
	}
	empty := newCanvas(1<<20, 8, color{0, 0, 0, 255})
	if empty.width != 0 || len(empty.pixels) != 0 {
		t.Fatalf("超预算画布不应分配像素缓冲: %dx%d, %d", empty.width, empty.height, len(empty.pixels))
	}
	if err := checkCanvasSize(4096, 4096); err != nil {
		t.Fatalf("预算内画布尺寸校验不应报错: %v", err)
	}
}

func TestRenderEntryRejectsOversizedCanvas(t *testing.T) {
	graph := map[string]any{
		"width":  5000,
		"height": 10,
		"background": map[string]any{
			"start_color": []any{0, 0, 0, 255},
			"filled":      1,
			"brush_type":  0,
		},
		"objects":  []any{},
		"parsed":   0,
		"expected": 0,
	}
	if _, _, err := RenderWithOptions(graph, Options{Scale: 1, Preview: true}); err == nil {
		t.Fatal("超出画布预算的渲染入口应返回错误")
	}
	graph["width"] = 4000
	graph["height"] = 4000
	if _, _, err := RenderWithOptions(graph, Options{Scale: 4, Preview: true}); err == nil {
		t.Fatal("超出画布像素预算的渲染入口应返回错误")
	}
}

func TestNewLayerBudgetClamp(t *testing.T) {
	ok := newLayer(100, 100)
	if ok.width != 100 || ok.height != 100 || len(ok.pixels) != 100*100*4 {
		t.Fatalf("预算内图层分配不符: %dx%d %d", ok.width, ok.height, len(ok.pixels))
	}
	oversized := newLayer(5000, 5000) // 25M 像素 > 20M 预算
	if oversized.width != 0 || len(oversized.pixels) != 0 {
		t.Fatalf("超预算图层应退化为空图层: %dx%d %d", oversized.width, oversized.height, len(oversized.pixels))
	}
	longSide := newLayer(16001, 1)
	if longSide.width != 0 || len(longSide.pixels) != 0 {
		t.Fatalf("超单边图层应退化为空图层: %dx%d", longSide.width, longSide.height)
	}
	if _, err := newLayerChecked(5000, 5000); err == nil || !strings.Contains(err.Error(), "中间图层尺寸超过预算") {
		t.Fatalf("newLayerChecked 应返回明确错误，实际: %v", err)
	}
}

func TestCanvasCumulativeBudgets(t *testing.T) {
	budget := &canvas{}
	if err := budget.chargeImagePixels(maxRenderImagePixels); err != nil {
		t.Fatalf("首次计入图片预算不应失败: %v", err)
	}
	if err := budget.chargeImagePixels(1); err == nil {
		t.Fatal("超过单画面图片累计预算应报错")
	}
	another := &canvas{}
	if !another.chargeLayerPixels(maxRenderLayerPixels) {
		t.Fatal("首次计入中间图层预算不应失败")
	}
	if another.chargeLayerPixels(1) {
		t.Fatal("超过中间图层累计预算应返回 false")
	}
}
