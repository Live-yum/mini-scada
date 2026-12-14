# API 与数据契约对照（A2）

完整请求/响应定义见 [api/openapi.yaml](../api/openapi.yaml)；契约测试见 `internal/transport/contract_test.go`。既有客户端使用的路由一律保留原路径，不重命名；差异以“实现路径”列出。

## 统一约定（契约 §1）

| 约定 | 实现情况 |
|---|---|
| 前缀 `/api/v1`，UTF-8 JSON | 已实现 |
| 成功 `{data,requestId}`、列表 `{items,total,page,pageSize}` | 已实现 |
| 错误 `{error:{code,message,details},requestId}` | 已实现；`details` 已在分页、登录/初始化、连接/点位主校验输出 `{field,reason}`；**配置已保存但采集器同步失败的 500 `COLLECTOR_ERROR` 也输出 `{field:"collector",reason:"sync_failed"}`（B13，见文末）**，其余接口暂为空数组（见缺口） |
| ID 32 位小写 hex UUID、不可变 | 已实现（`random(16)` 字节 → 32 hex） |
| 时间 RFC3339 UTC | 已实现为 RFC3339Nano（纳秒精度，契约写毫秒；不视为冲突，消费方按 RFC3339 解析） |
| int64 十进制字符串、坏值 null | 已实现（值层 int64 为十进制字符串；bad/unknown/stale 值为 null） |
| 列表 page=1、pageSize=20、最大 200 | 已实现（设备标签聚合 `GET /points/device-labels` 默认 pageSize=50，上限同为 200；见文末 2026-12-11 节） |
| 状态码 400/401/403/404/409/413/422/429/500/503 | 400/401/403/404/409/413/429/500/503 已实现并有契约测试；**导入解析失败已改用 422**（`/imports/stage` 转换/解析、`/imports/version` 包解析/摘要/资源校验）；路径安全、配额等保持 400/413 |
| 可变配置 version + expectedVersion，冲突 409 | 已实现：连接/测点 PATCH、DELETE、画面草稿/发布/恢复、批量（逐项 version）、导入映射/提交/取消均携带 expectedVersion，缺失 400、不匹配 409 |
| 导入 Idempotency-Key | 已实现（A3）：`POST /point-imports/{id}/commit` 与 `POST /imports/{id}/commit` 支持可选 `Idempotency-Key`；同键同请求重放结果不重建，同键不同请求 409，失败不留记录，记录 24 小时过期（表 `idempotency_keys`） |
| 异步任务 202 + task id | **在线备份已用**：`POST /backups` 返回 202 + task id；**导入兼容层已用**：`POST /imports` 返回 202 + task id，`GET /import-tasks/{id}` 查询（内部仍调用现有同步暂存处理，任务状态在内存中） |
| 日志/导出不含密码、token、原始报文 | 已实现（审计脱敏、凭据只写不回显；契约测试断言响应无凭据/堆栈） |
| 请求体上限 413 | 已实现（JSON 8 MiB 上限，超出返回 `PAYLOAD_TOO_LARGE`） |

## 路由对照（契约 §3）

