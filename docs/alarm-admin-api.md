# 报警管理与发布对象查询 API


`/api/v1/alarms/` 下的端点只挂载在管理会话组。只读分享不能访问管理端列表或确认报警。发布对象的限域查询见下文。确认必须携带现有同源/CSRF 会话；操作者来自单管理员账户及通过校验的会话，不从请求体采信身份。

- `GET /api/v1/alarms/rules`：按规则 ID 分页（可选 `limit=1..100`、`afterId` 和 `pointId`）；返回 `data.rules`、`data.nextAfterId`。归档点位规则可查以审计历史。
- `POST /api/v1/alarms/rules`：创建规则，需同源 CSRF。`comparator` 可为 `high`、`low`、`boolean`、`stale`、`mqtt_link`、`modbus_tcp_link` 或 `opcua_link`。后四种不传 `threshold`、`target` 或 `deadband`，链路规则要求测点对应匹配的协议。`severity` 为 `critical`、`warning`（默认）或 `info`。数字规则需 `threshold`，可选非负 `deadband`；布尔规则必须明确 `target`（包括 `false`）。`durationMs` 和 `maxGapMs` 为 0–86400000 的整数，延时规则必须提供正的最大观察间隔。相同有效定义重试返回同一规则，不重复创建；不支持点位归档后重新创建。单点最多 64 条规则。创建规则不会启用停用的连接、不触发设备动作；该点接下来收到的有效样本可触发规则。
- `GET /api/v1/alarms/active`：可按 `severity`、`ack=pending|acknowledged` 筛选，`limit=1..100`（默认 25）。按优先级、发生时间倒序、规则 ID 排序；续页 `cursor` 需沿用原筛选。
- `PUT /api/v1/alarms/rules/{id}/enabled`：同源 CSRF，传布尔 `enabled` 和十进制字符串 `expectedVersion`，读取返回的 `configurationVersion`。活动报警不能直接停用；版本冲突先刷新，不能用旧版本覆盖，两类冲突均返回 409。
- `GET /api/v1/alarms/rules/{id}/events`：按规则筛选，以事件序号正序返回 `data.items`。可选 `kind=activated|recovered|acknowledged`，`limit` 为 1–100（默认 50），`afterSequence` 接受非负十进制游标。有下一页时返回 `data.nextAfterSequence`，沿用同一规则和筛选项请求。
- `POST /api/v1/alarms/rules/{id}/activations/{sequence}/ack`：空请求体，目标必须是同一规则的激活序号；恢复/确认序号和缺失目标返回 404。首次返回 `data.created=true`，重复返回 `false` 和第一次的同一事件。确认可针对已恢复的历史激活，但不会改变它的恢复时间，也不会改变任何报警当前状态。
- `sequence`、`activationSequence`、`nextAfterSequence` 均使用十进制字符串，避免浏览器损失 64 位整数精度；`occurredAt` 是 UTC 时间。确认尝试走应用原有审计中间件；成功去重的持久证据仍是报警事件记录。

服务从配置点位的已接受采集样本异步计算报警，历史采样关掉也不影响报警。规则条件不可原地改写，不能删除；不包括通知、画面订阅或设备写入。


## 只读运行页

`GET /api/v1/runtime/{slug}/alarms?version=…&objectId=…` 要求管理会话或当前发布画面的有效查看权限。[查询](../internal/transport/runtime_alarm.go)在同一 SQLite 快照验证当前发布版本，按对象非动作绑定取未归档点的当前激活。至多 50 项，多出时 `truncated=true`。返回规则 ID、比较类型、等级、激活时间和该次是否已确认，不返回操作者、阈值或其他点位详情。版本切换不能当作“没有报警”。

## 采集与事务边界

一次已接受的点位观察在同一事务中更新该点规则；如任意规则写入失败不提交其中任何一条。收到时间的重放不会重复写事件，坏质量或不可无损表达的值不参与阈值计算。生产入口复用这道事务边界；SQLite V6 加入生效时间，旧规则保留旧行为，新规则跳过其生效前的积压。回滚到旧二进制前须恢复升级前备份。

有界观察队列的接入约定：单一消费者保持观察顺序；入队不访问数据库；满队列时显式计数并在后续观察前中断延时连续性，而不强制恢复活动报警。启动先清除上次遗留的延时连续性。写入失败在原位置重试，积压和重试必须通过生产诊断接口可见。这是进程内缓冲，不是持久化遥测重放队列；停机窗口的事件不可能靠最新值复原。管理员系统诊断返回 `alarms.queued`、`alarms.dropped`、`alarms.writeFailures`。这些是进程期指标；不宣称停机或高负载场景无遗漏，也不替代现场长稳。服务停机可丢弃未完成的队列，重启不沿用未完成延时。

延时依赖真实的新观察。仅在变化时上报的点位如果长期没有新样本，不假定条件持续；点位及协议的扫描/上报周期应与最大观察间隔共同验收。
