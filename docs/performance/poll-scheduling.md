# M1：复用单连接轮询批次

基于 `2220c4be5fa6b2a2eadb9ef92e482d47b96de284` 对应的采集器与驱动，以相同的测试环境比较旧调度与本次改动，未改动协议、采集间隔、超时预算、重连行为、告警或历史策略。仅使用本机合成回环。

同一连接的一代配置只读，读取在下一次调度前同步结束。连续到期点直接借用配置的只读区间（截断容量），离散到期点第一次才分配工作区，其容量不超过本连接点数。保留逐点时钟、按 ID 的到期时间、取消检查与原始顺序。若下游改为异步保留或原地重排，须先复制；变更如有问题可整体回退调度提交。

## 结果与边界

[原始轮次与二进制摘要](results/2026-12-15-poll-schedule.json)。Linux amd64、Go 1.23.4、Xeon 8573C、GOMAXPROCS=3。五组交替顺序，独立进程。本机有其他系统负载，不将 CPU ticks 换算成现场容量。

|100 连接 / 50,000 点，短测|原调度|复用后|
|---|---:|---:|
|故障窗口进程 CPU 增量中位（user + system ticks）|512|415|
|各轮阶段取样 RSS 峰值中位（KiB）|338,708|319,968|
|98 条健康连接中任一间隔 P95 比值超过 1.20 的轮次|3 / 5|0 / 5|
|所有轮最差 P95 比值（故障 / 对照）|1.258|1.138|
|各轮最大间隔的中位 / 全部最大（ms）|335.24 / 400.57|328.47 / 398.97|
|关闭耗时中位 / 最大（ms）|11.48 / 13.08|11.44 / 12.91|
|新代次值全部正确的轮次|5 / 5|5 / 5|

每对故障窗口 CPU 都减少，中位降幅按两侧中位数计算为 18.9%。第 2、5 对的最大间隔反而增加，不能声称延迟逐对改善。两侧均未出现 750 ms 空窗。记录中的 `cpu` 为 fault 与 baseline 两次进程快照计数之差，含测试桩，`rssPeak` 仅取四次快照最大，`slow` 依据日志三位小数的比值，`gapAlarm` 为达到三个采集周期的健康链路数。短测阶段为 1 / 4 / 4 / 3 秒，只用于筛选，不替代三轮 13 分钟强制门禁或现场验收。

轮询选择器单测对照旧实现及预热后的零分配；另运行每档五次微基准，交替全量和离散半量到期。500 点中位耗时 141,080 → 28,294 ns，196,608 → 15 B/op；5,000 点为 1,287,442 → 410,932 ns，1,966,080 → 2,100 B/op。剩余摊销字节含首轮工作区分配；这不是协议读取的耗时或系统分配总量。

## 复验

在两个版本分别从仓库根目录编译，输出到同一独立目录；按 AB、BA、AB、BA、AB 依次执行，每次单独保存详细日志。二进制在各自版本的 `internal/collector` 目录启动。微基准只在新版本运行，复用与旧算法对照均编入测试。

```sh
GOMAXPROCS=3 go test -c -trimpath -o "$OUT/poll-$arm" ./internal/collector
(cd internal/collector && GOMAXPROCS=3 MINISCADA_MIXED_SMOKE=short \
 MINISCADA_MIXED_LINKS=100 MINISCADA_MIXED_POINTS=50000 MINISCADA_MIXED_VARIANT=poll \
 "$OUT/poll-$arm" -test.run '^TestMixedProtocolIsolation$' -test.count=1 -test.timeout=3m -test.v)
GOMAXPROCS=3 go test ./internal/collector -run '^TestPollSchedule' \
 -bench '^BenchmarkPollSchedule$' -benchtime 300ms -count 5 -benchmem
```