| 契约路由 | 实现路径 | 状态与缺口 |
|---|---|---|
| POST `/auth/setup`,`/auth/login`,`/auth/logout`,`/auth/password`；GET `/auth/me`,`/auth/csrf` | 同路径 | 已实现；setup 仅本机；登录限流 5 次/分钟 → 429；12h 会话、改密断旧会话见 A4 复核 |
| GET `/overview`,`/health/live`,`/health/ready`,`/settings`,`/logs`；PATCH `/settings` | `/overview`、`/health/*`、`/settings`、`/logs`（连接状态日志：时间/连接/状态筛选，B1 起 `GET /connections/{id}/logs` 复用同一筛选与脱敏）同路径；操作记录为 GET `/audit` + POST `/audit/export` | PATCH `/settings` **已实现（F1，2026-12-09）**：持久化 `timezone`（IANA 校验）与 `historyRetentionDays`（1–36500）；**每次写入都必须带 `expectedVersion`（首次写入声明 `0`；缺失 400，版本不符 409）**，避免盲目写入覆盖并发修改；`GET /settings` 增加 `system`（设置与版本），`ttl.status` 按配置天数判定（matching/custom/unconfigured/unavailable）且只报告不修改；新增 `POST /settings/test` 只读探测已配置依赖（iotdb available/unavailable，未配置 503，并发 429）。健康响应已限制敏感信息；`/logs` 与 `/audit` 均为固定词表脱敏并各 1 万行轮转 |
| `/connections` CRUD；POST `/{id}/start`,`/stop`；PUT `/{id}/credentials`（MQTT 密钥，仅写入） | GET/POST `/connections`；GET/PATCH/DELETE `/connections/{id}`；POST `/{id}/start`,`/stop`,`/restart`,`/test`,`/duplicate`,`/{id}/browse`,`/{id}/discover-cancel`,`/{id}/mqtt-preview`；GET `/{id}/status`,`/{id}/logs`,`/{id}/points` | `/restart`、`/test`、status/logs、连接级点表、不复制密钥的复制均已实现（B1）；OPC UA 浏览与取消已实现（B2，限深 1–5、限量 1–500、只读层级遍历），Basic256Sha256+Sign/SignAndEncrypt 证书通道与用户名密码已实现（服务端证书 SHA-256 固定、禁止降级、校验有效期与密钥用途），证书吊销与会话证书逐字节比对未实现；MQTT 消息候选预览（`/mqtt-preview`，≤50 条/≤15 秒、只读）与连接级限点/限速已实现（B4）；options 内密码仅写入、返回 hasSecret |
| `/points` CRUD；POST `/points/batch-update`,`/points/batch-create`；GET `/{id}/references` | GET/POST `/points`；GET/PATCH/DELETE `/points/{id}`；POST `/points/batch`；GET `/{id}/references`；GET `/points/device-labels`（2026-12-11 新增） | 字段（含 precision/scale/offset/limits/description/deviceLabel/aliases）已齐；批量为单路由 `/points/batch`（**路径差异**，显式 IDs/版本，enabled/history/deadband/scanMs/deviceLabel，冲突整体回滚）；列表支持 connectionId/type/enabled/q/deviceLabel 筛选且 item 含 deviceLabel；设备标签聚合为只读端点（不新增设备实体、不改 schema）；就地改类型 400 并指引新建 |
| POST `/point-imports/preview`,`/{id}/commit`；GET `/{id}`、`/points/export`、`/points/template` | 同路径，另有 `/points/export.xlsx`、`/points/template.xlsx` | 已实现；冲突默认跳过、整批事务提交（逐画面部分成功属 D4） |
| POST `/values/latest` | 同路径 | 已实现；最大 1000 点/次 |
| POST `/values/history` | 同路径 | 已实现；≤20 点、≤10000 结果、游标分页、raw/aggregate |
| POST `/values/history/export` | 同路径 | 已实现；CSV UTF-8、防公式注入、超限拒绝 |
| GET `/value-stream`（WS） | 同路径 | 周期读取最新值生成增量；C3 已补快照/增量 `seq`、`watermark`、`resync`、`removed` 与应用层心跳；画面专用流与令牌授权属 E5 |
| `/screens/folders` CRUD | GET/POST `/screens/folders`；PATCH/DELETE `/screens/folders/{id}` | **已实现（E1，2026-12-08）**：同父目录重名 409、缺失父目录 404、层级上限 8、移动防环（自身/子孙 409）、非空（含子目录或画面）删除 409、`expectedVersion` CAS；`POST /screens` 接受 `folderId`，`GET /screens` 返回 `folderId` |
| `/screens` CRUD；GET `/{id}/draft`；PUT `/{id}/draft`；GET `/versions`,`/versions/{versionId}`；POST `/{id}/preview`,`/publish`,`/unpublish`,`/restore`,`/duplicate` | GET/POST `/screens`；GET/PUT `/screens/{id}/draft`；GET `/screens/{id}/versions`；GET `/screens/{id}/versions/{versionId}`；GET `/screens/{id}/preview`；PATCH/DELETE `/screens/{id}`；POST `/{id}/publish`,`/unpublish`,`/{id}/duplicate`；POST `/{id}/versions/{versionId}/restore` | 已实现草稿/版本/发布/恢复（恢复=由旧版建新草稿）；E1 补充：PATCH 改名/移动（同目录重名 409、发布后改 slug 409、expectedVersion 冲突 409）、DELETE（已发布或仍被跳转引用 409）、duplicate（复制场景/资源引用/绑定/跳转，源不变）、版本详情；preview 为 GET（**路径差异**）。仍缺目录树 CRUD（folders）与缩略图。 |
| POST `/{id}/assets`；GET `/{id}/assets/{hash}`；POST `/{id}/export` | 同路径 | 已实现；导出为单版本 ZIP |
| POST/GET/DELETE `/{id}/tokens`… | POST/GET `/screens/{id}/tokens`；DELETE `/screens/{id}/tokens/{tokenId}`；POST `/runtime/{slug}/exchange` | **已实现（E5，2026-12-08）**：令牌仅签发时返回一次明文、库内只存 SHA-256；**令牌绑定签发时 published_version_id**，`exchange` 与 `viewAuth` 均校验当前发布版本，重发布/取消与撤销同事务；未发布画面 409；可选 1–8760 小时过期；撤销同时删除已交换会话；`exchange` 仅同源、限速，换取 HttpOnly/SameSite=Lax、Path 限定到该画面的 Cookie，只读会话每次有效 12 小时，运行页通过同源 POST `/runtime/{slug}/renew` 自动续期，始终受链接到期、撤销和发布版本限制；视图 Cookie 无法访问管理 API、无法跨画面 |
| GET `/runtime/{slug}/scene`、`/{slug}/assets/{hash}`；POST `/{slug}/exchange`,`/latest`,`/history`；GET `/{slug}/stream` | GET `/runtime/{slug}/scene`、`/assets/{hash}`、`/preview`、`/values`、`/point`、`/history`、`/navigation`；POST `/runtime/{slug}/exchange` | 只读运行查询已实现；latest/history 为 GET（**路径差异**）；`exchange` 令牌交换已实现（E5），运行时路由改由管理员会话或画面作用域会话授权，并带 `Content-Security-Policy: frame-ancestors`（默认 `'self'`，可用 `MINISCADA_FRAME_ANCESTORS` 显式放行来源）；画面专用 `/stream` WS 已实现（E5，绑定集固定、subscribe 拒绝、撤销令牌断流） |
| POST `/imports`…`/validate`,`/retry`…；GET `/preview`,`/diagnostics`,`/report` | POST `/imports`（202 兼容任务）、`GET /import-tasks/{id}`、`/imports/stage`、`/imports/preview`、`/imports/{id}/mappings`、`/commit`、`/cancel`；GET `/imports`、`/imports/{id}`、`/imports/{id}/screens/{screen}/scene|candidates|assets/{hash}`、`/imports/{id}/candidates/{candidate}/matches` | stage 承担文件上传（**路径差异**）；`POST /imports` 为兼容异步包装（内部同步暂存）；独立 `/validate` 异步阶段与 `/retry` **未实现**（D4）；**候选匹配排序已扩展（D5，2026-12-09，未限定连接的代码/地址精确与规范化匹配）**；**`/report` 已实现（D5，2026-12-09）**：`GET /imports/{id}/report` 返回逐画面候选总数/已确认/待确认、诊断按严重度与代码聚合、未解析候选（≤500 条带 truncated）与映射数；**批量确认** `POST /imports/{id}/mappings/batch` 单事务处理 1–100 个 confirm/revoke（候选不可重复，任一无效整批回滚，批次版本 +1）；**逐画面提交** `POST /imports/{id}/commit/per-screen` 支持逐画面事务与 `nameConflict: fail|skip|rename` 冲突策略（skip 记 skipped 并写诊断、rename 仅对冲突字段加序号、overwrite 按 slug 覆盖既有草稿且不动已发布指针）；**画面版本 ZIP 回导** `POST /imports/version` 已实现（生成暂存批次，不直接建画面） |
| `/forwarders` CRUD（P1） | — | **未实现**，待确认是否纳入交付（F4） |
| POST `/backups`… | POST `/backups`、GET `/backups`、GET `/backups/{id}`、GET `/backups/{id}/download`、POST `/backups/{id}/restore` | 在线备份/恢复任务已实现（202 + task id；SQLite VACUUM INTO + 素材/原件，状态/下载/校验；恢复到新目录需 `confirmStopped`，禁止写入当前数据目录；IoTDB 快照不在内）。**输入硬化（2026-12-09）**：`POST /backups` 与 `POST /backups/{id}/restore` 的损坏/未知字段请求体一律 400（不再静默默认为默认值）；恢复目标统一 `Clean`+`Abs` 后按路径元素比较，Windows（及默认大小写不敏感的 macOS）额外按大小写不敏感比较，大小写变体或 `..` 形式不能绕过“禁止位于当前数据目录内” |

