package parse

// 本文件逐行移植 converter/src/mgp_parse/object_cursor.py。
//
// 参考实现用 Python 异常表达“结构越界/版本尚未验证”；Go 侧在包内用 parsePanic
// 承载同样的异常语义，只在 parsePrimitive 边界转换成 error，避免每个字段读取都
// 写一段错误分支。数值宽度与 Python dict 同构：u32/i32→int、f32→float64、
// bytes→[]byte、tuple/list→[]any；键名与参考实现完全一致。

type parsePanic struct{ err error }

func raiseParse(err error) { panic(parsePanic{err: err}) }

func unsupportedPanic(format string, args ...any) {
	panic(parsePanic{err: unsupported(format, args...)})
}

func mustU32(reader *Reader) int {
	value, err := reader.U32()
	if err != nil {
		raiseParse(err)
	}
	return int(value)
}

func mustI32(reader *Reader) int {
	value, err := reader.I32()
	if err != nil {
		raiseParse(err)
	}
	return int(value)
}

func mustF32(reader *Reader) float64 {
	value, err := reader.F32()
	if err != nil {
		raiseParse(err)
	}
	return float64(value)
}

func mustString(reader *Reader) []byte {
	value, err := reader.String()
	if err != nil {
		raiseParse(err)
	}
	return value
}

func mustTake(reader *Reader, size int) []byte {
	value, err := reader.Take(size)
	if err != nil {
		raiseParse(err)
	}
	return value
}

func mustCount(reader *Reader, label string) int {
	value, err := reader.Count(label)
	if err != nil {
		raiseParse(err)
	}
	return value
}

func mustEmptyCount(reader *Reader, label string) {
	if err := reader.EmptyCount(label); err != nil {
		raiseParse(err)
	}
}

func mustStyle(raw []byte) map[string]any {
	style, err := DecodeStyle(raw)
	if err != nil {
		raiseParse(err)
	}
	return style
}

// takeFloats 对应 struct.unpack("<Nf", ...)：返回 []any，元素为 float64。
func takeFloats(reader *Reader, count int) []any {
	out := make([]any, count)
	for i := range out {
		out[i] = mustF32(reader)
	}
	return out
}

// takeU32s 对应 struct.unpack("<NI", ...) 或读取 N 个 u32。
func takeU32s(reader *Reader, count int) []any {
	out := make([]any, count)
	for i := range out {
		out[i] = mustU32(reader)
	}
	return out
}

func takeStrings(reader *Reader, count int) []any {
	out := make([]any, count)
	for i := range out {
		out[i] = mustString(reader)
	}
	return out
}

func parseParameter(reader *Reader) map[string]any {
	version := mustU32(reader)
	if version < 1 || version > 6 {
		unsupportedPanic("偏移 %d：动态参数版本 %d 尚未验证", reader.Pos-4, version)
	}
	name := mustString(reader)
	description := mustString(reader)
	index := mustString(reader)
	kind := mustU32(reader)
	text := mustString(reader)
	number := mustI32(reader)
	real := mustF32(reader)
	color := mustTake(reader, 40)
	var editMode any
	choices := []any{}
	if version >= 2 {
		editMode = mustU32(reader)
		choices = takeStrings(reader, mustCount(reader, "参数选项"))
	}
	var reference any
	if version >= 3 {
		reference = mustI32(reader)
	}
	limits := []byte{}
	if version >= 4 {
		limits = mustTake(reader, 32)
	}
	externalSize := 0
	if version >= 5 {
		externalSize++
	}
	if version >= 6 {
		externalSize++
	}
	external := mustTake(reader, externalSize)
	return map[string]any{
		"version":     version,
		"name":        name,
		"description": description,
		"index":       index,
		"kind":        kind,
		"text":        text,
		"number":      number,
		"real":        real,
		"color":       color,
		"edit_mode":   editMode,
		"choices":     choices,
		"reference":   reference,
		"limits":      limits,
		"external":    external,
	}
}

