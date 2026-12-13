package render

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// embeddedFontTestSHA256 是随包字体 fonts/NotoSansSC-VF.ttf 的 SHA-256；
// 字体更新或重新生成时必须同步 docs/third-party-licenses.md 与验证记录。
const embeddedFontTestSHA256 = "763146584cf0710223441356b4395e279021b0806c196614377a7a0174ae074a"

// resetFontTestState 清理字体相关环境变量、测试用字体目录覆盖与发现缓存，
// 测试结束后恢复，避免用例之间互相影响。
func resetFontTestState(t *testing.T) {
	t.Helper()
	t.Setenv(envFontFile, "")
	t.Setenv(envFontDir, "")
	t.Setenv(envDisableEmbedded, "")
	t.Setenv(envAllowMissingGlyphs, "")
	previous := fontPlatformDirsOverride
	fontPlatformDirsOverride = nil
	resetFontDiscoveryCache()
	t.Cleanup(func() {
		fontPlatformDirsOverride = previous
		resetFontDiscoveryCache()
	})
}

// useNoSystemFonts 模拟没有系统字体的环境（例如最小化 Linux 容器）。
func useNoSystemFonts(t *testing.T) {
	t.Helper()
	fontPlatformDirsOverride = []string{}
	resetFontDiscoveryCache()
}

// writeEmbeddedFont 把内嵌字体写到临时目录，用于模拟系统/环境目录中的字体文件。
func writeEmbeddedFont(t *testing.T, dir, name string) string {
	t.Helper()
	if len(embeddedFontData) == 0 {
		t.Fatal("构建未包含内嵌字体")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("创建字体目录失败: %v", err)
	}
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, embeddedFontData, 0o600); err != nil {
		t.Fatalf("写入字体文件失败: %v", err)
	}
	return path
}

// testTextGraph 构造只包含文字图元的最小 analyze 同构 graph。
func testTextGraph(objects ...map[string]any) map[string]any {
	items := make([]any, len(objects))
	for i, object := range objects {
		items[i] = object
	}
	return map[string]any{
		"width":  400,
		"height": 200,
		"background": map[string]any{
			"start_color": []any{255, 255, 255, 255},
			"filled":      1,
			"brush_type":  0,
		},
		"objects":  items,
		"parsed":   len(items),
		"expected": len(items),
	}
}

// testTextObject 构造类型 31 的文字图元（字段与 parse 输出同构）。
func testTextObject(id int, x, y, width, height float64, text, family string, size float64, style, formatFlags int) map[string]any {
	return map[string]any{
		"id":           id,
		"type":         31,
		"level":        id,
		"points":       []any{x, y, x + width, y, x + width, y + height, x, y + height},
		"content":      text,
		"font_name":    family,
		"font_size":    size,
		"font_style":   style,
		"font_unit":    0,
		"horizontal":   0,
		"vertical":     0,
		"color":        []byte{0, 0, 0, 255},
		"format_flags": formatFlags,
	}
}

// TestEmbeddedFontAvailable 校验随包 Noto Sans SC 可解析、覆盖常用中文/英文且能绘制。
func TestEmbeddedFontAvailable(t *testing.T) {
	resetFontTestState(t)
	if !embeddedFontAvailable() {
		t.Fatal("构建未包含内嵌字体 fonts/NotoSansSC-VF.ttf")
	}
	font, err := loadEmbeddedFont()
	if err != nil {
		t.Fatalf("解析内嵌字体失败: %v", err)
	}
	if font.unitsPerEm != 1000 {
		t.Errorf("unitsPerEm=%d，期望 1000", font.unitsPerEm)
	}
	if font.numGlyphs < 20000 {
		t.Errorf("numGlyphs=%d，中文字体字形数异常", font.numGlyphs)
	}
	if got := font.digestHex(); got != embeddedFontTestSHA256 {
		t.Errorf("内嵌字体 SHA-256=%s，期望 %s（字体更新后需同步文档）", got, embeddedFontTestSHA256)
	}
	if !font.embedded {
		t.Error("内嵌字体未标记 embedded")
	}
	for _, text := range []string{"中文测试", "汉字", "TestABC123", "。，；：（）", "DemoGraph01"} {
		for _, char := range text {
			if !font.hasGlyph(char) {
				t.Errorf("内嵌字体缺字 U+%04X（%q）", char, char)
			}
		}
	}
	layer := newLayer(240, 80)
	drawTextRun(context.Background(), layer, font, []rune("中文Ab1"), 4, 4, 32, color{0, 0, 0, 255})
	nonBlank := 0
	for _, value := range layer.pixels {
		if value != 0 {
			nonBlank++
		}
	}
	if nonBlank == 0 {
		t.Fatal("内嵌字体绘制没有产生像素")
	}
}

