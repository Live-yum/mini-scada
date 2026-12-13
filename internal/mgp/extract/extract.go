// Package extract 从解析后的 MGP 画面模型提取候选测点与未解析项。
// 对应参考实现 converter/src/mgp_extract/tag_extract.py。
//
// 输入是 parse.Analyze 返回的 map[string]any（与 Python analyze_file 的 dict 同构）：
// u32→int、f32→float64、bytes→[]byte、列表→[]any、dict→map[string]any。参考 golden
// JSON 中的 bytes 被编码为 {"$b64": "..."}，golden.Load 会把它规范成 base64 字符串，
// 因此字段解码同时接受 []byte 与 base64 字符串（见 decodeText）。
package extract

import (
	"context"
	"encoding/base64"
	"math"
	"strconv"
	"strings"
	"unicode"

	"golang.org/x/text/encoding/simplifiedchinese"

	"mini-scada/internal/mgp/internal/maputil"
	"mini-scada/internal/mgp/parse"
)

// pointParameters 对应参考实现 _POINT_PARAMETERS，值是符号参数名（小写）。
var pointParameters = map[string]bool{
	"tag":        true,
	"sztag":      true,
	"tagname":    true,
	"tagname1":   true,
	"tagname2":   true,
	"strtagname": true,
	"ioname1":    true,
	"ioname2":    true,
}

// stripChars 对应 Python str.strip('\x00 \t\r\n')。
const stripChars = "\x00 \t\r\n"

// structureError 表示输入结构与 Python dict 同构假设不符。参考实现在这种情况下会
// 抛出 AttributeError/TypeError 等异常（extract_points 不捕获），Go 侧以 error 返回。
type structureError struct {
	message string
}

func (e *structureError) Error() string { return e.message }

// ExtractPoints 返回（带坐标的绑定、问题记录），坐标使用原画布像素。
//
// 绑定包括动态条件、已展开的点名模板，以及关联点位参数的符号属性赋值。
// source 记录来源，confidence 区分直接绑定与符号参数候选。
// 无法解析的表达式和几何信息记录为问题，不凭空生成点位。
// ExtractPoints 返回（带坐标的绑定、问题记录），坐标使用原画布像素。
func ExtractPoints(graph map[string]any) (points []any, issues []any, err error) {
	return ExtractPointsContext(context.Background(), graph)
}

// ExtractPointsContext 支持取消；在遍历顶层对象时检查取消信号。
func ExtractPointsContext(ctx context.Context, graph map[string]any) (points []any, issues []any, err error) {
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	return extractPoints(ctx, graph)
}

func extractPoints(ctx context.Context, graph map[string]any) (points []any, issues []any, err error) {
	if graph == nil {
		graph = map[string]any{}
	}
	extractor := &extractor{
		points: []any{},
		issues: []any{},
		seen:   map[dedupKey]map[string]any{},
		trig:   newTrigCache(),
	}
	defer func() {
		// 参考实现只捕获几何矩阵的 (ValueError, TypeError, OverflowError)；
		// 其它结构异常会向上抛出，这里转换为 error 而不是伪造成功。
		if recovered := recover(); recovered != nil {
			if failure, ok := recovered.(*structureError); ok {
				points, issues, err = nil, nil, failure
				return
			}
			panic(recovered)
		}
	}()
	extractor.width, _ = maputil.Float(graph["width"])
	extractor.height, _ = maputil.Float(graph["height"])
	objects, _ := maputil.AsList(graph["objects"])
	for index, item := range objects {
		if index%64 == 0 {
			if err := ctx.Err(); err != nil {
				return nil, nil, err
			}
		}
		object := objectValue(item)
		extractor.walk(object, parse.Identity, strconv.Itoa(index), "", false, nil, nil)
	}
	return extractor.points, extractor.issues, nil
}

type dedupKey struct {
	key  string
	name string
}

type objectKey struct {
	id       any
	category string
}