func parseTag(reader *Reader) map[string]any {
	version := mustU32(reader)
	if version != 1 && version != 2 {
		unsupportedPanic("偏移 %d：数据点版本 %d 尚未验证", reader.Pos-4, version)
	}
	name := mustString(reader)
	item := mustString(reader)
	domain := mustString(reader)
	var kind any
	if version >= 2 {
		kind = mustU32(reader)
	}
	return map[string]any{
		"version": version,
		"name":    name,
		"item":    item,
		"domain":  domain,
		"kind":    kind,
	}
}

func parseDynamic(reader *Reader, depth int) map[string]any {
	if depth >= 16 {
		unsupportedPanic("偏移 %d：动态属性嵌套过深", reader.Pos)
	}
	version := mustU32(reader)
	if version < 1 || version > 7 {
		unsupportedPanic("偏移 %d：动态对象版本 %d 尚未验证", reader.Pos-4, version)
	}
	name := mustString(reader)
	objID := mustU32(reader)
	parentID := mustU32(reader)
	parameters := make([]any, 0)
	for count := mustCount(reader, "动态参数"); count > 0; count-- {
		parameters = append(parameters, parseParameter(reader))
	}
	tags := make([]any, 0)
	for count := mustCount(reader, "动态数据点"); count > 0; count-- {
		tags = append(tags, parseTag(reader))
	}
	conditions := make([]any, 0)
	for count := mustCount(reader, "动态条件"); count > 0; count-- {
		connection := mustU32(reader)
		domain := mustU32(reader)
		item := mustString(reader)
		tag := mustString(reader)
		mask := mustU32(reader)
		single := mustU32(reader)
		value := mustU32(reader)
		conditions = append(conditions, map[string]any{
			"connection": connection,
			"domain":     domain,
			"item":       item,
			"tag":        tag,
			"mask":       mask,
			"single":     single,
			"value":      value,
		})
	}
	var definition any
	if version >= 2 {
		definition = mustU32(reader)
	}
	description := []byte{}
	if version >= 3 {
		description = mustString(reader)
	}
	var userDefined any
	if version >= 4 {
		userDefined = mustU32(reader)
	}
	var errorValue any
	if version >= 5 {
		errorValue = mustU32(reader)
	}
	children := make([]any, 0)
	if version >= 6 {
		for count := mustCount(reader, "子动态对象"); count > 0; count-- {
			children = append(children, parseDynamic(reader, depth+1))
		}
	}
	var history any
	if version >= 7 {
		history = mustU32(reader)
	}
	return map[string]any{
		"version":      version,
		"name":         name,
		"id":           objID,
		"parent_id":    parentID,
		"parameters":   parameters,
		"tags":         tags,
		"conditions":   conditions,
		"definition":   definition,
		"description":  description,
		"user_defined": userDefined,
		"error":        errorValue,
		"children":     children,
		"history":      history,
	}
}

func parseInteraction(reader *Reader) map[string]any {
	version := mustU32(reader)
	if version < 1 || version > 7 {
		unsupportedPanic("偏移 %d：交互对象版本 %d 尚未验证", reader.Pos-4, version)
	}
	name := mustString(reader)
	objID := mustU32(reader)
	parentID := mustU32(reader)
	kind := mustU32(reader)
	key := mustU32(reader)
	parameters := make([]any, 0)
	for count := mustCount(reader, "交互参数"); count > 0; count-- {
		parameters = append(parameters, parseParameter(reader))
	}
	useTemplate := mustU32(reader)
	template := mustString(reader)
	pageParameters := make([]any, 0)
	for count := mustCount(reader, "页面参数"); count > 0; count-- {
		pageParameters = append(pageParameters, parseParameter(reader))
	}
	var definition any
	if version >= 2 {
		definition = mustU32(reader)
	}
	description := []byte{}
	if version >= 3 {
		description = mustString(reader)
	}
	var userDefined any
	if version >= 4 {
		userDefined = mustU32(reader)
	}
	var errorValue any
	if version >= 5 {
		errorValue = mustU32(reader)
	}
	tags := make([]any, 0)
	if version >= 6 {
		for count := mustCount(reader, "交互数据点"); count > 0; count-- {
			tags = append(tags, parseTag(reader))
		}
	}
	var history any
	if version >= 7 {
		history = mustU32(reader)
	}
	return map[string]any{
		"version":         version,
		"name":            name,
		"id":              objID,
		"parent_id":       parentID,
		"kind":            kind,
		"key":             key,
		"parameters":      parameters,
		"use_template":    useTemplate,
		"template":        template,
		"page_parameters": pageParameters,
		"definition":      definition,
		"description":     description,
		"user_defined":    userDefined,
		"error":           errorValue,
		"tags":            tags,
		"history":         history,
	}
}

