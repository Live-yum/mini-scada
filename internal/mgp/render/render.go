// Package render 移植 Python 转换器的 MGP 静态预览渲染（static_render.py、
// preview.py、gdiplus.py 的等效实现），把 analyze 结果渲染成 preview.png。
//
// 与参考实现的对应关系：
//   - render_png / _paint_one / _paint_shape / _fill_polygon / _stroke 逐段移植，
//     告警文案与报告格式保持一致；
//   - 图形栅格化按 Pillow ImageDraw 的整数规则实现（顶点截断、末行收尾、闭区间填充），
//     1 像素线使用 Pillow 的对称 DDA，粗线按线段四边形近似；
//   - 文字按字号/样式读取 C:\Windows\Fonts 下的 msyh.ttc/simsun.ttc 等 TrueType
//     轮廓，自行做抗锯齿栅格化；参考实现在 Windows 上对原生文字与路径渐变调用
//     GDI+（gdiplus.py），Go 侧 x64 调用约定无法用 syscall 传浮点参数，因此这部分
//     用纯 Go 实现，度量与原厂 GDI+ 存在差异（见 font.go 与测试报告）。
package render

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/png"
	"math"
	"sort"
	"strings"

	"mini-scada/internal/mgp/geom"
	"mini-scada/internal/mgp/internal/maputil"
)

// Options 控制渲染参数，对应 static_render.render_png 的关键字参数。
type Options struct {
	// Scale 是输出缩放倍数，参考实现默认 1，上限 4。
	Scale int
	// Preview 为真时即使存在未确认项也输出图片；为假时返回 IncompleteRendering。
	Preview bool
	// Watermark 为真时在预览图顶部绘制实验水印。
	Watermark bool
}

// IncompleteRendering 对应参考实现的严格模式异常，报告所有未确认项。
type IncompleteRendering struct {
	Reasons []string
}

func (e *IncompleteRendering) Error() string {
	return strings.Join(e.Reasons, "；")
}

// RenderPNG 对应 MGP.render_png(scale=1, watermark=False)：对 analyze 结果做
// 尽力渲染，返回 PNG 字节和未确认项报告。
func RenderPNG(graph map[string]any) ([]byte, []string, error) {
	return RenderWithOptions(graph, Options{Scale: 1, Preview: true})
}

// RenderPNGContext 对应 RenderPNG，支持取消。
func RenderPNGContext(ctx context.Context, graph map[string]any) ([]byte, []string, error) {
	return RenderWithOptionsContext(ctx, graph, Options{Scale: 1, Preview: true})
}

// RenderWithOptions 是带参数的渲染入口。
func RenderWithOptions(graph map[string]any, options Options) ([]byte, []string, error) {
	return renderPNGContext(context.Background(), graph, options)
}

// RenderWithOptionsContext 与 RenderWithOptions 相同，支持取消。
func RenderWithOptionsContext(ctx context.Context, graph map[string]any, options Options) ([]byte, []string, error) {
	return renderPNGContext(ctx, graph, options)
}

func renderPNGContext(ctx context.Context, graph map[string]any, options Options) ([]byte, []string, error) {
	width, widthOK := intValue(graph["width"])
	height, heightOK := intValue(graph["height"])
	if !widthOK || !heightOK {
		return nil, nil, fmt.Errorf("画布尺寸无效")
	}
	backgroundMap := mapValue(graph["background"])
	if backgroundMap == nil {
		return nil, nil, fmt.Errorf("背景颜色无效")
	}
	backgroundValues, _ := maputil.AsList(backgroundMap["start_color"])
	background, err := colorOf(backgroundValues)
	if err != nil {
		return nil, nil, fmt.Errorf("背景颜色无效")
	}
	objects := listValue(graph["objects"])
	templateName := ""
	if raw, ok := bytesValue(graph["template_name"]); ok {
		templateName = string(raw)
	}
	issues := make([]string, 0)
	for _, item := range listValue(graph["source_issues"]) {
		issues = append(issues, textOf(item))
	}
	errorsList := listValue(graph["errors"])
	for _, item := range errorsList {
		issues = append(issues, textOf(item))
	}
	if getInt(backgroundMap, "filled", 0) != 1 || getInt(backgroundMap, "brush_type", 0) != 0 {
		issues = append(issues, "画布背景不是已验证的纯色")
	}
	// 字体/字形预检：缺关键字体或缺字默认阻止生成缺字背景（除非显式允许降级）。
	if report, err := PreflightFontsReport(graph); err != nil {
		return nil, nil, err
	} else {
		issues = append(issues, report.Warnings...)
	}
	parsed, _ := intValue(graph["parsed"])
	expected, _ := intValue(graph["expected"])
	sourceComplete := parsed == expected && len(errorsList) == 0
	return renderPNG(ctx, width, height, background, objects, options, templateName, sourceComplete, issues)
}

