# 离线构建

`scripts/build-offline.ps1` 使用已安装的 Go、Node.js、npm 和本机依赖缓存，在独立临时目录构建嵌入前端的 Go 程序。它面向 Windows amd64、Linux amd64 和 Linux arm64；**交叉编译成功不等于目标平台、串口硬件或现场验收通过**。

## 前提

- 安装 PowerShell 7、Go 1.27.5 或更新的稳定版、Node.js 22.12+（22.x）、24.x 或 26+ 及 npm。当前托管验证使用 Node.js 24.24.0 和 npm 11.21.3。脚本不会下载工具链。
- 本机 npm 缓存必须已经包含 `web/package-lock.json` 所需的当前构建主机依赖；Go 模块缓存必须已包含 `go.mod` / `go.sum` 所需依赖。缓存缺失时构建失败，不自动联网补齐。离线环境需要事先按目标组织的受控流程准备与验证这些缓存。
- 有足够的临时空间与输出空间。脚本不会使用或删除当前项目的 `web/node_modules`、`web/dist` 和 `data`。

## 执行

在项目根目录执行：

```powershell
pwsh -NoProfile -File ./scripts/build-offline.ps1
```

默认输出到新建的 `artifacts/offline-<UTC时间>-<随机标识>`。也可指定尚不存在的输出目录；它的父目录必须已存在：

```powershell
pwsh -NoProfile -File ./scripts/build-offline.ps1 -OutputDirectory D:\builds\mini-scada-001
```

输出目录已经存在时脚本立即失败。二进制先在临时工作区编译，再以独占创建方式写入输出目录；若同名目标在写入前出现，构建失败而不会覆盖它。失败后的输出目录通常保留 `BUILD_INCOMPLETE.txt`；如果创建标记文件本身失败，目录也可能没有该标记，但仍是不完整输出，请不要使用。请检查失败信息并选择另一个新目录重试。

脚本只尝试清理本次成功创建且归属标记匹配的临时工作区，清理前检查目标、各级目录及工作区内容是否存在重解析点。若归属或路径无法确认、发现链接、权限不足或清理中发生错误，脚本会保留剩余内容并显示其路径，需由操作人员核实后处理；不能保证临时目录总能被删除。构建过程与其他同权限进程不构成隔离环境，应在受控构建机运行。

脚本设置 Go 的 `GOPROXY=off`、`GOSUMDB=off`、`GOTOOLCHAIN=local` 和 npm 的离线模式；`npm ci` 使用锁文件、禁止安装生命周期脚本及审计网络请求。随后直接运行本地 `vue-tsc` 和 Vite，再以 `CGO_ENABLED=0` 依次编译 Go 程序。脚本本身不主动发起网络请求；这些参数并非操作系统级网络隔离，若需强制隔离，构建机还应由运维在网络层断开外网。

## 产物及核验

已有生产前端构建物时，`scripts/package_release.ps1 -SkipWeb -GOOS <目标系统> -GOARCH <目标架构>` 另行生成单平台候选目录。保留服务文件名 `mini-scada-server`，并附 `mini-scada-scadactl`，Windows 两者均带 `.exe`。`release-manifest.json` 列出两个命令和全部随包说明／许可（含根 `LICENSE`）的字节数及 SHA-256；不自列摘要。该脚本不安装服务、不发布、不签名，也不代替下面的干净缓存离线构建。构建机须自行限制联网并准备依赖；每次为候选指定新的版本名和独立输出目录，不把已安装目录或回退副本作为输出。

`build-offline.ps1` 的每种平台目录分别包含 `mini-scada` 服务与统一维护命令 `mini-scada-scadactl`（`backup`/`assets`/`outbox`/`retention`/`imports`/`mgp`/`mgp-ht-export` 子命令，替代此前独立的 backup/outboxctl/retentionctl/assetsctl/importctl/mgpconvert 程序）；Windows 文件带 `.exe`。`manifest.json` 标记每项仅完成编译，`SHA256SUMS` 记录各二进制的 SHA-256。只有脚本成功退出、`BUILD_INCOMPLETE.txt` 已移除，且清单和摘要文件存在时才可视为构建完成；缺少任一条件都不能使用该目录作为完整构建。

Windows 校验示例：

```powershell
Get-FileHash -Algorithm SHA256 .\artifacts\offline-示例\windows-amd64\mini-scada.exe
```

与 `SHA256SUMS` 中对应行逐项比较。哈希用于校验交付文件完整性；它本身不证明构建机可信或提供签名。不同的 Go、Node、npm 版本和平台环境不保证产生逐字节相同的文件，应记录工具版本并在目标环境独立复核。

构建产物不包含 IoTDB 服务、主密钥、运行数据或备份，也不构成完整离线安装包。转换步骤见 [MGP 导入](mgp-go-conversion.md)，配置与历史数据的备份边界见 [离线备份与恢复](backup.md)。Linux amd64/arm64 和串口等功能需在对应系统及硬件实测。
