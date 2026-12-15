# M4 · Leafer 2.3.4 / 2.3.5 交替测量

**历史测量结论：当时保留 2.3.4。** 后续按最新稳定版策略升级，见[版本与回归约束](../verification/leafer-build.md)。 大场景从 WS 收到至探针像素的 P95 仅下降 0.5 ms（65.9 → 65.4 ms，约 0.8%），远小于 10% 初筛目标和单轮波动。样本总年龄 P95 由 136.8 ms 上升至 163.8 ms（约 +19.7%），超过相邻指标 5% 的容许回退。WS 之前的 P95 也从 72.4 上升至 100.2 ms；这不是渲染器单独造成回退的证据。两段分位数不能相加代替逐样本总时延。

[逐轮结果及 400 次观测](results/2026-12-15-leafer-pairs.jsonl) · [依赖、构建与分位数组](results/2026-12-15-leafer-summary.json) · [工作包](../engineering/optimization-roadmap.md#leafer)

## 对照和口径

- 应用代码均取 d805ffb。A 保留锁定版本，B 在独立副本精确锁定 2.3.5；两边应用同一份[测量规格](../../web/e2e/specs/runtime-engineering-baseline.spec.ts)。revision 是共同的源码基点，锁文件与测量规格哈希另记，不能当作 B 的完整源码哈希。
- 共享 Linux amd64 / Xeon Platinum 8573C，Go 1.23.4、GOMAXPROCS=3、Node 24.24.0、npm 11.21.3，Chromium 160.0.8195.19 无头、1440×900、DPR 1，同机、同启动设置。每对独立进程串行执行，顺序 AB / BA / AB / BA / AB。每次先小场景后大场景，每档预热 3 次、记录 20 次。每版本每档各 100 次，未出现页面异常、意外失败请求、无效时钟或待显示值被覆盖。
- 真实本机 API、仿真、HTTP、WS、Canvas。只比对一个已知矩形颜色变更，不等价于全部对象显示完成或物理屏幕扫描。fixtureSHA256 将服务生成的点 ID 按固定次序替换为稳定别名后计算，同档所有轮次必须相同。详细模式每 250 ms 从 CDP 读取 JS 堆，另计前后时点，无主动 GC；观测最大值不是进程、GPU 或全时段峰值。
- 下表三元组依次是 P50 / P95 / 最大值，单位 ms，合并同档 100 个原始事件后按最近秩计算。启动时间为从打开到画布可见且连接 live 的 5 次中位；不是可交互时间。长任务为已观察到的总次数。分轮另含首个动态像素、启动、帧间隔、渲染线程任务耗时、堆和节点数。

| 图元×点×周期 / 版本 | 启动 | 采集接收→浏览器 | 浏览器→像素 | 样本总年龄 | 最大 JS 堆采样 MiB | 长任务 |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| 1000x200x1000/2.3.4 | 378 | 88.7 / 100.8 / 105.5 | 57.4 / 65.8 / 67.9 | 140.4 / 164.3 / 167.9 | 11.05 | 0 |
| 1000x200x1000/2.3.5 | 417 | 80.4 / 102.2 / 109.1 | 52.5 / 65.5 / 76.7 | 136.5 / 165.4 / 168.3 | 11.00 | 0 |
| 5000x500x500/2.3.4 | 1025 | 61.7 / 72.4 / 131.5 | 54.6 / 65.9 / 129.1 | 118 / 136.8 / 186.1 | 28.97 | 1 |
| 5000x500x500/2.3.5 | 1072 | 47.3 / 100.2 / 103.3 | 57.5 / 65.4 / 90.4 | 104.9 / 163.8 / 189.6 | 27.46 | 0 |

大档各轮浏览器→像素 P95：A 为 64.3 / 65.7 / 66.3 / 54.8 / 65.9，B 为 59 / 69.6 / 55.3 / 57 / 64.1 ms，方向不一致。继续追查应用层数据整理、视口和调度，不以一次最快成绩更换依赖。此处没有证明描边、命中、拖动、文本、图像、所有引擎功能、双浏览器及离线发行全面等价；没有启动引擎替换或承诺现场性能。

## 不把应用问题误判为引擎差异

在两个副本上运行同一组选定的 35 个 Chromium 编辑与运行用例，均为 33 过、2 败，失败项完全相同：

1. 选区含锁定对象时，原来拒绝了拖动，却因为不可拖动节点不会收到拖动回调，缺失明确反馈。现沿用已有的可移动性结果，只在主指针越过手势阈值后提示一次。按下、微动和加选不触发错误提示，没有增加图元扫描，也不写撤销历史。
2. 内联文字用例把带留白的窗口光栅错当成完整画布，首个文字双击实际落到负坐标。改以文档尺寸框换算，保留锁定拒绝、取消、输入法组合回车与保存后样式和变换不变的断言。

保留 2.3.4 后重做前端和内嵌服务构建：本地 Chromium 35/35，另外 3 个聚焦用例各重复 3 次均通过。将这些规格同时加入 Chromium 与 Edge 检查。性能测量在修正前完成；本次没有在 2.3.5 上采用后再回退，也没有以编辑器修正后的测试冒充升级通过。

## 依赖与复跑

候选来源：[上游发布](https://github.com/leaferjs/leafer-ui/releases/tag/v2.3.5)。两个依赖树仅 49 个 Leafer 相关包的锁记录变化，各自版本统一、无嵌套重复，包元数据均标 MIT，锁中包含 SHA-512 完整性值。主包候选完整性与 npm 元数据一致。两边均完成干净安装、生产构建和嵌入式服务构建。28 个 JS 文件合计 2,588,725 → 2,588,821 字节，逐文件 gzip 后合计 869,205 → 869,254 字节（级别 9）；完整 dist 文件 3,993,462 → 3,993,558 字节。信息仅覆盖本次变更包，不等于合规或依赖风险放行。

在两个独立的 d805ffb 工作树中放入相同测量规格。先记录环境、原始清单与锁；只在 B 的 web 目录检查并更新候选：

```sh
npm view leafer-ui@2.3.5 version license dist.integrity --json
npm install --package-lock-only --save-exact --ignore-scripts --no-audit --no-fund leafer-ui@2.3.5
git diff -- package.json package-lock.json
```

两个副本各自在仓库根目录构建一次，随后以已安装的对应 Chromium 执行每轮。每次换新文件，等待当前进程退出再换另一副本。

```sh
export GOMAXPROCS=3
mkdir -p verification
(cd web && npm ci --ignore-scripts --no-audit --no-fund && npm ls leafer-ui @leafer/core @leafer-ui/core --all && npm run build:prod)
go build -buildvcs=false -trimpath -o verification/mini-scada ./cmd/server
export SCADA_VERIFICATION_BINARY="$PWD/verification/mini-scada"
export SCADA_RUN_RUNTIME_BASELINE=1 SCADA_BASELINE_SAMPLES=20 SCADA_BASELINE_DETAILS=1
export SCADA_BASELINE_SCENARIOS=1000x200x1000,5000x500x500
export SCADA_BASELINE_REVISION="$(git rev-parse HEAD)"
export SCADA_BASELINE_EVIDENCE="$PWD/verification/ms-1.jsonl"
test ! -e "$SCADA_BASELINE_EVIDENCE" && (cd web && npx playwright test -c e2e/playwright.config.ts --project=chromium e2e/specs/runtime-engineering-baseline.spec.ts)
```

未开启详细模式时保持原测量等待路径，默认 10 次，允许显式设置 10–30 的整数。详细模式有额外观测开销，不与旧默认口径直接相减。原始运行结果按执行顺序增加 pair 和 engine 字段。主线没有修改依赖，回退仅需撤销本次测量、结果和文档。
