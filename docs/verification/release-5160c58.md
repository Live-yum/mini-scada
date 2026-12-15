# 候选核验 · 5160c58 · 2026-12-15

**结论：仅为实验室候选，不批准发布或现场投运。** 构建和指定自动回归不能代替依赖风险处置、真库连续对账、专机容量、跨版本回退、长稳和现场签字。此次没有部署、连接真实设备、写入 PLC 或对生产库做操作。

固定输入为 [#33 头提交](https://github.com/Live-yum/mini-scada/commit/5160c5850c72923d0bc0e4b8ded17221e43b01a0)，Git 树 `9707af24fd119da42d9fd9ccf054d099cfdf88b4`，合并结果 `9fb3a3c8f26c989bdd25db25bb347ca8f54eb7a6` 具有相同文件树。PR 工作流可能检出临时合并引用；本地使用头提交重新检出构建。后续仅文档的检查不替代这个版本的执行结果。

## 质量证据

| 层 | 结果与限制 |
| --- | --- |
| L0 | 本地独立 Git 检出，源码检查 1,257 路径、4 个合成夹具。构建使用同一前端锁文件安装的依赖目录；CI 独立安装。工具环境、锁文件摘要见[基线](../performance/baseline.md) |
| L1 | [后端](https://github.com/Live-yum/mini-scada/actions/runs/49555867286)与[前端](https://github.com/Live-yum/mini-scada/actions/runs/49555867177)通过。本地 gofmt 无输出、go vet 通过，Go 顶层 1,073 通过、32 跳过、0 失败。前端 220 个文件边界 0 违规，141 份 Vitest 共 741 项通过，类型与生产构建通过。仍有字体在运行时解析和大分块提醒 |
| L2 | 采集、历史、报警、点表和导入事务见下表。独立 Linux PTY 合成 Modbus RTU：good、42、模拟端无错误，应用退出码 0。不是 Windows COM 或真实串口。候选另跑 3,000 点历史（Outbox 6,000，溢出与写入错误 0，停机排空 89 ms）、十路 WS 30 秒（Good 90,000、非 Good 3,000、溢出 0、采集到 WS P95 上界 91 ms）、样本跨层和两组混合采集短时竞态；两组均恢复 500 个新值。 |
| L3 | [Chromium](https://github.com/Live-yum/mini-scada/actions/runs/49555867177/job/152582129686) 92 项，[Edge](https://github.com/Live-yum/mini-scada/actions/runs/49555867177/job/152582130510) 81 项。另在候选本机复验报警生命周期、模板、历史、趋势组及设备规格，共 10 项 Chromium 通过。此前 #24 首次 Edge 管线拖动断言失败，原提交重跑通过，未降低断言；后续若再现须保留轨迹。 |
| L4 | [基线、采集对照和切屏](../performance/baseline.md)跨多个明确标注的版本，不等于本候选通过专机容量或引擎 A/B。2 万、5 万点短测存在延迟警报 |
| L5 | [原生离线验收](https://github.com/Live-yum/mini-scada/actions/runs/49555876884) 双架构通过，另见下方许可和已知风险；不代表全量交付放行 |
| L6 | 候选独立临时库备份恢复脚本通过，工具测试 4 项通过；没有完成旧版含敏感配置与队列的一致快照、升级、重启两次、回退演练或 1 / 8 / 24 小时长稳 |
| L7 | 未执行。需由现场人员在授权范围内填写下方清单 |

### 复验命令

先准备项目要求的 Go、Node、锁定依赖和浏览器；生成清单会更新工作区，须在独立副本执行。保留原始日志，不将其或现场数据提交到仓库。

```sh
python3 scripts/check_source_tree.py
(cd web && npm ci && npm run boundaries && npm run build:prod && npm run test -- --maxWorkers=2)
mkdir -p verification
go build -trimpath -o verification/mini-scada ./cmd/server
sha256sum go.sum web/package-lock.json verification/mini-scada
git ls-files -z '*.go' | xargs -0 gofmt -l
go vet ./...
go test -count=1 -p 3 -json ./... > verification/go.jsonl
python3 scripts/backup_restore_drill.py
python3 -m unittest discover -s scripts -p test_license_report.py
python3 -m unittest discover -s tools/acceptance -p native_offline_smoke_test.py
python3 scripts/license_report.py
python3 scripts/sbom_report.py
# 只在隔离 Linux 中执行，模拟脚本和服务复制到一次性目录；脚本自行创建 PTY。
d=$(mktemp -d)
cp scripts/rtu_pty_smoke.py "$d/"
cp verification/mini-scada "$d/mini-scada-linux-amd64"
python3 "$d/rtu_pty_smoke.py"
```

本地 Linux amd64 可执行文件 SHA-256：`10d5ca93fafb95f769c7bb4661e4de59f447321ec6c4aab01d8be247f68ccc5b`。本地与 CI 的参数、平台和 Git 元数据不同，不要求二进制相同。32 个顶层跳过项逐个列在[机器可读记录](release-5160c58.json)，其中包括 Windows 特定条件、子进程辅助、真库、外部样本以及必须显式开启的负载。另跑专项不会改写原始跳过数。

## 交付核对与阻断

[原生工作流](../../.github/workflows/native-offline-smoke.yml) 用 Node 20.19.5、npm 10.8.2、Go 1.23.4 和 CGO_ENABLED=0 构建。按标签触发；不是发布、部署或手动签字。已逐份下载归档，比对上传 ZIP 摘要，再核对 evidence.json 架构、通过状态和 binarySha256 与同包 SHA256SUMS 一致。工件按工作流限期保留。

| 架构 | 工件 | 二进制 SHA-256 |
| --- | --- | --- |
| Linux amd64 | [16887232050](https://github.com/Live-yum/mini-scada/actions/runs/49555876884/artifacts/16887232050) | `e6aba34db6529d427855f55d38ae1401fe752cb84a4b7337436c4a99da1b549d` |
| Linux arm64 | [16887845874](https://github.com/Live-yum/mini-scada/actions/runs/49555876884/artifacts/16887845874) | `05f798b531ef4b08e944d98f2a73cee8466691e67c6c2df2217c46c535aa4c67` |

- 许可工具 3 项通过。隔离候选生成 SPDX 2.3，77 个 Go 模块、239 个 npm 包，共 316。两份清单按包名和版本核对；仍有 9 项找不到许可文件、14 项须人工判定。不能将生成表替换为法律或离线分发批准。复核办法见[清单说明](source-inventory.md)。
- 用 [OSV 官方按生态导出](https://google.github.io/osv.dev/data/) 在本地初筛，未上传项目或清单。Go / npm 下载元数据和摘要见 JSON。按生态、精确包名、列举版本或 SemVer 版本区间比对，忽略已撤销公告；使用 node-semver 7.8.6。候选清单版本与初筛输入一致。10 个 Go 模块、9 个 npm 包版本匹配（npm 锁中 6 个仅开发用途、3 个非仅开发用途）；本地 Go 工具链与标准库亦需单列复核。**这是版本匹配，不是已确认可达漏洞或独立漏洞数。** 包是否进入产物、构建与实际调用路径、平台限制、修复版本和公告别名仍须逐项核实。不得在完成风险处置前发布；依赖变更另起 PR，复核兼容、许可和双架构构建。

## 按工作包交接

| 阶段 | 已有依据 | 仍缺的验收 |
| --- | --- | --- |
| M0 | [固定环境与实测](../performance/baseline.md)、原[隔离 IoTDB 历史记录](../performance/results/2026-12-15-ms015-iotdb-local.json) | 原记录不是这次真库复跑；候选须重验真库、硬件与字体 |
| M1 | [混合协议](mixed-protocol-isolation.md)、[超时实证](modbus-timeout-fairness.md)、代次屏障、MQTT 重订阅与回收 | 共享网关整轮硬预算、订阅标准时窗、RTU 混合、真实 Broker 重启、DNS / 证书 / 凭据失败矩阵、压力归因和专机重跑 |
| M2 / M5 | [质量时间契约](../data/sample-quality-and-time-semantics.md)、[并发确认与趋势](alarm-context-sessions.md)、跨批同毫秒、队列字节边界、写成后本地确认失败重放 | 八处观测统一编号与逐条对账、报警风暴和多次重启、真实停写补传与导出、全部查询边界和权限组合、分阶段延时 |
| M3 | [场景 100 / 1,000 / 5,000](engineering-scene-fixtures.md)、[三格式点表](point-import-matrix.md)、[模板参数与副本](template-insertion-parameters.md) | 复杂工程全部手势计时和内存、纯 UI 末页绑定、跨标签草稿冲突与断电恢复、归档和地址冲突全部组合；不支持参数直接创建绑定 |
| M4 | [窗口裁剪](runtime-layout-culling.md)、动态几何真实像素、[50 次切屏](runtime-switch-recovery.md) | 固定变化序列 1 / 50 / 全批、DPR 2 与高缩放、交互轨迹、缓存与资源保留、增量对强制全量、引擎至少五对交替 A/B 与足量观测 |
| M6 | 本记录及[测试策略和开源复核](../testing/test-strategy.md) | 依赖风险与许可处置、目标 Windows 服务启停、升级回滚与 1 / 8 / 24 小时长稳、现场签字，均未完成 |

## 回退与现场签署

本轮没有数据库迁移、格式升级、生产写入或依赖版本变动。出现回归，按功能撤销对应 PR，并复跑同一组检查。网关调度须整体检查相互依赖的 #14、#16、#17 和 #26；不能仅截短超时来改变结果。若以后引入不兼容变更，先由发布负责人停机、保全新数据与账本，再恢复匹配的旧二进制、配置、资源、密钥和历史快照；**不得拿旧程序直接打开新库**。恢复后先核验历史，再启动、复验登录、权限、实时流与发布指针。当前未测停机时间或恢复点，不承诺 RTO/RPO。

现场清单（负责人、日期、签名与风险接受人均未填写）：① 目标 CPU / 操作系统 / 浏览器与字体；② 现场只读连接授权、协议、网络和时间同步；③ 点位映射、单位、质量、报警时序和断链恢复；④ 历史、权限、备份、升级回退和差异清单。任何缺项保持未验。