未实现路由不提供 mock；上述“路径差异”均保留既有客户端兼容，不做重命名。跨 Origin 与令牌防护见 E5 实施计划。B4 现状（2026-12-08）：MQTT 测点主题支持受限通配符（≤8 级、≤2 个通配层，`+` 独占一层、`#` 仅末层）；连接级 `maxPoints`/`maxMessagesPerSecond` 生效（建点超限 409 `POINT_LIMIT`，**上限检查与 INSERT 在同一事务内复核，并发建点不会超额**；运行期超限计 bad/丢弃并计入 `GET /settings` 的 `mqtt` 字段，采集器复核后将连接状态置 `error` 并计数）；`POST /connections/{id}/mqtt-preview` 返回真实报文与候选字段；HTTP 支持 HTTPS 自定义 CA（`caPem`）、Bearer/Basic 受控认证（加密只写不回显）、只读查询 POST（`method=POST`、`body` 必须为 JSON ≤64 KiB）与自定义请求头（保留头不可覆盖）。`GET /settings` 增加只读 `ttl`（IoTDB 保留期诊断）与 `mqtt`（限速丢弃/超限）两部分。

## 契约测试覆盖（`internal/transport/contract_test.go`）

成功信封与 requestId、无效字段 details、未登录 401、CSRF 403、分页形状与越界 400、404、409、413、429、503（历史库不可用）以及响应无凭据/堆栈泄露，均已对真实路由验证。OpenAPI 文档描述与测试一致性在改动接口时须同步维护。


