# OPC UA 订阅的独立重连窗口

适用范围：仅采集端 OPC UA 监视订阅。轮询、凭据、TLS、状态与值的语义不变。此前同一 worker 存活期间，每次订阅返回后等待翻倍，即使已恢复长期稳定读取，下一次故障仍会继承旧的退避档位，最长等待 30 秒。

- 一个 worker 一个状态，重试继续使用原有单个可取消计时器，不新开后台任务。连续未完成核验时，等待范围依次为 1–1.25、2–2.5、4–5、8–10、16–20、24–30 秒，最后一档仍有随机差异。首轮可能较原先延长 250 ms，避免多个连接同步重试；30 秒是重试等待上限，不是连接恢复的总时限。
- 只有一次周期只读核验按顺序走完全部监视项，才重置旧的失败档位。一次连接、初始通知、仅部分读取不能重置。核验成功说明会话完成读请求，不会把坏点的质量提为正常。驱动在返回前等待核验协程退出，不跨会话拼接部分结果。
- [确定性边界](../../internal/collector/opc_subscription_retry_test.go)检查随机值必须位于指定区间、跨会话的 900 + 100 项不能充当完整读取、1,000 项完整核验及单点核验后回到第一档。另以[本机只读服务器](../../internal/collector/opcua_subscription_freshness_integration_test.go)连续三次停止并切换命名空间索引再启动，核对同一工作代次、失联清值、恢复新值和最后正常时间。实际耗时包括重建会话和首个读数，不用于反推计时器精确值。

```sh
go test -race -count=1 -v -timeout=3m ./internal/collector -run '^Test(OPCSessionRetry|OPCUARepeatedVerifiedRecoveries|OPCUASubscriptionLinkLoss)'
```

这不等同于 DNS、证书迁移或现场 OPC UA 服务器的长稳验收。若需回退，撤销本项调度和测试，不改变任何设备配置或持久化数据。
