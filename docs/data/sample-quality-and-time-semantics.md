# 样本质量、时间与重放

同一条输入可以合理地产生不同结果。实时值回答“现在能否展示”，报警回答“有无足够证据转换”，历史回答“按策略留下了哪一条”。三者不能互相推断。

| 投影 | 判定依据与边界 |
| --- | --- |
| 驱动 → 采集 | 仅当前代次可发布。数值 0 和布尔 false 均为合法值，不能用真假性判断缺测。 |
| 最新值缓存 | 同代次的晚到数据不得覆盖较新且仍有效的当前值；过期后按 `applyLatestLocked` 重建。进程内 Revision 不作为跨重启事件号。 |
| HTTP 和 WS | good 保值；uncertain 可携带有效标量；bad、stale、unknown 不能伪造当前数值。接收时间按含时区的 RFC3339Nano 文本处理。WS 序号和水位按流校验，重连后不能当作账本续页游标。 |
| 报警观察 | [入口](../../internal/transport/alarm_runtime.go)使用服务端 ReceivedTime。普通阈值只接受合格的 Good 值。重复、倒序不推进，坏质量可打断待触发窗口，不能恢复已激活报警。过期和链路用[独立判据](../alarm-evaluation.md)。 |
| 事件账本 | 观察时间按纳秒存储。规则 ID + sequence 标识事件，规则 ID + activationSequence 标识一次激活。接口序号为十进制字符串。确认 A 不等于恢复 A，也不能确认 B。 |
| 历史采样 | ReceivedMS 单独保留；质量允许保值且源时间可用时取源毫秒作 TimeMS，否则回退接收毫秒。历史不承诺与实时缓存条数相同，不能从历史推导 lastGoodTime。 |
| SQLite Outbox | 超过字节上限拒绝并累计 dropped_full；不能推进被拒样本的变化基线。远端写入与本地确认不原子，重试可再次发送同一条。 |
| 同毫秒分组 | 同一点同索引毫秒按批内输入顺序保留末值，跨批仍以实际写入顺序为准。不能把物理时间戳当成唯一事件 ID，也不能宣称端到端只投递一次。 |

## 如何复验

```sh
go test -count=1 ./internal/transport -run 'TestSampleContractAcrossRuntimeAlarmsAndOutbox|TestRuntimeObjectAlarmsScopedToPublishedObjectAndCurrentActivation'
go test -race -count=20 ./internal/transport -run '^TestAlarmAcknowledgementAcrossTwoHTTPSessions$'
go test -race -count=1 ./internal/historian -run 'TestHistoryByteLimitDoesNotConsumeRejectedChange|TestSameMillisecondAcrossBatchesAfterFailedAcknowledgement'
```

[两个管理会话](../../internal/transport/alarm_concurrent_ack_test.go)竞争同一次确认，故障触发器验证回滚，再忽略一次成功响应并重试。这里模拟丢失响应，不模拟真实网络分区。[历史测试](../../internal/historian/byte_limit_replay_test.go)用 SQLite 和生产分组算法，在替身写入端观察 1、2、1、2、3 的投递顺序，最后读到值 0。不能据此断言真实 IoTDB 故障恢复或不同写入端的冲突策略。

历史事件队列与报警调度器分别有界。历史停写不应让实时路径等待远端；报警观察丢失要打断延时连续性。停机或缓冲满时，持久化前有丢失窗口。排查时保留队列、死信和账本，查看排队、拒绝、失败及最老积压；禁止清库来消除失败。逐协议断流、完整时钟异常矩阵及现场长稳仍须独立验收。

## 报警队列、处理耗时与过载

管理端 `GET /api/v1/settings` 和「运行状态」读取一个进程级窗口。每个 Dispatcher 只保留最近 256 条**处理完成的观察**，不按点或用户分配指标，不保存读数、凭据、时间戳或规则 ID。入队前在队列锁内取单调时钟，出队时分段；处理包含间断标记清理、事务及重试，直至成功，未必产生事件。队满拒绝只增加拒绝计数，未完成项不进入耗时窗口。服务停止或重启后窗口清空。

