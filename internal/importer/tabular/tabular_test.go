package tabular

import (
	"strings"
	"testing"
)

var (
	modelHeader   = []string{"序号", "点位分组", "点位名称", "点位标识", "点位类型", "是否为数组", "读写模式", "计量单位", "格式化", "点位描述"}
	channelHeader = []string{"通道名称", "设备标识", "点位标识", "设备地址", "点位地址", "数值类型", "虚拟点", "最小值", "最大值", "基值", "系数", "取反", "死区值", "死区时间", "扫描周期", "存储间隔", "仿真表达式"}
	modbusHeader  = []string{"分组名称", "通道名称", "禁用", "仿真数据", "主IP", "主端口", "副IP", "副端口", "连接超时(s)", "读超时(ms)", "连续超时次数", "恢复采集周期(s)", "通讯链路超时(s)", "帧间隔ms", "系列"}
	deviceHeader  = []string{"设备标识", "设备名称", "设备模型", "接入方式", "所属网关标识", "所属通道名称", "用户组名称", "设备分组名称", "设备编码", "空闲时长"}
)

func TestDetectFindsHTTemplates(t *testing.T) {
	cases := map[Kind][]string{
		KindCanonical:       CanonicalHeader(),
		KindHTModelPoints:   modelHeader,
		KindHTChannelPoints: channelHeader,
		KindHTModbusChannel: modbusHeader,
		KindHTDevice:        deviceHeader,
		KindUnknown:         {"点位名称", "点位标识"},
	}
	for want, header := range cases {
		if got := Detect(header); got != want {
			t.Fatalf("Detect(%v) = %q, want %q", header, got, want)
		}
	}
	// Full-width/extra whitespace in cells must not break the fingerprint.
	if got := Detect([]string{" 序号 ", "点位分组", "点位名称", "点位标识", "点位类型", "是否为数组", "读写模式", "计量单位", "格式化", "点位描述"}); got != KindHTModelPoints {
		t.Fatalf("padded header = %q", got)
	}
}

func TestParseModelPointsReportsUnsupportedFields(t *testing.T) {
	rows := [][]string{
		{"1", "泵站", "出口压力", "PT-201", "Float", "False", "R", "MPa", "0.00", "压力变送器"},
		{"2", "泵站", "运行状态", "P-101", "Bool", "True", "RW", "", "", ""},
		{"3", "泵站", "手动阀", "HV-01", "Bool", "False", "RW", "", "", ""},
		{"4", "泵站", "坏类型", "BAD-1", "Decimal128", "False", "R", "", "", ""},
		{}, // blank row skipped
	}
	points, issues := ParseModelPoints(rows)
	if len(points) != 2 || points[0].Code != "PT-201" || points[1].Code != "HV-01" {
		t.Fatalf("points = %+v", points)
	}
	if points[0].Type != "float64" {
		t.Fatalf("mapped type = %q", points[0].Type)
	}
	codes := map[string]string{}
	for _, is := range issues {
		codes[is.Code] = is.Level
	}
	if codes["ARRAY_UNSUPPORTED"] != "error" || codes["TYPE_UNKNOWN"] != "error" || codes["READ_ONLY"] != "warning" || codes["FORMAT_UNSUPPORTED"] != "warning" {
		t.Fatalf("issue codes = %+v", issues)
	}
}

func TestMergeToCanonicalJoinsOnCodeOnly(t *testing.T) {
	model, _ := ParseModelPoints([][]string{
		{"1", "泵站", "出口压力", "PT-201", "Float", "False", "R", "MPa", "", "压力"},
		{"2", "泵站", "孤立点", "LONELY", "Float", "False", "R", "bar", "", ""},
	})
	channel, _ := ParseChannelPoints([][]string{
		{"Modbus-1", "泵站", "PT-201", "1", "40001", "Float", "False", "", "", "1", "0.1", "False", "0.5", "", "1", "10", ""},
		{"Modbus-1", "泵站", "NO-MODEL", "1", "40002", "Float", "False", "", "", "", "", "False", "", "", "1", "10", ""},
	})
	opts := Options{ScanUnit: "s", HistoryUnit: "s", RegisterBase: "0", ProtocolByConnection: map[string]string{"modbus-1": "modbus_tcp"}}
	rows, issues := MergeToCanonical(model, channel, opts)
	if len(rows) != 1 {
		t.Fatalf("rows = %+v", rows)
	}
	r := rows[0]
	if r[0] != "Modbus-1" || r[1] != "泵站" || r[2] != "PT-201" || r[3] != "出口压力" || r[6] != "MPa" {
		t.Fatalf("row = %+v", r)
	}
	if r[4] != "1/holding/1/float64/ABCD" {
		t.Fatalf("source key = %q", r[4])
	}
	if !strings.Contains(r[16], `"unit":1`) || !strings.Contains(r[16], `"area":"holding"`) || !strings.Contains(r[16], `"address":1`) {
		t.Fatalf("protocol json = %q", r[16])
	}
	if r[8] != "1000" || r[10] != "10000" {
		t.Fatalf("periods = %q %q (unit conversion)", r[8], r[10])
	}
	if r[11] != "0.5" || r[12] != "0.1" || r[13] != "1" {
		t.Fatalf("deadband/scale/offset = %q %q %q", r[11], r[12], r[13])
	}
	codes := map[string]string{}
	for _, is := range issues {
		codes[is.Code] = is.Level
	}
	if codes["MODEL_MISSING"] != "error" || codes["CHANNEL_MISSING"] != "warning" || codes["SCALE_ASSUMPTION"] != "info" {
		t.Fatalf("issues = %+v", issues)
	}
	// Spreadsheet-padded addresses are normalized with a visible note; the
	// resulting key matches the unpadded form.
	channel2, _ := ParseChannelPoints([][]string{{"Modbus-1", "泵站", "PT-201", "01", "040001", "Float", "False", "", "", "", "", "False", "", "", "", "", ""}})
	rows2, issues2 := MergeToCanonical(model, channel2, opts)
	if rows2[0][4] != "1/holding/1/float64/ABCD" {
		t.Fatalf("padded address key = %q", rows2[0][4])
	}
	noted := false
	for _, is := range issues2 {
		if is.Code == "ADDRESS_NORMALIZED" {
			noted = true
		}
	}
	if !noted {
		t.Fatalf("padding must be reported: %+v", issues2)
	}
}

