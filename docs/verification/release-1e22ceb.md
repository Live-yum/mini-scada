# 1e22ceb：原优化路线的隔离候选核验

验证头 `1e22ceb82ac2455039638954db7d89b0f097403b`，[#78](https://github.com/Live-yum/mini-scada/pull/78) 合入为 `2fe3f8fd2618e8e9d6e652e1b85fce0916040e41`，源码树 `54dc02fff2f299d304320e685ae4d6f8ebcf315f`，已核对一致。下列试验分别归属本版，不把不同测试机、旧构建、跳过和短时段拼为正式发布。未部署，也未连接现场。

## L0–L3：构建、工程和前端

- [后端](https://github.com/Live-yum/mini-scada/actions/runs/49650894290)、[前端](https://github.com/Live-yum/mini-scada/actions/runs/49650887965)、[护住旧草稿的五个超限用例](https://github.com/Live-yum/mini-scada/actions/runs/49650888137)通过。本机 Go 顶层 1,105 通过、36 跳过；托管 Vitest 149 文件 769 项，Chromium 116、Edge 105 项通过，两种浏览器各 1 跳过。Leafer 2.3.5 的 49 个依赖同步。
- Go 1.27.5 的 PNG 编码字节与旧版不同。固定原 74 bytes 测试素材并保留原像素、原摘要和源计数；本地新版真实 Chromium 用例仍核对 5,000 个工程对象、500 点与 5,001 个发布对象。生产编码不变，见[工具链与夹具](go-dependency-refresh.md)。

## L4–L6：容量边界、历史、恢复和长稳

- [12 组混合采集](https://github.com/Live-yum/mini-scada/actions/runs/49650888089)含 50/20,000 和 100/50,000、轮询与订阅加 Linux PTY 各 3 轮。各轮独立 60/300/300/120 秒。轮询 P95 比值最大 1.012（上限 1.20），最大空窗 478.67 ms（门槛 750），关闭最长 2017.89 ms（上限 4,000）。

|组合与规模|P95 比值|最长空窗 ms|关闭 ms|
|---|---:|---:|---:|
|[poll · 100 links · round 1](https://github.com/Live-yum/mini-scada/actions/runs/49650888089/job/152923045294)|1.001|309.43|10.56|
|[poll · 100 links · round 2](https://github.com/Live-yum/mini-scada/actions/runs/49650888089/job/152923045207)|1.005|293.47|10.77|
|[poll · 100 links · round 3](https://github.com/Live-yum/mini-scada/actions/runs/49650888089/job/152923045298)|0.999|274.58|12.13|
|[poll · 50 links · round 1](https://github.com/Live-yum/mini-scada/actions/runs/49650888089/job/152923044650)|0.999|268.01|4.10|
|[poll · 50 links · round 2](https://github.com/Live-yum/mini-scada/actions/runs/49650888089/job/152923045382)|1.000|271.91|3.81|
|[poll · 50 links · round 3](https://github.com/Live-yum/mini-scada/actions/runs/49650888089/job/152923045237)|0.999|276.57|2.69|
|[subscribe-pty · 100 links · round 1](https://github.com/Live-yum/mini-scada/actions/runs/49650888089/job/152923045330)|1.001|293.54|8.65|
|[subscribe-pty · 100 links · round 2](https://github.com/Live-yum/mini-scada/actions/runs/49650888089/job/152923045244)|1.004|478.67|2017.89|
|[subscribe-pty · 100 links · round 3](https://github.com/Live-yum/mini-scada/actions/runs/49650888089/job/152923045226)|1.011|289.51|17.27|
|[subscribe-pty · 50 links · round 1](https://github.com/Live-yum/mini-scada/actions/runs/49650888089/job/152923045261)|1.007|276.03|3.17|
|[subscribe-pty · 50 links · round 2](https://github.com/Live-yum/mini-scada/actions/runs/49650888089/job/152923045184)|1.000|265.97|3.41|
|[subscribe-pty · 50 links · round 3](https://github.com/Live-yum/mini-scada/actions/runs/49650888089/job/152923045175)|1.012|276.25|4.48|

- 两版订阅/PTY 组合各有一次约 2 秒关闭。现有订阅清理中，取消订阅与关闭会话各自有一秒期限，量级一致，但作业只记录整个管理器关闭时长，不能据此判定是哪一段或建议随意缩短。保持 4 秒门槛。
- [14 档真发布](https://github.com/Live-yum/mini-scada/actions/runs/49650888028)全部通过；10,000 图元 / 1,000 动态点 / 500 ms 的启动 881 ms，采集到探针像素 P95 87.1 ms。各档只观察 10 次，分层 5 万和 10 万仍是实验，不扩大产品上限。
- [真实 IoTDB 回环](https://github.com/Live-yum/mini-scada/actions/runs/49650888105)的 2,048 个不同键、2,548 次尝试、500 次重试、CSV/聚合各 2,048 与 32 次报警转换对账。真库用例和报警对照均为独立作业。[报警十对](https://github.com/Live-yum/mini-scada/actions/runs/49650888169)中 8 和 64 条规则 P95 分别降低 37.7% 和 42.3%；0 条只有 5 对更快，不能宣称全路径改善。
- [临时进程备份](https://github.com/Live-yum/mini-scada/actions/runs/49650887960)在 Windows/Linux 均退出 0/0，拒绝三类损坏归档。离线打包的模拟成功不等于本机服务已安装。[两种 Linux 原生架构](https://github.com/Live-yum/mini-scada/actions/runs/49650913027)分别运行并核对结果归档、二进制和同一夹具摘要。
  - amd64 二进制 `cc948bf71969c271982b4e3d7964caf9e8553fb998592cd485cf2f25f31df01f`，夹具 `10b21b68565857f1ea335dd1ac8dd232047c372f6d9f6a03d5e9cf51b730687e`。
  - arm64 二进制 `be6c4229bad0fb921a92972f00e881d846d544fde5b673e7f5224fe064134a36`，夹具 `10b21b68565857f1ea335dd1ac8dd232047c372f6d9f6a03d5e9cf51b730687e`。
- [90 秒](https://github.com/Live-yum/mini-scada/actions/runs/49650896416) 270,000 次绘制，P95/P99/最大上界 143/149/153 ms。[连续 1 小时](https://github.com/Live-yum/mini-scada/actions/runs/49650891997) 十页合计 3,000 点，60 窗，P95/P99/最大上界 140/147/157 ms，最差单窗 P95 145 ms。停采/恢复/掉线/复联到正确画面 152/143/70/147 ms。
- 1 小时有效观察 11,147,156，重复 353,947，已绘制 10,793,209，截止未绘制 0，先后覆盖 0。未绘制不是已上屏。原始计数和归档摘要已核对。

### 垃圾回收实验不算作性能测量

- 1 小时自然回收时窗中位数：堆 88.86 → 96.13 MiB。由独立时窗测到，不混入下面的主动干预试验。
- 另跑本机 15 分钟，10 页共 3,000 点，5 页每分钟主动回收后的两个五窗中位数 33.29 → 33.98 MiB（+2.08%），另 5 页不干预时 42.75 → 45.77 MiB。上一版本 +5.29%、起始值也较低，不能当交替试验或从中判定泄漏。探针源码摘要 `f138d28fa9f7925e970f84a76fd3e0158bd1f86bf9da7d7ef41a2fc3ff698327`，服务摘要 `e19dcbd06837f7ce1e3aa883204a566f230050e6e279640ce705d9e26a882bd6`。
- 8 分钟配对诊断让相同画面分别开带探针及不带探针的独立上下文。四个 V8 isolate 均不同，首末 3 窗中位数变化：4.88% / 5.28% / 5.84% / 6.33%（前两项带探针）。快照的最大增量均来自 `code` 分类，DOM 与监听器计数保持不变。快照会干扰实时像素观察，此次 609 次后续覆盖单列，不计入没有诊断干预的正常报告。仅保留类型预算与计数，不能仅凭这些数字排除长期保留。

## L5 风险边界与 L7 缺项

- [前端](web-dependency-refresh.md)和[Go](go-dependency-refresh.md)的指定范围官方复扫均无匹配，未宣称覆盖原生 Turso、容器或最终交付的全部组件。Go 77、npm 216、SPDX 293 项根源码版本多重集合相符；Thrift 和 yaml.v3 两份混合文本需交付方决定范围与 NOTICE，尚未得到分发批准。
- 连续 8 和 24 小时需单独、不会中断的授权宿主；不能用托管 6 小时的分段作业拼接。还缺外部真实 MGP 样本、目标 Windows 服务和物理 COM/PLC、现场网络的只读范围与历史一致快照、回退窗口和 L7 签名。有[宿主清单](runtime-browser-endurance.md)，不需在聊天发送生产密钥。

Turso 的分模式数据与 P95/I/O 取舍另见[参数复验](../performance/turso-checkpoints.md)，仍保留 SQLite 默认。
