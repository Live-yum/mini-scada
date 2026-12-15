# 源码清单：区分“没有下载”和“没有依赖”

复现于 Linux amd64，Go 1.23.4，依赖锁与 3f440fb 相同。原许可脚本跳过 Go 缓存目录为空的条目，未填满缓存时列出 50 个模块；同一环境的 SPDX 源码清单列出 77 个。少报的 27 项不是被移除的依赖。脚本还可能把 NOTICE 提到的其他软件许可当成本包许可。

## 核对方式

在干净的项目副本上准备锁文件和前端依赖。若已缓存全部 Go 模块，可省略下载步骤。报告写入工作区，交付前审查变更，不要把缓存不全时生成的表直接覆盖已审核的发行清单。

```sh
python3 -m unittest discover -s scripts -p test_license_report.py
go mod download all
python3 scripts/license_report.py
python3 scripts/sbom_report.py
```

- 对比 Go 清单的 **模块路径与版本集合**，不能只看包数。缺少模块目录也列出模块，许可报告标为待核实，SPDX 使用 NOASSERTION。NOTICE 不是自动判定许可的依据，仍需单独检查其分发要求。
- 多个冲突文件、模糊内容或无法识别的文本不自动拼接 AND/OR 表达式。识别器只用于筛查；实际条款、双重许可、源码提供和再分发要求由交付方逐项审核。
- 3 个合成回归在修改前均失败，修改后均通过。本次缓存补齐前后两份 Go 模块路径及版本集合都一致（77 项）。另有 npm 239 项，源码 SPDX 2.3 共 316 项。完整缓存时仍有 23 项 Go 许可需人工核实：9 项模块目录无可识别的常规许可文件，14 项文本不能唯一归类。不得把数量对齐当作许可审核通过。

交付包中的实际运行时、字体、操作系统、镜像、转换器、独立资产及其 NOTICE 另行核对。本文不提供法律判断，也不是已完成的漏洞扫描或可发版结论。

## 更新：先核对模块目录，再核对许可文本

此前记录的“完整缓存”是指模块内容已下载。复查发现 Go 即使在缓存中有源文件，主项目的 go.sum 只含 go.mod 摘要或没有完整校验条目时，go list 也可能不返回该依赖的 Dir。早先说的 9 项“未找到”中有 8 项属于目录不可见。原始 go.mod / go.sum 不应仅为生成许可表而被改写。

### 缓存校验入口

先在隔离副本预备经正常校验的模块缓存、包管理器及锁定的前端依赖。清单会写入本副本的 docs 和 artifacts；不要直接覆盖正式发布资料。依赖缺失时补齐受信来源再运行，不要关闭校验。

```sh
python3 -m unittest discover -s scripts -p test_license_report.py
python3 scripts/verify_source_inventory.py
```

[校验脚本](../../scripts/verify_source_inventory.py)先读取只读模块图，再在独立临时目录复制 go.mod / go.sum，禁用模块代理下载和自动切换工具链，用备用 modfile 补齐缓存元数据，运行 go mod verify。图发生变化或模块目录仍缺失时直接报错。生成后按生态核对两份清单中的包名、版本和出现次数，并复核 3 个输入文件未变。旧脚本仍可在缓存不全时生成诊断信息，不能当成上述完整校验。

在 Go 1.23.4、Linux amd64、与 5160c58 相同的依赖输入下，7 项合成测试通过。Go 模块图 77 项，npm 锁 239 项，SPDX 2.3 合计 316 项。[重新生成的源码清单](../third-party-licenses.md)替代 68 / 218 项的旧表。来源限定在项目依赖，不是构建产物、镜像或字体的完整清单。

| 复核阶段 | 仍未识别 | 原因 |
| --- | ---: | --- |
| 原候选复跑 | 23 | 8 项未给出目录，1 项只有 UNLICENSE，14 项文本不匹配或混合 |
| 补齐临时校验信息 | 15 | 不再把目录不可见误作无许可；仍保留含义不明的条目 |
| 逐文件比对 | 3 | 12 份特定文本按完整原始字节 SHA-256 识别；不是按模块名猜测 |