func parseFeatureRelation(reader *Reader) map[string]any {
	version := mustU32(reader)
	if version != 1 && version != 2 {
		unsupportedPanic("偏移 %d：符号关联版本 %d 尚未验证", reader.Pos-4, version)
	}
	kind := mustI32(reader)
	parentID := mustI32(reader)
	objID := mustI32(reader)
	index := mustI32(reader)
	valueType := mustI32(reader)
	name := mustString(reader)
	parameter := mustString(reader)
	format := mustString(reader)
	var subIndex any
	if version >= 2 {
		subIndex = mustI32(reader)
	}
	return map[string]any{
		"version":    version,
		"kind":       kind,
		"parent_id":  parentID,
		"id":         objID,
		"index":      index,
		"value_type": valueType,
		"name":       name,
		"parameter":  parameter,
		"format":     format,
		"sub_index":  subIndex,
	}
}

func parseEditStyle(reader *Reader) map[string]any {
	version := mustU32(reader)
	if version != 1 {
		unsupportedPanic("偏移 %d：符号编辑样式版本 %d 尚未验证", reader.Pos-4, version)
	}
	kind := mustU32(reader)
	dataType := mustU32(reader)
	choices := takeStrings(reader, mustCount(reader, "符号编辑选项"))
	colors := takeU32s(reader, mustCount(reader, "符号编辑颜色"))
	descriptions := takeStrings(reader, mustCount(reader, "符号编辑描述"))
	return map[string]any{
		"version":      version,
		"kind":         kind,
		"data_type":    dataType,
		"choices":      choices,
		"colors":       colors,
		"descriptions": descriptions,
	}
}

func parseAssemblyFeature(reader *Reader) map[string]any {
	version := mustU32(reader)
	if version < 1 || version > 8 {
		unsupportedPanic("偏移 %d：符号动态属性版本 %d 尚未验证", reader.Pos-4, version)
	}
	name := mustString(reader)
	description := mustString(reader)
	value := mustString(reader)
	relations := make([]any, 0)
	for count := mustCount(reader, "符号动态关联"); count > 0; count-- {
		relations = append(relations, parseFeatureRelation(reader))
	}
	var integer any
	if version >= 2 {
		integer = mustI32(reader)
	}
	var real any
	if version >= 3 {
		real = mustF32(reader)
	}
	var locked any
	if version >= 4 {
		locked = mustU32(reader)
	}
	color := []byte{}
	if version >= 5 {
		color = mustTake(reader, 40)
	}
	var reference any
	if version >= 6 {
		reference = mustI32(reader)
	}
	var editStyle any
	if version >= 7 {
		editStyle = parseEditStyle(reader)
	}
	var valueType any
	if version >= 8 {
		valueType = mustI32(reader)
	}
	return map[string]any{
		"version":     version,
		"name":        name,
		"description": description,
		"value":       value,
		"relations":   relations,
		"integer":     integer,
		"real":        real,
		"locked":      locked,
		"color":       color,
		"reference":   reference,
		"edit_style":  editStyle,
		"value_type":  valueType,
	}
}

func parseSchemeItem(reader *Reader) map[string]any {
	version := mustU32(reader)
	if version != 1 && version != 2 {
		unsupportedPanic("偏移 %d：符号方案项目版本 %d 尚未验证", reader.Pos-4, version)
	}
	color := mustTake(reader, 40)
	real := mustF32(reader)
	integer := mustI32(reader)
	kind := mustI32(reader)
	name := mustString(reader)
	value := mustString(reader)
	description := []byte{}
	if version >= 2 {
		description = mustString(reader)
	}
	return map[string]any{
		"version":     version,
		"color":       color,
		"real":        real,
		"integer":     integer,
		"kind":        kind,
		"name":        name,
		"value":       value,
		"description": description,
	}
}

