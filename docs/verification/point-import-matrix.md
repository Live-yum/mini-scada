# 点表跨批事务与设备末页闭环（M3-01）

2026-12-15。仅使用自动生成的合成表格、测试库和本机模拟器。分开验证批量导入和 UI 闭环；下表不是生产容量保证。

## 1. 三种文件、四个规模

[Go 集成测试](../../internal/transport/point_import_matrix_test.go) 走 multipart、鉴权、HTTP 路由、文件解析、持久化预览、提交与 SQLite 事务。默认每种格式 199 / 200 / 201 行，围绕冲突检查批宽 200；加环境变量再测每种 10,000 行。兼容格式为通道表 + 模型表，连接禁用且不配置地址端点。没有启动采集器。

- 原始行号、编码顺序、连接、来源键、预览可提交状态、预览后点数为零，提交后新建 / 跳过 / 总数与标签去重数逐一核对。
- 201 行时在第 201 行注入写失败，先前 200 行也必须回滚，预览仍可重试。撤掉故障后由另一条记录抢占该编码，确认时只创建 200 行、跳过 1 行，不改已有点；成功后重放旧版本返回 409。**写入失败回滚**和**明确报告的冲突跳过**不是一种语义。
- 编码归档与地址归属等额外语义由已有 [冲突批处理回归](../../internal/transport/point_import_conflicts_test.go) 覆盖；不能据此推断每种格式、每种冲突都做了笛卡尔积验证。

```sh
go test -race -count=3 ./internal/transport -run '^TestPointImport(FormatsAcrossConflictBatches|ConflictBatchesKeepPreviewSemantics)$'
MINISCADA_POINT_IMPORT_CAPACITY=1 go test -v -count=1 -timeout=6m ./internal/transport -run '^TestPointImportFormatsAcrossConflictBatches$'
```

Linux amd64 共享主机，Go 1.23.4，GOMAXPROCS=3。单轮 12 组通过；以下仅列 10,000 行，均得到 251 个标签。字节为完整 multipart 大小，预览从请求进入路由到处理结束，**含解析和序列化**，不含构造文件；提交为第二次请求耗时；不是独立解析计时、浏览器渲染或网络延迟。

| 格式 | 请求字节 | 预览 ms | 提交 ms |
| --- | ---: | ---: | ---: |
| CSV | 1,340,387 | 336 | 1,827 |
| 标准 XLSX | 613,047 | 2,335 | 1,553 |
| 兼容 XLSX（双文件） | 1,043,592 | 2,244 | 2,338 |

## 2. 从 251 行 CSV 到已发布画面

在 [工作台浏览器规格](../../web/e2e/specs/workbench-points-workspace.spec.ts) 中用页面上传和预览 CSV，核对提交前后 0 → 251 个点，按唯一前缀筛选设备，每页 50 条，逐页核对首项，第六页恰好一条。选中末页设备后核对页面编码和 API 唯一记录。使用这条记录的真实 pointId **通过 API** 保存文字绑定、回读并发布，再启动本机常量模拟器。在运行页核对 live、唯一点的 ID / good / 10251 及浏览器实际 fillText 调用。最后停止模拟连接。没有用编码代替 ID，没有模拟 API 返回结果。

```sh
# 在已准备前端依赖、浏览器和嵌入资源的环境中，从仓库根目录运行
cd web
npm run e2e -- --project=chromium --repeat-each=3 --grep '导入六页设备' e2e/specs/workbench-points-workspace.spec.ts
PLAYWRIGHT_INCLUDE_EDGE=1 npm run e2e -- --project=edge --grep '导入六页设备' e2e/specs/workbench-points-workspace.spec.ts
```

Chromium 本机三轮：点击预览至确认可用 137 / 123 / 65 ms；至提交结果再用 217 / 138 / 176 ms；至第六页点位行可见再用 910 / 802 / 836 ms。为相邻检查点的墙钟差，含自动化、断言和查询，不能当服务端耗时。绑定和发布没有模拟编辑器手势；绘制调用不是像素取样，真实像素另见运行页演练。现场 Excel、目标机器、多用户并发和端到端纯 UI 编辑仍需另测。
