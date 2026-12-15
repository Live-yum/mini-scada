# Mini SCADA 回归策略与开源项目复核

> 新增[按版本复核](../verification/release-226ce4e.md)：合并检查、候选本地检出与前版独立证据分列。必须核对实际用例数、工作流头提交、独立时窗、汇总与原始计数，不把跳过、部分运行或旧制品算作本次通过。

2026-12-15 · 适用范围：回环地址、临时数据库、合成数据、隔离浏览器。生产库、客户文件和现场网络不属于这些测试。结果与版本见[实验室基线](../performance/baseline.md)，任务边界见[工程路线图](../engineering/optimization-roadmap.md)。

## 每项改动最少证明什么

| 层 | 入口 | 判据与失败处理 |
| --- | --- | --- |
| L0 输入 | 干净检出，记录 SHA、锁文件、工具、浏览器、主机和门槛；执行 [源码检查](../../scripts/check_source_tree.py) | 检查 LF 差异、合成夹具、凭据和意外改动。输入不同则不能合成一组 A/B |
| L1 构建 | [后端检查](../../.github/workflows/backend-quality.yml)、[前端检查](../../.github/workflows/frontend-quality.yml) | gofmt、vet、Go、前端分层、Vitest、类型和生产构建；区分失败、跳过、零匹配；重跑保留第一次结果 |
| L2 契约 | [混合采集](../../internal/collector/mixed_protocol_isolation_test.go)、[样本联测](../../internal/transport/sample_contract_integration_test.go)、[点表](../../internal/transport/point_import_matrix_test.go) | 不把首点代替全部点；不把不同序号等同。逐项核对计数、回滚、时间来源和可见权限。后台远端失败不得伪造正常 |
| L3 界面 | 分开列出 Chromium 和真实 Edge 选中项，复验报警、点表、模板、发布、只读浏览与实际像素 | 同一会话的两个标签不算双会话。绘制调用不算像素。页面已预选但仍隐藏也算失败 |
| L4 容量 | 固定基线、短测、标准时窗、专机分组；浏览器测 [单页](../../web/e2e/specs/runtime-engineering-baseline.spec.ts) 和 [十页](../../web/e2e/specs/runtime-3000-browser-rehearsal.spec.ts) | 先核输入是否被接受，公布分母、时窗和异常；短测恢复不构成容量承诺；未达标不抬门槛 |
| L5 交付 | 对齐许可报告和 SPDX 名称/版本，保留人工复核，核对已知风险与构建产物；[原生验收](../../.github/workflows/native-offline-smoke.yml) | 相同提交分别核对两个架构、evidence.json 和 SHA256SUMS；工具单测、交叉编译不代替原生执行 |
| L6 长稳 | 队列中断、升级、重启两次、切回匹配旧包与旧快照，另跑 1 / 8 / 24 小时 | 长稳与短时强制 GC 分开；报告高水位、最后可恢复时间及需人工对账的差量；禁止旧二进制直接开新版库 |
| L7 现场 | 单独取得窗口和明确范围，由现场负责人只读核对 | 记录硬件、网络、字体、点位与单位、时间、报警与断链恢复，签署偏差与风险。不能用实验室通过代签 |

### 分支和证据

每项修复先保留最小失败，再提交原门槛下的复验。只有在确认 CI 对应的头提交和具体作业后才合并，数据库、依赖和引擎变化不捆绑。核对至少一次无回退的恢复；失败优先保留现场，禁止清队列、改真实点或重复确认来“修复”证据。仓库只留脱敏指标、复现脚本、测试和链接，原始 trace、数据库和服务日志保存在受控测试环境。

## 对标了哪些设计

下表是查阅项目仓库与一手文档后的**本库工程判断**。未运行第三方系统做排名，未引入其代码、素材、执行插件或依赖。外部链接随上游变化，不是版本和许可承诺。

| 一手资料 | 可借鉴的边界 | 转成 Mini SCADA 的验收 |
| --- | --- | --- |
| [物联大师软网关](https://github.com/iot-master-contrib/gateway) | 协议接入是网关能力，不应决定画面如何解释质量 | 轮询与订阅轮换，同一份故障计划看其他连接的进展。超时公平性修在采集层，不重写质量策略 |
| [Smart Site SCADA](https://github.com/smartsite-ss/ss-scada) | 浏览器工程、协议和报警是连续工作流 | 从设备标签到真实测点和发布；从事件到质量与趋势；确认不是恢复。上游标签规模宣传不作本库容量证据 |
| [FUXA 组件属性](https://github.com/frangoteam/FUXA/blob/master/docs/HowTo-Widgets.md) | 将组件属性与数据关联 | 采用[插入时的白名单参数](../verification/template-insertion-parameters.md)，落成普通 V1 副本。点位仍走原有绑定和权限，拒绝任意属性路径、URL 与运行脚本 |
| [Meta2d.js](https://github.com/le5le-com/meta2d.js) | 数据响应和图形交互应一起考查 | 窗口不动时核对动态几何进出、失效、恢复与画布身份，另查切屏回收；不能凭示例效果换渲染器 |
| [json-scada 数据处理](https://github.com/riclolsen/json-scada/blob/master/src/cs_data_processor/README.md) | 区分源更新、处理时间与报警事件 | 使用[样本投影契约](../data/sample-quality-and-time-semantics.md)，分开测源时间、接收时间、同毫秒历史与激活序号 |
| [Rapid SCADA 架构](https://rapidscada.net/docs/en/latest/software-overview/architecture) · [源码](https://github.com/RapidScada/scada-v6) | 采集通信、服务端处理与浏览器显示的职责不同 | 故障定位分别看采集、WS 和像素；不为对标而将轻量本地服务拆成多进程 |
| [ThingsBoard CE 时序写入](https://thingsboard.io/docs/reference/rule-engine/nodes/action/save-timeseries/) | 最新值与历史留存可以有不同策略，同键同时间可能覆盖 | 把同毫秒冲突、未确认重试和实时缓存分开测。上游语义不是本库 IoTDB 的证明，后者仍要独立真库复验 |

## 下一步排查顺序

1. 专机隔离 CPU 竞争，固定相同连接与点数，将调度等待、协议 I/O、重试和下游等待分段计时。检查 20,000 / 50,000 点异常轮次，再评估有界预算；禁止用简单截断牺牲只支持单读的设备。
2. 以同一组样本在可丢弃环境核算接收、过滤、拒绝、死信、折叠、已确认和存量，补真库停写、重启、导出对账和历史权限矩阵。
3. 先固定编辑手势与动态几何压力序列，再做交替 A/B。保留 Leafer 2.3.4；未完成像素、命中、内存和兼容回归，不以换版本代替优化。
