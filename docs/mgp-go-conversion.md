# MGP 导入与转换

内置导入和转换使用同一套纯 Go 解析器；服务端默认在受限子进程中运行，不需要 Python 或 Docker。

可在组态开发中选择文件、预览转换诊断、确认候选点，再提交为草稿。检查文字换行、图层、线条、底图和动态绑定后发布。导入不会执行源文件中的脚本。复杂图元、字体和动态逻辑可能存在差异。

## 命令行

从项目根目录运行以下命令，使用仓库中的矩形测试样例。输出目录应尚不存在。

```sh
go run ./cmd/scadactl mgp --input internal/mgp/testdata/fixtures/fixture_rect.mgp --out artifacts/rectangle --mode editable
```

- `editable` 优先生成可编辑图元。
- `appearance` 侧重静态外观。
- `hybrid` 结合静态底图与覆盖层。

## 导出图扑单页 ZIP

使用项目自带的 Go 命令，不需要 Python、外部转换服务或启动 Mini-SCADA 服务：

```sh
mini-scada-scadactl mgp-ht-export --input rectangle.mgp --output rectangle.zip --root 工艺流程图 --mode editable
```

源码构建时可用 `go run ./cmd/scadactl mgp-ht-export` 加同一组参数。兼容原有的 `go run ./cmd/mgp-ht-export`。`--name` 可指定包内画面名，默认使用输入文件名（不含扩展名）。`--output` 必须是尚不存在的路径。输出文件只在 ZIP 完成后写到目标名称；如果移动盘或共享目录不支持原子发布，可先导出到本地磁盘再复制。ZIP 包含同目录、同名的 HT JSON 和缩略 PNG；`appearance` 模式保留静态显示与编辑图层。需要独立诊断及转换工件时，仍使用上面的 `mgp` 子命令。

这是 MGP 到图扑的单向转换，不是原厂 MGP 写回，也不是 Mini-SCADA 的原生版本 ZIP。不要把转换成功等同于脚本、动态绑定或图形语义无损；导回 Mini-SCADA 后仍需复核。原文件通过导入暂存保留，不被转换覆盖。

## 外部语言表

可在启动前将 `MINISCADA_MGP_LANGUAGE_FILE` 指向本机 GB18030 文本文件，每行一个编号与译文，如 `42=示例`。语言表按进程缓存，更换文件后请重启。未指定文件、编号不存在或同一编号对应多个不同译文时，保留相应的占位符，如 `@42@`。配置的文件必须可读。

## 测试

`go test ./internal/mgp/... ./internal/importer/...` 检查解析、转换和导入。测试仅使用最小化样例。外部图纸、语言表、转换产物和诊断报告应留在仓库以外。
