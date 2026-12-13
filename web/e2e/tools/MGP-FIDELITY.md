# MGP 原图视觉保真门禁（可选、本地）
 
这项门禁**不替代** `mgp-manifest-workflow.spec.ts` 的导入、编辑、保存、发布与运行测试。流程全绿也不代表与原图像素一致。门禁比较用户提供的原系统真实截图和 Mini SCADA 同一 MGP 版本发布后的实际渲染，只在显式运行时启用；图纸、PNG、清单和结果保留在本机，不提交 Git 或上传。
 
## 采集要求
 
- 每组按 MGP SHA-256 对应，保留真正的原系统截图、原系统名称/版本和可核对的采集记录。先以原系统打开实际文件/版本，不能用 Mini SCADA 重渲染、预览提取图、拼图或重画结果代替。门禁只能校验声明和数据完整性，不能自己证明截图来源。
- 在 Mini SCADA 中导入并发布**未做验收文字修改**的同一 MGP；打开发布版，记录发布版本 ID 和对应 Mini SCADA 构建提交。流程测试中为验证编辑而修改过的图不能当作保真候选。
- 两端仅截取相同的画布视口（不包含工具条、对话框和选中框）。记录实际 CSS 视口与 DPR；原生画面也按同样的逻辑尺寸及每逻辑像素的物理像素倍率采集。两张 PNG 必须保持原始像素，不允许缩放、裁剪错位后对齐、图像配准、忽略区域或掩盖差异。固定缩放、绘图坐标原点、适配模式、字体及动画/点值状态；`visualState` 写匹配的采集配置名称或对同一配置文件的校验值。字体、系统/浏览器具体版本、点值输入等可写在 `provenance` 或它引用的本地采集记录中。若两端不能复现同一输入状态，标记证据不足，不把差异判成通过。
- 使用 sRGB、单帧、8 位 RGB/RGBA PNG。像素尺寸须严格等于视口宽高乘 DPR，比较包含 alpha。不要重复使用同一文件或只复制/更名原图当候选。
 
## 运行
 
从仓库根目录运行。要求 Python 3.11+ 和已安装的 Pillow；脚本不联网、不自动安装依赖，也不修改图纸或截图。
 
~~~sh
python3 web/e2e/tools/check-mgp-fidelity.py \
  --inventory /本地/mgp-inventory.json \
  --captures /本地/captures.json > /本地/fidelity-evidence.json
~~~
 
`--inventory` 使用与工作流验收相同的本地清单数组，至少包含 `name`、`path`、`bytes`、`sha256`。门禁按每个 SHA-256 实际读取并校验原文件、要求完整覆盖、拒绝重复项和额外项。两个清单内的相对路径都各自相对于其所在目录。捕获清单结构如下（示意摘要均须替换为 64 位小写十六进制）：
 
~~~json
{
  "schemaVersion": 1,
  "policy": "mgp-rgba-v1",
  "pairs": [{
    "sha256": "<MGP SHA-256>",
    "reference": {
      "kind": "owner-original", "ownerAttestsOriginal": true,
      "path": "reference/screen.png", "sha256": "<reference PNG SHA-256>",
      "drawingSha256": "<MGP SHA-256>", "drawingVersion": "设备图-修订A",
      "renderer": "原系统名称及版本", "provenance": "本地采集记录编号",
      "colorSpace": "sRGB",
      "settings": {"viewportWidth": 1280, "viewportHeight": 720, "dpr": 1, "zoom": 1, "originX": 0, "originY": 0, "fit": "manual", "visualState": "固定字体和点值配置-01"}
    },
    "candidate": {
      "kind": "mini-scada-published",
      "path": "candidate/screen.png", "sha256": "<candidate PNG SHA-256>",
      "drawingSha256": "<MGP SHA-256>", "drawingVersion": "设备图-修订A",
      "renderer": "Mini SCADA 提交 SHA", "publishedVersion": "本次发布版本 ID",
      "provenance": "本地采集记录编号", "colorSpace": "sRGB",
      "settings": {"viewportWidth": 1280, "viewportHeight": 720, "dpr": 1, "zoom": 1, "originX": 0, "originY": 0, "fit": "manual", "visualState": "固定字体和点值配置-01"}
    }
  }]
}
~~~
 
固定策略 `mgp-rgba-v1`：按 RGBA 最大通道差计算变化像素，8 及以下视为噪声；整幅变化像素比例不超过 0.10%，同时每个 64×64 分块（边块按实际面积）不超过 4.00%。不自动对齐，也没有命令行调阈值选项。如果需调整验收策略，应先正式批准并升策略版本，再重跑全部证据。像素门禁不能替代点位绑定、动画语义、字体授权或人审；小于容限的差异也不意味着原厂行为一比一还原。
 
证据逐份列出状态、参数、图像校验值、变化像素、差异范围和最差分块。退出码：`0` 全部通过；`1` 至少一项缺失、设置/文件不匹配或超过容限；`2` 依赖或清单无效导致无法执行。缺参考时可用空 `pairs` 清单生成逐份证据不足报告，它必须失败，不能把未测算通过。合成单测仅用于核对比较工具：
 
~~~sh
python3 web/e2e/tools/test-check-mgp-fidelity.py
~~~
