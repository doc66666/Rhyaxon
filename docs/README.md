# 潮生 · 联调与实验索引

[首页](../README.md) · [公开进度与分工](https://github.com/doc66666/Rhyaxon/blob/main/docs/README.md) · [接口交接](plan/handoff.md) · [源码快照](https://github.com/doc66666/Rhyaxon/tree/source)

[0.8.1 各端下载、已知问题与测试](release-0.8.1.md) ·　[从 0.8.0 迁移、字段变更与逐端验收](client-migration-0.8.0-to-0.8.1.md)

客户端 0.8.0 本地交接　[多节点实测与改动索引](client-0.8.0-index.md) · [从 0.6.2 迁移与逐端复测](client-migration-0.6.2-to-0.8.0.md)

先看[开发指南](development.md)选择模型和工作目录，再看[工作台联调](frontend-integration.md)与[司南操作](sinan-plan.md)。前端规范见[界面与动效](visual-design.md)。以下报告按研究问题归类，保留原文件路径。各次实验的节点数、模型、版本与验收范围不同，不能直接合并为成功率。

## 本轮交付

[稀疏拓扑自适应与断网回放](network-adaptive.md)记录中心迁移、长链传播、偶发重拨对照及四轮异网实验。

[QUIC 迁移与受限邻居转发的运行时对照](experiments/1227-runtime/README.md)包含切换网卡、严格映射、邻居失联、并发触顶的逐次记录、离线回放和复算脚本。

[12 月 27 日网络实验与原始证据](experiments/1227/README.md)汇集前五次归档，以及邻居转发、QUIC 迁移、端口映射、备用邻居和故障误判的对照。可离线复算，并从 24 台工作台的不同视角回放断网过程。

[稀疏组网的流量与公网复测](network-followup.md)记录 384 节点对照、两轮 768 节点实测、跨网直连证据和工程提交修复。

[网络恢复与拓扑验收](network-recovery.md)记录稀疏组网、断网接续、设备加入和跨网失败对照。

[四端 NAT 联测与路径对照](natlab.md)记录同机灯塔选址修正、双向文件验收和云端接入条件。

[12 月 26–27 日实机联测与复盘](field-1226/README.md) · [双端 ICE 观测](field-1226/ice.csv) · [三轮工程结果](field-1226/engineering.csv) · [桌面版使用说明](client-access.md)

[多端客户端构建与联测](client-platforms.md)涵盖 Windows 与 Linux 构建、服务器终端查询、手机视图和平台验证范围。

[学习场景与现场控制单](night-control.md) · [分机准备卡](night-operator.md) · [Android 原生应用](android.md) · [红米 USB 调试](android-lab.md)

[异网联调操作单](device-night.md) · [Windows 内部包](windows-lab.md) · [手机配对](mobile.md) · [工作方法的分享与撤回](work-methods.md) · [项目依赖中继](project-relay.md)

| 入口 | 已验证的范围 |
| --- | --- |
| [多端交互原型](prototypes/) | 桌面、Android 管理台、Linux Server 共用一份示例任务。可离线体验，不连接运行中的设备。 |
| [通用 MCP](mcp-client.md) · [Skill](skill-mcp.md) · [P3 接口](plan/handoff.md#p3-外设接入) | 本机清单、按需加载、换版和委托撤权。已对接六个第三方服务、29 个授权工具。硬件仍用模拟探头。 |
| [分工与恢复](unified-runtime.md) · [按能力发现](capability-routing.md) · [群体记忆](swarm-memory.md) | 接收节点在本机分配或复用执行者。经验可影响查询顺序，配对和授权仍独立校验。 |
| [交付判断](plan-delivery.md) · [同题成本](plan-sources.md) | 两种取数路径均得到待收 843 元。原生资料调用模型 2 次，精简 MCP 调用 17 次，其中 14 次来自执行端。各跑一次，无法据此估算稳定成功率。 |

## MCP、Skill 与交付成本

[原生资料与精简 MCP 同题对照](plan-sources.md)拆分司南分工、执行节点取数和台账返工的成本，另附[逐请求用量](plan-sources-usage.csv)。

[司南对交付完成度的判断](plan-delivery.md)对比两次入场结算，并记录书展布展时长变更后的排期和[逐请求用量](plan-delivery-usage.csv)。

[减少调度轮次后的两项联测](mcp-lean.md)记录司南按需搜索、蜂群直接咨询及入场费结算阻塞的原因，另附[逐请求用量](mcp-lean-usage.csv)。

[MCP 工具前缀与会话复用](mcp-session.md)记录了同三项任务的复测、费用口径和未完整交付的值班便签，另附[逐请求用量](mcp-session-usage.csv)。

[MCP 渐进式加载与多节点对照](mcp-progressive.md)记录了六个真实服务、29 个授权工具及 GPT 对照结果，另附[逐请求用量](mcp-progressive-usage.csv)。

[通用 MCP 客户端](mcp-client.md)介绍服务配置、节点授权、与外设驱动的分工及三种真实服务联测。

[Skill 与 MCP 专项联测](skill-mcp.md)记录了按需加载、跨设备组合、换版和撤权，另附[逐请求用量](skill-mcp-usage.csv)。

此前联测见[本机调度、MCP、Skill 与多语言工程](unified-runtime.md)及[逐请求记录](unified-runtime-usage.csv)，包括九轮中的失败与修订。

## 设备协作与故障恢复

| 需要核对的现象 | 报告 | 原始记录 |
| --- | --- | --- |
| 热点迁移、偶发重拨与掉线恢复 | [稀疏连接策略](sparse-network.md) · [连接老化与压力测试](sparse-dynamics.md) | [48 节点](sparse-scale.csv) · [12 节点](sparse-dynamics.csv) |
| 依赖直取、工程调度与提示词简化 | [首次稀疏工程](sparse-project-trial.md) · [动态直连](dependency-routing-trial.md) · [未收敛原因](critical-path-trial.md) · [简化后复测](sparse-lean-replay.md) | [复测请求](sparse-lean-usage.csv) · [复测直传](sparse-lean-transfers.csv) |
| 蜂群自主咨询、委托、交接与反复查资料 | [展馆交班 · 试用与离线复现](sinan-swarm.md) | [首次 GPT 请求](sinan-swarm-usage.csv) |
| 按能力发现设备、合并重复查询 | [三种网络规模与五次真实模型联测](capability-routing.md) | [逐次请求用量](capability-route-usage.csv) |
| 群体记忆、蜂群提前交付与拒单恢复 | [八轮真实模型联测与失败复盘](swarm-memory.md) | [逐次请求用量](swarm-memory-usage.csv) |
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
