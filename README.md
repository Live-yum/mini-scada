# Mini SCADA

Mini SCADA 是一套面向本机部署的只读工业监控平台。用浏览器接入测点、编辑组态画面、发布实时看板，并在同一工作台查看历史趋势与报警。Go 服务内嵌前端和数据库迁移，运行已构建的服务无需 Node.js。

[使用手册](docs/user-guide.md) · [API 定义](api/openapi.yaml) · [离线构建](docs/offline-build.md) · [部署边界](docs/deployment-boundary.md) · [MIT 许可](LICENSE)

开发入口见 [项目规则](AGENTS.md)、[界面基线](DESIGN.md)、[现行规格](openspec/specs) 和 [验收台账](docs/verification/feature_list.json)。在 web 目录运行 `npm run verify:connections` 验证连接管理，或运行 `npm run verify:workbench` 验证管理端、组态和运行页的主要流程。

本地复验见[工作台与预览包](docs/verification/workbench-20261221/README.md)、[图纸导入与恢复](docs/verification/mgp-corpus.md)及 [Windows 长期演练手册](docs/verification/Windows-长期演练.md)。

## 功能

| 模块 | 能力 |
| --- | --- |
| 数据采集 | 仿真、Modbus TCP/RTU、OPC UA、MQTT 和 HTTP JSON，只读采样、质量状态及点表导入 |
| 组态编辑 | 图元、连线、分组、图层、对齐、缩放、撤销重做、导入和版本管理 |
| 实时画面 | 文字和颜色绑定、受限动效、只读分享、缩放、平移及窗口适配 |
| 历史与报警 | SQLite 配置、可选 IoTDB 历史、有界补传、查询导出、阈值报警与确认 |
| 运维 | 审计、诊断、备份恢复、导入原件和资源管理 |

系统不提供设备控制写入或任意脚本执行。报警确认只记录处理状态。请先使用仿真数据检查显示、单位、质量与报警逻辑，再接入获授权的数据源。

## 快速启动

准备 Git、Go、Node.js 和 npm。可按 CI 使用 Go 1.27.5、Node.js 24.24.0 和 npm 11.21.3。前端工具支持 Node 22.12+（仅 22.x）、24.x 或 26+，推荐与 CI 一致。首次构建需要下载依赖。在终端执行以下命令。

```sh
git clone https://github.com/Live-yum/mini-scada.git
cd mini-scada
cd web
npm ci
npm run build:prod
cd ..
go run ./cmd/server
```

打开 [本机工作台](http://127.0.0.1:8080)。首次使用空数据目录时自行创建管理员账号，密码至少 12 字节。没有预设登录密码。按 Ctrl+C 停止前台服务。

### 制作第一张画面

1. 进入物联网管理，创建仿真连接和一个数值测点，设置仿真参数后启动采集。先在实时数据中确认读数和质量。
2. 进入可视化的组态开发页，新建图纸。在工具栏选择文字工具，点击画布放置文字。
3. 选中文字，在属性区将文本绑定到刚创建的测点，设置小数位和单位。按住 Ctrl 滚动鼠标滚轮可缩放画布。
4. 保存草稿，检查发布前提示并发布。通过“打开运行画面”查看实时值。后续草稿修改需重新发布才对运行页生效。

运行页路径为 `/view/<slug>`，默认要求登录。按需签发只读分享令牌，避免在日志、截图和仓库中保存令牌。详见[运行绑定](docs/runtime-bindings.md)、[视口设置](docs/runtime-view-layout.md)和[版本导出](docs/screen-version-export.md)。

## 配置与维护

在启动进程前设置环境变量。使用独立的工作目录或指定绝对数据路径，避免服务重启后误用空目录。

| 环境变量 | 用途 |
| --- | --- |
| `MINISCADA_LISTEN` | 默认 `127.0.0.1:8080`，仅限回环 IP |
| `MINISCADA_DATA` | 默认 `data`，保存配置数据库、导入原件和资源，同一目录限一个运行实例 |
| `MINISCADA_IOTDB_HOST`、`MINISCADA_IOTDB_PORT` | 可选历史库，默认端口 6667 |
| `MINISCADA_IOTDB_USER`、`MINISCADA_IOTDB_PASSWORD` | 历史库凭据，由运行环境提供 |
| `MINISCADA_MGP_LANGUAGE_FILE` | 可选外部语言表，见 [MGP 导入](docs/mgp-go-conversion.md) |

未配置历史库也可以使用实时画面。启用历史后，历史库不可用期间的补传队列有容量限制。请监控积压情况，按需配置[历史保留](docs/history-retention.md)。[本地 IoTDB](docs/iotdb-local-container.md) 可用于开发验证。

### 构建与备份

先完成前端生产构建，再在仓库根目录执行以下命令。Windows 可为输出文件加上 `.exe` 后缀。

```sh
go build -trimpath -o mini-scada ./cmd/server
go build -trimpath -o scadactl ./cmd/scadactl
go run ./cmd/scadactl --help
```

升级前停止服务并完成[备份与恢复验证](docs/backup.md)。单张画面 ZIP 不包含完整配置、凭据和历史库。主密钥和数据库凭据需另行保管。另见 [Windows 服务](docs/native-service.md)、[导入原件](docs/import-originals.md)和[资源回收](docs/assets-orphan-gc.md)。

## 开发与测试

| 路径 | 内容 |
| --- | --- |
| `cmd/` | 服务入口与维护命令 |
| `internal/`、`drivers/` | 采集、存储、转换、业务逻辑和 HTTP 接口 |
| `web/src/` | Vue 3、TypeScript 和画布渲染 |
| `web/tests/`、`web/e2e/` | 单元测试及浏览器场景 |
| `api/`、`schemas/`、`migrations/` | API、数据格式与数据库迁移 |
| `docs/`、`scripts/`、`tools/` | 文档、构建脚本和验收工具 |

从已完成快速启动构建的仓库根目录运行以下检查。源码检查使用 Python 3，校验 Git 暂存区的路径和测试样例摘要。浏览器测试会启动独立的临时服务。

```sh
python scripts/check_source_tree.py
go test -p 3 ./...
cd web
npm run boundaries
npm test
npx playwright install chromium
npm run e2e -- --project=chromium
```

贡献代码时请附上复现步骤、相关测试和行为变化说明。仅使用合成样例，勿提交现场图纸、点表、用户目录、令牌、数据库、原始日志或备份。参考[前端分层](docs/frontend-scene-boundaries.md)、[画面模型](docs/scene-document.md)及[浏览器测试](web/e2e/README.md)。

## 常见问题

- **找不到 web/dist**　Go 在编译时嵌入前端。先运行前端生产构建，修改前端后重新构建并重启服务。
- **数据目录已被占用**　检查是否已启动 Windows 服务或另一个终端实例。停止原实例，或为测试进程指定独立的数据目录和监听端口。
- **运行页没有数值**　依次检查采集状态、点位质量、绑定和当前发布版本。导入得到的候选点需要人工确认。

## 许可

项目代码采用 [MIT](LICENSE)，允许商用和修改，分发时保留版权与许可声明。第三方依赖和字体遵循各自许可，详见[第三方清单](docs/third-party-licenses.md)及[字体许可](internal/mgp/render/fonts/OFL.txt)。
