# 十个隔离画面的持续观测

[演练](../../web/e2e/specs/runtime-3000-browser-rehearsal.spec.ts)复用 MS-015：本地新建的临时服务、十个独立只读浏览器上下文、每页 300 个色块，仿真每秒变值。只允许测试目录和回环服务；不要将令牌、浏览器跟踪、临时数据库或原始服务日志用作公开附件。

**默认短测不变。** 配置 `SCADA_BROWSER_REHEARSAL=1` 后，原 `SCADA_BROWSER_REHEARSAL_SECONDS` 仍限 12–120 秒。只有另外设置 `SCADA_BROWSER_SOAK` 才会切换到持续观测：`check` 是 3 × 30 秒接线自检，`1h`、`8h`、`24h` 对应 60、480、1,440 个一分钟窗口。不得将多个短测相加当作长稳。

## 复验

在已按项目要求准备 Go、Node、锁文件依赖与 Chromium 的独立检出中，从仓库根目录运行；每次使用新的空目录。长档使用有足够运行时间、内存与磁盘的专用机器，勿与其他性能实验并跑。

```sh
out="$(mktemp -d)"
(cd web && npm ci && npm run build:prod)
go build -trimpath -o "$out/mini-scada" ./cmd/server
export SCADA_BROWSER_REHEARSAL=1 SCADA_BROWSER_SOAK=check
export SCADA_VERIFICATION_BINARY="$out/mini-scada"
export SCADA_BROWSER_REHEARSAL_OUTPUT="$out/soak.json"
(cd web && npm run e2e -- --project=chromium e2e/specs/runtime-3000-browser-rehearsal.spec.ts)
```

同仓 PR 变更运行视图、共享渲染、共享实时数据、锁文件、本探针或工作流时跑 90 秒自检。在该 PR 明确加 `runtime-soak-1h` 标签或手动触发[独立工作流](../../.github/workflows/runtime-browser-endurance.yml)跑一小时。该任务先对同一二进制执行独立三轮 30 秒和一轮 120 秒，再重建临时服务开始连续计时。准备及四轮短测不计入一小时，四份恢复记录分别保存。长档分享凭据按整小时数加一小时申请，以覆盖准备和重连；结尾用临时合成管理员重新登录，未改服务器会话、令牌上限或生产策略。

## 判读

- 每窗重置覆盖位图，必须逐页覆盖 300 个正确像素、十页在线且各有一个已连接运行 WS。检查非预期点、无效时钟、延迟桶溢出、未捕获页面错误、画布和堆采样。任何窗口缺口保留到 `soak.json.progress.jsonl` 后报错。不能用累计覆盖掩盖半程停采。
- 每个页面的累计直方图按毫秒向上取整，到窗口末才计算与上一个窗口的差并传回非零桶。按十页真实样本数合并再取最近秩 P95、P99、最大值（毫秒上界），而不是对十个百分位求平均。每窗样本数必须等于累计绘制增量；总报告包括最后一个检查点到停止探针间的尾部样本。窗口覆盖位图、逐窗直方图和整轮累计值分别判读，跨窗口延迟按实际读到像素的窗口归档。时间从本机服务接收值到浏览器读到正确色块，包含读回开销，不是外部设备采样到显示器发光的延迟。
- 记录自动 GC 下的 JS 堆、DOM 节点、监听器、画布数量、挂起项；另记累计坏质量、替代、绘制和异常计数。只在每窗末读取 CDP 聚合值，不强制 GC，不以浏览器的时钟修改服务端时间。每次服务启动和工具版本应单独留档。
- 所有窗口后仍要通过十页停采至占位、恢复至正常像素、浏览器离线至占位、重新联网至正常像素四步。只有成功才生成 `soak.json`。检查首末稳定窗口的堆中位数与残留对象趋势；增长超过 10% 或持续增长需分析保留链，而非只看工作流状态。启动、预热、恢复不计入目标时长。
- 这不是含真实设备、IoTDB、混合协议和报警风暴的联合长稳；CDP 聚合也不能替代 GPU、进程 RSS、服务端句柄或人工现场观察。8/24 小时必须各自实际完成后再登记。

## 核对完整性

本版在每次长档运行中生成一个新的随机 `runId`，写入每个窗口和最终报告。使用本版格式的独立副本在运行后执行：

```sh
python3 -m unittest discover -s scripts -p test_runtime_endurance.py
python3 scripts/verify_runtime_endurance.py "$SCADA_BROWSER_SOAK" "$SCADA_BROWSER_REHEARSAL_OUTPUT"
```

[校验器](../../scripts/verify_runtime_endurance.py)核对同一轮的窗口编号、累计时间与绘制量、覆盖、各页与总量、P95/P99/最大值顺序、四项恢复及稳定窗口中位数。失去任一窗口、混入另一进程、只剩进度文件或缺少最终恢复报告不能通过。运行 ID 用于检测意外混合，不是签名或防伪证明；历史格式不自动补 ID。单元测试中的模拟 8/24 小时记录仅用于校验器测试。

[托管作业时长上限](https://docs.github.com/en/actions/reference/limits)不足以覆盖单次 8/24 小时，不能拆成短任务相加。本地临时环境两次试跑分别保留 13 和 2 个一分钟窗口，均因环境终止而没有最终恢复报告；不登记为长稳通过。请在能无休眠持续运行的独立测试机上分别设置 `SCADA_BROWSER_SOAK=8h` 或 `SCADA_BROWSER_SOAK=24h`，每次新建输出目录，保留最后状态和进度文件。先用 `check` 验证环境，保留该轮独立结果，换新目录再运行长档；不可重用同一服务。无需使用正式部署凭据或连接外部数据源。
