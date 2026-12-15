# Leafer 依赖与行为门槛

当前 `leafer-ui`、`@leafer/core`、`@leafer-ui/core` 及同步组件锁定 **2.3.5**。2026-12-16（UTC+8）分别核过三份 npm `latest` 及完整性摘要。[官方更新说明](https://github.com/leaferjs/docs/blob/293794792f64331967e6406d61bf27af851b05c0/en/guide/update.md)采用同步版本；[2.3.5 变更](https://github.com/leaferjs/docs/blob/293794792f64331967e6406d61bf27af851b05c0/en/update/index.md)含销毁后尺寸事件和矩形描边修正。先前的[双版本交替测量](../performance/leafer-paired.md)没有证明仅升级引擎就能明显降低 P95，版本更新与性能结论分开。

## 构建（在 web 目录）

| 命令 | 是否更新依赖 | 验证 |
|---|---|---|
| `npm ci` 后 `npm run build:prod` 或 `npm run build` | 按锁文件，构建本身不联网更新 | 先核对清单、锁文件和已安装模块，随后类型检查、打包 |
| `npm run check:leafer` | 不修改文件，常规 CI 会运行 | 核对版本，另向 npm 查询当前稳定标签，提示可用版本 |
| `npm run build:latest` | 在干净的升级分支执行。若有新版，会写入 web/package.json、web/package-lock.json 和本地依赖 | 只请求更新 Leafer，禁用安装脚本，重新核对全家桶后跑前端边界、全部 Vitest、生产构建 |

先按锁文件安装。查询超时或不可用时，会明确提示并仅用已核对的版本，不宣称已是最新。查到非法标签、预发布版本、倒退版本、混装、缺失等情况时中止。安装或测试失败不发布；检查清单差异后再处理，不要删除整个锁文件。不要让非升级的正式构建因上游发版而默默改变输入。

## 行为而不是版本号

- [实引擎用例](../../web/e2e/specs/leafer-engine-contract.spec.ts)直接打包项目安装的 ESM，核实导出的版本。用 DPR 1 / 2，各跑开启和关闭 `trackChanges` 两种模式；检查改色、变换后的新旧像素、真实点击命中、移除后的底色、缩放后的光栅尺寸和销毁后不再收到尺寸事件。关闭跟踪不应使画布停止更新。
- Chromium 与 Edge 都列入常规清单。独立复跑：安装浏览器后，在 `web` 中执行 `npm run e2e -- --project=chromium e2e/specs/leafer-engine-contract.spec.ts`。浏览器行为检查与构建阶段的单元检查是两道门槛。
- 仍要通过现有真实编辑、撤销重做、发布、运行时恢复、断线降级和双浏览器测试。更新前后对比性能需单独注明锁、试验环境和场景，不把渲染器微基准当作整链 P95。