func parseScheme(reader *Reader) map[string]any {
	version := mustU32(reader)
	if version != 1 {
		unsupportedPanic("偏移 %d：符号方案版本 %d 尚未验证", reader.Pos-4, version)
	}
	name := mustString(reader)
	description := mustString(reader)
	items := make([]any, 0)
	for count := mustCount(reader, "符号方案项目"); count > 0; count-- {
		items = append(items, parseSchemeItem(reader))
	}
	return map[string]any{
		"version":     version,
		"name":        name,
		"description": description,
		"items":       items,
	}
}

// parseObjectBase 对应参考实现 parse_object_base：解析第 19 版基础记录，
// 返回类型专属数据的位置（next_offset）。
func parseObjectBase(data []byte, start, end, headerSize int) map[string]any {
	reader, err := NewReader(data, start, end)
	if err != nil {
		raiseParse(err)
	}
	kind := mustU32(reader)
	if headerSize < 4 {
		unsupportedPanic("偏移 %d：对象头长度无效", start)
	}
	mustTake(reader, headerSize-4)
	version := mustU32(reader)
	if version != 19 {
		unsupportedPanic("偏移 %d：公共图元版本 %d 尚未验证", start+headerSize, version)
	}
	objID := mustU32(reader)
	name := mustString(reader)
	penWidth := mustF32(reader)
	penStyle := mustTake(reader, 40)
	fillStyle := mustTake(reader, 40)
	dashCap := mustU32(reader)
	dashStyle := mustU32(reader)
	rotateX := mustF32(reader)
	rotateY := mustF32(reader)
	rotateAngle := mustF32(reader)
	needFrame := mustU32(reader)
	penAlpha := int(mustTake(reader, 1)[0])
	changeCount := mustU32(reader)
	if changeCount > (reader.End-reader.Pos)/13 {
		unsupportedPanic("偏移 %d：形变记录数量越界", reader.Pos-4)
	}
	changes := mustTake(reader, changeCount*13)
	animationCount := mustU32(reader)
	if animationCount > (reader.End-reader.Pos)/145 {
		unsupportedPanic("偏移 %d：动画记录数量越界", reader.Pos-4)
	}
	animations := make([]any, animationCount)
	for i := range animations {
		animations[i] = mustTake(reader, 145)
	}
	eventCode := mustString(reader)
	parentID := mustU32(reader)
	dynaVersion := mustU32(reader)
	if dynaVersion != 1 {
		unsupportedPanic("偏移 %d：动态属性版本 %d 尚未验证", reader.Pos-4, dynaVersion)
	}
	dynamics := make([]any, 0)
	for count := mustCount(reader, "动态属性"); count > 0; count-- {
		dynamics = append(dynamics, parseDynamic(reader, 0))
	}
	apcOffset := reader.Pos
	apc := mustU32(reader)
	if apc != 0 && apc != 1 {
		unsupportedPanic("偏移 %d：APC 标志无效", apcOffset)
	}
	var apcInfo any
	if apc == 1 {
		apcVersion := mustU32(reader)
		if apcVersion != 1 && apcVersion != 2 {
			unsupportedPanic("偏移 %d：APC 版本 %d 尚未验证", reader.Pos-4, apcVersion)
		}
		info := map[string]any{
			"version": apcVersion,
			"id":      mustU32(reader),
			"name":    mustString(reader),
		}
		if apcVersion >= 2 {
			info["object_id"] = mustU32(reader)
		}
		apcInfo = info
	}
	tabOrder := mustU32(reader)
	iaVersion := mustU32(reader)
	if iaVersion != 1 && iaVersion != 2 {
		unsupportedPanic("偏移 %d：交互属性版本 %d 尚未验证", reader.Pos-4, iaVersion)
	}
	interactions := make([]any, 0)
	for count := mustCount(reader, "交互属性"); count > 0; count-- {
		interactions = append(interactions, parseInteraction(reader))
	}
	if iaVersion >= 2 {
		mustEmptyCount(reader, "交互附加配置")
	}
	lock := mustU32(reader)
	onlineSelect := mustU32(reader)
	blink := mustU32(reader)
	blinkRate := mustF32(reader)
	visible := mustU32(reader)
	mirror := mustU32(reader)
	mirrorX := mustF32(reader)
	mirrorY := mustF32(reader)
	level := mustI32(reader)
	dashSize := mustF32(reader)
	tabStop := mustU32(reader)
	areaID := mustU32(reader)
	documentArea := int(mustTake(reader, 1)[0])
	description := mustString(reader)
	authority := mustU32(reader)
	authorityColor := mustU32(reader)
	libraryName := mustString(reader)
	saveTime := mustU32(reader)
	authorityEnabled := int(mustTake(reader, 1)[0])
	return map[string]any{
		"type":               kind,
		"version":            version,
		"id":                 objID,
		"name":               name,
		"pen_width":          penWidth,
		"pen_style":          penStyle,
		"fill_style":         fillStyle,
		"pen_style_decoded":  mustStyle(penStyle),
		"fill_style_decoded": mustStyle(fillStyle),
		"dash_cap":           dashCap,
		"dash_style":         dashStyle,
		"rotate_x":           rotateX,
		"rotate_y":           rotateY,
		"rotate_angle":       rotateAngle,
		"need_frame":         needFrame,
		"pen_alpha":          penAlpha,
		"change_count":       changeCount,
		"changes":            changes,
		"animation_count":    animationCount,
		"animations":         animations,
		"event_code":         eventCode,
		"parent_id":          parentID,
		"dyna_version":       dynaVersion,
		"dynamics":           dynamics,
		"apc":                apcInfo,
		"ia_version":         iaVersion,
		"interactions":       interactions,
		"tab_order":          tabOrder,
		"lock":               lock,
		"online_select":      onlineSelect,
		"blink":              blink,
		"blink_rate":         blinkRate,
		"visible":            visible,
		"mirror":             mirror,
		"mirror_x":           mirrorX,
		"mirror_y":           mirrorY,
		"level":              level,
		"dash_size":          dashSize,
		"tab_stop":           tabStop,
		"area_id":            areaID,
		"document_area":      documentArea,
		"description":        description,
		"authority":          authority,
		"authority_color":    authorityColor,
		"library_name":       libraryName,
		"save_time":          saveTime,
		"authority_enabled":  authorityEnabled,
		"next_offset":        reader.Pos,
	}
}

