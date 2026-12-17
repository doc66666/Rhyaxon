![Rhyaxon · 潮生 — Every device a peer. Every user a network.](./assets/tide.svg)

<p align="center">
  <strong>简体中文</strong>　/　<a href="./README.en.md">English</a>　 · 　<a href="./docs/architecture.md">架构设计</a>　 · 　<a href="https://github.com/doc66666/Rhyaxon/issues">参与讨论</a>　 · 　<a href="./assets/rhyaxon.svg">品牌标志</a>
</p>

> **开发分支**　角色 1 用 `character1`，角色 2 用 `character2`，角色 3 用 `character3`，角色 4 用 `character4`。**前三人的 PR 统一提到 `character4`**。查看[分支与交接规范](./CONTRIBUTING.md)和[公共接口 v1](./docs/plan/contracts.md)。

**Rhyaxon · 潮生** 是一个面向智能体的双层 P2P 网络项目。每台设备都是节点，每个人都能组建自己的网络。设备之间可以互相发现，人与人也能通过各自的网络找到彼此。

> **[四人开发计划与任务边界](./docs/plan/README.md)**　[学习特调与 RAG](./docs/plan/learning.md) · [P2P 与多端](./docs/plan/mesh.md) · [MCP、Skill 与外设](./docs/plan/extensions.md) · [运行时与攻关](./docs/plan/runtime.md)
>
> `main` 维护设计与计划。[单节点源码](https://github.com/doc66666/Rhyaxon/tree/source)和[回归测试](https://github.com/doc66666/Rhyaxon/tree/tests)已有原型。以下跨设备场景为开发目标，进度见 [#1](https://github.com/doc66666/Rhyaxon/issues/1)。

## 一条指令，跨过两张网

想象一下，你已经坐上了回家的地铁。电脑还在办公室，你在手机上告诉 Agent：

> 在工作站上跑一遍测试。要是有失败项，先把日志给我看。我确认后，只把选中的几段发给小林的 Agent，请它帮忙分析。

![你的手机、电脑和服务器组成个人子网，通过对等发现与小林的子网协作](./assets/discovery.svg)

### 第一层 · 设备发现

你的手机、电脑和服务器在个人子网内互相发现。手机是管理台，可以查看画面、下达任务和审批。换到笔记本后，任务进度和结果跟着你走。只有获准的 PC 图形客户端能申请键鼠接管。

### 第二层 · 用户发现

你和小林的子网通过 P2P 发现彼此。双方同意后，小林的 Agent 只接收你选中的日志，把分析结果发回原任务。源码留在工作站，协作范围由你们决定。

## 一张网，两种协作方式

每个子网选一位具备协商能力的 **Boss**。开启计划模式后，Boss 把任务拆成可验收的步骤，任意获授权的 GUI 都能查看同一张进度图。关闭计划模式后，Agent 自主交接。出现重复转发却没有进展时，运行时暂停交接，请 Boss 介入。

**Lighthouse（灯塔）** 帮设备相遇，在直连困难时提供加密中继。文件尽量在两台设备之间直传。用户可自行部署或替换灯塔，任务和权限仍由各自的子网管理。

[总体架构](./docs/architecture.md) · [发现与路由](./docs/network.md) · [计划图与蜂群](./docs/orchestration.md) · [会话、文件与外设](./docs/runtime.md) · [验收方案](./docs/acceptance.md)

## 第一个可验证的目标

- [ ] **组网**　让手机、电脑和服务器彼此发现，展示可用能力和在线状态。
- [ ] **接续**　手机发起任务，工作站执行。手机断线后，从另一台设备找回同一任务的进度和结果。
- [ ] **协作**　让不同网络中的两位用户互相发现，授权一次日志分析，结果回到发起方。验证未选中的文件始终留在原设备上。

你最想让哪两台设备协同工作？欢迎在 [Issues](https://github.com/doc66666/Rhyaxon/issues) 里描述你的场景，尤其是哪些数据必须留在本机。

---

<p align="center"><em>各自成网，相连成潮。</em></p>
