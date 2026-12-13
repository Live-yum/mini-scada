package mgp

import (
	"context"
	"fmt"
	"sort"
	"strconv"

	"mini-scada/internal/mgp/geom"
	"mini-scada/internal/mgp/internal/maputil"
	"mini-scada/internal/mgp/lang"
)

// SourceInventory describes observed file features, not rendering support.
// It recursively includes hidden objects and children of unsupported groups.
// Neither a candidate tag nor a parsed dynamic implies a confirmed binding.
type SourceInventory struct {
	TopLevelObjects  int              `json:"topLevelObjects"`
	RecursiveObjects int              `json:"recursiveObjects"`
	MaxDepth         int              `json:"maxDepth"`
	Kinds            map[string]int   `json:"kinds"`
	FeatureCounts    map[string]int   `json:"featureCounts"`
	TemplateName     string           `json:"templateName,omitempty"`
	Objects          []SourceFeatures `json:"objects"`
}

type SourceFeatures struct {
	Path        string           `json:"path"`
	ParentPath  string           `json:"parentPath,omitempty"`
	ID          any              `json:"objectId"`
	Type        any              `json:"type"`
	Name        string           `json:"name,omitempty"`
	LibraryName string           `json:"libraryName,omitempty"`
	EndOffset   any              `json:"sourceEndOffset,omitempty"`
	Depth       int              `json:"depth"`
	Features    []string         `json:"features"`
	Relations   []SourceRelation `json:"relations,omitempty"`
}

// Candidate paths are structural evidence only. A unique ID in the subtree
// does not prove how the original application evaluates a feature relation.
type SourceRelation struct {
	Feature        string   `json:"feature"`
	Kind           any      `json:"kind"`
	ParentID       any      `json:"parentId"`
	TargetID       any      `json:"targetId"`
	Parameter      string   `json:"parameter,omitempty"`
	Index          any      `json:"index,omitempty"`
	SubIndex       any      `json:"subIndex,omitempty"`
	CandidateCount int      `json:"candidateCount"`
	CandidatePaths []string `json:"candidatePaths"`
}

// InspectGraphContext is independent of the renderer, so a skipped or hidden
// subtree remains visible in the conversion's audit report.
func InspectGraphContext(ctx context.Context, graph Graph) (SourceInventory, error) {
	result := SourceInventory{Kinds: map[string]int{}, FeatureCounts: map[string]int{}, Objects: []SourceFeatures{}}
	result.TemplateName = geom.Decode(graph["template_name"])
	objects, _ := graph["objects"].([]any)
	result.TopLevelObjects = len(objects)
	type candidates struct {
		count int
		paths []string
	}
	indexes := map[string]map[int]*candidates{}
	type pending struct {
		index  int
		object map[string]any
	}
	var groups []pending
	var walk func([]any, string, string, int, []string) error
	walk = func(items []any, prefix, parent string, depth int, ancestors []string) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if depth > 32 {
			return fmt.Errorf("MGP 特征清单：图元嵌套超过限制")
		}
		for index, raw := range items {
			if result.RecursiveObjects%64 == 0 {
				if err := ctx.Err(); err != nil {
					return err
				}
			}
			if result.RecursiveObjects >= 100000 {
				return fmt.Errorf("MGP 特征清单：图元数量超过限制")
			}
			object, ok := raw.(map[string]any)
			if !ok {
				return fmt.Errorf("MGP 特征清单：图元结构无效")
			}
			path := fmt.Sprintf("%s/%d", prefix, index)
			kind, _ := maputil.Int(object["type"])
			if id, ok := maputil.Int(object["id"]); ok {
				for _, ancestor := range ancestors {
					byID := indexes[ancestor]
					entry := byID[id]
					if entry == nil {
						entry = &candidates{}
						byID[id] = entry
					}
					entry.count++
					if len(entry.paths) < 8 {
						entry.paths = append(entry.paths, path)
					}
				}
			}
			result.Kinds[strconv.Itoa(kind)]++
			features := sourceFeatures(object, kind)
			for _, feature := range features {
				result.FeatureCounts[feature]++
			}
			result.Objects = append(result.Objects, SourceFeatures{Path: path, ParentPath: parent, ID: object["id"], Type: object["type"], Name: geom.Decode(object["name"]), LibraryName: geom.Decode(object["library_name"]), EndOffset: object["next_offset"], Depth: depth, Features: features})
			if kind == 33 {
				indexes[path] = map[int]*candidates{}
				// Some feature relations refer to the group itself, not a
				// descendant. Keep it in this group's scope as a candidate.
				if id, ok := maputil.Int(object["id"]); ok {
					indexes[path][id] = &candidates{count: 1, paths: []string{path}}
				}
				groups = append(groups, pending{index: len(result.Objects) - 1, object: object})
			}
			result.RecursiveObjects++
			if depth > result.MaxDepth {
				result.MaxDepth = depth
			}
			children, _ := object["children"].([]any)
			if len(children) > 0 {
				childAncestors := ancestors
				if kind == 33 {
					childAncestors = append(append([]string{}, ancestors...), path)
				}
				if err := walk(children, path+"/children", path, depth+1, childAncestors); err != nil {
					return err
				}
			}
		}
		return nil
	}
	if err := walk(objects, "objects", "", 0, nil); err != nil {
		return result, err
	}
	const maxRelations = 100000
	relationCount := 0
	for _, group := range groups {
		features, _ := group.object["features"].([]any)
		for _, raw := range features {
			feature, ok := raw.(map[string]any)
			if !ok {
				continue
			}
			relations, _ := feature["relations"].([]any)
			for _, rawRelation := range relations {
				if relationCount >= maxRelations {
					return result, fmt.Errorf("MGP 特征清单：符号关联数量超过限制")
				}
				if relationCount%64 == 0 {
					if err := ctx.Err(); err != nil {
						return result, err
					}
				}
				relation, ok := rawRelation.(map[string]any)
				if !ok {
					continue
				}
				r := SourceRelation{Feature: geom.Decode(feature["name"]), Kind: relation["kind"], ParentID: relation["parent_id"], TargetID: relation["id"], Parameter: geom.Decode(relation["parameter"]), Index: relation["index"], SubIndex: relation["sub_index"], CandidatePaths: []string{}}
				if id, ok := maputil.Int(relation["id"]); ok {
					if found := indexes[result.Objects[group.index].Path][id]; found != nil {
						r.CandidateCount = found.count
						r.CandidatePaths = found.paths
					}
				}
				result.Objects[group.index].Relations = append(result.Objects[group.index].Relations, r)
				relationCount++
			}
		}
	}
	return result, nil
}

