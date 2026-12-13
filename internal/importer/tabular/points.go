package tabular

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// cell returns one row's column by index, "" when missing.
func cell(row []string, i int) string {
	if i < 0 || i >= len(row) {
		return ""
	}
	return strings.TrimSpace(row[i])
}

// ParseModelPoints reads 模型测点导入.xlsx 点表 rows. Blank rows are skipped;
// every unsupported field is reported instead of dropped silently.
func ParseModelPoints(rows [][]string) ([]ModelPointRow, []Issue) {
	var out []ModelPointRow
	var issues []Issue
	for i, raw := range rows {
		rowNo := i + 2 // spreadsheet row: header is row 1
		if isBlank(raw) {
			continue
		}
		p := ModelPointRow{
			Row:       rowNo,
			Index:     cell(raw, 0),
			Group:     cell(raw, 1),
			Name:      cell(raw, 2),
			Code:      cell(raw, 3),
			Type:      cell(raw, 4),
			IsArray:   cell(raw, 5),
			ReadWrite: cell(raw, 6),
			Unit:      cell(raw, 7),
			Format:    cell(raw, 8),
			Desc:      cell(raw, 9),
		}
		if p.Name == "" || p.Code == "" {
			issues = append(issues, issue(rowNo, "点位名称/点位标识", "error", "REQUIRED", "点位名称与点位标识必填"))
			continue
		}
		if truthy(p.IsArray) {
			// 明确提示：数组点位当前不支持，按行拒绝而不是按标量误导入。
			issues = append(issues, issue(rowNo, "是否为数组", "error", "ARRAY_UNSUPPORTED", "数组点位暂不支持，未生成测点"))
			continue
		}
		if p.ReadWrite != "" && p.ReadWrite != "R" {
			issues = append(issues, issue(rowNo, "读写模式", "warning", "READ_ONLY", "仅支持只读 R；原值 %q 已按只读处理", p.ReadWrite))
		}
		if p.Format != "" {
			issues = append(issues, issue(rowNo, "格式化", "warning", "FORMAT_UNSUPPORTED", "显示格式 %q 暂不支持，已忽略", p.Format))
		}
		if p.Type != "" {
			canon, _, ok := mapHTType(p.Type)
			if !ok {
				issues = append(issues, issue(rowNo, "点位类型", "error", "TYPE_UNKNOWN", "点位类型 %q 无法识别", p.Type))
				continue
			}
			p.Type = canon
		}
		out = append(out, p)
	}
	return out, issues
}

// ParseChannelPoints reads 通道点位导入.xlsx 点表 rows into raw rows plus
// issues. Time periods stay strings here: unit conversion happens in
// MergeToCanonical only when the caller explicitly chose a unit.
func ParseChannelPoints(rows [][]string) ([]ChannelPointRow, []Issue) {
	var out []ChannelPointRow
	var issues []Issue
	for i, raw := range rows {
		rowNo := i + 2
		if isBlank(raw) {
			continue
		}
		p := ChannelPointRow{
			Row:        rowNo,
			Connection: cell(raw, 0),
			Device:     cell(raw, 1),
			Code:       cell(raw, 2),
			DeviceAddr: cell(raw, 3),
			PointAddr:  cell(raw, 4),
			Type:       cell(raw, 5),
			Virtual:    cell(raw, 6),
			Min:        cell(raw, 7),
			Max:        cell(raw, 8),
			Offset:     cell(raw, 9),
			Scale:      cell(raw, 10),
			Invert:     cell(raw, 11),
			Deadband:   cell(raw, 12),
			DeadbandMS: cell(raw, 13),
			Scan:       cell(raw, 14),
			Storage:    cell(raw, 15),
			Simulation: cell(raw, 16),
		}
		if p.Connection == "" || p.Code == "" || p.PointAddr == "" {
			issues = append(issues, issue(rowNo, "通道名称/点位标识/点位地址", "error", "REQUIRED", "通道名称、点位标识与点位地址必填"))
			continue
		}
		if truthy(p.Virtual) {
			issues = append(issues, issue(rowNo, "虚拟点", "warning", "VIRTUAL_UNSUPPORTED", "虚拟点暂不支持，已按真实点位处理"))
		}
		if p.DeadbandMS != "" {
			issues = append(issues, issue(rowNo, "死区时间", "warning", "DEADBAND_TIME_UNSUPPORTED", "死区时间暂无等价字段，已忽略"))
		}
		if p.Simulation != "" {
			issues = append(issues, issue(rowNo, "仿真表达式", "warning", "SIMULATION_UNSUPPORTED", "仿真表达式需在协议配置中单独设置，已忽略"))
		}
		if p.Min != "" || p.Max != "" {
			issues = append(issues, issue(rowNo, "最小值/最大值", "warning", "RANGE_UNSUPPORTED", "量程范围暂无等价字段，已忽略"))
		}
		out = append(out, p)
	}
	return out, issues
}

