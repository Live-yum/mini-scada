# IoTDB 本地容器示例

此示例只用于本机隔离开发和联调。它单独启动 IoTDB，不包含 Mini SCADA 程序、MGP 转换器、安装器或备份，也不是完整离线交付包。配置参考 [Apache IoTDB 官方容器说明](https://hub.docker.com/r/apache/iotdb)，固定为官方 2.0.12 standalone 的 Linux amd64 镜像 ID，仅用于本机与隔离 CI。此版本修复 [Apache 公告 CVE-2026-60076](https://lists.apache.org/thread/z99pg99hfhq0zmlflmj6prfxk1yrpd0n) 涉及的 IoTDB 服务问题；不代表镜像内全部操作系统与依赖均无已知问题。

示例只将 6667 映射到宿主机回环地址，使用独立 Compose 网络和两个持久卷，未启用 `privileged`，并设置 2 GiB 内存上限。回环绑定不等同数据库安全隔离；Docker 管理员和具有相应网络访问能力的本机进程仍可能访问服务。镜像初始账号和权限必须由部署者按官方流程处理；不要在共享或生产网络中使用默认凭据。当前 Mini SCADA 历史连接尚未完成生产级传输安全验收。

## 准备并启动

需要预先安装支持 Linux amd64 容器的 Docker Engine 和 Compose，并预先准备以下本地镜像 ID。配置使用 `pull_policy: never`，运行时不会自动下载：

```text
sha256:e0dd828d307f3091ff81075c36d78750d751f62fea2a1d4705d4e2e02fd71f8f
```

本机来源的仓库摘要为 `apache/iotdb@sha256:eb4c53cc11ba7ce4c502602ee2a5f377a41be81c040ff7064e9c96bbbf9ec9fd`。镜像归档可使用 `docker image load --input <归档文件>` 导入；导入会设置归档中的镜像标签，目标机若已有同名标签应先检查，以免意外改变它的指向。在项目根目录确认目标机器可按本地镜像 ID 找到镜像；离线导入后也必须重新核对 ID，不能只根据可变标签判断内容一致。镜像离线转运及目标机器安装尚未在本示例中完成验收。

```powershell
docker image inspect 'sha256:e0dd828d307f3091ff81075c36d78750d751f62fea2a1d4705d4e2e02fd71f8f'
docker compose -f deploy/compose/iotdb.compose.yaml -p miniscada-local config --quiet
docker compose -f deploy/compose/iotdb.compose.yaml -p miniscada-local up -d --no-build --pull never
```

默认宿主端口是 `127.0.0.1:6667`。如有冲突，可在启动前设置 `MINISCADA_IOTDB_PORT`，同时让 Mini SCADA 使用相同的端口。例如 PowerShell 中设置 `$env:MINISCADA_IOTDB_PORT='18667'`。不要把该端口改为对外监听以绕过当前的本地开发限制。

启动容器不代表数据库已就绪。查看 `docker compose -f deploy/compose/iotdb.compose.yaml -p miniscada-local logs iotdb`，再使用受控账号验证实际读写。Mini SCADA 需配置 `MINISCADA_IOTDB_HOST=127.0.0.1`、相同的 `MINISCADA_IOTDB_PORT`、`MINISCADA_IOTDB_USER` 和 `MINISCADA_IOTDB_PASSWORD`；凭据由操作者安全注入，不要提交到仓库或写入命令历史。

## 停止、重启与数据

先停止 Mini SCADA 采集并确认其退出，再停止数据库：

```powershell
docker compose -f deploy/compose/iotdb.compose.yaml -p miniscada-local stop
```

重新启动同一容器可使用 `docker compose -f deploy/compose/iotdb.compose.yaml -p miniscada-local start`；如使用自定义端口，应在新终端重新设置同一个 `MINISCADA_IOTDB_PORT`。数据和日志在项目对应的 Docker 卷中；停止容器不会清空这些卷。不要把卷删除、容器重建或网络地址变化当作无损操作。IoTDB 对节点地址和数据恢复有自身要求，跨主机迁移及重建须按对应版本官方流程进行，并先完成备份与恢复演练。配置、资源和历史的备份边界见 [备份与恢复](backup.md)。

2.0.11 旧版的本机验证见 [IoTDB 回环记录](verification/iotdb-loopback.md)。2.0.12 隔离验证使用新建临时卷，不将已有卷切换到新版本；这不覆盖目标机离线镜像导入、其他架构、存量卷升级、生产权限或长期运行。
