package convert

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"image"
	"image/png"
	"math"
)

// 本文件移植 ht_exact_overlay.make_png_overlay：把 PNG 放在独立可切换图层，
// 原 HT 图元保留在隐藏图层中继续可编辑。

const (
	editableLayerName = "可编辑图元"
	pngLayerName      = "PNG显示"
	backgroundName    = "MGP 页面背景"
	pngDataPrefix     = "data:image/png;base64,"
)

// MakePNGOverlay 返回外观一致版 HT 数据模型。对应参考实现的 make_png_overlay；
// 参考实现的 png_matched_ht 会再次调用 ht_model 并把其告警作为额外告警返回，
// Go 侧由调用方复用 ExportHT 的告警，因此这里返回空告警列表。
func MakePNGOverlay(model map[string]any, pngBytes []byte) (map[string]any, []string, error) {
	return MakePNGOverlayContext(context.Background(), model, pngBytes)
}

// MakePNGOverlayContext 支持取消；当前阶段在入口检查取消信号。
func MakePNGOverlayContext(ctx context.Context, model map[string]any, pngBytes []byte) (map[string]any, []string, error) {
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	if model == nil {
		return nil, nil, errors.New("HT 数据模型无效")
	}
	if _, ok := model["d"].([]any); !ok {
		return nil, nil, errors.New("HT 数据模型无效")
	}
	copied, err := deepCopyValue(model)
	if err != nil {
		return nil, nil, err
	}
	result := copied.(map[string]any)
	var props map[string]any
	if existing, ok := result["p"]; ok {
		props, ok = existing.(map[string]any)
		if !ok {
			return nil, nil, errors.New("HT 数据模型无效")
		}
	} else {
		props = map[string]any{}
		result["p"] = props
	}
	if pyTruthy(props["layers"]) {
		return nil, nil, errors.New("输入模型已有图层，不能安全覆盖")
	}
	records := result["d"].([]any)
	if len(records) == 0 {
		return nil, nil, errors.New("找不到预期的 MGP 页面背景")
	}
	firstRecord, ok := records[0].(map[string]any)
	if !ok {
		return nil, nil, errors.New("找不到预期的 MGP 页面背景")
	}
	first, ok := firstRecord["p"].(map[string]any)
	if !ok || first["name"] != backgroundName {
		return nil, nil, errors.New("找不到预期的 MGP 页面背景")
	}
	width, widthOK := numeric(first["width"])
	height, heightOK := numeric(first["height"])
	if !widthOK || !heightOK {
		return nil, nil, errors.New("PNG 尺寸与画布不一致")
	}
	if err := verifyPNG(pngBytes, width, height); err != nil {
		return nil, nil, err
	}
	delete(first, "name")
	for _, item := range records {
		record, ok := item.(map[string]any)
		if !ok {
			return nil, nil, errors.New("HT 数据模型无效")
		}
		itemProps, ok := record["p"].(map[string]any)
		if !ok {
			if existing, exists := record["p"]; exists && existing != nil {
				return nil, nil, errors.New("HT 数据模型无效")
			}
			itemProps = map[string]any{}
			record["p"] = itemProps
		}
		itemProps["layer"] = editableLayerName
	}
	ids := make([]int, 0, len(records))
	seen := map[int]bool{}
	for _, item := range records {
		record := item.(map[string]any)
		ident, ok := strictInteger(record["i"])
		if !ok || ident <= 0 || seen[ident] {
			return nil, nil, errors.New("HT 对象 ID 无效或重复")
		}
		seen[ident] = true
		ids = append(ids, ident)
	}
	maxID := ids[0]
	for _, ident := range ids[1:] {
		if ident > maxID {
			maxID = ident
		}
	}
	props["layers"] = []any{
		map[string]any{
			"name":       editableLayerName,
			"visible":    false,
			"selectable": true,
			"movable":    true,
			"editable":   true,
		},
		map[string]any{
			"name":       pngLayerName,
			"visible":    true,
			"selectable": false,
			"movable":    false,
			"editable":   false,
		},
	}
	records = append(records, map[string]any{
		"c": "ht.Node",
		"i": maxID + 1,
		"p": map[string]any{
			"layer":    pngLayerName,
			"position": map[string]any{"x": width / 2, "y": height / 2},
			"width":    width,
			"height":   height,
			"image":    pngDataPrefix + base64.StdEncoding.EncodeToString(pngBytes),
		},
	})
	result["d"] = records
	return result, nil, nil
}

func verifyPNG(data []byte, width, height float64) error {
	config, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return fmt.Errorf("PNG 尺寸与画布不一致：%v", err)
	}
	if format != "png" || float64(config.Width) != width || float64(config.Height) != height {
		return errors.New("PNG 尺寸与画布不一致")
	}
	if _, err := png.Decode(bytes.NewReader(data)); err != nil {
		return fmt.Errorf("PNG 文件校验失败：%v", err)
	}
	return nil
}

// strictInteger 对应 Python 的 isinstance(value, int)：只接受整数类型。
func strictInteger(value any) (int, bool) {
	switch v := value.(type) {
	case int:
		return v, true
	case int8:
		return int(v), true
	case int16:
		return int(v), true
	case int32:
		return int(v), true
	case int64:
		return int(v), true
	case uint:
		return int(v), true
	case uint8:
		return int(v), true
	case uint16:
		return int(v), true
	case uint32:
		return int(v), true
	case uint64:
		return int(v), true
	}
	return 0, false
}

// deepCopyValue 深拷贝 JSON 形态的数据模型。
func deepCopyValue(value any) (any, error) {
	switch v := value.(type) {
	case map[string]any:
		out := make(map[string]any, len(v))
		for key, item := range v {
			copied, err := deepCopyValue(item)
			if err != nil {
				return nil, err
			}
			out[key] = copied
		}
		return out, nil
	case []any:
		out := make([]any, len(v))
		for i, item := range v {
			copied, err := deepCopyValue(item)
			if err != nil {
				return nil, err
			}
			out[i] = copied
		}
		return out, nil
	case []byte:
		out := make([]byte, len(v))
		copy(out, v)
		return out, nil
	case float64:
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return nil, errors.New("HT 数据模型包含无效数值")
		}
		return v, nil
	}
	return value, nil
}
