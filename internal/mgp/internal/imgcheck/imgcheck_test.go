package imgcheck

import (
	"bytes"
	"encoding/binary"
	"hash/crc32"
	"image"
	imgcolor "image/color"
	"strings"
	"testing"
	"time"

	"golang.org/x/image/bmp"
)

// 本文件验证"先在容器头校验、后解码像素"的顺序：超大 PNG/JPEG/BMP 头必须在
// 分配解码缓冲前被预算拒绝；BMP 走 x/image/bmp；EMF/WMF 是显式不支持的已知
// 缺口（返回 UnsupportedFormat，而不是静默丢弃）。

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

// buildPNGHeader 构造只有 IHDR/IEND 的 PNG：DecodeConfig 可读出尺寸，但没有
// 像素数据，用于证明拒绝发生在解码之前。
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

// buildJPEGHeader 构造只含 SOF0 段头的 JPEG。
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

// buildBMPHeader 构造只有 BITMAPINFOHEADER 的 BMP（无像素数据）。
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

func solidBMP(t *testing.T, width, height int, value imgcolor.NRGBA) []byte {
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

func TestReadHeaderRejectsOversizedHeadersBeforeDecode(t *testing.T) {
	// 构造只有文件头的数据：若实现先解码，会尝试分配 90000×90000 像素并失败/
	// OOM；这里必须看到预算错误且不出现"解码失败"。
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
			header, err := ReadHeader(item.data)
			elapsed := time.Since(started)
			if err == nil {
				t.Fatalf("%s 超大尺寸头应在解码前被拒绝", item.name)
			}
			if !strings.Contains(err.Error(), "预算") {
				t.Fatalf("%s 拒绝原因应为预算超限，实际: %v", item.name, err)
			}
			if strings.Contains(err.Error(), "解码失败") {
				t.Fatalf("%s 尺寸校验应先于像素解码，实际错误: %v", item.name, err)
			}
			if header.Format != item.name {
				t.Fatalf("%s 格式识别不符: %q", item.name, header.Format)
			}
			if elapsed > 2*time.Second {
				t.Fatalf("%s 头校验耗时异常: %v", item.name, elapsed)
			}
		})
	}
}

func TestDecodeBMPStillWorks(t *testing.T) {
	data := solidBMP(t, 4, 3, imgcolor.NRGBA{255, 0, 0, 255})
	header, err := ReadHeader(data)
	if err != nil {
		t.Fatalf("合法 BMP 头应通过: %v", err)
	}
	if header.Format != "BMP" || header.Width != 4 || header.Height != 3 || header.Frames != 1 {
		t.Fatalf("BMP 头信息不符: %+v", header)
	}
	decoded, err := Decode(data, header.Format)
	if err != nil {
		t.Fatalf("解码 BMP 失败: %v", err)
	}
	bounds := decoded.Bounds()
	if bounds.Dx() != 4 || bounds.Dy() != 3 {
		t.Fatalf("BMP 解码尺寸不符: %v", bounds)
	}
	r, g, b, a := decoded.At(0, 0).RGBA()
	if uint8(r>>8) != 255 || uint8(g>>8) != 0 || uint8(b>>8) != 0 || uint8(a>>8) != 255 {
		t.Fatalf("BMP 像素不符: %d,%d,%d,%d", r>>8, g>>8, b>>8, a>>8)
	}
}

func TestReadHeaderUnsupportedFormatsExplicit(t *testing.T) {
	emf := make([]byte, 88)
	binary.LittleEndian.PutUint32(emf[0:4], 1)
	copy(emf[40:44], []byte(" EMF"))
	cases := []struct {
		name   string
		data   []byte
		format string
	}{
		{"WMF", []byte{0xD7, 0xCD, 0xC6, 0x9A, 0, 0, 0, 0}, "WMF"},
		{"EMF", emf, "EMF"},
		{"WebP", []byte("RIFF\x00\x00\x00\x00WEBPVP8 "), "WEBP"},
		{"未知", []byte("not an image at all"), "未知"},
	}
	for _, item := range cases {
		t.Run(item.name, func(t *testing.T) {
			_, err := ReadHeader(item.data)
			if err == nil {
				t.Fatalf("%s 应显式返回不支持格式", item.name)
			}
			unsupported, ok := err.(UnsupportedFormat)
			if !ok {
				t.Fatalf("%s 应返回 UnsupportedFormat，实际: %T %v", item.name, err, err)
			}
			if unsupported.Name != item.format || !strings.Contains(err.Error(), item.format) {
				t.Fatalf("%s 格式名不符: %q / %v", item.name, unsupported.Name, err)
			}
		})
	}
}

func TestCheckSourceSizeBounds(t *testing.T) {
	ok := []struct{ width, height int }{
		{16000, 1250}, // 20M 像素，恰好在上限
		{1, 1},
		{4000, 4000},
	}
	for _, item := range ok {
		if err := CheckSourceSize(item.width, item.height); err != nil {
			t.Fatalf("%dx%d 应在预算内: %v", item.width, item.height, err)
		}
	}
	bad := []struct{ width, height int }{
		{16001, 1},
		{1, 16001},
		{5000, 5000}, // 25M 像素
		{0, 10},
		{-1, 10},
	}
	for _, item := range bad {
		if err := CheckSourceSize(item.width, item.height); err == nil || !strings.Contains(err.Error(), "预算") {
			t.Fatalf("%dx%d 应被预算拒绝，实际: %v", item.width, item.height, err)
		}
	}
}

func TestReadHeaderRejectsCorruptHeader(t *testing.T) {
	data := append(append([]byte{}, pngSignature...), 0, 0, 0, 0)
	if _, err := ReadHeader(data); err == nil || !strings.Contains(err.Error(), "解码失败") {
		t.Fatalf("损坏的 PNG 头应返回解码失败，实际: %v", err)
	}
}
