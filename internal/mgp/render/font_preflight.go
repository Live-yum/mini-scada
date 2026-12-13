package render

import (
	"fmt"
	"os"
	"sort"
	"strings"

	"mini-scada/internal/mgp/geom"
)

// MINISCADA_MGP_ALLOW_MISSING_GLYPHS=1 把缺字/缺字体降级为告警（高风险：预览会出现
// 缺字或空白，只用于排障，不应在生产导入链路开启）。
const envAllowMissingGlyphs = "MINISCADA_MGP_ALLOW_MISSING_GLYPHS"

const (
	// maxPreflightObjects / maxPreflightDepth 防止异常图纸让预检无限展开。
	maxPreflightObjects = 200000
	maxPreflightDepth   = 16
)

// FontUsage 记录某个字体族+样式实际解析到的字体文件与来源，供预检报告与验收记录使用。
type FontUsage struct {
	Family           string
	Style            int
	PrimaryPath      string
	PrimarySHA256    string
	PrimaryEmbedded  bool
	PrimaryExact     bool
	FallbackPath     string
	FallbackSHA256   string
	FallbackEmbedded bool
	// ObjectIDs 是使用该字体族的图元 ID（按出现顺序，去重）。
	ObjectIDs []string
}

// FontPreflightReport 是渲染前字体/字形预检结果。Fonts 描述实际使用的字体文件
// （含 SHA-256、是否内嵌、是否回退），Warnings 是应写入渲染告警的说明文字。
type FontPreflightReport struct {
	Fonts         []FontUsage
	Warnings      []string
	MissingFonts  []string
	MissingGlyphs []string
	ObjectIDs     []string
}

// FontPreflightError 描述字体预检失败，包含候选字体（在 Reason 中）、缺失字符与
// 受影响对象 ID，便于定位“生成缺字背景”的根因。
type FontPreflightError struct {
	Reasons       []string
	CandidateDirs []string
	MissingFonts  []string
	MissingGlyphs []string
	ObjectIDs     []string
}

func (e *FontPreflightError) Error() string {
	return strings.Join(e.Reasons, "；")
}

// allowMissingGlyphs 报告是否允许把缺字降级为告警。
func allowMissingGlyphs() bool {
	return strings.TrimSpace(os.Getenv(envAllowMissingGlyphs)) == "1"
}

// preflightTextObject 是从 graph 中提取出的待渲染文字图元。
type preflightTextObject struct {
	id     string
	family string
	style  int
	text   string
}

// collectPreflightTextObjects 遍历文字（31）、按钮（34）与组合（33）子图元，
// 提取字体族/样式/文字，与 paintOne/paintTextObject 的取值方式保持一致。
func collectPreflightTextObjects(graph map[string]any) []preflightTextObject {
	out := make([]preflightTextObject, 0, 64)
	var walk func(objects []any, depth int)
	walk = func(objects []any, depth int) {
		if depth > maxPreflightDepth || len(out) > maxPreflightObjects {
			return
		}
		for _, item := range objects {
			object := mapValue(item)
			if object == nil || !visible(object) {
				continue
			}
			kind, ok := intValue(object["type"])
			if !ok {
				continue
			}
			switch kind {
			case 33:
				// 统一路径模式下 paintOne 直接跳过组合内容，预检保持一致。
				if getInt(object, "assembly_mode", 0) != 0 {
					continue
				}
				walk(getList(object, "children"), depth+1)
			case 31:
				text := geom.Decode(object["content"])
				if text == "" {
					continue
				}
				if size, ok := floatValue(object["font_size"]); !ok || !(size > 0 && size <= 1000) {
					continue
				}
				out = append(out, preflightTextObject{
					id:     identText(object),
					family: geom.Decode(object["font_name"]),
					style:  getInt(object, "font_style", 0),
					text:   text,
				})
			case 34:
				states := getList(object, "states")
				if len(states) == 0 {
					continue
				}
				state := mapValue(states[0])
				if state == nil {
					continue
				}
				text := geom.Decode(state["text"])
				if text == "" {
					continue
				}
				size := getFloat(state, "font_size", 12) * 4 / 3
				if !(size > 0 && size <= 1000) {
					continue
				}
				family := geom.Decode(state["font"])
				if family == "" {
					family = "Verdana"
				}
				out = append(out, preflightTextObject{
					id:     identText(object),
					family: family,
					style:  getInt(state, "font_style", 0),
					text:   text,
				})
			}
		}
	}
	walk(listValue(graph["objects"]), 0)
	return out
}

