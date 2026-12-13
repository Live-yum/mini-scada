package convert

import (
	"fmt"
	"math"
)

// Diagnostic is an object-level finding. SourcePath addresses the original
// analyze result (before z-order sorting); EndOffset is the parser's recorded
// byte boundary, not an inferred start offset. Unconverted values stay inert.
type Diagnostic struct {
	Message        string
	SourceObjectID any
	RootObjectID   string
	SourcePath     string
	SourceType     any
	EndOffset      any
	Unconverted    map[string]any
	TextLayout     map[string]any
	source         *sourceObject
}

type sourceObject struct {
	object      map[string]any
	path        string
	htObjectIDs []int
	groupBounds map[string]float64
}

// The source stores a rectangle and four corners. Only an untransformed,
// internally consistent rectangle is mapped until rotated/mirrored group
// bounds have been checked against the original application.
func sourceGroupBounds(object map[string]any, matrix [6]float64) map[string]float64 {
	if matrix != [6]float64{1, 0, 0, 1, 0, 0} {
		return nil
	}
	values, ok := object["bounds"].([]any)
	if !ok || len(values) != 12 {
		return nil
	}
	numbers := make([]float64, 12)
	for i, value := range values {
		n, valid := numeric(value)
		if !valid || math.IsNaN(n) || math.IsInf(n, 0) || math.Abs(n) > 100000 {
			return nil
		}
		numbers[i] = n
	}
	x, y, w, h := numbers[0], numbers[1], numbers[2], numbers[3]
	if w <= 0 || h <= 0 {
		return nil
	}
	expected := []float64{x, y, x + w, y, x + w, y + h, x, y + h}
	for i, n := range expected {
		if math.Abs(numbers[i+4]-n) > 0.001 {
			return nil
		}
	}
	return map[string]float64{"x": x, "y": y, "width": w, "height": h}
}

func (e *exporter) reportSourceBehavior(object map[string]any, rootID string) {
	if pyTruthy(object["dynamics"]) || pyTruthy(object["animation_count"]) || pyTruthy(object["event_code"]) || pyTruthy(object["blink"]) || pyTruthy(object["apc"]) || pyTruthy(object["interactions"]) {
		e.note("动态、脚本、闪烁及交互未转换", rootID)
	}
	if pyTruthy(object["features"]) || pyTruthy(object["schemes"]) {
		e.note("组合的动态关联和方案未转换", rootID)
	}
}

// A hidden/unsupported parent must not suppress diagnostics for its children.
// Their source behavior is reported without attempting geometry or execution.
func (e *exporter) reportSkippedChildren(object map[string]any, rootID string, depth int) {
	if depth >= 32 {
		e.note("未导出子树的诊断深度超过限制", rootID)
		return
	}
	children, err := childrenOf(object)
	if err != nil {
		e.note("未导出子图元结构无效："+err.Error(), rootID)
		return
	}
	parent := e.current
	for index, child := range children {
		e.current = &sourceObject{object: child, path: fmt.Sprintf("%s/children/%d", parent.path, index)}
		e.note("祖先对象未导出，子图元仅保留来源诊断", rootID)
		e.reportSourceBehavior(child, rootID)
		e.reportSkippedChildren(child, rootID, depth+1)
	}
	e.current = parent
}

func (e *exporter) recordDiagnostic(message, rootID string) {
	path := ""
	if e.current != nil {
		path = e.current.path
	}
	key := path + "\x00" + message
	if e.diagnosticKeys[key] {
		return
	}
	e.diagnosticKeys[key] = true
	d := Diagnostic{Message: message, RootObjectID: rootID, SourcePath: path, source: e.current}
	if e.current != nil {
		object := e.current.object
		d.SourceObjectID = object["id"]
		d.SourceType = object["type"]
		d.EndOffset = object["next_offset"]
		if message == "文字布局和字体未与原画面对照" {
			// Keep original layout values beside the exact source/HT identity.
			// Do not invent an HT style or change the independent model golden.
			// Missing fields stay missing: the importer must not infer defaults
			// for source layouts whose semantics have not been established.
			d.TextLayout = map[string]any{}
			for _, field := range []string{"auto_scale", "format_flags", "scale_ratio", "auto_size", "trimming", "font_unit", "font_style", "horizontal", "vertical"} {
				if value, exists := object[field]; exists {
					d.TextLayout[field] = value
				}
			}
		}
		// Preserve the source expressions/parameters with the finding that
		// reports them. This does not compile bindings or execute source code.
		var fields []string
		switch message {
		case "动态、脚本、闪烁及交互未转换":
			fields = []string{"dynamics", "animations", "animation_count", "event_code", "blink", "blink_rate", "apc", "interactions"}
		case "组合的动态关联和方案未转换":
			fields = []string{"features", "schemes"}
		}
		for _, field := range fields {
			if value := object[field]; pyTruthy(value) {
				if d.Unconverted == nil {
					d.Unconverted = map[string]any{}
				}
				d.Unconverted[field] = value
			}
		}
	}
	e.diagnostics = append(e.diagnostics, d)
}

// Record uses the same envelope as candidate extraction issues so the bridge
// can preserve the source context in diagnostics.json without parsing prose.
func (d Diagnostic) Record() map[string]any {
	record := map[string]any{"reason": d.Message}
	if d.SourcePath != "" {
		record["sourcePath"] = d.SourcePath
		record["object_id"] = d.SourceObjectID
		record["rootObjectId"] = d.RootObjectID
		record["sourceType"] = d.SourceType
		if d.EndOffset != nil {
			record["sourceEndOffset"] = d.EndOffset
		}
	}
	if d.source != nil {
		record["htObjectIds"] = append([]int{}, d.source.htObjectIDs...)
		if d.source.groupBounds != nil {
			record["sourceGroupBounds"] = d.source.groupBounds
		}
	}
	if d.TextLayout != nil {
		record["sourceTextLayout"] = d.TextLayout
	}
	if len(d.Unconverted) > 0 {
		record["unconverted"] = d.Unconverted
		record["byteEncoding"] = "base64"
		record["sourceTextEncoding"] = "GBK"
		record["executable"] = false
	}
	return record
}