// TestParseFontBytesMatchesPath 校验 parseFontBytes 与 parseFontFile 解析同一字体结果一致，
// 保证 go:embed 路径复用既有 TTC/TTF 解析器。
func TestParseFontBytesMatchesPath(t *testing.T) {
	resetFontTestState(t)
	path := writeEmbeddedFont(t, t.TempDir(), embeddedFontFileName)
	fromPath, err := parseFontFile(path)
	if err != nil {
		t.Fatalf("parseFontFile: %v", err)
	}
	fromBytes, err := parseFontBytes(embeddedFontData, embeddedFontPath)
	if err != nil {
		t.Fatalf("parseFontBytes: %v", err)
	}
	if fromPath.unitsPerEm != fromBytes.unitsPerEm || fromPath.numGlyphs != fromBytes.numGlyphs {
		t.Fatalf("两种解析结果不一致：path(units=%d glyphs=%d) bytes(units=%d glyphs=%d)",
			fromPath.unitsPerEm, fromPath.numGlyphs, fromBytes.unitsPerEm, fromBytes.numGlyphs)
	}
	for _, char := range []rune("中A1。") {
		if fromPath.glyphIndex(char) != fromBytes.glyphIndex(char) {
			t.Errorf("字符 %q 字形索引不一致", char)
		}
	}
}

// TestChooseFontWindowsPriority 校验 Windows 仍优先使用 msyh/simsun/simhei/verdana，
// 内嵌字体只作回退，从而保持既有 fixture 的逐像素对照结果。
func TestChooseFontWindowsPriority(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("仅在 Windows 上校验系统字体优先顺序")
	}
	resetFontTestState(t)
	cases := []struct {
		family string
		style  int
		base   string
		exact  bool
	}{
		{"宋体", 0, "simsun.ttc", true},
		{"宋体", 1, "simsunb.ttf", true},
		{"微软雅黑", 0, "msyh.ttc", true},
		{"微软雅黑", 1, "msyhbd.ttc", true},
		{"黑体", 0, "simhei.ttf", true},
		{"Verdana", 1, "verdanab.ttf", true},
		{"Arial", 0, "arial.ttf", true},
		{"不存在的字体族", 0, "msyh.ttc", false},
	}
	for _, testCase := range cases {
		choice, err := chooseFont(testCase.family, testCase.style)
		if err != nil {
			t.Errorf("chooseFont(%q,%d): %v", testCase.family, testCase.style, err)
			continue
		}
		if choice.primaryEmbedded {
			t.Errorf("chooseFont(%q,%d) 不应使用内嵌字体", testCase.family, testCase.style)
		}
		if got := strings.ToLower(filepath.Base(choice.primaryPath)); got != testCase.base {
			t.Errorf("chooseFont(%q,%d) 字体=%s，期望 %s", testCase.family, testCase.style, got, testCase.base)
		}
		if choice.exact != testCase.exact {
			t.Errorf("chooseFont(%q,%d) exact=%v，期望 %v", testCase.family, testCase.style, choice.exact, testCase.exact)
		}
	}
}

// TestChooseFontFallsBackToEmbedded 校验系统字体缺失时使用内嵌 Noto Sans SC。
func TestChooseFontFallsBackToEmbedded(t *testing.T) {
	resetFontTestState(t)
	useNoSystemFonts(t)
	for _, family := range []string{"宋体", "微软雅黑", "Verdana", "", "未知字体"} {
		choice, err := chooseFont(family, 0)
		if err != nil {
			t.Fatalf("chooseFont(%q) 应回退到内嵌字体: %v", family, err)
		}
		if !choice.primaryEmbedded || choice.primaryPath != embeddedFontPath {
			t.Errorf("chooseFont(%q) 未使用内嵌字体：embedded=%v path=%s", family, choice.primaryEmbedded, choice.primaryPath)
		}
		if !choice.exact {
			t.Errorf("chooseFont(%q) 使用内嵌字体时应标记为可用（由预检统一输出回退告警）", family)
		}
		if choice.primary.digestHex() != embeddedFontTestSHA256 {
			t.Errorf("chooseFont(%q) 内嵌字体摘要不符", family)
		}
	}
}

