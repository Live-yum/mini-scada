// Package geom 提供 Python 参考实现 static_render 中与几何/样式/文本解码相关的
// 共享辅助函数，供 convert（HT 模型）与 render（PNG 预览）子包复用。
package geom

import (
	"encoding/binary"
	"fmt"
	"math"

	"golang.org/x/text/encoding/simplifiedchinese"

	"mini-scada/internal/mgp/parse"
)

// Color 对应 static_render._color：输入 4 字节，返回 RGBA。
func Color(data []byte) ([4]int, error) {
	if len(data) != 4 {
		return [4]int{}, fmt.Errorf("颜色长度不是4字节")
	}
	b, g, r, a := int(data[0]), int(data[1]), int(data[2]), int(data[3])
	if a != 0 {
		return [4]int{r, g, b, a}, nil
	}
	return [4]int{b, g, r, 255}, nil
}

// Style 对应 static_render._style：解析 40 字节颜色样式。
func Style(data []byte) (map[string]any, error) {
	if len(data) != 40 {
		return nil, fmt.Errorf("颜色样式长度不是40字节")
	}
	fill := int(binary.LittleEndian.Uint32(data[0:4]))
	brush := int(binary.LittleEndian.Uint32(data[4:8]))
	center := int(binary.LittleEndian.Uint32(data[8:12]))
	end, err := Color(data[12:16])
	if err != nil {
		return nil, err
	}
	hatch := int(binary.LittleEndian.Uint32(data[16:20]))
	pattern := int(binary.LittleEndian.Uint32(data[20:24]))
	gradient := int(binary.LittleEndian.Uint32(data[24:28]))
	start, err := Color(data[28:32])
	if err != nil {
		return nil, err
	}
	cx := float64(math.Float32frombits(binary.LittleEndian.Uint32(data[32:36])))
	cy := float64(math.Float32frombits(binary.LittleEndian.Uint32(data[36:40])))
	return map[string]any{
		"fill":     fill,
		"brush":    brush,
		"center":   center,
		"end":      colorList(end),
		"hatch":    hatch,
		"pattern":  pattern,
		"gradient": gradient,
		"start":    colorList(start),
		"cx":       cx,
		"cy":       cy,
	}, nil
}

func colorList(color [4]int) []any {
	return []any{color[0], color[1], color[2], color[3]}
}

// Decode 对应 static_render._decode：bytes 按 GBK 解码，其他转字符串。
func Decode(value any) string {
	switch v := value.(type) {
	case []byte:
		decoded, err := simplifiedchinese.GBK.NewDecoder().Bytes(v)
		if err != nil {
			return string(v)
		}
		return string(decoded)
	case string:
		return v
	default:
		if value == nil {
			return ""
		}
		return fmt.Sprint(value)
	}
}

// Geometry 对应 static_render._geometry：校验 4 或 8 个有限坐标。
func Geometry(object map[string]any) ([]float64, error) {
	raw, ok := object["points"].([]any)
	if !ok || (len(raw) != 4 && len(raw) != 8) {
		return nil, fmt.Errorf("坐标无效")
	}
	points := make([]float64, len(raw))
	for i, value := range raw {
		number, ok := asFloat(value)
		if !ok || math.IsNaN(number) || math.IsInf(number, 0) || math.Abs(number) > 100000 {
			return nil, fmt.Errorf("坐标无效")
		}
		points[i] = number
	}
	return points, nil
}

// CurvedPoints 对应 static_render._curved_points：points 为扁平坐标
// [x0,y0,x1,y1,...]（供栅格化/HT 导出复用），按 GDI+ 张力展开基数样条。
func CurvedPoints(points []float64, tension float64, closed bool) ([][2]float64, error) {
	count := len(points) / 2
	if count < 3 {
		out := make([][2]float64, count)
		for i := 0; i < count; i++ {
			out[i] = [2]float64{points[i*2], points[i*2+1]}
		}
		return out, nil
	}
	if math.IsNaN(tension) || math.IsInf(tension, 0) || math.Abs(tension) > 1000 {
		return nil, fmt.Errorf("曲线张力无效")
	}
	at := func(index int) [2]float64 {
		index = ((index % count) + count) % count
		return [2]float64{points[index*2], points[index*2+1]}
	}
	result := make([][2]float64, 0, count*12+1)
	for i := 0; i < count; i++ {
		if !closed && i == count-1 {
			break
		}
		var p0 [2]float64
		if closed || i > 0 {
			p0 = at(i - 1)
		} else {
			p0 = at(0)
		}
		p1, p2 := at(i), at(i+1)
		var p3 [2]float64
		if closed || i+2 < count {
			p3 = at(i + 2)
		} else {
			p3 = at(count - 1)
		}
		for j := 0; j < 12; j++ {
			t := float64(j) / 12
			h00 := 2*t*t*t - 3*t*t + 1
			h10 := t*t*t - 2*t*t + t
			h01 := -2*t*t*t + 3*t*t
			h11 := t*t*t - t*t
			result = append(result, [2]float64{
				h00*p1[0] + h10*tension*(p2[0]-p0[0]) + h01*p2[0] + h11*tension*(p3[0]-p1[0]),
				h00*p1[1] + h10*tension*(p2[1]-p0[1]) + h01*p2[1] + h11*tension*(p3[1]-p1[1]),
			})
		}
	}
	if closed {
		result = append(result, at(0))
	} else {
		result = append(result, at(count-1))
	}
	return result, nil
}

// Point 与 Matrix 是 parse 包几何函数的别名，保持与参考实现同名调用习惯。
func Point(matrix [6]float64, x, y float64) (float64, float64) {
	return parse.TransformPoint(matrix, x, y)
}

// Matrix 计算图元叠加父组合后的变换矩阵。
func Matrix(object map[string]any, parent [6]float64, warn func(string)) ([6]float64, error) {
	return parse.ObjectMatrix(object, parent, warn)
}

// Identity 是单位矩阵。
var Identity = parse.Identity

func asFloat(value any) (float64, bool) {
	switch v := value.(type) {
	case float64:
		return v, true
	case float32:
		return float64(v), true
	case int:
		return float64(v), true
	case int32:
		return float64(v), true
	case int64:
		return float64(v), true
	case uint32:
		return float64(v), true
	}
	return 0, false
}
