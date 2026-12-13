package render

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
)

// 字体发现相关环境变量：
//   - MINISCADA_MGP_FONT：显式指定单个字体文件，所有字体族都使用它（优先级最高）；
//   - MINISCADA_MGP_FONT_DIR：优先在该目录搜索字体（系统目录仍会继续查找）；
//   - MINISCADA_MGP_DISABLE_EMBEDDED_FONT=1：禁用随包内嵌 Noto Sans SC，仅测试/排障用；
//     禁用后如果系统字体也缺失，必须明确报错，不能静默生成缺字画面。
const (
	envFontFile        = "MINISCADA_MGP_FONT"
	envFontDir         = "MINISCADA_MGP_FONT_DIR"
	envDisableEmbedded = "MINISCADA_MGP_DISABLE_EMBEDDED_FONT"
)

// fontChoice 对应 static_render._fonts 的字体文件选择结果。
//
// primary 用于首选字形，fallback 用于 primary 缺字时的逐字回退（对应 _paint_text 的
// splitRuns）。exact 表示请求的字体族是否真的命中（未命中时 text.go 会给出回退告警）；
// 使用内嵌字体时 exact 视为真，由预检统一输出「使用内嵌字体」告警，避免逐图元重复。
type fontChoice struct {
	primary          *fontFile
	fallback         *fontFile
	exact            bool
	primaryPath      string
	primaryEmbedded  bool
	fallbackPath     string
	fallbackEmbedded bool
	requestedFamily  string
}

// windowsFontOptions 保留参考实现 static_render._fonts 的字体选择表：
// 每个字体族按 [常规, 粗体, 斜体, 粗斜体] 映射到字体文件名（Windows 字体目录中查找）。
var windowsFontOptions = map[string][4]string{
	"verdana":        {"verdana.ttf", "verdanab.ttf", "verdanai.ttf", "verdanaz.ttf"},
	"arial":          {"arial.ttf", "arialbd.ttf", "ariali.ttf", "arialbi.ttf"},
	"tahoma":         {"tahoma.ttf", "tahomabd.ttf", "tahoma.ttf", "tahomabd.ttf"},
	"simsun":         {"simsun.ttc", "simsunb.ttf", "simsun.ttc", "simsunb.ttf"},
	"宋体":             {"simsun.ttc", "simsunb.ttf", "simsun.ttc", "simsunb.ttf"},
	"microsoftyahei": {"msyh.ttc", "msyhbd.ttc", "msyh.ttc", "msyhbd.ttc"},
	"微软雅黑":           {"msyh.ttc", "msyhbd.ttc", "msyh.ttc", "msyhbd.ttc"},
	"黑体":             {"simhei.ttf", "simhei.ttf", "simhei.ttf", "simhei.ttf"},
	"simhei":         {"simhei.ttf", "simhei.ttf", "simhei.ttf", "simhei.ttf"},
}

// genericFontFiles 是请求字体族缺失时的通用候选顺序：先 Windows 常见中文字体，
// 再跨平台常见中文字体（Noto CJK 的 CFF 版本会被解析器跳过，不影响后续候选），
// 最后才使用内嵌 Noto Sans SC。
var genericFontFiles = []string{
	"msyh.ttc", "msyhbd.ttc", "simsun.ttc", "simhei.ttf",
	"NotoSansSC-VF.ttf", "NotoSansSC-Regular.ttf", "NotoSansSC-Regular.otf",
	"NotoSansCJK-Regular.ttc", "NotoSansCJKsc-Regular.otf",
	"wqy-zenhei.ttc", "wqy-microhei.ttc",
	"DroidSansFallbackFull.ttf", "DroidSansFallback.ttf",
	"SourceHanSansSC-Regular.otf", "SourceHanSansCN-Regular.otf",
}

var (
	// fontPlatformDirsOverride 仅测试使用；非 nil 时替代平台默认字体目录（可为空切片）。
	fontPlatformDirsOverride []string

	fontDiscoveryMu    sync.Mutex
	fontChoiceCache    = map[string]*fontChoice{}
	fontDirIndexMu     sync.Mutex
	fontDirIndexByPath = map[string]map[string]string{}
)

// resetFontDiscoveryCache 清空字体发现缓存，供测试在改变环境变量/字体目录后使用。
func resetFontDiscoveryCache() {
	fontDiscoveryMu.Lock()
	fontChoiceCache = map[string]*fontChoice{}
	fontDiscoveryMu.Unlock()
	fontDirIndexMu.Lock()
	fontDirIndexByPath = map[string]map[string]string{}
	fontDirIndexMu.Unlock()
}

// embeddedFontEnabled 报告是否允许使用随包内嵌字体。
func embeddedFontEnabled() bool {
	return embeddedFontAvailable() && strings.TrimSpace(os.Getenv(envDisableEmbedded)) != "1"
}