// TestChooseFontEnvironmentDir 校验 MINISCADA_MGP_FONT_DIR 目录优先搜索。
func TestChooseFontEnvironmentDir(t *testing.T) {
	resetFontTestState(t)
	useNoSystemFonts(t)
	dir := t.TempDir()
	path := writeEmbeddedFont(t, dir, embeddedFontFileName)
	t.Setenv(envFontDir, dir)
	resetFontDiscoveryCache()
	choice, err := chooseFont("宋体", 0)
	if err != nil {
		t.Fatalf("chooseFont: %v", err)
	}
	if choice.primaryEmbedded {
		t.Error("MINISCADA_MGP_FONT_DIR 中的字体不应标记为内嵌")
	}
	if filepath.Clean(choice.primaryPath) != filepath.Clean(path) {
		t.Errorf("字体路径=%s，期望 %s", choice.primaryPath, path)
	}
	dirs := fontSearchDirs()
	if len(dirs) == 0 || filepath.Clean(dirs[0]) != filepath.Clean(dir) {
		t.Errorf("fontSearchDirs 首项应为环境目录 %s，实际 %v", dir, dirs)
	}
}

// TestChooseFontEnvironmentFile 校验 MINISCADA_MGP_FONT 单字体文件覆盖。
func TestChooseFontEnvironmentFile(t *testing.T) {
	resetFontTestState(t)
	useNoSystemFonts(t)
	path := writeEmbeddedFont(t, t.TempDir(), "CustomFont.ttf")
	t.Setenv(envFontFile, path)
	resetFontDiscoveryCache()
	for _, family := range []string{"宋体", "Verdana", ""} {
		choice, err := chooseFont(family, 0)
		if err != nil {
			t.Fatalf("chooseFont(%q): %v", family, err)
		}
		if filepath.Clean(choice.primaryPath) != filepath.Clean(path) {
			t.Errorf("chooseFont(%q) 字体路径=%s，期望 %s", family, choice.primaryPath, path)
		}
	}
	// 显式配置错误必须报错，不能悄悄改用其他字体。
	t.Setenv(envFontFile, filepath.Join(t.TempDir(), "not-exists.ttf"))
	resetFontDiscoveryCache()
	if _, err := chooseFont("宋体", 0); err == nil || !strings.Contains(err.Error(), envFontFile) {
		t.Fatalf("显式字体不可用时应报错，实际 err=%v", err)
	}
}

// TestDisableEmbeddedFontFails 校验禁用内嵌字体且无系统字体时必须明确报错。
func TestDisableEmbeddedFontFails(t *testing.T) {
	resetFontTestState(t)
	useNoSystemFonts(t)
	t.Setenv(envDisableEmbedded, "1")
	resetFontDiscoveryCache()
	_, err := chooseFont("宋体", 0)
	if err == nil {
		t.Fatal("禁用内嵌字体且无系统字体时 chooseFont 应报错")
	}
	if !strings.Contains(err.Error(), "缺少可用中文字体") || !strings.Contains(err.Error(), envDisableEmbedded) {
		t.Errorf("错误信息应说明缺少字体且内嵌已禁用，实际: %v", err)
	}
	graph := testTextGraph(testTextObject(7, 10, 10, 200, 40, "中文", "宋体", 16, 0, 0))
	if err := PreflightFonts(graph); err == nil {
		t.Fatal("禁用内嵌字体且无系统字体时预检应报错")
	}
}

