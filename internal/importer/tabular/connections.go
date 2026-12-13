package tabular

import "strings"

// ConnectionSpec is one connection the Modbus TCP template describes, mapped
// onto Mini SCADA's connection fields. Redundant secondary stations, frame
// gaps and series metadata have no equivalent and stay reported as issues.
type ConnectionSpec struct {
	Name        string
	Enabled     bool
	Address     string // host:port of the primary station
	ConnectSec  string
	ReadMS      string
	TimeoutCnt  string
	RecoverSec  string
	LinkSec     string
	Group       string
	Unsupported []string
}

// ParseHTModbusChannels reads Modbus TCP通道导入.xlsx Sheet1 rows.
func ParseHTModbusChannels(rows [][]string) ([]ConnectionSpec, []Issue) {
	var out []ConnectionSpec
	var issues []Issue
	for i, raw := range rows {
		rowNo := i + 2
		if isBlank(raw) {
			continue
		}
		row := ModbusChannelRow{
			Row:            rowNo,
			Group:          cell(raw, 0),
			Name:           cell(raw, 1),
			Disabled:       cell(raw, 2),
			Simulated:      cell(raw, 3),
			PrimaryIP:      cell(raw, 4),
			PrimaryPort:    cell(raw, 5),
			SecondaryIP:    cell(raw, 6),
			SecondaryPort:  cell(raw, 7),
			ConnectTimeout: cell(raw, 8),
			ReadTimeout:    cell(raw, 9),
			TimeoutCount:   cell(raw, 10),
			RecoverPeriod:  cell(raw, 11),
			LinkTimeout:    cell(raw, 12),
			FrameGapMS:     cell(raw, 13),
			Series:         cell(raw, 14),
		}
		if row.Name == "" || row.PrimaryIP == "" || row.PrimaryPort == "" {
			issues = append(issues, issue(rowNo, "通道名称/主IP/主端口", "error", "REQUIRED", "通道名称与主站地址必填"))
			continue
		}
		spec := ConnectionSpec{
			Name:       row.Name,
			Enabled:    !truthy(row.Disabled),
			Address:    strings.TrimSpace(row.PrimaryIP) + ":" + strings.TrimSpace(row.PrimaryPort),
			ConnectSec: row.ConnectTimeout,
			ReadMS:     row.ReadTimeout,
			TimeoutCnt: row.TimeoutCount,
			RecoverSec: row.RecoverPeriod,
			LinkSec:    row.LinkTimeout,
			Group:      row.Group,
		}
		if truthy(row.Disabled) {
			issues = append(issues, issue(rowNo, "禁用", "info", "ENABLED_INVERSE", "已按禁用映射为连接停用"))
		}
		if truthy(row.Simulated) {
			spec.Unsupported = append(spec.Unsupported, "仿真数据")
			issues = append(issues, issue(rowNo, "仿真数据", "warning", "SIMULATION_UNSUPPORTED", "仿真数据需在协议配置中单独设置，已忽略"))
		}
		if row.SecondaryIP != "" || row.SecondaryPort != "" {
			spec.Unsupported = append(spec.Unsupported, "副IP/副端口")
			issues = append(issues, issue(rowNo, "副IP/副端口", "warning", "REDUNDANT_STATION_UNSUPPORTED", "冗余副站暂不支持，仅使用主站地址"))
		}
		if row.FrameGapMS != "" {
			spec.Unsupported = append(spec.Unsupported, "帧间隔ms")
			issues = append(issues, issue(rowNo, "帧间隔ms", "warning", "FRAME_GAP_UNSUPPORTED", "帧间隔暂无等价配置，已忽略"))
		}
		if row.Series != "" {
			spec.Unsupported = append(spec.Unsupported, "系列")
			issues = append(issues, issue(rowNo, "系列", "warning", "SERIES_UNSUPPORTED", "系列信息暂无等价字段，已忽略"))
		}
		if row.Group != "" {
			issues = append(issues, issue(rowNo, "分组名称", "info", "GROUP_NOTE", "分组名称 %q 仅作备注保留", row.Group))
		}
		out = append(out, spec)
	}
	return out, issues
}

// ParseHTDevices reads 设备导入.xlsx 设备表 rows as auxiliary matching
// metadata. Mini SCADA has no device entity: these rows only help bind point
// labels later, so nothing is imported as configuration.
func ParseHTDevices(rows [][]string) ([]DeviceRow, []Issue) {
	var out []DeviceRow
	var issues []Issue
	for i, raw := range rows {
		rowNo := i + 2
		if isBlank(raw) {
			continue
		}
		d := DeviceRow{
			Row:          rowNo,
			Code:         cell(raw, 0),
			Name:         cell(raw, 1),
			Model:        cell(raw, 2),
			AccessMode:   cell(raw, 3),
			Gateway:      cell(raw, 4),
			Connection:   cell(raw, 5),
			UserGroup:    cell(raw, 6),
			DeviceGroup:  cell(raw, 7),
			DeviceCode:   cell(raw, 8),
			IdleDuration: cell(raw, 9),
		}
		if d.Code == "" && d.Name == "" {
			continue
		}
		for column, value := range map[string]string{
			"设备模型": d.Model, "接入方式": d.AccessMode, "所属网关标识": d.Gateway,
			"用户组名称": d.UserGroup, "设备分组名称": d.DeviceGroup, "设备编码": d.DeviceCode, "空闲时长": d.IdleDuration,
		} {
			if value != "" {
				issues = append(issues, issue(rowNo, column, "info", "DEVICE_AUX_ONLY", "设备字段 %s=%q 仅用于辅助匹配标签，不写入配置", column, value))
			}
		}
		out = append(out, d)
	}
	return out, issues
}
