package convert

import "mini-scada/internal/mgp/geom"

// Source metadata accompanies the HT record but does not execute dynamics or
// assert that any candidate point/feature relation has been verified.
func mgpSymbolMetadata(object map[string]any, source *sourceObject) map[string]any {
	decode := func(key string) string {
		if value, ok := object[key]; ok {
			return geom.Decode(value)
		}
		return ""
	}
	result := map[string]any{"sourcePath": source.path, "name": decode("name"), "libraryName": decode("library_name")}
	if source.groupBounds != nil {
		result["sourceBounds"] = source.groupBounds
	}
	features, _ := objectList(object["features"])
	var relations []any
	for _, feature := range features {
		items, _ := objectList(feature["relations"])
		for _, item := range items {
			name := ""
			if value, ok := feature["name"]; ok {
				name = geom.Decode(value)
			}
			relation := map[string]any{"feature": name}
			for _, key := range []string{"kind", "parent_id", "id", "parameter", "index", "sub_index"} {
				if value, ok := item[key]; ok {
					if _, isBytes := value.([]byte); isBytes {
						value = geom.Decode(value)
					}
					relation[key] = value
				}
			}
			relations = append(relations, relation)
		}
	}
	if len(relations) > 0 {
		result["relations"] = relations
	}
	return result
}