// TestPreflightMissingGlyphBlocks 校验缺字默认返回 error（阻止生成缺字背景），
// 错误包含缺失字符与受影响图元 ID。
func TestPreflightMissingGlyphBlocks(t *testing.T) {
	resetFontTestState(t)
	graph := testTextGraph(testTextObject(7, 10, 10, 200, 40, "中文\uE000", "宋体", 16, 0, 0))
	report, err := PreflightFontsReport(graph)
	if err == nil {
		t.Fatalf("缺字应返回 error，实际 report=%+v", report)
	}
	var preflightError *FontPreflightError
	if !errors.As(err, &preflightError) {
		t.Fatalf("错误类型应为 *FontPreflightError，实际 %T", err)
	}
	message := err.Error()
	if !strings.Contains(message, "U+E000") || !strings.Contains(message, "缺字") {
		t.Errorf("错误应包含缺失字符，实际: %s", message)
	}
	if !strings.Contains(message, "7") {
		t.Errorf("错误应包含受影响图元 ID 7，实际: %s", message)
	}
	if len(preflightError.MissingGlyphs) == 0 || len(preflightError.ObjectIDs) == 0 {
		t.Errorf("预检错误结构应包含缺字与对象 ID: %+v", preflightError)
	}
}

// TestPreflightAllowMissingGlyphs 校验 MINISCADA_MGP_ALLOW_MISSING_GLYPHS=1 降级为告警。
func TestPreflightAllowMissingGlyphs(t *testing.T) {
	resetFontTestState(t)
	t.Setenv(envAllowMissingGlyphs, "1")
	graph := testTextGraph(testTextObject(7, 10, 10, 200, 40, "中文\uE000", "宋体", 16, 0, 0))
	report, err := PreflightFontsReport(graph)
	if err != nil {
		t.Fatalf("允许缺字时不应返回 error: %v", err)
	}
	joined := strings.Join(report.Warnings, "\n")
	if !strings.Contains(joined, "缺字") || !strings.Contains(joined, envAllowMissingGlyphs) {
		t.Errorf("告警应包含缺字与降级说明，实际: %s", joined)
	}
}

// TestPreflightEmbeddedFallbackWarnings 校验回退到内嵌字体时输出字体文件、sha256 与来源。
func TestPreflightEmbeddedFallbackWarnings(t *testing.T) {
	resetFontTestState(t)
	useNoSystemFonts(t)
	graph := testTextGraph(testTextObject(3, 10, 10, 300, 40, "中文Test123", "宋体", 16, 0, 0))
	report, err := PreflightFontsReport(graph)
	if err != nil {
		t.Fatalf("内嵌字体应满足中文字形: %v", err)
	}
	if len(report.Fonts) != 1 {
		t.Fatalf("预检应报告 1 个字体族，实际 %d", len(report.Fonts))
	}
	usage := report.Fonts[0]
	if !usage.PrimaryEmbedded || usage.PrimaryPath != embeddedFontPath {
		t.Errorf("预检字体来源错误: %+v", usage)
	}
	if usage.PrimarySHA256 != embeddedFontTestSHA256 {
		t.Errorf("预检字体 sha256=%s，期望 %s", usage.PrimarySHA256, embeddedFontTestSHA256)
	}
	joined := strings.Join(report.Warnings, "\n")
	for _, expected := range []string{"字体回退", "内嵌", embeddedFontPath, embeddedFontTestSHA256, "SIL OFL 1.1"} {
		if !strings.Contains(joined, expected) {
			t.Errorf("回退告警缺少 %q: %s", expected, joined)
		}
	}
}

// TestPreflightNoTextObjects 校验没有文字图元时预检直接通过且不产生告警。
func TestPreflightNoTextObjects(t *testing.T) {
	resetFontTestState(t)
	graph := testTextGraph()
	graph["objects"] = []any{}
	report, err := PreflightFontsReport(graph)
	if err != nil {
		t.Fatalf("无文字图元不应报错: %v", err)
	}
	if len(report.Fonts) != 0 || len(report.Warnings) != 0 {
		t.Errorf("无文字图元不应有字体记录/告警: %+v", report)
	}
}

