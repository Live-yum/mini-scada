# M1：采集热点与 50,000 点配对短测

[机器可读分轮汇总](results/2026-12-15-collector-paired.json) · [长窗与不同规模基线](baseline.md) · [混合夹具](../verification/mixed-protocol-isolation.md)

## 先保住数据语义

1. 默认比例、零偏移、未配置限值且源值与目标数值类型完全一致时，跳过重复十进制有理数运算。先检查非有限数和反向设置；负零、非标准写法、跨类型转换和配置了限值的样本继续走原逻辑。int64 仍以精确十进制字符串送出。对照测试使用原换算路径，并校验浮点位模式。
2. 最新值和过期检测在同一把锁内传递已有样本和更新后的修订，不重复查表。重复 ID 仍按请求顺序返回，首次过期只送一次报警和历史。
3. **仅 Simulator** 每批先在锁外准备最多 8 个本地结果。锁内仍逐个检查取消与代次，逐个交给原发布函数。不是覆盖旧值、抽样或合并报警；不把网络读、串口读或换算移入临界区。测试跨批次、转换失败、限值、代次过期及中途取消。

## 同机观察，不是额定容量

基线源码 5160c58，合入基点 d805ffb 的 internal/collector 树相同（c850d2f0）。共享 Linux amd64，Xeon Platinum 8573C，Go 1.23.4，GOMAXPROCS=3，容量短测另设 GOMEMLIMIT=1200MiB、nice -n 8。每组独立进程五对，奇数 A→B、偶数 B→A，同组交替串行。未使用竞态检测或性能剖析器计时。

| 微基准（每侧五轮，中位） | 原实现 | 改后 |
| --- | ---: | ---: |
| float64 原值、scale=1 | 1,489 ns，616 B，25 次分配 | 31.60 ns，0 B，0 次分配 |
| LatestInto 复用 1,000 点 | 254,775 ns | 225,583 ns |
| LatestInto 复用 5,000 点 | 1,595,120 ns | 1,286,617 ns |

后两项前后均为 0 次分配，比较时两侧均含换算优化。微基准不代表连接吞吐或浏览器延迟。

### 为什么没有只合并前两项

不改变模拟器发布方式时，五对试验的故障段进程 CPU 滴答中位 709 → 536，但各轮超过 1.20 的健康连接数从 1/2/0/0/6 变为 23/28/0/0/88。首次单独剖析中，锁竞争累计等待主要落在 publishFlagged 和 staleLoop；含准备阶段，不能把等待占比解释成 CPU 时间。增加模拟器小批次后，**重新运行独立五对**：

| 固定 100 连接 × 500 点 | 对照 | 含全部三项 |
| --- | ---: | ---: |
| 故障段进程 CPU 滴答中位 | 710 | 527 |
| 健康组 Good 总数中位 | 771375 | 778781 |
| 健康组各连接首点 P95 的第 95 百分位，五轮中位 ms | 283.25 | 271.76 |
| 每轮 P95 比值 >1.20 的健康连接数 | 0/2/0/13/2 | 0/0/0/0/0 |
| 健康组全点最差空窗，五轮最大 ms | 601.15 | 376.85 |
| 各轮最高 RSS 时点值的中位 KiB | 343820 | 339880 |
| 通过全部短测断言的轮次 | 5/5 | 5/5 |

预热 1 s、健康 4 s、故障 4 s、恢复 3 s，250 ms 周期。两条独立 Modbus TCP 注入持续不答、每五次丢一次；另外 98 条为 OPC UA 轮询、HTTP JSON 和 96 条 Simulator。P95 比值逐连接比较故障和健康窗，报告单轮超线数；每连接的全点空窗包括窗口两端。CPU 为测试进程 user+system 在两个阶段采样点的差，含回环服务与观测开销；RSS 是时点值，不是峰值。未用故障组降低健康组分母。

**反例仍保留。** 配对前，原实现另有 4 轮探测，其中第 1、3 轮在持续不答 4 秒后仍未观测到 reconnecting；窗口内分别还有 104、67 次 Good。若一次扫描跨过故障起点，既有响应和后续超时可能落在同一轮；未改变可达判据或放宽断言。未恢复检查的轮次标记为 null。这五对均恢复 50,000/50,000 点。独占环境、完整长窗、非模拟器占主导及下游重负载仍须单独验证。

## 复跑与回退

```sh
export GOMAXPROCS=3
go test -race -count=20 -run '^Test(SimulatorBatchPreservesEveryObservationAndRetiresCleanly|LatestIntoKeepsOrderingAndExpiresRepeatedPointOnce|IdentityConversion.*)$' ./internal/collector
go test -race -count=1 ./internal/collector
go test -run '^$' -bench 'Benchmark(IdentityConversion|LatestIntoSteady)' -benchmem -count=1 ./internal/collector
go test -c -o /tmp/collector-probe ./internal/collector
(
 cd internal/collector
 export GOMEMLIMIT=1200MiB MINISCADA_MIXED_SMOKE=short MINISCADA_MIXED_VARIANT=poll
 export MINISCADA_MIXED_LINKS=100 MINISCADA_MIXED_POINTS=50000
 nice -n 8 /tmp/collector-probe -test.run '^TestMixedProtocolIsolation$' -test.count=1 -test.timeout=4m -test.v
)
```

每个副本用各自的测试二进制，以上为单次复跑。原实现仅补相同的 identity_conversion_test.go、latest_into_steady_test.go，微基准以 -run '^$' 跳过功能测试。五对都需留下原始日志，比较时不能删掉失败轮。先前基线和当前版不能同机并发做计时。回退时一起撤销小批次与换算、查表增量，复跑代次、报警、历史、轮询和订阅，数据格式无需变更。
