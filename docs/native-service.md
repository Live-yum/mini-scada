# 本机服务示例（开发版）

这里提供 Linux systemd 和 Windows WinSW 服务配置**示例**，未在目标操作系统的服务管理器中做完整安装、停止、恢复或长期运行验收。当前程序只允许监听回环 IP，仅供本机隔离开发和联调，不得用于生产或工业控制。服务运行、端口存活或 `health/ready` 成功都不代表 IoTDB、采集链路、现场协议和历史完整性通过验收。以下命令均需由有权限的操作人员结合目标机器执行；不会因复制示例而自动安装服务。

程序和前端已打包为一个可执行文件；IoTDB 是单独安装、单独维护的外部服务，不包含在这两个示例内。需要历史时，应先按经验证的 IoTDB 版本准备数据库、权限、时间精度和受控网络，再注入 `MINISCADA_IOTDB_HOST`、`MINISCADA_IOTDB_PORT`、`MINISCADA_IOTDB_USER`、`MINISCADA_IOTDB_PASSWORD`。不配置历史库时，管理和实时功能可以运行，启用历史的事件会进入有限的本机补传队列；队列满会拒绝新记录。环境变量在有足够权限的本机账户或进程中可能可见，不是密钥保险箱。敏感值只能由部署者通过受控方式注入，禁止放在仓库、示例文件、命令行参数或日志里。

MQTT 已加密凭据需要每次启动注入同一个 `MINISCADA_MASTER_KEY`，应和数据库备份分开保管；密钥丢失后原凭据不能解密。有关密钥生成、轮换限制和恢复步骤见 [MQTT 凭据](mqtt-credentials.md)。不使用 MQTT 凭据时可不配置主密钥。真实值不随本项目交付。

## Linux：systemd

使用 [mini-scada.service](../deploy/systemd/mini-scada.service) 前，准备一个无交互登录、权限受限的 `mini-scada` 系统账户及同名组，创建 `/var/lib/mini-scada` 并仅授予该账户必要读写权限。将匹配架构、完成校验的服务二进制放在 `/opt/mini-scada/mini-scada`，由管理员管理，服务账户只需读取和执行权限。准备 `/etc/mini-scada`；可选的 `/etc/mini-scada/service.env` 使用 systemd `EnvironmentFile` 语法，由管理员创建并限制为 root 可读写，勿上传版本库或复制到日志。管理这些值时应采用组织认可的密钥管理办法；明文文件和进程环境均不等同安全硬件。

示例读取该可选文件，适用于部署者显式提供历史和主密钥参数；请勿将 `MINISCADA_DATA` 指向不受保护的位置或覆盖回环地址。当前开发程序本身也拒绝非回环监听。`PrivateDevices=true` 会屏蔽物理串口；如需在隔离环境测试 RTU，须另行调整沙箱和仅对应串口的设备权限并完成硬件验证。MGP 默认在受限的 Go 子进程中转换，不需要 Docker 或 Python。仍需在目标服务账户和沙箱下验证子进程可启动、临时数据目录可写，以及超时或停服时能正确回收；本示例不等于已完成这些验收。

例如，确认实际串口是 `/dev/ttyUSB0` 后，可由管理员审查并创建 unit drop-in（如 `/etc/systemd/system/mini-scada.service.d/rtu.conf`）：

```ini
[Service]
PrivateDevices=false
DevicePolicy=closed
DeviceAllow=/dev/ttyUSB0 rw
SupplementaryGroups=mini-scada-rtu
```

`mini-scada-rtu` 是由管理员专门创建并仅授予该串口访问权的示例组；还需用受控 udev 规则或设备管理策略确保对应设备节点的所有权和权限正确。路径、设备号与重插行为可能变化，需根据机器实际设备选择稳定映射并在设备存在时核验 systemd 设备白名单。重新加载 unit 并按维护流程重启后，必须通过真实串口硬件测试和日志确认；不使用 `privileged` 或开放全部串口。此示例不覆盖容器权限或设备热插拔的完整配置。

经管理员核对后，从包含示例的目录将 unit 以 root 所有、不可被普通用户写入的权限安装，再启动：

```sh
sudo install -o root -g root -m 0644 ./deploy/systemd/mini-scada.service /etc/systemd/system/mini-scada.service
sudo systemctl daemon-reload
sudo systemctl enable --now mini-scada.service
sudo systemctl status mini-scada.service
curl --fail http://127.0.0.1:8080/api/v1/health/live
sudo journalctl -u mini-scada.service -n 100 --no-pager
```

使用 `sudo systemctl stop mini-scada.service` 请求停止，检查服务状态及应用进程已退出，再进行维护。`systemd` 会发送 SIGTERM；程序接到信号后先关闭 HTTP、停止采集并尝试在有界等待内把内存事件写入 SQLite 队列。`TimeoutStopSec=60s` 只是服务管理器等待上限，不保证全部队列已排空到 IoTDB，也不能证明无数据丢失。检查日志中的排空错误及停止前后的队列状态；超时、断电或强制终止仍可能丢失未落盘事件。已入 SQLite 的补传队列不等于已经写入 IoTDB。

日志由 journald 管理，可用 `journalctl --disk-usage` 检查占用。管理员应按机器统一策略配置 journald 的持久化、总量和保留期；这会影响其他服务，不能仅依本示例自动覆盖主机配置。分享诊断日志前需检查并移除敏感信息。

## Windows：WinSW

