## Why

设备、测点等页面重复维护标题和翻页按钮，窄栏下容易出现挤压，多个分页区不易区分。

## What Changes

统一标题、分页和管理端阅读层级，保留原路由和分页逻辑。

## Capabilities

### New Capabilities

- `admin-workbench` 管理端工作区和分页交互。

## Impact

仅涉及管理端 Vue 组件和样式。无数据迁移，不改变运行端与画布。
