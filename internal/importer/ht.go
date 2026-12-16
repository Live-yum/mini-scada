// Package importer validates untrusted HT files without executing their contents.
package importer

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"

	"mini-scada/internal/scada"
)

const MaxObjects = 100000
const MaxJSON = 16 << 20

type Diagnostic struct {
	Severity       string          `json:"severity"`
	Code           string          `json:"code"`
	Message        string          `json:"message"`
	SourceObjectID any             `json:"sourceObjectId,omitempty"`
	Details        json.RawMessage `json:"details,omitempty"`
}
type Result struct {
	Scene       json.RawMessage `json:"scene"`
	Diagnostics []Diagnostic    `json:"diagnostics"`
	ObjectCount int             `json:"objectCount"`
}
type htObject struct {
	Class string                     `json:"c"`
	ID    json.RawMessage            `json:"i"`
	P     map[string]json.RawMessage `json:"p"`
	S     map[string]json.RawMessage `json:"s"`
	A     map[string]json.RawMessage `json:"a"`
}
type htRoot struct {
	Version string                     `json:"v"`
	P       map[string]json.RawMessage `json:"p"`
	D       []json.RawMessage          `json:"d"`
}

func key(raw json.RawMessage) (string, error) {
	var v any
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if e := dec.Decode(&v); e != nil {
		return "", errors.New("missing or invalid object ID")
	}
	switch t := v.(type) {
	case string:
		if t == "" {
			return "", errors.New("empty object ID")
		}
		return "s:" + t, nil
	case json.Number:
		if _, e := strconv.ParseInt(string(t), 10, 64); e != nil {
			return "", errors.New("numeric object ID must be int64")
		}
		return "n:" + string(t), nil
	default:
		return "", errors.New("object ID must be a string or integer")
	}
}
func sceneID(k string) string { h := sha256.Sum256([]byte(k)); return hex.EncodeToString(h[:16]) }
func number(m map[string]json.RawMessage, k string) (float64, bool) {
	var f float64
	if json.Unmarshal(m[k], &f) != nil || math.IsNaN(f) || math.IsInf(f, 0) {
		return 0, false
	}
	return f, true
}
func stringField(m map[string]json.RawMessage, k string) string {
	var s string
	_ = json.Unmarshal(m[k], &s)
	return s
}

// Some dual-layer HT exports omit the background name. Infer the extent only
// when the editable background and the PNG overlay cover the same origin.
func overlayExtent(objects []htObject) (float64, float64, bool) {
	if len(objects) < 2 {
		return 0, 0, false
	}
	bg, overlay := objects[0], objects[len(objects)-1]
	if bg.Class != "ht.Node" || overlay.Class != "ht.Node" || stringField(bg.P, "layer") != "可编辑图元" || stringField(bg.S, "shape") != "rect" || stringField(overlay.P, "layer") != "PNG显示" || !strings.HasPrefix(stringField(overlay.P, "image"), "data:image/png;base64,") {
		return 0, 0, false
	}
	w, _ := number(bg.P, "width")
	h, _ := number(bg.P, "height")
	for _, node := range []htObject{bg, overlay} {
		var pos map[string]json.RawMessage
		if json.Unmarshal(node.P["position"], &pos) != nil {
			return 0, 0, false
		}
		x, xok := number(pos, "x")
		y, yok := number(pos, "y")
		nw, _ := number(node.P, "width")
		nh, _ := number(node.P, "height")
		rot, _ := number(node.P, "rotation")
		if !xok || !yok || rot != 0 || nw != w || nh != h || x != w/2 || y != h/2 {
			return 0, 0, false
		}
	}
	return w, h, w > 0 && h > 0
}

