// Package migrations 存放服务端 SQLite 的版本化 schema。
package migrations

import _ "embed"

// InitialVersion 是初始 schema 迁移（001_init.sql）对应的版本号。
const InitialVersion = 1

// Initial 是第一个 schema 迁移的 SQL。
//
// 该变量保持导出，既作为版本 1 迁移的 SQL 来源，也供既有测试直接初始化内存库。
//
//go:embed 001_init.sql
var Initial string

// OutboxDeadLetterVersion 是 Outbox 死信表迁移（002_outbox_dead_letter.sql）对应的版本号。
const OutboxDeadLetterVersion = 2

// OutboxDeadLetter 是第二个 schema 迁移的 SQL：为 history_outbox 的永久格式错误行
// 增加隔离表 history_outbox_dead。
//
//go:embed 002_outbox_dead_letter.sql
var OutboxDeadLetter string

// OutboxDeadIndexVersion 是死信表 dead_ms 索引迁移（003_outbox_dead_index.sql）对应的版本号。
const OutboxDeadIndexVersion = 3

// OutboxDeadIndex 是第三个 schema 迁移的 SQL：为 history_outbox_dead.dead_ms 建索引，
// 供保留期清理按时间范围删除时使用。
//
//go:embed 003_outbox_dead_index.sql
var OutboxDeadIndex string

//go:embed 004_trend_groups.sql
var TrendGroups string

//go:embed 005_alarm_store.sql
var AlarmStore string

//go:embed 006_alarm_effective_time.sql
var AlarmEffectiveTime string

//go:embed 007_alarm_signal.sql
var AlarmSignal string

//go:embed 008_alarm_mqtt_link.sql
var AlarmMQTTLink string

//go:embed 009_alarm_severity.sql
var AlarmSeverity string

//go:embed 010_alarm_endpoint_link.sql
var AlarmEndpointLink string

//go:embed 011_alarm_rule_configuration.sql
var AlarmRuleConfiguration string

//go:embed 012_component_templates.sql
var ComponentTemplates string

//go:embed 013_active_alarm_overview.sql
var ActiveAlarmOverview string

//go:embed 014_screen_publications.sql
var ScreenPublications string

// Migration 描述一个按版本号排序的 schema 迁移。
type Migration struct {
	// Version 是 schema 版本号，从 1 开始、按迁移顺序严格连续递增。
	Version int
	// Name 是迁移的可读名称，出现在日志与启动错误信息中。
	Name string
	// SQL 是本版本要执行的 SQL，允许包含多条语句。
	SQL string
}

// All 是内建迁移的有序列表，按 Version 严格升序排列；新增版本追加到列表末尾。
//
// 注意：迁移只追加、不修改已发布版本的 SQL，否则存量库与新建库会得到不同结构。
var All = []Migration{
	{Version: InitialVersion, Name: "001_init", SQL: Initial},
	{Version: OutboxDeadLetterVersion, Name: "002_outbox_dead_letter", SQL: OutboxDeadLetter},
	{Version: OutboxDeadIndexVersion, Name: "003_outbox_dead_index", SQL: OutboxDeadIndex},
	{Version: 4, Name: "004_trend_groups", SQL: TrendGroups},
	{Version: 5, Name: "005_alarm_store", SQL: AlarmStore},
	{Version: 6, Name: "006_alarm_effective_time", SQL: AlarmEffectiveTime},
	{Version: 7, Name: "007_alarm_signal", SQL: AlarmSignal},
	{Version: 8, Name: "008_alarm_mqtt_link", SQL: AlarmMQTTLink},
	{Version: 9, Name: "009_alarm_severity", SQL: AlarmSeverity},
	{Version: 10, Name: "010_alarm_endpoint_link", SQL: AlarmEndpointLink},
	{Version: 11, Name: "011_alarm_rule_configuration", SQL: AlarmRuleConfiguration},
	{Version: 12, Name: "012_component_templates", SQL: ComponentTemplates},
	{Version: 13, Name: "013_active_alarm_overview", SQL: ActiveAlarmOverview},
	{Version: 14, Name: "014_screen_publications", SQL: ScreenPublications},
}
