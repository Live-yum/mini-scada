// Package maputil 提供 MGP 解码中与 Python dict 对齐的取值辅助函数。
// MGP 转换的参考实现使用动态字典，Go 侧在边界层保持 map[string]any 以便逐字段对照。
package maputil

import (
	"encoding/base64"
	"math"
	"strconv"
)

type Map = map[string]any

func AsMap(value any) (Map, bool) {
	m, ok := value.(Map)
	return m, ok
}

func AsList(value any) ([]any, bool) {
	list, ok := value.([]any)
	return list, ok
}

func Int(value any) (int, bool) {
	switch v := value.(type) {
	case int:
		return v, true
	case int32:
		return int(v), true
	case int64:
		return int(v), true
	case uint32:
		return int(v), true
	case float64:
		if math.IsNaN(v) || math.IsInf(v, 0) || v != math.Trunc(v) {
			return 0, false
		}
		return int(v), true
	case string:
		n, err := strconv.Atoi(v)
		return n, err == nil
	}
	return 0, false
}

func Uint32(value any) (uint32, bool) {
	switch v := value.(type) {
	case uint32:
		return v, true
	case int:
		if v >= 0 && int64(v) <= math.MaxUint32 {
			return uint32(v), true
		}
	case int64:
		if v >= 0 && v <= math.MaxUint32 {
			return uint32(v), true
		}
	case float64:
		if v >= 0 && v <= math.MaxUint32 && v == math.Trunc(v) {
			return uint32(v), true
		}
	}
	return 0, false
}

func Float(value any) (float64, bool) {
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
	case string:
		f, err := strconv.ParseFloat(v, 64)
		return f, err == nil
	}
	return 0, false
}

func String(value any) (string, bool) {
	switch v := value.(type) {
	case string:
		return v, true
	case []byte:
		return string(v), true
	}
	return "", false
}

func Bytes(value any) ([]byte, bool) {
	switch v := value.(type) {
	case []byte:
		return v, true
	case string:
		raw, err := base64.StdEncoding.DecodeString(v)
		return raw, err == nil
	}
	return nil, false
}

func Bool(value any) (bool, bool) {
	switch v := value.(type) {
	case bool:
		return v, true
	case int:
		return v != 0, true
	case uint32:
		return v != 0, true
	case float64:
		return v != 0, true
	}
	return false, false
}

func Get(m Map, key string) any {
	if m == nil {
		return nil
	}
	return m[key]
}

func GetMap(m Map, key string) Map {
	if value, ok := AsMap(m[key]); ok {
		return value
	}
	return nil
}

func GetList(m Map, key string) []any {
	if value, ok := AsList(m[key]); ok {
		return value
	}
	return nil
}

func Str(m Map, key string) string {
	if value, ok := String(m[key]); ok {
		return value
	}
	return ""
}

func MustInt(m Map, key string) int {
	value, _ := Int(m[key])
	return value
}

func MustFloat(m Map, key string) float64 {
	value, _ := Float(m[key])
	return value
}

func MustBytes(m Map, key string) []byte {
	value, _ := Bytes(m[key])
	return value
}

func Set(m Map, key string, value any) {
	m[key] = value
}

// Color 表示 MGP 中的 RGBA：Python 参考实现以 4 元组表示。
func Color(value any) ([4]int, bool) {
	list, ok := AsList(value)
	if !ok || len(list) != 4 {
		return [4]int{}, false
	}
	var out [4]int
	for i := range out {
		n, ok := Int(list[i])
		if !ok || n < 0 || n > 255 {
			return [4]int{}, false
		}
		out[i] = n
	}
	return out, true
}

func ColorList(color [4]int) []any {
	return []any{color[0], color[1], color[2], color[3]}
}
