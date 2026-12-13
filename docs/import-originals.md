# 导入原件保留与清理

暂存导入时，服务会把**原始上传字节**写入 `<数据目录>/import-originals/<batchId>`（0600、写入后 sync、批次内唯一），`import_files.storage_key` 记录 `originals/<batchId>`，并通过诊断 `SOURCE_RETAINED` 提示。原件用于事后核对“当时到底上传了什么”，不可被再次导入或转换覆盖。

- 浏览器：暂存面板“下载原始导入文件”调用 `GET /api/v1/imports/{id}/original`（仅管理员会话，附件名已清洗）。
- 同一页面还可下载导入报告 JSON（候选/诊断/未解析汇总）。
- 原件不随提交/取消自动删除；清理需要显式工具。

## `scadactl imports`

```powershell
go run ./cmd/scadactl imports -data data                 # 只报告（默认 30 天宽限）
go run ./cmd/scadactl imports -data data -apply          # 输入确认语后删除
go run ./cmd/scadactl imports -data data -older-than 720h -apply
```

规则：

- 默认 dry-run；`-apply` 必须输入 `DELETE ORIGINALS <数量>` 才删除。
- 仅删除 **cancelled / committed** 批次且“文件修改时间与批次更新时间孰晚”早于宽限期的原件；**staged / failed 批次保留**（可能仍需检查/重试）。
- 文件不存在记录或大小/路径不匹配且超过宽限期的文件也会列入候选（未被引用/记录不一致）。
- 数据库 `import_files` 记录不删除；记录声称保留但文件缺失只报告，不修复。
- 删除前重新读取记录，状态已变化为 staged/failed 的批次会跳过。
- 仅本机文件清理；多实例共享数据目录时需确认其他实例未在暂存，建议停机或维护窗口执行。

## 边界

- 服务内置在线 GC（默认开启）：每 6 小时运行，清理 cancelled/committed 批次中超过 30 天宽限的原件及过期未引用文件；staged/failed 永不自动删除。可用 `MINISCADA_ORIGINALS_GC=off` 关闭、`MINISCADA_ORIGINALS_GC_INTERVAL` / `MINISCADA_ORIGINALS_GC_MIN_AGE` 调整；最近一次结果见 `GET /settings` 的 `originalsGc`。手动 `scadactl imports` 仍可用于受控立即清理。
- 清理后 `GET /imports/{id}/original` 返回 404，草稿/版本不受影响。
- 原件包含上传时的原始内容，可能含敏感信息；下载与备份目录需按敏感数据管理。

相关：[使用手册](user-guide.md)。

## 总量配额

服务在写入新原件前统计目录内文件数与字节数，任一超限时返回 **507 `QUOTA_EXCEEDED`**（提示使用 `scadactl imports -apply` 清理），本次暂存会清理已写入的暂存文件，不产生半成品。

| 配置 | 默认 | 说明 |
|---|---|---|
| `MINISCADA_ORIGINALS_QUOTA_MB` | 2048 | 原件目录总字节配额（1–102400 MiB） |
| `MINISCADA_ORIGINALS_QUOTA_BYTES` | — | 测试/特殊部署用字节级覆盖（优先于 MB，≤1 TiB） |
| `MINISCADA_ORIGINALS_MAX_FILES` | 5000 | 原件文件数上限（1–1000000） |

`GET /api/v1/imports/originals/usage`（管理员）返回当前 `files/bytes/quotaBytes/maxFiles`，可用于告警与运维巡检。配额只做上限保护，不自动删除；清理仍使用 `scadactl imports` 的延迟删除流程。
