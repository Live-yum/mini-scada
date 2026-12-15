# M4 · 少一次运行态画布等待

## 判断依据

- 现有编辑器和运行画布已经用 Leafer，并已有视窗裁剪、世界矩阵、有序节点、图片作用域和增量补丁。不是从一张全量 SVG 迁移。SVG 可以保留为工具和可访问性覆盖层，不再平行维护一套生产场景解释器。
- 调度路径：经验证的点值 → [按帧合并](../../web/src/features/runtime/runtimeSampleFrames.ts) → Vue 模型 → [SceneCanvas](../../web/src/shared/scene/renderer/SceneCanvas.vue) → [Leafer 布局与绘制](https://github.com/leaferjs/docs/blob/293794792f64331967e6406d61bf27af851b05c0/en/guide/life/render.md)。旧路径在 Vue 与 Leafer 之间再次等待浏览器帧。现在仍同步累积模型、在本次 Vue 更新结束后提交一次；只在已挂载且没有待执行帧的运行画布中直接交给引擎。首次加载、设计态预览、资源和视口更新仍按原有帧调度，切版本和卸载不再写旧节点。网络验序、断线状态、历史与报警无改动。
- 保留[局部渲染](https://github.com/leaferjs/docs/blob/293794792f64331967e6406d61bf27af851b05c0/en/guide/advanced/partRender.md)。单点也可能跨越多个区域，不能由点数直接推断脏区面积。暂不把静态与动态对象全部重排到独立物理层：原有遮挡、透明填充及命中次序必须不变，DPR 2 的每张同尺寸缓存还会消耗额外像素。也不把所有场景数据复制给 Worker。
- 借鉴 [ThingsBoard 的符号与状态契约](https://thingsboard.io/docs/user-guide/scada-symbol-dev/) 和 [参数化模板](https://docs.inductiveautomation.com/docs/8.3/ignition-modules/vision/vision-templates) 的分离思路。此处只验证同一组态在好值、坏品质及恢复时的绑定输出；没有引入外部脚本、设备写操作或运行时模板继承。

## 两个独立包的测法

前后都使用锁定的 Leafer 2.3.5，分别打包真实 Vue 组件、发布模型、帧队列和渲染器。基线 `ace2e4b5f78858a7a475525135e358f10f6be31f`。对照只改提交时机，不改绘制开关。5,000 个矩形、500 个点，每点驱动 10 个矩形。每批改 1、50 或 500 点，轮换位置，走 false → bad/null → true，对每批读取 5,000 个中心像素和透明度，核实画布未被替换且卸载无残留。错误、外联、超帧、锁文件/浏览器/版本/包摘要变化、样本不足均拒收。

1. 先用 DPR 1、2 各做三态校验；计时仅用 DPR 1。每组 8 对，交替 A/B、B/A，每次使用独立页面，预热 6 次，正式 60 次。按最近秩取分位数；每档每边 480 个样本。调度门槛是正确像素的等待帧数中位数下降且不超过 2。
2. 从提交一批到读回正确像素，包含校验开销；不是物理显示器、网络或采集全链。独立工作流统一用 1440×900，输出夹具生成与校验函数的 SHA-256、逐帧 JS 堆采样峰值和最大耗时。这里的堆峰值不是进程总内存，不能证明长期内存稳定。运行时间会受浏览器帧周期和机器负载影响；独立看 P95、P99、坏品质、恢复及每对结果，不凭 CI 绿灯认定性能通过。
3. `SCADA_LEAFER_BASELINE_WEB` 指向可信的基线 web 目录。两端先确认相同锁，安装同一套依赖和 Chromium，命令如下，或运行[隔离工作流](../../.github/workflows/leafer-runtime-frames.yml)。

```sh
SCADA_PIXEL_CHECK=1 node web/scripts/bench-leafer-runtime-frames.mjs > smoke.jsonl
node web/scripts/bench-leafer-runtime-frames.mjs > pairs.jsonl
node web/scripts/summarize-leafer-runtime-frames.mjs smoke.jsonl pairs.jsonl
```

## 开发机结果（不是现场验收）

开发期用 1150×700 视口、1000×500 画布（未采堆；与后续工作流分开统计），Chromium 160.0.8195.19，Linux，2026-12-16（UTC+8）。首轮每档仅 120 次时，1/50/500 点 P95 分别为 61.6 → 40.6、81.9 → 51.9、56.0 → 62.2 ms。密集场景出现回退，因此不删首轮，也不混合不同长度的轮次；将所有档位统一扩大到 480 次：

| 变化点 | 正确像素 P95（ms） | P99（ms） | 坏品质 P95（ms） | 恢复 P95（ms） | 逐对 P95 改善 |
|---:|---:|---:|---:|---:|---:|
| 1 | 52.0 → 36.5 | 94.4 → 59.9 | 51.2 → 37.2 | 52.4 → 34.2 | 8/8 |
| 50 | 54.3 → 37.6 | 61.7 → 53.7 | 53.2 → 39.9 | 55.3 → 37.1 | 8/8 |
| 500 | 59.4 → 48.7 | 95.0 → 103.6 | 55.1 → 51.3 | 65.2 → 48.7 | 7/8 |

三档等待帧中位数均为 3 → 2。密集档 P99 仍有回退，不能宣称尾延迟全面改善；需独立复测。另做隔离 10 页 × 300 点、90 秒真实 Chromium 短测，覆盖 3,000 点，27 万次点像素确认，采集至读回 P95 上界 141 ms。停采到占位、重启到恢复、浏览器离线到占位、恢复联网到复色分别为 169、162、110、151 ms。不是 1/8/24 小时长稳结论。
