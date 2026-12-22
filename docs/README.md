# 潮生 · 文档导航

[项目首页](../README.md) · [English](../README.en.md) · [所有实测和原始数据](https://github.com/doc66666/Rhyaxon/blob/tests/docs/README.md)

| 我想做什么 | 从哪里开始 |
| --- | --- |
| 在本机运行 | [获取源码](https://github.com/doc66666/Rhyaxon/tree/source) → [安装、模型与工作目录](https://github.com/doc66666/Rhyaxon/blob/source/docs/development.md) → [工作台](https://github.com/doc66666/Rhyaxon/blob/source/docs/frontend-integration.md) |
| 让设备配合工作 | [源码版司南指南](https://github.com/doc66666/Rhyaxon/blob/source/docs/sinan-plan.md) · [联调版任务图操作](https://github.com/doc66666/Rhyaxon/blob/tests/docs/sinan-plan.md) |
| 了解任务怎么改、怎么接 | [播客出版的 11 步任务图](https://github.com/doc66666/Rhyaxon/blob/tests/docs/sinan-studio.md) · [节点永久掉线的三次实测](https://github.com/doc66666/Rhyaxon/blob/tests/docs/sinan-reassignment.md) |
| 准备比赛演示 | [演示材料与预期结果](plan/lab/README.md) · [里程碑与分工](plan/README.md) |

## 版本与验证范围

| 去哪里 | 能看到什么 |
| --- | --- |
| [main](https://github.com/doc66666/Rhyaxon/tree/main) | 项目介绍、设计提案、分工与演示计划 |
| [source](https://github.com/doc66666/Rhyaxon/tree/source) | 审核过的源码快照。可运行本机工作台、配对设备、补充任务并验收 Node.js 工程 |
| [character4](https://github.com/doc66666/Rhyaxon/tree/character4) | 团队合入与联调。角色 1、2、3 分别从自己的长期分支向这里提交 PR |
| [tests](https://github.com/doc66666/Rhyaxon/tree/tests) | 联调代码、测试与原始记录。读实验结论时请核对版本、运行环境和模拟项 |

[12 月 22 日联调快照](https://github.com/doc66666/Rhyaxon/tree/e59566325b76bdbb5a6608ca9e47ab9ac19ce251)包含按需直传、任务图修订、失联改派和已配对设备的局域网地址更新。多节点工程实测使用 Windows 同机回环。两台真机跨网、长时在线和 Android 审批仍需单独验收。

## 协作入口

[分支与交接](../CONTRIBUTING.md) · [四人计划](plan/README.md) · [公共接口](plan/contracts.md) · [当前联调约定](https://github.com/doc66666/Rhyaxon/blob/tests/docs/plan/handoff.md) · [实验 07 合成样本](plan/lab/README.md)

| 方向 | 已有依据 | 近期核对项 |
| --- | --- | --- |
| [P1 · 学习与检索](plan/learning.md) | [本机资料检索](https://github.com/doc66666/Rhyaxon/pull/15)、[记忆排序](https://github.com/doc66666/Rhyaxon/pull/20) | [实验 07](https://github.com/doc66666/Rhyaxon/pull/21) 的非有限数值能否生成可序列化报告 |
| [P2 · 网络与多端](plan/mesh.md) | [身份配对](https://github.com/doc66666/Rhyaxon/pull/7)、[多路复用与地址更新](https://github.com/doc66666/Rhyaxon/pull/19) | 双机换址重连、撤销后拒绝访问、跨续期回执去重 |
| [P3 · 扩展与外设](plan/extensions.md) | [只读模拟探头](https://github.com/doc66666/Rhyaxon/pull/17) | 区分模拟读数和真机采样，联验读数、单位、来源与撤销 |
| [P4 · 运行时与集成](plan/runtime.md) | [司南工程协作](https://github.com/doc66666/Rhyaxon/blob/tests/docs/sinan-plan.md)、[跨节点改派](https://github.com/doc66666/Rhyaxon/blob/tests/docs/sinan-reassignment.md) | 双机接力、长时间项目接续、验收与超时复现 |

## 按问题找讨论

截至 2026 年 12 月 22 日。最新处理状态以 [GitHub 开放议题](https://github.com/doc66666/Rhyaxon/issues?q=is%3Aissue+is%3Aopen) 和 [待审 PR](https://github.com/doc66666/Rhyaxon/pulls) 为准。

| 主题 | 跟踪位置 | 仍需关注 |
| --- | --- | --- |
| 项目进度与对接 | [#1 总进度](https://github.com/doc66666/Rhyaxon/issues/1) · [#6 接口](https://github.com/doc66666/Rhyaxon/issues/6) | 模块交接、稳定基线和版本约定 |
| 群体记忆 | [#9 经验复用](https://github.com/doc66666/Rhyaxon/issues/9) | 区分本地检索、可共享索引和实际跨设备采用 |
| 任务可靠性 | [#5 误判恢复](https://github.com/doc66666/Rhyaxon/issues/5) · [#10 耗时与验收](https://github.com/doc66666/Rhyaxon/issues/10) · [#18 跨节点联调](https://github.com/doc66666/Rhyaxon/issues/18) | 单节点误判、复杂任务耗时和并发时的偶发超时 |
| 跨平台与长期运行 | [#11 Git 隔离](https://github.com/doc66666/Rhyaxon/issues/11) · [#13 证书续期](https://github.com/doc66666/Rhyaxon/issues/13) | Linux 实机或 CI 记录，连续运行超过 25 小时的续期证据 |
| 蜂群协作 | [#12 无进展闭环](https://github.com/doc66666/Rhyaxon/issues/12) | 在真实交接路径核对重投、改派和恢复时的计数 |

## 设计与验收目标

[总体架构](architecture.md) · [两层发现与路由](network.md) · [计划与蜂群](orchestration.md) · [会话、设备与文件](runtime.md) · [验收场景](acceptance.md)

设计稿中的 Boss 指协调职责。当前计划由发起设备担任司南，负责本次任务的分工与复核。设计图中的移动端、远程操控和跨公网场景属于目标。
