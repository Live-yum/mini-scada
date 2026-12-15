# 2026-12-15 · Linux 实验室基线

> 后续证据：[226ce4e 混合协议全时窗和十页一小时](../verification/release-226ce4e.md)、[14 档实际发布](../verification/runtime-published-capacity.md)、[Leafer 分层实验](leafer-partitions.md)。以下是历史对照，不把不同版本和环境的结果合并计算。

[分轮数据与 SHA-256](results/2026-12-15-a15aca3-3f440fb-linux.json) · [工作包](../engineering/optimization-roadmap.md) · [候选核验](../verification/release-5160c58.md)

**结论。** 在 5 连接 / 500 点的三轮标准时窗里，健康连接通过本次初筛。间歇超时的 Modbus 连接自身空窗也缩短了，但不能据此承诺每个网关的整轮上界。20,000 与 50,000 点仅测短时功能，部分健康连接超过参考延迟比值。该结果不支持宣布大规模性能达标、升级渲染引擎或发布。

后续实验：[50,000 点五对交替短测、反例和采集热点](collector-efficiency.md)。

## 环境与复现

共享 Linux amd64，Intel Xeon Platinum 8573C，内存限制 10 GiB；Go 1.23.4，Node 24.24.0，npm 11.21.3，Leafer 2.3.4，Chromium 160.0.8195.19。单页使用 1440 × 900、DPR 1。浏览器与采集器在同一实验环境，不同轮次可能有并行构建或测试，未锁定物理核心、GPU 和字体栈。不能与原 Windows / IoTDB 数据跨机合并。

