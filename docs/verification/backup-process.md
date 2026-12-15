# 本地服务进程的备份与恢复门槛

**此前的问题。** [备份演练](../../scripts/backup_restore_drill.py)记录了创建备份前、恢复验证后的退出码，却没有据此判定失败。进程提前自行退出、异常退出或收到清理信号后返回 0，都可能掩盖原先的失败。此处修改测试判定与子进程回收，不改变服务关闭、数据库、鉴权或备份格式。

## 必须满足的条件

1. 由脚本生成临时目录、构建内嵌服务和命令行，仅访问自己启动的 127.0.0.1 端口。通过仿真点、合成画面、资源和模拟导入原件完成准备。不可传入既有数据目录、数据库或现场地址。
2. 进程在请求关闭前必须仍在运行。Linux 使用 SIGINT，Windows 使用独立进程组的 CTRL_BREAK。只有主动关闭后的退出码 0 才能继续。等待超时后即使强制回收得到 0，仍视为失败。启动未就绪、断言中断或命令失败时，回收本次创建的子进程并关闭日志。
3. 校验并恢复到全新目录；拒绝覆写已有目录。归档改字节、缺库、截短三项都必须失败，不能留下部分配置库。恢复后检查数据库完整性、点、发布画面、资源和原件，重新登录并读取运行画面，再次要求干净退出。
4. [独立结果检查](../../scripts/verify_backup_process.py)核对两个退出码、七个阶段的顺序以及拒绝与恢复检查。只在作业日志打印固定字段与二进制 SHA-256，不上传备份、数据库、服务日志、会话或目录。