## 2026-12-09/10 错误映射收紧（R6/F-12）

- 分类器位于 `internal/transport/http/failure.go`，`internal/scada/http.go` 只注入业务错误谓词（`errors.Is`）并保留薄封装，避免 transport 反向依赖领域包。
- 已知业务冲突（版本/名称/引用等，由领域包注入的谓词识别）保持既有 **409** 与业务文案；publish warnings 为 **409 PUBLISH_WARNINGS** 固定文案；`sql.ErrNoRows` → **404**；请求体过大/格式错误 → **413/400**。
- 约束冲突仅按**驱动返回码**识别：SQLite 2067/1555/787（UNIQUE/PRIMARY KEY/FOREIGN KEY）→ **409 CONFLICT** 固定文案；1299/275（NOT NULL/CHECK）→ **400 VALIDATION_ERROR**；其它驱动码/连接/上下文/文件系统错误 → **500 INTERNAL_ERROR**。已删除 “primary key” 等文本子串匹配，业务文案即使包含这些词也不会误判 409。
- **SQL/驱动原文绝不出现在 4xx**：无可检查类型的 SQL/驱动标记文本统一收敛为 **500 INTERNAL_ERROR “服务内部错误”**；仅非 SQL 的业务校验文案保留在 400。回归测试见 `internal/transport/http/failure_test.go` 与 `internal/scada/http_failure_test.go`。
- 客户端不应依赖底层约束错误的 4xx 语义；需要幂等或冲突处理时使用既有 expectedVersion/业务错误码。
- PATCH /settings 自本版本起**始终要求 expectedVersion**（首次文档显式传 0）。

