# Mini SCADA 开发入口

## 从哪里开始

- 先检查 git status，保留与任务无关的本地改动。按 [README](README.md) 准备 Go 和 Node 环境。使用 web/package-lock.json，避免无关依赖升级。
- 已登记行为查 [现行规格](openspec/specs)，进行中的变更查 openspec/changes。未迁入部分查 [用户手册](docs/user-guide.md)、[API](api/openapi.yaml) 和对应测试。历史交接与截图用于追溯，不能单独证明当前版本已通过。
- 跨模块或行为变更先写增量规格、影响范围和验收用例。小修复直接附回归测试。UI 改动遵循 [DESIGN.md](DESIGN.md)。

## 业务边界

- 保持只读采集。报警确认只改变处理状态。验证使用隔离仿真环境，真实设备接入需现场授权。不得在日志、快照和验收记录中保存令牌、口令或真实连接凭据。
- 保持 [编辑器与运行画面的依赖隔离](docs/frontend-scene-boundaries.md)。改变场景格式前验证历史文档导入、保存、发布及 /view 回读。
- 保留 Go 嵌入前端和迁移的部署方式。数据库改动附迁移和旧库升级验证。

## 如何验证

跨页修改在 web/ 执行 `npm run verify:workbench`，覆盖前端依赖、单元测试、管理页、组态和只读运行页。Windows 下从根目录运行 `pwsh -File scripts/check.ps1 -Fast -Bench` 可检查核心包并采集性能基线。涉及 MGP 时按[本机图纸验收](docs/verification/mgp-corpus.md)分别记录源文件覆盖、转换结果和浏览器工作流。

在 web/ 执行 npm ci 准备依赖。连接页改动运行 `npm run verify:connections`，需已安装 Playwright Chromium、Go 和可用的构建依赖。清除 SCADA_VERIFICATION_BINARY 环境覆盖以验证当前源码。其他前端改动运行 `npm run boundaries`、`npm test`、`npm run build:prod` 和对应 Playwright 用例。后端改动从仓库根运行相关包测试和 `go test ./...`。

在仓库根运行 `npx --yes @fission-ai/openspec@2.4.1 validate --all --strict` 校验规格。按 [验收台账](docs/verification/feature_list.json) 记录范围和证据。不可为通过测试降低验收条件。区分本地验证、设备验证和发布签署，列明未执行项。
