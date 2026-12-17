## 角色分支与交付

<!-- 角色 1–3 各用 character1、character2、character3，base 统一选 character4。角色 4 用 character4 集成。 -->
- 角色、来源分支、目标分支、接口版本与关联 Issue
- 已能独立运行的功能和仍然模拟的部分
- 留给角色 4 处理的字段差异、依赖、接线点或冲突

## 验证

- [ ] 在自己的角色分支执行 `go test -count=1 ./internal/contracts/... ./internal/bridge/...` 及模块测试，附命令、结果和脱敏失败用例
- [ ] 说明开关、失败行为和回退方法。跨角色交接已在 [#6](https://github.com/doc66666/Rhyaxon/issues/6) 留记录
- [ ] 未改受保护核心，或已关联独立 Issue、回归测试及评审记录

[分支与交接规范](https://github.com/doc66666/Rhyaxon/blob/main/CONTRIBUTING.md)
