# 项目模板：只对这一次插入设置参数

在编辑器左侧依次进入 **组件 → 项目模板 → 参数**。选择一个目标图元并填写本次副本的参数，再点“确认插入副本”。切换目标会重置输入；取消不插入。原来的“插入”仍按模板原样生成独立副本。

| 参数 | 可选目标 | 映射与限制 |
| --- | --- | --- |
| 不透明度 | 静态矢量 | style.opacity，有限数值 0–1，0 是合法值 |
| 填充颜色 | 静态矢量 | style.fill，十六进制 3/4/6/8 位或 transparent、none、black、white；不是 CSS 或 URL 输入 |
| 副本文字 | text | geometry.text，最多 2,048 个 Unicode 码点；允许换行、制表，不接受控制或格式控制字符；作为文字绘制 |
| 粗体 | text | 布尔值映射到 style.fontWeight 的 bold / normal。未修改时保留模板已有字重 |

只允许在现有 V1 静态图元上覆盖这些字段。未变更的字段原样保留；不从任意字段路径、表达式或导入元数据生成动作、资源、脚本或点位引用。要给一个实例加测点绑定，请插入后用编辑器现有的绑定功能，保留测点权限和发布校验；这里不新增动态参数通道。

提交前重新读取模板，检查归档与版本，并检查画面仍然可编辑、没有待处理的字段。参数错误、模板失效或取消都不改画面。原有粘贴规划器分配新 ID，整组走一次追加命令，撤销也只需一次。不建立模板与实例的持久化关系；既有模板、已插入副本、API、数据库和 V1 格式不变。可整体撤销此改动，已经保存的普通 V1 图元仍可打开。

## 验证

```sh
cd web
npm run boundaries
npm run test -- tests/reusableTemplates.test.mjs
npm run build:prod
npm run e2e -- --project=chromium e2e/specs/editor-reusable-templates.spec.ts
PLAYWRIGHT_INCLUDE_EDGE=1 npm run e2e -- --project=edge e2e/specs/editor-reusable-templates.spec.ts
```

[单元测试](../../web/tests/reusableTemplates.test.mjs) 核对 50/51 个对象、跨画面独立副本、零和 false、无效类型、越界、非法目标与非白名单字段。[浏览器测试](../../web/e2e/specs/editor-reusable-templates.spec.ts) 核对同一模板普通和参数化插入、保存 / 撤销 / 重做、模板内容不变、另一请求归档后拒绝插入和发布。本轮不变更后端，不声称客户端检查代替服务端权限或事务；另一请求仍可能在最后一次读取后归档原模板，已复制的对象保持独立。
