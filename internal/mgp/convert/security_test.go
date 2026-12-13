package convert

import (
	"bytes"
	"encoding/binary"
	"hash/crc32"
	"image"
	imgcolor "image/color"
	"image/png"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/image/bmp"
)

// 本文件回归"评审复核缺陷"：
//   - 内嵌图片先读容器头校验预算再解码（PNG/JPEG/BMP 超大尺寸头不进入解码，
//     不会 OOM）；BMP 通过 x/image/bmp 支持；
//   - EMF/WMF 是显式不支持的已知缺口（显式错误，不静默丢弃）；
//   - kind 23-27/31/32/34 在畸形 4 坐标几何上返回对象级错误而不是 panic。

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

func buildPNGHeader(width, height uint32) []byte {
	var buf bytes.Buffer
	buf.Write(pngSignature)
	ihdr := make([]byte, 13)
	binary.BigEndian.PutUint32(ihdr[0:4], width)
	binary.BigEndian.PutUint32(ihdr[4:8], height)
	ihdr[8] = 8
	ihdr[9] = 6
	writePNGChunk(&buf, "IHDR", ihdr)
	writePNGChunk(&buf, "IEND", nil)
	return buf.Bytes()
}

func buildJPEGHeader(width, height uint16) []byte {
	data := []byte{0xFF, 0xD8}
	app0 := []byte{
		0xFF, 0xE0, 0x00, 0x10,
		'J', 'F', 'I', 'F', 0x00,
		0x01, 0x01,
		0x00,
		0x00, 0x01,
		0x00, 0x01,
		0x00, 0x00,
	}
	data = append(data, app0...)
	sof := []byte{
		0xFF, 0xC0, 0x00, 0x11,
		0x08,
		0, 0,
		0, 0,
		0x03,
		0x01, 0x11, 0x00,
		0x02, 0x11, 0x00,
		0x03, 0x11, 0x00,
	}
	binary.BigEndian.PutUint16(sof[5:7], height)
	binary.BigEndian.PutUint16(sof[7:9], width)
	data = append(data, sof...)
	data = append(data, 0xFF, 0xD9)
	return data
}

func buildBMPHeader(width, height int32) []byte {
	data := make([]byte, 54)
	copy(data[0:2], "BM")
	binary.LittleEndian.PutUint32(data[2:6], 54)
	binary.LittleEndian.PutUint32(data[10:14], 54)
	binary.LittleEndian.PutUint32(data[14:18], 40)
	binary.LittleEndian.PutUint32(data[18:22], uint32(width))
	binary.LittleEndian.PutUint32(data[22:26], uint32(height))
	binary.LittleEndian.PutUint16(data[26:28], 1)
	binary.LittleEndian.PutUint16(data[28:30], 24)
	return data
}

func encodeBMP(t *testing.T, width, height int, value imgcolor.NRGBA) []byte {
	t.Helper()
	source := image.NewNRGBA(image.Rect(0, 0, width, height))
	for y := 0; y < height; y++ {
		for x := 0; x < width; x++ {
			source.SetNRGBA(x, y, value)
		}
	}
	var buf bytes.Buffer
	if err := bmp.Encode(&buf, source); err != nil {
		t.Fatalf("构造测试 BMP 失败: %v", err)
	}
	return buf.Bytes()
}

// TestEncodePNGDataURIRejectsOversizedHeadersBeforeDecode 证明超大尺寸的
// PNG/JPEG/BMP 头在分配解码缓冲前被预算拒绝（不进入解码、不 OOM、快速返回）。
func TestEncodePNGDataURIRejectsOversizedHeadersBeforeDecode(t *testing.T) {
	cases := []struct {
		name string
		data []byte
	}{
		{"PNG", buildPNGHeader(90000, 90000)},
		{"JPEG", buildJPEGHeader(60000, 60000)},
		{"BMP", buildBMPHeader(90000, 90000)},
	}
	for _, item := range cases {
		t.Run(item.name, func(t *testing.T) {
			started := time.Now()
			_, err := encodePNGDataURI(item.data)
			elapsed := time.Since(started)
			if err == nil {
				t.Fatalf("%s 超大尺寸头应在解码前被拒绝", item.name)
			}
			if !strings.Contains(err.Error(), "预算") {
				t.Fatalf("%s 拒绝原因应为预算超限，实际: %v", item.name, err)
			}
			if strings.Contains(err.Error(), "解码失败") {
				t.Fatalf("%s 预算校验应先于像素解码，实际: %v", item.name, err)
			}
			if elapsed > 2*time.Second {
				t.Fatalf("%s 拒绝耗时异常: %v", item.name, elapsed)
			}
		})
	}
}

// TestEncodePNGDataURIBMPRoundTrip 验证 BMP 经 x/image/bmp 解码后转为 PNG
// data URI，且 RGBA 像素与原图一致。
func TestEncodePNGDataURIBMPRoundTrip(t *testing.T) {
	source := encodeBMP(t, 4, 3, imgcolor.NRGBA{0, 128, 255, 255})
	uri, err := encodePNGDataURI(source)
	if err != nil {
		t.Fatalf("BMP 编码 data URI 失败: %v", err)
	}
	if !strings.HasPrefix(uri, pngDataPrefix) {
		t.Fatalf("data URI 前缀不符: %q", uri)
	}
	decoded, err := decodeDataURI(uri)
	if err != nil {
		t.Fatalf("解码 data URI 失败: %v", err)
	}
	if decoded.Bounds().Dx() != 4 || decoded.Bounds().Dy() != 3 {
		t.Fatalf("BMP 尺寸不符: %v", decoded.Bounds())
	}
	value := decoded.NRGBAAt(1, 1)
	if value.R != 0 || value.G != 128 || value.B != 255 || value.A != 255 {
		t.Fatalf("BMP 像素不符: %v", value)
	}
}