type extractor struct {
	width  float64
	height float64
	points []any
	issues []any
	// seen 对应参考实现的 seen 字典：键是（分组键, 点名），值是同一个候选点记录。
	seen map[dedupKey]map[string]any
	// trig 保存本次调用的 sin/cos 结果；放在实例上避免包级可变状态。
	trig *trigCache
}

// objectValue 返回 dict 型输入；对应参考实现直接对它调用 obj.get() 的行为。
func objectValue(value any) map[string]any {
	object, ok := maputil.AsMap(value)
	if !ok {
		panic(&structureError{message: "图元记录不是对象"})
	}
	return object
}

// listValue 对应 Python 的 value or []；非列表且非空时参考实现会抛异常。
func listValue(value any) []any {
	if value == nil {
		return nil
	}
	list, ok := maputil.AsList(value)
	if !ok {
		panic(&structureError{message: "集合字段不是列表"})
	}
	return list
}

// decodeText 对应参考实现 _s：
//
//	bytes -> bytes.decode('gbk', errors='replace').strip('\x00 \t\r\n')
//	其它  -> str(value or '').strip('\x00 \t\r\n')
//
// Go 侧 bytes 可能是 []byte（parse 输出），也可能是 golden 规范化后的 base64 字符串。
func decodeText(value any) string {
	switch typed := value.(type) {
	case nil:
		return ""
	case []byte:
		return stripText(decodeGBK(typed))
	case string:
		if raw, err := base64.StdEncoding.DecodeString(typed); err == nil {
			return stripText(decodeGBK(raw))
		}
		// 不是 golden 的 base64 表示时按普通字符串处理。
		return stripText(typed)
	}
	if number, ok := maputil.Int(value); ok {
		if number == 0 {
			return ""
		}
		return strconv.Itoa(number)
	}
	if number, ok := maputil.Float(value); ok {
		if number == 0 {
			return ""
		}
		return pyFloatString(number)
	}
	return ""
}

// stripText 对应 Python str.strip('\x00 \t\r\n')。
func stripText(text string) string {
	return strings.Trim(text, stripChars)
}

// decodeGBK 对应 bytes.decode('gbk', errors='replace')：非法字节替换为 U+FFFD。
func decodeGBK(raw []byte) string {
	if len(raw) == 0 {
		return ""
	}
	text, err := simplifiedchinese.GBK.NewDecoder().String(string(raw))
	if err != nil {
		return string(raw)
	}
	return text
}

// pyFloatString 对应 Python str(float)：整数值保留 ".0"。
func pyFloatString(value float64) string {
	text := strconv.FormatFloat(value, 'g', -1, 64)
	if !strings.ContainsAny(text, ".eEnN") {
		text += ".0"
	}
	return text
}

// hasReference 对应 _REF.search(name)：匹配 #\d+（\d 为 Unicode 十进制数字）。
func hasReference(name string) bool {
	runes := []rune(name)
	for index := 0; index < len(runes); index++ {
		if runes[index] != '#' {
			continue
		}
		next := index + 1
		for next < len(runes) && unicode.IsDigit(runes[next]) {
			next++
		}
		if next > index+1 {
			return true
		}
	}
	return false
}

// isNameRune 对应 Python 正则 [\w.$\-\[\]]（\w 为 Unicode 字母/数字/下划线）。
func isNameRune(value rune) bool {
	if value == '_' || value == '.' || value == '$' || value == '-' || value == '[' || value == ']' {
		return true
	}
	return unicode.IsLetter(value) || unicode.IsNumber(value)
}

// isName 对应 _NAME.fullmatch(name)：整个字符串只含 \w . $ - [ ]。
func isName(name string) bool {
	if name == "" {
		return false
	}
	for _, value := range name {
		if !isNameRune(value) {
			return false
		}
	}
	return true
}