Windows 服务示例 [mini-scada-service.xml](../deploy/windows/mini-scada-service.xml) 对照 [WinSW 2.14.2 配置文档](https://github.com/winsw/winsw/blob/v2.14.2/doc/xmlConfigFile.md) 编写，不包含 WinSW 二进制。由部署者从可信来源获得并按组织流程验证该版本的架构、摘要、签名、许可和所需运行时；断网部署需事先准备。示例使用 WinSW 而非直接用 `sc.exe` 运行 Go 可执行文件，因为当前程序没有实现 Windows SCM 服务接口。

示例使用内置 `NT AUTHORITY\LocalService`，它是多个服务可能共享的低权限账户，并非本应用独占身份。建议使用独立、仅授予“作为服务登录”和必要资源权限的受限账户并调整 XML；不要默认使用 LocalSystem。将受保护的 WinSW 文件命名为 `mini-scada-service.exe`，与 XML 及 `mini-scada.exe` 放在同一受管理员控制的目录，例如 `C:\Program Files\MiniSCADA`；服务账户只需读取和执行，不能修改程序或 XML。

预先创建 `C:\ProgramData\MiniSCADA\data`、`config`、`logs`。仅向服务账户及必要的管理员/SYSTEM 授予相应权限：data 和 logs 需读写，config 仅需读取；移除不需要的普通用户写权限，检查继承 ACL。XML 指定的 `config\service.env` **必须存在**，即使暂不配置 IoTDB 和密钥也应创建一个空文件；该文件按 `KEY=VALUE` 每行一项，由受控的管理员流程生成，不能包含提交到仓库的真实值。仅开启文件 ACL 不会防止服务进程、管理员或具备相应权限的用户读取秘密。确保备份目录与密钥保管位置分离。

在经过审查的管理员 PowerShell 中，从安装目录运行：

```powershell
& 'C:\Program Files\MiniSCADA\mini-scada-service.exe' install
& 'C:\Program Files\MiniSCADA\mini-scada-service.exe' start
& 'C:\Program Files\MiniSCADA\mini-scada-service.exe' status
Invoke-RestMethod 'http://127.0.0.1:8080/api/v1/health/live'
```

停止时使用 `& 'C:\Program Files\MiniSCADA\mini-scada-service.exe' stopwait`，再核查 Windows 服务状态、进程和日志。WinSW 2.14.2 文档说明它**尝试**发送 Ctrl+C；若控制事件无法发送或等待超时，会强制终止子进程。Go 进程已注册 `os.Interrupt`，但本项目尚未实际验证该包装器在目标 Windows 服务会话中能成功送达控制事件，也未验证 60 秒内完成排空；**不得把服务显示 Stopped 当成队列已排空的证据**。强制终止可能丢失尚在内存中的事件。查看 `C:\ProgramData\MiniSCADA\logs` 和 Windows 事件日志，检查失败、超时和排空错误；WinSW 示例按大小轮转日志，但仍需监控磁盘及保留策略。

## 停机备份、恢复和更新

1. 安排维护窗口，停止配置修改和采集；先记录健康、队列及错误状态。停止 Mini SCADA 并确认服务及实际进程均已退出；检查停止日志。然后按所用 IoTDB 版本的官方流程停止写入并制作、校验一致快照。单看服务状态、健康接口或 SQLite 中队列条数不能证明跨系统历史完整。
2. 使用所构建发行目录中的 `mini-scada-scadactl` 可执行文件（备份是其 `backup` 子命令），而非要求目标机器安装 Go。工具的 `--confirm-stopped` 是操作者声明，不会替你验证服务停止；归档目标必须是尚不存在的新文件，且其父目录已存在。只有应用数据/资源时可省略 `--iotdb-snapshot`，但该归档不含 IoTDB 历史。例如在 Linux：

   ```sh
   /opt/mini-scada/mini-scada-scadactl backup create --db /var/lib/mini-scada/config.db --assets /var/lib/mini-scada/assets --iotdb-snapshot /srv/iotdb-offline-snapshot --out /srv/backups/mini-scada-001.zip --confirm-stopped
   ```

   Windows 管理员 PowerShell 示例（目标路径和快照目录需事先确认）：

   ```powershell
   & 'C:\Program Files\MiniSCADA\mini-scada-scadactl.exe' backup create --db 'C:\ProgramData\MiniSCADA\data\config.db' --assets 'C:\ProgramData\MiniSCADA\data\assets' --iotdb-snapshot 'D:\iotdb-offline-snapshot' --out 'D:\backups\mini-scada-001.zip' --confirm-stopped
   ```

   如果没有 `assets` 目录，省略 `--assets`。归档、恢复目标和临时放置要求见 [离线备份与恢复](backup.md)。归档不含主密钥或 IoTDB 密码，须分别安全保管。配置、资源和 IoTDB 快照之间无跨库原子事务。
3. 恢复时保持应用及 IoTDB 停止，使用 `mini-scada-scadactl backup restore --archive <归档> --out <尚不存在的新目录> --confirm-stopped`，核对工具输出和恢复文件。该工具不会覆盖原目录，也不会自动替换在线数据。按 IoTDB 版本官方程序恢复并核验历史，再恢复同一主密钥及应用配置/资源；由操作人员确认路径、权限后先启动 IoTDB，再启动应用并验证健康、队列和实际查询。**示例未验证真实环境的备份恢复演练。**
4. 更新前按上述步骤备份并验证恢复材料，保留旧版二进制；停止后替换为经验证、架构匹配的新版本，再启动并核对迁移、日志及数据。发生迁移问题时先停止，使用已验证的旧版与对应备份按恢复流程处理；不要直接覆盖运行中的 SQLite 文件。

维护服务示例时，可在项目根目录运行 `pwsh -NoProfile -File ./scripts/check-native-service.ps1` 检查 XML 格式和关键默认配置。它不安装服务，也不验证 systemd/WinSW 的实际行为；仍需在隔离的目标操作系统完成启动、停止、队列排空及备份恢复测试。