func textOf(value any) string {
	if text, ok := stringValue(value); ok {
		return text
	}
	return fmt.Sprint(value)
}

// renderPNG 对应 static_render.render_png。
func renderPNG(
	ctx context.Context,
	width, height int,
	background color,
	objects []any,
	options Options,
	templateName string,
	sourceComplete bool,
	sourceIssues []string,
) ([]byte, []string, error) {
	scale := options.Scale
	if scale == 0 {
		scale = 1
	}
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	if width <= 0 || height <= 0 || width > 4096 || height > 4096 || scale <= 0 || scale > 4 || width*height*scale*scale > 50_000_000 {
		return nil, nil, fmt.Errorf("画布尺寸或缩放比例无效")
	}
	for _, value := range background {
		if value < 0 || value > 255 {
			return nil, nil, fmt.Errorf("背景颜色无效")
		}
	}
	reasons := newReasons()
	if !sourceComplete {
		reasons.add("源画面的图元未证明全部解析完成", "-")
	}
	for _, issue := range sourceIssues {
		reasons.add(issue, "-")
	}
	if templateName != "" {
		reasons.add("模板关联及外部资源尚未完整校验", "-")
	}
	if background[3] != 255 {
		reasons.add("背景透明度未实现", "-")
	}
	image := newCanvas(width*scale, height*scale, background)
	// 画布携带渲染上下文：对象循环、长多边形行、字形与图层合成都会检查
	// ctx.Err()，取消后尽快返回 context.Canceled 而不再写完 PNG。
	image.ctx = ctx
	blankTemplate := templateName == ""
	order := func(object map[string]any) int {
		level := getInt(object, "level", 0)
		if level == 0 && blankTemplate {
			return getInt(object, "id", 0)
		}
		return level
	}
	ordered := make([]map[string]any, 0, len(objects))
	for _, item := range objects {
		if object := mapValue(item); object != nil {
			ordered = append(ordered, object)
		}
	}
	stableSortBy(ordered, order)
	seenLevels := map[int]bool{}
	duplicate := false
	for _, object := range ordered {
		level := order(object)
		if seenLevels[level] {
			duplicate = true
		}
		seenLevels[level] = true
	}
	if duplicate {
		reasons.add("存在重复图层值，覆盖次序未经验证", "-")
	}
	for _, object := range ordered {
		if err := ctx.Err(); err != nil {
			return nil, nil, err
		}
		warning := newObjectWarnings(reasons, identText(object))
		if err := paintOne(image, object, float64(scale), warning, identity); err != nil {
			if ctxErr := ctx.Err(); ctxErr != nil {
				return nil, nil, ctxErr
			}
			warning("图元数据无法绘制：" + err.Error())
		}
	}
	report := reasons.report()
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	if len(report) > 0 && !options.Preview {
		return nil, report, &IncompleteRendering{Reasons: report}
	}
	if options.Preview && options.Watermark {
		drawWatermark(image, scale)
	}
	var buffer bytes.Buffer
	if err := png.Encode(&buffer, image.toImage()); err != nil {
		return nil, report, err
	}
	return buffer.Bytes(), report, nil
}

// stableSortBy 按 key 稳定排序，对应 Python 的 sorted(objects, key=order)。
// 原实现是 O(n²) 插入排序且每次比较都重新计算 key；这里改为 O(n·log n) 的
// 稳定排序，并预先计算每个元素的 key（与 Python 的 key 函数只调用一次一致）。
// 相等 key 保持输入顺序，输出次序语义不变。
func stableSortBy(values []map[string]any, key func(map[string]any) int) {
	if len(values) < 2 {
		return
	}
	type keyedObject struct {
		value map[string]any
		key   int
	}
	items := make([]keyedObject, len(values))
	for i, value := range values {
		items[i] = keyedObject{value: value, key: key(value)}
	}
	sort.SliceStable(items, func(i, j int) bool { return items[i].key < items[j].key })
	for i := range items {
		values[i] = items[i].value
	}
}

