# Turso Database v0.8.4：检查点、提交与 P95

## 建议

标准构建保持 SQLite。需要 Turso 的测试工程先用 WAL：在本项目历史队列上仍比调优后的 MVCC 快。若目标是研究 MVCC 并发写能力，**64 KiB 是优先试验的折中值**，不是无条件推荐值。单看确认阶段尾延迟可对照 32 KiB；写入量敏感时对照 128 KiB，或保留默认值。不要把内存盘的最优点直接搬到闪存设备。

在[可选模块](turso-compatibility.md)的独立实验构建中，冷启动前指定配置：

```sh
MINISCADA_STORAGE=turso-mvcc MINISCADA_TURSO_MVCC_CHECKPOINT_KIB=64 \
  MINISCADA_DATA="$out/new-mvcc" "$out/server"
```

只允许空值、32、64 或 128。每次物理连接建立时重新设置，启动读回校验。要撤销，正常停止后移除该选项并重启同一个 MVCC 目录，仍是 MVCC，不进行格式转换。已有 SQLite 工程不能就地切换。不得关闭检查点、外键、FULL 同步、计数或重放校验。

## 版本考证

- 按[当前锁定版本的定义](https://github.com/tursodatabase/turso/blob/ce6ce5f9d92e3f508a57f10f8290b924247ad610/core/mvcc/persistent_storage/logical_log.rs#L268-L270)和[比较逻辑](https://github.com/tursodatabase/turso/blob/ce6ce5f9d92e3f508a57f10f8290b924247ad610/core/mvcc/persistent_storage/mod.rs#L255-L261)，阈值比较的是逻辑日志**字节偏移**，不是页数。默认 4,120,000 B。用 65,536 表达 64 KiB，不能传 64。实际读回校验每个测试臂。
- [MVCC 版本回收](https://github.com/tursodatabase/turso/blob/ce6ce5f9d92e3f508a57f10f8290b924247ad610/core/mvcc/database/mod.rs#L7677-L7688)与日志检查点是两件事。默认增量 GC 阈值 16,384；只调到 256 并未改善这里的高分位。观察到默认设置下较晚窗口的队列时间变长，缩小日志阈值后缓解。这支持“未合并的版本增加工作量”的解释，不代表已确定驱动内部唯一瓶颈。
- [PRAGMA 说明](https://github.com/tursodatabase/turso/blob/ce6ce5f9d92e3f508a57f10f8290b924247ad610/docs/sql-reference/pragmas.mdx)与[组提交实现](https://github.com/tursodatabase/turso/blob/ce6ce5f9d92e3f508a57f10f8290b924247ad610/core/mvcc/database/group_commit.rs#L74-L85)的默认描述有差异。本次直接读回 mvcc_group_commit=1；没有把已经开启的功能当成新优化。生产路径池上限仍为 1，单连接没有一批同时提交者。并发实验的不同键吞吐不能解读为报警、队列计数和 CAS 可以无条件放宽事务。
- Go 绑定[准备后立即释放底层语句](https://github.com/tursodatabase/turso/blob/ce6ce5f9d92e3f508a57f10f8290b924247ad610/bindings/go/driver_db.go#L147-L171)，[执行时委托给连接](https://github.com/tursodatabase/turso/blob/ce6ce5f9d92e3f508a57f10f8290b924247ad610/bindings/go/driver_db.go#L459-L484)。不能假设缓存 database/sql.Stmt 就复用了原生编译对象。因此保留[有界多行 INSERT](outbox-inserts.md)，而非不断扩大缓存或增加并发连接。未改 busy_timeout；缩短等待来增加失败不是降低成功请求延迟的办法。

## 本地结果

Linux amd64，Xeon Platinum 8573C，Go 1.24.10，GOMAXPROCS=3。每个条件独立进程和新库，使用项目迁移；同一套 50 次读预热、1,000 次主键查询，5 批写预热、100 批 × 64 条真实采样和本地确认。每条输入单点、时间递增，接收器只核对数据，不含 IoTDB 网络。下表是工作区 overlay 文件系统每种设置三次、每次最近秩 P95 后取中位数。**整批是每批入队＋确认耗时之和再求 P95，非两列分位相加。** CPU、RSS 与 ru_oublock 覆盖整个子进程，输出块只用于同机相对比较，不是设备擦写次数或物理字节数。

| 参数 | 条/秒 | 整批 P95 ms | 入队 P95 ms | 确认路径 P95 ms | 输出块 | 峰值 RSS MiB |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| MVCC 默认 | 800 | 142.185 | 136.802 | 5.481 | 10016 | 55.8 |
| MVCC 8 KiB | 4818 | 16.334 | 12.93 | 4.119 | 53080 | 37.8 |
| MVCC 16 KiB | 4748 | 18.805 | 12.628 | 5.25 | 52608 | 38.1 |
| MVCC 32 KiB | 5307 | 17.07 | 12.7 | 4.561 | 31464 | 40.5 |
| MVCC 64 KiB | 5290 | 17.306 | 10.474 | 7.286 | 18784 | 42.5 |
| MVCC 128 KiB | 4239 | 25.509 | 17.189 | 8.32 | 14520 | 44.2 |
| MVCC 256 KiB | 3374 | 32.363 | 23.821 | 9.316 | 12248 | 44.2 |
| MVCC 只调 GC 为 256 | 767 | 166.12 | 161.671 | 6.23 | 10008 | 53.6 |
| Turso WAL 默认 | 11429 | 7.225 | 4.504 | 3.735 | 20952 | 38.1 |
| WAL 缓存 16 MiB | 11583 | 7.709 | 4.221 | 3.639 | 20960 | 37.7 |
| WAL 临时表内存 | 12701 | 7.704 | 4.429 | 4.15 | 18424 | 37.2 |

64 KiB 整批 P95 降约 87.8%，代价是输出块约 1.88 倍且确认路径 P95 从 5.481 升至 7.286 ms。32 KiB 的确认路径为 4.561 ms，但输出块约 3.14 倍。16 KiB 在 tmpfs 初筛为 11.269 ms，在 overlay 为 18.805 ms 且输出块约 5.25 倍，所以不开放 8/16 KiB。WAL 提升缓存、临时表改内存并未稳定降低整批 P95。tmpfs 初筛与磁盘代理的数值不可混用，目标存储介质仍要单独验收。

额外将每臂延长到 300 批（19,200 条，各一轮，仅为方向复核）：MVCC 默认整批 P95 300.862 ms，按每 50 批分窗为 72、146、275、299、400、74 ms；64 KiB 为 17.094 ms，六窗约 17、17、16、19、17、16 ms。同期 SQLite、Turso WAL 分别为 7.758、6.667 ms，吞吐约 15,088 和 12,268 条/秒。仅一轮，不能据此断言 WAL 全面胜出。三档配置分别做三次中断回放，每次提交 1,536 条，先确认 512，失败后不经正常关闭退出，再次打开核对余下 1,024 条的 ID、值、时间、顺序与 SQLite 快照。还另测强制中断后的 64 KiB 服务登录、发布、备份与回退。

## 复验

```sh
cd integrations/turso
out="$(mktemp -d)"
go test -count=3 -mod=readonly -run '^TestCheckpointRecovery$' -v .
go test -c -mod=readonly -o "$out/test" .
# Linux：当前目录所在文件系统必须是计划中的测试介质；不得指向现场数据目录。
scratch="$(mktemp -d "$PWD/latency-XXXXXX")"
TMPDIR="$scratch" python3 -B profiles.py "$out/test"
TMPDIR="$scratch" GOMAXPROCS=3 SCADA_LONG_PROBE=1 SCADA_COMPARE_ENGINE=turso-mvcc \
 SCADA_PROFILE_PROBE=cp64 "$out/test" -test.run '^TestCompareLocalEngines$' -test.v -test.timeout=4m
```

[逐轮记录](results/2026-12-16-turso-profiles.json)。初筛 66 个进程通过测试连接应用相同设置，另 6 个较长进程用新应用入口。原始本地数据是集成工作区的专项证据，非独立发布包、非真机断电、非完整 SCADA 时延。CI 在全新检出复验配置、回放与 33 个参数组合进程；不把共享机器的固定毫秒数当作正确性门禁。

## Go 1.27.5 候选的复验：区分规模与文件系统

[托管 6,400 行档](https://github.com/Live-yum/mini-scada/actions/runs/49650888141/job/152923046059)每个参数做 3 次。MVCC 的 16 / 32 / 64 KiB 整批 P95 中位数分别 6.72 / 7.63 / 8.52 ms，输出块 52,600 / 31,464 / 18,784。不是更小的检查点在所有场景都更快。

最新本地候选使用同一 `go test -c -mod=readonly` 二进制（SHA-256 `2c4f7a2d0261813aa6229d716190a128f54abb927fe79421c615a24c5943a98f`）。保持 `synchronous=FULL`、外键、锁等待和单连接，所有数据库均为合成：

- `SCADA_LONG_PROBE=1`，每次 5 个暖身包，测 300 次、每次 64 条，全部 19,200 条对账成功。沿用 `TestCompareLocalEngines`，分别选择 `SCADA_COMPARE_ENGINE` / `SCADA_PROFILE_PROBE`，每臂新进程、新目录。六臂按下表编号从 0 起，用 `[0,1,5,2,4,3]` 各臂加轮次（起始 0，模 6），使位置和紧邻顺序均衡。每种存储介质 6 轮 × 6 臂。
- 分别用系统 `/tmp`（tmpfs）与本机工作区（overlayfs）下的独立目录作为 `TMPDIR`。tmpfs 输出块都是 0，不代表免磁盘代价。工作区的输出块和 RSS 只是同宿主计数，不是目标 SSD 物理写入。各轮先计算 P95，再对六轮取中位数。

|模式|tmpfs 整批 P95 ms|工作区整批 P95 ms|工作区清空 P95 ms|工作区输出块|工作区行/秒|
|---|---:|---:|---:|---:|---:|
|SQLite|3.053|5.467|2.373|46,920|19,094|
|Turso WAL|6.160|9.652|5.068|57,572|9,907|
|Turso WAL · temp_memory|6.523|11.396|4.984|50,240|9,755|
|MVCC · 16 KiB|16.015|24.533|6.242|148,608|4,020|
|MVCC · 32 KiB|17.789|19.458|4.742|86,672|4,775|
|MVCC · 64 KiB|18.188|22.434|9.410|49,596|4,897|

工作区 32 KiB 的整批 P95 中位数比 64 KiB 低约 13%，6 对中 4 对更快；输出块高约 75%，且出现 70.8 ms 的一轮 P95（64 KiB 最慢轮约 59.9 ms）。16 KiB 在短测或 tmpfs 有收益，但在本机工作区整批尾延迟和输出块都未胜过 32/64 KiB；`temp_store=MEMORY` 也未在两个扩展档稳定降低 WAL P95。**维持 SQLite 默认。** 可选 Turso 先用 WAL；若需要 MVCC，优先在实际规格上成对测 32 KiB（偏重 P95）及 64 KiB（偏重减少输出块），不要只根据最短一次试验切换参数。

同一托管作业另跑**两个并发写者**，每连接 100 个独立键、每个引擎 6 轮。按轮次中位数，SQLite / WAL / MVCC 的吞吐分别为 5,821 / 5,302 / 10,328 事务每秒，写者 P95 为 189.6 / 210.8 / 254.8 微秒。这解释了为什么仍保留 MVCC 实验：无共享键的小事务能增加吞吐，但也可能抬高单次写的 P95。它不是历史队列的全链路结果，不与上表的批次 P95 合并。