// platformFontDirs 返回当前平台的系统字体目录，对应参考实现的字体发现规则。
func platformFontDirs() []string {
	if fontPlatformDirsOverride != nil {
		return fontPlatformDirsOverride
	}
	dirs := make([]string, 0, 4)
	switch runtime.GOOS {
	case "windows":
		windir := os.Getenv("WINDIR")
		if windir == "" {
			windir = "C:\\Windows"
		}
		dirs = append(dirs, filepath.Join(windir, "Fonts"))
		if local := os.Getenv("LOCALAPPDATA"); local != "" {
			dirs = append(dirs, filepath.Join(local, "Microsoft", "Windows", "Fonts"))
		}
	case "darwin":
		dirs = append(dirs, "/System/Library/Fonts", "/Library/Fonts")
		if home, err := os.UserHomeDir(); err == nil {
			dirs = append(dirs, filepath.Join(home, "Library", "Fonts"))
		}
	default:
		dirs = append(dirs, "/usr/share/fonts", "/usr/local/share/fonts")
		if data := os.Getenv("XDG_DATA_HOME"); data != "" {
			dirs = append(dirs, filepath.Join(data, "fonts"))
		}
		if home, err := os.UserHomeDir(); err == nil {
			dirs = append(dirs, filepath.Join(home, ".local", "share", "fonts"))
		}
	}
	return dirs
}

// fontSearchDirs 返回按优先级排列的字体搜索目录：MINISCADA_MGP_FONT_DIR 最先，
// 然后平台系统字体目录。重复项只保留一次。
func fontSearchDirs() []string {
	dirs := make([]string, 0, 6)
	seen := map[string]bool{}
	add := func(dir string) {
		dir = strings.TrimSpace(dir)
		if dir == "" {
			return
		}
		key := filepath.Clean(dir)
		if seen[key] {
			return
		}
		seen[key] = true
		dirs = append(dirs, key)
	}
	add(os.Getenv(envFontDir))
	for _, dir := range platformFontDirs() {
		add(dir)
	}
	return dirs
}

// findFontFile 按文件名在搜索目录中查找字体文件：先查目录顶层，再（非 Windows）
// 递归索引子目录，因为 Linux 发行版通常把字体放在 /usr/share/fonts/<子目录>/ 下。
func findFontFile(name string) (string, bool) {
	dirs := fontSearchDirs()
	for _, dir := range dirs {
		candidate := filepath.Join(dir, name)
		if fileExists(candidate) {
			return candidate, true
		}
	}
	if runtime.GOOS == "windows" {
		// Windows 字体目录是扁平的，递归扫描几万个文件的收益很低。
		return "", false
	}
	for _, dir := range dirs {
		if path, ok := lookupFontInTree(dir, name); ok {
			return path, true
		}
	}
	return "", false
}

// lookupFontInTree 在目录树中按文件名（大小写不敏感）查一次并缓存索引。
func lookupFontInTree(dir, name string) (string, bool) {
	fontDirIndexMu.Lock()
	index, ok := fontDirIndexByPath[dir]
	if !ok {
		index = map[string]string{}
		_ = filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
			if err != nil {
				if entry != nil && entry.IsDir() {
					return fs.SkipDir
				}
				return nil
			}
			if entry.IsDir() {
				return nil
			}
			key := strings.ToLower(entry.Name())
			if _, exists := index[key]; !exists {
				index[key] = path
			}
			return nil
		})
		fontDirIndexByPath[dir] = index
	}
	path, found := index[strings.ToLower(name)]
	fontDirIndexMu.Unlock()
	return path, found
}

// fontFileNameForFamily 返回请求字体族在指定样式下的首选字体文件名。
// 第二个返回值表示是否命中参考实现的选择表（未命中时旧行为是按微软雅黑处理）。
func fontFileNameForFamily(family string, style int) (string, bool) {
	key := stringsLower(removeSpaces(family))
	names, known := windowsFontOptions[key]
	if !known {
		return "msyh.ttc", false
	}
	index := 0
	if style&1 != 0 {
		index++
	}
	if style&2 != 0 {
		index += 2
	}
	return names[index], true
}

// primaryCandidateNames 返回首选字体的候选文件名（按优先级），以及请求字体族
// 对应的原始文件名（用于判断是否精确命中）。
func primaryCandidateNames(family string, style int) ([]string, string, bool) {
	requested, known := fontFileNameForFamily(family, style)
	candidates := make([]string, 0, len(genericFontFiles)+3)
	seen := map[string]bool{}
	add := func(name string) {
		if name == "" || seen[name] {
			return
		}
		seen[name] = true
		candidates = append(candidates, name)
	}
	if known {
		add(requested)
		// 保留旧实现的回退顺序：请求字体缺失时先试宋体，再试微软雅黑。
		add("simsun.ttc")
		add("simsunb.ttf")
	}
	for _, name := range genericFontFiles {
		add(name)
	}
	if known {
		return candidates, requested, true
	}
	return candidates, "", false
}