// missingRunes 返回 primary 与 fallback 都没有字形的字符（控制字符不参与判断，
// splitRuns 会告警并跳过它们）。结果按码点升序去重。
func missingRunes(choice *fontChoice, text string) []rune {
	seen := map[rune]bool{}
	out := make([]rune, 0)
	for _, char := range text {
		if char < 32 {
			continue
		}
		if choice.primary.hasGlyph(char) || choice.fallback.hasGlyph(char) {
			continue
		}
		if seen[char] {
			continue
		}
		seen[char] = true
		out = append(out, char)
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out
}

// fallbackRunes 返回需要用到 fallback 字体绘制的字符（primary 缺字但 fallback 有）。
func fallbackRunes(choice *fontChoice, text string) []rune {
	seen := map[rune]bool{}
	out := make([]rune, 0)
	for _, char := range text {
		if char < 32 || choice.primary.hasGlyph(char) || !choice.fallback.hasGlyph(char) {
			continue
		}
		if seen[char] {
			continue
		}
		seen[char] = true
		out = append(out, char)
	}
	return out
}

func formatRune(char rune) string {
	return fmt.Sprintf("U+%04X「%c」", char, char)
}

func addObjectID(ids []string, seen map[string]bool, id string) []string {
	if seen[id] {
		return ids
	}
	seen[id] = true
	return append(ids, id)
}

// fontUsageKey 是字体族+样式在报告中的去重键。
func fontUsageKey(family string, style int) string {
	return fmt.Sprintf("%s|%d", family, style)
}

// PreflightFontsReport 在渲染前遍历文字/按钮/组合子图元，解析字体族与样式并检查
// 每个字符是否有字形；返回实际字体文件、SHA-256、是否内嵌/回退等信息。
//
// 缺关键字体或缺字形默认返回 error（阻止生成缺字背景）；设置
// MINISCADA_MGP_ALLOW_MISSING_GLYPHS=1 时降级为 Warnings（高风险，仅测试/排障）。
func PreflightFontsReport(graph map[string]any) (FontPreflightReport, error) {
	report := FontPreflightReport{}
	objects := collectPreflightTextObjects(graph)
	if len(objects) == 0 {
		return report, nil
	}

	type usageRecord struct {
		index int
		ids   []string
		seen  map[string]bool
	}
	usages := make([]FontUsage, 0, 4)
	usageIndex := map[string]*usageRecord{}
	usedFallback := map[string]bool{}

	type fontError struct {
		family string
		text   string
		ids    []string
		seen   map[string]bool
	}
	fontErrors := make([]fontError, 0)
	fontErrorIndex := map[string]int{}

	glyphObjects := map[rune][]string{}
	glyphSeen := map[rune]map[string]bool{}
	allObjectIDs := make([]string, 0)
	allObjectSeen := map[string]bool{}

	for _, object := range objects {
		allObjectIDs = addObjectID(allObjectIDs, allObjectSeen, object.id)
		choice, err := chooseFont(object.family, object.style)
		if err != nil {
			key := fontUsageKey(object.family, object.style)
			index, ok := fontErrorIndex[key]
			if !ok {
				index = len(fontErrors)
				fontErrorIndex[key] = index
				fontErrors = append(fontErrors, fontError{
					family: object.family,
					text:   err.Error(),
					seen:   map[string]bool{},
				})
			}
			fontErrors[index].ids = addObjectID(fontErrors[index].ids, fontErrors[index].seen, object.id)
			continue
		}
		key := fontUsageKey(object.family, object.style)
		record, ok := usageIndex[key]
		if !ok {
			record = &usageRecord{index: len(usages), seen: map[string]bool{}}
			usageIndex[key] = record
			usages = append(usages, FontUsage{
				Family:           object.family,
				Style:            object.style,
				PrimaryPath:      choice.primaryPath,
				PrimarySHA256:    choice.primary.digestHex(),
				PrimaryEmbedded:  choice.primaryEmbedded,
				PrimaryExact:     choice.exact,
				FallbackPath:     choice.fallbackPath,
				FallbackSHA256:   choice.fallback.digestHex(),
				FallbackEmbedded: choice.fallbackEmbedded,
			})
		}
		usages[record.index].ObjectIDs = addObjectID(usages[record.index].ObjectIDs, record.seen, object.id)

		if choice.fallback != choice.primary && len(fallbackRunes(choice, object.text)) > 0 {
			usedFallback[key] = true
		}
		for _, char := range missingRunes(choice, object.text) {
			if glyphSeen[char] == nil {
				glyphSeen[char] = map[string]bool{}
			}
			glyphObjects[char] = addObjectID(glyphObjects[char], glyphSeen[char], object.id)
		}
	}

	report.Fonts = usages
	report.ObjectIDs = allObjectIDs

	detailWarnings := make([]string, 0)
	// 缺少字体：错误信息直接复用 chooseFont 的候选字体/搜索目录说明。
	for _, item := range fontErrors {
		report.MissingFonts = append(report.MissingFonts, item.family)
		for _, id := range item.ids {
			report.ObjectIDs = addObjectID(report.ObjectIDs, allObjectSeen, id)
		}
		detailWarnings = append(detailWarnings, fmt.Sprintf(
			"字体预检：字体族「%s」无可用字体（影响图元 ID：%s）：%s",
			item.family, strings.Join(item.ids, ", "), item.text,
		))
	}

	// 缺字：错误信息包含缺失字符、已尝试字体与受影响图元 ID。
	missingRunesSorted := make([]rune, 0, len(glyphObjects))
	for char := range glyphObjects {
		missingRunesSorted = append(missingRunesSorted, char)
	}
	sort.Slice(missingRunesSorted, func(i, j int) bool { return missingRunesSorted[i] < missingRunesSorted[j] })
	for _, char := range missingRunesSorted {
		ids := glyphObjects[char]
		report.MissingGlyphs = append(report.MissingGlyphs, formatRune(char))
		for _, id := range ids {
			report.ObjectIDs = addObjectID(report.ObjectIDs, allObjectSeen, id)
		}
		detailWarnings = append(detailWarnings, fmt.Sprintf(
			"字体预检：缺字 %s（影响图元 ID：%s）", formatRune(char), strings.Join(ids, ", "),
		))
	}

	if len(fontErrors) > 0 || len(glyphObjects) > 0 {
		reasons := make([]string, 0, 2)
		if len(fontErrors) > 0 {
			parts := make([]string, 0, len(fontErrors))
			for _, item := range fontErrors {
				parts = append(parts, fmt.Sprintf(
					"字体族「%s」不可用（图元 ID：%s）：%s",
					item.family, strings.Join(item.ids, ", "), item.text,
				))
			}
			reasons = append(reasons, "字体预检失败：缺少可用字体："+strings.Join(parts, "；"))
		}
		if len(glyphObjects) > 0 {
			parts := make([]string, 0, len(missingRunesSorted))
			fontSummary := make([]string, 0, len(usages))
			for _, usage := range usages {
				fontSummary = append(fontSummary, fmt.Sprintf(
					"%s（%s，sha256=%s）", usage.Family, usage.PrimaryPath, usage.PrimarySHA256,
				))
				if usage.FallbackPath != usage.PrimaryPath {
					fontSummary = append(fontSummary, fmt.Sprintf(
						"%s 回退（%s，sha256=%s）", usage.Family, usage.FallbackPath, usage.FallbackSHA256,
					))
				}
			}
			for _, char := range missingRunesSorted {
				parts = append(parts, fmt.Sprintf("%s（图元 ID：%s）", formatRune(char), strings.Join(glyphObjects[char], ", ")))
			}
			reasons = append(reasons, fmt.Sprintf(
				"字体预检失败：字体缺字：%s；已尝试字体：%s",
				strings.Join(parts, "；"), strings.Join(fontSummary, "；"),
			))
		}
		if !allowMissingGlyphs() {
			report.Warnings = append(report.Warnings, reasons...)
			return report, &FontPreflightError{
				Reasons:       reasons,
				CandidateDirs: fontSearchDirs(),
				MissingFonts:  report.MissingFonts,
				MissingGlyphs: report.MissingGlyphs,
				ObjectIDs:     report.ObjectIDs,
			}
		}
		// 允许缺字：降级为告警，明确标注高风险。
		report.Warnings = append(report.Warnings, detailWarnings...)
		reasons = append(reasons, fmt.Sprintf(
			"（已设置 %s=1，缺字降级为告警；预览会出现缺字或空白，禁止在生产导入链路开启）",
			envAllowMissingGlyphs,
		))
		report.Warnings = append(report.Warnings, "字体预检降级为告警："+strings.Join(reasons, "；"))
	}

	// 实际字体来源说明：只有出现回退/内嵌时才输出，避免 Windows 精确命中时产生噪声。
	if explicit := strings.TrimSpace(os.Getenv(envFontFile)); explicit != "" && len(usages) > 0 {
		if font, err := loadFont(explicit); err == nil {
			report.Warnings = append(report.Warnings, fmt.Sprintf(
				"字体来源：已由 %s 强制指定 %s（sha256=%s），所有字体族共用",
				envFontFile, explicit, font.digestHex(),
			))
		}
	}
	for _, usage := range usages {
		if usage.PrimaryEmbedded {
			report.Warnings = append(report.Warnings, fmt.Sprintf(
				"字体回退：字体族「%s」无可用系统字体，使用内嵌 %s（文件 %s，sha256=%s，许可证 %s）",
				usage.Family, embeddedFontVendor, usage.PrimaryPath, usage.PrimarySHA256, embeddedFontLicense,
			))
		} else if !usage.PrimaryExact {
			// 系统字体替换沿用 text.go 既有的逐图元告警（“部分字体不可用，使用系统回退字体”），
			// 这里只在报告中记录实际文件/摘要，避免与参考实现的 diagnostics 产生重复条目。
			_ = usage
		}
		if usage.FallbackEmbedded && usedFallback[fontUsageKey(usage.Family, usage.Style)] {
			report.Warnings = append(report.Warnings, fmt.Sprintf(
				"字体回退：字体族「%s」部分字符使用内嵌 %s（文件 %s，sha256=%s，许可证 %s）",
				usage.Family, embeddedFontVendor, usage.FallbackPath, usage.FallbackSHA256, embeddedFontLicense,
			))
		}
	}
	return report, nil
}

// PreflightFonts 是只需要错误结果的便捷入口：缺字体或缺字形时返回 error，
// 设置 MINISCADA_MGP_ALLOW_MISSING_GLYPHS=1 时降级为告警并返回 nil。
func PreflightFonts(graph map[string]any) error {
	_, err := PreflightFontsReport(graph)
	return err
}
