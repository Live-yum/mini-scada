# 复核记录 · 226ce4e · 2026-12-16（北京时间）

**仅限隔离验证，不批准发布、扩容或接入现场。** 这是原工作包中间检查点，不是其后所有变更的最终验收。先前记录：[5160c58](release-5160c58.md)。

[脱敏汇总与归档摘要](../performance/results/2026-12-16-226ce4e-runtime.json) · [检查策略](../testing/test-strategy.md)

## 对应版本

- [PR #71](https://github.com/Live-yum/mini-scada/pull/71) 头提交 [226ce4e](https://github.com/Live-yum/mini-scada/commit/226ce4e3c67b3f6ae8d7793e0bc3613e27d1e62a)，树 `653fea0d3d6190df0ca9af75fecd7a4ad1d8e207`，基线 [1b96fce](https://github.com/Live-yum/mini-scada/commit/1b96fcec605cbe8301c25ddfc908960573818871)。Actions 在 PR 的合并测试树上运行；例如 14 档容量记录的实际检出为 `41915e12a0611d2a63b9fce2195332dc20c56e76`。不能把头提交、检查树、后续合并 SHA 当成一个值。
- 本地无构建产物的归档树 `47febac9e86567224a5babd6a18c1d416a2b1088` 与头提交只有 `.github/workflows/mixed-poll-full.yml`、`scripts/verify_mixed_full.py`、`docs/verification/mixed-poll-full.md` 三处差异。应用、前端、浏览器用例与依赖输入相同；混合采集以新的 CI 为准。本地构建复用相同锁文件准备的前端依赖，不宣称是另一份全新安装。
- Linux amd64、Go 1.23.4、Node 24.24.0、npm 11.21.3。前端 `npm run build:prod`，服务及命令行 `go build -buildvcs=false -trimpath`。GitHub 作业中的 Node/浏览器与本地不一定相同，分开记录，不跨主机池化指标。

|本地输入或产物|SHA-256|
|---|---|
|go.mod|`b5a643044a3d4223be3204e15fe1ee79bf3d033bb57d3a01c16f01cf889900ac`|
|go.sum|`07a2a72fc7d2e4295500f905e3184150d0602ca2a49aef0d7c7d208d5f746d06`|
|web/package-lock.json|`19c6f6a103f484832f29e8baa6d1214ea30777f98f7a408876538d28baf21011`|
|mini-scada|`7e96be20783bce0484f1a6dbe4eb4805847fbfc2f07be7b0a7724a7af4f4bbd5`|
|scadactl|`d1e5e3a14a15a1203788c4fff971ea3939dfc6408c377a7fe5bbc6b768092130`|

## L0–L3：源码、组件与浏览器

- 本地前置树：1,378 条跟踪路径、4 份合成样例。gofmt 无输出，go vet、生产构建、前端边界（227 / 0 违规）通过。Go 顶层测试 1,100 通过、36 跳过，未把跳过统计为覆盖。核验脚本 4 项离线冒烟、3 项时窗完整性、7 项许可清单测试通过。
- [后端作业](https://github.com/Live-yum/mini-scada/actions/runs/49620938404/job/152815711436)通过，含报警风暴定向 race，非全库 race。[前端作业](https://github.com/Live-yum/mini-scada/actions/runs/49620938641/job/152815712713) Vitest 148 文件、764 项通过，Leafer 2.3.5 的 49 个关联模块同步。[Chromium](https://github.com/Live-yum/mini-scada/actions/runs/49620938641/job/152815713645) 114 通过、1 跳过；[Edge](https://github.com/Live-yum/mini-scada/actions/runs/49620938641/job/152815713515) 103 通过、1 跳过，均为工作流清单。
- 另在本地 Chromium 160.0.8195.19 打开合成登录场景，执行 412 项。首轮与构建或测试并行时 394 通过、15 跳过、3 次页面崩溃（两项保存重开、一项动画）；没有证据直接归因于应用或宿主。完全串行、同一二进制、未修改用例重跑 397 通过、15 跳过。跳过为两项外部 MGP 夹具、12 项按需容量基准和 1 项独立十页演练；后两类另列，不相加。

## L4：混合故障与画面容量

[12 组混合采集](https://github.com/Live-yum/mini-scada/actions/runs/49620938383)使用[固定规则](mixed-poll-full.md)：每组预热 60 秒、正常 300 秒、故障 300 秒、恢复 120 秒。不比较跨机绝对吞吐。表格列出各独立作业中最差健康轮询 P95 比值、最长空窗与关闭时间，不是所有连接的平均值。判定用未舍入值。订阅组合使用新建 Linux PTY，不能替代 Windows COM、共享物理网关、目标机和现场网络。

|连接 / 测点|组合|轮次与日志|P95 比值|最大空窗 ms|关闭 ms|
|---|---|---:|---:|---:|---:|
|50 / 20,000|poll|[1](https://github.com/Live-yum/mini-scada/actions/runs/49620938383/job/152815712676)|0.999|270.92|4.09|
|50 / 20,000|poll|[2](https://github.com/Live-yum/mini-scada/actions/runs/49620938383/job/152815712514)|0.999|288.99|4.02|
|50 / 20,000|poll|[3](https://github.com/Live-yum/mini-scada/actions/runs/49620938383/job/152815712557)|1.000|267.72|2.72|
|50 / 20,000|subscribe-pty|[1](https://github.com/Live-yum/mini-scada/actions/runs/49620938383/job/152815712369)|1.058|298.67|4.56|
|50 / 20,000|subscribe-pty|[2](https://github.com/Live-yum/mini-scada/actions/runs/49620938383/job/152815712530)|1.000|279.06|2005.06|
|50 / 20,000|subscribe-pty|[3](https://github.com/Live-yum/mini-scada/actions/runs/49620938383/job/152815712596)|1.002|276.76|3.21|
|100 / 50,000|poll|[1](https://github.com/Live-yum/mini-scada/actions/runs/49620938383/job/152815712091)|1.002|301.46|11.40|
|100 / 50,000|poll|[2](https://github.com/Live-yum/mini-scada/actions/runs/49620938383/job/152815712385)|1.001|303.66|9.88|
|100 / 50,000|poll|[3](https://github.com/Live-yum/mini-scada/actions/runs/49620938383/job/152815712600)|1.002|310.97|10.15|
|100 / 50,000|subscribe-pty|[1](https://github.com/Live-yum/mini-scada/actions/runs/49620938383/job/152815712562)|1.010|300.93|11.48|
|100 / 50,000|subscribe-pty|[2](https://github.com/Live-yum/mini-scada/actions/runs/49620938383/job/152815712502)|1.003|304.80|14.41|
|100 / 50,000|subscribe-pty|[3](https://github.com/Live-yum/mini-scada/actions/runs/49620938383/job/152815712425)|1.005|304.37|17.31|

关闭最慢的一组为 subscribe-pty / 50 links / round 2，用时 2005.06 ms，仍在 4,000 ms 上限内。关闭时间与采样空窗不是同一指标；单次离群不足以确定原因。

[14 档真实发布](runtime-published-capacity.md)全部通过，10,000 图元、1,000 动态点、500 ms 周期的启动 868 ms，采集到探针像素 P95 为 145.2 ms，收包至探针像素 43.1 ms。每档 10 次变化，不是 1 小时稳定性测量。参见 [Leafer 升级与锁检查](leafer-build.md)、[运行帧](../performance/leafer-runtime-frames.md)、[鹰眼](../performance/leafer-minimap.md)、[组件预览](../performance/leafer-symbols.md)，这些独立 A/B 不是同一次端到端测量。

## L5：清单与原生制品

[源码清单](source-inventory.md)核对 Go 77、npm 239，共 316 项，许可与 SPDX 包版本多重集合相符。三项许可仍需人工判断，不能签署分发合规。

使用具有相同 go.mod、go.sum 和前端锁的本地副本，按 [OSV 生态导出](https://google.github.io/osv.dev/data/) 的版本范围初筛。Go 数据文件摘要 `95a35359f0fe0df8dbe2ef078d5e1870cac6af1c5462c4c8b48c13a6c435e63d`，npm 为 `35379f5f43922189eb65eafb87f854ce630aafdfc4dce99ced26cf57ebcfae2a`。Go 10 个模块另加标准库与工具链共 217 条版本匹配；npm 9 个包共 29 条。含别名重复、开发依赖和未判断可达性的记录；不是确认漏洞数。元数据标为高危或严重的候选中涉及 Go 4 个包、npm 3 个包，不能代替逐项复核。未冻结最终交付制品、完整生产依赖范围及风险处理签署，**L5 不通过**。

[原生离线检查](https://github.com/Live-yum/mini-scada/actions/runs/49619471392)来自前一 PR 的 `cfd1a0c002e6477a0bc25421908015ce050dd785`。已逐份核对下载的两个结果包摘要、架构、通过标志及相同夹具摘要。它们不是本次头提交的二进制，不复用为最终候选签署。

|架构|原生二进制 SHA-256|结果包 SHA-256|
|---|---|---|
|Linux amd64|`09fa72eed26c3ed995b8832ac16c92934d56374fcf10531c09dbdc35216872bb`|`e5e63a5bb91c183b1464a080bb0e75f620f714f0ac4afa3c82cd986f55463e5a`|
|Linux arm64|`d95f9a1facb0274f41a33f9f348ee06b66142652b86f9fc8b65cb572098f131f`|`d0fd9e44f04ab8746b5b5ccfdca5162f76ccf7adbfc819909b4eea04fda9dcce`|

## L6：恢复、对账和长稳

- 同一对本地服务与 CLI：[升级回退](upgrade-rollback.md)以 `5160c58` 建合成快照，结构 14、迁移记录 14、2 条报警事件、队列 2 行 / 320 字节。候选首启、两次重启、恢复旧快照后旧版启动的检查分别 513 / 423 / 621 / 495 ms。独立备份恢复脚本通过。无迁移差异，无现场凭据，不含外部历史库一致性恢复。
- 前一版[隔离真库回放](https://github.com/Live-yum/mini-scada/actions/runs/49619386940/job/152810185479)验证 2,048 个不同键、2,548 次尝试、500 条重试、2,048 条 CSV 和聚合有效数、32 个报警转换，恢复 82 ms。另有同毫秒、进程退出和有序重启三条序列。详见[独立边界](iotdb-loopback.md)。这不是将各段拼作本版一条持续的全链路试验。
- [独立 90 秒核验](https://github.com/Live-yum/mini-scada/actions/runs/49620938508/job/152815711978)十页共 3,000 点、270,000 次绘制计数，采集到像素 P95 / P99 / 最大上界分别 140 / 145 / 154 ms。页内累计计数不是显示器实际帧率。
- [连续 1 小时](https://github.com/Live-yum/mini-scada/actions/runs/49620948792/job/152815747682)之前同一作业另跑 3 × 30 秒和 120 秒，四轮采集至像素 P95 上界依次 142 / 141 / 141 / 138 ms。1 小时独立运行 3600160 ms，共 60 个 60 秒窗口、10,792,478 次绘制计数。整体 P95 / P99 / 最大上界 140 / 147 / 158 ms，最差单窗 P95 上界 143 ms。停采至占位、重启至像素、浏览器离线至占位、联网至像素依次 159 / 155 / 78 / 160 ms。
- 运行开始后第 2–6 窗与结束前第 6–2 窗取中位数，十页合计 JS 堆 80.5 → 94.5 MiB、DOM 节点 640 → 640、监听器 860 → 860、画布 10 → 10。堆中位数增加 17.37%，5 窗中位数并非单调上升，但需独立主动 GC 和对象保留链复核。11,146,066 条有效观察减 353,176 条重复，等于计时内已绘制 10,792,478 加截止时仍待观察的 412 条。不能把待观察计作上屏，也不能仅凭汇总断言泄漏或排除泄漏。核对了两个独立归档的工作流头提交、文件名、摘要、运行 ID、窗口和累计计数。
- 单次连续 8 / 24 小时、缓存及进程资源长期趋势、联合报警与外部历史压力仍缺。不能用多次短任务相加。详见[完整时窗校验](runtime-browser-endurance.md)。

## 分开诊断 Chromium 堆（不计入性能或连续 1 小时证据）

1 小时窗口里的增长值得继续查。另用本页的本地服务二进制、Chromium 160.0.8195.19 与相同十个独立浏览器上下文，每页 **300** 点。只在隔离副本里调整[十页探针](../../web/e2e/specs/runtime-3000-browser-rehearsal.spec.ts)，不改变正式演练。由零起算，偶数页为 A，奇数页为 B。每 60 秒先对十页同时读取 [Runtime.getHeapUsage](https://chromedevtools.github.io/devtools-protocol/tot/Runtime/#method-getHeapUsage) 的 `usedSize`，再向 A 发出 [HeapProfiler.collectGarbage](https://chromedevtools.github.io/devtools-protocol/tot/HeapProfiler/#method-collectGarbage)，随即重读；B 前 14 次只观察，最后一次也请求回收。期间采集仍在继续，读数并非无分配的静态下限。

初次配置在并行编译时中断于第 3 窗；重连中断的串行尝试也没有拼入。从零重跑单次串行 900409 ms，15 窗均 10 个连接、3,000 个点完整，画面像素检查累计 2,698,276 次。每组 5 页合计，单位 MiB，保留两位。以下是独立干预诊断，不合并到前面的正常延迟统计。

|分钟|A 请求前|A 请求后|B 请求前|B 请求后|
|---:|---:|---:|---:|---:|
|1|40.84|30.84|42.84|未干预|
|2|39.98|31.04|42.91|未干预|
|3|43.52|31.28|51.11|未干预|
|4|40.90|31.71|39.03|未干预|
|5|40.92|32.46|42.36|未干预|
|6|42.38|32.52|42.55|未干预|
|7|45.20|32.58|46.02|未干预|
|8|42.11|32.72|45.69|未干预|
|9|42.79|32.96|42.78|未干预|
|10|45.25|33.01|43.24|未干预|
|11|46.52|33.15|43.82|未干预|
|12|44.52|33.64|44.34|未干预|
|13|45.76|34.81|41.86|未干预|
|14|42.39|33.38|41.97|未干预|
|15|43.50|34.37|42.79|34.19|

第 2–6 与第 10–14 窗分别取 5 窗中位数：A 请求前 40.92 → 45.25，请求后 **31.71 → 33.38（+5.29%）**，五页分别都上升；B 自然状态 42.55 → 43.24。DOM 与监听器中位数保持 640 和 860。不能只归因于回收时点；编译、引擎缓存、工具本身或应用保留均需区分。短期趋势既不能断言泄漏，也不能外推 8 或 24 小时。暂不据此更改生产缓存、销毁策略或触发强制回收。

复验时在本地测试副本中将 `check` 改为 900 秒、`cadence` 改为 60，并把输出 `scope` 改成固定的 `isolated-15m-gc-diagnostic-not-performance`，防止混用。紧随 `checkpoints.push(item)` 追加下面的统计；本次测试文件 SHA-256 `f138d28fa9f7925e970f84a76fd3e0158bd1f86bf9da7d7ef41a2fc3ff698327`。按[隔离运行要求](runtime-browser-endurance.md)只运行这个副本，输出使用新的临时路径。

```ts
   const before=rows.map(r=>r.heapBytes)
   const after=await Promise.all(sessions.map(async(s,i)=>{
    if(i%2===1&&number!==seconds/cadence)return null
    await s.send('HeapProfiler.collectGarbage')
    const heap=await s.send('Runtime.getHeapUsage')
    return heap.usedSize
   }))
   const metric=JSON.stringify({number,before,after})+'\n'
   if(number===1)writeFileSync(output+'.diag.jsonl',metric,{flag:'wx'})
   else appendFileSync(output+'.diag.jsonl',metric)
```

## L7 与回退

现场负责人、日期与签名：未填写。目标机 CPU / 系统 / 字体 / 组态样本、现场只读协议与时钟、真实点位单位与质量、告警确认与恢复、停机窗口、外部历史一致快照和现场回退均未验。Windows 服务和物理串口不在本次范围。没有连接生产系统或做部署。

本检查点只改测试、脚本与记录；可独立撤回 #71 的检查变更。若应用或数据出现问题，冻结新写入并按[备份恢复](../backup.md)和[升级回退](upgrade-rollback.md)验证同一快照与配套版本后由交付负责人执行；不要在新写过的库上直接覆盖旧二进制。最终候选需对所有后续运行时修改重新冻结与复验。
