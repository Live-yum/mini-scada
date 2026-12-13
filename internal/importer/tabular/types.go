// Package tabular adapts third-party point/connection workbook templates to
// Mini SCADA's canonical import rows. Detection is a header fingerprint: the
// file keeps its original shape and every unsupported or ambiguous column is
// reported per row instead of being silently dropped or guessed.
//
// Time-unit handling is deliberately explicit: HT templates carry 扫描周期 and
// 存储间隔 without a unit, so the caller must choose seconds or milliseconds
// once per import; the adapter never assumes a default.
package tabular

import "fmt"

// Kind identifies which template a workbook's header row matches.
type Kind string

const (
	KindCanonical       Kind = "canonical"
	KindHTModelPoints   Kind = "ht_model_points"
	KindHTChannelPoints Kind = "ht_channel_points"
	KindHTModbusChannel Kind = "ht_modbus_channel"
	KindHTDevice        Kind = "ht_device"
	KindUnknown         Kind = "unknown"
)

// Issue is one adapter finding, tied to a spreadsheet row (1-based, header is
// row 1) and optionally a column header.
type Issue struct {
	Row     int    `json:"row"`
	Column  string `json:"column,omitempty"`
	Level   string `json:"level"` // error | warning | info
	Code    string `json:"code"`
	Message string `json:"message"`
}

// Options carries the per-import decisions the adapter must not guess.
type Options struct {
	// ScanUnit / HistoryUnit: "s" or "ms". Empty means "not chosen": rows that
	// carry a period value then fail with UNIT_REQUIRED instead of importing a
	// guessed number.
	ScanUnit    string
	HistoryUnit string
	// RegisterBase: "0" or "1" for Modbus register tails. Empty fails rows
	// that need a register number with UNIT_REQUIRED.
	RegisterBase string
	// ProtocolByConnection maps connection name (case-insensitive) to its
	// protocol so address columns can be encoded per protocol rules.
	ProtocolByConnection map[string]string
}

// CanonicalPointRow is one adapted point row in the canonical 17-column order
// used by the existing point import pipeline:
// connection, device, code, name, address, type, unit, aliases, scan_ms,
// history_mode, history_ms, deadband, scale, offset, invert, enabled,
// protocol_options_json.
type CanonicalPointRow [17]string

// Header returns the canonical column names.
func CanonicalHeader() []string {
	return []string{"connection", "device", "code", "name", "address", "type", "unit", "aliases", "scan_ms", "history_mode", "history_ms", "deadband", "scale", "offset", "invert", "enabled", "protocol_options_json"}
}

// ModelPointRow is one 模型测点导入.xlsx 点表 row.
type ModelPointRow struct {
	Row       int    // spreadsheet row number
	Index     string // 序号
	Group     string // 点位分组
	Name      string // 点位名称
	Code      string // 点位标识
	Type      string // 点位类型
	IsArray   string // 是否为数组
	ReadWrite string // 读写模式
	Unit      string // 计量单位
	Format    string // 格式化
	Desc      string // 点位描述
}

// ChannelPointRow is one 通道点位导入.xlsx 点表 row.
type ChannelPointRow struct {
	Row         int
	Connection  string // 通道名称
	Device      string // 设备标识
	Code        string // 点位标识
	DeviceAddr  string // 设备地址
	PointAddr   string // 点位地址
	Type        string // 数值类型
	Virtual     string // 虚拟点
	Min         string // 最小值
	Max         string // 最大值
	Offset      string // 基值
	Scale       string // 系数
	Invert      string // 取反
	Deadband    string // 死区值
	DeadbandMS  string // 死区时间
	Scan        string // 扫描周期
	Storage     string // 存储间隔
	Simulation  string // 仿真表达式
}

// ModbusChannelRow is one Modbus TCP通道导入.xlsx Sheet1 row.
type ModbusChannelRow struct {
	Row            int
	Group          string // 分组名称
	Name           string // 通道名称
	Disabled       string // 禁用
	Simulated      string // 仿真数据
	PrimaryIP      string // 主IP
	PrimaryPort    string // 主端口
	SecondaryIP    string // 副IP
	SecondaryPort  string // 副端口
	ConnectTimeout string // 连接超时(s)
	ReadTimeout    string // 读超时(ms)
	TimeoutCount   string // 连续超时次数
	RecoverPeriod  string // 恢复采集周期(s)
	LinkTimeout    string // 通讯链路超时(s)
	FrameGapMS     string // 帧间隔ms
	Series         string // 系列
}

// DeviceRow is one 设备导入.xlsx 设备表 row (auxiliary matching metadata only).
type DeviceRow struct {
	Row          int
	Code         string // 设备标识
	Name         string // 设备名称
	Model        string // 设备模型
	AccessMode   string // 接入方式
	Gateway      string // 所属网关标识
	Connection   string // 所属通道名称
	UserGroup    string // 用户组名称
	DeviceGroup  string // 设备分组名称
	DeviceCode   string // 设备编码
	IdleDuration string // 空闲时长
}

// templateFingerprint is an ordered set of header cells; detection compares
// normalized (trimmed) headers in order.
type templateFingerprint struct {
	kind    Kind
	headers []string
}

func normalizeCell(s string) string {
	out := make([]rune, 0, len(s))
	for _, r := range s {
		if r == ' ' || r == '\t' || r == '\r' || r == '\n' || r == '　' {
			continue
		}
		out = append(out, r)
	}
	return string(out)
}

var fingerprints = []templateFingerprint{
	{KindCanonical, CanonicalHeader()},
	{KindHTModelPoints, []string{"序号", "点位分组", "点位名称", "点位标识", "点位类型", "是否为数组", "读写模式", "计量单位", "格式化", "点位描述"}},
	{KindHTChannelPoints, []string{"通道名称", "设备标识", "点位标识", "设备地址", "点位地址", "数值类型", "虚拟点", "最小值", "最大值", "基值", "系数", "取反", "死区值", "死区时间", "扫描周期", "存储间隔", "仿真表达式"}},
	{KindHTModbusChannel, []string{"分组名称", "通道名称", "禁用", "仿真数据", "主IP", "主端口", "副IP", "副端口", "连接超时(s)", "读超时(ms)", "连续超时次数", "恢复采集周期(s)", "通讯链路超时(s)", "帧间隔ms", "系列"}},
	{KindHTDevice, []string{"设备标识", "设备名称", "设备模型", "接入方式", "所属网关标识", "所属通道名称", "用户组名称", "设备分组名称", "设备编码", "空闲时长"}},
}

// Detect identifies the template kind from a header row. Cells are compared
// trimmed of surrounding and full-width whitespace; extra trailing columns are
// tolerated only when the prefix matches exactly, so a near-miss stays unknown.
func Detect(headerRow []string) Kind {
	got := make([]string, 0, len(headerRow))
	for _, cell := range headerRow {
		got = append(got, normalizeCell(cell))
	}
	for _, fp := range fingerprints {
		if len(got) < len(fp.headers) {
			continue
		}
		match := true
		for i, want := range fp.headers {
			if got[i] != want {
				match = false
				break
			}
		}
		if match {
			return fp.kind
		}
	}
	return KindUnknown
}

func issue(row int, column, level, code, format string, args ...any) Issue {
	return Issue{Row: row, Column: column, Level: level, Code: code, Message: fmt.Sprintf(format, args...)}
}
