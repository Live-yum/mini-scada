package convert

import (
	"fmt"
	"math"
	"reflect"
	"strconv"

	"mini-scada/internal/mgp/geom"
)

// 本文件集中处理 Python 参考实现里依赖动态类型的行为（真值判断、数值/颜色
// 提取、str() 输出），使移植代码可以同时接受 parse 包产出的 Go 值（int、
// []byte 等）和从 JSON 参考数据还原的值（float64、[]byte）。

// pyTruthy 对应 Python 的 if value: 判断。
func pyTruthy(value any) bool {
	switch v := value.(type) {
	case nil:
		return false
	case bool:
		return v
	case string:
		return v != ""
	case []byte:
		return len(v) > 0
	case int:
		return v != 0
	case int8:
		return v != 0
	case int16:
		return v != 0
	case int32:
		return v != 0
	case int64:
		return v != 0
	case uint:
		return v != 0
	case uint8:
		return v != 0
	case uint16:
		return v != 0
	case uint32:
		return v != 0
	case uint64:
		return v != 0
	case float32:
		return v != 0
	case float64:
		return v != 0
	case []any:
		return len(v) > 0
	case map[string]any:
		return len(v) > 0
	}
	rv := reflect.ValueOf(value)
	switch rv.Kind() {
	case reflect.Slice, reflect.Array, reflect.Map:
		return rv.Len() > 0
	}
	return true
}

// pyStr 近似 Python 的 str(value)，用于告警条目和错误信息。
func pyStr(value any) string {
	switch v := value.(type) {
	case nil:
		return "None"
	case string:
		return v
	case bool:
		if v {
			return "True"
		}
		return "False"
	case float64:
		return strconv.FormatFloat(v, 'g', -1, 64)
	case float32:
		return strconv.FormatFloat(float64(v), 'g', -1, 64)
	case int:
		return strconv.Itoa(v)
	case int8, int16, int32, int64:
		return strconv.FormatInt(reflect.ValueOf(v).Int(), 10)
	case uint, uint8, uint16, uint32, uint64:
		return strconv.FormatUint(reflect.ValueOf(v).Uint(), 10)
	case []byte:
		return string(v)
	}
	return fmt.Sprint(value)
}

// numeric 提取 Python 中可参与算术的数值。
func numeric(value any) (float64, bool) {
	switch v := value.(type) {
	case float64:
		return v, true
	case float32:
		return float64(v), true
	case int:
		return float64(v), true
	case int8:
		return float64(v), true
	case int16:
		return float64(v), true
	case int32:
		return float64(v), true
	case int64:
		return float64(v), true
	case uint:
		return float64(v), true
	case uint8:
		return float64(v), true
	case uint16:
		return float64(v), true
	case uint32:
		return float64(v), true
	case uint64:
		return float64(v), true
	}
	return 0, false
}

// integer 对应 Python 的 int(value)（对浮点数向零截断）。
func integer(value any) (int, bool) {
	number, ok := numeric(value)
	if !ok || math.IsNaN(number) || math.IsInf(number, 0) {
		return 0, false
	}
	return int(number), true
}

func finite(number float64) bool {
	return !math.IsNaN(number) && !math.IsInf(number, 0)
}

// prop 读取对象字段，保持“键是否存在”的信息。
func prop(object map[string]any, key string) (any, bool) {
	value, ok := object[key]
	return value, ok
}

// mustProp 对应 Python 的 obj[key]，缺失时返回 KeyError 风格的错误文本。
func mustProp(object map[string]any, key string) (any, error) {
	value, ok := object[key]
	if !ok {
		return nil, fmt.Errorf("'%s'", key)
	}
	return value, nil
}

// mustNum 对应 obj[key] 的数值读取。
func mustNum(object map[string]any, key string) (float64, error) {
	value, err := mustProp(object, key)
	if err != nil {
		return 0, err
	}
	number, ok := numeric(value)
	if !ok {
		return 0, fmt.Errorf("unsupported operand type(s) for numeric value %q", key)
	}
	return number, nil
}

// numProp 对应 obj.get(key, def)。键存在但不是数值时返回错误（参考实现会抛
// TypeError，最终被 safe_convert 记为对象转换失败）。
func numProp(object map[string]any, key string, def float64) (float64, error) {
	value, ok := object[key]
	if !ok {
		return def, nil
	}
	number, ok := numeric(value)
	if !ok {
		return 0, fmt.Errorf("unsupported operand type(s) for numeric value %q", key)
	}
	return number, nil
}

// optionalNumber 对应 obj.get(key, def) 的数值语义：缺省返回默认值，存在但
// 非数值时返回 ok=false（参考实现随后按“未知值”回退）。
func optionalNumber(object map[string]any, key string, def float64) (float64, bool) {
	value, ok := object[key]
	if !ok {
		return def, true
	}
	return numeric(value)
}

// intProp 对应 obj.get(key, def) 后按整数使用。
func intProp(object map[string]any, key string, def int) (int, error) {
	value, ok := object[key]
	if !ok {
		return def, nil
	}
	number, ok := integer(value)
	if !ok {
		return 0, fmt.Errorf("unsupported operand type(s) for integer value %q", key)
	}
	return number, nil
}

