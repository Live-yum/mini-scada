# 交付 SBOM（源码级）

本仓库提供**源码级** SPDX 2.3 JSON SBOM 生成脚本，覆盖 Go 模块与 npm 包；容器镜像（IoTDB、转换器）、操作系统包、字体与其他运行时**不在其中**，交付流水线需另行补充。

## 生成与校验

```powershell
python scripts/sbom_report.py
```

- 输入：`go list -m all`（Go 模块，许可证从模块缓存许可证文件尽力识别）与 `web/package-lock.json` / `node_modules`（npm 包）；
- 输出：`artifacts/sbom-source.spdx.json`（`SPDX-2.3`、每个包 `DESCRIBES` 关系、`pkg:golang/…`/`pkg:npm/…` purl、许可证尽力映射为 SPDX ID）；
- 脚本生成后会重新读取 JSON 做结构自检（版本号与包数量）；

## 边界

- 许可证识别是**尽力而为**，不构成法律意见；分发前仍需按分发方式复核义务（NOTICE、源码提供、动态链接等）。
- Go 模块许可证依赖本机模块缓存；完整环境重跑可减少 `NOASSERTION`。
- 容器镜像与系统包需由镜像构建流水线生成对应 SBOM，并与本文件合并或分别交付。
- 源文件级 SBOM（逐文件摘要）与签名/Sigstore 证明尚未生成。

相关：[第三方许可清单](third-party-licenses.md)。
