// Package imgcheck 在内嵌图片解码前读取容器头并校验格式/尺寸/像素/帧预算，
// 供 render（PNG 预览）与 convert（HT 内嵌图片 data URI）共用，确保任何路径
// 都是"先读头校验、后解码分配"，而不是"先解压、后检查"。
//
// 支持的容器（与参考实现 Pillow 可解码的 PNG/JPEG/GIF/BMP 对齐）：
//   - PNG：png.DecodeConfig
//   - JPEG：jpeg.DecodeConfig
//   - GIF：gif.DecodeConfig（只解首帧，帧表/累计像素另按块结构统计）
//   - BMP：x/image/bmp.DecodeConfig
//
// 已知缺口（显式告警，不静默丢弃）：
//   - EMF/WMF：没有纯 Go 解码器；render 产生"图片格式 WMF 未支持"告警并跳过绘制，
//     convert 返回显式的"不支持的图片格式 WMF"错误（对象级报告）。该缺口记录在
//     internal/mgp/render/image.go 与本包注释中。
//   - WebP：x/image/webp 未纳入（本任务不做），同样按不支持格式显式拒绝。
package imgcheck

import (
	"bytes"
	"fmt"
	"image"
	"image/gif"
	"image/jpeg"
	"image/png"

	"golang.org/x/image/bmp"
)

// 解码前预算。与 render/limits.go 的源图预算同源，convert 复用同一组上限。
const (
	// MaxSourcePixels 是单张图片解码后的源像素上限（RGBA 约 80MB）。
	MaxSourcePixels = 20_000_000
	// MaxSourceSide 是单张图片源图宽/高上限。
	MaxSourceSide = 16000
	// MaxGIFFrames 是 GIF 帧表统计上限（只解首帧）。
	MaxGIFFrames = 2048
	// MaxGIFTotalPixels 是 GIF 所有帧"声明像素"的累计上限（仅由块头计算）。
	MaxGIFTotalPixels = 128_000_000
)

// Header 是图片容器头在解码前提供的尺寸信息。
type Header struct {
	Format string
	Width  int
	Height int
	Frames int // GIF 帧表统计的帧数（只解首帧）；其他格式为 1
}

// UnsupportedFormat 表示容器格式当前不受支持（EMF/WMF/WebP/未知格式）。
type UnsupportedFormat struct {
	Name string
}

func (e UnsupportedFormat) Error() string { return "不支持的图片格式 " + e.Name }

// ReadHeader 只读取容器头（DecodeConfig 与 GIF 块结构），不做像素解码：
// 先按预算拒绝超大尺寸/帧数，再允许调用方解码。返回 UnsupportedFormat
// 表示格式不支持；其他错误表示头部损坏。
func ReadHeader(data []byte) (Header, error) {
	format := DetectFormat(data)
	header := Header{Format: format, Frames: 1}
	var config image.Config
	var err error
	switch format {
	case "PNG":
		config, err = png.DecodeConfig(bytes.NewReader(data))
	case "JPEG":
		config, err = jpeg.DecodeConfig(bytes.NewReader(data))
	case "GIF":
		config, err = gif.DecodeConfig(bytes.NewReader(data))
	case "BMP":
		config, err = bmp.DecodeConfig(bytes.NewReader(data))
	default:
		return header, UnsupportedFormat{Name: format}
	}
	if err != nil {
		return header, fmt.Errorf("图片解码失败：%v", err)
	}
	header.Width, header.Height = config.Width, config.Height
	if err := CheckSourceSize(header.Width, header.Height); err != nil {
		return header, err
	}
	if format == "GIF" {
		frames, declaredPixels := ScanGIFFrames(data)
		if frames > MaxGIFFrames || declaredPixels > MaxGIFTotalPixels {
			return header, fmt.Errorf("GIF 帧数或累计像素超过预算（%d 帧，%d 像素）", frames, declaredPixels)
		}
		header.Frames = frames
	}
	return header, nil
}

// CheckSourceSize 在解码像素前校验图片容器头声明的源尺寸与像素预算。
// 先比较单边上限再做乘法，避免极端宽高溢出。
func CheckSourceSize(width, height int) error {
	if width <= 0 || height <= 0 || width > MaxSourceSide || height > MaxSourceSide {
		return fmt.Errorf("图片源尺寸超过预算（%d×%d，单边≤%d，像素≤%d）", width, height, MaxSourceSide, MaxSourcePixels)
	}
	pixels := width * height
	if pixels <= 0 || pixels > MaxSourcePixels {
		return fmt.Errorf("图片源尺寸超过预算（%d×%d，单边≤%d，像素≤%d）", width, height, MaxSourceSide, MaxSourcePixels)
	}
	return nil
}

