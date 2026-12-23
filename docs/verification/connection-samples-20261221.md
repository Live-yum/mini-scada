# 连接管理试点验证记录

2026-12-21，Windows，基于 0c6edd6 的本地改动，Node 24.19.0，Go 1.27.5。测试环境使用 Playwright 全局启动脚本构建当前前端和 Go 服务，使用独立数据目录及仿真通道。

| 在 web/ 执行的检查 | 结果 |
| --- | --- |
| 提取前 connectionsView 与 connectionsViewUI | 19 项通过 |
| npm run boundaries | 243 个文件，0 违规 |
| 连接页面、工作区和状态文案四个测试文件 | 23 项通过，含新增的卸载取消和定时器清理测试 |
| npm test -- --maxWorkers=3 | 161 个文件，835 项通过，包含上述连接测试 |
| npm run e2e -- --project=chromium workbench-channel-realtime.spec.ts connections-narrow-focus.spec.ts | 生产构建及 Go 编译通过。窄屏焦点与深链、实时分页与过期共 2 项通过 |

复查本次范围可运行 `npm run verify:connections`。该命令组合了依赖检查、四个测试文件和两项浏览器测试。全量前端单测另行执行。

Vite 提示历史检查和编辑器分块超过 500 kB。备用字体路径由 internal/transport/app.go 在运行时提供。未验证真实设备、全量浏览器矩阵、后端全套测试或长稳。