分别对三组原始耗时从小到大取第 `ceil(0.95 × n)` 个，向上取整至微秒，另报总耗时最大值。不相加各段的 P95。采集侧不排序，读取诊断时才复制窗口并在独立锁之外排序。窗口为空时 `samples=0`，UI 不展示虚假的零延迟。排查故障时还应查看排队、拒绝与失败数：长期阻塞中的任务不会拉高最近成功样本的统计。

[过载用例](../../internal/alarm/dispatch_storm_test.go)先填满 1,024 个位置，8 个生产者同时送入 4,096 条低值。逐条比对已接纳的提交时间，拒绝低值不能虚假恢复已确认的报警，缺口后待触发窗口从新证据重新计算，再重放晚到、同刻冲突、Bad 和 Stale，核对两条规则的事件身份与时间。该测试冻结消费者以精确控制边界，**不是**真实流量的吞吐结论。复验：

```sh
go test -race -count=1 -v ./internal/alarm -run '^Test(DispatcherStorm|DispatchTiming)'
go test -run '^$' -bench '^BenchmarkRecordDispatchDuration$' -benchmem ./internal/alarm
```

微基准仅覆盖固定窗口写入，不包括入队、取时、SQLite 或页面请求；不能用它代替端到端压测。

## 历史链路分段观测（M5-04）

复用管理会话的 `GET /api/v1/settings` 与状态面板，不增加轮询、请求、持久化字段或单点标签。关闭的模块允许缺省；旧响应不生成虚假的零值。新响应的各段独立保留最近 256 项，按最近秩取 P95，向上取整到微秒。只在读诊断时复制窗口并在锁外排序。每个窗口返回 `samples/window/p95Us/maxUs`；样本数为 0 时忽略耗时。重启清空。

|历史状态字段|统计单位及边界|
|---|---|
|`eventQueue.timing.sourceToReceive`|每条出队事件：接收毫秒减来源毫秒，限已标记来源、正的来源时间、非负且可表示的差值。时钟不同步也会造成差值，不代表纯网络延迟。其余仅累计 `sourceSkipped`，不将缺失视为零|
|`eventQueue.timing.wait`|每条出队事件：发布尝试前的单调时钟至收集批次完毕，含组批；不含其后等待代次屏障的时间。按进入消费的事件计，随后判为旧代次或乱序的仍计，队满拒绝不计|
|`eventQueue.timing.sampler`|每次含有效请求的消费批次：调用采样器至处理返回值结束，包含采样策略与可能的本地事务；不含上述排队时间|
|`outboxTiming.sink`|每次有正常行的刷新尝试，包含获取写入端及可能的剔除坏行后重试；远端失败仍计一次，未到达确认阶段不计确认|
|`outboxTiming.ack`|每次开始本地确认事务至返回，包括回滚、批次窗口释放及纯死信确认；空队列轮询两段都不计|

绝不相加分段 P95。失败尝试也入窗，尚未完成的操作不入窗；同时检查队列深度、最老时间、丢弃、最近失败和死信。源时差与采集至像素的浏览器测量不是同一组样本，不能由此推断端到端延迟。报警处理见上节。在事件生产路径只增加一个单调时钟偏移（每个队列槽 8 字节，65,536 槽额外约 512 KiB）；消费批次统一更新窗口，不为每个测点分配统计对象。微基准包含取时与事件窗口记录，不含 SQLite、写入端或网络。

```sh
go test -race -count=1 ./internal/historian -run 'Timing'
go test -count=1 ./internal/transport -run '^TestHistoryStageTimingIsAdminOnlyAndBounded$'
go test -run '^$' -bench '^BenchmarkHistoryStageTiming$' -benchmem -benchtime=10000x ./internal/historian
```
