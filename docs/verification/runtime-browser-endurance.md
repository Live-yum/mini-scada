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

同仓 PR 变更探针或工作流时跑自检。在该 PR 明确加 `runtime-soak-1h` 标签或手动触发[独立工作流](../../.github/workflows/runtime-browser-endurance.yml)跑一小时。长档分享凭据按整小时数加一小时申请，以覆盖准备和重连；结尾用临时合成管理员重新登录，未改服务器会话、令牌上限或生产策略。

## 判读

- 每窗重置覆盖位图，必须逐页覆盖 300 个正确像素、十页在线且各有一个已连接运行 WS。检查非预期点、无效时钟、延迟桶溢出、未捕获页面错误、画布和堆采样。任何窗口缺口保留到 `soak.json.progress.jsonl` 后报错。不能用累计覆盖掩盖半程停采。
- 记录自动 GC 下的 JS 堆、DOM 节点、监听器、画布数量、挂起项；另记累计坏质量、替代、绘制和异常计数。只在每窗末读取 CDP 聚合值，不强制 GC，不以浏览器的时钟修改服务端时间。每次服务启动和工具版本应单独留档。
- 所有窗口后仍要通过十页停采至占位、恢复至正常像素、浏览器离线至占位、重新联网至正常像素四步。只有成功才生成 `soak.json`。检查首末稳定窗口的堆中位数与残留对象趋势；增长超过 10% 或持续增长需分析保留链，而非只看工作流状态。启动、预热、恢复不计入目标时长。
- 这不是含真实设备、IoTDB、混合协议和报警风暴的联合长稳；CDP 聚合也不能替代 GPU、进程 RSS、服务端句柄或人工现场观察。8/24 小时必须各自实际完成后再登记。
