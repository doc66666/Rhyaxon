# 角色 4 · 客户端运行时、复杂任务与跨模块攻关

> **开发分支 `character4`**　接收前三个分支的 PR。各模块达到独立验收条件后，由你分批接入并处理必要耦合。[分支与交接规范](../../CONTRIBUTING.md)

[总计划](README.md) · [接口约定](contracts.md) · [协调 Issue #6](https://github.com/doc66666/Rhyaxon/issues/6) · [开发指南](https://github.com/doc66666/Rhyaxon/blob/character4/docs/development.md) · [实测与回归](https://github.com/doc66666/Rhyaxon/blob/tests/docs/README.md)

**首要目标是保住现有单机体验。** 原型已经支持独立前台、并发执行、定向补充和多 Axon 协作。先提供外部适配、假执行器和回归样本。其他角色不需要等新内核，也不能通过改调度器来完成模块联调。

## 识别已有边界

| 代码基线 | 现有行为 | 接入决策 |
|---|---|---|
| [本地 HTTP](https://github.com/doc66666/Rhyaxon/blob/27c7374ca30f148382e265afc2ac4a931c9860e7/cmd/rhyax/main.go#L157-L240)、[Console](https://github.com/doc66666/Rhyaxon/blob/27c7374ca30f148382e265afc2ac4a931c9860e7/internal/rhyax/resident.go#L108) | `/api/state` 提供本机视图，`/api/events` 发送版本变化及流式预览 | 维持本机同源限制。为任务单独生成受限投影，不转发全量状态、命令或 SSE |
| [前台工具](https://github.com/doc66666/Rhyaxon/blob/27c7374ca30f148382e265afc2ac4a931c9860e7/internal/rhyax/model.go#L340-L425) | 普通前台模型按固定工具名分派。后台工具另行构建 | 先做独立目录和用户可操作的卡片。要让前台模型原生选择新能力时，评审声明与解析两端的最小接入点，不能只往提示词塞工具名 |
| [SubmitPeer](https://github.com/doc66666/Rhyaxon/blob/27c7374ca30f148382e265afc2ac4a931c9860e7/internal/rhyax/manager.go#L501-L529) | 假定调用方已认证和授权，返回的是会话 ID | 先建受限执行适配器。来源、任务、操作、许可与本机调用另行绑定。不能按会话取最后一个结果，也不开放通用远端命令 |
| [Axon](https://github.com/doc66666/Rhyaxon/blob/27c7374ca30f148382e265afc2ac4a931c9860e7/internal/rhyax/state.go#L82)、[TaskGraph](https://github.com/doc66666/Rhyaxon/blob/27c7374ca30f148382e265afc2ac4a931c9860e7/internal/rhyax/topology.go#L12) | 执行器可复用，职责和裁决按本机任务生效 | 保留本地分工与调度。外部任务有独立编号，远端永远不获得本地执行器句柄 |
| [开发指南中的任务沙箱](https://github.com/doc66666/Rhyaxon/blob/becaee05551e44eb102a9602de0048508af48024/docs/development.md#任务沙箱) | 本机任务在隔离不可用时存在经确认的宿主回退 | 远端请求禁止使用该回退、本机直通指令或工作区切换。不能证明隔离和归属时，拒绝自动执行，仅保留提议 |

## 迭代顺序

1. **先固定基线。** 在 `tests` 分支、独立工作目录、无真实密钥环境运行 `npm ci`、`npm test`，有可用浏览器时再跑 `npm run test:ui`。记录工具链、提交号、平台、通过/失败/跳过项。带 `-Live` 的脚本会调用付费模型，单独安排。不能用本机私有实验目录作为其他人复现的唯一前提。
2. **外部装配。** 在 `internal/contracts` 定义版本化数据，在 `internal/bridge` 实现目录、许可、请求校验和结果投影，在 `internal/ledger` 保存跨端事件。在独立测试宿主注册假提供方。无网络、无插件或学习模块关闭时，现有运行时照常启动。需要动应用入口时由 4 做单独 PR。
3. **先收窄可执行面。** 第一批只支持限定的证据检索、温度读取、受控导入与复核。通过本地可信注册表将操作名映射至处理器，输入仅接受授权的材料引用。大文件、云端推理和外发分别核准。能够可靠关联请求与回执前，不将不受信任文本交给通用派发。缺少安全接入点时在 #6 贴出失败用例，保留模拟入口。
4. **可靠性。** 将接单、预算预留、操作意图与待发事件保存在本机事务中。网络、工具和模型调用均在事务和引擎锁外进行。回执返回后核对执行尝试、审批版本和产物摘要。崩溃恢复先按操作号和资源证据对账。保留原有本地 JSON、Git 上下文与手动恢复，新增存储不接管历史迁移。
5. **改善复杂任务。** 先在同一构建重跑“中途改需求 → 冲突裁决 → 失效旧审批 → 定向返工 → 复核”。只重验依赖已变化输入的步骤。保留工具摘要、原始证据引用、失败原因和未解决项，缺证据则停在待核实。提炼最小用例后再考虑变更引擎。

<a id="现有问题和接手方式"></a>

## 问题与回归场景

| 优先检查 | 先做什么 | 什么才算解决 |
|---|---|---|
| [#5 验收与恢复](https://github.com/doc66666/Rhyaxon/issues/5) | 用已记录的暂停形态分别构造等价变体、真实漏检和正常实现。为每种保留可离线验证的输入与期望 | 真漏检不能放行，证据不足不谎报完成。公开冷启动、返工、人工恢复三组分母 |
| [#4 长上下文](https://github.com/doc66666/Rhyaxon/issues/4) | 用两个同标签不同版本的材料，在压缩、引导、重启后检查来源、工具结果与失败详情 | 不跨任务串入历史，引用能定位原件，缺失明确可见 |
| [#2 定时意图](https://github.com/doc66666/Rhyaxon/issues/2)、[#3 维护容错](https://github.com/doc66666/Rhyaxon/issues/3) | 在当前基线复现误判、时间边界、暂停、归档损坏和部分清理失败 | 固定时钟和故障样本能回归，非定时任务继续处理。不能复现则记录版本差异 |

#2、#3、#4 已关闭，表中保留相应回归场景。#5 仍跟踪验收与恢复，跨设备故障另见 [#18](https://github.com/doc66666/Rhyaxon/issues/18)。[多模块试验](https://github.com/doc66666/Rhyaxon/blob/becaee05551e44eb102a9602de0048508af48024/docs/mesh-trial.md)里的不同构建不能混作同版成功率。上层用[约定状态](contracts.md)区分已收、执行、待核实和完成。

## 核心保护与救援

- 受保护范围包括 `internal/rhyax` 的调度、工具、模型、审批、状态、验收、恢复，`internal/pool`、`internal/workspace`、`internal/sandbox` 和已有本地 HTTP 权限。**角色 4 也不例外**。确需改时先开具体 Issue，列失败测试、适配不可行的原因、兼容风险与回退路径。受影响角色复核后，用独立小 PR 和默认关闭的开关接入。禁止为通过演示降低验收、绕过审批或放松沙箱。
- 接到求助时先判定是单模块问题、跨模块契约还是核心缺口。优先权限、数据损坏、重复副作用和阻塞全员的接口。4 负责缩小故障、提供替身、接手最难的一段并留下回归样本。原负责人维护其余部分并复验。若需要临时接管媒体桥接或设备适配，在 Issue 标记接手范围和归还条件。
- 每次联调覆盖后台满载时聊天、执行中补充、两个并发任务不串单、审批后改参、重启待核实、禁用新模块。基线用例可先跑 `go test ./internal/rhyax -run 'Test(SteerNonBlockingAndNoLateDelivery|ApprovalSupersededBySteering|ConflictPauseResumeAndStaleApproval|RelayClockChatSteerRestartAndHandoff)$' -count=1`。失败时回退该适配器，保留日志与测试，不能另开隐式执行路径。
