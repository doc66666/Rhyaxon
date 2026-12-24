# 四人开发规范

**角色 i 只在 `characteri` 开发。把 i 换成数字 1、2、3、4，全部小写，不加空格、短横线或斜杠。** 每人固定一条长期分支。角色 1、2、3 的 PR 基准分支统一选 **`character4`**。GitHub 默认选中的 `main` 只维护公开文档。

| 角色与分支 | 自己维护的范围 | 第一次交给角色 4 的内容 |
|---|---|---|
| 1 · [`character1`](https://github.com/doc66666/Rhyaxon/tree/character1) | `internal/learning`、`web/src/learning`、教学素材与学习特调 | `Provider` 和 `Draft`。两版讲义引用可追溯，越权无结果，导出只含指定行列 |
| 2 · [`character2`](https://github.com/doc66666/Rhyaxon/tree/character2) | `internal/mesh`、`internal/orchestration`、`internal/media`、`cmd/lighthouse`、`web/src/mesh`、`mobile/android` | 网络 `Provider` 和 `Transport`。两进程完成身份核验、断线重投和回执查询，可注入假 `Executor` |
| 3 · [`character3`](https://github.com/doc66666/Rhyaxon/tree/character3) | `internal/extensions/devices`、`web/src/devices`、硬件接入与驱动 | 保留模拟探头，优先打通一台真实设备的注册、读取、离线、重连和撤权。见[外设交接](docs/plan/handoff.md#p3-外设接入) |
| 4 · [`character4`](https://github.com/doc66666/Rhyaxon/tree/character4) | `internal/contracts`、`internal/bridge`、后续账本、应用入口、前台挂载、共享依赖和运行时 | 先交接口与替身。收到对应模块的最小实现和测试后，负责接线、授权、持久化、故障恢复和联合回归 |

通用 MCP 客户端（`internal/extensions/mcp`）、Skill 目录和跨设备授权由角色 4 维护。外设如需复用 MCP 传输，在 [#6](https://github.com/doc66666/Rhyaxon/issues/6) 约定适配方式，避免同一设备出现两条授权通道。

## 开始开发

四条分支已从同一份 [tests 基线](https://github.com/doc66666/Rhyaxon/tree/becaee05551e44eb102a9602de0048508af48024) 加入 [v1 公共接口](docs/plan/contracts.md) 和合成样例。仓库根目录执行下列命令。示例为角色 2，其他人替换数字。首次切换时 Git 可自动跟踪同名远端分支。

```sh
git fetch origin
git switch character2
git pull --ff-only origin character2
git branch --show-current
go test -count=1 ./internal/contracts/... ./internal/bridge/...
```

完成一项可独立验证的改动，连同自己的测试一起提交。确认当前分支后执行 `git push -u origin character2`。发 PR 时选 **base = `character4`，compare = `character2`**。1、3 同理。保持分支，后续继续在原分支提交。不要强推、删除他人的分支或把另一角色的开发分支直接合入自己的分支。

## 怎么把耦合留给角色 4

1. **独立实现。** 模块构造函数注入需要的接口。Go 代码可以依赖 `internal/contracts`，测试可用 `internal/contracts/contracttest`。不直接导入其他角色的实现、不改共享入口、不要求其他角色先起服务。前端在自己的目录导出独立视图及输入样例，4 负责挂载。新增依赖涉及共享清单时在 [#6](https://github.com/doc66666/Rhyaxon/issues/6) 约定版本，4 协调清单改动。
2. **交接时机。** 达到表中对应行的最小条件就提交 PR，在 #6 留下分支、提交号、接口版本、可运行命令、成功与失败样本、模拟项和待接线点。某一组就绪即可交接，无须等另外两人做完整个模块。
3. **允许少量耦合。** 模块内部可保留自己的数据结构和生命周期。先在 PR 列出差异，例如探头单位与学习卡字段不同、传输暂存引用与接收回执无法直接对应。4 在 `character4` 先接 **1 ↔ 3 读数** 和 **2 ↔ 4 回执**，再接前台、审批与共享任务状态。适配、初始化顺序、跨模块冲突由 4 处理，原作者负责业务正确性和联验。不让临时字段映射绕过权限或重复执行保护。
4. **合入与同步。** 4 按模块评审，保留长期分支的提交历史。需要同步公共修改时，4 在 #6 标记稳定提交，相关角色在自己分支合入指定提交并复测。`tests` 由 4 汇总验证，`source` 只接收审核后的源码变更，不把整条测试历史并回源码。`main` 同步发布说明和计划。

## 什么时候提 Issue

- 接口疑问先贴到 [#6](https://github.com/doc66666/Rhyaxon/issues/6)，附最小输入、预期返回、兼容方式及受影响角色。字段能在本地转接就先继续开发。公共接口由 4 维护，语义变更须协商并升版。
- 难以独立解决的 Bug、跨角色阻塞或任何核心改动，先查[现有问题](https://github.com/doc66666/Rhyaxon/issues)，没有同类再用[协作模板](https://github.com/doc66666/Rhyaxon/issues/new?template=coordination.md)提交脱敏复现、失败测试、影响、已试方案、需要 4 接手的部分与回退方法。
- **运行时核心受保护，角色 4 同样遵守。** `internal/rhyax`、`internal/pool`、`internal/workspace`、`internal/sandbox` 及本机 HTTP 权限需要独立议题和评审。说明为什么外部适配无法解决，再小范围改动并回归。禁止把本机 HTTP 入口暴露给对端。
