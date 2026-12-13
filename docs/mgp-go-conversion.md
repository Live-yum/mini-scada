# MGP 导入与转换

可在组态开发中选择文件、预览转换诊断、确认候选点，再提交为草稿。检查文字换行、图层、线条、底图和动态绑定后发布。导入不会执行源文件中的脚本。复杂图元、字体和动态逻辑可能存在差异。

## 命令行

从项目根目录运行以下命令，使用仓库中的矩形测试样例。输出目录应尚不存在。

```sh
go run ./cmd/scadactl mgp --input internal/mgp/testdata/fixtures/fixture_rect.mgp --out artifacts/rectangle --mode editable
```

- `editable` 优先生成可编辑图元。
- `appearance` 侧重静态外观。
- `hybrid` 结合静态底图与覆盖层。

## 外部语言表

可在启动前将 `MINISCADA_MGP_LANGUAGE_FILE` 指向本机 GB18030 文本文件，每行一个编号与译文，如 `42=示例`。语言表按进程缓存，更换文件后请重启。未指定文件、编号不存在或同一编号对应多个不同译文时，保留相应的占位符，如 `@42@`。配置的文件必须可读。

## 测试

`go test ./internal/mgp/... ./internal/importer/...` 检查解析、转换和导入。测试仅使用最小化样例。外部图纸、语言表、转换产物和诊断报告应留在仓库以外。