[GitHub 作业](../../.github/workflows/backup-process.yml)使用[托管临时执行器](https://docs.github.com/en/actions/reference/runners/github-hosted-runners)上的 Linux 与 Windows Server。Windows 进程组需要[共享控制台](https://learn.microsoft.com/en-us/windows/console/generateconsolectrlevent)；仅在核验进程无控制台时为自己[临时建立](https://learn.microsoft.com/en-us/windows/console/allocconsole)，退出后释放。两个系统独立检查，不把交叉编译当成运行通过。

## 复验

在干净检出中准备锁定的前端、Go 和 Python 3.12；脚本在临时空间重新编译，不复用外部二进制。先独立跑 12 项单元测试，再执行真实临时服务。

```sh
(cd web && npm ci && npm run build:prod)
python -m unittest discover -s scripts -p test_backup_restore_drill.py
python scripts/verify_backup_process.py
```

**范围限制。** 这不是安装或启动 Windows 系统服务，不改变防火墙、服务管理器、注册表或串口，不涉及目标机、外部 IoTDB、网络切断、物理掉电或现场恢复。升级和旧库回退由[跨版本演练](upgrade-rollback.md)单独验证；本工作流不替代[原生 Linux 离线检查](../../.github/workflows/native-offline-smoke.yml)。回退仅撤销这一组检查变动，不动应用数据。

## 调整前的本地合成基线（独立于 226ce4e）

2026-12-16（北京时间），Linux amd64、Go 1.23.4、Node 24.24.0、Chromium 160.0.8195.19。应用输入为[规则读取](../performance/alarm-fanout.md)与[编辑工具层](../performance/leafer-editor-tools.md)两项早期候选的组合，单条仍重复关联测点（不是后续的 61a4b85），前端使用 `npm run build:prod`，构建设置 `GOFLAGS="-buildvcs=false -trimpath"`。对照由前端、服务和 CLI 的实际输入与摘要约束，不把本地叠加测试树当成已签署的发布提交。

- 服务 `7cb0974d157c74e1664eeaee875fd474a6b70f74d9a1aa57113e2e033a308aff`，CLI `d1e5e3a14a15a1203788c4fff971ea3939dfc6408c377a7fe5bbc6b768092130`。本脚本重建后再次核实两个摘要与浏览器及升级演练所用二进制一致。
- 七阶段完成，两个退出码均为 0；三份损坏归档拒绝且无部分配置库；登录、发布场景与恢复检查通过。独立用 `5160c58` 的旧版创建同结构的合成快照，候选首启及两次重启、还原后旧版启动检查分别为 499 / 406 / 384 / 792 ms，不含外部历史。
- 前端边界 229 个文件、0 违规，Vitest 149 文件 / 769 项通过。启用合成登录测试后，Chromium 全量清单 397 通过、16 跳过（两项外部 MGP、十二项按需容量、一项十页演练、一项独立套索回放）。单独运行的场景不重复计入本轮。
- 后端 gofmt、go vet 通过。设置 `MINISCADA_OVERSIZE_MATRIX=1` 跑 `go test -buildvcs=false -count=1 -json -p 2 ./...`，Go 顶层 1,103 通过、36 跳过；另核实五个超限子用例均 PASS。不是全库 race。

## 单条路径修正后的本地复验

2026-12-16（北京时间），Linux amd64、Go 1.23.4。基准为 [#74 合并后的主干](https://github.com/Live-yum/mini-scada/commit/9f8d1f85075aa349c08268a551a1b0334f5a6eb7)，树 `936cbe5c050b68942d223f73fd807ee6891d4c23`。与本地检出逐字节核对跟踪的 Go 源码、根模块 go.mod / go.sum、web/src、web/package.json 及前端锁，共 896 份输入；本地没有多出的 Go 源文件，使用已构建的同一前端和本次的演练脚本。非现场构建、非最终交付制品。

- 用 `go build -trimpath -buildvcs=false` 重建服务，SHA-256 `3bc20a86d7e7ab13ffc108bcc90e23ae9333c357c7a738609bae211ddb29f1aa`，CLI 与上一节相同。备份演练独立构建的两个摘要再次相同，停机与重启验证均通过，退出码 0 / 0，拒绝三份损坏归档。旧版对照仍为 `5160c58`，候选首启、两次重启与回退后旧版启动检查分别 614 / 397 / 382 / 390 ms，结构相同、未接入外部历史。
- 本机 gofmt、go vet 及启用五个超限子场景的同一 Go 命令通过，顶层 1,104 通过、36 跳过。新增单条端点规则停用、归档与恢复测试。此前的 397 项 Chromium 本地结果不移作这个服务二进制的测试。
- [#74 前端](https://github.com/Live-yum/mini-scada/actions/runs/49641000580)仍查到 Leafer 稳定版 2.3.5，49 个模块同步；149 个文件、769 项单测通过。工作流选集 Chromium 114 通过、1 跳过；Edge 103 通过、1 跳过。[后端](https://github.com/Live-yum/mini-scada/actions/runs/49641000587)通过。

### 分别记录前序的性能试验，不合并不同宿主数字

- [#72 的独立规则对照](https://github.com/Live-yum/mini-scada/actions/runs/49638083884/job/152877154094)使用 `61a4b85`，10 对，每档每次 1,024 次。0 / 1 / 8 / 64 条规则的 P95 轮次中位数（微秒）：38.0 → 37.5；309.6 → 304.3；920.4 → 666.6；5,520.4 → 3,617.9。后两档各 10 对快；一条只有 5 对，不能确定收益。详见[对照方法](../performance/alarm-fanout.md)。
- [同版独立 IoTDB](https://github.com/Live-yum/mini-scada/actions/runs/49638083765/job/152877154075)实查 2,048 个键、2,548 次尝试、500 重试、2,048 行 CSV 和聚合有效数、32 个转换、恢复 71 ms。最后 256 个调度样本的总 P95 为 53.256 ms，高于[调整前另一次](https://github.com/Live-yum/mini-scada/actions/runs/49636055455/job/152869904190)的 35.288 ms。**非同机交替对照**，不可用这两轮归因，亦未证明真库排队稳定提速。
- 另在上述本机用同版源码和相同构建环境，按[固定摘要的 overlay](../../scripts/bench_alarm_fanout.py)只替换两份报警生产源为 `1b96fce` 的对应文件。用 `go test -buildvcs=false -c` 分别生成两份 `./internal/transport` 测试二进制，在包目录交替以相反先后顺序执行 10 对 `-test.count=1 -test.v -test.run='^TestSampleContractAlarmBurstDuringHistoryBacklog$'`，GOMAXPROCS=2。每次 16 波 × 128，均对上 2,048 条重放、500 次重试及 32 次转换。这一组用本地阻塞写入替身，真实运行应用队列和临时 SQLite，**不是外部 IoTDB**。
- 下表为每次末尾有界 256 个样本的调度 P95（微秒），按轮次中位数：排队 107,010.5 → 92,867；处理 1,546.5 → 1,476.5；总计 109,621 → 94,034（−14.2%，8 / 10 对变快）。三项分别统计，分位数不能相加。恢复时间中位数 61.5 → 59.5 ms，但候选第六轮用时 109 ms。不能以均值遮盖最差轮次。

|轮次|对照总计 µs|候选总计 µs|对照恢复 ms|候选恢复 ms|
|---:|---:|---:|---:|---:|
|1|142026|106533|70|61|
|2|110558|88819|61|58|
|3|81466|94006|51|61|
|4|100723|94062|58|56|
|5|115748|110501|69|67|
|6|118798|91179|60|109|
|7|121356|88887|64|52|
|8|96623|92482|63|56|
|9|101016|107233|56|61|
|10|108684|103437|62|58|

[#73 超限及画布对照](https://github.com/Live-yum/mini-scada/actions/runs/49639454939/job/152882065446)：五个超限场景分别通过。另在离线 Chromium 160.0.8195.19 使用[分层试验](../performance/leafer-partitions.md)的两种模型各 6 轮，每负载共 144 次测量。变化 1 / 50 / 全部动态点的像素核验 P95（ms）：50,000 图元 17.3 / 40.7 / 76.0 → 19.1 / 17.2 / 25.1；100,000 图元 17.2 / 47.4 / 142.1 → 17.0 / 19.6 / 47.4。50,000 单点退化，且 100,000 在分层下仍有 700 ms 长任务。实验不改变产品上限，不默认开启。