// paintOne 对应 static_render._paint_one。
func paintOne(image *canvas, object map[string]any, scale float64, warning warningFunc, parent [6]float64) error {
	if err := image.cancelErr(); err != nil {
		return err
	}
	kind, hasKind := intValue(object["type"])
	if len(getList(object, "dynamics")) > 0 || getInt(object, "animation_count", 0) != 0 ||
		len(anyBytes(object["event_code"])) != 0 || getInt(object, "blink", 0) != 0 || object["apc"] != nil {
		warning("动态、脚本、闪烁或 APC 状态未求值")
	}
	if len(getList(object, "interactions")) > 0 {
		warning("源交互未求值，静态预览不包含可执行交互")
	}
	if !visible(object) {
		warning("对象保存为不可见，已跳过；设计态显示行为尚未校准")
		return nil
	}
	matrix, err := objectMatrix(object, parent, warning)
	if err != nil {
		return err
	}
	if !hasKind {
		warning(fmt.Sprintf("未实现的图元类型 %v", object["type"]))
		return nil
	}
	switch kind {
	case 33:
		if getInt(object, "assembly_mode", 0) != 0 {
			warning("组合对象统一路径模式未实现")
			return nil
		}
		if len(getList(object, "features")) > 0 || len(getList(object, "schemes")) > 0 {
			warning("组合符号的动态关联或方案未求值")
		}
		warning("组合矩阵与子图元布局尚未经原软件图像对照")
		for _, item := range getList(object, "children") {
			child := mapValue(item)
			if child == nil {
				continue
			}
			childType := child["type"]
			childWarning := func(message string) {
				warning(fmt.Sprintf("组合子图元类型 %v：%s", childType, message))
			}
			if err := paintOne(image, child, scale, childWarning, matrix); err != nil {
				childWarning("数据无法绘制：" + err.Error())
			}
		}
		return nil
	case 40, 41:
		return paintExtra(image, object, scale, matrix, warning)
	case 24, 26, 27, 29, 35:
		return paintShape(image, object, scale, matrix, warning)
	}
	switch kind {
	case 22, 23, 25, 31, 32, 34:
	default:
		warning(fmt.Sprintf("未实现的图元类型 %d", kind))
		return nil
	}
	original, err := geom.Geometry(object)
	if err != nil {
		return err
	}
	if kind == 32 {
		return paintImage(image, object, original, matrix, scale, warning)
	}
	if kind == 22 || kind == 23 || kind == 25 {
		return paintStrokeShape(image, object, kind, original, scale, matrix, warning)
	}
	return paintTextObject(image, object, kind, original, scale, matrix, warning)
}

func visible(object map[string]any) bool {
	value, ok := object["visible"]
	if !ok || value == nil {
		return true
	}
	switch v := value.(type) {
	case int:
		return v != 0
	case int32:
		return v != 0
	case float64:
		return v != 0
	case bool:
		return v
	default:
		return true
	}
}

// identity 是参考实现的 IDENTITY 变换。
var identity = geom.Identity

// toImage 把 RGB 画布转换为 PNG 编码用的 RGBA 图像。
func (c *canvas) toImage() *image.RGBA {
	out := image.NewRGBA(image.Rect(0, 0, c.width, c.height))
	for i := 0; i < c.width*c.height; i++ {
		out.Pix[i*4] = c.pixels[i*3]
		out.Pix[i*4+1] = c.pixels[i*3+1]
		out.Pix[i*4+2] = c.pixels[i*3+2]
		out.Pix[i*4+3] = 255
	}
	return out
}

func anyBytes(value any) []byte {
	if value == nil {
		return nil
	}
	if raw, ok := bytesValue(value); ok {
		return raw
	}
	return nil
}

// maxInt 返回较大值。
func maxInt(values ...int) int {
	result := values[0]
	for _, value := range values[1:] {
		if value > result {
			result = value
		}
	}
	return result
}

func minInt(values ...int) int {
	result := values[0]
	for _, value := range values[1:] {
		if value < result {
			result = value
		}
	}
	return result
}

func absFloat(value float64) float64 { return math.Abs(value) }
