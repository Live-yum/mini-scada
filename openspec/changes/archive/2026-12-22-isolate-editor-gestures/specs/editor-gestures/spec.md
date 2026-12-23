## ADDED Requirements

### Requirement: 平移指针隔离
编辑画布 MUST 仅响应发起平移的指针，平移不修改图元。

#### Scenario: 第二个指针干扰
- **WHEN** 首个指针正在平移，其他指针移动或释放
- **THEN** 视口保持原位置且首个指针仍可继续平移

#### Scenario: 平移中断
- **WHEN** 发起指针取消、丢失捕获或窗口失焦
- **THEN** 结束平移且之后的移动不再改变滚动偏移
