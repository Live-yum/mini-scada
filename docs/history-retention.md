# 历史数据保留期

 IoTDB 历史默认保留 365 天，允许调整。应用**不会自动设置 TTL**（避免静默删除历史），但会只读检查并按配置判定：管理员可在系统设置中设置 `historyRetentionDays`（1–36500，默认 365），系统状态响应的 `ttl.expectedTTLms` 与 `ttl.status`（`matching`/`custom`/`unconfigured`/`unavailable`）据此判定实际规则是否与期望一致。未手工配置时，实际保留期限由 IoTDB 现有规则决定，不应宣称已经启用 365 天。

项目提供 `scadactl retention` 维护子命令（原独立工具 retentionctl），默认只读取并展示全部 TTL 规则及目标日期，不修改数据库。该工具只针对树模型的固定路径 `root.miniscada.**`；默认天数为 365，可用 `-days` 指定 1–36500 天。必须使用有权读取规则的账号；真正设置还需要 IoTDB 管理权限。先配置与应用相同的 `MINISCADA_IOTDB_HOST`、`MINISCADA_IOTDB_PORT`（可省略，默认 6667）、`MINISCADA_IOTDB_USER`、`MINISCADA_IOTDB_PASSWORD` 环境变量，密码不要写入命令历史或提交到仓库。

在项目目录：

```powershell
go run ./cmd/scadactl retention -days 365
```

确认目标地址、现有全部 TTL 规则、备份和业务影响后，使用 `go run ./cmd/scadactl retention -days 365 -apply`，按屏幕提示输入完整确认语。缩短 TTL 可能永久删除历史，预览显示大致时间界限，但不能统计受影响的记录数量；即使首次添加规则也可能缩短当前的无限期保留。成功提交后工具回读目标规则，但不同路径的更具体规则及父级规则可能改变实际生效结果，必须由管理员核对。若规则在预览和确认之间改变，工具会拒绝修改；检查和写入并非数据库原子操作，因此应避免其他管理员同时调整 TTL。写入或回读出现错误时结果可能未知，先重新预览核实，不要假定失败即未生效。TTL 清理可能异步执行，不保证磁盘立即释放。

工具不修改本地 SQLite 补传队列，不会丢弃未确认样本。超过 IoTDB TTL 的积压样本可能被服务端拒绝并阻塞队列，需管理员检查和处理；目前没有自动过期丢弃或过期统计。环境迁移、权限与数据备份、规则冲突及目标设备磁盘容量仍需现场验收。

## 同毫秒采样语义

同一测点同一毫秒（`TimeMS`）只保留最后写入的一条记录。采样策略默认 `interval` 会先做间隔与死区压缩；但质量变化、`mode=all`、`mode=change` 的值变化会放行同一毫秒内的多条样本，最终在写入分组时按 `(pointId, TimeMS)` 覆盖，只保留最后一条。该行为与 IoTDB 同一时间戳只保留最后写入值的语义一致，属于有意设计，避免同一时间键出现多条记录导致查询/导出语义不确定。

需要保留同一毫秒全部事件时，必须引入 sequence 或把时间键改为 `(time, seq)`，并同步升级查询与导出契约，不属于当前 schema；在此之前不要把该行为当作丢失数据，也不要把 `all/change` 模式理解为“同毫秒全事件保留”。本地回归见 `internal/historian/iotdb_group_test.go`，真实 IoTDB 集成验证仍需在配置了 `MINISCADA_TEST_IOTDB_PORT` 的环境执行。

## 排查和保存补传积压

`scadactl outbox` 使用 SQLite 只读模式，对一个显式指定的时间界限统计补传队列，显示匹配条数、字节数、最早和最晚样本时间以及队首时间。这个工具不连接 IoTDB、不修改数据库或删除队列，也不会判断错误一定由 TTL 引起。不同路径规则、时间精度、服务器时间及其他写入错误均可能影响实际结果；应先用 `scadactl retention`、IoTDB 服务端日志等核对真实规则、服务器时间和失败原因。系统设置页仅显示本进程最近一次失败的时间与处理阶段；它可能已经恢复，不能单凭该状态确定 TTL 是原因。为避免泄漏凭据或地址，应用日志不记录历史写入的原始错误。建议停止应用并先备份，或使用一致性的 SQLite 备份副本运行；分析在线数据库可能长期占用读取快照并影响 WAL 清理。`-before` 必须包含时区，比较条件严格为样本时间小于界限：

```powershell
go run ./cmd/scadactl outbox -db .\data\config.db -before 2025-12-06T00:00:00Z
```

可增加 `-export D:\backups\pending-before-cutoff.jsonl`，把该快照中符合界限的样本导出为 JSON Lines，文件必须不存在，工具不会覆盖现有文件。每行包含队列 ID、测点 ID、样本时间、接收时间、原始 `sampleJson` 字符串、记录字节数和入队时间；导出结束后显示行数和 SHA-256。导出可能包含敏感生产数据，使用受保护目录，并单独核对文件内容与摘要。错误或异常中断可能留下不完整文件，只有命令正常结束并输出摘要才视为完成；当前没有自动重新导入能力，不能把导出当作替代完整备份。Windows 上文件访问权限由目标目录 ACL 控制。导出不会清除队列，数据仍可能反复重试；对于确认为 TTL 引起的拒写，管理员可评估在备份和核对全部规则后临时放宽期限，让应用重试，再按业务需要调整保留期。放宽 TTL 不会恢复已经被数据库清除的历史。

隔离验证：使用临时、无外部数据的 Apache IoTDB 2.0.11 容器，预览 `root.** INF`，显式确认设置 365 天后回读到 `root.miniscada.** = 31536000000`，插入远早于保留边界的样本被服务器拒绝。此验证不代表其他 IoTDB 版本、生产权限、现有数据清理进度或现场规则已经验收。IoTDB 路径规则参考 [Apache IoTDB 官方文档](https://iotdb.apache.org/UserGuide/latest/Basic-Concept/Operate-Metadata.html)。
