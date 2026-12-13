# web/e2e — 浏览器验收（Playwright/TypeScript）


## 运行

```powershell
cd web
npm run e2e        # = playwright test -c e2e/playwright.config.ts
```

`global-setup` 会：`npm run build:prod` 重建 web/dist → `go build` 出临时 server → 临时数据目录启动（自动空闲端口）→ 初始化管理员
→ 创建并发布一张含标题文本的画面 → 签发只读视图令牌 → 写 `e2e/.runtime.json` 供规格使用；
`global-teardown` 负责结束进程与清理。浏览器缺失时先执行 `npx playwright install chromium`。

注意事项（踩坑记录）：

- web/dist 必须先于 go build 重建（server 内嵌 dist），否则跑的是旧 UI。
- 视图令牌交换限流默认 5 次/分钟/主机，global-setup 已用 `MINISCADA_RATE_MAX_ATTEMPTS` 放宽。
- 各规格共享一个 e2e 服务器，种子数据须加规格前缀隔离（`points.code`/`connections.name`/`screens.slug` 全局唯一）。
- 真实 MGP 语料的候选正路径用例由 `MGP_CORPUS_DIR` 环境变量门控（指向流程图目录后启用）。
