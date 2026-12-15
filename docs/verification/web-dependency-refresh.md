# 前端锁与工具链升级：2026-12-16

范围：Mini SCADA 的 `web/package-lock.json`。Node 固定 **24.24.0 LTS**、npm **11.21.3**；其余支持的 Node 分支与 Vitest 5 的 `engines` 一致。Go 和可选 Turso 库不在此工作包更换。此页记载版本和验证，不收录漏洞复现步骤。

|包|新版本|作用|
|---|---|---|
|Vue|3.5.47|同步 Vue 子包，包括 [server-renderer 修订](https://github.com/advisories/GHSA-g2v6-rqmx-r4w6)；本应用浏览器端用 `createApp`，不把源码清单中的 SSR 包自动视为提供 SSR 服务。|
|Element Plus|2.14.9|组件库的版本更新；保留五主题、表单、焦点和暗色测试。|
|ECharts|6.1.0|采用[上游更新](https://github.com/apache/echarts/releases/tag/6.1.0)；补两种浏览器的历史查询、趋势组回归，不能只凭测试消息断言渲染性能改善。|
|Vite / Vue 插件|6.4.6 / 5.2.4|保持 Vite 6 大版本，采用[该分支维护更新](https://github.com/vitejs/vite/releases/tag/v6.4.6)。|
|Vitest / Vue 类型检查|5.1.2 / 3.4.1|不再保留旧锁中的 tinypool 1.1.1；删除旧类型检查链上的 minimatch。测试进程仍用 forks，不跳过未处理异常。|
|Leafer UI|2.3.5，不变|按独立[构建和版本检查规则](leafer-build.md)核对 49 个模块。|

### 复现与验收边界

- npm 官方审计，使用同一执行时间段和源，`npm audit --json` 与 `npm audit --json --omit=dev` 比较。全依赖锁从 12 条受影响包记录（2 严重、3 高、7 中）降为 0；仅生产从 4 条（2 高、2 中）降为 0。条目包括传递影响，不是 12 个不同漏洞。0 代表本次查询未报匹配，不代表没有未知风险；没有审计安装包外的运行时或其他生态。
- 第一次用 Vue 3.5.47 与 Vitest 5 执行旧测试，765/769 通过、4 项失败，还报出 4 条未处理异常。栈均回到内置 `v-model` 新调用的 `getRootNode()`，测试轻量宿主未实现。仅三个自定义测试渲染器补了根节点和活跃元素接口，未删改 37 项原行为断言；独立重跑 37/37。保留真实浏览器对照。
- 常规构建用锁文件，不在发版过程静默升级。可用 `npm ci --ignore-scripts` 复现本次安装；构建、单测和浏览器接受度分别看实际作业，不用审计通过替代交互测试。
- 本地串行构建通过，前端边界 229 个文件、0 违规；Vitest 149 文件、769 项通过。告警、画面和历史浏览器作业按 Chromium 和 Edge 分别记录。
- Go 77、npm 216、SPDX 2.3 共 293 条源依赖，对照版本多重集合与原锁文件不变均通过，余下两份 Go 混合文本继续待审。前端锁完整 SHA-256：`3c4f40a99d60c88a5c4f114b723819ad427d779f1759af60a9baa54c9d4c502e`。

- 以原 Go 1.23.4 依赖图嵌入上述新前端，独立真实 Chromium 跑主题、历史查询、趋势组和 Leafer 引擎合计 7 项全部通过。后续托管 Chromium、Edge 仍各跑正式清单。
