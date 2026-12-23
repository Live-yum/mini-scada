## Why

连接创建表单的多协议默认值、状态联动及提交结构耦合在页面中，跨协议切换需要避免沿用上一种协议的数据。

## What Changes

提取协议配置组合式函数和单元用例，保留表单校验、请求与跳转。

## Capabilities

### New Capabilities

- `connection-options` 连接创建的协议隔离。

## Impact

不改变现有 API、凭据处理和协议驱动。
