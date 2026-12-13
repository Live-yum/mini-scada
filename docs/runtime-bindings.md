# 运行态绑定：文本、颜色与旋转中心

运行态仅解释受限操作，不执行表达式或脚本。以下单点文本和颜色绑定使用一个测点，并使用 `placeholder` 质量策略（或省略策略）。当前文本支持 `identity`、`formatNumber` 和 `enumText`；数值格式的小数位为 0–6，后缀可选且最长 64 个字符。枚举映射最多 128 项，按测点值转为字符串后精确匹配。质量非 `good`、值类型不符或枚举未匹配时显示 `—` 和提示。

`fill` 或 `stroke` 可使用 `enumColor` 绑定布尔测点。手动添加时必须提供三个互不相同的六位十六进制不透明颜色：

```json
{
  "property": "fill",
  "pointIds": ["11111111111111111111111111111111"],
  "op": "enumColor",
  "params": {"trueColor":"#00aa00", "falseColor":"#cc0000", "unknownColor":"#777777"},
  "badPolicy": "placeholder"
}
```

正常布尔值分别使用真色和假色；缺失、非 `good` 质量或值类型错误时显示未知色并提示。新建的三色规则必须互不相同（比较时忽略字母大小写）。已有的两色 `enumColor` 仍保持原有行为：质量或类型异常时保留原色并提示；不会自动改写为三色规则。未知参数、无效颜色和不支持的质量策略不会执行。

`fill` 或 `stroke` 可使用 `rangeColor`：

```json
{
  "property": "fill",
  "pointIds": ["11111111111111111111111111111111"],
  "op": "rangeColor",
  "params": {
    "ranges": [
      {"min": 0, "max": 10, "color": "#00aa00"},
      {"min": 10, "max": 20, "color": "#ff8800"}
    ],
    "defaultColor": "#dddddd",
    "unknownColor": "#777777"
  },
  "badPolicy": "placeholder"
}
```

区间按数组顺序匹配，端点为 `[min, max)`，重叠时第一个匹配项优先；没有匹配项时使用 `defaultColor`。必须指定 1–64 个区间，每项恰有 `min`、`max`、`color`，端点为有限数且绝对值不超过 10¹²，`min < max`。颜色必须为六位十六进制不透明色；`unknownColor` 必须与默认色及每个区间颜色不同。未知参数或不符合上述规则使绑定失效并显示警告。

当样本缺失、质量不是 `good` 或值不是有限数值时，使用 `unknownColor` 并显示质量或类型警告。父子级同一颜色属性若存在质量异常的三色 `enumColor` 或 `rangeColor`，未知色优先于正常色；存在多个未知色时采用最靠近图元的未知色。

## 多点文本聚合

已发布画面可对 2–16 个不同的数值测点计算 `sum`（求和）、`min`（最小值）或 `max`（最大值），属性为 `text` 或 `value`。格式参数只支持 `decimals`（0–6）与 `suffix`（不超过 64 个字符）；质量策略仍为 `placeholder` 或省略。任何输入缺失、质量非 Good 或数值不合法时显示 `—`，不会对剩余的测点显示“部分总和”。这不是报警或设备控制。

## 旋转中心（pivot）

场景图元可选字段 `pivot: [x, y]`，使用相对几何宽高的 0–1 比例（左上为 0,0，中心为 0.5,0.5）。省略时绕几何中心旋转；非法 pivot（长度不为 2、非有限数、越界）由服务端拒绝保存，运行态遇到旧数据/非法值则回退中心并显示“图元旋转中心无效”。

带 `rotation` 绑定的动态旋转围绕该 pivot 进行，再叠加作者矩阵（位置/缩放/静态旋转）。例如：

```json
{"id":"fan","type":"rect","pivot":[0,0.5],"transform":[1,0,0,1,100,50],"geometry":{"width":40,"height":20},"style":{},"bindings":[{"property":"rotation","pointIds":["…"],"op":"mapRange","params":{"ranges":[{"min":0,"max":100,"degrees":0},{"min":100,"max":200,"degrees":180}],"defaultDegrees":0,"unknownDegrees":-90}}]}
```

编辑器属性面板提供“中心 X%/Y%”数值输入与“复位旋转中心”按钮（百分比 0–100），也可通过 JSON 编辑/导入设置；尚无在画布上直接拖拽锚点的手柄（需后续 UI 项）。