// hasNonNumber 对应 re.search(r'[^\d.\-]', name)：至少含一个非 数字/点/连字符 字符。
func hasNonNumber(name string) bool {
	for _, value := range name {
		if value == '.' || value == '-' || unicode.IsDigit(value) {
			continue
		}
		return true
	}
	return false
}

// isTemplateName 对应 _TN.fullmatch(value)：^tn-?\d+(?:_\d+)?$（忽略大小写）。
func isTemplateName(value string) bool {
	runes := []rune(strings.ToLower(value))
	if len(runes) < 3 || runes[0] != 't' || runes[1] != 'n' {
		return false
	}
	index := 2
	if index < len(runes) && runes[index] == '-' {
		index++
	}
	start := index
	for index < len(runes) && unicode.IsDigit(runes[index]) {
		index++
	}
	if index == start {
		return false
	}
	if index == len(runes) {
		return true
	}
	if runes[index] != '_' {
		return false
	}
	index++
	start = index
	for index < len(runes) && unicode.IsDigit(runes[index]) {
		index++
	}
	return index > start && index == len(runes)
}

// isPointParameter 对应 _point_parameter。
func isPointParameter(value any) bool {
	text := strings.ToLower(decodeText(value))
	return isTemplateName(text) || pointParameters[text]
}

// isOne 对应 Python 的 value == 1（u32 kind 等）。
func isOne(value any) bool {
	if number, ok := maputil.Int(value); ok {
		return number == 1
	}
	if number, ok := maputil.Float(value); ok {
		return number == 1
	}
	return false
}

// numberText 对应 str(p.get('number', 0))。
func numberText(value any) string {
	if value == nil {
		return "0"
	}
	if number, ok := maputil.Int(value); ok {
		return strconv.Itoa(number)
	}
	if number, ok := maputil.Float(value); ok {
		return pyFloatString(number)
	}
	return "0"
}

// substituteReferences 对应 _REF.sub(lambda m: indices.get(m.group(), m.group()), name)。
func substituteReferences(name string, indices map[string]string) string {
	runes := []rune(name)
	var builder strings.Builder
	for index := 0; index < len(runes); {
		if runes[index] != '#' {
			builder.WriteRune(runes[index])
			index++
			continue
		}
		next := index + 1
		for next < len(runes) && unicode.IsDigit(runes[next]) {
			next++
		}
		if next == index+1 {
			builder.WriteRune(runes[index])
			index++
			continue
		}
		token := string(runes[index:next])
		if replacement, ok := indices[token]; ok {
			builder.WriteString(replacement)
		} else {
			builder.WriteString(token)
		}
		index = next
	}
	return builder.String()
}

// anchorOf 对应 _anchor：优先使用组合的 bounds 中心，其次用 points 的包围盒中心。
func anchorOf(object map[string]any, matrix [6]float64) (float64, float64, bool) {
	if bounds, ok := maputil.AsList(object["bounds"]); ok && len(bounds) >= 4 {
		x := mustNumber(bounds[0])
		y := mustNumber(bounds[1])
		width := mustNumber(bounds[2])
		height := mustNumber(bounds[3])
		x, y = parse.TransformPoint(matrix, x+width/2, y+height/2)
		return x, y, true
	}
	coordinates, _ := maputil.AsList(object["points"])
	var pairs [][2]float64
	if len(coordinates) > 0 {
		if _, isPair := maputil.AsList(coordinates[0]); isPair {
			for _, item := range coordinates {
				pair, ok := maputil.AsList(item)
				if !ok || len(pair) < 2 {
					continue
				}
				pairs = append(pairs, [2]float64{mustNumber(pair[0]), mustNumber(pair[1])})
			}
		} else {
			for index := 0; index+1 < len(coordinates); index += 2 {
				pairs = append(pairs, [2]float64{
					mustNumber(coordinates[index]),
					mustNumber(coordinates[index+1]),
				})
			}
		}
	}
	if len(pairs) == 0 {
		return 0, 0, false
	}
	minimumX, maximumX := pairs[0][0], pairs[0][0]
	minimumY, maximumY := pairs[0][1], pairs[0][1]
	for _, pair := range pairs[1:] {
		minimumX = math.Min(minimumX, pair[0])
		maximumX = math.Max(maximumX, pair[0])
		minimumY = math.Min(minimumY, pair[1])
		maximumY = math.Max(maximumY, pair[1])
	}
	x, y := parse.TransformPoint(matrix, (minimumX+maximumX)/2, (minimumY+maximumY)/2)
	return x, y, true
}