// ConvertHT converts structure to a conservative, reviewable Scene IR. Source
// properties remain inert in compat; no scripts or bindings are executed.
// Width/height are required when the source has no explicit background size.
func ConvertHT(raw []byte, width, height float64, mode string) (Result, error) {
	var out Result
	if int64(len(raw)) > CurrentLimits().MaxJSONBytes {
		return out, errors.New("HT JSON exceeds limit")
	}
	if mode != "editable" && mode != "hybrid" && mode != "appearance" {
		return out, errors.New("invalid mode")
	}
	var root htRoot
	if e := json.Unmarshal(raw, &root); e != nil {
		return out, e
	}
	if root.Version == "" || root.D == nil {
		return out, errors.New("HT requires v and d")
	}
	if len(root.D) > MaxObjects {
		return out, errors.New("object count exceeds limit")
	}
	objects := make([]htObject, len(root.D))
	ids := map[string]string{}
	keys := make([]string, len(root.D))
	for i, rawObject := range root.D {
		if e := json.Unmarshal(rawObject, &objects[i]); e != nil {
			return out, fmt.Errorf("object %d: %w", i, e)
		}
		o := objects[i]
		if o.Class == "" {
			return out, fmt.Errorf("object %d: missing class", i)
		}
		k, e := key(o.ID)
		if e != nil {
			return out, fmt.Errorf("object %d: %w", i, e)
		}
		if _, ok := ids[k]; ok {
			return out, fmt.Errorf("duplicate object ID %s", k)
		}
		keys[i] = k
		ids[k] = sceneID(k)
	}
	if width <= 0 || height <= 0 {
		for _, o := range objects {
			w, wok := number(o.P, "width")
			h, hok := number(o.P, "height")
			name := stringField(o.P, "name")
			if wok && hok && w > 0 && h > 0 && strings.Contains(name, "背景") {
				width, height = w, h
				break
			}
		}
	}
	inferred := false
	if width <= 0 || height <= 0 {
		if w, h, ok := overlayExtent(objects); ok && (width <= 0 || width == w) && (height <= 0 || height == h) {
			width, height, inferred = w, h, true
		}
	}
	if width <= 0 || height <= 0 || math.IsInf(width, 0) || math.IsInf(height, 0) || math.IsNaN(width) || math.IsNaN(height) {
		return out, errors.New("canvas dimensions required")
	}
	if width > scada.MaxCanvasSide || height > scada.MaxCanvasSide {
		return out, errors.New("canvas dimensions exceed 50000")
	}
	layers := []map[string]any{}
	layerID := map[string]string{}
	var originalLayers []map[string]json.RawMessage
	_ = json.Unmarshal(root.P["layers"], &originalLayers)
	for _, l := range originalLayers {
		name := stringField(l, "name")
		if name == "" {
			continue
		}
		if _, exists := layerID[name]; exists {
			return out, errors.New("duplicate layer name")
		}
		id := sceneID("layer:" + name)
		layerID[name] = id
		visible := true
		_ = json.Unmarshal(l["visible"], &visible)
		layers = append(layers, map[string]any{"id": id, "name": name, "visible": visible})
	}
	const defaultLayer = "source"
	layers = append(layers, map[string]any{"id": defaultLayer, "name": "未指定图层", "visible": true})
	resultObjects := make([]map[string]any, 0, len(objects))
	diags := []Diagnostic{}
	if inferred {
		diags = append(diags, Diagnostic{Severity: "warning", Code: "CANVAS_INFERRED_FROM_OVERLAY", Message: "画布尺寸取自可编辑背景和 PNG 显示层的共同边界，请核对"})
	}
	var symbols []map[string]any
	hasMGPTextLayout := false
	for i, o := range objects {
		id := ids[keys[i]]
		var sourceID any = o.ID
		var parent *string
		if rawParent, ok := o.P["parent"]; ok {
			var ref map[string]json.RawMessage
			if json.Unmarshal(rawParent, &ref) != nil {
				return out, fmt.Errorf("invalid parent at object %d", i)
			}
			k, e := key(ref["__i"])
			if e != nil {
				return out, fmt.Errorf("invalid parent at object %d", i)
			}
			v, found := ids[k]
			if !found {
				return out, fmt.Errorf("missing parent for object %d", i)
			}
			parent = &v
		}
		layer := defaultLayer
		if name := stringField(o.P, "layer"); name != "" {
			if v, found := layerID[name]; found {
				layer = v
			} else {
				diags = append(diags, Diagnostic{"warning", "UNKNOWN_LAYER", "源图层未声明，已放入默认图层", sourceID, nil})
			}
		}
		x, y, w, h := 0.0, 0.0, 0.0, 0.0
		var pos map[string]json.RawMessage
		if rawPosition, exists := o.P["position"]; exists && json.Unmarshal(rawPosition, &pos) != nil {
			return out, fmt.Errorf("invalid position at object %d", i)
		}
		for _, field := range []string{"x", "y"} {
			if _, exists := pos[field]; exists {
				if _, valid := number(pos, field); !valid {
					return out, fmt.Errorf("invalid coordinate at object %d", i)
				}
			}
		}
		for _, field := range []string{"width", "height", "rotation"} {
			if _, exists := o.P[field]; exists {
				if _, valid := number(o.P, field); !valid {
					return out, fmt.Errorf("invalid %s at object %d", field, i)
				}
			}
		}
		if v, ok := number(pos, "x"); ok {
			x = v
		}
		if v, ok := number(pos, "y"); ok {
			y = v
		}
		if v, ok := number(o.P, "width"); ok {
			w = v
		}
		if v, ok := number(o.P, "height"); ok {
			h = v
		}
		if w < 0 || h < 0 {
			return out, fmt.Errorf("negative dimensions at object %d", i)
		}
		typ, geometry, style, transform := convertGeometry(o, x, y, w, h)
		if typ == "group" {
			if item, diagnostic := htMGPSymbolEvidence(o, id, sourceID); item != nil {
				symbols = append(symbols, item)
				diags = append(diags, diagnostic)
			}
		}
		if typ == "placeholder" {
			diags = append(diags, Diagnostic{"warning", "UNSUPPORTED_OBJECT", "原图元保留为占位，几何和样式需人工复核", sourceID, nil})
		}
		if typ == "rect" || typ == "ellipse" || typ == "polyline" {
			if fields := unconvertedShapeStyles(o, typ); len(fields) > 0 {
				diags = append(diags, Diagnostic{"warning", "SHAPE_STYLE_APPROXIMATE", "图元样式尚未映射到运行模型：" + strings.Join(fields, ", ") + "；源样式已保留，需人工复核", sourceID, nil})
			}
		}
		if typ == "text" {
			if layout, ok := o.A["mgp.textLayout"]; ok {
				hasMGPTextLayout = true
				details, err := json.Marshal(map[string]any{"sourceType": o.A["mgp.type"], "sourcePath": "ht-object/" + keys[i], "targetObjectIds": []string{id}, "sourceTextLayout": layout})
				if err != nil {
					return out, fmt.Errorf("invalid MGP text layout at object %d: %w", i, err)
				}
				diags = append(diags, Diagnostic{"warning", "MODEL_WARNING", "HT 中的 MGP 文字布局来自导出元数据，仍需对照源画面", sourceID, details})
			}
			// 对齐/字重/字形已映射到 style；仅剩的 text.* 键（下划线、删除线、
			// 省略号等）没有等价字段，需要人工复核。
			for key := range o.S {
				switch key {
				case "text", "text.color", "text.font", "text.align", "text.vAlign":
				case "text.wrap":
					if string(bytes.TrimSpace(o.S[key])) != "false" {
						diags = append(diags, Diagnostic{"warning", "TEXT_STYLE_APPROXIMATE", "文字自动换行方式尚未精确转换，请人工复核", sourceID, nil})
					}
				default:
					if strings.HasPrefix(key, "text.") {
						diags = append(diags, Diagnostic{"warning", "TEXT_STYLE_APPROXIMATE", "文字样式 " + key + " 尚未转换，请人工复核", sourceID, nil})
					}
				}
			}
		}
		if _, ok := o.P["dataBindings"]; ok {
			diags = append(diags, Diagnostic{"warning", "UNRESOLVED_BINDING", "源绑定未执行，需人工匹配点位", sourceID, nil})
		}
		if _, ok := o.P["image"]; ok {
			diags = append(diags, Diagnostic{"warning", "UNSUPPORTED_IMAGE", "图像资源未导入", sourceID, nil})
		}
		if rotation, ok := number(o.P, "rotation"); ok && rotation != 0 && typ == "placeholder" {
			diags = append(diags, Diagnostic{"warning", "UNSUPPORTED_TRANSFORM", "源旋转未应用", sourceID, nil})
		}
		resultObjects = append(resultObjects, map[string]any{"id": id, "type": typ, "layerId": layer, "parentId": parent, "z": i, "transform": transform, "geometry": geometry, "style": style, "bindings": []any{}, "actions": []any{}, "sourceRef": map[string]any{"format": "HT", "objectId": sourceID}, "compat": map[string]any{"source": json.RawMessage(root.D[i])}})
	}
	scene := map[string]any{"schemaVersion": scada.SceneSchemaVersion, "canvas": map[string]any{"width": width, "height": height}, "mode": mode, "layers": layers, "assets": []any{}, "objects": resultObjects, "compat": map[string]any{"sourceVersion": root.Version, "rootProperties": root.P}}
	b, e := json.Marshal(scene)
	if e != nil {
		return out, e
	}
	// This call only acts on the MGP text metadata diagnostics above. Avoid
	// decoding the generated document a second time for ordinary HT pages.
	if hasMGPTextLayout {
		b, e = applyMGPTextLayout(b, diags)
		if e != nil {
			return out, fmt.Errorf("MGP text layout: %w", e)
		}
	}
	if len(symbols) > 0 {
		inventory, err := json.Marshal(map[string]any{"objects": symbols})
		if err != nil {
			return out, err
		}
		b, e = applyMGPSymbolIdentity(b, inventory, diags)
		if e != nil {
			return out, fmt.Errorf("MGP group identity: %w", e)
		}
	}
	if _, e = scada.Validate(b); e != nil {
		return out, fmt.Errorf("invalid scene: %w", e)
	}
	return Result{Scene: b, Diagnostics: diags, ObjectCount: len(objects)}, nil
}