func TestEncodePNGDataURIPNGStillWorks(t *testing.T) {
	source := image.NewNRGBA(image.Rect(0, 0, 2, 2))
	for y := 0; y < 2; y++ {
		for x := 0; x < 2; x++ {
			source.SetNRGBA(x, y, imgcolor.NRGBA{255, 0, 0, 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, source); err != nil {
		t.Fatalf("构造测试 PNG 失败: %v", err)
	}
	uri, err := encodePNGDataURI(buf.Bytes())
	if err != nil {
		t.Fatalf("PNG 编码 data URI 失败: %v", err)
	}
	decoded, err := decodeDataURI(uri)
	if err != nil {
		t.Fatalf("解码 data URI 失败: %v", err)
	}
	value := decoded.NRGBAAt(0, 0)
	if value.R != 255 || value.G != 0 || value.B != 0 || value.A != 255 {
		t.Fatalf("PNG 像素不符: %v", value)
	}
}

// TestEncodePNGDataURIUnsupportedWMFExplicit 确认 EMF/WMF 返回显式的
// "不支持的图片格式"错误（已知缺口，不静默丢弃）。
func TestEncodePNGDataURIUnsupportedWMFExplicit(t *testing.T) {
	_, err := encodePNGDataURI([]byte{0xD7, 0xCD, 0xC6, 0x9A, 0, 0, 0, 0})
	if err == nil {
		t.Fatal("WMF 应显式返回不支持格式错误")
	}
	if !strings.Contains(err.Error(), "WMF") || !strings.Contains(err.Error(), "已知缺口") {
		t.Fatalf("WMF 错误文案应显式说明已知缺口，实际: %v", err)
	}
}

// TestExportHTMalformedShortGeometry 用畸形 golden JSON（kind 23-27/31/32 只有
// 4 个坐标）回归"无条件索引 points[4]"越界 panic：应返回对象级报告，不 panic。
func TestExportHTMalformedShortGeometry(t *testing.T) {
	graph := loadReferenceGraph(t, filepath.Join("..", "testdata", "malformed", "analyze_short_geometry.json"))
	model, warnings, err := ExportHT(graph)
	if err != nil {
		t.Fatalf("畸形几何应在对象级报告而不是整体失败: %v", err)
	}
	if model == nil {
		t.Fatal("ExportHT 应返回模型")
	}
	found := false
	for _, warning := range warnings {
		if strings.Contains(warning, "对象转换失败：坐标点数量不足") {
			found = true
			if !strings.Contains(warning, "7 项") {
				t.Fatalf("7 个畸形对象都应报告坐标不足，实际: %q", warning)
			}
		}
	}
	if !found {
		t.Fatalf("缺少坐标点数量不足的对象级报告，实际: %q", warnings)
	}
}

// 棒图（kind 41）同样会无条件索引 points[4]；短几何必须对象级报告。
func TestExportHTMalformedShortBarGeometry(t *testing.T) {
	object := testObject(41, 1, 1)
	object["points"] = []any{0.0, 0.0, 0.0, 0.0}
	graph := testGraph(object)
	model, warnings, err := ExportHT(graph)
	if err != nil {
		t.Fatalf("畸形棒图应在对象级报告而不是整体失败: %v", err)
	}
	if model == nil {
		t.Fatal("ExportHT 应返回模型")
	}
	joined := strings.Join(warnings, "\n")
	if !strings.Contains(joined, "对象转换失败：棒图坐标点数量不足") {
		t.Fatalf("缺少棒图坐标不足的对象级报告，实际: %v", warnings)
	}
}

// TestExportHTEmbeddedBMPImage 验证 BMP 内嵌图片能转换为 PNG data URI（HT）。
func TestExportHTEmbeddedBMPImage(t *testing.T) {
	object := testObject(32, 21, 1)
	object["points"] = []any{0.0, 0.0, 0.0, 0.0, 4.0, 3.0, 4.0, 3.0}
	object["image_data"] = encodeBMP(t, 4, 3, imgcolor.NRGBA{255, 0, 0, 255})
	object["show_style"] = -1
	object["transparent"] = 0
	graph := testGraph(object)
	model, _, err := ExportHT(graph)
	if err != nil {
		t.Fatalf("ExportHT: %v", err)
	}
	uri := ""
	for _, record := range recordsOf(t, model) {
		props := propsOf(t, record)
		if value, ok := props["image"].(string); ok {
			uri = value
		}
	}
	if uri == "" {
		t.Fatal("BMP 内嵌图片未生成 image data URI")
	}
	decoded, err := decodeDataURI(uri)
	if err != nil {
		t.Fatalf("解码 BMP data URI 失败: %v", err)
	}
	if decoded.Bounds().Dx() != 4 || decoded.Bounds().Dy() != 3 {
		t.Fatalf("BMP data URI 尺寸不符: %v", decoded.Bounds())
	}
	value := decoded.NRGBAAt(0, 0)
	if value.R != 255 || value.G != 0 || value.B != 0 || value.A != 255 {
		t.Fatalf("BMP data URI 像素不符: %v", value)
	}
}