## 2026-12-10 B13 采集器同步失败语义与重应用接口

配置写接口先提交事务、后把配置应用到采集器/历史管线（`collector.Sync` 等）。应用失败时配置**已经保存**，若客户端重发同一写请求会因 `expectedVersion` 已被占用而得到 409，无法完成“只重应用”。本版按 D7 的最小兼容方案补齐语义：

### 500 `COLLECTOR_ERROR` 的 `details`（保留 500 与既有 message）

- HTTP 仍为 **500**，`error.code` 仍为 **`COLLECTOR_ERROR`**，`error.message` 文案与改动前**逐字一致**（如“配置已保存，但采集器同步失败”“测点已保存，但采集器或历史状态同步失败”），既有客户端不需改动；
- `error.details` 固定为 **`[{"field":"collector","reason":"sync_failed"}]`**，含义是“**已保存、未应用**”；
- 共 9 处失败响应改用统一 helper，覆盖的配置写路径：连接启动/停止（`POST /connections/{id}/start|stop`）、重启（`POST /connections/{id}/restart`）、连接编辑/删除、测点创建/编辑/归档、批量测点（`POST /points/batch`）、点位导入提交（`POST /point-imports/{id}/commit`）等提交后需要重新应用采集器配置的接口；
- 客户端处理建议：不要重新提交写请求（会撞版本），提示“重试应用”并调用下面的 resync 端点。

### POST `/api/v1/system/collector/resync`

- **用途**：只把数据库中已保存的配置重新应用到采集器/历史管线；**不写任何配置表、不改变 `version`/配置内容**，因此不会产生版本冲突，也不重复保存配置。
- **鉴权**：管理员会话；修改类请求需同源并携带 `X-CSRF-Token`（与其它管理写接口一致）。
- **审计**：操作以 `action=collector_resync`、`object_type=collector` 记入 `GET /audit` 固定词表（成功 `success`，失败 `failed`）。
- **请求**：无请求体（不读取任何字段）。
- **成功**：`200 {"data":{"applied":true},"requestId":"..."}`。
- **应用失败**：`500` + `code=COLLECTOR_ERROR`、`message="采集器同步失败"`，`details=[{"field":"collector","reason":"sync_failed"}]`；可再次调用本端点重试。
- **采集器不可用**（嵌入式/未启动采集器）：`503 UNAVAILABLE`，`message="采集器不可用"`。
- 前端在保存失败的提示中提供“重试应用”按钮，直接调用本端点。

对应 OpenAPI：`api/openapi.yaml` 的 `/api/v1/system/collector/resync`。

## 2026-12-11 设备标签 API（向后兼容新增）

目标是为设备视图提供只读聚合与标签维护能力，全部基于既有 `points.device_label` 列：**不新增表/列/设备实体，不改数据库 schema**；新参数、新字段、新端点均为**纯增量**，既有客户端与既有测点接口语义不变。SQL 全部使用占位符参数化（含 `instr` 字面量匹配，`% _` 不产生通配语义）。

### 1) GET `/api/v1/points` 新增 `deviceLabel`