func sourceFeatures(object map[string]any, kind int) []string {
	flags := map[string]bool{}
	for _, field := range []string{"dynamics", "interactions", "animation_count", "event_code", "blink", "apc", "features", "schemes", "change_count"} {
		if sourceNonempty(object[field]) {
			flags[field] = true
		}
	}
	if visible, valid := maputil.Bool(object["visible"]); valid && !visible {
		flags["hidden"] = true
	}
	if angle, valid := maputil.Float(object["rotate_angle"]); valid && angle != 0 {
		flags["rotation"] = true
	}
	if mirror, valid := maputil.Int(object["mirror"]); valid && mirror != 0 {
		flags["mirror"] = true
	}
	if alpha, valid := maputil.Int(object["pen_alpha"]); valid && alpha != 255 {
		flags["independentPenAlpha"] = true
	}
	if dash, valid := maputil.Int(object["dash_style"]); valid && dash >= 1 && dash <= 4 {
		flags["dash"] = true
	}
	for _, styleKey := range []string{"pen_style_decoded", "fill_style_decoded", "pipe_inside_decoded", "pipe_outside_decoded"} {
		style, ok := object[styleKey].(map[string]any)
		if !ok {
			continue
		}
		if brush, valid := maputil.Int(style["brush_type"]); valid && brush != 0 {
			flags["nonSolidBrush"] = true
		}
		for _, colorKey := range []string{"start_color", "end_color"} {
			if color, valid := maputil.Color(style[colorKey]); valid && color[3] != 255 {
				flags["rgbaAlpha"] = true
			}
		}
	}
	if rawColor, ok := object["color"].([]byte); ok {
		if color, err := geom.Color(rawColor); err == nil && color[3] != 255 {
			flags["rgbaAlpha"] = true
		}
	}
	if kind == 32 && (sourceNonempty(object["image_data"]) || sourceNonempty(object["old_image"])) {
		flags["embeddedImage"] = true
	}
	if kind == 35 {
		flags["curve"] = true
	}
	if kind == 40 {
		flags["pipe"] = true
	}
	if kind == 33 {
		flags["group"] = true
	}
	if kind == 34 {
		flags["buttonStates"] = true
	}
	if lang.PlaceholderPattern.MatchString(geom.Decode(object["content"])) {
		flags["languagePlaceholder"] = true
	}
	features := make([]string, 0, len(flags))
	for feature := range flags {
		features = append(features, feature)
	}
	sort.Strings(features)
	return features
}

func sourceNonempty(value any) bool {
	switch v := value.(type) {
	case nil:
		return false
	case []any:
		return len(v) > 0
	case []string:
		return len(v) > 0
	case []byte:
		return len(v) > 0
	case string:
		return len(v) > 0
	case map[string]any:
		return len(v) > 0
	default:
		if result, valid := maputil.Bool(value); valid {
			return result
		}
		if result, valid := maputil.Float(value); valid {
			return result != 0
		}
		return true
	}
}
