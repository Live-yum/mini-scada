# Mini SCADA 开源对标优化执行计划

> **当前隔离候选复核：[新版 Go 和前端依赖、混合采集与十页一小时](../verification/release-1e22ceb.md)。** 本次仍不签署连续 8/24 小时、目标机、L7、外部 MGP 与分发许可。下方保留早期路线和分阶段快照。

> **2026-12-16 复核：[226ce4e 的 L0–L7 证据与未通过项](../verification/release-226ce4e.md)。** 50 / 20,000 和 100 / 50,000 各两种协议组合共 12 个全时窗作业通过；十页持续 1 小时另验。8 / 24 小时、真实网络、最终依赖风险和现场签署仍缺。当前采用 [Leafer UI 2.3.5 与锁文件更新规则](../verification/leafer-build.md)。下方原始路线与清单保留当时结论，不当作当前发布许可。

> 2026-12-15 · [基线版本 718c29f](https://github.com/Live-yum/mini-scada/tree/718c29fa87cafd6dbeabfca29326bfc6f0b71f9b) · [复验代码 3fa2685](https://github.com/Live-yum/mini-scada/commit/3fa26852ab0e88319cb23ab485321a27875244ae) · 本地只读监控版。

**早期基线：5 连接 / 500 点已完成轮询三段对照。** 本轮从 `a15aca3` 继续；早期 Windows 与真库记录仍保留在下方，不可混为同一次验收。[Linux 基线及分轮数据](../performance/baseline.md) · [测试策略与七项开源对标](../testing/test-strategy.md) · [候选核验与未完成项](../verification/release-5160c58.md)。下一步优先核实依赖风险，专机复测大规模延迟，补共用网关整轮预算、真库对账与长稳。保留 `leafer-ui@2.3.4`，不因短测更换引擎。

[当前验证结果](#verified) · [M0 基线](#m0) · [M1 采集](#m1) · [M2 与 M5 数据和报警](#m25) · [M3 编辑器](#m3) · [M4 画布](#m4) · [Leafer 选型](#leafer) · [验证命令](#checks) · [M6 发布与回退](#m6)

## 计划依据与执行顺序

- `deep-research-report (1).md` 是摘要，指向的完整报告未随文件提供。采用其中的协议分层、统一质量与时间判定、有界投递、历史查询授权和可观测性建议。同名 Python 项目的死区、队列和协议问题只转成待测场景，不列作本库已知缺陷。
- `mini-scada 开源对标优化提示词.zip` 中的 `miniscada.html`、路线图和测试矩阵提供 M0–M6、五个方向各四个工作包以及 L0–L7 验收分层。路径、容量、现有行为按本库核对。工作包从已具备的能力出发，优先补验证缺口。
- 工程约束以 [README](../../README.md)、[部署边界](../deployment-boundary.md)、[场景契约](../scene-document.md) 和 [前端分层](../frontend-scene-boundaries.md) 为准。只读采集，报警确认只记录处理状态。脚本转换只输出允许的声明式能力。保留回环部署、管理会话与限域分享的权限区分。
- 五项对标仅借鉴设计。IoT Master 对应连接与协议解耦，Smart Site 对应报警生命周期与工作台，FUXA 对应编辑和运行分离及模板复用，Meta2d.js 对应视口、分层与帧合批，json-scada 对应原始观测与统一处理分离。不移植外部源码、图元或执行插件。引入依赖时逐版本核对来源、LICENSE、NOTICE、传递依赖、离线分发和产物大小。

| 顺序 | 牵头角色 | 本阶段交付 | 进入下一阶段的条件 |
| --- | --- | --- | --- |
| M0 | 集成负责人、测试 | 复现并修正画布采样，固定环境和基线 | 规定检查可重跑，十页演练连续三轮达标，跳过项列明 |
| M1 | 采集后端 | 多协议压测、隔离、重连、代次回归 | 故障注入时健康连接持续采样，旧代次写入为零 |
| M2 + M5 | 报警、历史后端与工作台前端 | 共享样本序列、事件账本、补传与查询、权限和工作台 | 同一序列逐层比对，允许的投影差异有明确断言 |
| M3 | 编辑器前端、场景后端 | M1 后与 M2/M5 并行，完成旧图兼容、复用和编辑事务 | 编辑、保存、重开、发布往返无损，形成 M4 固定夹具 |
| M4 | 渲染前端、性能测试 | M3-01 夹具与 M5-01 样本固定后建基线，再调优及评估引擎 | 功能无回退，发布范围与压力探索分别有证据 |
| M6 | 发布负责人、现场验收人 | 汇总同一候选版本的 CI、长稳、迁移、恢复、交付及现场清单 | 每项均有证据和结论，未覆盖范围随版本披露 |

每个工作包先复跑已有测试，再为未覆盖的情形补最小复现。已有行为满足预期时，只补缺失测试或文档。修复、性能优化、依赖升级、数据库迁移、场景格式变更分别交付，避免一个回退动作牵连多项能力。

<a id="verified"></a>
## 早期验证结果（718c29f / 3fa2685）

**测试修复已通过本机复验。** 下表中的主线自动检查、前端单元测试、原有负载与性能数据对应 `718c29f`。在与 `3fa2685` 对应的工作区重建服务并复跑 Go 全量、格式、静态检查、十页浏览器演练、双浏览器定向回归和真实 IoTDB 集成。详见[本地测试证据](../performance/results/2026-12-15-ms015-iotdb-local.json)以及 [M0-04 起的复验说明](#probe)。

| 范围 | 已执行及结果 | 证据边界 |
| --- | --- | --- |
| 主线自动检查 | [后端](https://github.com/Live-yum/mini-scada/actions/runs/49473968494) 通过。[前端及浏览器](https://github.com/Live-yum/mini-scada/actions/runs/49473968490) 通过，Chromium 85 项、Edge 74 项 | 浏览器使用指定用例清单，未覆盖按环境变量启用的压力演练 |
| 本地构建与静态检查 | 源码树检查 1,226 条跟踪路径、4 个合成样例。`go vet ./...`、生产前端、嵌入式服务和 `scadactl` 构建成功 | 5 个文件已格式化，按 LF 复核全部 602 个 Go 文件，差异为 0。构建产物未做现场交付 |
| Go 功能与竞态 | 全量顶层测试 1,072 通过、32 跳过、0 失败。基线版本的采集器、全部驱动、报警、历史和传输的 `-race` 均通过。另选 13 项关键用例各重复 5 次通过 | 包括分组顺序、类型映射、块读取回退、代次、跨层样本、分享权限、重新发布、设备深分页和点表导入。重复 5 次不抵扣 M1-04 的 20 次要求 |
| 前端 | Vitest 141 个文件共 737 项通过。分层检查 219 个文件、0 违规 | 本地复用已有依赖，自动检查从锁文件安装。本地浏览器测试改动未改变前端产品代码与锁文件 |
| 本地浏览器功能 | Chromium 30 项、Edge 26 项通过。两端覆盖风机、画布、文本、离线字体、运行状态和报警。Chromium 另验点表和 251 个设备标签翻页 | 修复后另跑风机与运行页回归，两端各 14 项通过，重复用例不累加。基线当时未把设备工作台纳入 Edge |
| 3,000 点历史短测 | `TestHistoryLoadSmoke` 通过，约 12 秒，Outbox 6,000 条，事件队列剩余、溢出和写入错误均为 0，关停排空耗时 198 ms | 验证本机队列写入和关停，真库验证使用单独的较小样本 |
| 3,000 点运行流 | `TestRuntime3000StreamSmoke` 通过，10 个客户端各 300 点，30 秒记录 90,000 个正常样本、3,000 个非正常样本。超过 30 秒延迟统计上限的样本为 0，正常样本最大间隔约 1.102 秒，采集至 WS 的 P95 上界 101 ms | 仅到 WebSocket。另见 [单页浏览器基线](#measurements) 和下方十页演练 |
| 3,000 点浏览器演练 | 正式用例连续三轮 30 秒及一轮 120 秒均通过。每轮 3,000/3,000 点，停采、重启、断网和恢复四项通过 | [逐轮延迟和验收条件](#probe)。未改变生产画布或引擎配置 |
| 真实 IoTDB | 全新隔离实例 10 项通过，覆盖历史读写、保留期、确认丢失后重试、停库重启补传和 OPC UA 画面历史 | 本地仿真数据，未连接现场设备 |

**覆盖边界。** 常规 Go 全量跳过的 32 项中，10 项 IoTDB 和 2 项负载测试已通过显式开关另行验证。其余涉及真实 HT/MGP 材料、平台权限与符号链接、子进程辅助入口。3,000 点仿真推流的 1 小时长稳在约 14 分 50 秒时手动中止，不计为通过。现场数据源、全量浏览器矩阵、离线交付和 1/8/24 小时长稳仍待验收。

<a id="m0"></a>
## M0　建立可复现基线

**M0-01　锁定版本。** 从仓库根目录检查本地与远程版本、依赖锁和环境。版本或夹具发生变化后，在同一条件下重测受影响的路径。

```powershell
git status --short --branch
git rev-parse HEAD
git ls-remote origin refs/heads/main
go version
go env GOOS GOARCH CGO_ENABLED
node --version
npm --version
Get-FileHash -Algorithm SHA256 go.sum,web/package-lock.json
```

本次使用 Go 1.23.4、Node 20.19.5、npm 10.8.2、Playwright 1.66.0、Chromium 160.0.8195.19 与 Edge 159.0.4402.55。前端生产构建阶段将 Go 运行时并行度设为 2。以下 SHA-256 对应当前 Windows 工作副本或本轮生成物，跨平台比较时先确认换行和构建参数。

| 文件 | SHA-256 |
| --- | --- |
| `go.sum` | `07a2a72fc7d2e4295500f905e3184150d0602ca2a49aef0d7c7d208d5f746d06` |
| `web/package-lock.json` | `311c1a13f4313fd17d6d1020438e5b600687c34890c8a112bc398d6ffc4a5967` |
| `mini-scada.exe`（基线） | `3354c8a72fe1e21b3642ebd5acf89e03f98da136ff3647b61b2933511b40713d` |
| `mini-scada.exe`（本地复验） | `7d52c88aa6806c7460e0f79ad43c370cff586db91f502147b78f522cc753173e` |
| `runtime-engineering-baseline.spec.ts` | `266cdfaec349304aeebdcc516844e8ca4b1950229aef7099e4ed605490048b7e` |

**M0-02　核对当前实现。** 逐项对照源码和测试。将已有能力、缺少的证据和可以稳定复现的缺陷分开登记。

| 领域 | 现有入口与行为 | 首个应补的证据 |
| --- | --- | --- |
| 采集 | [collector.go](../../internal/collector/collector.go) 的 `Sync → run → publishLocked` 已按连接启动 worker 并检查 generation。[quality.go](../../internal/collector/quality.go) 处理质量和过期。 | 多连接中的长尾延迟、跨块回退预算、取消到完全退出耗时 |
| 存储 | [sqlite.go](../../internal/storage/sqlite.go) 启用 WAL、外键、5,000 ms busy timeout，最大打开连接数为 1。业务中有 `BeginTx`。 | 同时导入、确认、写队列时的等待和回滚。未验证前不假设全局采用 `BEGIN IMMEDIATE`，不先扩大连接池 |
| 历史 | [history.go](../../internal/transport/history.go) 配置 EventHub 容量 65,536，SQLite Outbox 最多 2,000,000 行、1 GiB。[sampler.go](../../internal/historian/sampler.go) 在事务提交后更新死区基准。 | 入队失败后同值重试、同毫秒不同值冲突、持续采集和报警期间的积压消退 |
| 报警 | [alarm_runtime.go](../../internal/transport/alarm_runtime.go) 接收观察，Dispatcher 容量 1,024。[alarm.go](../../internal/transport/alarm.go) 已暴露规则、活动、事件、启停与确认接口。 | HTTP 并发确认、队列溢出、跨代次恢复和重启后页面一致性 |
| 工作台 | [reusableTemplates.ts](../../web/src/features/screens/editor/reusableTemplates.ts)、[editorHistory.ts](../../web/src/features/screens/editor/editorHistory.ts)、[模板后端](../../internal/templates/document.go) 已有静态模板与编辑历史。 | 跨图复制、冲突恢复、复杂选择、属性编辑引起的序列化次数 |
| 运行画布 | [sceneModel.ts](../../web/src/shared/scene/model/sceneModel.ts) → [runtimePatchQueue.ts](../../web/src/shared/scene/renderer/runtimePatchQueue.ts) → [SceneCanvas.vue](../../web/src/shared/scene/renderer/SceneCanvas.vue)。已有窗口化、帧调度、补丁和销毁。 | 动态几何进出视区、过载后全量恢复、实际像素耗时、切屏残留 |

**M0-03　控制变量。** 以本轮环境和版本建立功能与性能基线。后续对照使用相同机器、浏览器、夹具、场景种子、采样周期和运行时设置。一次只更改一个变量。用例更新时先在原版重测，保留失败截图和堆栈。

<a id="probe"></a>
### M0-04　3,000 点浏览器演练已修复

[原始失败记录与诊断对照](../performance/results/2026-12-15-718c29f-artboard-diagnostic.json) 显示，十页均收到正常 WS 样本，画布随图元边界裁为 392×292。探针要求 420×330，导致整轮没有读取像素。诊断副本确认固定画板可恢复采样，随后在[正式用例](../../web/e2e/specs/runtime-3000-browser-rehearsal.spec.ts)中完成修正。

- 用不绑定测点的白色底板固定原点与 420×330 的内容边界。每页仍有 300 个动态色块。采样、停采和联网恢复共用 `slot(0)` 定位标记点。
- 开始前逐页校验光栅尺寸、设备像素比 1 和首个色块的占位色。结束时复核光栅、覆盖数、错误点位、时钟和延迟桶溢出。失败时记录页号或各页实际观测，保留原有超时与颜色匹配条件。另用临时副本去掉底板做反向验证，第 1 页在采样前即报出 392×292 的实际尺寸，未生成结果文件。
- 在同一服务程序上连续执行三轮 30 秒和一轮 120 秒。每轮十页均各覆盖 300 个点，意外点位、无效时钟与溢出均为 0。四项恢复耗时取全体页面标记点均达到目标状态的时间。详见[逐页结果](../performance/results/2026-12-15-ms015-iotdb-local.json)和[复验命令](#rehearsal)。

| 轮次 | 覆盖 | 采集至像素 P95 上界 | 停采至占位 | 重启至有效像素 | 断网至占位 | 联网至有效像素 |
| --- | --- | --- | --- | --- | --- | --- |
| 30 秒 · 1 | 3,000/3,000 | 156 ms | 177 ms | 205 ms | 85 ms | 130 ms |
| 30 秒 · 2 | 3,000/3,000 | 154 ms | 209 ms | 182 ms | 97 ms | 122 ms |
| 30 秒 · 3 | 3,000/3,000 | 157 ms | 207 ms | 200 ms | 109 ms | 130 ms |
| 120 秒 · 延长 | 3,000/3,000 | 159 ms | 245 ms | 237 ms | 165 ms | 203 ms |

同一测点的连续等值样本不计为新绘制。覆盖数表示至少匹配到一次该点的正确颜色。各轮为功能短测，不能推断长稳表现。另跑 `runtime-clean` 的无底板默认布局、缩放与点击命中回归，保留生产画布按内容自适应的行为。

### M0-05　Go 格式已清理

已对 `internal/collector/modbus_batch_test.go` 与 `internal/importer/` 下的 `async_import.go`、`commit_per_screen_strategy_test.go`、`screen_import_test.go`、`tabular/types.go` 执行 `gofmt`。逐个核对结果与基线文件直接格式化的输出一致，变化仅涉及空白及导入排序。采集和导入包测试已通过。前端的路由组件、Teleport、字体 URL 与构建体积提示仍按维护项跟踪。

### M0-06　真实 IoTDB 隔离验证

本地使用 [Compose 配置](../../deploy/compose/iotdb.compose.yaml) 固定的 IoTDB 2.0.11 Linux amd64 镜像，绑定回环地址，使用独立网络、临时数据卷和合成测点。十个专项覆盖类型与边界、历史查询、写入重试、批量写入、结构缓存、保留期、断库补传和 OPC UA 发布画面历史。[用例及实测记录](../performance/results/2026-12-15-ms015-iotdb-local.json) 与常规测试分开统计。

1. [OPC UA 发布历史](../../internal/transport/opcua_iotdb_published_integration_test.go) 原先只初始化 SQLite 初始表，发布记录写入时返回 500。测试库现加载项目已有的 `014_screen_publications` 迁移。连续三次验证本地仿真端读数从 42.5 变为 67.25，按同一画面版本、测点、质量和毫秒时间核对实时与入库结果。
2. [停库恢复](../../internal/historian/iotdb_fault_test.go) 曾在 `SHOW VERSION` 已成功、分区尚不能写入时遇到 906。现在只对独立探针的同一测点和时间键做限时写入检查，等待上限 120 秒。停库后 6 行必须保留，恢复后一次正式补传即须成功。逐条核对时间、质量和值，队列行数和字节计数均须归零。连续停库恢复三轮均通过。
3. 这组用例使用本机数据库与 OPC UA 模拟端。混合协议故障、实时与报警并发、生产规模积压消退和现场设备长稳留给 M1、M2/M5 和 M6。

**退出记录。** M0 的十页演练已达到三轮要求。性能波动范围尚需多轮测量。在 `docs/performance/baseline.md` 汇总基线与候选版本、硬件与浏览器、场景哈希、命令、耗时、通过/失败/跳过数量和证据路径。

<a id="m1"></a>
## M1　连接隔离、超时与恢复

责任范围包括 `internal/collector`、`drivers/{modbus,opcua,mqtt,httpjson,simulator}` 和连接状态记录。保留驱动提供协议值、状态与源时间，采集器统一处理转换、质量、顺序和分发的边界。先证明是否存在阻塞，再决定是否调整调度。

| 工作包 | 执行步骤 | 验证与完成条件 |
| --- | --- | --- |
| M1-01 多连接夹具 | 以 [load_smoke.py](../../scripts/load_smoke.py) 的 3,000 仿真点和 30 秒观测窗口做短测对照。另建可固定种子的混合协议夹具，TCP 使用回环模拟端，RTU 使用虚拟串口，OPC UA 分轮询与订阅，MQTT 用本地 Broker，HTTP JSON 支持延迟和错误响应。 | 输出每连接计划/实际周期、样本数、P50/P95/最大间隔、超时、重连、状态切换、CPU、RSS、Go heap、goroutine、句柄及 socket。固定点数改连接数，再固定连接数改点数。缺少某驱动环境须单列。 |
| M1-02 慢连接隔离 | 沿用现有按 unit、area 排序和统一类型校验。健康、持续超时、每五次超时一次的连接同跑。检查 `readModbusDue` 当前每块连续 3 次失败后停止逐点回退的逻辑，重点测多块全超时、好坏交错、无响应和单个非法地址。 | 记录每轮请求数与耗时。无响应时按连接总预算早退，孤立坏地址不连带正常邻点。核对超时清理、迟到响应隔离、取消及锁等待。若现有实现不达标，先加失败用例，再按协议补 deadline 和总预算。 |
| M1-03 重连与资源 | 注入 Broker 重启、掉线、DNS 短失效、证书失效、凭据解密失败。复查 OPC UA 订阅已有 1–30 秒退避和其他驱动策略，必要时补有界抖动及健康后的重置。 | 同一连接仅有一个有效 worker。故障期间不重复记录相同状态，不把永久配置错误变成高频重试。取消和关闭后计时器、订阅、连接可回收，日志只含脱敏原因。 |
| M1-04 代次与顺序 | 扩展 `sync_race_test.go`、`latest_order_test.go` 和 `config_isolation_test.go`。用屏障暂停旧回调，修改配置或停启后先送新代次，再释放旧回调。覆盖数据、连接状态和报警链路信号。 | `-race` 下重复至少 20 次，旧样本不能复活状态、覆盖新值或生成新报警。历史允许旧代次已接受的样本和约定终态按序排空，切换后才抵达的旧代次回调必须被拒。 |

**规模与判据。** 连接数 / 总点数分别为 5 / 500（日常短测）、20 / 5,000（夜间）、50 / 20,000 和 100 / 50,000（专用机容量探索）。五条连接不足以同时覆盖全部协议变体时轮换组合。超过单次 10,000 行导入限制时分批准备数据。记录构造成功的点数，不能把被拒绝的输入计入负载。

建议以相同配置健康对照预热 1 分钟、测量 5 分钟，再注入故障 5 分钟并恢复 2 分钟，完整跑 3 轮。健康轮询连接在故障窗口的 P95 间隔暂定不超过对照的 1.20 倍，且无连续 3 个预定周期的空窗。订阅按预设发布序列和保活验证。单连接取消后以其 I/O 截止时间加 2 秒为初始清理预算。以上为待 M0 校准的实验门槛。若失败，按锁等待、I/O、回退次数和下游积压拆因，保留原策略作为对照，按协议回退调度变更。

<a id="m25"></a>
## M2 与 M5　同一组样本验证实时、报警和历史

共用一个测试时钟、一条已发布的仿真点、一个独立配置库和可切换故障的历史写入端。先在测试中建立比对表，不为对齐字段引入新的消息总线或改写公开协议。每层保留自己的标识和精度。历史补传的目标仅是历史库，不能将补传记录重新送回采集器或报警评估器。

### 第一条可重放的验收序列

以 [样本链路集成测试](../../internal/transport/sample_contract_integration_test.go) 中的 `TestSampleContractAcrossRuntimeAlarmsAndOutbox` 为起点。配置 `history_mode=all`、高限 10、无延时，固定同一 `pointId`、规则和发布版本。每一步使用有截止时间的事件等待或队列屏障，禁止用固定休眠推断写入完成。

| 输入或动作 | 实时 HTTP / WS 与前端 | 报警账本 | 历史与补传 |
| --- | --- | --- | --- |
| 尚未开始采集 | 初始快照 `unknown`，值为空 | 无事件 | 尚无有效采样 |
| 启动，读数 12 | `good`，保留接收时间和最后正常时间 | 仅一次 `activated`，记激活序号 A | 可见 12 的正常采样 |
| 对 A 连续确认两次，再扩展为并发确认 | 读数不受影响 | 仅一次 `acknowledged`，引用 A，条件仍活动 | 无人为注入的采样 |
| 主动停采，模拟 Sink 写失败 | 当前缓存清除，显示 `unknown`，不显示 12 | 不恢复，不新增激活 | 已启用历史的连接产生 `bad/null` 终态，失败批次仍在队列 |
| 重启后读数 2，恢复 Sink | 当前为 `good/2` | 仅一次 `recovered`，引用 A | 按原行 ID 顺序重试，包含 12、终态、2。成功后核对出队计数 |
| 再查实时和账本，重启服务并查询历史 | 补传不覆盖当前值，服务重启后等新观察 | 原三条记录不重放，重新激活应得到新序号 B | 真库读回按毫秒键比对，补验导出、聚合及重启后的可读性 |

更新：[隔离真库与浏览器对账](../verification/iotdb-loopback.md)已分别加入并发确认、真实库停写恢复、进程退出、同毫秒覆盖和批量重放。各用例不能合并宣称为一次生产端到端长稳。

基线集成测试采用本机仿真、顺序双确认和合成 Sink。真实 IoTDB 专项已独立验证，还需在同一组输入上联测 HTTP 并发确认、真库补传、页面像素、持久库重启和长稳。下表列出必须保留的差异。

### M5　跨层契约与历史可靠性

1. **M5-01　建立八处观测点。** 在测试侧为输入分配用例编号，采集 `collector.Latest`、管理/运行 HTTP、WS snapshot/delta、EventHub 与 Outbox、历史查询、报警观察输入、SQLite 事件表、管理 API 与页面八组记录。比对 `pointId`、值、质量、源时间、接收时间、最后正常时间及产生原因。每处注明保留、转换、按权限隐藏或不适用。按订阅顺序重放初始快照与增量，检查传输层时间校验和断线后新快照重建。
2. **M5-02　验证失败边界。** 复用 `TestBatchRollbackDoesNotAdvanceState`、`TestBatchCapacityAndState`，再从 [sampler.go](../../internal/historian/sampler.go)、[outbox.go](../../internal/historian/outbox.go)、[worker.go](../../internal/historian/worker.go) 和 [iotdb.go](../../internal/historian/iotdb.go) 走读入队、写远端、确认和重试。覆盖满队列、字节恰好到限、坏 JSON、部分写入、写成功但确认事务失败、进程中断及恢复。失败前后查 `COUNT(*)` 和 `COALESCE(SUM(bytes),0)`，与 `queue_rows/queue_bytes` 对账。瞬时故障保留未确认行，永久坏行隔离后正常行可继续。容量拒绝计数增长，死区基准不提前推进，实时仍可读。
3. **M5-03　联合 M2 验证时序。** 同点同毫秒写入不同值，验证批内最后值、跨批重试、旧记录迟到、缺失源时间、异常未来时间、时钟回拨和归档后的行为。分别统计输入、策略过滤、队列拒绝、死信、同毫秒折叠、存量和已确认量。用同一规则的两个激活周期验证迟到确认、乱序重放和分页。历史值与事件通过测点和时间窗口核对，不向历史样本伪造激活序号。
4. **M5-04　固化契约和可观测性。** 将矩阵写入 `docs/data/sample-quality-and-time-semantics.md`，与 [OpenAPI](../../api/openapi.yaml)、[实时校验](../../web/src/shared/realtime/realtimeQuality.ts) 和表结构交叉检查。采集阶段分别记录源到接收、队列等待、采样判定、历史写入、确认耗时，以及报警入队到落库、WS 接收到像素耗时。先复用诊断项，补缺失的统计，避免记录原始凭据或按每个点创建永久指标。

| 契约 | 需要锁定的行为 |
| --- | --- |
| 值与质量 | `good` 的 0 和 false 均为有效值。`uncertain` 可携带有效标量，但不作为正常阈值证据。`bad/stale/unknown` 清空当前值。异常或缺失接收时间不能冒充正常，断流后不得继续显示最后一次正常值为当前值。 |
| 时间 | HTTP/WS 校验 RFC3339Nano 和时区，保留原始亚秒文本。报警观察使用服务端 `ReceivedTime`，事件存储为纳秒。历史 `ReceivedMS` 与 `TimeMS` 单独比对，源时间可用且质量允许保值时按源毫秒建索引，否则回退接收毫秒。不能将缺少的 `lastGoodTime` 当成历史列。 |
| 顺序与身份 | 采集 `Revision` 为进程内状态，`generation/sequence` 用于内部投递。WS 序号和水位线按连接校验。账本事件用 `ruleId + sequence`，一次激活用 `ruleId + activationSequence`，引用处序号为十进制字符串。三类序号不可互换。旧代次拒绝与同代次乱序分测。同代次晚到样本可按策略归档，不能覆盖更新且尚未过期的缓存，缓存过期后按 `applyLatestLocked` 的重建逻辑验收。 |
| 背压与丢弃 | [EventHub](../../internal/historian/events.go) 与报警 Dispatcher 均有容量上限。分别验证满载、停机丢弃和恢复后的计数及报警延时中断。持久化前存在丢失窗口，远端成功与本地确认之间允许重试。只承诺被测条件下的结果。 |
| 查询与权限 | [管理历史](../../internal/historian/http.go) 用 `POST /api/v1/values/history`，测 1/20/21 个点、1/10,000/10,001 条、时间区间、游标与请求不匹配、聚合和导出。SQLite 值用占位符。IoTDB 当前由校验后的路径及整数构造查询，逐项核对标识符白名单、时间范围和数量上限，外部字符串不能进入查询结构。 |

[运行历史](../../internal/transport/runtime_history.go)、多点历史和[运行报警](../../internal/transport/runtime_alarm.go) 分别验证未登录、管理会话、当前页分享、其他画面分享、过期/撤销、动作专用引用、发布版本切换和读库中途重发版。按当前已发布对象绑定限制数据，分享凭据不能调用管理端查询、导出或确认。分页同时插入新数据时，固定查询上界检查旧页无重漏。若以后增加站点或角色，再单独设计服务端作用域、迁移和审计。现有单管理员与限域分享不等同多站点 RBAC。

### M2　报警生命周期与工作台

| 工作包 | 操作与验收 |
| --- | --- |
| M2-01 规则闭环 | 在 [evaluate.go](../../internal/alarm/evaluate.go)、[store.go](../../internal/alarm/store.go) 与 [alarm_runtime.go](../../internal/transport/alarm_runtime.go) 补高、低、布尔、死区、持续时间和最大间隔用例。例如高限 10、死区 1、持续 2 秒、最大间隔 1 秒，在第 0/1/2 秒输入 10/11/12，只在第 2 秒激活。随后 9 不恢复，8.9 的新正常样本才恢复。另测超间隔和非正常质量中断待触发窗口。 |
| M2-02 并发确认 | 保留已有 Store 并发测试，增加两个独立管理会话同时确认 A、超时重试、恢复后再确认 A、B 激活后补确认 A。查 `alarm_events` 只出现一条对 A 的确认，首次身份与时间保持，B 不受影响。确认接口缺会话 401、缺 CSRF 403，错误序号不产生事件。写事务出错后状态和序号一起回滚。 |
| M2-03 异常与重放 | 联跑 M5-03。重复、倒序、缺测、停采、归档、断流、进程重启、报警风暴均不得虚假恢复。待触发状态在失去连续性时重算。活动规则停用按当前接口返回 409，非活动规则使用 `expectedVersion`，旧版本不得覆盖新配置。链路和过期类规则按各自信号测试，不套用数值阈值逻辑。 |
| M2-04 工作台 | 复用 `web/src/features/alarms/pages/ActiveAlarmsOverview.vue` 与 `AlarmView.vue`。按实际缺口补活动/未确认/等级、筛选与分页、同一次激活的时间线、测点质量及趋势入口。用两个浏览器上下文验证事件时间来自服务端、刷新与重启可追溯，覆盖空态、加载、过期、拒绝及失败。只读导出如需新增，先对齐查询范围、数量限制和审计。 |

**联合出口。** 每一条输入均能解释其最终去向，零误恢复、零错误确认、零跨画面读取。模拟历史停写时，实时路径与报警不能等待远端恢复。若出现错误先保留合成故障序列，回退相应投影、调度或查询改动。回退前保全 Outbox、死信和报警账本，不通过清空队列恢复绿色检查。

<a id="m3"></a>
## M3　编辑器、模板与点表工作流

**M3-01　复用现有样例生成复杂工程。** 在 [V1 共享样例](../../schemas/testdata/scene-document-v1-samples.json) 上增加可生成的 100 / 1,000 / 5,000 图元场景。涵盖多画面、多层、分组、中文字体、图片、管线、仪表、动态属性、导入兼容字段和重复实例。另建缺资源、归档点、悬空引用、非法版本的拒绝样例。记录版本、种子、图元和绑定数量、资源摘要、UTF-8 字节、预期结果和 SHA-256。测首开、多选 100/1,000、对齐、拖动、撤销和保存的耗时及内存。

将点表预检与设备视图连成一条业务用例。标准 CSV/XLSX 及兼容 XLSX 各测 199/200/201 和 10,000 行，核对批间重复、归档编码、地址归属、原始行序、提交前并发变化及原子提交。再准备 251 个设备标签，每页 50 条，遍历 6 页。按点数全局排序，核对并列标签顺序、跨页选择、筛选后越界回读和旧请求晚到。从末页设备定位测点、绑定图元、保存并发布，比对导入计数、设备总数、真实 `pointId` 与读数。分别计时解析、预检、提交和页面可用。

**M3-02　明确复用语义。** 当前 V1 模板最多 50 个静态矢量，仅含 `rect/ellipse/text/polyline`，不携带动态绑定和动作。保持插入为独立副本，插入时重新分配对象 ID。模板改名、归档、重新保存不应暗改旧实例。验证 50/51 边界、同一模板两次插入、跨画面粘贴、局部覆盖、资源引用和已连接管线的拒绝提示。

参数化模板作为独立增量。先设计插入时填值的数值、字符串、布尔和颜色参数，映射到已有白名单属性或测点绑定，生成普通 V1 对象。先验证参数类型、点位权限、目标属性和引用完整性，再一次性提交。若必须持久化模板与实例关系，另开版本设计及迁移，不改变旧实例的副本语义。导入只接受支持的资源与声明，覆盖脚本、可执行事件属性、不允许的 URL、超限及无效 JSON 的拒绝或安全降级。旧导入元数据不得获得运行权限。

**M3-03　减少重复序列化并验证草稿恢复。** 以 `editorHistory.ts`、`editorStructuralCommand.ts`、`editorDraftClone.ts` 和 `web/scripts/bench-editor-property-snapshot.mjs` 为起点。统计单属性修改时全量克隆、序列化次数、命令字节、绘制节点数和保存请求。先检查已有紧凑命令，按实测热点补结构共享或脏对象更新。强制对照全量快照，逐字段比较撤销前后、重做后、保存重载及版本导出再导入结果。两个标签页同时改同一草稿时，旧 `expectedVersion` 不得静默覆盖。模拟保存中断、重试、切图，明确哪些未保存改动可恢复。

**M3-04　高频操作验收。** 从模板插入两个实例，仅给一个绑定测点。执行框选、拖动、吸附、分布、锁定与隐藏、层级调整、分组解组、跨图粘贴、撤销重做、保存、重载、发布和只读打开。每个复合命令一次撤销，输入框的删除键不误删图元，实时推送不写入撤销栈。校验选区、锚点、管线端点、层序、绑定和资源全部一致。测试入口为 `editor-reusable-templates`、`editor-group-transactions`、`editor-shortcuts` 和 `editor-command-transaction-budget` 等 Playwright 规格。

**出口与回退。** 旧工程读写无字段损失，失败操作不产生半份模板、孤立资源或新发布指针。性能未达标时撤销增量实现，回到已验证的完整保存路径。遇到版本不可逆变更，保留旧格式与只读导出，转 M6 的迁移演练。

<a id="m4"></a>
## M4　真实画布与容量边界

### 先区分可发布场景和实验场景

**下面是原有边界及对照数据。** 当前大图试验、字节和点位合同见[五万与十万图元验证](../verification/large-scene-capacity.md)。

历史版本中，[limits.go](../../internal/scada/limits.go) 限制每个发布版本最多 **10,000 个图元、1,000 个不同数据绑定点**，草稿结构最多 100,000 个图元。动作专用引用不能由此获得实时数据。运行端 [Runtime.vue](../../web/src/features/runtime/Runtime.vue) 也有数量校验。另有字节限制，[场景校验](../../internal/scada/scada.go) 和 [草稿处理器](../../internal/scada/http.go) 使用 16 MiB，[路由入口](../../internal/transport/app.go) 却先应用 [8 MiB 通用请求限制](../../internal/transport/body_limit.go)。因此须计算完整 JSON 请求字节，不能只按图元数预测能否保存。

| 场景 | 规模与用途 | 通过条件 |
| --- | --- | --- |
| 现有 MS-001 | 1,000 / 3,000 / 5,000 图元 × 200 / 500 点 × 500 / 1,000 ms，共 12 档 | 复用现成仿真、HTTP、WS 与真实像素链路。先测两端，再跑全矩阵 |
| S 与发布临界档 | S 按附件取 1,000 静态 + 100 动态 + 50 复杂。另造 8,800 静态 + 1,000 动态 + 200 复杂，总计 10,000，绑定点不超过 1,000 | 合法且未超字节的场景完成保存、发布、打开、更新和交互。测 9,999/10,000/10,001 个对象及 999/1,000/1,001 个不同点，多对象引用同一点应去重 |
| 附件原始 M/L/XL | 分别为 10,000+1,000+200、50,000+5,000+500、100,000+10,000+1,000，按三类独立对象合计 11,200 / 55,500 / 111,000 | M 和 L 已超发布上限，XL 还超过草稿结构上限。按失败层级记录预期拒绝，旧版本、旧令牌权限和旧草稿不被失败操作改变 |
| 50,000 / 100,000 总量探索 | 额外生成总数受控、动态和复杂图元计入总数的场景。隔离浏览器夹具加载模型，模拟增量输入，单列草稿 API 测试 | 记录耗时、资源峰值、拒绝、超时、崩溃和最大可用规模。任何绕开服务端的实验不计作发布验收 |

按 `8 MiB ± 1 字节` 测完整 HTTP 请求，按 `16 MiB ± 1 字节` 测服务层原始场景，分别记录实际拒绝点、错误码和写入前后版本。不要在同一边界测试同时制造数量、体积、缺资源三类错误。若要求在线发布更大画面，另立设计评估分区加载、授权点集配额、增量订阅、内存上限和旧客户端兼容，先闭环再调整限制。

### 四个可独立验收的工作包

- **M4-01 生成器。** 复用 M3 夹具，固定图元坐标、遮挡、资源、字体、点位关系和变更序列。按 1 点、50 点和整批变更回放。为视口裁剪增加静态远端、有限位移、无包络布局及大量布局绑定四组。记录总节点、窗口保留节点、缓存尺寸和实际光栅分辨率。
- **M4-02 浏览器测量。** 从 [runtime-engineering-baseline.spec.ts](../../web/e2e/specs/runtime-engineering-baseline.spec.ts) 扩展可交互时间、首个可见图元、首轮绘制、拖动/缩放/平移、长任务、错误数和内存。浏览器端区分采集接收至 WS 抵达、WS 至可见像素、总样本年龄。用性能轨迹再拆模型、布局、绘制和资源加载。Node 桩引擎仅用于定位开销。
- **M4-03 单热点优化。** 现有逻辑已复用快照比较、接收时间校验并保留动态布局槽位。复跑组合场景，按轨迹选择一个热点。先查重复扫描、补丁队列回退原因、包围盒失效和实际重绘面积，再决定是否引入静态分层或离屏缓存。每个变更同时跑增量与强制全量对照。窗口不动时图元进出、显隐、锚点、层序、点击命中和坏质量回退均一致。跨版本、资源域变化或补丁不连续时全量重建。合批只适用于最终显示态。
- **M4-04 长稳与回收。** 交替打开两张画面 50 次，每轮包含缩放、滚动、后台隐藏、恢复和重入。每 5 轮记录 DOM、Canvas、JS heap、监听器、待处理帧、图片和字体缓存。另跑 1/8/24 小时稳定性测试。卸载后旧画面不再收帧，释放监听和观察器。出现持续增长就用堆快照定位保留链。自动 GC 和主动 GC 的诊断结果分开归档。

**建议的性能判定。** M0 用同机、同浏览器、相同 GPU 设置、1440×900、设备像素比 1、100% 缩放、同字体及相同夹具哈希建立噪声范围。功能补测设备像素比 2 和高缩放。A/B 交替至少 5 对，每个交互场景累计至少 100 次有效观测，报告中位、P95、最大值与峰值内存。初选目标为主指标 P95 改善至少 10%，相邻关键指标回退不超过 5%，改善需超过基线波动。结果交叉或噪声过大时增加轮次。50 次切屏后比较前后稳定窗口的堆中位值，增长超过 10% 或残留对象数持续增长均需排查。这些数字用于筛选方案，M0 校准后再固化。漏绘、错点、错误操作、未捕获异常和意外资源请求失败的容忍度为零。

<a id="measurements"></a>
### 本轮浏览器测量

在 Windows amd64、Ryzen 7 5800H、约 64 GiB 内存、Chromium 160.0.8195.19 无头模式、1440×900、设备像素比 1 下运行。两档均通过，时钟无效计数均为 0。每档 1 轮，预热 3 次后取 10 次有效颜色变化。按脚本算法，此处 P95 等于本轮最大观测值。详见 [原始 JSONL](../performance/results/2026-12-15-718c29f-chromium.jsonl)。

| 图元 / 点 / 周期 | 打开至画布可见且连接 live | 采集接收至浏览器 P95 | 浏览器收到至像素 P95 | 样本总年龄 P50 / P95 | 长任务数 |
| --- | --- | --- | --- | --- | --- |
| 1,000 / 200 / 1,000 ms | 493 ms | 43.1 ms | 58.1 ms | 98.8 / 100.9 ms | 0 |
| 5,000 / 500 / 500 ms | 930 ms | 25.7 ms | 56.6 ms | 78.4 / 80.4 ms | 0 |

样本总年龄按逐次总耗时独立计算分位数。探针读取一个已知矩形的实际颜色，不能推断其余图元都已绘完。两档采样周期不同，各只有一轮，尚不能判断引擎优劣或承诺现场延迟。

**两项局部对照。** 同版本内，5,000 个对象、3,000 个点、每次变更一个点，模型更新两种实现各测 480 次。预先生成差异集合与直接比较样本的中位耗时分别为 2.06 和 1.32 ms，P95 分别为 2.95 和 1.98 ms。10,000 行点表的冲突查询各跑 5 轮，每轮 1 次，逐行和批量的中位耗时分别为 280.05 和 67.65 ms。前者不含浏览器绘制，后者不含解析和提交。两者均不能外推为端到端收益。

<a id="leafer"></a>
## Leafer UI　保留、升级或替换的决策

以下是初始版本的选型记录。当前以[锁文件及构建闸门](../verification/leafer-build.md)为准，[原始 A/B](../performance/leafer-paired.md)与[实际发布矩阵](../verification/runtime-published-capacity.md)分别记录。

当时的 Leaf 指 [web/package.json](../../web/package.json) 与锁文件中的 `leafer-ui@2.3.4`。运行端在 `SceneCanvas.vue` 动态导入，复用 [sceneCanvas.ts](../../web/src/shared/scene/renderer/sceneCanvas.ts) 的节点、绘制和事件适配。编辑端 [SceneEditor.vue](../../web/src/features/screens/editor/components/SceneEditor.vue) 直接依赖形状、分组、指针、拖动和控制柄。原 3,000 点演练失败已定位至测量条件并修正，不能据此归因于引擎。先检查固定画板、视口过滤和绘制前的数据处理，再用独立绘制对照区分应用层与渲染器成本。

| 选择 | 启动条件与实施边界 | 决策标准与退路 |
| --- | --- | --- |
| A　保留 2.3.4 | 默认路径。以本轮实测为起点，在真实图纸结构的合成场景里剥离数据整理、建模、Vue 调度、画布绘制和资源解码耗时。 | 若时间主要花在视口筛选、数据合并、绑定计算或应用层缓存，优先在对应模块修复。保持现有依赖和场景格式。 |
| B　试升 2.3.5 | 上游已有 [v2.3.5 发布](https://github.com/leaferjs/leafer-ui/releases/tag/v2.3.5)，[版本差异](https://github.com/leaferjs/leafer-ui/compare/v2.3.4...v2.3.5) 包含矩形描边修复。只在隔离副本精确锁定候选，复查 `@leafer/*`、`@leafer-ui/*`、`@leafer-in/*` 解析树、完整性、重复版本、许可及构建体积。 | A/B 使用相同应用代码。验证圆角矩形、不同线帽、线宽、变换矩阵、文本换行、图片、点击区域、拖动和销毁。存在可复现修复或有效收益、全套回归通过且无显著退化时再采用。失败则一起恢复清单与锁文件，重新构建嵌入式服务。 |
| C　运行端替换原型 | 仅当 A/B 优化后仍有稳定复现的引擎级缺陷，或产品目标无法达到且性能轨迹明确指向绘制/命中/资源管理时启动。先用原生 Canvas 2D 实现小范围对照，若需第三方候选，再以同一套场景评估 Meta2d.js 等库。 | 优先对比单一运行页。实验目标建议为瓶颈场景绘制 P95 改善至少 20% 或消除阻断性缺陷，同时样本总年龄、启动、内存和交互无显著退化。必须计入迁移成本、离线包大小和维护成本。证据不充分就保留 A 或 B。 |

**升级实验步骤。** 在独立候选副本的 `web/` 下先用 `npm view leafer-ui@2.3.5 version license dist.integrity --json` 复核来源，再用 `npm install --save-exact leafer-ui@2.3.5` 更新清单和锁。检查 `git diff -- package.json package-lock.json` 与 `npm ls leafer-ui @leafer-ui/core @leafer/core`，重做 `npm ci`、前端全检、Go 内嵌构建、双浏览器回归、M4 同机对照和离线启动。记录 JS 压缩前后体积及许可证/SBOM 差异。2.3.5 仅为候选，本文未修改依赖。

**替换实验拆分。**

1. 先用现有引擎实现最小接口，封装挂载、尺寸与视口矩阵、全量绘制、增量提交、资源更新、命中测试、事件和释放。保持 `SceneDocument V1 → SceneModel → RuntimeObjectPatch` 的边界。引擎不能保存令牌、查询历史、执行脚本或改写草稿。
2. 在独立构建中切换只读运行渲染器，默认仍为 Leafer。使用相同录制输入逐帧比较层序、文本、颜色、裁剪、旋转中心、流动管线、风机、图像、导航和弹窗。比较固定像素区域与交互目标，字体抗锯齿差异先人工校准，不能用整图宽松阈值掩盖漏绘。
3. 验证同一离线包资源、触控与高 DPI、后台恢复、路由切换、权限撤销及异常释放。候选通过后先在隔离验收环境试用，失败切回原构建，清空渲染缓存并重建视图。不得在运行中保留两个引擎的活动监听器。
4. 只有运行端通过且编辑器另有实际瓶颈，才单开编辑端迁移评估。额外核对框选、对齐吸附、拖柄、组合、剪贴板、快捷键、撤销与版本往返。若更换要求改变持久格式、放松权限或丢失既有图元能力，就停止切换并重新评估。

<a id="checks"></a>
## 验证命令与执行环境

以下命令用 PowerShell 7.4 或更高版本，从仓库根目录开始。每组用独立终端，复用构建产物时核对 SHA。建议在与目标 SHA 一致的干净副本执行，`npm ci` 会重建本地依赖。外部接入、故障注入和恢复均限于专用仿真环境。检查非零退出码、实际选中数、`SKIP` 和失败列表，避免空匹配显示通过。

### 1. 全量质量检查与生产构建

依据 [Backend quality](../../.github/workflows/backend-quality.yml)、[Frontend quality](../../.github/workflows/frontend-quality.yml) 和 [Playwright 配置](../../web/e2e/playwright.config.ts)。当前 CI 仅对 historian 做 race，浏览器采用显式 spec 清单。下方加入格式、vet、更广的 race 与完整本地回归，已执行的范围见[验证结果](#verified)。Windows 跑 race 需可用的 CGO 编译工具链，环境不足时在独立 Linux runner 验证。

```powershell
$ErrorActionPreference = 'Stop'
$PSNativeCommandUseErrorActionPreference = $true
python scripts/check_source_tree.py
npm --prefix web ci
npm --prefix web test
npm --prefix web run boundaries
npm --prefix web run build:prod
gofmt -l cmd drivers internal migrations tools web/embed.go
# 在 LF 检出中比对基线，优先处理本次改动引入的格式差异。
go vet ./...
go test -count=1 -p 3 ./...
go test -race -count=1 ./internal/historian
go test -race -count=1 ./internal/collector ./drivers/... ./internal/alarm ./internal/transport
New-Item -ItemType Directory -Force -Path verification | Out-Null
go build -trimpath -o verification/mini-scada.exe ./cmd/server
go build -trimpath -o verification/scadactl.exe ./cmd/scadactl
```

Go 编译时嵌入 `web/dist`，务必先完成生产构建。用 LF 检出比较格式差异，剔除仅由 Windows 换行转换引起的噪声。`check_source_tree.py` 校验索引路径和样例摘要，另用 `git status --short -uall` 检查未跟踪文件。已有格式问题单列，新增格式差异在交付前处理。

### 2. 核心行为与性能复验

快速检查旧代次、报警幂等、补传、运行权限、编辑和发布容量。

```powershell
go test -count=1 -v -p 3 ./internal/collector ./internal/alarm ./internal/historian ./internal/transport ./internal/scada -run '^(TestOldGenerationCannotResurrectState|TestModbusBlockFailureFallsBackPerPoint|TestConcurrentAlarmAcknowledgementsCreateOneLedgerEvent|TestAlarmLedgerRestartKeepsObservationAndAcknowledgementSeparate|TestQueueRetainsWholeBatchOnPartialWrite|TestOutboxDeadLetterIsolatesBadRows|TestRuntimeQualityRulesEndToEnd|TestRuntimeHistoryIsScopedToPublishedObject|TestRuntimeObjectAlarmsScopedToPublishedObjectAndCurrentActivation|TestSceneDocumentV1Contract|TestPublishCapacityObjectLimit|TestPublishCapacityBindingLimit)$'
npm --prefix web test -- tests/sceneDocumentContract.test.mjs tests/reusableTemplates.test.mjs tests/sceneEditorHistory.test.mjs tests/runtimeSampleSafety.test.mjs tests/sceneModelDelta.test.mjs tests/runtimePatchQueue.test.mjs tests/sceneCanvasPatch.test.mjs tests/contentBounds.test.mjs tests/devicesView.test.mjs
```

追加跨层和边界用例。检查输出中每个测试名称都实际出现。分组顺序与类型映射必须分别有独立断言。

```powershell
go test -count=5 -v ./internal/transport -run '^TestSampleContractAcrossRuntimeAlarmsAndOutbox$'
go test -race -count=20 -v ./internal/collector -run 'Test(SortedModbusRegisterGroups|ExpectedModbusPointType|ModbusBlockFailureFallsBackPerPoint|OldGenerationCannotResurrectState)$'
go test -count=5 -v ./internal/transport -run 'Test(StreamIDsSortedAndStable|SamplesWatermark|StreamAuthenticationAndDelta|DeviceLabelsGlobalSortAndDeepPages|PointImportConflictBatchesKeepPreviewSemantics|PointCSVPreviewAndAtomicCommit|HTTemplatePreviewAdaptsChannelAndModelPoints)$'
go test -run '^$' -bench 'Benchmark(PointImportConflictLookup|StreamSamplesFallback1000)$' -benchmem -count=5 ./internal/transport
npm --prefix web test -- tests/runtimeLayoutCulling.test.mjs tests/contentBounds.test.mjs tests/runtimeSampleSafety.test.mjs tests/runtimeModelSharing.test.mjs tests/sceneModelDelta.test.mjs tests/devicesView.test.mjs
```

模型基准仅计样本差异识别与模型增量。点表基准只计候选冲突查询。按相同运行条件与计时边界比较，另补 Modbus 类型映射的 `-benchmem` 专项。

```powershell
& 'web/node_modules/.bin/esbuild.cmd' 'web/scripts/bench-runtime-sample-projection.ts' --bundle --platform=node --format=cjs --outfile=verification/projection.cjs
node verification/projection.cjs
go test -run '^$' -bench '^BenchmarkPointImportConflictLookup$' -benchtime=1x -count=5 -benchmem ./internal/transport
```

### 3. 浏览器功能回归

首次使用前在 `web/` 下准备 Chromium（`npx playwright install chromium`）和已安装的 Microsoft Edge。Linux CI 对应的安装通道为 `chromium`、`msedge`。每个项目单独启动，临时数据目录由 [global-setup](../../web/e2e/global-setup.ts) 创建。预置二进制时不会自动重建，需使用本轮刚构建的文件。

```powershell
$env:SCADA_VERIFICATION_BINARY = (Resolve-Path 'verification/mini-scada.exe').Path
$env:PLAYWRIGHT_INCLUDE_EDGE = '1'
$specs = @('catalog-fan-rotor','catalog-fan-spin','runtime-canvas-p1','runtime-multi-text','runtime-clean','alarm-lifecycle','alarm-admin','alarm-active-overview','offline-font-and-canvas-properties') | ForEach-Object { "e2e/specs/$_.spec.ts" }
npm --prefix web run e2e -- --project=chromium @specs e2e/specs/workbench-points-workspace.spec.ts
npm --prefix web run e2e -- --project=edge @specs e2e/specs/workbench-points-workspace.spec.ts
# 以下为扩大回归的命令，先用 --list 核对当前选中项。
npm --prefix web run e2e -- --project=chromium
npm --prefix web run e2e -- --project=edge
```

默认运行跳过的性能、外部语料和真库用例需单列。视口裁剪另补可重复像素场景，固定滚动位置、画布尺寸和缩放，跟踪目标区域从背景到图形再回到背景。设备分页必查 251 个标签的跨页结果。M2 至少检查 `alarm-admin`、`alarm-active-overview`、`alarm-lifecycle`，M3/M4 同时检查 `editor-canvas-p1`、`runtime-canvas-p1`、`offline-font-and-canvas-properties`。全量跑之前可加 `--list` 核对选中项。

### 4. 按需开启负载和真库测试

```powershell
python scripts/load_smoke.py
$env:MINISCADA_LOAD_SMOKE = '1'
go test -count=1 -v ./internal/transport -run '^TestHistoryLoadSmoke$'
$env:MINISCADA_RUNTIME_STREAM_SMOKE = '1'
$env:MINISCADA_RUNTIME_STREAM_DURATION = '30s'
go test -count=1 -timeout 5m -v ./internal/transport -run '^TestRuntime3000StreamSmoke$'
```

3,000 点运行流用 10 个客户端各 300 点，量到 WS 为止。可将时长改为 `1h`、`8h`、`24h`，相应扩大 Go 测试超时并预留初始化时间。该测试不代替 M1 混合协议长稳。真实历史验证请先阅读 [IoTDB 本机容器说明](../iotdb-local-container.md)，确认测试所需身份与回环端口。现有集成测试采用内置测试账号约定，不可指向生产库。下面端口仅为隔离实例示例。

使用一次性新卷。保留期用例会改变测试库的 TTL，恢复用例会停启指定容器。以下命令分两段运行。先在本机 Docker 创建独立项目，确认镜像、端口与服务就绪后，在原终端执行测试。请勿复用业务实例。

```powershell
$ErrorActionPreference = 'Stop'
$PSNativeCommandUseErrorActionPreference = $true
$project = 'ms015-' + [guid]::NewGuid().ToString('N')
$compose = @('compose','-p',$project,'-f','deploy/compose/iotdb.compose.yaml')
$env:MINISCADA_IOTDB_PORT = '28967'
docker @compose up -d --no-build --pull never iotdb
$db = (docker @compose ps -q iotdb).Trim()
if ($db -notmatch '^[a-f0-9]{64}$') { throw '未找到本次隔离容器' }
docker @compose logs --tail 30 iotdb
```

```powershell
if ((docker @compose ps -q iotdb).Trim() -ne $db) { throw '隔离项目中的容器已变更' }
if ((docker port $db 6667/tcp) -ne "127.0.0.1:$env:MINISCADA_IOTDB_PORT") { throw '隔离端口不匹配' }
$env:MINISCADA_TEST_IOTDB_PORT = $env:MINISCADA_IOTDB_PORT
$env:MINISCADA_TEST_IOTDB_CONTAINER = $db
go test -count=1 -timeout 4m -p 1 -v ./internal/historian -run '^Test(IoTDBUnknownResultRetryIsIdempotent|OutboxReplaysAfterIoTDBRecovery|IoTDBSchemaConfirmationsAreReusedOnRealLoopback|IoTDBAlignedBatchCandidateAndProperRetryOnLoopback|IoTDBIntegration|IoTDBAllTypesAndBoundaries|IoTDBTTLStatus)$'
go test -count=1 -timeout 4m -p 1 -v ./internal/transport -run '^Test(HistoryEndToEndIoTDB|OPCUAIoTDBPublishedHistory)$'
go test -count=1 -timeout 5m -p 1 -v ./internal/historian -run '^TestIoTDBContainerStopRestoreDuringWrites$'
```

逐组确认 7、2、1 个用例通过，跳过项不能计入通过。最后一组可改为 `-count=3 -timeout 9m` 做连续重启验证。归档日志并核对项目和容器归属后，在同一终端用 `docker @compose down` 停止并移除本次容器与网络，数据卷按测试留存要求另行处理，最后关闭该测试终端。

还需联测持续采集、报警和补传。用固定点序列启动采集，暂停隔离历史服务，观察队列上升与实时、报警继续工作。恢复同一历史卷后等待积压消退，核对样本值、质量、毫秒索引、导出、聚合和报警事件。

### 5. 复现两档浏览器测量

```powershell
$env:SCADA_VERIFICATION_BINARY = (Resolve-Path 'verification/mini-scada.exe').Path
$env:SCADA_BASELINE_REVISION = (git rev-parse HEAD).Trim()
$env:SCADA_RUN_RUNTIME_BASELINE = '1'
$env:SCADA_BASELINE_SCENARIOS = '1000x200x1000,5000x500x500'
$env:SCADA_BASELINE_EVIDENCE = Join-Path (Resolve-Path verification).Path ("ms001-" + [guid]::NewGuid() + ".jsonl")
npm --prefix web run e2e -- --project=chromium e2e/specs/runtime-engineering-baseline.spec.ts
$records = Get-Content -LiteralPath $env:SCADA_BASELINE_EVIDENCE | ForEach-Object { $_ | ConvertFrom-Json }
$records | Select-Object tag,revision,browser,startupMs,sampleAgeMs,receiveToPixelMs,invalidClockSamples
```

核对输出有两个预期标签、对应 SHA、有效时钟及测试通过记录。清空 `SCADA_BASELINE_SCENARIOS` 可运行全部 12 档，每轮更换输出路径，脚本会追加内容。M4 的 10k/50k/100k 扩展场景和 24 小时画布长稳入口待开发，不传给现有 MS-001 选择器。

<a id="rehearsal"></a>
### 6. 复现十页 3,000 点浏览器演练

在独立终端执行，避免和其他 Playwright 实例共用临时服务。按以下命令连续运行三轮，每次使用新文件，再把时长设为 `120` 复跑一轮。脚本支持 12–120 秒，仅在所有恢复步骤成功后写结果。若启动前失败，先核对出错页的 `raster`、`dpr` 和 `marker`。详见 [M0-04](#probe)。

```powershell
$env:SCADA_VERIFICATION_BINARY = (Resolve-Path 'verification/mini-scada.exe').Path
$env:SCADA_BROWSER_REHEARSAL = '1'
$env:SCADA_BROWSER_REHEARSAL_SECONDS = '30'
$env:SCADA_BROWSER_REHEARSAL_OUTPUT = Join-Path (Resolve-Path verification).Path ("ms015-" + [guid]::NewGuid() + ".json")
npm --prefix web run e2e -- --project=chromium e2e/specs/runtime-3000-browser-rehearsal.spec.ts
if ($LASTEXITCODE -ne 0) { throw '演练未通过，检查每页覆盖及恢复阶段的日志' }
$run = Get-Content -Raw -LiteralPath $env:SCADA_BROWSER_REHEARSAL_OUTPUT | ConvertFrom-Json
if ($run.pointCoverage -ne 3000 -or $run.overflow -ne 0 -or $run.invalidClock -ne 0 -or $run.unexpected -ne 0) { throw '覆盖或计数异常' }
if ($run.perClientMetrics.Count -ne 10) { throw '页面数量异常' }
foreach ($client in $run.perClientMetrics) {
  if (($client.raster -join 'x') -ne '420x330' -or $client.dpr -ne 1 -or $client.pointsPainted -ne 300) { throw '页面光栅或覆盖异常' }
}
$run.perClientMetrics | Select-Object raster,dpr,pointsPainted,painted,p95UpperMs,overflow,pending
```

<a id="m6"></a>
## M6　质量审查、发布验收与回退

### 分层检查表

下表是最初目标安排。基线时仅有前后端质量检查和条件触发的 Linux 离线冒烟三个工作流。新增的扫描、夜间性能、扩展 race 和长稳任务需另行落地，在此之前保留人工执行记录。

| 层级 | 执行时机 | 证据与阻断条件 |
| --- | --- | --- |
| L0–L1 源码与单元 | 日常开发、主线、候选版本 | 源码树、格式、vet、Go、Vitest、依赖边界、生产构建、内嵌服务编译。新失败或新增绕过断言阻断 |
| L2 组件与集成 | 相关模块变更、每次集成、夜间、候选版本 | 模拟驱动、SQLite 事务、race、WS 断流与补传、真库专项。数据错序、旧代次污染、错误确认或越权阻断 |
| L3 浏览器 | 日常按现有双浏览器清单，候选版本扩大覆盖 | Chromium 与 Edge 分开执行。留像素探针、交互结果、失败 trace 和实际选中数量，缺必测项不得标绿 |
| L4 负载和性能 | 日常小档，夜间中档，候选版本专用机 | M1 混合连接、M3 编辑事务、M4 真实像素与超限拒绝。发布范围内达标，探索范围如实报告容量边界 |
| L5 依赖与交付 | 每次变更核对依赖变化，候选版本完整检查 | 对锁文件和模块执行依赖风险扫描，登记工具、漏洞库时间、影响路径与处置。生成许可清单和 SBOM，验证离线包、文件摘要和架构 |
| L6 恢复与长稳 | 夜间 1/8 小时，候选版本 24 小时 | 故障、恢复、热切换、重启、升级及回退演练，记录资源趋势与积压消退时间。重复崩溃、持续增长、数据无法恢复阻断 |
| L7 现场 | 现场授权窗口 | 在目标硬件、浏览器、工控网络及真实只读数据源上比对点位、单位、时间、报警和断链恢复。记录现场负责人、日期、偏差、风险接受人和签字。未做时只出实验室结论 |

### V1　变更审查记录

按问题与影响 → 最小复现 → 根因与不变条件 → 方案和回退 → 回归测试 → 质量检查 → 审查 → 交付后复验记录。功能修复附修复前失败、修复后通过的证据。性能变更附同口径 A/B。单列数据库、API、场景格式、依赖、许可、只读权限和审计影响。审查者检查新增跳过、异常吞掉、放宽阈值、真实凭据及现场材料。发现可能丢数据、误报警、越权或执行非声明式脚本时阻断该变更。

### V2　每阶段收尾核对文档

已核对以下差异。后续继续按相同方式核对命令、环境变量、API、默认容量、退避时间和权限。

- [判定核心](../alarm-evaluation.md) 与 [持久化](../alarm-storage.md) 已区分核心边界和现行接入，补充应用接线与丢弃窗口。参见[样本投影](../data/sample-quality-and-time-semantics.md)与 [#24](https://github.com/Live-yum/mini-scada/pull/24)。
- [报警管理](../alarm-admin-api.md) 已区分管理会话与受限运行页，补充活动列表、规则启停和冲突。另见[双会话与趋势](../verification/alarm-context-sessions.md)。
- [场景契约](../scene-document.md) 已区分 HTTP 整包 8 MiB 和服务层原始场景 16 MiB；[#23](https://github.com/Live-yum/mini-scada/pull/23) 验证两层边界与拒绝后的版本，未放宽限额。
- 设备分页规格 `workbench-points-workspace.spec.ts` 已加入浏览器工作流和 Edge 的 `testMatch`，两端在正式执行前用 `--list --grep '251 个标签'` 检查关键用例，零匹配须失败。离线浏览器路径分别由 `PLAYWRIGHT_CHROMIUM_EXECUTABLE_PATH` 和 `PLAYWRIGHT_EDGE_EXECUTABLE_PATH` 指定；不要混用。选中数不代表通过数，需核对两端实际执行结果。依赖调整后同步更新 [第三方清单](../third-party-licenses.md) 和 [SBOM 说明](../delivery-sbom.md)。

### V3　候选版本验收

1. 冻结候选 SHA、锁文件、构建参数和二进制摘要。逐一核对 Actions URL 对应的提交及作业。必需项仅 `SUCCESS` 计通过，`SKIPPED`、取消、未启动、未匹配和执行中分别记录。工作流外专项要有命令、退出码、通过数和原始证据。
2. 在干净候选副本运行 `python scripts/backup_restore_drill.py`、`python scripts/license_report.py`、`python scripts/sbom_report.py` 和 `python -m unittest discover -s tools/acceptance -p native_offline_smoke_test.py`。后者只测验收工具。按 [native-offline-smoke.yml](../../.github/workflows/native-offline-smoke.yml) 选择候选版本手动触发。核对 Linux amd64、arm64 两份 `evidence.json` 和 `SHA256SUMS`。Windows 交付另按 [本机服务](../native-service.md) 实测启动、停止与重启。
3. 用旧版本生成含草稿、当前发布、受限分享、报警、队列和合成资源的测试库。按 [备份与恢复](../backup.md) 停机，独立保存主密钥、凭据与 IoTDB 一致快照。校验归档后恢复到全新目录，运行候选版升级并重启两次。比对迁移版本、完整性、行数、资源摘要、发布指针、权限、事件序号、队列与历史可读性。重复启动不得重复迁移或写事件。
4. 演练回退。纯前端或无存储变化的服务回归可切回旧完整服务包，重验嵌入资源、实时流和登录。涉及迁移或不兼容格式时先停新版本，保全故障库和升级后的新增数据，再恢复匹配的旧二进制、配置库、资源、原件、密钥及历史快照。先验历史再启应用。记录停机时长、最后可恢复时间和需人工核对的增量。不得用旧二进制直接打开新版库。
5. 完成 L0–L6 后输出候选版结论，单列 L7 未验项。若交付依赖真实设备或某个目标架构，缺该项证据时不能声明该范围已经验收。高严重度问题、关键功能失败、不可解释的历史差异或回退演练失败均阻断发布。

### 归档与下一轮执行清单

以下复选框是 5160c58 阶段的快照。新证据按版本追加，见[226ce4e 的分层复核](../verification/release-226ce4e.md)。

原始日志、数据库、临时服务、Playwright trace 和大体积压力样本存入本地 `verification/` 或受控 CI 工件。仓库只保留脱敏结果、生成脚本和小型合成夹具。后续产物按需建立，避免将空目录视为完成。

| 交付项 | 位置与责任 |
| --- | --- |
| 计划和测试策略 | 本文由集成负责人维护，测试负责人将稳定矩阵沉淀到 `docs/testing/test-strategy.md` |
| 基线和趋势 | `docs/performance/baseline.md` 与 `docs/performance/results/`，每组包含 SHA、浏览器、硬件、夹具摘要、轮次和统计定义 |
| 夹具和 CI | 复用 `schemas/testdata/`、现有 Go 测试与 `web/e2e/`，共享生成器按需放入 `tests/fixtures/`。更新 `.github/workflows/` 并验证实际选中项 |
| 变更与验收 | 各领域工作包关联 `docs/verification/` 下的脱敏记录。发布负责人汇总 `docs/verification/release-<sha>.md`，附 L7 清单、限制与回退责任人 |

- [x] 完成常规构建、核心回归、两项服务端负载短测及两档单页像素测量。
- [x] 完成 [M0-04](#probe) 三轮 30 秒与一轮 120 秒演练。完成 5 个文件的格式修正与全库 Go 格式复核。
- [x] 在真实隔离 IoTDB 上复验停库补传、未知写入结果重试和 OPC UA 发布历史。
- [x] 5 连接 / 500 点轮询配置完成标准时窗对照，健康组未见超过暂定门槛的跨连接阻塞。[分轮指标与边界](../performance/baseline.md)；订阅完整时窗及专机规模仍待验。
- [x] [双会话确认](../verification/alarm-context-sessions.md)、[历史确认失败与同毫秒重放](../data/sample-quality-and-time-semantics.md)、报警趋势入口已补回归。
- [ ] 持续采集、真实远端停写、补传、同毫秒冲突、重启、导出仍需在同一候选按同一序列对账。
- [x] Edge 设备翻页、动态布局像素、8 MiB / 16 MiB 分层边界已进入回归；另补[点表到运行读数](../verification/point-import-matrix.md)和[模板插入参数](../verification/template-insertion-parameters.md)。
- [ ] 联跑 M2/M5，固定 M3 场景和 M4 采样序列。完成 Leafer A/B 后再决定依赖变更。
- [ ] 核对 M6 各项实证，发布和现场结论分别签署。

每次迭代填写一行，未执行的项目写明原因。

| 基线 / 候选 SHA | 工作包 | 复现与根因 | 命令 / 环境 / 夹具 | 检查结果及链接 | 性能变化与未覆盖项 | 回退与复验 | 负责人 / 下一步 |
| --- | --- | --- | --- | --- | --- | --- | --- |
| `718c29f` / `3fa2685` | M0 | 固定像素采样坐标，补齐测试表并等待真库可写 | Windows、仿真点、合成画面与独立 IoTDB | [验证范围](#verified) | [浏览器演练](#probe)，现场长稳待验 | 保留原始失败与各轮复验结果 | 采集负责人启动 M1-01 |
| `a15aca3` / `5160c58` | M0–M6 实验室核验 | 超时轮转、分页竞态、事件确认、版本边界、回收与清单漏项 | [分轮结果](../performance/baseline.md) | [候选检查与阻断](../verification/release-5160c58.md) | 大档延迟、真库对账、长稳和现场未验完 | 按功能撤销并复跑，先保全事件与队列 | 发布负责人待指定；先处理 L5 |
| `1b96fce` / `226ce4e` | M1 / M4 / M6 | 补齐混合全时窗、每窗分位数及接收计数 | Linux 隔离协议模拟、真实生产构建 | [12 组、14 档与 1 小时](../verification/release-226ce4e.md) | 非目标机；8 / 24 小时和 L7 未验 | 按检查工作包回退 | 交付负责人复验最终候选，现场签署待办 |
