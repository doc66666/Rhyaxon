# 潮生 · 联调与实验索引

[首页](../README.md) · [公开进度与分工](https://github.com/doc66666/Rhyaxon/blob/main/docs/README.md) · [接口交接](plan/handoff.md) · [源码快照](https://github.com/doc66666/Rhyaxon/tree/source)

先看[开发指南](development.md)选择模型和工作目录，再看[工作台联调](frontend-integration.md)与[司南操作](sinan-plan.md)。前端规范见[界面与动效](visual-design.md)。以下报告按研究问题归类，保留原文件路径。各次实验的节点数、模型、版本与验收范围不同，不能直接合并为成功率。

## 设备协作与故障恢复

| 需要核对的现象 | 报告 | 原始记录 |
| --- | --- | --- |
| 热点迁移、偶发重拨与掉线恢复 | [稀疏连接策略](sparse-network.md) · [连接老化与压力测试](sparse-dynamics.md) | [48 节点](sparse-scale.csv) · [12 节点](sparse-dynamics.csv) |
| 依赖直取、工程调度与提示词简化 | [首次稀疏工程](sparse-project-trial.md) · [动态直连](dependency-routing-trial.md) · [未收敛原因](critical-path-trial.md) · [简化后复测](sparse-lean-replay.md) | [复测请求](sparse-lean-usage.csv) · [复测直传](sparse-lean-transfers.csv) |
| 蜂群自主咨询、委托、交接与反复查资料 | [展馆交班 · 试用与离线复现](sinan-swarm.md) | [首次 GPT 请求](sinan-swarm-usage.csv) |
| 同测点撤权、同版资料接管与追加物流需求 | [模拟冷库签收 · 首轮受阻与修订后冷启动](sinan-dock.md) | [请求](sinan-dock-usage.csv) · [直传](sinan-dock-traffic.csv)（`initial`、`revised`） |
| 多候选负载变化、重连与旧回执核对 | [16 个候选节点的选择与接管](sinan-dock-competition.md) | [请求](sinan-dock-usage.csv) · [直传](sinan-dock-traffic.csv)（`competition`） |
| 已完成环节回退、局部重做与交付后续做 | [播客出版与复听 · 11 步任务图](sinan-studio.md) | [请求](sinan-studio-usage.csv) · [传输](sinan-studio-traffic.csv) |
| 并行期间节点失联，原节点返回后只有一个执行者 | [三项工程的司南改派](sinan-reassignment.md) | [请求](sinan-reassignment-usage.csv) · [传输](sinan-reassignment-traffic.csv) |
| 配对地址变化、复用连接与按需读取 | [多路复用联调](mesh-cooperation.md) | [请求](sinan-mux-usage.csv) · [传输](sinan-mux-traffic.csv) |
| 较早的永久掉线实验 | [剧场售票](sinan-theatre.md) | [请求](sinan-theatre-usage.csv) · [传输](sinan-theatre-traffic.csv) |
| 从上游缺失字段恢复、文件交接 | [生鲜日结](sinan-harvest.md) | [请求](sinan-harvest-usage.csv) · [传输](sinan-harvest-traffic.csv) |
| 初期并行分工与中途改价 | [司南历次试验](sinan-plan.md) | [任务拓扑](sinan-topology-gpt.csv) · [工程复测](sinan-project-retest.csv) |

## 模型、缓存与工作方式

- **模型适配**　[提示词缓存与压缩触发](prompt-caching.md) · [Responses API 对照](responses-basket-comparison.md) · [强约束加并行](strict-responses-basket.md)
- **默认工作方式**　[简约模式](simple-mode-eval.md) · [思考强度复测](effort-simple-retest.md) · [逐轮数据](effort-simple-retest.csv) · [中小任务](small-medium-retest.md)
- **耗时归因**　[架构和提示词分析](axon-architecture-prompt-review.md) · [单路与多路对照](basket-solo-comparison.md) · [DSH 对照](dsh-basket-prompt-comparison.md)

## 单机多模块实验归档

下列 `mesh-*.md` 中的六模块实验使用同一台机器上的运行时分工。判断跨设备传输时，请使用上方带传输记录的司南报告。

| 研究问题 | 历史报告 |
| --- | --- |
| 验收误判与恢复 | [可靠性实测](acceptance-reliability.md) · [冷链调拨](coldchain-trial.md) · [六模块开发](mesh-trial.md) |
| 上下文与冷启动 | [DeepSeek 上下文](mesh-context-eval.md) · [同场景复测](mesh-context-retest.md) |
| 多仓履约能否自主完成 | [自主开发](basket-autonomy.md) · [冷启动](basket-cold-retest.md) · [收敛](basket-convergence-retest.md) · [减轻验收负担](basket-lean-retest.md) |

## 开发与对接

[协作规则](../CONTRIBUTING.md) · [四人计划](plan/README.md) · [公共接口](plan/contracts.md) · [实验样本](plan/lab/README.md)

[本机检索](../internal/learning/README.md) · [传输层](../internal/mesh/README.md) · [记忆同步草案](../internal/mesh/memorysync/README.md) · [模拟探头](../internal/extensions/devices/metadata.md)

## 设计与验收目标

[总体架构](architecture.md) · [两层发现与路由](network.md) · [计划与蜂群](orchestration.md) · [会话、设备与文件](runtime.md) · [验收场景](acceptance.md)

设计稿中的 Boss 指协调职责。当前计划由发起设备担任司南，负责本次任务的分工与复核。设计图中的移动端、远程操控和跨公网场景属于目标。
