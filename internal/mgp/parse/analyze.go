package parse

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"math"
)

// Types 对应参考实现 analyze.TYPES 的图元类型名称。
var Types = map[int]string{
	22: "直线", 23: "矩形", 24: "圆角矩形", 25: "椭圆", 26: "圆弧", 27: "扇形",
	29: "多边形", 31: "文字", 32: "图片", 33: "组合", 34: "按钮", 35: "曲线",
	36: "贝塞尔曲线", 37: "ActiveX", 39: "图表", 40: "管道", 41: "柱状图",
	42: "标尺", 43: "标签", 45: "Graph2ActiveX",
}

var graphFileMarker = []byte{0x0e, 0x00, 0x00, 0x00, 'M', 'A', 'C', 'S', ' ', 'G', 'R', 'A', 'P', 'H', 'F', 'I', 'L', 'E'}

// Analyze 对应参考实现 analyze_file：宽松解析画布与图元，返回 map 形式的结果。
func Analyze(data []byte) (map[string]any, error) {
	return AnalyzeContext(context.Background(), data)
}

// AnalyzeContext 在长循环中检查取消信号；语义与 Analyze 相同。
func AnalyzeContext(ctx context.Context, data []byte) (map[string]any, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if len(data) < 34 || binary.LittleEndian.Uint32(data[0:4]) != 1111 || !bytes.Equal(data[12:30], graphFileMarker) {
		return nil, fmt.Errorf("不是受支持的 MACS 画面文件")
	}
	number := func(offset int) (uint32, error) {
		if offset < 0 || offset+4 > len(data) {
			return 0, fmt.Errorf("文件头不完整")
		}
		return binary.LittleEndian.Uint32(data[offset : offset+4]), nil
	}
	pos := 30
	for i := 0; i < 2; i++ {
		size, err := number(pos)
		if err != nil {
			return nil, err
		}
		if size > 4096 || pos+4+int(size) > len(data) {
			return nil, fmt.Errorf("文件头字符串长度无效")
		}
		pos += 4 + int(size)
	}
	header := pos + 16
	if header+48 > len(data) {
		return nil, fmt.Errorf("文件头版本或长度无效")
	}
	version, err := number(header)
	if err != nil || version != 1111 {
		return nil, fmt.Errorf("文件头版本或长度无效")
	}
	var fields [12]uint32
	for i := 0; i < 12; i++ {
		value, err := number(header + 4*i)
		if err != nil {
			return nil, err
		}
		fields[i] = value
	}
	start, finish := int(fields[1]), int(fields[9])
	width, height := int(fields[10]), int(fields[11])
	if !(width >= 10 && width <= 2000 && height >= 10 && height <= 1500 && header+48 <= start && start <= finish && finish <= len(data)) {
		return nil, fmt.Errorf("画布尺寸或图元范围无效")
	}
	if header+92 > start {
		return nil, fmt.Errorf("页面配置不完整")
	}
	background, err := DecodeStyle(data[header+48 : header+88])
	if err != nil {
		return nil, err
	}
	docVersion, err := number(header + 88)
	if err != nil {
		return nil, err
	}
	if docVersion < 1 || docVersion > 12 {
		return nil, fmt.Errorf("页面配置版本 %d 尚未支持", docVersion)
	}
	skipString := func(offset int) (int, error) {
		size, err := number(offset)
		if err != nil {
			return 0, err
		}
		if size > 1_000_000 || offset+4+int(size) > start {
			return 0, fmt.Errorf("页面配置字符串越界")
		}
		return offset + 4 + int(size), nil
	}
	pos, err = skipString(header + 92)
	if err != nil {
		return nil, err
	}
	pos += 4
	pos, err = skipString(pos)
	if err != nil {
		return nil, err
	}
	pos += 16
	inner, err := skipString(pos)
	if err != nil {
		return nil, err
	}
	pos, err = skipString(inner)
	if err != nil {
		return nil, err
	}
	templateEnd, err := skipString(pos)
	if err != nil {
		return nil, err
	}
	templateName := make([]byte, templateEnd-(pos+4))
	copy(templateName, data[pos+4:templateEnd])

	types := map[int]int{}
	errorsList := []string{}
	objects := []any{}
	parsed := 0
	cursor := start
	expected := 0
	for segment := 1; segment <= 4; segment++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		count := int(fields[2+2*(segment-1)])
		end := int(fields[3+2*(segment-1)])
		expected += count
		if count == 0 && end == 0 {
			continue
		}
		if cursor < 0 || end < cursor || end > finish || count > (end-cursor)/8 {
			return nil, fmt.Errorf("第 %d 段的数量或边界无效", segment)
		}
		for i := 0; i < count; i++ {
			if i%64 == 0 {
				if err := ctx.Err(); err != nil {
					return nil, err
				}
			}
			object, err := parsePrimitive(data, cursor, end, 4, 0)
			if err != nil {
				errorsList = append(errorsList, fmt.Sprintf("第 %d 段偏移 %d：%v", segment, cursor, err))
				cursor = end
				break
			}
			nextOffset, ok := object["next_offset"].(int)
			if !ok || !(cursor < nextOffset && nextOffset <= end) {
				errorsList = append(errorsList, fmt.Sprintf("第 %d 段偏移 %d：图元没有推进或越过段边界", segment, cursor))
				cursor = end
				break
			}
			objectType, _ := object["type"].(int)
			types[objectType]++
			objects = append(objects, object)
			parsed++
			cursor = nextOffset
		}
		if cursor != end {
			errorsList = append(errorsList, fmt.Sprintf("第 %d 段有未识别的尾部数据：偏移 %d", segment, cursor))
			cursor = end
		}
	}
	if cursor != finish {
		errorsList = append(errorsList, fmt.Sprintf("图元末尾位置不一致：%d / %d", cursor, finish))
	}
	issues := []string{"页面其余配置和模板继承尚未完全校验"}
	if tail, err := inspectTail(data, finish); err != nil {
		issues = append(issues, fmt.Sprintf("画面尾部尚未完全解析：%v", err))
	} else if tail.BackgroundFlag != 0 {
		issues = append(issues, "文档级背景图片尚未绘制")
	} else if tail.BackgroundOffset != len(data) {
		issues = append(issues, "画面尾部有未识别数据")
	}
	return map[string]any{
		"width":         width,
		"height":        height,
		"expected":      expected,
		"parsed":        parsed,
		"types":         types,
		"errors":        errorsList,
		"objects":       objects,
		"background":    background,
		"template_name": templateName,
		"source_issues": issues,
	}, nil
}

// 以下为移植参考实现时的辅助函数，保持与 Python 一致的边界检查。
func readFloat32(data []byte, offset int) (float64, error) {
	if offset < 0 || offset+4 > len(data) {
		return 0, fmt.Errorf("读取 f32 越界")
	}
	return float64(math.Float32frombits(binary.LittleEndian.Uint32(data[offset : offset+4]))), nil
}
