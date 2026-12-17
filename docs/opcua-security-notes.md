# OPC UA 安全能力的当前边界

Mini SCADA 现支持两种 OPC UA 连接：① 显式允许的匿名无安全策略（SecurityPolicy None），仅用于隔离测试网络；② 证书化安全通道（Basic256Sha256 + Sign/SignAndEncrypt）；用户名密码**只允许 SignAndEncrypt**，并须通过端点用户名令牌策略检查（令牌策略不能为 None，且必须匹配 Basic256Sha256），仅支持匿名的端点会拒绝用户名会话而非降级；连接编辑页提供用户名/密码/客户端私钥 PEM 凭据表单，后端保存凭据前再次校验安全模式。服务端证书以 SHA-256 指纹固定信任；用户名密码仅在证书固定和安全通道建立后才发送。不要把匿名 None 模式用于真实凭据或生产安全。

当前依赖 `github.com/gopcua/opcua v0.9.5`（[上游发行说明](https://github.com/gopcua/opcua/releases/tag/v0.9.5)）。Mini SCADA 使用该库作为 OPC UA 客户端；上游同版本公告区分客户端（[GHSA-j7fm-9qq8-2q35](https://github.com/gopcua/opcua/security/advisories/GHSA-j7fm-9qq8-2q35)、[GHSA-4p79-qhmm-w2hf](https://github.com/gopcua/opcua/security/advisories/GHSA-4p79-qhmm-w2hf)）和库内服务端（[GHSA-28g2-pxrf-9r9x](https://github.com/gopcua/opcua/security/advisories/GHSA-28g2-pxrf-9r9x)、[GHSA-mjc9-gr9x-69f3](https://github.com/gopcua/opcua/security/advisories/GHSA-mjc9-gr9x-69f3)）的修复。本次升级不代表已完成现场安全验收或验证会话与发现证书逐字节一致。

上游 gopcua 的证书验证是**持有证明**（服务端用对应私钥对 nonce 签名）而非**信任校验**：`CreateSession` 使用响应里的 `ServerCertificate` 验签，并未先与已固定的发现证书比较。因此 Mini SCADA 在 `drivers/opcua/secure.go` 的 `newSecureClient` 中，于**发现阶段**把 `GetEndpoints` 返回的 `ServerCertificate` 的 SHA-256 与配置指纹比对，不匹配即失败，再以该已固定证书建立通道、加密 OPN 与用户名密码；配置 `signAndEncrypt` 后若服务器未广告对应策略/模式，`SelectEndpoint` 找不到匹配即拒绝，绝不降级到 None。

**仍记录的信任检查缺口**：会话阶段（`CreateSession` 响应）的 `ServerCertificate` 只做持有证明，未显式与已固定的发现证书逐字节比较。由于安全通道（OPN）已用固定指纹证书的公钥加密，攻击者无法解密 OPN 或建立对称通道，实际风险受通道加密约束；若要更严格可 fork gopcua 在 `CreateSession` 处比对指纹。此处不宣称已做攻击复现。

已完成隔离模拟验证（`secure_test.go`、`cert_trust_test.go`）：可信证书 + 用户名密码成功读取；错误服务端指纹失败；服务器只广告 None 时拒绝降级；**证书有效期窗口（未生效/已过期）、RSA 公钥、digitalSignature 与 keyEncipherment 用途均校验**（`verifyServerCertAt`），过期固定证书无法构造安全客户端。证书/CRL 检查：管理端 `POST /settings/certificate/inspect` 可把单个证书或 CRL 的 PEM 转成 SHA-256 指纹与元数据（含是否过期、吊销序列号），用于填写固定指纹与 `serverCrlPem`；该接口只解析，不做信任决策，拒绝私钥与多 PEM 块。证书吊销：`serverCrlPem` 可提供 PEM X.509 CRL；`serverCaCertPem`（可选）提供 CA 证书时，发现阶段会先验证叶子证书由该 CA 签发，再验证 CRL 由同一 CA 签名；没有 CA 配置时按自签名叶子证书校验 CRL。CRL 有效期、序列号吊销均失败关闭。测试覆盖 CA 签发 CRL、未配置 CA 时拒绝 CA CRL、错误 CA/吊销、服务端重连换证书必须失败。OCSP 与自动拉取 CRL 未实现（需外部服务），OPC UA 亦可使用信任列表替代。尚未完成：真实证书链/CRL 分发、会话与发现证书逐字节一致性、真实服务器互操作与现场安全验收。

`internal/secret` 提供 AES-256-GCM 加密封装，已用于 MQTT、HTTP 凭据；`SealOPCUA`/`OpenOPCUA` 现加密 OPC UA 的用户名、密码与客户端私钥（`ClientKey`，绑定连接 ID，密文不可跨记录挪用）。客户端证书 `ClientCertPEM` 是公开材料、存于 options_json；客户端私钥是秘密、只进 secret_blob。调用方须提供密码学随机生成的 32 字节密钥，以独立于数据库的安全方式保管；重启时加载同一密钥。`Seal`/`Open` 的 context 应稳定且唯一地绑定连接 ID 和字段，例如 `connection:<id>:credentials`，避免密文被移动到其他记录。绝不记录密钥或明文，也不应将其提交到代码库。备份和迁移需同时安全保全密钥；密钥丢失后密文无法恢复，必须重新录入凭据。密钥轮换应在新旧密钥均可用时逐条解密、重加密并事务性替换，当前组件不自动完成轮换或密钥管理。

## 订阅采样（可选）

连接选项增加 `sampleMode`：

- `poll`（默认）：按测点 scanMs 显式读取，行为不变；
- `subscription`：建立只读 MonitoredItem 订阅，服务器发布变化即写入实时/历史；发布间隔由服务器决定，测点 scanMs 仅作参考。

订阅只调用 Read/Browse/CreateSubscription/CreateMonitoredItems，不调用任何写服务。订阅通知保留 OPC UA 状态码严重级别：Good→good、Uncertain→uncertain、Bad→bad；即使通知仍带可解析值也不会升级为 good，实时缓存、历史 sink 与画面质量提示均使用该质量。连接失败会标记全部测点 bad 并以 1–30 秒指数退避重连；停止/删除连接会取消订阅并关闭会话。真实设备的安全策略、服务器发布队列与断线重连仍需目标环境验收。

新建连接表单可选择采样方式；编辑页可在连接选项 JSON 中设置。嵌入 OPC UA 服务测试：`drivers/opcua/subscribe_test.go`（初始值与值变化通知）和`internal/collector/collector_subscription_test.go`（采集器端到端）。