// mustNumber 对应参考实现里对坐标的 float() 转换；无法转换时按异常处理。
func mustNumber(value any) float64 {
	number, ok := maputil.Float(value)
	if !ok {
		panic(&structureError{message: "坐标不是数值"})
	}
	return number
}

// issue 对应参考实现的 issue(reason, raw, obj, source)。
func (e *extractor) issue(reason, raw string, object map[string]any, source string) {
	e.issues = append(e.issues, map[string]any{
		"reason":    reason,
		"raw":       stripText(raw),
		"object_id": object["id"],
		"source":    source,
	})
}

// add 对应参考实现的 add：校验点名、定位锚点，并做去重合并。
func (e *extractor) add(raw string, object map[string]any, matrix [6]float64, source, confidence, key string, fallback *[2]float64) {
	name := stripText(raw)
	if name == "" {
		return
	}
	if hasReference(name) || !isName(name) || !hasNonNumber(name) {
		e.issue("unresolved_or_non_identifier", name, object, source)
		return
	}
	x, y, found := anchorOf(object, matrix)
	if !found && fallback != nil {
		x, y, found = fallback[0], fallback[1], true
	}
	if !found || !finite(x) || !finite(y) {
		e.issue("missing_geometry", name, object, source)
		return
	}
	if e.width != 0 && e.height != 0 && !(0 <= x && x < e.width && 0 <= y && y < e.height) {
		e.issue("outside_canvas", name, object, source)
		last, _ := maputil.AsMap(e.issues[len(e.issues)-1])
		last["x"] = x
		last["y"] = y
		return
	}
	dedup := dedupKey{key: key, name: name}
	if existing, ok := e.seen[dedup]; ok {
		sources, _ := maputil.AsList(existing["sources"])
		found := false
		for _, item := range sources {
			if text, ok := item.(string); ok && text == source {
				found = true
				break
			}
		}
		if !found {
			existing["sources"] = append(sources, source)
		}
		if confidence == "binding" {
			existing["confidence"] = "binding"
		}
		return
	}
	item := map[string]any{
		"name":       name,
		"x":          x,
		"y":          y,
		"source":     source,
		"sources":    []any{source},
		"confidence": confidence,
		"object_id":  object["id"],
	}
	e.seen[dedup] = item
	e.points = append(e.points, item)
}

// dynamic 对应参考实现的 dynamic：遍历单个动态/交互对象的参数、条件、数据点与子对象。
func (e *extractor) dynamic(dynamic map[string]any, object map[string]any, matrix [6]float64, key string, fallback *[2]float64, category string, overrides map[string]string) {
	indices := map[string]string{}
	for _, item := range listValue(dynamic["parameters"]) {
		parameter := objectValue(item)
		index := decodeText(parameter["index"])
		text := decodeText(parameter["text"])
		if overrides != nil {
			if replacement, ok := overrides[strings.ToLower(decodeText(parameter["name"]))]; ok {
				text = replacement
			}
		}
		if index != "" {
			if text != "" {
				indices[index] = text
			} else if isOne(parameter["kind"]) {
				indices[index] = numberText(parameter["number"])
			}
		}
		if isPointParameter(parameter["name"]) && text != "" {
			e.add(text, object, matrix, category+".parameter", "parameter", key, fallback)
		}
	}
	for _, item := range listValue(dynamic["conditions"]) {
		condition := objectValue(item)
		e.add(decodeText(condition["tag"]), object, matrix, category+".condition", "binding", key, fallback)
	}
	for _, item := range listValue(dynamic["tags"]) {
		tag := objectValue(item)
		name := decodeText(tag["name"])
		if name == "" {
			continue
		}
		e.add(substituteReferences(name, indices), object, matrix, category+".tag", "binding", key, fallback)
	}
	for _, item := range listValue(dynamic["children"]) {
		e.dynamic(objectValue(item), object, matrix, key, fallback, category, overrides)
	}
}