// MergeToCanonical joins channel rows with model rows on 点位标识 and emits
// canonical 17-column point rows. The join is by explicit identifier only:
// names are never used to guess a match, and unmatched rows are reported.
func MergeToCanonical(model []ModelPointRow, channel []ChannelPointRow, opts Options) ([]CanonicalPointRow, []Issue) {
	var issues []Issue
	byCode := map[string]ModelPointRow{}
	used := map[string]bool{}
	for _, m := range model {
		key := strings.ToLower(m.Code)
		if _, dup := byCode[key]; dup {
			issues = append(issues, issue(m.Row, "点位标识", "warning", "MODEL_DUPLICATE", "模型测点标识 %q 重复，后行覆盖前行", m.Code))
		}
		byCode[key] = m
	}
	var out []CanonicalPointRow
	for _, ch := range channel {
		m, ok := byCode[strings.ToLower(ch.Code)]
		if !ok {
			issues = append(issues, issue(ch.Row, "点位标识", "error", "MODEL_MISSING", "模型测点表中没有点位标识 %q，缺少点位名称，未生成测点", ch.Code))
			continue
		}
		used[strings.ToLower(ch.Code)] = true
		name := m.Name
		if name == "" {
			issues = append(issues, issue(ch.Row, "点位名称", "error", "NAME_MISSING", "点位标识 %q 无点位名称，未生成测点", ch.Code))
			continue
		}
		typeSpec := ch.Type
		if typeSpec == "" {
			typeSpec = m.Type
		}
		if typeSpec == "" {
			typeSpec = "float64"
		}
		canonType, protoType, ok := mapHTType(typeSpec)
		if !ok {
			issues = append(issues, issue(ch.Row, "数值类型", "error", "TYPE_UNKNOWN", "数值类型 %q 无法识别", typeSpec))
			continue
		}
		device := ch.Device
		if device == "" {
			device = m.Group
		}
		scanMS, scanErr := convertPeriod(ch.Scan, opts.ScanUnit, "1000")
		if scanErr != nil {
			issues = append(issues, issue(ch.Row, "扫描周期", "error", scanErr.code, "%s", scanErr.Message))
		}
		historyMS, histErr := convertPeriod(ch.Storage, opts.HistoryUnit, "10000")
		if histErr != nil {
			issues = append(issues, issue(ch.Row, "存储间隔", "error", histErr.code, "%s", histErr.Message))
		}
		if scanErr != nil || histErr != nil {
			continue
		}
		protocol := strings.ToLower(strings.TrimSpace(opts.ProtocolByConnection[strings.ToLower(strings.TrimSpace(ch.Connection))]))
		sourceJSON, sourceKey, addrNote, sourceErr := buildSource(protocol, ch, protoType, opts)
		if sourceErr != nil {
			issues = append(issues, issue(ch.Row, "点位地址", "error", sourceErr.code, "%s", sourceErr.Message))
			continue
		}
		if addrNote != "" {
			issues = append(issues, issue(ch.Row, "点位地址", "info", "ADDRESS_NORMALIZED", "%s", addrNote))
		}
		if ch.Offset != "" || ch.Scale != "" {
			issues = append(issues, issue(ch.Row, "基值/系数", "info", "SCALE_ASSUMPTION", "基值/系数按 value=raw×系数+基值 映射为 scale/offset，请确认计算语义"))
		}
		invert := "false"
		if truthy(ch.Invert) {
			if canonType == "bool" {
				invert = "true"
			} else {
				issues = append(issues, issue(ch.Row, "取反", "warning", "INVERT_BOOL_ONLY", "仅布尔点支持取反，已忽略"))
			}
		}
		dead := ch.Deadband
		if dead == "" {
			dead = "0"
		}
		row := CanonicalPointRow{
			ch.Connection,
			device,
			ch.Code,
			name,
			sourceKey,
			canonType,
			m.Unit,
			"",
			scanMS,
			"interval",
			historyMS,
			dead,
			ch.Scale,
			ch.Offset,
			invert,
			"true",
			sourceJSON,
		}
		out = append(out, row)
	}
	for _, m := range model {
		if !used[strings.ToLower(m.Code)] {
			issues = append(issues, issue(m.Row, "点位标识", "warning", "CHANNEL_MISSING", "点位标识 %q 在通道点位表中无对应行，缺少地址，未生成测点", m.Code))
		}
	}
	return out, issues
}