- 浏览器与服务基线为 [a15aca3](https://github.com/Live-yum/mini-scada/tree/a15aca34570ac2917fc83c588bdab4e28a3c84d4)。同一确定性 [采集夹具](../../internal/collector/mixed_protocol_isolation_test.go) 另外加入旧实现，与 [3f440fb](https://github.com/Live-yum/mini-scada/tree/3f440fbe4ef8d62fc5410485b2918cf247389363) 对应采集实现对照；不是在旧版原样运行不存在的用例。切屏测量对应 [#30](https://github.com/Live-yum/mini-scada/pull/30)。
- 使用隔离检出和临时数据，准备锁定依赖与 Chromium 后运行。重复测量改用新的输出目录；short 和 full 不得合并计算分位数。

```sh
set -eu
root="$PWD"
out=$(mktemp -d)
(cd web && npm ci && npm run build:prod)
go build -trimpath -o "$out/server" ./cmd/server
export SCADA_VERIFICATION_BINARY="$out/server"
MINISCADA_LOAD_SMOKE=1 go test -count=1 -v ./internal/transport -run '^TestHistoryLoadSmoke$'
MINISCADA_RUNTIME_STREAM_SMOKE=1 MINISCADA_RUNTIME_STREAM_DURATION=30s go test -count=1 -v ./internal/transport -run '^TestRuntime3000StreamSmoke$'
(
  cd web
  SCADA_RUN_RUNTIME_BASELINE=1 SCADA_BASELINE_REVISION="$(git -C "$root" rev-parse HEAD)" \
    SCADA_BASELINE_EVIDENCE="$out/engineering.jsonl" npm run e2e -- --project=chromium e2e/specs/runtime-engineering-baseline.spec.ts
  i=0
  for seconds in 30 30 30 120; do
    i=$((i+1))
    SCADA_BROWSER_REHEARSAL=1 SCADA_BROWSER_REHEARSAL_SECONDS="$seconds" \
      SCADA_BROWSER_REHEARSAL_OUTPUT="$out/ten-$i.json" npm run e2e -- --project=chromium e2e/specs/runtime-3000-browser-rehearsal.spec.ts
  done
)
# 在含混合夹具的版本单独启动三轮，避免与其他负载重叠。
for i in 1 2 3; do
  MINISCADA_MIXED_SMOKE=full MINISCADA_MIXED_VARIANT=poll \
    go test -count=1 -timeout=20m -v ./internal/collector -run '^TestMixedProtocolIsolation$' > "$out/mix-$i.log"
done
```

## M0 / M4：从采集到可见像素

后续对照：[Leafer 2.3.4 / 2.3.5，两个场景、五对交替和 400 次可见像素观测](leafer-paired.md)。

| 路径 | 实测 | 解读 |
| --- | --- | --- |
| 3,000 点历史短测 | Outbox 6,000，事件队列待处理 0，溢出和写错均 0，停机排空 102 ms | 不等于 6,000 次远端写入 |
| 10 个 WS × 300 点 × 30 s | Good 90,000，非 Good 3,000，溢出 0，最长 Good 间隔 1.099 s，采集到 WS 的 P95 上界 94 ms | 和浏览器像素分开统计 |
| 十页 30 / 30 / 30 / 120 s | 各覆盖 3,000 点；绘制 90,000 / 90,000 / 90,000 / 360,000；采集至像素 P95 上界 161 / 160 / 163 / 160 ms | 各轮异常、无效时钟、被覆盖待绘制值、结束待绘制与溢出均为 0；重复通知不计新绘制 |
| 单页 12 档 | 1,000 / 3,000 / 5,000 图元 × 200 / 500 点 × 500 / 1,000 ms。首次画布可见且连接 live 为 402–1,008 ms；样本年龄各档 P95 为 65.5–194.3 ms | 每档预热 3 次、观察 10 次，读取探针而非全屏逐点；5,000 × 200 × 500 有 1 次 85 ms 长任务 |
| 5,000 图元属性微基准 | 40 × 7，去掉父级格式化后 13.533 → 0.117 ms；包含父级格式化 25.543 → 13.513 ms | [原脚本](../../web/scripts/bench-editor-property-snapshot.mjs) 的快照路径，不是整次拖动、撤销或落盘延迟 |

[两张画面切换](../verification/runtime-switch-recovery.md) 独立执行 3 轮，每轮 50 次；客户端建立与断网关闭均为 150。每 5 轮记录主动 GC 前后指标。回收后每次为 1 个文档、74 个节点、82 个监听器；各轮首三样本与末三样本堆使用中位数之差约 +2.04%、−0.10%、+1.43%。不是无干预长稳，也不能代替服务器端断开证明。

## M1：先看健康连接，再看故障连接

预热 60 s，对照 300 s，故障 300 s，恢复 120 s。确定性点序，计划 250 ms。两条 Modbus TCP 各自独立，一路持续不回包，另一路每五次不答一次。健康组为 OPC UA 轮询、HTTP JSON 与 Simulator。P95 比值为健康连接**各自首点相邻 Good 间隔**的故障 / 对照比值中最大者；空窗则覆盖全点和窗口两端。初筛为比值 ≤1.20 且健康空窗 <750 ms，不套用在订阅变化通知上。

| 实现 / 轮次 | 健康最差比值 | 健康最大空窗 ms | 间歇连接最大空窗 ms | 恢复新值 / 500 | worker 关闭 ms |
| --- | ---: | ---: | ---: | ---: | ---: |
| mixed-full-3 | 1.006 | 384.663 | 3538.032 | 500 | 0.556 |
| mixed-full-2 | 1.001 | 392.587 | 6328.137 | 500 | 0.676 |
| mixed-full-1 | 0.999 | 341.65 | 6025.197 | 500 | 0.707 |
| candidate-full-3 | 1.003 | 551.01 | 426.282 | 500 | 0.586 |
| candidate-full-2 | 1.011 | 364.068 | 488.902 | 500 | 0.622 |
| candidate-full-1 | 1.019 | 432.39 | 459.404 | 500 | 0.488 |

mixed-full 为基线，candidate-full 为改动后。故障路的改善是不同轮次的观察，不等价于随机交替的单变量因果实验证明。原策略、额外超时成本与回退见[网关公平性说明](../verification/modbus-timeout-fairness.md)。各连接样本、异常、间隔、状态转换、请求与资源见 JSON 的 collector.full；CPU 为进程累计时钟滴答，RSS/句柄为时点值，模拟端在采集停止时仍然存在。

### 压力探索不是发布规格

预热 1 s、对照 4 s、故障 4 s、恢复 3 s。每格 1 轮。[轮换协议与命令](../verification/mixed-protocol-isolation.md)。20,000 与 50,000 点设置 GOMEMLIMIT=1200MiB、GOMAXPROCS=3、nice -n 8。使用临时库，不经过导入行数限制。下表只统计健康轮询连接的延迟，不把订阅保活当轮询；所有格子均恢复到指定点数，没有健康组全点空窗达到 750 ms。

| 连接 / 点数 | 轮询组合最差比值 / 超过 1.20 条数 | 订阅组合最差比值 / 超过 1.20 条数 |
| --- | ---: | ---: |
| 20 / 5,000 | 1.016 / 0 | 1.010 / 0 |
| 50 / 20,000 | 1.630 / 27 | 1.448 / 1 |
| 100 / 50,000 | 1.725 / 28 | 1.127 / 0 |

短窗样本少，不能判断专机上是否存在同样退化，更不能将测试程序退出成功视为延迟通过。下一轮在独占环境拆分 I/O、锁等待、调度和下游积压；另测完整订阅时窗、RTU 混合、重连及长期资源趋势。

## M1：订阅组合的三个完整窗口

[分阶段计数](results/2026-12-15-subscription-full.json) · [协议说明](../verification/mixed-protocol-isolation.md)。2026-12-15，Linux amd64 / Xeon Platinum 8573C / Go 1.23.4 / GOMAXPROCS=3。逐文件核对 `f051b43` 的采集器、驱动和 go.mod/go.sum 共 91 个路径一致；测试程序 SHA-256 `1ac0e50647bd20b931e1adc408e8fab45dbc3b3ffa69f6cac328af72196a67b5`。没有包括后续 OPC UA 重连修正、独立重启用例和调度器试验。

每轮在新进程用 5 条回环连接 × 100 点，计划周期 250 ms，预热 60 s、对照 300 s、故障 300 s、恢复 120 s。Modbus TCP 一条全不响应、另一条每 5 次不响应一次；健康侧为 OPC UA 订阅、HTTP JSON 轮询与 MQTT。第一轮与低优先级浏览器诊断和开发检查有重叠，第二、三轮未并跑其他负载实验；非专机证据。

| 轮次 | HTTP 对照 / 故障 P95 ms | 比值 | HTTP 故障最大空窗 ms | 间歇 Modbus 最大空窗 ms | 恢复新值 | 关闭 ms |
| --- | --- | ---: | ---: | ---: | ---: | ---: |
| 1 | 252.504 / 253.071 | 1.002 | 362.004 | 457.510 | 500/500 | 9.448 |
| 2 | 251.960 / 251.337 | 0.998 | 299.661 | 441.400 | 500/500 | 1.309 |
| 3 | 251.306 / 251.320 | 1.000 | 344.818 | 412.214 | 500/500 | 0.743 |

健康轮询的 P95 取首点，最大空窗取该连接所有点，三个故障窗口均未超过 1.20 倍或触及 750 ms。订阅不是轮询，不将 OPC UA 常值未重复推送解释成丢失；各故障窗 OPC UA 和 MQTT 均覆盖 100/100，MQTT 每轮 120,000 条 Good。统计中的 `requests`、`transitions` 与 `reconnecting` 是测试观察口径，不是线缆报文数。采集器关闭时回环模拟端尚在运行，三轮进程快照均有 14 个文件描述符、8 个 socket，不等于已证明进程退出后零泄漏。

```sh
go test -c -trimpath -o verification/collector-bench ./internal/collector
for i in 1 2 3; do
  (cd internal/collector && GOMAXPROCS=3 MINISCADA_MIXED_SMOKE=full \
    MINISCADA_MIXED_VARIANT=subscribe MINISCADA_MIXED_LINKS=5 MINISCADA_MIXED_POINTS=500 \
    ../../verification/collector-bench -test.run '^TestMixedProtocolIsolation$' -test.count=1 -test.timeout=17m -test.v)
done
```
