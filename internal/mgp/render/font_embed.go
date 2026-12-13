package render

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"sync"

	_ "embed"
)

// 随包内嵌字体：Noto Sans SC 可变字体（SIL OFL 1.1）。
//
// 字体文件入库到 internal/mgp/render/fonts/NotoSansSC-VF.ttf，随二进制一起编译，
// 保证 Linux/macOS/容器等没有 Windows 中文字体的环境也能离线渲染中文；
// 许可证正文见 fonts/OFL.txt，来源与摘要见 docs/third-party-licenses.md。
// 内嵌字体只作系统字体缺失时的回退，Windows 上仍优先使用 msyh/simsun 以保证
// 既有 fixture 的逐像素对照结果不变。
const (
	embeddedFontFileName = "NotoSansSC-VF.ttf"
	embeddedFontPath     = "embedded:fonts/" + embeddedFontFileName
	embeddedFontLicense  = "SIL OFL 1.1"
	embeddedFontVendor   = "Noto Sans SC (Google Fonts / Adobe)"
)

//go:embed fonts/NotoSansSC-VF.ttf
var embeddedFontData []byte

// EmbeddedFontReader exposes the same licensed offline fallback to browser
// clients without embedding a second copy of the font in the frontend bundle.
func EmbeddedFontReader() *bytes.Reader { return bytes.NewReader(embeddedFontData) }

var (
	embeddedFontOnce sync.Once
	embeddedFont     *fontFile
	embeddedFontErr  error
	embeddedFontSHA  string
)

// loadEmbeddedFont 解析内嵌 Noto Sans SC；首次调用时计算 SHA-256 并缓存结果。
func loadEmbeddedFont() (*fontFile, error) {
	embeddedFontOnce.Do(func() {
		if len(embeddedFontData) == 0 {
			embeddedFontErr = fmt.Errorf("内嵌字体数据为空：构建未包含 fonts/%s", embeddedFontFileName)
			return
		}
		sum := sha256.Sum256(embeddedFontData)
		embeddedFontSHA = hex.EncodeToString(sum[:])
		font, err := parseFontBytes(embeddedFontData, embeddedFontPath)
		if err != nil {
			embeddedFontErr = fmt.Errorf("内嵌字体 %s 解析失败：%w", embeddedFontFileName, err)
			return
		}
		font.embedded = true
		font.digest = embeddedFontSHA
		embeddedFont = font
	})
	return embeddedFont, embeddedFontErr
}

// embeddedFontAvailable 报告当前构建是否编译进了内嵌字体。
func embeddedFontAvailable() bool { return len(embeddedFontData) > 0 }
