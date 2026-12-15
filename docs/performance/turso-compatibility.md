# 本地存储对照：SQLite 与 Turso Database

**保留 SQLite 默认值。** 新增的是独立的实验构建，不是静默替换，不需要 Turso 云端账号，也没有启动同步。只在隔离的合成工程中评估。它替换的是配置、报警和本地历史待写队列所在的数据库，不是 IoTDB。

## 对照对象

- 标准服务与可选构建默认使用 modernc.org/sqlite v1.34.5。根模块和标准发布流程不下载 Turso。当前两个模块一同使用 [Go 1.27.5](../verification/go-dependency-refresh.md)，标准存储默认仍是 SQLite。
- 可选模块使用 [Turso 原生引擎 Go 绑定 v0.8.4](https://github.com/tursodatabase/turso/tree/ce6ce5f9d92e3f508a57f10f8290b924247ad610/bindings/go)，不是 libSQL 驱动。锁定同版平台库；下文有标识的 Go 1.24.10 结果是旧测试的测量，不是当前构建门槛。原生库加载、平台支持、许可证、供应链和离线分发要单独验证。当前自动化面向 Linux amd64。
- 阅读[兼容性说明](https://github.com/tursodatabase/turso/blob/ce6ce5f9d92e3f508a57f10f8290b924247ad610/COMPAT.md)和 [MVCC 说明](https://github.com/tursodatabase/turso/blob/ce6ce5f9d92e3f508a57f10f8290b924247ad610/docs/agent-guides/mvcc.md)。MVCC 的快照隔离不等于可串行化；日志和主文件是一组，不能直接交给 SQLite。实验版本的兼容性不等于未来版本保证。

## 独立运行与复现

从仓库根目录开始。仅在测试机上运行，不指向已有在线目录或真实工程。标准构建设置非 sqlite 引擎会明确失败，不会悄悄创建另一份空库。

```sh
(cd web && npm ci && npm run build:prod)
cd integrations/turso
out="$(mktemp -d)"
go mod tidy -diff
go test -mod=readonly -count=3 -timeout=4m ./...
go build -mod=readonly -trimpath -o "$out/server" ./cmd/server
go build -mod=readonly -trimpath -o "$out/importer" ./cmd/import
python3 smoke.py "$out/server" "$out/importer"
go test -mod=readonly -c -o "$out/compare" .
python3 compare.py "$out/compare"
```

验证下载缓存时，在独立临时目录执行 `go work init` 加入根模块与此子模块，按 CI 设置 `GOWORK` 后执行 `go mod verify`。Go 1.24.10 和 1.27.5 都观察到单模块模式可能把本地替换的 mini-scada v0.0.0 当作待检查的 zip。正常构建仍使用提交的 go.mod 和 go.sum。

需要人工检查时，先挑选下列**一条**命令。都绑定回环地址；每种模式都要用自己的新目录。另两条不能同时占用同一端口。

```sh
MINISCADA_DATA="$out/baseline" MINISCADA_STORAGE=sqlite "$out/server"
MINISCADA_DATA="$out/wal" MINISCADA_STORAGE=turso "$out/server"
MINISCADA_DATA="$out/mvcc" MINISCADA_STORAGE=turso-mvcc "$out/server"
```

三种模式对应 config.db、turso.db、turso-mvcc.db。服务共享原有数据目录锁、认证、迁移、报警和队列逻辑。每条物理连接验证外键、5 秒忙等待和 FULL 同步，应用池仍限制为一个连接，避免破坏既有跨语句不变量。仅在独立双写入者实验中开放两个连接。

MVCC 仅在独立试验库中可选配 32 / 64 / 128 KiB 检查点；不设则保留当前依赖原值。[版本考证、P95 与写入量权衡](turso-checkpoints.md)。

## 数据往返边界

1. 只接受**可信、当前 schema、有清单**的 Mini SCADA 测试备份。确认原服务与 IoTDB 停止，在现有私有测试父目录下执行 `"$out/importer" -archive "$out/fixture.zip" -parent "$out" -confirm-stopped`。它核对归档、创建全新的随机子目录，只输出可供 **turso (WAL)** 使用的路径，不启动服务，不触碰来源文件。含 IoTDB 快照的备份会拒绝导入。导入会额外生成回读快照，检查完整性、外键，并双向对比所有应用表的行数和行集合（含 sqlite_sequence，排除两张 Turso 内部表）。需为临时副本和集合比较预留磁盘。
2. 不提供 SQLite 直接转 MVCC。实测直接切换含 AUTOINCREMENT 的 SQLite 表可能没有 Turso 对应序列表，导致下一条历史入队失败。仅用迁移创建新的 MVCC 工程，切换后先关闭并重新打开，再验证迁移及序列表。原因是 0.8.4 上曾复现切换连接的首次写入在关闭后消失。拒绝在同一数据目录切换引擎或在孤立日志旁建空库。
3. Turso 在线全量备份使用独立临时路径执行 VACUUM INTO，仅将导出副本归一化为 WAL。SQLite 只读检查完整性、外键、版本及未清空日志，随后复用标准归档和校验流程。导出的备份按原流程恢复到全新目录，用 SQLite 模式读取。不要复制运行中的文件、删除 sidecar，也不要直接改名或就地修改日志模式。不要用仅认识 config.db 的离线工具读取 Turso 工作目录。保留原始工程及匹配版本备份。
4. 单测覆盖版本冲突、画面发布、8 个并发确认只计一次、失败写入后 128 条顺序重放、队列计数、迁移和首次重开、历史自增 ID 跨格式延续。进程演练只中断自己创建的临时服务，检查重启、登录、点位、发布、在线归档与 SQLite 恢复。这不等于断电、磁盘满、长期更新或现场验收。

## 性能方法

每种引擎在三个位置各出现两次，合计 6 组、18 个独立进程和数据库，固定 GOMAXPROCS=3。每轮先验 journal、外键、同步与忙等待；预热 50 次后做 1,000 次参数化主键查询。预热 5 批后做 100 批 × 64 条真实 Sampler.AcceptBatch 和 Queue.Flush，接收端只验顺序与字段，不含 IoTDB 网络。逐批核对结果与总数，结束核对零积压和完整性。吞吐只计这两个调用的时长；P95 用每轮最近秩，再取六轮中位数。Go 分配不含 Rust 堆；进程 CPU 和峰值 RSS 覆盖全程，含启动、迁移、预热和核对，不等于稳态常驻内存。

另起进程给两位写入者各 100 个不同测试键；SQLite 与 Turso WAL 用 BEGIN IMMEDIATE，MVCC 用 BEGIN CONCURRENT。无隐式重试，失败不记成吞吐；关闭重开后逐行核对。它不代表共享同一行及存在事务冲突的负载，不能据此放宽应用池或假定任意业务事务可并发。

[专用 Actions](../../.github/workflows/turso-compatibility.yml) 在正确性检查后记录全部测量。单次快慢不作为 CI 门禁。尚未满足生产替换条件；需要真实负载、长稳、故障矩阵和跨平台验证后再作决定。
