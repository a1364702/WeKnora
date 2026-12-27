# Agent Note: 审批历史按创建时间和 ID 稳定排序

Status: implemented

## Problem

恢复协作历史时，多条提示可能使用同一创建时间。内存记录来自无序映射，数据库也不保证并列记录的先后，仅按时间排序会让历史顺序随读取变化。

## Decision

[内存存储](../../../../internal/agent/hitl/store.go)保留显式传入的创建时间，缺省才补当前时间。与[数据库仓储](../../../../internal/application/repository/agent_prompt_repository.go)一样，按创建时间升序、同一时刻按 ID 升序返回。

## Alternatives considered

在测试里通过等待避开相同时间，无法修复真实并列记录；只检查集合会丢失对恢复顺序的验证。

## Consequences

同一批数据可重复得到相同顺序。ID 只打破时间并列，不表示这些操作存在因果次序。
