// Package golden 装载并规范化 Python 转换器生成的参考 JSON。
// Python 参考实现把 bytes 编码为 {"$b64": "..."}；Go 侧字段是 []byte，会被
// encoding/json 编码为 base64 字符串，因此比较前把包装替换为字符串即可。
package golden

import (
	"encoding/json"
	"fmt"
	"os"
)

// Normalize 递归解开 {"$b64": "..."} 包装，其他值保持不变。
func Normalize(value any) any {
	switch v := value.(type) {
	case map[string]any:
		if len(v) == 1 {
			if raw, ok := v["$b64"].(string); ok {
				return raw
			}
		}
		out := make(map[string]any, len(v))
		for key, item := range v {
			out[key] = Normalize(item)
		}
		return out
	case []any:
		out := make([]any, len(v))
		for i, item := range v {
			out[i] = Normalize(item)
		}
		return out
	default:
		return value
	}
}

// Load 读取参考 JSON 并递归规范化。
func Load(path string) (any, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var value any
	if err := json.Unmarshal(raw, &value); err != nil {
		return nil, fmt.Errorf("解析参考 JSON %s: %w", path, err)
	}
	return Normalize(value), nil
}

// LoadMap 读取对象型参考 JSON。
func LoadMap(path string) (map[string]any, error) {
	value, err := Load(path)
	if err != nil {
		return nil, err
	}
	m, ok := value.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("参考 JSON %s 不是对象", path)
	}
	return m, nil
}
