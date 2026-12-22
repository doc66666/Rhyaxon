# 潮生 · 源码版指南

[项目首页](../README.md) · [English](../README.en.md) · [项目进度与分工](https://github.com/doc66666/Rhyaxon/blob/main/docs/README.md) · [联调版实测](https://github.com/doc66666/Rhyaxon/blob/tests/docs/README.md)

## 从本机到多设备

1. [启动与配置](development.md)　准备 Windows 开发环境、选择模型、设置工作目录和权限。
2. [工作台联调](frontend-integration.md)　了解本机对话、任务面板、文件预览和已配对设备的操作范围。
3. [司南计划](sinan-plan.md)　配对、授权、派发、补充要求、查看执行结果。默认监听回环地址。
4. [简约模式与缓存](prompt-caching.md)　了解输入缓存、上下文压缩与模型适配。视觉规范见[界面与动效](visual-design.md)。

## 版本与验证范围

| 去哪里 | 能看到什么 |
| --- | --- |
| [main](https://github.com/doc66666/Rhyaxon/tree/main) | 项目介绍、设计提案、分工与演示计划 |
| [source](https://github.com/doc66666/Rhyaxon/tree/source) | 审核过的源码快照。可运行本机工作台、配对设备、补充任务并验收 Node.js 工程 |
| [character4](https://github.com/doc66666/Rhyaxon/tree/character4) | 团队合入与联调。角色 1、2、3 分别从自己的长期分支向这里提交 PR |
| [tests](https://github.com/doc66666/Rhyaxon/tree/tests) | 联调代码、测试与原始记录。读实验结论时请核对版本、运行环境和模拟项 |

[12 月 22 日联调快照](https://github.com/doc66666/Rhyaxon/tree/e59566325b76bdbb5a6608ca9e47ab9ac19ce251)包含按需直传、任务图修订、失联改派和已配对设备的局域网地址更新。多节点工程实测使用 Windows 同机回环。两台真机跨网、长时在线和 Android 审批仍需单独验收。

## 设计与验收目标

[总体架构](architecture.md) · [两层发现与路由](network.md) · [计划与蜂群](orchestration.md) · [会话、设备与文件](runtime.md) · [验收场景](acceptance.md)

设计稿中的 Boss 指协调职责。当前计划由发起设备担任司南，负责本次任务的分工与复核。设计图中的移动端、远程操控和跨公网场景属于目标。