// classicModbusAddress matches the area-prefixed register notation:
// 0/1/3/4 + 4 or 5 digits (40001, 400001). The leading digit selects the
// area (0 coil, 1 discrete, 3 input, 4 holding).
var classicModbusAddress = regexp.MustCompile(`^([0134])(\d{4,5})$`)

// zeroPaddedAddress matches spreadsheet-padded six-digit forms like 040001.
// Those are resolved to the five-digit form and reported, never silently.
var zeroPaddedAddress = regexp.MustCompile(`^0([0134]\d{4})$`)

// buildSource turns HT address columns into the protocol_options_json plus the
// SourceKey the canonical pipeline requires in the address column. It only
// emits formats it can justify: classic Modbus notation for modbus channels,
// and a clear per-row failure for everything else.
//
// RegisterBase decides what the numeric tail means and must be chosen once per
// import: "1" treats it as a 1-based reference number (40001 -> protocol
// address 0, Modicon classic) and "0" treats it as the protocol address
// itself (40001 -> 1). An unspecified base is a row error, never a default.
func buildSource(protocol string, ch ChannelPointRow, protoType string, opts Options) (string, string, string, *periodError) {
	if protocol != "modbus_tcp" && protocol != "modbus_rtu" {
		return "", "", "", &periodError{code: "PROTOCOL_UNSUPPORTED", Message: fmt.Sprintf("连接协议 %q 的协议参数无法从HT通道模板生成，请使用标准 17 列模板导入", protocol)}
	}
	unit, err := strconv.ParseUint(strings.TrimSpace(ch.DeviceAddr), 10, 8)
	if err != nil || unit < 1 || unit > 247 {
		return "", "", "", &periodError{code: "UNIT_INVALID", Message: "设备地址必须是 1..247 的 Modbus 站号：" + ch.DeviceAddr}
	}
	addr := strings.TrimSpace(ch.PointAddr)
	note := ""
	if m := zeroPaddedAddress.FindStringSubmatch(addr); m != nil {
		note = "地址 " + ch.PointAddr + " 含前导零，按 " + m[1] + " 解析"
		addr = m[1]
	}
	matches := classicModbusAddress.FindStringSubmatch(addr)
	if matches == nil {
		return "", "", "", &periodError{code: "ADDRESS_RULE", Message: "点位地址 " + ch.PointAddr + " 不符合经典 Modbus 地址规则（0/1/3/4 开头的五位或六位地址，如 40001）"}
	}
	area := map[string]string{"0": "coil", "1": "discrete", "3": "input", "4": "holding"}[matches[1]]
	tail, _ := strconv.ParseInt(matches[2], 10, 32)
	var register int64
	switch opts.RegisterBase {
	case "1":
		register = tail - 1
	case "0":
		register = tail
	default:
		return "", "", "", &periodError{code: "UNIT_REQUIRED", Message: "寄存器基准未指定（0 基/1 基），请在导入时选择后重试"}
	}
	if register < 0 || register > 65535 {
		return "", "", "", &periodError{code: "ADDRESS_RULE", Message: "点位地址 " + ch.PointAddr + " 按所选基准换算后超出寄存器范围"}
	}
	if (area == "coil" || area == "discrete") && protoType != "bool" {
		return "", "", "", &periodError{code: "TYPE_MISMATCH", Message: "位区地址只支持布尔点"}
	}
	if (area == "holding" || area == "input") && protoType == "bool" {
		return "", "", "", &periodError{code: "TYPE_MISMATCH", Message: "寄存器区不支持布尔点（位区请用 0/1 开头地址）"}
	}
	order := "ABCD"
	switch protoType {
	case "int16", "uint16":
		order = "AB"
	}
	point := struct {
		Unit    uint8  `json:"unit"`
		Area    string `json:"area"`
		Address uint16 `json:"address"`
		Type    string `json:"type"`
		Order   string `json:"order"`
	}{uint8(unit), area, uint16(register), protoType, order}
	raw, _ := json.Marshal(point)
	key := fmt.Sprintf("%d/%s/%d/%s/%s", point.Unit, point.Area, point.Address, point.Type, point.Order)
	return string(raw), key, note, nil
}

