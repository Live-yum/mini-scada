# 同一网关的超时、重试与公平性

同一批到期寄存器按单元、区域和地址稳定排列。Modbus TCP 的 SDK 请求超时时先探测后续块，再按原顺序处理延后项。明确的非法地址响应不是超时，仍按原逻辑回退。RTU、位区及连接建立错误不采用新的延后策略。取消和代次检查仍然生效。

- 多点块：只重试原块一次，再次失败才逐点读取；连续三次失败停止该块剩余的单读并发布非正常质量。一次丢包不会直接展开为大量单读。
- 单点块：原有逐点回退本身就是一次重试，移到其他探测之后，不引入第三次请求。两个单元的最小序列由 1、1、2 变为 1、2、1。
- 同一扫描有匹配响应就保留网关可达证据，不能用一个单元失联否定整个网关。

## 来源与验证

合并验证同库[块重试 #14](https://github.com/Live-yum/mini-scada/pull/14)、[多点块延后 #16](https://github.com/Live-yum/mini-scada/pull/16) 和[旧设备回归 #17](https://github.com/Live-yum/mini-scada/pull/17) 的净改动，另加原组合仍会失败的单点复现与修正。[共享网关 #15](https://github.com/Live-yum/mini-scada/pull/15) 是对照，不能再把同名测试重复合入。

```sh
go test -race -count=20 -v ./internal/collector -run 'TestModbusTCPSingletonTimeout|TestModbusTCPBadAddressIsNotLinkLoss|TestModbusBlockFailureFallsBackPerPoint'
go test -race -count=3 -v ./internal/collector -run 'TestModbusTCP(BlockTimeout|ScanBudget|Gateway)'
go test -race -count=1 ./internal/collector ./drivers/modbus
for variant in poll subscribe; do
  MINISCADA_MIXED_SMOKE=short MINISCADA_MIXED_VARIANT="$variant" go test -count=3 -v ./internal/collector -run '^TestMixedProtocolIsolation$'
done
```

- 旧组合在单点用例的第 2 个请求仍读第 1 单元。修正后与非法地址、逐点回退共同在竞态检测下各通过 20 轮，采集器与 Modbus 驱动整包竞态检测通过。
- 4 个沉默块、每次超时 80 ms：三轮竞态检测中正常单元首次有效样本约 333–338 ms。末尾只答单读的单元约 1.79–1.80 秒才首次正常，相邻两次 Good 之间未观察到 Stale。两沉默块用例则断言健康单元前仅两个块探测、没有单读。
- 共享 Linux 测试机，5 连接、500 点、250 ms 周期、150 ms 请求超时。间歇连接每五个请求丢一个响应：原主线轮询短测 3 次，该连接最长空窗为 2.01–3.24 秒；候选轮询 3 次为 402–430 ms，订阅组合 3 次为 402–412 ms。每次故障窗约 4 秒，候选该连接的 100 个点均收到正常观测。其他回环服务按[隔离测试](mixed-protocol-isolation.md)另行核对。不同轮次主机负载不同，短测不能替代三轮长测。

## 限制和回退

本变更改善首读和间歇丢包，**没有提供整轮硬上限**。持续不响应的多点块可能比原策略多付一次请求超时。直接固定在 500 ms 截断会饿死末尾旧设备。引入预算前要同时核对取消、后段单读、坏地址邻点、旧代次拒绝和全部恢复。回退时撤销本次完整调度改动并复跑相同序列，不涉及数据库或协议配置。

## 后续增量：已验证的单元，重复成片超时

只在一次完整的 Modbus TCP 扫描中，全部配置点本次都到期、都能合并读、只有一个 unit/area，且此前同一代 worker 已证明这个计划能首轮全部成功，才考虑节省单点回退。至少 3 个多点块同时遇到请求超时才启用：

1. 仍按顺序访问全部块，各超时块仍保留一次重试。多点块再超时时直接逐点发布 Bad/null，不伪造正常，不保留旧值。**只节约第二次请求超时后的单点回退，不减少首次覆盖或合并块重试。**
2. 最多连续缩短两次；接下来必须允许原单读策略。只要单点回退读到了值，立即解除缩短策略，直到完整的合并首读再次成功。新 worker 不继承经验。显式非法地址响应仍按原逻辑逐点隔离。即使发生多次超时，同轮有任一匹配响应仍算端点可达。
3. 未验证的设备、单块异常、部分到期、位区、多个单元或区域、RTU 不启用。能力突变为只答单读可能延后至第三轮探测。全部不答时，符合条件的轮次从每个多点块最多 5 个交换降为 2 个；完整兼容探测仍保留。这不是任意点数、任意网关下固定毫秒的整连接硬截止时间。

在 5 块 × 每块 3 点、40 ms 请求超时的回环反例中，首块仍回答、其余 4 块沉默。原实现发 21 次请求，约 825 ms；新实现发 9 次，约 324 ms。完全沉默的下一轮 10 次、约 404 ms，状态转为重连；临时变为只答单读时完整回退得到所有 15 个值。新用例竞态检测重复 3 次，跨窗轮分别约 331 / 325 / 325 ms；共享网关、末尾旧设备、单点超时、坏地址和整包竞态回归通过。

[100 连接、50,000 点五轮短测](../performance/results/2026-12-15-collector-budget.json)沿用[前次设置](../performance/collector-efficiency.md)。5 轮均在 4 秒故障窗观测到重连，全部恢复 50,000 点；第 2 轮跨窗仍有 72 次 Good，未用早先响应掩盖下一轮的持续离线。健康连接均无非正常样本或达到 750 ms 的空窗。**第 5 轮有一条模拟器连接超出 1.20 初筛线**，首点 P95 252.68 → 308.37 ms，比值 1.220，最差空窗 367.69 ms。短窗每条连接仅约 15 个首点间隔，不能宣布大档达标或归因于某项调度修改。专机长窗及非模拟器主导组合仍需复跑。

```sh
go test -race -count=3 -timeout=3m -v ./internal/collector -run '^TestModbusTCP(RepeatedSilence|ScanBudget|Gateway|Singleton|BlockTimeout|BadAddress)'
go test -race -count=1 -timeout=5m ./internal/collector ./drivers/modbus
```

回退仅撤销本节对应的 worker 私有判据和缩短策略，恢复所有超时块的原有单点回退，不更改连接配置、点表或历史。
