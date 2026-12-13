// Package convert 把已解析的 MGP 画面模型转换为 HT 8.1 DataModel，并生成
// PNG 一致版模型。对应 Python 参考实现 mgp_convert/ht_export.py 与
// mgp_convert/ht_exact_overlay.py；不读取外链、不执行画面脚本。
package convert

import (
	"context"
	"errors"
	"fmt"
	"math"
	"sort"
	"strings"

	"mini-scada/internal/mgp/geom"
)

// htVersion 是参考实现写出的 HT DataModel 版本。
const htVersion = "8.1.3"

// supportedKinds 是 export_ht_model 会生成可编辑对象的图元类型。
var supportedKinds = map[int]bool{
	22: true, 23: true, 24: true, 25: true, 26: true, 27: true,
	29: true, 31: true, 32: true, 33: true, 34: true, 35: true,
	40: true, 41: true,
}

// degToRad 与 CPython math.radians 的常量计算保持一致：先取 double 精度的
// π，再除以 180，最后与角度相乘。
var degToRad = float64(math.Pi) / 180.0

func radians(degrees float64) float64 { return degrees * degToRad }

// exporter 在一次导出中维护记录、对象 ID 与未转换项报告。
type exporter struct {
	records        []any
	nextID         int
	reasons        map[string][]string
	order          []string
	diagnostics    []Diagnostic
	diagnosticKeys map[string]bool
	current        *sourceObject
}

// ExportHT 对应 export_ht_model：返回 HT DataModel 与缺失/近似报告列表。
func ExportHT(graph map[string]any) (map[string]any, []string, error) {
	return ExportHTContext(context.Background(), graph)
}

// ExportHTContext 在对象转换循环中检查取消信号。
func ExportHTContext(ctx context.Context, graph map[string]any) (map[string]any, []string, error) {
	model, warnings, _, err := ExportHTDetailedContext(ctx, graph)
	return model, warnings, err
}

// ExportHTDetailedContext retains each warning's source object and nested path.
// The legacy summary remains available for reference comparisons; diagnostics
// must be used when importing so a report never truncates the affected objects.
func ExportHTDetailedContext(ctx context.Context, graph map[string]any) (map[string]any, []string, []Diagnostic, error) {
	e := &exporter{nextID: 1, reasons: map[string][]string{}, diagnosticKeys: map[string]bool{}}
	model, warnings, err := e.export(ctx, graph)
	return model, warnings, e.diagnostics, err
}

func (e *exporter) export(ctx context.Context, graph map[string]any) (map[string]any, []string, error) {
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}

	for _, issue := range stringList(graph["source_issues"]) {
		e.note(issue, "-")
	}
	for _, issue := range stringList(graph["errors"]) {
		e.note("源文件解析不完整："+issue, "-")
	}
	if !numericEqual(graph["parsed"], graph["expected"]) {
		e.note("源文件对象未全部解析", "-")
	}
	templateName := graph["template_name"]
	if pyTruthy(templateName) {
		e.note("页面模板未合并", "-")
	}
	e.note("HT 数据模型未在目标 HT 项目中导入校验", "-")

	backgroundRaw, err := mustProp(graph, "background")
	if err != nil {
		return nil, nil, err
	}
	background, ok := backgroundRaw.(map[string]any)
	if !ok {
		return nil, nil, fmt.Errorf("background 不是对象")
	}
	if !pyTruthy(background["filled"]) || !intEquals(background["brush_type"], 0) {
		e.note("画布背景采用近似纯色", "-")
	}
	widthRaw, err := mustNum(graph, "width")
	if err != nil {
		return nil, nil, err
	}
	heightRaw, err := mustNum(graph, "height")
	if err != nil {
		return nil, nil, err
	}
	startColorRaw, err := mustProp(background, "start_color")
	if err != nil {
		return nil, nil, err
	}
	startColor, err := colorValue(startColorRaw)
	if err != nil {
		return nil, nil, err
	}
	e.add("ht.Node", map[string]any{
		"position": map[string]any{"x": widthRaw / 2, "y": heightRaw / 2},
		"width":    graph["width"],
		"height":   graph["height"],
		"name":     "MGP 页面背景",
	}, map[string]any{
		"shape":              "rect",
		"shape.background":   cssColor(startColor),
		"shape.border.width": 0,
	}, 0, nil)

	objectsRaw, err := mustProp(graph, "objects")
	if err != nil {
		return nil, nil, err
	}
	objects, err := objectList(objectsRaw)
	if err != nil {
		return nil, nil, err
	}
	// Keep the original index before sorting: paths refer to analyze.objects,
	// not a transient render order, and remain stable when levels are edited.
	type sourceEntry struct {
		object map[string]any
		path   string
	}
	ordered := make([]sourceEntry, len(objects))
	for i, object := range objects {
		ordered[i] = sourceEntry{object, fmt.Sprintf("objects/%d", i)}
	}
	blank := blankTemplate(templateName)
	sort.SliceStable(ordered, func(i, j int) bool {
		return sortKey(ordered[i].object, blank) < sortKey(ordered[j].object, blank)
	})
	for index, entry := range ordered {
		if index%64 == 0 {
			if err := ctx.Err(); err != nil {
				return nil, nil, err
			}
		}
		e.safeConvert(entry.object, 0, geom.Identity, nil, entry.path)
	}

	report := make([]string, 0, len(e.order))
	for _, message := range e.order {
		ids := e.reasons[message]
		if len(ids) == 0 {
			continue
		}
		shown := ids
		suffix := ""
		if len(shown) > 5 {
			shown = shown[:5]
			suffix = " 等"
		}
		report = append(report, fmt.Sprintf("%s：%d 项（ID %s%s）", message, len(ids), strings.Join(shown, ", "), suffix))
	}
	model := map[string]any{
		"v": htVersion,
		"p": map[string]any{
			"autoAdjustIndex":       true,
			"hierarchicalRendering": false,
		},
		"d": e.records,
	}
	if e.records == nil {
		model["d"] = []any{}
	}
	return model, report, nil
}

