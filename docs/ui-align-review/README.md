# UI 对齐比对截图（mini-scada ↔ TopStack）

两端实测截图，用于 UI 对齐验收留档。

- `mini/`：本项目（对齐后）5 个关键页——总览、设备、报警、组态列表、编辑器（2026-12 逐页深度对齐后重采：总览 hero/资源概览/应用入口、报警白色工作区、编辑器画布细节）
- `topstack/`：参考站 http://localhost:8000 同 5 页（admin 登录后采集）

采集环境：Playwright 无头，视口 1440×900。参考站如需重启，见 `C:\Users\depths\Desktop\cnooc\图扑topstack` 的 docker-compose（容器 `topstack`）。

## 复用采集脚本

`scripts/compare_capture.py`（需 Python + playwright）可重新采集 mini 侧页面/编辑器面板/交互态：

- `python scripts/compare_capture.py pages` —— mini 9 个关键页（1440×900）
- `python scripts/compare_capture.py panels` —— 两端编辑器图标/图库/组件面板
- `python scripts/compare_capture.py hover` —— 两端图标条目 hover/选中态

输出到 `--out`（默认 `./cmp-out`），与本目录 `topstack/` 参考图并排比对即可。脚本内含两端登录时序、mini hash 路由、TopStack canvas 面板坐标点击等已验证细节。