// Decode 按已通过预算校验的容器头解码首帧（GIF 不用 DecodeAll）。
// 调用方必须先调用 ReadHeader；本函数只负责解码，不再扩展预算。
func Decode(data []byte, format string) (image.Image, error) {
	var (
		decoded image.Image
		err     error
	)
	switch format {
	case "PNG":
		decoded, err = png.Decode(bytes.NewReader(data))
	case "JPEG":
		decoded, err = jpeg.Decode(bytes.NewReader(data))
	case "GIF":
		decoded, err = gif.Decode(bytes.NewReader(data))
	case "BMP":
		decoded, err = bmp.Decode(bytes.NewReader(data))
	default:
		return nil, UnsupportedFormat{Name: format}
	}
	if err != nil {
		return nil, fmt.Errorf("图片解码失败：%v", err)
	}
	if decoded == nil {
		return nil, fmt.Errorf("图片解码失败")
	}
	return decoded, nil
}

// DetectFormat 按文件头识别图片容器格式（与参考实现 static_render 的格式
// 判定保持一致，便于告警文案与能力列表对照）。
func DetectFormat(data []byte) string {
	if len(data) >= 8 && bytes.Equal(data[0:8], []byte{0x89, 'P', 'N', 'G', 0x0D, 0x0A, 0x1A, 0x0A}) {
		return "PNG"
	}
	if len(data) >= 3 && data[0] == 0xFF && data[1] == 0xD8 && data[2] == 0xFF {
		return "JPEG"
	}
	if len(data) >= 6 && (string(data[0:6]) == "GIF87a" || string(data[0:6]) == "GIF89a") {
		return "GIF"
	}
	if len(data) >= 2 && string(data[0:2]) == "BM" {
		return "BMP"
	}
	if len(data) >= 4 && data[0] == 0xD7 && data[1] == 0xCD && data[2] == 0xC6 && data[3] == 0x9A {
		return "WMF"
	}
	if len(data) >= 44 {
		recordType := uint32(data[0]) | uint32(data[1])<<8 | uint32(data[2])<<16 | uint32(data[3])<<24
		signature := uint32(data[40]) | uint32(data[41])<<8 | uint32(data[42])<<16 | uint32(data[43])<<24
		if recordType == 1 && signature == 0x464D4520 {
			return "EMF"
		}
	}
	if len(data) >= 12 && string(data[0:4]) == "RIFF" && string(data[8:12]) == "WEBP" {
		return "WEBP"
	}
	return "未知"
}

// ScanGIFFrames 只扫描 GIF 的块结构，统计图像块数量与所有帧声明的像素，
// 不解码任何帧。这样在"只解首帧"的前提下仍能限制帧数/累计像素，并保留
// "动画图片仅显示第一帧"告警。数据尾部损坏时尽力返回已统计结果。
func ScanGIFFrames(data []byte) (frames int, declaredPixels uint64) {
	if len(data) < 13 {
		return 0, 0
	}
	header := string(data[0:6])
	if header != "GIF87a" && header != "GIF89a" {
		return 0, 0
	}
	position := 13
	if packed := data[10]; packed&0x80 != 0 { // 全局颜色表
		position += 3 << ((packed & 0x07) + 1)
		if position > len(data) {
			return 0, 0
		}
	}
	for position < len(data) {
		switch data[position] {
		case 0x3B: // 文件结束
			return frames, declaredPixels
		case 0x2C: // 图像描述符
			if position+10 > len(data) {
				return frames, declaredPixels
			}
			width := int(data[position+5]) | int(data[position+6])<<8
			height := int(data[position+7]) | int(data[position+8])<<8
			frames++
			declaredPixels += uint64(width) * uint64(height)
			localPacked := data[position+9]
			position += 10
			if localPacked&0x80 != 0 { // 局部颜色表
				position += 3 << ((localPacked & 0x07) + 1)
			}
			if position >= len(data) {
				return frames, declaredPixels
			}
			position++ // LZW 最小码长
			next, ok := skipGIFSubBlocks(data, position)
			if !ok {
				return frames, declaredPixels
			}
			position = next
			if frames > MaxGIFFrames {
				return frames, declaredPixels
			}
		case 0x21: // 扩展块（含图形控制扩展），内部也是子块链
			next, ok := skipGIFSubBlocks(data, position+2)
			if !ok {
				return frames, declaredPixels
			}
			position = next
		default:
			return frames, declaredPixels
		}
	}
	return frames, declaredPixels
}

// skipGIFSubBlocks 跳过一串 GIF 数据子块，返回结束符之后的偏移；结构损坏
// 或越界时返回 ok=false。
func skipGIFSubBlocks(data []byte, position int) (int, bool) {
	for position < len(data) {
		size := int(data[position])
		position++
		if size == 0 {
			return position, true
		}
		position += size
		if position > len(data) {
			return position, false
		}
	}
	return position, false
}
