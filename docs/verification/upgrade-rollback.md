# 同一数据库结构的双版本升级与回退演练

[脚本](../../scripts/upgrade_rollback_drill.py)只创建临时合成库，不接收已有数据目录或网络目标。不要传入用户数据、密钥或现场可执行文件。四个路径均应为已核对来源、在独立副本内自行构建的本地程序。候选服务与旧服务摘要相同时拒绝执行。前后版本均须能使用下述同一组 API 与持久化表；这不是迁移不兼容数据库的工具。

## 复验

分别在旧版和候选版的独立、可信检出中安装各自锁定的前端依赖，运行生产构建，确认 Go 和 Node 工具链与文档一致：

```sh
(cd web && npm ci && npm run build:prod)
mkdir -p verification
go build -trimpath -o verification/mini-scada ./cmd/server
go build -trimpath -o verification/scadactl ./cmd/scadactl
```

然后从含有脚本的检出运行。以下路径按实际检出位置调整，**不得**指向现场服务：

```sh
python3 scripts/upgrade_rollback_drill.py \
  --previous-server ../previous/verification/mini-scada \
  --previous-cli ../previous/verification/scadactl \
  --candidate-server verification/mini-scada \
  --candidate-cli verification/scadactl
```

只有退出码 0 且 JSON 中 `passed: true` 算通过。记录两个提交、四个二进制摘要、程序输出与机器环境。原始合成库和归档保留在系统临时目录供核查，勿将日志、令牌或备份上传仓库；验证后按本机策略清理临时文件。

1. 旧版在回环接口启动，新建随机凭据、仿真点、历史积压、报警激活及确认、合成图像、独立原件、不同的草稿与发布版本、受限分享。停止采集与服务后校验外键、完整性、队列行数与字节数；用旧版工具归档并核验。
2. 新版工具先验包，再恢复到新目录。候选服务启动一次后再重启两次。每轮都重登管理端，检查点身份和报警、匿名访问拒绝、分享限权及发布版本。停机后比较迁移表、画面和版本、发布记录、事件、令牌、点与资源、队列身份、顺序及载荷；重试调度和临时会话不是持久业务指纹的一部分。
3. 旧版工具重新核验原始归档，在另一个新目录恢复。**绝不让旧版打开候选库**。检查回退后权限与业务指纹；原旧库和候选库也须保持不变。耗时以先前停机完成到下一进程权限校验结束计，包含阶段内离线核验，不是现场 RTO。

## 首次开发验证 · 2026-12-15

Linux amd64 / Go 1.23.4，旧版服务取自 `5160c58`，对照为开发树的另一独立构建，未冻结为发布候选。结构版本 14、14 条迁移、报警 2 条、队列 2 条 / 320 字节；升级、两次重启、旧版另目录恢复分别为 584、379、457、506 ms，均通过。服务 SHA-256：旧版 `10d5ca93fafb95f769c7bb4661e4de59f447321ec6c4aab01d8be247f68ccc5b`，开发版 `adcbba5522b15ff7718c4b16872a433824d3c85d0ebbcef554f6f77b7ad85d9e`。工具 SHA-256：旧版 `8d1005d1cd4652fb61a08f900dd57e6781973a974480e2cbb49e76a0e8fbee6c`，开发版 `05d632c3961205f31ef21c2db6819acc26f3b8500a5cd38f03e8ea1642f2ae20`。

不含主密钥、外部凭据、实际 IoTDB 快照、异构迁移、故障后新增数据合并、Windows 服务或现场验收。真实交付仍须按[备份说明](../backup.md)进行历史一致性、密钥、停机窗口和增量保全验证。