// TestPreflightFixtureText 用 fixture_text 的 analyze.json 校验真实文字图元可通过预检。
func TestPreflightFixtureText(t *testing.T) {
	resetFontTestState(t)
	graph, err := loadGraph(filepath.Join("..", "testdata", "golden", "fixture_text", "analyze.json"))
	if err != nil {
		t.Fatalf("加载 fixture_text 失败: %v", err)
	}
	report, err := PreflightFontsReport(graph)
	if err != nil {
		t.Fatalf("fixture_text 预检失败: %v", err)
	}
	if len(report.Fonts) == 0 {
		t.Fatal("fixture_text 应解析出至少一个字体族")
	}
	found := false
	for _, usage := range report.Fonts {
		if usage.Family == "宋体" {
			found = true
		}
		if usage.PrimarySHA256 == "" {
			t.Errorf("字体 %q 缺少 sha256", usage.Family)
		}
	}
	if !found {
		t.Errorf("fixture_text 应使用「宋体」，实际 %+v", report.Fonts)
	}
	if runtime.GOOS == "windows" {
		for _, usage := range report.Fonts {
			if usage.PrimaryEmbedded {
				t.Errorf("Windows 上不应回退到内嵌字体: %+v", usage)
			}
			if strings.ToLower(filepath.Base(usage.PrimaryPath)) != "simsun.ttc" {
				t.Errorf("Windows 上「宋体」应使用 simsun.ttc，实际 %s", usage.PrimaryPath)
			}
		}
	}
}

// TestRenderChineseLatinRotatedText 校验 GBK 中文/英文/旋转文字都能画出非背景像素。
func TestRenderChineseLatinRotatedText(t *testing.T) {
	resetFontTestState(t)
	objects := []map[string]any{
		testTextObject(1, 10, 10, 360, 40, "中文测试 Test123", "宋体", 20, 0, 0),
		testTextObject(2, 10, 60, 360, 40, "粗体中文 Bold", "微软雅黑", 20, 1, 0),
		testTextObject(3, 10, 110, 360, 60, "旋转中文 Vertical", "黑体", 16, 0, 2),
	}
	graph := testTextGraph(objects...)
	pngData, warnings, err := RenderPNG(graph)
	if err != nil {
		t.Fatalf("RenderPNG: %v", err)
	}
	decoded, err := decodePNG(pngData)
	if err != nil {
		t.Fatalf("解码渲染 PNG: %v", err)
	}
	darkPixels := 0
	for i := 0; i < decoded.width*decoded.height; i++ {
		if decoded.pixels[i*3] < 200 || decoded.pixels[i*3+1] < 200 || decoded.pixels[i*3+2] < 200 {
			darkPixels++
		}
	}
	if darkPixels < 200 {
		t.Fatalf("文字渲染像素过少：%d，warnings=%v", darkPixels, warnings)
	}
}

// TestRenderPNGBlocksMissingGlyphs 端到端校验：渲染入口在缺字时直接返回 error，
// 不会生成缺字预览（render.go 已接入 PreflightFontsReport）。
func TestRenderPNGBlocksMissingGlyphs(t *testing.T) {
	resetFontTestState(t)
	graph := testTextGraph(testTextObject(7, 10, 10, 300, 40, "中文\uE000", "宋体", 16, 0, 0))
	if _, _, err := RenderPNG(graph); err == nil {
		t.Fatal("缺字时 RenderPNG 应返回 error，阻止生成缺字背景")
	} else if !strings.Contains(err.Error(), "U+E000") {
		t.Errorf("RenderPNG 错误应包含缺失字符，实际: %v", err)
	}
}

// TestRenderPNGWithEmbeddedFontPath 端到端校验：模拟无系统字体环境时，
// 渲染入口使用内嵌字体成功绘制中文/英文。
func TestRenderPNGWithEmbeddedFontPath(t *testing.T) {
	resetFontTestState(t)
	useNoSystemFonts(t)
	graph := testTextGraph(testTextObject(1, 10, 10, 360, 60, "中文测试 Test123", "宋体", 24, 0, 0))
	pngData, warnings, err := RenderPNG(graph)
	if err != nil {
		t.Fatalf("内嵌字体渲染失败: %v", err)
	}
	found := false
	for _, warning := range warnings {
		if strings.Contains(warning, "内嵌") && strings.Contains(warning, embeddedFontTestSHA256) {
			found = true
		}
	}
	if !found {
		t.Errorf("内嵌字体回退告警缺失（应含文件与 sha256），实际 warnings=%v", warnings)
	}
	decoded, err := decodePNG(pngData)
	if err != nil {
		t.Fatalf("解码 PNG: %v", err)
	}
	dark := 0
	for i := 0; i < decoded.width*decoded.height; i++ {
		if decoded.pixels[i*3] < 200 {
			dark++
		}
	}
	if dark < 100 {
		t.Fatalf("内嵌字体渲染的中文/英文文字像素过少: %d", dark)
	}
}
