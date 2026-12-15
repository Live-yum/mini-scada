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
