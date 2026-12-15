# Go 工具链、依赖与固定工程夹具

此工作包调整构建输入，不更改默认 SQLite、可选 Turso 0.8.4、数据库结构、协议超时或排序。固定 [Go 1.27.5](https://go.dev/dl/)；在 Linux amd64 校验官方归档 SHA-256 `174b28eaedab04ef98bf14ee72d24122d14f66fcde618c76028b61d9f88fff91` 后运行。Windows 离线构建验证本机版本，不下载工具链或依赖、不覆盖输出。原有 Node 与前端结果见[独立工作包](web-dependency-refresh.md)。

|输入|调整|
|---|---|
|Go|1.23.4 → 1.27.5；根模块和可选 Turso 外层模块一同使用。|
|Excelize / Apache Thrift|2.9.0 → 2.11.1；0.15.0 → 0.25.0。重点回归受限 XLSX、事务、真实 IoTDB 循序回放。|
|Paho MQTT|1.5.0 → 1.5.2；回归合成代理、隔离的订阅/轮询和恢复。|
|Go x/...|crypto 0.62.0、image 0.49.0、net 0.65.0、sys 0.51.0、text 0.45.0、sync 0.25.0。其余传递变化见两份锁。|

## 证据与不能推断的结论

- 用 [govulncheck](https://go.dev/doc/security/vuln/) v1.11.0、该工具报告的数据库快照 2026-12-11T21:51:05Z，分别在旧根模块/旧 Go 和新根模块/新 Go 运行 `govulncheck -scan=package -json ./...`。旧有 137 个不同的公告 ID 包含模块级版本命中，101 个有导入包级命中；新图未返回任何 finding。计数对所有 finding 的 `osv` 字段去重，不能当作可被利用的个数。全源码符号分析在共享临时机中止，不将空白输出来作通过。随后对 Linux amd64 `cmd/server` 的实际编译产物跑 `govulncheck -mode=binary -json`，也没有 finding；摘要 `e19dcbd06837f7ce1e3aa883204a566f230050e6e279640ce705d9e26a882bd6`。跨编译目标 Windows amd64、可选 Turso 外层 Go 模块的导入包扫描也没有 finding，不代表 Windows 实机执行或扫描了 Turso 所含原生组件。
- 新工具链使原 2×2 透明 PNG 编码成不同字节，真正导致工程测试摘要变化。固定原 74 字节测试素材，三档工程 JSON、全部像素及原 SHA-256 被保留，不放松断言，不改生产资产编码。修复后启用 5 档超限测试，Go 顶层 1,105 项通过、36 项跳过；跳过不计入覆盖。
- [源码清单](source-inventory.md) Go 77、npm 216、SPDX 293 个版本条目，输入校验和不变。确认 Thrift 0.25.0 的顶层源码仍列其他文件的授权文本；识别器不应仅因读到其中的 Apache 关键词就决定整体。Thrift、yaml.v3 两个混合许可仍待交付方审核。可选 Turso 原生库、系统运行时和容器许可证不在这份根清单。
- 扫描指定时间点和包范围不是分发许可或完整安全结论。原生平台、窗口、MGP、现场网络和签署仍看[发布](release-226ce4e.md)与[长稳](runtime-browser-endurance.md)的独立证据。

- 可选模块用独立 `go work` 引用同一根源，`go mod tidy -diff` 没有变化，模块验证通过，`go test -count=3` 通过。裸 `go mod verify` 会把本地替换误当远端压缩包并提示缺归档，不将它计为通过；使用原工作流的工作区校验。本次不更换 Turso WAL、默认缓存尺寸、持久化或选择策略。
- PowerShell 离线脚本用 [官方 PowerShell 7.7.1](https://github.com/PowerShell/PowerShell/releases/tag/v7.7.1) 解包校验后做语法解析，并对既有临时文件隔离执行定向安全检查。Windows 托管三目标两程序的模拟路由不能替代 Windows 目标机上的服务安装和重启。

同一个 Linux amd64 服务用 Chromium 160.0.8195.19 跑 V1 工程、历史结果一致性和趋势组，共 3 项通过。5,000 图元的工程摘要仍是 `1f00728f83cd2d2da80b1ab7dc39700db828958052c856b6d7adbe600fbf26e8`，500 点映射，发布后 5,001 图元，真实像素检查通过。未将此短测当作持续负载。

逐字节对比两份本地检出的 262 个根模块 Go 生产源文件和 47 个前端构建产物均一致；在同一 Linux 宿主上，Linux amd64 的 `-trimpath -buildvcs=false` 服务从 52,494,465 字节增长到 61,495,542 字节（+17.1%）。两端 Go 工具链和 Go 依赖都不同；这是未剥调试信息的文件大小，不是进程常驻内存，也不能由此推断启动或采集 P95。