// parsePrimitive 对应参考实现 parse_primitive：读取已支持图元的记录边界，
// 不进行渲染。任何 parsePanic 都在此边界转换为 error。
func parsePrimitive(data []byte, start, end, headerSize, depth int) (object map[string]any, err error) {
	defer func() {
		recovered := recover()
		if recovered == nil {
			return
		}
		if failure, ok := recovered.(parsePanic); ok {
			object, err = nil, failure.err
			return
		}
		panic(recovered)
	}()
	if depth >= 16 {
		unsupportedPanic("偏移 %d：组合图元嵌套过深", start)
	}
	initial, err := NewReader(data, start, end)
	if err != nil {
		return nil, err
	}
	kind := mustU32(initial)
	switch kind {
	case 22, 23, 24, 25, 26, 27, 29, 31, 32, 33, 34, 35, 40, 41:
	default:
		unsupportedPanic("偏移 %d：图元类型 %d 尚未支持", start, kind)
	}
	assemblyVersion := 0
	if kind == 33 {
		mustTake(initial, headerSize-4)
		assemblyVersion = mustU32(initial)
		if assemblyVersion < 5 || assemblyVersion > 8 {
			unsupportedPanic("偏移 %d：组合图元版本 %d 尚未验证", initial.Pos-4, assemblyVersion)
		}
	}
	baseHeader := headerSize
	if kind == 33 {
		baseHeader += 4
	}
	base := parseObjectBase(data, start, end, baseHeader)
	reader, err := NewReader(data, base["next_offset"].(int), end)
	if err != nil {
		return nil, err
	}
	if kind == 40 || kind == 41 {
		return parseExtra(base, reader), nil
	}
	if kind == 33 {
		children := make([]any, 0)
		for count := mustCount(reader, "组合子图元"); count > 0; count-- {
			childStart := reader.Pos
			childType := mustU32(reader)
			farX := mustF32(reader)
			farY := mustF32(reader)
			farIndex := mustU32(reader)
			nearX := mustF32(reader)
			nearY := mustF32(reader)
			nearIndex := mustU32(reader)
			child, childErr := parsePrimitive(data, childStart, end, 28, depth+1)
			if childErr != nil {
				return nil, childErr
			}
			child["layout"] = map[string]any{
				"far_x":      farX,
				"far_y":      farY,
				"far_index":  farIndex,
				"near_x":     nearX,
				"near_y":     nearY,
				"near_index": nearIndex,
			}
			if child["type"].(int) != childType {
				unsupportedPanic("偏移 %d：组合子图元类型不一致", childStart)
			}
			reader.Pos = child["next_offset"].(int)
			children = append(children, child)
		}
		assemblyLevel := mustI32(reader)
		features := make([]any, 0)
		if assemblyLevel == 0 {
			for count := mustCount(reader, "组合符号动态属性"); count > 0; count-- {
				features = append(features, parseAssemblyFeature(reader))
			}
		}
		assemblyMode := mustU32(reader)
		schemes := make([]any, 0)
		for count := mustCount(reader, "组合符号方案"); count > 0; count-- {
			schemes = append(schemes, parseScheme(reader))
		}
		symbolVersion := mustU32(reader)
		symbolTime := mustU32(reader)
		library := mustString(reader)
		password := mustString(reader)
		locked := mustU32(reader)
		bounds := []any{}
		if assemblyVersion >= 6 {
			bounds = takeFloats(reader, 12)
		}
		var lockResize any
		var lockRotate any
		if assemblyVersion >= 7 {
			lockResize = mustU32(reader)
			lockRotate = mustU32(reader)
		}
		base["assembly_version"] = assemblyVersion
		base["children"] = children
		base["assembly_level"] = assemblyLevel
		base["assembly_mode"] = assemblyMode
		base["features"] = features
		base["schemes"] = schemes
		base["symbol_version"] = symbolVersion
		base["symbol_time"] = symbolTime
		base["symbol_library"] = library
		base["password"] = password
		base["locked"] = locked
		base["bounds"] = bounds
		base["lock_resize"] = lockResize
		base["lock_rotate"] = lockRotate
		base["next_offset"] = reader.Pos
		return base, nil
	}
	shapeVersion := mustU32(reader)
	if (kind != 26 && shapeVersion != 1) || (kind == 26 && shapeVersion != 1 && shapeVersion != 2 && shapeVersion != 3) {
		unsupportedPanic("偏移 %d：图元版本 %d 尚未验证", reader.Pos-4, shapeVersion)
	}
	switch {
	case kind == 22:
		base["points"] = takeFloats(reader, 4)
		base["arrows"] = takeU32s(reader, 4)
	case kind == 29 || kind == 35:
		closed := mustU32(reader)
		var tension any
		if kind == 35 {
			tension = mustF32(reader)
		}
		count := mustCount(reader, "曲线或多边形点")
		if (closed != 0 && closed != 1) || count > (reader.End-reader.Pos)/8 {
			unsupportedPanic("偏移 %d：多边形属性或点数量无效", reader.Pos)
		}
		points := make([]any, count)
		for i := range points {
			points[i] = []any{mustF32(reader), mustF32(reader)}
		}
		base["points"] = points
		base["closed"] = closed
		base["tension"] = tension
	default:
		if kind == 24 {
			base["radius"] = mustF32(reader)
		}
		base["points"] = takeFloats(reader, 8)
		switch kind {
		case 32:
			imageVersion := mustU32(reader)
			if imageVersion < 1 || imageVersion > 7 {
				unsupportedPanic("偏移 %d：图片版本 %d 尚未验证", reader.Pos-4, imageVersion)
			}
			filename := mustString(reader)
			oldImage := []byte{}
			if imageVersion < 3 {
				oldImage = mustTake(reader, mustU32(reader))
			}
			imageData := []byte{}
			if imageVersion >= 2 {
				imageData = mustTake(reader, mustU32(reader))
			}
			var showStyle any
			if imageVersion >= 4 {
				showStyle = mustI32(reader)
			}
			var transparent any
			transparentColor := []byte{}
			var accuracy any
			if imageVersion >= 5 {
				transparent = mustU32(reader)
				transparentColor = mustTake(reader, 4)
				accuracy = mustU32(reader)
			}
			var frameCount any
			var frameIndex any
			if imageVersion >= 6 {
				frameCount = mustU32(reader)
				frameIndex = mustU32(reader)
			}
			var playCount any
			var pause any
			if imageVersion >= 7 {
				playCount = mustU32(reader)
				pause = mustU32(reader)
			}
			base["image_version"] = imageVersion
			base["filename"] = filename
			base["old_image"] = oldImage
			base["image_data"] = imageData
			base["show_style"] = showStyle
			base["transparent"] = transparent
			base["transparent_color"] = transparentColor
			base["transparency_accuracy"] = accuracy
			base["frame_count"] = frameCount
			base["frame_index"] = frameIndex
			base["play_count"] = playCount
			base["pause"] = pause
		case 26:
			base["ellipse"] = takeFloats(reader, 4)
			base["start_angle"] = mustF32(reader)
			base["end_angle"] = mustF32(reader)
			base["closed"] = mustU32(reader)
			base["arrows"] = takeU32s(reader, 4)
			scale := []any{}
			if shapeVersion >= 2 {
				scale = takeFloats(reader, 4)
			}
			base["scale"] = scale
		case 27:
			pieVersion := mustU32(reader)
			if pieVersion != 1 && pieVersion != 2 && pieVersion != 3 {
				unsupportedPanic("偏移 %d：扇形版本 %d 尚未验证", reader.Pos-4, pieVersion)
			}
			base["pie_version"] = pieVersion
			base["ellipse"] = takeFloats(reader, 4)
			base["start_angle"] = mustF32(reader)
			base["end_angle"] = mustF32(reader)
			scale := []any{}
			if pieVersion >= 2 {
				scale = takeFloats(reader, 4)
			}
			base["scale"] = scale
		case 34:
			buttonVersion := mustU32(reader)
			if buttonVersion < 1 || buttonVersion > 5 {
				unsupportedPanic("偏移 %d：按钮版本 %d 尚未验证", reader.Pos-4, buttonVersion)
			}
			states := make([]any, 2)
			for i := range states {
				top := mustTake(reader, 4)
				bottom := mustTake(reader, 4)
				frameWidth := mustF32(reader)
				background := mustTake(reader, 4)
				text := mustString(reader)
				textColor := mustTake(reader, 4)
				states[i] = map[string]any{
					"top":         top,
					"bottom":      bottom,
					"frame_width": frameWidth,
					"background":  background,
					"text":        text,
					"text_color":  textColor,
				}
			}
			if buttonVersion >= 2 {
				styles := takeU32s(reader, 2)
				fonts := takeStrings(reader, 2)
				sizes := takeU32s(reader, 2)
				for i := range states {
					state := states[i].(map[string]any)
					state["font_style"] = styles[i]
					state["font"] = fonts[i]
					state["font_size"] = sizes[i]
				}
			}
			if buttonVersion >= 3 {
				for i := range states {
					state := states[i].(map[string]any)
					fillStyle := mustTake(reader, 40)
					state["fill_style"] = fillStyle
					state["fill_style_decoded"] = mustStyle(fillStyle)
				}
			}
			var horizontal any
			var vertical any
			if buttonVersion >= 5 {
				horizontal = mustU32(reader)
				vertical = mustU32(reader)
			}
			base["button_version"] = buttonVersion
			base["states"] = states
			base["horizontal"] = horizontal
			base["vertical"] = vertical
		case 31:
			textVersion := mustU32(reader)
			if textVersion != 5 {
				unsupportedPanic("偏移 %d：文字版本 %d 尚未验证", reader.Pos-4, textVersion)
			}
			base["text_version"] = textVersion
			base["content"] = mustString(reader)
			base["color"] = mustTake(reader, 4)
			base["font_size"] = mustU32(reader)
			base["font_name"] = mustString(reader)
			base["font_style"] = mustU32(reader)
			base["trimming"] = mustU32(reader)
			base["format_flags"] = mustU32(reader)
			base["horizontal"] = mustU32(reader)
			base["vertical"] = mustU32(reader)
			base["font_unit"] = mustU32(reader)
			base["auto_scale"] = mustU32(reader)
			base["auto_size"] = mustU32(reader)
			base["scale_ratio"] = mustF32(reader)
		}
	}
	base["next_offset"] = reader.Pos
	return base, nil
}