// boolProp 对应 obj.get(key, def) 的真值判断。
func boolProp(object map[string]any, key string, def bool) bool {
	value, ok := object[key]
	if !ok {
		return def
	}
	return pyTruthy(value)
}

// colorBytes 对应 static_render._color：解析 4 字节 GDI+ 颜色。
func colorBytes(raw []byte) ([4]int, error) {
	if len(raw) != 4 {
		return [4]int{}, fmt.Errorf("颜色长度不是4字节")
	}
	b, g, r, a := int(raw[0]), int(raw[1]), int(raw[2]), int(raw[3])
	if a != 0 {
		return [4]int{r, g, b, a}, nil
	}
	return [4]int{b, g, r, 255}, nil
}

// colorValue 接受参考数据中的颜色表示（[]byte 或 4 元素列表）。
func colorValue(value any) ([4]int, error) {
	switch raw := value.(type) {
	case []byte:
		return colorBytes(raw)
	case []any:
		if len(raw) != 4 {
			return [4]int{}, fmt.Errorf("颜色长度不是4字节")
		}
		var color [4]int
		for i, item := range raw {
			number, ok := numeric(item)
			if !ok {
				return [4]int{}, fmt.Errorf("颜色长度不是4字节")
			}
			color[i] = int(number)
		}
		return color, nil
	}
	rv := reflect.ValueOf(value)
	if (rv.Kind() == reflect.Slice || rv.Kind() == reflect.Array) && rv.Len() == 4 {
		var color [4]int
		for i := 0; i < 4; i++ {
			number, ok := numeric(rv.Index(i).Interface())
			if !ok {
				return [4]int{}, fmt.Errorf("颜色长度不是4字节")
			}
			color[i] = int(number)
		}
		return color, nil
	}
	return [4]int{}, fmt.Errorf("颜色长度不是4字节")
}

// styleValue 对应 static_render._style：解析 40 字节颜色样式。
func styleValue(value any) (map[string]any, error) {
	raw, ok := value.([]byte)
	if !ok {
		return nil, fmt.Errorf("颜色样式长度不是40字节")
	}
	return geom.Style(raw)
}

// numberList 把参考数据里的数值序列（[]any、[]float64、[]byte）转成 float64。
func numberList(value any) ([]float64, error) {
	switch raw := value.(type) {
	case nil:
		return nil, nil
	case []float64:
		return raw, nil
	case []float32:
		out := make([]float64, len(raw))
		for i, item := range raw {
			out[i] = float64(item)
		}
		return out, nil
	case []int:
		out := make([]float64, len(raw))
		for i, item := range raw {
			out[i] = float64(item)
		}
		return out, nil
	case []byte:
		out := make([]float64, len(raw))
		for i, item := range raw {
			out[i] = float64(item)
		}
		return out, nil
	case []any:
		out := make([]float64, len(raw))
		for i, item := range raw {
			number, ok := numeric(item)
			if !ok {
				return nil, fmt.Errorf("数值序列包含非数值")
			}
			out[i] = number
		}
		return out, nil
	}
	rv := reflect.ValueOf(value)
	if rv.Kind() == reflect.Slice || rv.Kind() == reflect.Array {
		out := make([]float64, rv.Len())
		for i := 0; i < rv.Len(); i++ {
			number, ok := numeric(rv.Index(i).Interface())
			if !ok {
				return nil, fmt.Errorf("数值序列包含非数值")
			}
			out[i] = number
		}
		return out, nil
	}
	return nil, fmt.Errorf("数值序列类型无效")
}

// stringList 把参考数据里的字符串序列转成 []string。
func stringList(value any) []string {
	switch raw := value.(type) {
	case nil:
		return nil
	case []string:
		return raw
	case []any:
		out := make([]string, len(raw))
		for i, item := range raw {
			out[i] = pyStr(item)
		}
		return out
	case string:
		return []string{raw}
	}
	return nil
}

// objectList 把参考数据里的对象序列转成 []map[string]any。
func objectList(value any) ([]map[string]any, error) {
	switch raw := value.(type) {
	case nil:
		return nil, nil
	case []map[string]any:
		return raw, nil
	case []any:
		out := make([]map[string]any, len(raw))
		for i, item := range raw {
			object, ok := item.(map[string]any)
			if !ok {
				return nil, fmt.Errorf("对象序列包含非对象")
			}
			out[i] = object
		}
		return out, nil
	}
	return nil, fmt.Errorf("对象序列类型无效")
}

// numericEqual 对应 Python 的 == 比较，用于 parsed/expected 等。
func numericEqual(left, right any) bool {
	if left == nil && right == nil {
		return true
	}
	if a, ok := numeric(left); ok {
		if b, ok := numeric(right); ok {
			return a == b
		}
		return false
	}
	if _, ok := numeric(right); ok {
		return false
	}
	return reflect.DeepEqual(left, right)
}
