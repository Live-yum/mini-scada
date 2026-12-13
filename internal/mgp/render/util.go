package render

import (
	"fmt"
	"math"
	"strings"

	"mini-scada/internal/mgp/geom"
	"mini-scada/internal/mgp/internal/maputil"
)

// intValue 从 map[string]any 的数值字段取整数，兼容 JSON 与解析器两种来源。
func intValue(value any) (int, bool) {
	return maputil.Int(value)
}

func floatValue(value any) (float64, bool) {
	return maputil.Float(value)
}

func stringValue(value any) (string, bool) {
	return maputil.String(value)
}

func bytesValue(value any) ([]byte, bool) {
	return maputil.Bytes(value)
}

func boolValue(value any) bool {
	if value == nil {
		return false
	}
	result, ok := maputil.Bool(value)
	return ok && result
}

func mapValue(value any) map[string]any {
	m, _ := maputil.AsMap(value)
	return m
}

func listValue(value any) []any {
	list, _ := maputil.AsList(value)
	return list
}

// getInt 对应 Python 的 obj.get(key, default) 后按整数使用。
func getInt(object map[string]any, key string, fallback int) int {
	if value, ok := intValue(object[key]); ok {
		return value
	}
	return fallback
}

// getFloat 对应 Python 的 obj.get(key, default) 后按浮点数使用。
func getFloat(object map[string]any, key string, fallback float64) float64 {
	if value, ok := floatValue(object[key]); ok {
		return value
	}
	return fallback
}

// getList 返回列表字段，缺失时返回 nil。
func getList(object map[string]any, key string) []any {
	return listValue(object[key])
}

// numberList 把 []any 数值列表转换为 []float64。
func numberList(value any) ([]float64, bool) {
	list, ok := maputil.AsList(value)
	if !ok {
		return nil, false
	}
	out := make([]float64, len(list))
	for i, item := range list {
		number, ok := floatValue(item)
		if !ok {
			return nil, false
		}
		out[i] = number
	}
	return out, true
}

// decodedColor 从解码样式里的颜色列表取 RGBA。
func decodedColor(m map[string]any, key string) (color, error) {
	values, ok := maputil.AsList(m[key])
	if !ok {
		return color{}, fmt.Errorf("缺少颜色字段 %s", key)
	}
	return colorOf(values)
}

// styleOf 读取图元的颜色样式，语义对应 static_render._style。
// 优先使用原始 40 字节（与 Python 完全一致），缺失时退回 *_decoded 字典。
func styleOf(object map[string]any, key string) (map[string]any, error) {
	if raw, ok := bytesValue(object[key]); ok && len(raw) == 40 {
		return geom.Style(raw)
	}
	decoded := mapValue(object[key+"_decoded"])
	if decoded == nil {
		return nil, fmt.Errorf("缺少颜色样式字段 %s", key)
	}
	start, err := decodedColor(decoded, "start_color")
	if err != nil {
		return nil, err
	}
	end, err := decodedColor(decoded, "end_color")
	if err != nil {
		return nil, err
	}
	style := map[string]any{
		"fill":     getInt(decoded, "filled", 0),
		"brush":    getInt(decoded, "brush_type", 0),
		"center":   getInt(decoded, "to_center", 0),
		"end":      colorValues(end),
		"hatch":    getInt(decoded, "hatch_style", 0),
		"pattern":  getInt(decoded, "style", 0),
		"gradient": getInt(decoded, "gradient_mode", 0),
		"start":    colorValues(start),
		"cx":       getFloat(decoded, "center_x", 0.5),
		"cy":       getFloat(decoded, "center_y", 0.5),
	}
	return style, nil
}

func colorValues(value color) []any {
	return []any{value[0], value[1], value[2], value[3]}
}

// styleColor 取样式里的颜色字段（start / end）。
func styleColor(style map[string]any, key string) (color, bool) {
	values, ok := maputil.AsList(style[key])
	if !ok {
		return color{}, false
	}
	result, err := colorOf(values)
	if err != nil {
		return color{}, false
	}
	return result, true
}

