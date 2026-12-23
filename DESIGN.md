# Mini SCADA 界面基线

本文件记录现有界面，后续视觉改版先在单个页面验证。样式实现以 [管理端变量](web/src/app/styles/style.css)、[状态色](web/src/app/styles/semantic-status.css) 和 [外观设置](web/src/app/styles/appearance.css) 为准。

## 三种布局

| 场景 | 优先保留的工作区 | 交互约束 |
| --- | --- | --- |
| 管理端 | 顶栏、一级导航、二级导航、业务内容 | 在当前任务附近放置筛选、操作与分页。切换详情后保留可恢复的列表上下文。 |
| 编辑器 | 工具栏、图元库、画布、属性与对象面板 | 画布优先。面板收折或缩放后保留选中对象。输入框编辑时避免触发画布快捷键。 |
| 运行画面 | 工艺图、读数、单位、质量与报警 | 遵循发布文档的颜色、坐标与缩放设置。运行提示不能遮住关键读数。 |

## 复用顺序

先查现有布局、components/ui 和 features 内同类控件，再考虑新增组件。使用 Element Plus 已有交互和项目变量。不要为单页再引入组件库或重复定义全局主题。

| 管理端变量 | 当前默认值 |
| --- | --- |
| --c-primary / --c-bg / --c-panel | #1890ff / #f2f3f5 / #ffffff |
| --c-top / --c-nav | #262f3e / #1e222d |
| --fs / --radius / --radius-lg | 14px / 2px / 4px |
| --ui-space-1 至 --ui-space-4 | 4、8、12、16px |

## 连接页验收

- 区分通道状态和样本质量。零值正常显示，缺失值不能补零。缓存过期用文字标明，颜色只作辅助。
- 分别检查加载中、空列表、首次失败、已有值过期、恢复。切换通道时不短暂显示前一通道的值。
- 窄屏检查输入框和操作按钮是否可达、焦点是否可见、弹窗关闭后能否继续键盘操作。桌面检查导航、表头和分页定位。
- 视觉改版保留同数据、同视口的前后截图，记录有意差异。对标材料见 [页面复核目录](docs/ui-align-review/README.md)。

## 工作台公共组件

- [WorkbenchHeader](web/src/components/ui/WorkbenchHeader.vue) 的默认插槽放主标题、范围和返回链接，actions 插槽放本页操作。需要程序聚焦时将 ref 保留在 h1。560px 及以下操作单独成行。
- [WorkbenchPager](web/src/components/ui/WorkbenchPager.vue) 用 label 区分同屏列表。调用方提供 role=status 文案、hasPrev、hasNext 和 disabled，change 接收 -1 或 1。翻页失败时由业务页决定保留还是清空结果。
- 弹窗沿用 AppModal，整页加载和异常沿用 WorkbenchFeedback，质量徽标沿用 QualityBadge。局部状态变更使用就近的状态文本。
- [工作区样式](web/src/app/styles/workbench.css) 统一边距、间距、焦点行和导航定位。窄屏先展示查询结果，测点页选中后才显示批量控件。宽表在表格内部滚动。
