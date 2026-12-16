package mgp

import "context"

const compactWorkerMinHTRecords = 4096

// Use the converter's known flat, solid rectangle record shape as a positive
// selection signal, not as content validation. Unknown shapes fall back to
// the established path; both outcomes retain the parent-side validation.
func isLargePlainRectangleHT(ctx context.Context, model any) bool {
	root, ok := model.(map[string]any)
	if !ok || len(root) != 3 || root["v"] != "8.1.3" {
		return false
	}
	props, ok := root["p"].(map[string]any)
	if !ok || len(props) != 2 || props["autoAdjustIndex"] != true || props["hierarchicalRendering"] != false {
		return false
	}
	records, ok := root["d"].([]any)
	if !ok || len(records) < compactWorkerMinHTRecords {
		return false
	}
	for i, raw := range records {
		if i%256 == 0 && ctx.Err() != nil {
			return false
		}
		record, ok := raw.(map[string]any)
		if !ok || record["i"] != i+1 {
			return false
		}
		p, ok := record["p"].(map[string]any)
		if !ok || p["position"] == nil || p["width"] == nil || p["height"] == nil {
			return false
		}
		if _, found := p["image"]; found {
			return false
		}
		style, ok := record["s"].(map[string]any)
		if !ok || len(style) != 3 || style["shape.background"] == nil || style["shape.border.width"] == nil {
			return false
		}
		if i == 0 {
			if len(record) != 4 || record["c"] != "ht.Node" || len(p) != 4 ||
				p["name"] != "MGP 页面背景" || style["shape"] != "rect" {
				return false
			}
			continue
		}
		source, ok := record["a"].(map[string]any)
		if !ok || len(source) != 2 || source["mgp.type"] != 23 || source["mgp.id"] == nil ||
			len(record) != 5 || record["c"] != "ht.Shape" || len(p) != 5 ||
			p["closePath"] != true || p["points"] == nil || style["shape.border.color"] == nil {
			return false
		}
	}
	return true
}