// resolveFallbackFont 选择逐字回退字体：Windows 上保持原有 simsun 回退行为，
// 其他平台在系统字体缺失时回退到内嵌 Noto Sans SC。
func resolveFallbackFont(primary *fontFile, primaryPath string, primaryEmbedded bool) (*fontFile, string, bool) {
	for _, name := range []string{"simsun.ttc", "simsunb.ttf", "msyh.ttc"} {
		path, ok := findFontFile(name)
		if !ok {
			continue
		}
		font, err := loadFont(path)
		if err != nil {
			continue
		}
		return font, path, false
	}
	if embeddedFontEnabled() {
		if font, err := loadEmbeddedFont(); err == nil {
			return font, embeddedFontPath, true
		}
	}
	return primary, primaryPath, primaryEmbedded
}

// fontChoiceCacheKey 把字体族、样式与字体相关环境变量一起编码，环境变化时重新发现。
func fontChoiceCacheKey(family string, style int) string {
	return fmt.Sprintf("%s|%d|%s|%s|%s|%v",
		family, style,
		os.Getenv(envFontFile),
		os.Getenv(envFontDir),
		os.Getenv(envDisableEmbedded),
		fontPlatformDirsOverride,
	)
}

// chooseFont 对应 static_render._fonts(family, style, size) 的字体选择：
// 依次尝试 MINISCADA_MGP_FONT、环境目录/平台系统字体、随包内嵌 Noto Sans SC；
// 都不可用时返回明确错误（不会静默使用缺字字体）。
func chooseFont(family string, style int) (*fontChoice, error) {
	key := fontChoiceCacheKey(family, style)
	fontDiscoveryMu.Lock()
	choice, ok := fontChoiceCache[key]
	fontDiscoveryMu.Unlock()
	if ok {
		return choice, nil
	}
	choice, err := resolveFontChoice(family, style)
	if err != nil {
		return nil, err
	}
	fontDiscoveryMu.Lock()
	fontChoiceCache[key] = choice
	fontDiscoveryMu.Unlock()
	return choice, nil
}

func resolveFontChoice(family string, style int) (*fontChoice, error) {
	// 1. 显式指定单字体文件：配置错误必须报错，不能悄悄退回其他字体。
	if explicit := strings.TrimSpace(os.Getenv(envFontFile)); explicit != "" {
		font, err := loadFont(explicit)
		if err != nil {
			return nil, fmt.Errorf("MINISCADA_MGP_FONT 指定的字体不可用：%s：%w", explicit, err)
		}
		fallback, fallbackPath, fallbackEmbedded := resolveFallbackFont(font, explicit, false)
		return &fontChoice{
			primary:          font,
			fallback:         fallback,
			exact:            true,
			primaryPath:      explicit,
			primaryEmbedded:  false,
			fallbackPath:     fallbackPath,
			fallbackEmbedded: fallbackEmbedded,
			requestedFamily:  family,
		}, nil
	}

	// 2. 环境目录与平台系统字体（保留 msyh/simsun/simhei/verdana/arial/tahoma 选择表）。
	candidates, requested, known := primaryCandidateNames(family, style)
	skipped := make([]string, 0)
	for _, name := range candidates {
		path, ok := findFontFile(name)
		if !ok {
			continue
		}
		font, err := loadFont(path)
		if err != nil {
			// 例如 Noto CJK 的 CFF 轮廓字体：解析器只支持 glyf，跳过并继续候选。
			skipped = append(skipped, fmt.Sprintf("%s（%v）", path, err))
			continue
		}
		exact := known && strings.EqualFold(filepath.Base(path), requested)
		fallback, fallbackPath, fallbackEmbedded := resolveFallbackFont(font, path, false)
		return &fontChoice{
			primary:          font,
			fallback:         fallback,
			exact:            exact,
			primaryPath:      path,
			primaryEmbedded:  false,
			fallbackPath:     fallbackPath,
			fallbackEmbedded: fallbackEmbedded,
			requestedFamily:  family,
		}, nil
	}

	// 3. 随包内嵌 Noto Sans SC：系统字体缺失时的最终回退，保证 Linux 等环境可离线渲染。
	if embeddedFontEnabled() {
		font, err := loadEmbeddedFont()
		if err != nil {
			return nil, err
		}
		return &fontChoice{
			primary:          font,
			fallback:         font,
			exact:            true,
			primaryPath:      embeddedFontPath,
			primaryEmbedded:  true,
			fallbackPath:     embeddedFontPath,
			fallbackEmbedded: true,
			requestedFamily:  family,
		}, nil
	}

	// 4. 明确报错：包含候选字体、搜索目录与禁用内嵌字体的原因。
	dirs := fontSearchDirs()
	reason := ""
	if !embeddedFontEnabled() {
		reason = fmt.Sprintf("（内嵌字体已通过 %s=1 禁用）", envDisableEmbedded)
	}
	skippedText := ""
	if len(skipped) > 0 {
		skippedText = fmt.Sprintf("；已跳过无法解析的候选：%s", strings.Join(skipped, "、"))
	}
	return nil, fmt.Errorf(
		"缺少可用中文字体：字体族「%s」样式 %d 无可用字体文件；候选字体：%s；已检查目录：%s%s%s；请安装中文字体，或用 %s / %s 指定字体文件/目录",
		family, style, strings.Join(candidates, "、"), strings.Join(dirs, "、"), reason, skippedText, envFontFile, envFontDir,
	)
}
