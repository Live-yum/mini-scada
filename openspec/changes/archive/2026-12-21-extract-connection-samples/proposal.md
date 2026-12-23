## Why

连接详情页同时管理路由、表单、状态日志与实时值。改变选中项或离开页面时，旧请求可能晚于新请求返回。把采样生命周期和显示质量规则放在一起，便于独立验证。

## What Changes

- 从 ConnectionsView 提取 useConnectionSamples，保留原有接口、布局与刷新周期。
- 将既有隔离和过期行为登记为首批规格，增加卸载回归测试。

## Capabilities

### New Capabilities

- `connection-samples` 记录通道实时采样的现行行为。

### Modified Capabilities

无。

## Impact

仅涉及管理端连接详情，不改变协议驱动、服务端、数据库或已发布画面。
