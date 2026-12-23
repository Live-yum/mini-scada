## ADDED Requirements

### Requirement: 发布画面订阅范围
运行端 MUST 按发布场景独立派生去重后的只读点位清单，拒绝畸形或超限文档。

#### Scenario: 场景更新
- **WHEN** 加载不同发布快照
- **THEN** 各自保留绑定顺序且不复用其他快照的清单

#### Scenario: 发布容量
- **WHEN** 唯一绑定点位超过发布容量
- **THEN** 拒绝整份范围，不生成部分订阅
