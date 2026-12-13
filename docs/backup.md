# 离线备份与恢复


此工具仅在应用和 IoTDB 已停止后使用。`--confirm-stopped` 是操作者声明，工具无法独立验证两个服务是否停止。SQLite 通过 `VACUUM INTO` 生成一致副本；文件资源按内容摘要保存。SQLite、资源和 IoTDB 之间没有跨库事务，一致性取决于停机顺序和 IoTDB 快照制作过程。

如需保存历史，请按所用 IoTDB 版本的官方流程制作并验证一致快照，然后提供快照目录。未提供快照的归档只含配置和资源，不含历史。主密钥、IoTDB 密码等不包含在归档中，需另行安全备份。

```powershell
# 停止应用和 IoTDB，完成 IoTDB 快照后：
go run ./cmd/scadactl backup create --db .\data\config.db --assets .\data\assets --originals .\data\import-originals --iotdb-snapshot D:\iotdb-snapshot --out D:\backups\mini-scada.zip --confirm-stopped

# 只校验归档（临时校验后清理，不创建恢复目录）：
go run ./cmd/scadactl backup verify --archive D:\backups\mini-scada.zip

# 保持服务停止，恢复到尚不存在的新目录：
go run ./cmd/scadactl backup restore --archive D:\backups\mini-scada.zip --out D:\restore\mini-scada --confirm-stopped
```


如果尚无资源或历史快照，可省略对应参数。恢复会先校验完整归档的路径、文件类型、大小和 SHA-256，再创建新目录，绝不覆盖现有目录或文件。恢复输出的 `config.db`、`assets/`、`import-originals/` 和可选 `iotdb/` 需经检查后，分别放到应用目录及按 IoTDB 官方流程恢复；先恢复 IoTDB、核验数据和密钥，再启动应用。归档和恢复目标需支持同一卷内硬链接；放置阶段失败时，新目录会保留以供检查，不应作为完整恢复使用。