func TestMergeToCanonicalRequiresExplicitTimeUnit(t *testing.T) {
	model, _ := ParseModelPoints([][]string{{"1", "", "出口压力", "PT-201", "Float", "False", "R", "MPa", "", ""}})
	channel, _ := ParseChannelPoints([][]string{{"Modbus-1", "", "PT-201", "1", "40001", "Float", "False", "", "", "", "", "False", "", "", "1", "10", ""}})
	rows, issues := MergeToCanonical(model, channel, Options{})
	if len(rows) != 0 {
		t.Fatalf("rows must be empty without a unit choice: %+v", rows)
	}
	required := 0
	for _, is := range issues {
		if is.Code == "UNIT_REQUIRED" && is.Level == "error" {
			required++
		}
	}
	if required != 2 {
		t.Fatalf("expected UNIT_REQUIRED for scan and storage, got %+v", issues)
	}
}

func TestParseHTModbusChannelsMapsPrimaryStationOnly(t *testing.T) {
	specs, issues := ParseHTModbusChannels([][]string{
		{"示例", "Modbus-A", "False", "False", "192.0.2.10", "502", "", "", "3", "500", "20", "20", "180", "", ""},
		{"示例", "Modbus-B", "True", "True", "192.0.2.11", "502", "192.0.2.12", "502", "3", "500", "20", "20", "180", "50", "A"},
		{"", "", "False", "False", "", "502", "", "", "", "", "", "", "", "", ""},
	})
	if len(specs) != 2 {
		t.Fatalf("specs = %+v", specs)
	}
	if specs[0].Address != "192.0.2.10:502" || !specs[0].Enabled || len(specs[0].Unsupported) != 0 {
		t.Fatalf("spec[0] = %+v", specs[0])
	}
	if specs[1].Address != "192.0.2.11:502" || specs[1].Enabled {
		t.Fatalf("spec[1] = %+v", specs[1])
	}
	if len(specs[1].Unsupported) != 4 {
		t.Fatalf("spec[1].Unsupported = %v", specs[1].Unsupported)
	}
	levels := map[string]string{}
	for _, is := range issues {
		levels[is.Code] = is.Level
	}
	for _, code := range []string{"SIMULATION_UNSUPPORTED", "REDUNDANT_STATION_UNSUPPORTED", "FRAME_GAP_UNSUPPORTED", "SERIES_UNSUPPORTED", "ENABLED_INVERSE"} {
		if levels[code] == "" {
			t.Fatalf("missing issue %s in %+v", code, issues)
		}
	}
}

func TestParseHTDevicesKeepsAuxiliaryMetadata(t *testing.T) {
	devices, issues := ParseHTDevices([][]string{
		{"P-101", "一号泵", "KSB-65", "自主", "", "Modbus-1", "", "", "EQ-001", ""},
		{"", "", "", "", "", "", "", "", "", ""},
	})
	if len(devices) != 1 || devices[0].Code != "P-101" || devices[0].Connection != "Modbus-1" {
		t.Fatalf("devices = %+v", devices)
	}
	info := 0
	for _, is := range issues {
		if is.Code == "DEVICE_AUX_ONLY" && is.Level == "info" {
			info++
		}
	}
	if info == 0 {
		t.Fatalf("expected auxiliary notices, got %+v", issues)
	}
}

func TestConvertPeriodBounds(t *testing.T) {
	if v, err := convertPeriod("2", "s", "1000"); v != "2000" || err != nil {
		t.Fatalf("2s = %q %v", v, err)
	}
	if v, err := convertPeriod("1500", "ms", "1000"); v != "1500" || err != nil {
		t.Fatalf("1500ms = %q %v", v, err)
	}
	if _, err := convertPeriod("0", "s", "1000"); err == nil || err.code != "PERIOD_INVALID" {
		t.Fatalf("zero period err = %v", err)
	}
	if _, err := convertPeriod("99999", "s", "1000"); err == nil || err.code != "PERIOD_RANGE" {
		t.Fatalf("huge period err = %v", err)
	}
}

func TestCanonicalHeaderMatchesLegacyPointTemplate(t *testing.T) {
	if strings.Join(CanonicalHeader(), ",") != "connection,device,code,name,address,type,unit,aliases,scan_ms,history_mode,history_ms,deadband,scale,offset,invert,enabled,protocol_options_json" {
		t.Fatalf("canonical header drifted: %v", CanonicalHeader())
	}
}
