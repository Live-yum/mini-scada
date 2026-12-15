# SceneDocument V1：场景存储契约

[机器可读 JSON Schema](../schemas/scene-document.v1.schema.json) | [跨端回归样例](../schemas/testdata/scene-document-v1-samples.json)

## 适用范围

Schema 描述草稿保存、HT/MGP 转换后写入和画面版本持久化使用的 **SceneDocument**。它描述 `scene` 载荷，不是 API 的响应包裹、MGP 转换 manifest、屏幕记录的乐观锁 `version`，也不是 Leafer 节点或运行时样本。

- 当前只支持 JSON 整数 `"schemaVersion": 1`。缺失、`null`、字符串 `"1.0.0"`、数值 `2` 及其他未知版本不写入草稿；现有草稿不变。不要自行改写版本号。
- 原生文档应写出 `canvas`、`mode` 和 `layers`、`assets`、`objects` 数组。Go 仍接受部分早期存储文档省略或以 `null` 表示空集合；浏览器编辑/发布视图需要可绘制的显式 `objects` 数组，不把这个兼容输入当成新文档生成格式。
- 图元的 `parentId` 可省略或为 `null`；`transform` 是 6 个数的仿射变换；`pivot` 可省略或为 `null`，否则是两个 0–1 的归一化数值。旧图没写画布适配字段时沿用历史默认。有值的 `fit`、`align`、`overflow` 必须采用列举项，显式空值不是省略。
- `compat`、`sourceRef`、原始导入字段及其他扩展属性为**开放**集合，不因新增 Schema 被丢弃，也不因能保存就获得运行能力。已知对象/绑定/动作类型仍受 Go 白名单约束。不要将审计建议中的 `industrial.pump`、对象级版本或任意表达式当成已实现的 V1 功能。
- 保存与版本存储保留原始 JSON；公开发布画面的返回值是经过现有白名单处理的只读投影，可能不含导入元数据或完整资源记录。要备份/迁移场景，使用版本导出或受权草稿，不用运行页投影回写源文档。

## 结构与语义不是同一层

JSON Schema 用于编写者与测试验证标准 JSON 结构。**Go `scada.Validate` 及其草稿/发布服务仍是接受判定的唯一服务端入口**。Schema 检查通过不代表一定可保存或发布。例如图层、父子引用和环、绑定属性/触发器唯一性、声明与使用的资源一致、文件校验、点位存在与可见性、发布确认、容量上限仍由 Go 处理。图元结构上限 100,000；发布另有 10,000 图元和 1,000 个绑定点上限。HTML/运行交互不是 schema 验证能力。

### 草稿的两个不同字节限制

- [HTTP 保存](../internal/transport/draft_size_test.go)：已知 Content-Length 的整个 JSON 请求体（含版本、外层字段和空白）最多 8 MiB，即 8,388,608 字节。比上限小 1 字节及恰好等于上限均可提交合法请求；多 1 字节返回 413，不推进版本。
- [服务层保存](../internal/scada/draft_size_test.go)：传入 SaveDraft 的原始场景 JSON 最多 16 MiB，即 16,777,216 字节。小 1 字节及恰好等于上限均可接受合法场景；多 1 字节会被拒绝，旧草稿和已发布版本不变。

两个限制不能相加。HTTP 客户端应按最终序列化请求体的 UTF-8 字节数预检，不能按字符数、压缩包大小或服务层上限推算。这组测试不代表所有分块传输方式都已验收。

标准 Schema 的 integer 概念无法保留 JSON 数字的字面拼法，例如 `1.0` 与 `1e0` 可被视为整数；Go 解码到 `int` 还要求版本使用字面整数 `1`。同理，Go 还会按字节限制 UTF-8 图元 ID，而 Schema 的长度按字符计数。客户端应使用正常的 V1 JSON，不依赖 Go 对非规范输入的宽松解码细节。前端内部编译器处理已接受的场景及编辑器模型碎片，不替代此服务端版本验证。

## 演进规则

1. 可选新字段只能在缺失时保留旧语义，并配备旧样例、导入样例和草稿往返测试；开放字段不表示前端已支持对应图元或动作。
2. 删除字段、改变类型或语义需新增整数版本和独立 Schema，确定支持矩阵，并提供版本显式、可检测失败的迁移。保留原始版本供回滚，不覆盖已有历史或已发布快照。
3. 当前没有 V2 或自动迁移链。若出现未知版本，保留源文件，并用支持该版本的工具处理，不对原文件改版本号再强行导入。

## 验证

```sh
go test ./internal/scada -run SceneDocument
(cd web && npm test -- tests/sceneDocumentContract.test.mjs)
```

使用已安装的 Python `jsonschema` 可交叉验证 Draft 2020-12 文件与全部共享样例（不是应用或 CI 的新增运行依赖）：

```sh
python - <<'PY'
import json
from pathlib import Path
from jsonschema import Draft202012Validator
schema = json.loads(Path("schemas/scene-document.v1.schema.json").read_text())
Draft202012Validator.check_schema(schema)
validator = Draft202012Validator(schema)
for case in json.loads(Path("schemas/testdata/scene-document-v1-samples.json").read_text()):
    errors = list(validator.iter_errors(case["scene"]))
    if bool(errors) == case["valid"]:
        raise SystemExit(f"{case['name']}: unexpected result: {[e.message for e in errors]}")
PY
```
