package importer

import (
	"encoding/json"
	"math"
)

// htMGPSymbolEvidence keeps the HT parent hierarchy and associates source
// identity with the exact generated object. Source relations remain inert in
// compat.source; they are never interpreted as verified bindings.
func htMGPSymbolEvidence(o htObject, target string, sourceID any) (map[string]any, Diagnostic) {
	var symbol struct {
		Path    string          `json:"sourcePath"`
		Name    string          `json:"name"`
		Library string          `json:"libraryName"`
		Bounds  json.RawMessage `json:"sourceBounds"`
	}
	if !mgpExactNumber(o.A["mgp.type"], 33) || len(o.A["mgp.id"]) == 0 || json.Unmarshal(o.A["mgp.symbol"], &symbol) != nil || symbol.Path == "" || len(symbol.Path) > 1024 || len(symbol.Name) > 512 || len(symbol.Library) == 0 || len(symbol.Library) > 512 {
		return nil, Diagnostic{}
	}
	item := map[string]any{"path": symbol.Path, "objectId": o.A["mgp.id"], "type": 33, "name": symbol.Name, "libraryName": symbol.Library}
	details := map[string]any{"sourcePath": symbol.Path, "sourceType": 33, "targetObjectIds": []string{target}}
	var bounds map[string]json.RawMessage
	if json.Unmarshal(symbol.Bounds, &bounds) == nil && len(bounds) == 4 {
		valid := true
		for _, field := range []string{"x", "y", "width", "height"} {
			value, ok := number(bounds, field)
			if !ok || math.Abs(value) > 100000 || ((field == "width" || field == "height") && value <= 0) {
				valid = false
			}
		}
		if valid {
			details["sourceGroupBounds"] = symbol.Bounds
		}
	}
	encoded, _ := json.Marshal(details)
	return item, Diagnostic{Severity: "warning", Code: "MODEL_WARNING", Message: "HT 中保留了 MGP 组合来源；动态关联仅供复核，未自动绑定", SourceObjectID: sourceID, Details: encoded}
}
