# 管理端工作区验证

在 0c6edd6 基础上的本地工作区，Windows、Node 24.19.0、Go 1.27.5，Chromium 和隔离仿真服务。修改测点窄屏批量栏后重新构建。25 项通过，含五种主题的明暗模式、窄屏布局、表单焦点、设备切换、连接状态、测点批量及导入、七个设置页。未以该组测试代替全站或现场验收。

[桌面测点页](points-1440.png) · [360px 测点页](points-360.png) · [绑定来源与质量快照](binding-context.png)

在 web 下复跑以下命令。

```sh
npm run e2e -- --project=chromium workbench-layout.spec.ts shell-navigation-layout.spec.ts workbench-points-workspace.spec.ts workbench-channel-realtime.spec.ts connections-narrow-focus.spec.ts connection-device-read-scopes.spec.ts ux-shell-stage1.spec.ts appearance.spec.ts workbench-settings.spec.ts
```

360px 下未选择测点时隐藏批量编辑字段，保留本页全选。选中后按钮可用，取消后重新收起。用例检查表格顶部距页面顶部小于 600px，搜索框与按钮对齐，分页和导航在工作区内。宽表保留独立横向滚动。

## 12 月 22 日复验

以下结果来自同一工作区的两种构建。上方截图已更新为 Windows 预览包配合仿真数据的结果。

| 构建或范围 | 本机结果 |
| --- | --- |
| 默认 Go 构建 | Chromium 491 项中 477 通过、13 跳过、1 项 MGP 超时。跳过项为 12 组可选基线与 1 组多窗口演练。超时样例在独立的 6 图 × 3 模式复跑中通过。 |
| Windows amd64 预览包，关闭 CGO | `npm run verify:workbench` 通过依赖边界、162 个文件的 839 项测试和 50 项 Chromium 用例。Edge 另通过 6 项，覆盖工作台、平移、背景、属性绑定和并发发布。 |
| 后端与构建 | 全量 Go 测试通过。采集、传输、驱动及并发验收工具通过竞态检查。另跑 `scripts/check.ps1 -Fast -Bench`，含类型检查、生产构建、go vet、核心包和基准。 |
| 数据和版本 | 从 5000 个仿真点找到目标并重试质量读取。10 个相同基准版本的草稿写入返回 1 次成功和 9 次冲突，恢复后发布快照和图片保持可读。 |
| 打包 | 通过离线包内容校验、备份恢复和篡改拒绝测试。桌面目录程序向系统临时目录写 server.lock 两次被拒绝。同程序使用工作区内新数据目录通过 Edge 启动检查，压缩包解压到临时目录并使用临时数据目录也通过。原因未确认，保留数据目录独占锁。 |

预览包 SHA-256 为 `7e6242f4b515bf38bc8a0a93aa1376f05ce44f4505b8d079cf113fdf7331c1ec`。服务程序 SHA-256 为 `9fbc46191b48a5fe7e7c1e913cdbf1abd9d5d97c240b3de2325cc858f24bf6a1`。

如需复验已构建的程序，将 SCADA_VERIFICATION_BINARY 指向其绝对路径，设置 SCADA_TEST_LOGIN=1 后在 web 运行 `npm run verify:workbench`。验证当前源码时先清除前者。真实设备、现场权限、8 小时与 24 小时连续运行、第三方再分发审核和发布签署仍需独立证据。另见[原图覆盖和导入验证](../mgp-corpus.md)。

## 运行页专项复测

预览包单独执行了前述 13 项可选用例，全部通过。测试使用本机隔离服务，另有图纸导入进程，因此耗时仅供参考。记录中的提交号为工作区基线，实际程序按上方 SHA-256 识别。

- [12 组运行采样](runtime-samples.json)覆盖 1000、3000、5000 个对象，分别搭配 200 或 500 个仿真点，周期 500 或 1000 毫秒。每组取 10 个样本，浏览器收到样本到像素更新的 p95 为 41.0 至 50.3 毫秒。
- [90 秒短测](runtime-check.json)在 10 个页面各显示 300 个点，3 个窗口共核验 270,000 次绘制。采集到像素更新的最慢窗口 p95 上界为 138 毫秒。停采至占位 164 毫秒，重启至恢复 160 毫秒，浏览器断网至占位 63 毫秒，重新联网至恢复 163 毫秒。

从仓库根执行 `python scripts/verify_runtime_endurance.py check docs/verification/workbench-20261221/runtime-check.json`，同时校验[分窗记录](runtime-check.json.progress.jsonl)。连续长测按[独立演练要求](../runtime-browser-endurance.md)另行记录。
