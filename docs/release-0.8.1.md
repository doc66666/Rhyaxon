# 潮生 0.8.1 发布索引

[各端下载与校验](https://github.com/doc66666/Rhyaxon/releases/tag/v0.8.1) · [上一轮实测索引](client-0.8.0-index.md) · [0.6.2 → 0.8.0](client-migration-0.6.2-to-0.8.0.md) · [0.8.0 → 0.8.1](client-migration-0.8.0-to-0.8.1.md)

本机对话、自有设备分工、任务查看、文件传输及已建立联系后的基础跨网协作可用。Android 只参与通信与查看，不可接单执行。公开发现、跨网入口替换和用户身份还需要进一步联调。请先核对下面的适用范围，再安排多端演示。

## 选择源码和安装包

| 组件 | 对应源码 | 安装与校验 |
| --- | --- | --- |
| Windows x64 | 主线 05ce5be，后续 5633ac1 补迁移说明 | [客户端入网](client-access.md)。安装器未做 Authenticode 签名 |
| 独立灯塔 Linux x64 | 5633ac1，使用 scripts/build-linux-lighthouse.py 构建 | [部署与维护](../deploy/lighthouse/README.md)。此次没有变更灯塔协议，升级客户端无需重建灯塔 |
| Android ARM64 | [android/v0.8.1](https://github.com/doc66666/Rhyaxon/tree/android/v0.8.1) 的 d107c45，共享运行时基线 5633ac1 | [Android 说明](android.md)。Android 10 起，需要系统 WebView，APK 沿用测试签名 |
| Linux 0.8.1-1 | [linux/v0.8.1-1](https://github.com/doc66666/Rhyaxon/tree/linux/v0.8.1-1) 的 470376a，合入 5633ac1 | [安装说明](https://github.com/doc66666/Rhyaxon/blob/b5552bf301129f6c3838d8245f444aa930983fcf/docs/linux.md) · [构建来源和包内程序哈希](https://github.com/doc66666/Rhyaxon/blob/b5552bf301129f6c3838d8245f444aa930983fcf/docs/experiments/linux-081/README.md)。x64 桌面包含 CLI，另有 x64 和 ARM64 CLI |

以发布页的 SHA256SUMS 核对下载文件。迁移指南和实测记录保存当时的交接状态，其中的本地增量包用于端侧移植。获取本次源码可直接检出标签 v0.8.1，Linux 端需使用上面的独立分支。请保留原设备凭据、工作区和任务回执。

## 联调需要分清的三件事

- 灯塔码 `LH1-` 用于登记设备，`NET1-` 用于加入自己的子网，`CT1-` 用于与其他用户建立联系。[#36](https://github.com/doc66666/Rhyaxon/issues/36) 记录了双方可见性不一致及联系码失败。若一端能看到公开名片，可从该端发起联系。尚未确认两端失败的具体原因。
- 已配对、当前有连接、整网可达和任务已送达是不同状态。[#34](https://github.com/doc66666/Rhyaxon/issues/34) 继续跟进空闲状态、设备入口失效、跨网择路及拓扑显示。现阶段不能依赖联系人离线后自动切到同子网的另一台服务器。
- [#35](https://github.com/doc66666/Rhyaxon/issues/35) 继续跟进对话身份与执行设备。接单节点回答的本机能力可能没有覆盖整个子网。后续验收要从双方各端分别观察联系人身份、选路、实际执行设备和交付回执。

## 测试和维护

[tests 分支的 0.8.1 专项记录](https://github.com/doc66666/Rhyaxon/tree/tests/docs/experiments/release-081)包含回归清单、蜂群闭环测试及拓扑刷新对照。旧灯塔兼容、回环设备、虚拟网络与现场跨子网使用分别计证。单子网的[稀疏发现](sparse-network.md)及[热点迁移](sparse-dynamics.md)结果无法证明跨子网具有入口替换能力。

| 跟进范围 | 对应问题 |
| --- | --- |
| 不同物理网络下的四机重测，含 Android 的地址候选和各端视图 | [#33](https://github.com/doc66666/Rhyaxon/issues/33) · [前期对照](experiments/issue33/README.md) · [司南实验](experiments/issue33-sinan/README.md) |
| 长时证书更新和连接连续性 | [#13](https://github.com/doc66666/Rhyaxon/issues/13) |
| 真实工程交付、等价变异、并行与断联恢复 | [#5](https://github.com/doc66666/Rhyaxon/issues/5) · [#10](https://github.com/doc66666/Rhyaxon/issues/10) · [#18](https://github.com/doc66666/Rhyaxon/issues/18) |
| 调度成本与数据位置的对照 | [#22](https://github.com/doc66666/Rhyaxon/issues/22) |
| 能力与回执、群体记忆、整体进度 | [#6](https://github.com/doc66666/Rhyaxon/issues/6) · [#9](https://github.com/doc66666/Rhyaxon/issues/9) · [#1](https://github.com/doc66666/Rhyaxon/issues/1) |

主线保留原作者与实验历史，tests 分支集中追加验证代码和可公开的样本。个人协作、平台分支与历史源码快照各自保留。本次已合入主线的 p4 临时分支可按以下提交追溯。

| p4 分支 | 最后提交 |
| --- | --- |
| client-platforms | 22a93f0 |
| fix-learning-evidence | b03bc27 |
| fix-mesh-delivery | 619f66f |
| fix-probe-refresh | 87cb318 |
| release-061 | 6e2c5f8 |
| release-062 | 47b14e2 |