// note 对应参考实现的 note：同一消息下按标识去重，并保留首次出现的顺序。
func (e *exporter) note(message, ident string) {
	e.recordDiagnostic(message, ident)
	ids, seen := e.reasons[message]
	if !seen {
		e.order = append(e.order, message)
	}
	for _, item := range ids {
		if item == ident {
			return
		}
	}
	e.reasons[message] = append(ids, ident)
}

// add 对应参考实现的 add：追加一条 HT 记录并返回对象 ID。
func (e *exporter) add(class string, props map[string]any, styles map[string]any, parent int, object map[string]any) int {
	ident := e.nextID
	e.nextID++
	if props == nil {
		props = map[string]any{}
	}
	record := map[string]any{"c": class, "i": ident, "p": props}
	if parent != 0 {
		props["parent"] = map[string]any{"__i": parent}
	}
	if len(styles) > 0 {
		record["s"] = styles
	}
	if object != nil {
		attributes := map[string]any{
			"mgp.id":   object["id"],
			"mgp.type": object["type"],
		}
		record["a"] = attributes
		if class == "ht.Text" && intEquals(object["type"], 31) {
			layout := map[string]any{}
			for _, field := range []string{"auto_scale", "format_flags", "scale_ratio", "font_unit", "font_style", "auto_size", "horizontal", "vertical", "trimming"} {
				if value, ok := object[field]; ok {
					layout[field] = value
				}
			}
			attributes["mgp.textLayout"] = layout
			// The native HT style controls automatic wrapping; explicit CR/LF
			// remains in the text. Only map the evidenced horizontal auto-scale
			// case, and retain source metadata for unsupported cases.
			ratio, valid := numeric(object["scale_ratio"])
			autoScale, validAutoScale := numeric(object["auto_scale"])
			flags, validFlags := numeric(object["format_flags"])
			if validAutoScale && autoScale == 1 && validFlags && flags == 0 && valid && !math.IsNaN(ratio) && !math.IsInf(ratio, 0) && ratio > 0 && ratio <= 100 {
				if styles == nil {
					styles = map[string]any{}
					record["s"] = styles
				}
				styles["text.wrap"] = false
			}
		}
		if class == "ht.Data" && intEquals(object["type"], 33) && e.current != nil {
			attributes["mgp.symbol"] = mgpSymbolMetadata(object, e.current)
		}
		if e.current != nil {
			e.current.htObjectIDs = append(e.current.htObjectIDs, ident)
		}
	}
	e.records = append(e.records, record)
	return ident
}

func blankTemplate(value any) bool {
	switch v := value.(type) {
	case []byte:
		return len(v) == 0
	case string:
		return v == ""
	}
	return false
}

// sortKey 对应参考实现的 order()：空白模板下 level 为 0 的对象按 id 排序，
// 其余按 level 排序。
func sortKey(object map[string]any, blank bool) float64 {
	level, _ := numProp(object, "level", 0)
	if level == 0 && blank {
		id, _ := numProp(object, "id", 0)
		return id
	}
	return level
}

