# 100 条连接、50,000 点全时窗轮询隔离

[工作流](../../.github/workflows/mixed-poll-full.yml)只在手动运行或同库 PR 改动这个工作流时启动。独立的三台 GitHub 托管 Linux 虚拟机各跑一轮，任何一轮失败不取消其他轮。每轮为 1 分钟预热、5 分钟健康对照、5 分钟注入和 2 分钟恢复；程序启动、编译及等待新值不计入窗口。不是三条并发命令在同一台机器上争用 CPU，也不是 39 分钟单进程长稳。

使用[混合夹具](mixed-protocol-isolation.md)中的 `poll` 组合，不引入外部设备。两条 Modbus TCP 分别持续和间歇不答；其余 98 条为 OPC UA 轮询、HTTP 和 96 条模拟器，各 500 点，计划间隔均为 250 ms。此处不能推出 100 台物理设备、订阅、真实串口或完整应用容量。

## 判定

- 对照和恢复须逐点有进展；故障窗健康链路全部点有正常读数、无非正常值。必须实际触发两路故障并进入预期重连状态。初始和恢复时均核实 50,000 个正确的新值。
- 对每条健康链路，以首点相邻正常采样间隔计算 P95，故障 / 对照不超过 1.20。最长空窗取该链路所有点及窗口两端，必须小于 750 ms。Go 检查原始精度，日志比值只保留三位小数。所有工作协程须在 4 秒内关闭。
- 另查 100 条链路在三段的覆盖记录、98 份唯一的比值、首末新值和实际测试通过标记，防止选择器失效。三轮分别结论，不用平均值掩盖单条越线。
- 每轮工件含实际检出提交、Go 和 CPU 信息、二进制与夹具摘要、测试日志。日志分段记录 CPU、堆、RSS、goroutine、文件描述符和套接字快照。峰值取样不等同于真实进程峰值。关闭采集器时同进程的测试服务器尚在，不能把剩余套接字直接视为泄漏。

## 复现

在 Linux 上使用 Go 1.23.4，于项目根目录逐轮执行，下列命令只针对一次运行：

```sh
GOMAXPROCS=3 MINISCADA_MIXED_SMOKE=full MINISCADA_MIXED_VARIANT=poll \
 MINISCADA_MIXED_LINKS=100 MINISCADA_MIXED_POINTS=50000 \
 go test -trimpath -count=1 -timeout=18m -v ./internal/collector -run '^TestMixedProtocolIsolation$'
```

短窗回归另见[轮询调度对照](../performance/poll-scheduling.md)。区分原始版本和复用调度后的数据，也不要把托管虚拟机当成受控的独占物理机。
