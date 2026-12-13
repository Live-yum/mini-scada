# 随包字体

本目录字体通过 `//go:embed` 编译进 `mini-scada` 二进制，用于在没有系统中文字体的
环境（Linux 容器、macOS、精简 Windows）离线渲染 MGP 预览；Windows 上仍优先使用
msyh/simsun/simhei 等系统字体，内嵌字体只作缺字体回退。

| 文件 | 说明 | 大小（字节） | SHA-256 |
|---|---|---|---|
| NotoSansSC-VF.ttf | Noto Sans SC 可变字体（Version 2.04;241114210130;non-release），TrueType glyf 轮廓，unitsPerEm=1000，31,036 字形 | 17,773,244 | `763146584cf0710223441356b4395e279021b0806c196614377a7a0174ae074a` |
| OFL.txt | SIL Open Font License 1.1 正文（含 Adobe 版权行） | 4,388 | `1C05C68C34F9708415AADA51F17E1B0092D2CEA709BF4A94CD38114F9E73D7D9` |

- 来源：Google Fonts 官方仓库 `ofl/notosanssc`
  （<https://github.com/google/fonts/tree/main/ofl/notosanssc>），字体文件未做修改。
- 许可证：SIL Open Font License 1.1（SIL OFL 1.1），正文见 `OFL.txt`；
  OS/2 fsType=0（允许安装/嵌入）。
- 版权：`© 2014-2021 Adobe (http://www.adobe.com/), with Reserved Font Name 'Source'.`
- 分发要求：随二进制附带 OFL 文本；不得使用保留字体名 "Source" 发布修改版本。
- 摘要登记：`docs/third-party-licenses.md` 的「随包字体」节；字体更新后需同步
  `font_test.go` 中的 `embeddedFontTestSHA256` 与验收记录。

## 浏览器常用字包

前端用同一份 Noto Sans SC 字体生成常用字 WOFF2，保留可变字重。使用 GB 2312 一级汉字及符号和前端源码中的字符。CSS 按 Unicode 范围为缺少的字符加载服务内的完整 TTF。服务器预览、导入转换和完整 TTF 路由沿用原文件。

- 常用字包与样式为 `web/src/app/styles/mini-scada-cjk.woff2` 和 `mini-scada-cjk.css`，与原字体同受 [SIL OFL 1.1](OFL.txt) 许可。分发时请保留许可与版权声明。
- 在仓库根目录用已安装 fontTools 和 Brotli 的 Python 3 执行 `python web/scripts/subset-scene-font.py` 即可离线更新。前端日常构建直接读取已提交的文件。
- 更新后执行离线字体与冷启动传输回归，检查常用字页面不请求完整 TTF，罕用字仍能单独触发回退。