// walk 对应参考实现的 walk：按父矩阵递归遍历图元树，收集符号属性与动态绑定。
func (e *extractor) walk(object map[string]any, parent [6]float64, path, scope string, hasScope bool, fallback *[2]float64, overrides map[string]map[string]string) {
	matrix, err := e.objectMatrix(object, parent)
	if err != nil {
		e.issue("invalid_transform", err.Error(), object, "geometry")
		return
	}
	anchorX, anchorY, hasAnchor := anchorOf(object, matrix)
	if !hasAnchor && fallback != nil {
		anchorX, anchorY, hasAnchor = fallback[0], fallback[1], true
	}
	var anchor *[2]float64
	if hasAnchor {
		anchor = &[2]float64{anchorX, anchorY}
	}
	children := listValue(object["children"])
	objectType, _ := maputil.Int(object["type"])
	isGroup := len(children) > 0 || objectType == 33
	groupKey := path
	if !isGroup && hasScope {
		groupKey = scope
	}

	childOverrides := map[objectKey]map[string]string{}
	features := listValue(object["features"])
	for _, item := range features {
		feature := objectValue(item)
		relations := listValue(feature["relations"])
		for _, relationItem := range relations {
			relation := objectValue(relationItem)
			kind, _ := maputil.Int(relation["kind"])
			if kind != 1 && kind != 3 {
				continue
			}
			category := "interaction"
			if kind == 1 {
				category = "dynamic"
			}
			key := objectKey{id: relation["id"], category: category}
			target := childOverrides[key]
			if target == nil {
				target = map[string]string{}
				childOverrides[key] = target
			}
			target[strings.ToLower(decodeText(relation["parameter"]))] = decodeText(feature["value"])
		}
		matched := 0
		for _, relationItem := range relations {
			relation := objectValue(relationItem)
			kind, _ := maputil.Int(relation["kind"])
			if kind != 1 && kind != 3 {
				continue
			}
			if isPointParameter(relation["parameter"]) {
				matched++
			}
		}
		if matched > 0 {
			e.add(
				decodeText(feature["value"]),
				object,
				matrix,
				"feature."+decodeText(feature["name"]),
				"parameter",
				groupKey,
				fallback,
			)
		}
	}
	key := groupKey
	for _, category := range [...]string{"dynamic", "interaction"} {
		assigned := map[string]string{}
		if source := childOverrides[objectKey{id: object["id"], category: category}]; source != nil {
			for name, value := range source {
				assigned[name] = value
			}
		}
		if overrides != nil {
			if source := overrides[category]; source != nil {
				for name, value := range source {
					assigned[name] = value
				}
			}
		}
		for _, item := range listValue(object[category+"s"]) {
			e.dynamic(objectValue(item), object, matrix, key, anchor, category, assigned)
		}
	}
	for index, item := range children {
		child := objectValue(item)
		assignments := map[string]map[string]string{}
		for _, category := range [...]string{"dynamic", "interaction"} {
			if source := childOverrides[objectKey{id: child["id"], category: category}]; source != nil {
				assignments[category] = source
			}
		}
		e.walk(child, matrix, path+"."+strconv.Itoa(index), groupKey, true, anchor, assignments)
	}
}

// finite 判断坐标是否可用（对应 math.isfinite）。
func finite(value float64) bool {
	return !math.IsNaN(value) && !math.IsInf(value, 0)
}