type periodError struct {
	code    string
	Message string
}

// convertPeriod turns an HT period string into canonical milliseconds. unit
// must be "s" or "ms"; when the cell has a value but the unit was not chosen,
// the row fails with UNIT_REQUIRED rather than assuming a default.
func convertPeriod(value, unit string, fallbackMS string) (string, *periodError) {
	if value == "" {
		return fallbackMS, nil
	}
	n, err := strconv.ParseFloat(strings.TrimSpace(value), 64)
	if err != nil || n <= 0 {
		return "", &periodError{code: "PERIOD_INVALID", Message: "周期数值无效：" + value}
	}
	switch unit {
	case "s":
		n *= 1000
	case "ms":
	default:
		return "", &periodError{code: "UNIT_REQUIRED", Message: "时间单位未指定（秒/毫秒），请在导入时选择后重试"}
	}
	ms := int64(n + 0.5)
	if ms < 100 || ms > 86400000 {
		return "", &periodError{code: "PERIOD_RANGE", Message: "周期换算后超出允许范围"}
	}
	return strconv.FormatInt(ms, 10), nil
}

// mapHTType maps HT type vocabulary onto (canonical type, modbus protocol
// type). The map is explicit: unknown spellings surface as TYPE_UNKNOWN
// instead of a guess.
func mapHTType(t string) (string, string, bool) {
	switch normalizeCell(strings.ToLower(t)) {
	case "":
		return "float64", "float64", true
	case "bool", "boolean", "布尔", "开关", "开关量":
		return "bool", "bool", true
	case "int16", "short", "整型16":
		return "int32", "int16", true
	case "uint16", "无符号16":
		return "int32", "uint16", true
	case "int32", "int", "long", "整型", "整数":
		return "int32", "int32", true
	case "uint32", "无符号32":
		return "int64", "uint32", true
	case "int64", "longlong", "long long":
		return "int64", "int64", true
	case "float32", "single", "单精度":
		return "float32", "float32", true
	case "float", "float64", "double", "real", "浮点", "浮点数", "小数":
		return "float64", "float64", true
	case "string", "text", "char", "字符", "字符串":
		return "text", "", true
	default:
		return "", "", false
	}
}

func isBlank(row []string) bool {
	for _, c := range row {
		if strings.TrimSpace(c) != "" {
			return false
		}
	}
	return true
}

// truthy accepts the template's "True/False" spelling and common boolean
// literals; anything else counts as false and is reported by callers when it
// matters.
func truthy(s string) bool {
	switch normalizeCell(strings.ToLower(s)) {
	case "true", "1", "yes", "y", "是":
		return true
	}
	return false
}