func intEquals(value any, expected int) bool {
	number, ok := integer(value)
	return ok && number == expected
}

// safeConvert 对应参考实现的 safe_convert：对象级异常只记录报告，不中断导出。
func (e *exporter) safeConvert(object map[string]any, parent int, matrix [6]float64, rootID *string, path string) {
	previous := e.current
	e.current = &sourceObject{object: object, path: path}
	defer func() { e.current = previous }()
	ident := "?"
	if rootID != nil {
		ident = *rootID
	} else if value, ok := object["id"]; ok {
		ident = pyStr(value)
	}
	// 单个对象的越界/畸形数据必须降级为对象级报告，不能让整个转换或
	// worker 子进程崩溃（导出入口也会接收手工修改的 golden JSON）。
	defer func() {
		if recovered := recover(); recovered != nil {
			e.note(fmt.Sprintf("对象转换失败：%v", recovered), ident)
		}
	}()
	if err := e.convert(object, parent, matrix, rootID); err != nil {
		e.note("对象转换失败："+err.Error(), ident)
	}
}

// convert 对应参考实现的 convert：把单个 MGP 图元转换为一条或多条 HT 记录。
func (e *exporter) convert(object map[string]any, parent int, matrix [6]float64, rootID *string) error {
	if rootID == nil {
		value := "?"
		if id, ok := object["id"]; ok {
			value = pyStr(id)
		}
		rootID = &value
	}
	warn := func(message string) { e.note(message, *rootID) }

	e.reportSourceBehavior(object, *rootID)
	if !boolProp(object, "visible", true) {
		warn("保存为不可见的对象未导出，设计态显示行为尚未校准")
		e.reportSkippedChildren(object, *rootID, 0)
		return nil
	}
	composed, err := geom.Matrix(object, matrix, warn)
	if err != nil {
		return err
	}
	matrix = composed

	kindRaw := object["type"]
	kind, kindOK := integer(kindRaw)
	if !kindOK {
		warn("类型 " + pyStr(kindRaw) + " 未转换为可编辑对象")
		return nil
	}
	if kind == 33 {
		if value, ok := numeric(object["assembly_mode"]); !ok || value != 0 {
			warn("组合统一路径模式未转换")
			e.reportSkippedChildren(object, *rootID, 0)
			return nil
		}
		if e.current != nil {
			e.current.groupBounds = sourceGroupBounds(object, matrix)
		}
		group := e.add("ht.Data", map[string]any{"name": "MGP 组合"}, nil, parent, object)
		children, err := childrenOf(object)
		if err != nil {
			return err
		}
		for index, child := range children {
			e.safeConvert(child, group, matrix, rootID, fmt.Sprintf("%s/children/%d", e.current.path, index))
		}
		return nil
	}
	if !supportedKinds[kind] {
		warn("类型 " + pyStr(kindRaw) + " 未转换为可编辑对象")
		return nil
	}

	if kind == 29 || kind == 35 || kind == 40 {
		points, err := pairPoints(object)
		if err != nil {
			return err
		}
		if len(points) < 2 || len(points) > 100000 {
			return errors.New("多点图元坐标无效")
		}
		closed := pyTruthy(object["closed"]) && len(points) > 2
		if kind == 35 {
			tension, err := numProp(object, "tension", 0.5)
			if err != nil {
				return err
			}
			curved, err := curvedPoints(points, tension, closed)
			if err != nil {
				return err
			}
			points = curved
			warn("曲线转换为可编辑折线，张力和显示尚未对照")
		}
		if kind == 40 {
			return e.convertPipe(object, parent, matrix, points, closed, warn)
		}
		return e.emitShape(parent, points, closed, nil, kind, matrix, object, warn)
	}

	points, err := geometryPoints(object)
	if err != nil {
		return err
	}
	closed := kind != 22 && kind != 26
	if kind == 41 {
		return e.convertBar(object, parent, matrix, points, warn)
	}
	if kind == 22 {
		if err := e.emitShape(parent, pairsFromFlat(points), false, nil, kind, matrix, object, warn); err != nil {
			return err
		}
		if boolProp(object, "need_frame", true) {
			arrows, err := arrowsOf(object)
			if err != nil {
				return err
			}
			sliced := everySecond(arrows)
			if len(sliced) != 2 || sliced[0] != 0 || sliced[1] != 0 {
				triangles := lineArrowTriangles(points, arrows, warn)
				penColor, err := penStartColor(object)
				if err != nil {
					return err
				}
				for _, triangle := range triangles {
					styles := map[string]any{"shape.background": penColor, "shape.border.width": 0}
					if err := e.emitShape(parent, triangle, true, styles, kind, matrix, object, warn); err != nil {
						return err
					}
				}
				if len(triangles) > 0 {
					warn("线段箭头已转换为三角形，HT效果尚未经逐图对照")
				}
			}
		}
		return nil
	}
	if kind == 29 || kind == 35 {
		return e.emitShape(parent, pairsFromFlat(points), closed, nil, kind, matrix, object, warn)
	}

	// kind 23-27/31/32/34 的几何用首尾两个角点（索引 0/1 与 4/5）。parse 只为
	// 这些类型写入 8 个坐标，但畸形 analyze JSON 可能只有 4 个（1 个点）；
	// 先检查长度，返回对象级错误（safeConvert 记为"对象转换失败"），而不是
	// 越界 panic 中断整个转换。
	if len(points) < 8 {
		return errors.New("坐标点数量不足")
	}
	x0, y0, x1, y1 := points[0], points[1], points[4], points[5]
	left, right := math.Min(x0, x1), math.Max(x0, x1)
	top, bottom := math.Min(y0, y1), math.Max(y0, y1)
	if kind == 23 {
		return e.emitShape(parent, pairsFromFlat(points), true, nil, kind, matrix, object, warn)
	}
	if kind == 24 {
		radius, err := mustNum(object, "radius")
		if err != nil {
			return err
		}
		if !finite(radius) || radius < 0 {
			return errors.New("圆角半径无效")
		}
		rx := math.Min(radius/2, (right-left)/2)
		ry := math.Min(radius/2, (bottom-top)/2)
		centers := [][3]float64{
			{left + rx, top + ry, 180},
			{right - rx, top + ry, 270},
			{right - rx, bottom - ry, 0},
			{left + rx, bottom - ry, 90},
		}
		fan := make([][2]float64, 0, len(centers)*9)
		for _, center := range centers {
			for i := 0; i < 9; i++ {
				angle := radians(center[2] + float64(i)*90/8)
				fan = append(fan, [2]float64{center[0] + rx*math.Cos(angle), center[1] + ry*math.Sin(angle)})
			}
		}
		if err := e.emitShape(parent, fan, true, nil, kind, matrix, object, warn); err != nil {
			return err
		}
		warn("圆角矩形转换为可编辑折线，尚未与原画面校准")
		return nil
	}
	if kind == 25 || kind == 26 || kind == 27 {
		cx := (left + right) / 2
		cy := (top + bottom) / 2
		rx := (right - left) / 2
		ry := (bottom - top) / 2
		start, end := 0.0, 360.0
		if kind != 25 {
			var err error
			if start, err = mustNum(object, "start_angle"); err != nil {
				return err
			}
			if end, err = mustNum(object, "end_angle"); err != nil {
				return err
			}
		}
		if !finite(start) || !finite(end) || math.Abs(start) > 360000 || math.Abs(end) > 360000 {
			return errors.New("弧角无效")
		}
		sweep := end - start
		if end < start {
			sweep += 360
		}
		sweep = math.Max(-360, math.Min(360, sweep))
		steps := int(math.Ceil(math.Abs(sweep) / 5))
		if steps < 2 {
			steps = 2
		}
		arc := make([][2]float64, 0, steps+1)
		for i := 0; i <= steps; i++ {
			angle := radians(start + sweep*float64(i)/float64(steps))
			arc = append(arc, [2]float64{cx + rx*math.Cos(angle), cy + ry*math.Sin(angle)})
		}
		closePath := kind != 26 || pyTruthy(object["closed"])
		if kind == 27 {
			arc = append([][2]float64{{cx, cy}}, arc...)
		}
		if kind == 26 {
			arrows, err := arrowsOf(object)
			if err != nil {
				return err
			}
			sliced := everySecond(arrows)
			if len(sliced) != 2 || sliced[0] != 0 || sliced[1] != 0 {
				warn("圆弧箭头未转换")
			}
		}
		if err := e.emitShape(parent, arc, closePath, nil, kind, matrix, object, warn); err != nil {
			return err
		}
		warn("椭圆或弧线转换为可编辑折线，尚未与原画面校准")
		return nil
	}

	return e.convertTextLike(object, parent, matrix, kind, left, right, top, bottom, warn)
}