// styleInt 取样式里的整数字段。
func styleInt(style map[string]any, key string, fallback int) int {
	value, ok := intValue(style[key])
	if !ok {
		return fallback
	}
	return value
}

// styleFloat 取样式里的浮点字段。
func styleFloat(style map[string]any, key string, fallback float64) float64 {
	value, ok := floatValue(style[key])
	if !ok {
		return fallback
	}
	return value
}

// points8 把 points 字段转换为 4 或 8 个坐标（对应 static_render._geometry）。
func points8(object map[string]any) ([]float64, error) {
	values, ok := numberList(object["points"])
	if !ok || (len(values) != 4 && len(values) != 8) {
		return nil, fmt.Errorf("坐标无效")
	}
	for _, value := range values {
		if math.IsNaN(value) || math.IsInf(value, 0) || math.Abs(value) > 100000 {
			return nil, fmt.Errorf("坐标无效")
		}
	}
	return values, nil
}

// pointsPairs 把二维点列表字段转换为 [][2]float64（类型 29/35 使用）。
func pointsPairs(object map[string]any) ([][2]float64, error) {
	raw, ok := maputil.AsList(object["points"])
	if !ok {
		return nil, fmt.Errorf("缺少字段 points")
	}
	out := make([][2]float64, len(raw))
	for i, item := range raw {
		pair, ok := maputil.AsList(item)
		if !ok || len(pair) != 2 {
			return nil, fmt.Errorf("多点图元坐标无效")
		}
		x, ok1 := floatValue(pair[0])
		y, ok2 := floatValue(pair[1])
		if !ok1 || !ok2 || !finite(x) || !finite(y) || math.Abs(x) > 100000 || math.Abs(y) > 100000 {
			return nil, fmt.Errorf("多点图元坐标无效")
		}
		out[i] = [2]float64{x, y}
	}
	return out, nil
}

func finite(value float64) bool {
	return !math.IsNaN(value) && !math.IsInf(value, 0)
}

// transformPoints 把局部坐标点按矩阵和缩放变换到输出像素坐标。
func transformPoints(points [][2]float64, matrix [6]float64, scale float64) [][2]float64 {
	out := make([][2]float64, len(points))
	for i, point := range points {
		x, y := geom.Point(matrix, point[0], point[1])
		out[i] = [2]float64{x * scale, y * scale}
	}
	return out
}

func flattenPairs(values []float64) [][2]float64 {
	out := make([][2]float64, 0, len(values)/2)
	for i := 0; i+1 < len(values); i += 2 {
		out = append(out, [2]float64{values[i], values[i+1]})
	}
	return out
}

// reasons 按插入顺序收集渲染报告，对应 Python 的 defaultdict(list)。
type reasons struct {
	order []string
	items map[string][]string
}

func newReasons() *reasons {
	return &reasons{items: map[string][]string{}}
}

func (r *reasons) add(reason, id string) {
	if _, ok := r.items[reason]; !ok {
		r.order = append(r.order, reason)
	}
	r.items[reason] = append(r.items[reason], id)
}

func (r *reasons) report() []string {
	out := make([]string, 0, len(r.order))
	for _, reason := range r.order {
		ids := r.items[reason]
		shown := ids
		suffix := ""
		if len(ids) > 5 {
			shown = ids[:5]
			suffix = " 等"
		}
		out = append(out, fmt.Sprintf("%s：%d 项（ID %s%s）", reason, len(ids), strings.Join(shown, ", "), suffix))
	}
	return out
}

// warningFunc 是单个图元的告警回调；同一图元的同一语句只记录一次。
type warningFunc func(message string)

func newObjectWarnings(reasons *reasons, ident string) warningFunc {
	seen := map[string]bool{}
	return func(message string) {
		if seen[message] {
			return
		}
		seen[message] = true
		reasons.add(message, ident)
	}
}

func identText(object map[string]any) string {
	if value, ok := object["id"]; ok {
		switch v := value.(type) {
		case string:
			return v
		default:
			if n, ok := maputil.Int(value); ok {
				return fmt.Sprintf("%d", n)
			}
			return fmt.Sprint(v)
		}
	}
	return "?"
}
