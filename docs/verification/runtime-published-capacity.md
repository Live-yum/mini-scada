# M4：真实发布容量检查

沿用 [MS-001](../../web/e2e/specs/runtime-engineering-baseline.spec.ts) 的同一隔离服务、真实 CSV 预检提交、仿真采集、草稿、发布、只读 WebSocket 和浏览器画布。默认仍是原 12 档；仅打开 `SCADA_BASELINE_CAPACITY=1` 后额外执行：

|档位|静态矩形|动态矩形 / 不同测点|四顶点折线|合计|
|---|---:|---:|---:|---:|
|S|1,000|100|50|1,150|
|合法上限|8,800|1,000|200|10,000|

所有点按 500 ms 变化，两档的每个动态矩形分别绑定一个测点。额外统计至少有一次有效消息的不同点，必须全覆盖。每档预热 3 次，收集 10 次有效颜色变化；计时结束后按 1.25 和 1.0 两个比例核对画布宽度、标记像素和连接状态。记录包含版本条件的完整 JSON 请求字节、保存、发布、冷开、采集至首个像素及后续时长分布。场景摘要对服务生成的 ID 使用稳定别名。探针不修改生产代码。

[独立工作流](../../.github/workflows/runtime-published-capacity.yml) 编译同一提交的前端和嵌入服务。执行结束须有 14 份唯一记录，页面异常、资源请求失败、无效时钟均为 0。查看每档的 `pendingSuperseded`、长任务、采样堆上界及原始观测；堆上界指已取样值的最大值，不是进程峰值。以探针像素计时，不把全点收包误作全像素核验。这是功能与短时基线，十次观测的 P95 等于样本最大值，不据此批准容量、长稳或升级引擎。

复验时独立准备工作流中的生产构建和 Chromium，在 `web` 下执行；不得指向现场服务。只跑两档可附加 `SCADA_BASELINE_SCENARIOS=1150x100x500,10000x1000x500`，局部结果不能代替完整矩阵。

```sh
export SCADA_VERIFICATION_BINARY="$OUT/mini-scada"
export SCADA_RUN_RUNTIME_BASELINE=1 SCADA_BASELINE_DETAILS=1 SCADA_BASELINE_CAPACITY=1
export SCADA_BASELINE_EVIDENCE="$OUT/fresh-result.jsonl"
export SCADA_BASELINE_REVISION="$(git rev-parse HEAD)"
npm run e2e -- --project=chromium e2e/specs/runtime-engineering-baseline.spec.ts
```
