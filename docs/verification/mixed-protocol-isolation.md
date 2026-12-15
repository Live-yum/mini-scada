# 混合协议隔离：M1-01 / M1-03

## 运行

本地临时 SQLite 配置，所有服务只绑定回环地址。只对采集器的 `Sync`、正常驱动、观察回调及 `Latest` 做断言，不使用真实凭据或设备。配置通过测试夹具直接写入隔离库，不经过点表导入、发现和发布；该结果不能证明导入容量、报警投递或历史入库。

```sh
export MINISCADA_MIXED_SMOKE=short
for variant in poll subscribe; do
  MINISCADA_MIXED_VARIANT="$variant" go test -count=3 -v ./internal/collector -run '^TestMixedProtocolIsolation$'
  MINISCADA_MIXED_VARIANT="$variant" go test -race -count=1 -v ./internal/collector -run '^TestMixedProtocolIsolation$'
done
MINISCADA_MIXED_LINKS=20 MINISCADA_MIXED_POINTS=5000 go test -count=1 -v ./internal/collector -run '^TestMixedProtocolIsolation$'
```

完整定时对照单轮约 13 分钟。使用独立性能环境，固定构建、协议组合、点数与机器负载；每轮独立保留日志。观察窗口不能替代恢复条件：启动和恢复均要求每个点有正确的新值。

```sh
MINISCADA_MIXED_SMOKE=full MINISCADA_MIXED_VARIANT=poll go test -count=3 -timeout=50m -v ./internal/collector -run '^TestMixedProtocolIsolation$'
```

- 默认 5 连接、500 点，轮询计划周期 250 ms。确定性点序和注入规则，不使用随机源。两条独立的 Modbus TCP 连接在对照期和恢复期均正常响应，故障期一路不应答任何请求，另一路每五个请求不应答一次。另三路为 OPC UA 轮询、HTTP JSON 和 Simulator；`subscribe` 切到 OPC UA 订阅、HTTP JSON 和 MQTT。超出五路的部分为独立 Simulator 连接。点数要能平均分配，每条不超过 1,000 点。
- OPC UA 订阅每阶段更换标记值并通知全部节点，MQTT 向一个主题以 250 ms 周期发布标记，并映射到多个已配置点。订阅验收看每个点是否收到当阶段标记，不把常量保活当作新采样。MQTT 为本地单会话协议桩，不代替完整 Broker 重启验证。
- 短测预热 1 秒后对照 4 秒、注入 4 秒、恢复后 3 秒；故障注入必须真实发生。持续失联必须出现非正常质量且处于重连状态；其余健康连接要求所有点有进展、不产生非正常观察，代次不能更换。关闭检查覆盖全部 worker，预算为最长 I/O 超时 2 秒加 2 秒。Linux 附进程 CPU 累计时钟滴答、RSS、描述符和 socket；关闭时模拟服务仍在，不能把值当作泄漏数。
- 每连接累计全部点的已接受观察数量和覆盖，对首点计算相邻 Good 接收时间间隔的最近秩 P50/P95；最长空窗包括全部点及窗口两端。没有可计算间隔时日志显示 0，不能解读为零延迟。仅完整模式（预热 1 分钟，对照 5 分钟，故障 5 分钟，恢复 2 分钟）用健康轮询首点 P95 比值 ≤1.20 和全点最大空窗 <3 周期作初筛。短测不稳定的分位数只记录，不作为承诺。
- `requests` 在 TCP/HTTP 是请求数，在 OPC UA 为模拟节点读取回调数，在 MQTT 为发布尝试数；`withheld` 是模拟端故意不回包的次数，不是驱动错误率。`reconnecting` 记录状态转入次数，不是重试次数。

## 第一批证据

基线 `a15aca3` 加本夹具，Linux amd64、Go 1.23.4。两种组合均在 5/500 各通过 3 轮短测及 1 轮竞态；10/500、5/1,000、20/5,000 均在两种组合分别通过一次短测。20/5,000 两组均在恢复后读到 5,000 个新值。5/500 非竞态短测中健康轮询首点 P95 比值为 0.968–1.068，最长全点空窗约 294 ms。共享主机、部分时段另有负载，只说明这几轮有进展。**故障连接本身并未达成公平性目标**：一次 4 秒间歇故障窗口内只有 86/100 个点出现 Good 观察。仍需单独验证共享网关、预算、公平性、RTU、凭据与网络异常，以及专用机容量和长稳。