对照 SPDX 官方固定文本：[BSD-2-Clause](https://github.com/spdx/license-list-data/blob/cc4fe1ac462bd3ad3c81a07234baf7d9541ee871/text/BSD-2-Clause.txt)、[BSD-3-Clause](https://github.com/spdx/license-list-data/blob/cc4fe1ac462bd3ad3c81a07234baf7d9541ee871/text/BSD-3-Clause.txt)、[Unlicense](https://github.com/spdx/license-list-data/blob/cc4fe1ac462bd3ad3c81a07234baf7d9541ee871/text/Unlicense.txt)。复查正文、条款数、权利人写法和不背书条款；gorilla/websocket 与 check.v1 的两条款文本、9 个 modernc.org 包的三条款文本及 optparse 的 UNLICENSE 均将当前文件摘要固定在[识别器](../../scripts/go_license_files.py)。摘要仅提供识别线索，新增、附加和冲突条款不能仅凭旧摘要通过；大于读取上限的文本不做前缀判定。

**仍需人工判定：** apache/thrift v0.15.0、pmezard/go-difflib v1.0.0、yaml.v3 v3.0.1。涉及混合文本或非标准条款，不自动指定组合关系。源文件扫描不保证全部许可义务已经覆盖，不能据此批准分发；运行依赖、NOTICE、字体、系统包、容器和未处理风险仍须单独复核。

## Leafer 2.3.5 锁文件复核

2026-12-15 UTC，使用 `06884a3` 的依赖输入，Linux amd64、Go 1.23.4。前端锁文件 SHA-256 为 `19c6f6a103f484832f29e8baa6d1214ea30777f98f7a408876538d28baf21011`。上述 7 项测试通过，离线校验原始 Go 模块图、临时校验和、包版本多重集合及输入文件均通过。Go 77 项、npm 239 项，SPDX 2.3 合计 316 项；与旧许可表相比，只更新生成时间和 49 个 Leafer 家族模块的版本。此前三项需人工判定的问题仍存在。本次核对不包含可选 Turso 原生实验模块、容器镜像和操作系统，也不是依赖安全审计结论。

## 三份待归类文本的上游核对

以 `2c06676` 的 Go 模块图、Go 1.23.4 和相同前端锁为准；只核对源文件事实。各文件的完整 SHA-256 如下。

|依赖（固定版本）|核对到的文本与范围|原文件摘要|
|---|---|---|
|[go-difflib 1.0.0](https://github.com/pmezard/go-difflib/blob/v1.0.0/LICENSE)|核对了权利人、源码与二进制各一条再分发条件、第三条禁止背书及免责；措辞与 [SPDX BSD-3-Clause](https://spdx.org/licenses/BSD-3-Clause.html) 有格式及权利人写法差异。仅此完整文件摘要加入识别线索。| `2eb550be6801c1ea434feba53bf6d12e7c71c90253e0a9de4a4f46cf88b56477` |
|[Apache Thrift 0.15.0](https://github.com/apache/thrift/blob/v0.15.0/LICENSE)|顶层文件前半为 Apache-2.0，另列其他目录的组件文本，例如构建宏、Node.js JSON 解析、Windows C++ 和 Python 兼容头。顶层另有 NOTICE。源码全量再分发和 Go 构建产物所含文件不是同一范围，保留待判定。| `d315e6cdedc07c478de6992027bfb66f220886c6216fd7e9885ced30c3703646`；NOTICE `c2534e065069887565f871f0648b013a7e5f4a422809faf4ae3c590b7c0bf561` |
|[yaml.v3 3.0.1](https://github.com/go-yaml/yaml/blob/v3.0.1/LICENSE)|上游明确将部分 libyaml 移植文件置于 MIT 下，称其余项目文件为 Apache-2.0；另有 NOTICE。保留权利人和原文，不把分文件范围误写成可任选一种，也不把语言或平台名称当作范围证据。| `d18f6323b71b0b768bb5e9616e36da390fbd39369a81807cca352de4e4eaa0b`；NOTICE `f6c2dd3a67b576eafb89b80200b8b1627230bf3821a0c14cb99a22ac19107d00` |

以上只给源清单线索，未批准分发。发布前需按最终交付物核对实际包含的源码、二进制依赖、资源、生成器、OCI 镜像和 NOTICE，由交付负责人审阅。不同版本的 LICENSE 或 NOTICE 摘要不得复用。

## Thrift 0.25.0 仍保留人工审核

[该版 LICENSE](https://github.com/apache/thrift/blob/v0.25.0/LICENSE)完整 SHA-256 `c866aafb79e8d5885eabb9d44a0105c8fcca35d26c5088025b131a908458a8af`，NOTICE 仍是 `c2534e065069887565f871f0648b013a7e5f4a422809faf4ae3c590b7c0bf561`。顶层文本继续分别列出构建宏、Node.js、Windows C++、Python 兼容头及生成器文件等资料。此前这份新文本在简化识别器中只命中一种许可标记，会误归为整个源码统一获准。加入已知混合文件摘要的保守拒绝，并验证它优先于单个关键词。最终根源码锁仍有 Thrift 与 yaml.v3 两项待交付方判断。

### 三个架构实际选择的 Go 源文件（不替代法律判断）

使用同一 Go 1.27.5 和候选锁，对正式离线包的两个入口 `./cmd/server` / `./cmd/scadactl` 各目标执行 `CGO_ENABLED=0 GOOS=… GOARCH=… go list -deps -buildvcs=false -mod=readonly -json ./cmd/server ./cmd/scadactl`，按包的 `Module.Path`、`GoFiles` 与 `CgoFiles` 核对编译输入，非基于模块名猜测。

|目标|包（含标准库）|外部版本化模块|Thrift Go 文件|yaml.v3 Go 文件|
|---|---:|---:|---:|---:|
|Linux amd64|418|38|56|13|
|Linux arm64|417|38|56|13|
|Windows amd64|430|38|55|13|

- 三架构只选入 Thrift 模块的 `lib/go/thrift` 包，不选中顶层文件列出的 Node.js、Python 或 C++ 组件路径。Linux amd64 的 56 份 Go 源文件中 55 份有可识别的 Apache 标头，`client.go` 不靠标头自动归类。不能由此省略上游 NOTICE 或批准分发完整源码。
- 三架构的 13 份 yaml.v3 文件都含上游明确列出的 8 个 MIT 移植文件，其余 5 个有 Apache 标头。不要把实际包含的两组文件误写成任选其一。
- 用 `go version -m` 校对独立 Linux amd64 服务产物：确有 38 个依赖条目并含这两个精确版本。编译输入不表示每条函数都留在链接产物里，也不覆盖字体、前端资产、可选 Turso、构建工具、转换器、容器或系统材料。完整包仍要由交付方复核。
