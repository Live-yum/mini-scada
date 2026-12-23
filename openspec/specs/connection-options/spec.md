# connection-options Specification

## Purpose

管理连接创建表单的协议默认值、参数重置与提交范围。切换协议时保留连接名称等通用信息，避免将上一种协议的地址、请求头或仿真参数提交给新的连接。

## Requirements

### Requirement: 配置隔离
连接创建表单 MUST 在切换协议时重置协议专用字段，保留通用标识。

#### Scenario: 切换后返回
- **WHEN** 在已输入自定义请求头的 HTTP 配置中切换为仿真，再切回 HTTP
- **THEN** 连接名称保留，HTTP 请求头和地址恢复初始值，仿真参数为空