- 可选查询参数 `deviceLabel`：**精确匹配**（区分大小写）。空字符串合法，表示只返回未设置设备标签（`device_label=''`）的测点，用于设备视图的“未设置设备”筛选。
- 约束：≤120 UTF-8 字节、UTF-8 合法、不含 NUL；重复参数亦视为非法。非法时返回 `400 VALIDATION_ERROR`，`details=[{"field":"deviceLabel","reason":"invalid"}]`。
- 列表响应每个 item **新增 `deviceLabel` 字段**：未设置时返回空字符串 `""`（字段始终存在，不是 `null`/缺省）。
- 既有 `q`/`connectionId`/`type`/`enabled`/`includeArchived`/分页语义不变，新参数与它们按 AND 组合；归档测点仍由 `includeArchived` 控制。

### 2) 新增 GET `/api/v1/points/device-labels`

- 用途：设备视图左栏聚合。**只统计 `archived=0` 且 `device_label<>''` 的测点**，按标签聚合，不返回测点明细（明细用上面的 `deviceLabel` 过滤）。
- 响应：`200 {"data":{"items":[{"label","count","connectionCount","lastUpdatedMs"}],"total","page","pageSize"},"requestId":...}`
  - `label`：设备标签原文；`count`：该标签下未归档测点数；`connectionCount`：涉及连接数（去重）；`lastUpdatedMs`：该标签下测点 `updated_ms` 最大值（Unix 毫秒）。
  - `total`：过滤后的**标签总数**（不是测点数）；`items` 恒为数组，无命中时为 `[]`。
- 参数：`q` 为标签**子串**过滤（≤120 UTF-8 字节、UTF-8 合法、无 NUL；ASCII 大小写折叠，与 `/points?q` 一致；`% _` 按字面量）；`page` 默认 1；`pageSize` 默认 **50**、上限 200；按 `label` 字典序稳定排序。
- 非法 `page`/`pageSize`/`q`（含重复 `q`）返回 `400 VALIDATION_ERROR`，`details` 中 `field` 分别为对应的参数名。
- 该端点为只读 GET，**不进入审计词表**（审计词表无需新增）。

### 3) POST `/api/v1/points/batch` 新增可选 `deviceLabel`

- 请求体新增可选字段 `deviceLabel`（字符串）：≤120 UTF-8 字节、UTF-8 合法、不含 NUL。
- 语义：**未提供（或缺省/null）保持原值**；**空字符串表示清空**（写入 `''`，不是 NULL）。SQL 使用 `device_label=CASE WHEN ? IS NULL THEN device_label ELSE ? END` 显式表达该语义；其余字段仍用 `COALESCE(?,列)`。
- 与既有 `enabled/historyMode/historyMs/deadband/scanMs` **至少提供一项**；只传 `deviceLabel` 即可单独批量设置/清空标签。
- 显式 ID/版本与冲突整体回滚规则不变：任一版本冲突返回 `409 CONFLICT`，同批次的标签更新一并回滚；成功仍返回 `{"updated":N}`。审计仍使用既有 `point_batch`/`point` 词表，不新增 action。

### 4) 验证

- 新增测试 `internal/transport/device_labels_test.go`：列表 `deviceLabel` 返回/精确与空串过滤/归档组合/120 字节与中文边界/超长·NUL·非法 UTF-8·重复参数 400；聚合口径/count·connectionCount·lastUpdatedMs/`q` 子串与字面量 `%`/字典序/默认 50 与上限/非法分页；批量设置、空串清空、未提供保持、120 字节边界、非法值 400、版本冲突回滚、审计词表不变。
- `gofmt`、`go vet ./internal/transport`、`go test -count=1 ./internal/transport`、`go test -count=1 -race ./internal/transport` 均通过。
- 对应 OpenAPI：`api/openapi.yaml` 的 `/api/v1/points`（`deviceLabel` 参数）、`/api/v1/points/batch`（`deviceLabel` 字段）、`/api/v1/points/device-labels`（新端点）及 `DeviceLabelItem`/`DeviceLabelPage` schema。
